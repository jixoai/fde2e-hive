package pay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

// RecordNonce inserts (appid, nonce) once; a duplicate is a replay (409
// pay_nonce_replayed). CleanupNonces removes expired rows (scheduler tick).

// RecordNonce consumes a nonce for appid with the given expiry.
func (s *Store) RecordNonce(ctx context.Context, appid, nonce string, expiresAt time.Time) error {
	appid = strings.TrimSpace(appid)
	nonce = strings.TrimSpace(nonce)
	if appid == "" || nonce == "" {
		return errInvalid("缺少 appid 或 nonce")
	}
	if len(appid) > 64 || len(nonce) < 16 || len(nonce) > 128 {
		return errInvalid("nonce 格式无效")
	}
	if expiresAt.IsZero() {
		expiresAt = s.now().Add(10 * time.Minute)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO pay_api_nonces (appid, nonce, expires_at) VALUES ($1, $2, $3)
		ON CONFLICT (appid, nonce) DO NOTHING`, appid, nonce, expiresAt)
	if err != nil {
		return errInternal("写入 nonce 失败")
	}
	if tag.RowsAffected() == 0 {
		return newError(CodeNonceReplayed, 409, "请求 nonce 已使用")
	}
	return nil
}

// CleanupNonces deletes expired nonces and returns the count removed.
func (s *Store) CleanupNonces(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM pay_api_nonces WHERE expires_at <= $1`, s.now())
	if err != nil {
		return 0, errInternal("清理 nonce 失败")
	}
	return tag.RowsAffected(), nil
}

// ---------------------------------------------------------------------------
// scheduler leases
// ---------------------------------------------------------------------------

const (
	schedulerLeaseName = "pay-scheduler"
	schedulerLeaseTTL  = 30 * time.Second
	schedulerTick      = 5 * time.Second
	scanBackoffMax     = 15 * time.Minute
	scanLongCooldown   = 15 * time.Minute
	scanOverlapWindow  = 2 * time.Minute
)

// LeaseHolder builds "hostname:pid:random" for this process.
func LeaseHolder() string {
	host, _ := os.Hostname()
	if host == "" {
		host = "unknown"
	}
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%s:%d:%d", host, os.Getpid(), time.Now().UnixNano())
	}
	return fmt.Sprintf("%s:%d:%s", host, os.Getpid(), hex.EncodeToString(raw))
}

// AcquireLease tries to take or renew the scheduler lease for holder. Returns
// true when this holder owns the lease after the call.
func (s *Store) AcquireLease(ctx context.Context, name, holder string, ttl time.Duration) (bool, error) {
	if name == "" {
		name = schedulerLeaseName
	}
	if ttl <= 0 {
		ttl = schedulerLeaseTTL
	}
	now := s.now()
	expires := now.Add(ttl)
	var owner string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO pay_scheduler_leases (name, holder, expires_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE SET holder = EXCLUDED.holder, expires_at = EXCLUDED.expires_at
		 WHERE pay_scheduler_leases.holder = EXCLUDED.holder
		    OR pay_scheduler_leases.expires_at <= $4
		RETURNING holder`, name, holder, expires, now).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, errInternal("获取调度租约失败")
	}
	return owner == holder, nil
}

// ReleaseLease relinquishes the lease if this holder owns it.
func (s *Store) ReleaseLease(ctx context.Context, name, holder string) error {
	if name == "" {
		name = schedulerLeaseName
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM pay_scheduler_leases WHERE name = $1 AND holder = $2`, name, holder)
	if err != nil {
		return errInternal("释放调度租约失败")
	}
	return nil
}

// ---------------------------------------------------------------------------
// pay_jobs
// ---------------------------------------------------------------------------

// Job is the projection of a pay_jobs row.
type Job struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	ChannelID   *string    `json:"channelId,omitempty"`
	RequestedBy *string    `json:"requestedBy,omitempty"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"createdAt"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	Error       *string    `json:"error,omitempty"`
}

// RequestJob enqueues a manual job (e.g. scan_channel) and audits the request.
func (s *Store) RequestJob(ctx context.Context, kind string, channelID *string, actor Actor) (Job, error) {
	if kind != "scan_channel" {
		return Job{}, errInvalid("任务类型无效")
	}
	if channelID == nil || !isUUID(*channelID) {
		return Job{}, errInvalid("缺少渠道")
	}
	id, err := NewID()
	if err != nil {
		return Job{}, errInternal("生成任务 ID 失败")
	}
	var job Job
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pay_channels WHERE id = $1::uuid)`, *channelID).Scan(&exists); err != nil {
			return errInternal("读取渠道失败")
		}
		if !exists {
			return errNotFound("渠道")
		}
		row := tx.QueryRow(ctx, `
			INSERT INTO pay_jobs (id, kind, channel_id, requested_by, status, created_at)
			VALUES ($1::uuid, $2, $3::uuid, $4::uuid, 'queued', $5)
			RETURNING id::text, kind, channel_id::text, requested_by::text, status, created_at, started_at, finished_at, error`,
			id, kind, *channelID, actor.AccountID, s.now())
		j, serr := scanJob(row)
		if serr != nil {
			return errInternal("创建任务失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.job.requested", "请求手动查账", "pay_job", id, audit.SeverityInfo, map[string]any{
			"jobId": id, "kind": kind, "channelId": *channelID,
		}); err != nil {
			return err
		}
		job = j
		return nil
	})
	if txErr != nil {
		return Job{}, txErr
	}
	return job, nil
}

// GetJob reads one job by id.
func (s *Store) GetJob(ctx context.Context, id string) (Job, error) {
	if !isUUID(id) {
		return Job{}, errNotFound("任务")
	}
	j, err := scanJob(s.pool.QueryRow(ctx, `
		SELECT id::text, kind, channel_id::text, requested_by::text, status, created_at, started_at, finished_at, error
		  FROM pay_jobs WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, errNotFound("任务")
	}
	if err != nil {
		return Job{}, errInternal("读取任务失败")
	}
	return j, nil
}

func scanJob(row pgx.Row) (Job, error) {
	var j Job
	var channelID, requestedBy, errText *string
	var startedAt, finishedAt *time.Time
	if err := row.Scan(&j.ID, &j.Kind, &channelID, &requestedBy, &j.Status, &j.CreatedAt, &startedAt, &finishedAt, &errText); err != nil {
		return Job{}, err
	}
	j.ChannelID = channelID
	j.RequestedBy = requestedBy
	j.StartedAt = startedAt
	j.FinishedAt = finishedAt
	j.Error = errText
	return j, nil
}

// ProcessJobs claims queued jobs (and stale running jobs) and runs them.
func (s *Store) ProcessJobs(ctx context.Context, limit int) (int, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	now := s.now()
	var processed int
	for i := 0; i < limit; i++ {
		var jobID, channelID string
		err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
			// Pick a candidate first: the claim UPDATE must not run when no job
			// is queued, because the statement-level pay_events trigger fires on
			// a zero-row UPDATE too (idle 5s ticks would notify every console).
			var candidate string
			serr := tx.QueryRow(ctx, `
				SELECT id::text FROM pay_jobs
				 WHERE status = 'queued' OR (status = 'running' AND started_at < $1)
				 ORDER BY created_at
				 LIMIT 1
				 FOR UPDATE SKIP LOCKED`, now.Add(-10*time.Minute)).Scan(&candidate)
			if errors.Is(serr, pgx.ErrNoRows) {
				return errNoJob
			}
			if serr != nil {
				return errInternal("读取待处理任务失败")
			}
			if err := tx.QueryRow(ctx, `
				UPDATE pay_jobs
				   SET status = 'running', started_at = $2
				 WHERE id = $1::uuid
				RETURNING id::text, COALESCE(channel_id::text, '')`, candidate, now).Scan(&jobID, &channelID); err != nil {
				return errInternal("领取任务失败")
			}
			return nil
		})
		if errors.Is(err, errNoJob) {
			return processed, nil
		}
		if err != nil {
			return processed, err
		}
		var scanErr error
		if channelID == "" {
			scanErr = errNotFound("渠道")
		} else {
			_, scanErr = s.scanChannelNow(ctx, channelID)
		}
		finish := s.now()
		if scanErr != nil {
			msg := truncateRunes(providerErrorSummary(scanErr), 300)
			if msg == "" {
				msg = "查账失败"
			}
			if ferr := s.finishJob(ctx, jobID, channelID, "failed", finish, map[string]any{"jobId": jobID, "channelId": channelID, "reason": msg}); ferr != nil {
				return processed, ferr
			}
		} else {
			if ferr := s.finishJob(ctx, jobID, channelID, "done", finish, map[string]any{"jobId": jobID, "channelId": channelID}); ferr != nil {
				return processed, ferr
			}
		}
		processed++
	}
	return processed, nil
}

// finishJob writes the terminal job state and its audit row in one tx.
func (s *Store) finishJob(ctx context.Context, jobID, channelID, status string, finish time.Time, meta map[string]any) error {
	eventType := "pay.job.completed"
	summary := "手动查账完成"
	severity := audit.SeverityInfo
	if status == "failed" {
		eventType = "pay.job.failed"
		summary = "手动查账失败"
		severity = audit.SeverityWarning
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var errArg any
		if status == "failed" {
			errArg = meta["reason"]
		}
		if _, err := tx.Exec(ctx, `UPDATE pay_jobs SET status = $2, finished_at = $3, error = $4 WHERE id = $1::uuid`, jobID, status, finish, errArg); err != nil {
			return errInternal("回写任务状态失败")
		}
		return s.auditTx(ctx, tx, SystemActor(), eventType, summary, "pay_job", jobID, severity, meta)
	})
}

var errNoJob = errors.New("pay: no job")

// ---------------------------------------------------------------------------
// channel scan
// ---------------------------------------------------------------------------

// ledgerProvider builds the adapter for a channel config.
func (s *Store) ledgerProvider(cfg ChannelConfig) (LedgerProvider, error) {
	if s.NewLedgerProvider != nil {
		return s.NewLedgerProvider(cfg)
	}
	return NewAlipayClient(cfg, s.AllowLocalhostCallbacks)
}

// scanChannelNow scans one channel immediately: query provider ledger pages,
// upsert entries, update channel health + backoff state, and run matching.
// Returns the number of new/updated entries and the first error (if any).
func (s *Store) scanChannelNow(ctx context.Context, channelID string) (int, error) {
	if !isUUID(channelID) {
		return 0, errNotFound("渠道")
	}
	var kind, status string
	var sealed []byte
	var metaRaw string
	var lastScanAt *time.Time
	var payWindow int
	err := s.pool.QueryRow(ctx, `
		SELECT kind, status, sealed_config, config_meta::text, last_scan_at, pay_window_seconds
		  FROM pay_channels WHERE id = $1::uuid`, channelID).Scan(&kind, &status, &sealed, &metaRaw, &lastScanAt, &payWindow)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errNotFound("渠道")
	}
	if err != nil {
		return 0, errInternal("读取渠道失败")
	}
	if status != ChannelStatusActive {
		return 0, newError(CodeChannelUnavailable, 422, "渠道未启用")
	}
	if kind != ChannelKindStaticQRAlipay {
		return 0, errNotImplemented("渠道类型暂未实现")
	}
	plain, err := open(s.key, sealed, aadChannel(channelID, "config"))
	if err != nil {
		return 0, err
	}
	var cfg ChannelConfig
	if derr := json.Unmarshal(plain, &cfg); derr != nil {
		return 0, errInternal("解析渠道配置失败")
	}
	provider, err := s.ledgerProvider(cfg)
	if err != nil {
		s.recordScanFailure(ctx, channelID, metaRaw, 0, providerErrorSummary(err), providerErrorKind(err), false)
		return 0, err
	}

	now := s.now()
	windowStart := now.Add(-5 * time.Minute)
	if lastScanAt != nil {
		windowStart = lastScanAt.Add(-scanOverlapWindow)
	}
	queryEnd := now
	entries := make([]EntryInput, 0)
	pageNo := 1
	pageSize := AlipayDefaultPageSize
	var scanErr error
	for pageNo <= alipayMaxPageCap {
		page, qerr := provider.QueryPage(ctx, LedgerQueryRequest{
			StartTime: formatCST(windowStart),
			EndTime:   formatCST(queryEnd),
			PageNo:    pageNo,
			PageSize:  pageSize,
		})
		if qerr != nil {
			scanErr = qerr
			break
		}
		if len(page.Entries) > pageSize*20 {
			// Guard against a misbehaving provider returning unbounded rows.
			break
		}
		for _, e := range page.Entries {
			rawRef := map[string]any{}
			for k, v := range e.RawRef {
				rawRef[k] = v
			}
			entries = append(entries, EntryInput{
				ExternalTxnID: e.ProviderEntryID,
				AmountCents:   e.AmountCents,
				OccurredAt:    e.OccurredAt,
				Direction:     e.Direction,
				Payer:         e.Payer,
				Memo:          e.Memo,
				RawRef:        rawRef,
			})
		}
		if !page.HasMore || len(page.Entries) == 0 {
			break
		}
		pageSize = page.PageSize
		pageNo++
	}
	if scanErr != nil {
		retryable := ProviderErrorRetryable(scanErr)
		s.recordScanFailure(ctx, channelID, metaRaw, 0, providerErrorSummary(scanErr), providerErrorKind(scanErr), retryable)
		return 0, scanErr
	}
	upserted, uerr := s.UpsertChannelEntries(ctx, channelID, entries, now)
	if uerr != nil {
		s.recordScanFailure(ctx, channelID, metaRaw, 0, "entry_upsert_failed", "internal", true)
		return 0, uerr
	}
	if err := s.recordScanSuccess(ctx, channelID, metaRaw, len(upserted), now); err != nil {
		return len(upserted), err
	}
	if _, merr := s.MatchEntries(ctx, channelID); merr != nil {
		return len(upserted), merr
	}
	return len(upserted), nil
}

// recordScanSuccess updates health columns and schedules the next scan.
func (s *Store) recordScanSuccess(ctx context.Context, channelID, metaRaw string, count int, now time.Time) error {
	meta := map[string]any{}
	if metaRaw != "" {
		_ = json.Unmarshal([]byte(metaRaw), &meta)
	}
	var interval int
	if err := s.pool.QueryRow(ctx, `SELECT scan_interval_seconds FROM pay_channels WHERE id = $1::uuid`, channelID).Scan(&interval); err != nil {
		return errInternal("读取渠道失败")
	}
	if interval < 1 {
		interval = defaultScanIntervalSeconds
	}
	meta["scan_failures"] = 0
	meta["scan_next_at"] = now.Add(time.Duration(interval) * time.Second).UTC().Format(time.RFC3339Nano)
	meta["lastScanErrorKind"] = ""
	metaJSON, _ := json.Marshal(meta)
	if _, err := s.pool.Exec(ctx, `
		UPDATE pay_channels
		   SET config_meta = $2::jsonb, last_scan_at = $3, last_scan_ok = true, last_scan_error = NULL,
		       last_scan_attempt_at = $3
		 WHERE id = $1::uuid`, channelID, string(metaJSON), now); err != nil {
		return errInternal("更新渠道健康状态失败")
	}
	// Audit summary (no secrets).
	s.recordFailureAuditQuiet(ctx, SystemActor(), "pay.channel.checked", "定时查账成功", "pay_channel", channelID, audit.SeverityInfo, map[string]any{
		"channelId": channelID, "entries": count, "ok": true,
	})
	return nil
}

// recordScanFailure records health + backoff state. Retryable errors use
// exponential backoff capped at 15m; non-retryable errors cool down 15m.
func (s *Store) recordScanFailure(ctx context.Context, channelID, metaRaw string, count int, summary, kind string, retryable bool) {
	meta := map[string]any{}
	if metaRaw != "" {
		_ = json.Unmarshal([]byte(metaRaw), &meta)
	}
	failures := channelScanFailures(meta) + 1
	var delay time.Duration
	if retryable {
		delay = scanIntervalBackoff(failures)
	} else {
		delay = scanLongCooldown
	}
	now := s.now()
	meta["scan_failures"] = failures
	meta["scan_next_at"] = now.Add(delay).UTC().Format(time.RFC3339Nano)
	meta["lastScanErrorKind"] = kind
	metaJSON, _ := json.Marshal(meta)
	_, _ = s.pool.Exec(ctx, `
		UPDATE pay_channels
		   SET config_meta = $2::jsonb, last_scan_ok = false, last_scan_error = $3, last_scan_attempt_at = $4
		 WHERE id = $1::uuid`, channelID, string(metaJSON), truncateRunes(summary, 300), now)
	s.recordFailureAuditQuiet(ctx, SystemActor(), "pay.channel.checked", "定时查账失败", "pay_channel", channelID, audit.SeverityWarning, map[string]any{
		"channelId": channelID, "ok": false, "errorKind": kind, "retryable": retryable, "failures": failures,
	})
}

func scanIntervalBackoff(failures int) time.Duration {
	base := 30 * time.Second
	shift := failures - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 10 {
		shift = 10
	}
	d := base << shift
	if d > scanBackoffMax {
		d = scanBackoffMax
	}
	return d
}

func (s *Store) recordFailureAuditQuiet(ctx context.Context, actor Actor, eventType, summary, targetKind, targetID, severity string, meta map[string]any) {
	_ = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return s.auditTx(ctx, tx, actor, eventType, summary, targetKind, targetID, severity, meta)
	})
}

// dueChannels lists active channels whose next scan time has arrived.
func (s *Store) dueChannels(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, scan_interval_seconds, config_meta::text, last_scan_attempt_at
		  FROM pay_channels
		 WHERE status = 'active'
		 ORDER BY last_scan_attempt_at NULLS FIRST, id`)
	if err != nil {
		return nil, errInternal("读取待查渠道失败")
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id, metaRaw string
		var interval int
		var lastAttempt *time.Time
		if err := rows.Scan(&id, &interval, &metaRaw, &lastAttempt); err != nil {
			return nil, errInternal("读取待查渠道失败")
		}
		meta := map[string]any{}
		if metaRaw != "" {
			_ = json.Unmarshal([]byte(metaRaw), &meta)
		}
		if next, ok := channelScanNextAt(meta); ok && next.After(now) {
			continue
		}
		if interval <= 0 {
			interval = defaultScanIntervalSeconds
		}
		if lastAttempt == nil || now.Sub(*lastAttempt) >= time.Duration(interval)*time.Second {
			out = append(out, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取待查渠道失败")
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Scheduler
// ---------------------------------------------------------------------------

// Scheduler runs the periodic PAY background loop (leaded by pay_scheduler_leases).
type Scheduler struct {
	Store        *Store
	LeaseName    string
	Holder       string
	TTL          time.Duration
	Interval     time.Duration
	ScanLimit    int
	MatchLimit   int
	DeliverLimit int
	Logf         func(format string, args ...any)
}

// NewScheduler builds a Scheduler with defaults (lease TTL 30s, tick 5s).
func NewScheduler(store *Store) *Scheduler {
	return &Scheduler{
		Store:        store,
		LeaseName:    schedulerLeaseName,
		Holder:       LeaseHolder(),
		TTL:          schedulerLeaseTTL,
		Interval:     schedulerTick,
		ScanLimit:    10,
		MatchLimit:   50,
		DeliverLimit: 20,
	}
}

// Start runs the loop until ctx is cancelled. It blocks; callers run it in a
// goroutine.
func (sch *Scheduler) Start(ctx context.Context) {
	ticker := time.NewTicker(sch.Interval)
	defer ticker.Stop()
	for {
		if err := sch.RunOnce(ctx); err != nil && sch.Logf != nil {
			sch.Logf("pay scheduler tick: %v", err)
		}
		select {
		case <-ctx.Done():
			_ = sch.Store.ReleaseLease(context.Background(), sch.LeaseName, sch.Holder)
			return
		case <-ticker.C:
		}
	}
}

// RunOnce performs one scheduler tick if this process holds the lease:
// renew lease, process manual jobs, expire orders, scan due channels, match
// unassigned entries, deliver webhooks, clean expired nonces.
func (sch *Scheduler) RunOnce(ctx context.Context) error {
	if sch.Store == nil {
		return errInvalid("调度器缺少存储")
	}
	ok, err := sch.Store.AcquireLease(ctx, sch.LeaseName, sch.Holder, sch.TTL)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	// Manual jobs first (operator-requested scans).
	if _, err := sch.Store.ProcessJobs(ctx, 10); err != nil && sch.Logf != nil {
		sch.Logf("pay jobs: %v", err)
	}
	if _, err := sch.Store.ExpireOrders(ctx, 200); err != nil && sch.Logf != nil {
		sch.Logf("pay expire: %v", err)
	}
	channels, err := sch.Store.dueChannels(ctx, sch.Store.now())
	if err != nil {
		return err
	}
	for i, channelID := range channels {
		if i >= sch.ScanLimit {
			break
		}
		_, _ = sch.Store.scanChannelNow(ctx, channelID)
	}
	// Match any remaining unassigned entries on active channels (e.g. after restart).
	if sch.MatchLimit > 0 {
		activeRows, err := sch.Store.pool.Query(ctx, `SELECT id::text FROM pay_channels WHERE status = 'active' ORDER BY id LIMIT $1`, sch.MatchLimit)
		if err == nil {
			var ids []string
			for activeRows.Next() {
				var id string
				if activeRows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			activeRows.Close()
			for _, id := range ids {
				if _, err := sch.Store.MatchEntries(ctx, id); err != nil && sch.Logf != nil {
					sch.Logf("pay match %s: %v", id, err)
				}
			}
		}
	}
	if _, err := sch.Store.ProcessDueDeliveries(ctx, sch.DeliverLimit, sch.Holder); err != nil && sch.Logf != nil {
		sch.Logf("pay deliveries: %v", err)
	}
	if _, err := sch.Store.CleanupNonces(ctx); err != nil && sch.Logf != nil {
		sch.Logf("pay nonces: %v", err)
	}
	return nil
}
