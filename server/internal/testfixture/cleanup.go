package testfixture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// Cleanup removes every trace of a fixture run, idempotently and safely under
// concurrency:
//
//  1. Claim the run: a session advisory lock keyed on the run id serialises
//     cleaners across processes; the row then moves active|failed -> cleaning.
//     Already-cleaned runs return success with zero counts. While another
//     cleaner holds the lock the caller waits (bounded); if the cleanup does
//     not finish in time it answers retryable.
//  2. Phase A (mail engine safety): every non-deleted mailbox owned by a run
//     account is soft-deleted, its aliases deleted and a mail_jobs 'delete' job
//     enqueued. When the mail service is configured the reconciler is driven
//     (bounded loop) until the delete jobs are 'done'. A mailbox that ever had
//     a provider_account_id (or while the mail service is configured) MUST NOT
//     be deleted — nor may its account be deleted — before that confirmation:
//     returning early with a retryable error prevents orphan Stalwart engine
//     accounts. When no mail service is configured and a mailbox has no
//     provider id yet no engine account can exist, so its address rows and
//     mailbox row are removed directly and cleanup never hangs.
//     The run stays 'cleaning' when the engine is not drained yet, so a later
//     retry (which re-acquires the lock) picks it up again.
//  3. Phase B: delete the run accounts (cascades credentials/tokens/grants/
//     attributes/sessions/chat sessions/attachments/account_emails). FK
//     RESTRICT references (orgs.owner_account_id / pay apps) are outside the
//     fixture contract and surface as a readable failure; the run stays
//     'failed' with accounts kept for retry after the reference is cleared.
//  4. Remove fixture-generated audit noise (rows whose account_id OR target_id
//     is a run account, mailbox, token or attachment id) and write ONE summary
//     audit fact test_fixture.run.cleanup. Finally mark the run 'cleaned'
//     (cleaned_at set, row kept for history).
//
// Non-retryable failures mark the run 'failed' with the error text, keep the
// accounts for retry, and write one test_fixture.run.cleanup.fail audit fact.
func Cleanup(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, actor Actor, runID string, opts Options) (*CleanupResult, *apierr.Error) {
	if pool == nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "数据库未配置")
	}
	runID = strings.TrimSpace(runID)
	if !uuidLike(runID) {
		return nil, runNotFound()
	}

	// Acquire the run's advisory lock (wait bounded so a concurrent caller can
	// report the finished result instead of failing).
	conn, lockErr := pool.Acquire(ctx)
	if lockErr != nil {
		return nil, databaseError(lockErr)
	}
	locked := false
	defer func() {
		if locked {
			unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, advisoryKey(runID))
		}
		conn.Release()
	}()
	deadline := time.Now().Add(opts.cleanupWait())
	for {
		var got bool
		if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, advisoryKey(runID)).Scan(&got); err != nil {
			return nil, databaseError(err)
		}
		if got {
			locked = true
			break
		}
		if time.Now().After(deadline) {
			// Not cleaned by the other caller within the bound: report what we
			// can observe (cleaned => idempotent success, otherwise retryable).
			state, _, _, loadErr := loadRunState(ctx, pool, runID)
			if loadErr != nil {
				if errors.Is(loadErr, pgx.ErrNoRows) {
					return nil, runNotFound()
				}
				return nil, databaseError(loadErr)
			}
			if state == StateCleaned {
				return alreadyCleaned(runID), nil
			}
			return nil, cleanupRetryable("另一清理任务正在进行，请稍后重试")
		}
		if sleepErr := sleepCtx(ctx, 150*time.Millisecond); sleepErr != nil {
			return nil, databaseError(sleepErr)
		}
	}

	// Load the run row under the lock.
	var state, runErr string
	var metaRaw json.RawMessage
	if err := conn.QueryRow(ctx, `SELECT state, error, meta FROM test_fixture_runs WHERE id = $1::uuid FOR UPDATE`, runID).
		Scan(&state, &runErr, &metaRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, runNotFound()
		}
		return nil, databaseError(err)
	}
	switch state {
	case StateCleaned:
		return alreadyCleaned(runID), nil
	case StateActive, StateFailed, StateCleaning:
		// active/failed are fresh claims; cleaning means a previous cleaner
		// returned retryable (engine not drained) or crashed. We hold the lock,
		// so nobody else is actively cleaning it right now: resume.
	default:
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "夹具运行状态不支持清理")
	}

	now := opts.now()
	// Mark the claim and record cleaningSince (a retry keeps the original
	// cleaningSince; the janitor never sweeps cleaning rows).
	meta := parseRunMeta(metaRaw)
	if meta.CleaningSince == nil {
		t := now.UTC()
		meta.CleaningSince = &t
	}
	updatedMeta, marshalErr := json.Marshal(meta)
	if marshalErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "序列化夹具元数据失败")
	}
	if _, execErr := conn.Exec(ctx, `
		UPDATE test_fixture_runs SET state = 'cleaning', error = '', meta = $2::jsonb WHERE id = $1::uuid`,
		runID, string(updatedMeta)); execErr != nil {
		return nil, databaseError(execErr)
	}

	result, cleanupErr := runCleanupClaimed(ctx, pool, mailSvc, actor, runID, now, opts)
	if cleanupErr != nil {
		markCleanupFailed(ctx, pool, actor, runID, cleanupErr)
		return nil, cleanupErr
	}
	return result, nil
}

func alreadyCleaned(runID string) *CleanupResult {
	return &CleanupResult{RunID: runID, State: StateCleaned}
}

func advisoryKey(runID string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("testfixture:run:" + runID))
	return int64(h.Sum64())
}

// runCleanupClaimed performs the two-phase cleanup for a claimed run.
func runCleanupClaimed(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, actor Actor, runID string, now time.Time, opts Options) (*CleanupResult, *apierr.Error) {
	mailEnabled := mailSvc != nil && mailSvc.Enabled()

	accountIDs := make([]string, 0, 8)
	rows, err := pool.Query(ctx, `SELECT account_id::text FROM test_fixture_accounts WHERE run_id = $1::uuid ORDER BY account_key`, runID)
	if err != nil {
		return nil, databaseError(err)
	}
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			rows.Close()
			return nil, databaseError(scanErr)
		}
		accountIDs = append(accountIDs, id)
	}
	rows.Close()
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, databaseError(rowsErr)
	}

	// Candidates: every still-live mailbox of the run, plus already-soft-deleted
	// ones whose delete job is not 'done' yet (a previous cleanup attempt
	// returned retryable before the engine confirmed destruction). A mailbox
	// already deleted with a done delete job is settled and stays out.
	type runMailbox struct {
		id       string
		address  string
		provider *string
		status   string
	}
	mailboxes := []runMailbox{}
	if len(accountIDs) > 0 {
		boxRows, boxErr := pool.Query(ctx, `
			SELECT m.id::text, m.address, m.provider_account_id, m.status
			FROM mailboxes m
			WHERE m.owner_account_id = ANY($1::uuid[])
			  AND (
			    m.status <> 'deleted'
			    OR NOT EXISTS (
			      SELECT 1 FROM mail_jobs j
			      WHERE j.mailbox_id = m.id AND j.action = 'delete' AND j.status = 'done'
			    )
			  )
			ORDER BY m.created_at`, accountIDs)
		if boxErr != nil {
			return nil, databaseError(boxErr)
		}
		for boxRows.Next() {
			var m runMailbox
			if scanErr := boxRows.Scan(&m.id, &m.address, &m.provider, &m.status); scanErr != nil {
				boxRows.Close()
				return nil, databaseError(scanErr)
			}
			mailboxes = append(mailboxes, m)
		}
		boxRows.Close()
		if boxRowsErr := boxRows.Err(); boxRowsErr != nil {
			return nil, databaseError(boxRowsErr)
		}
	}

	// Phase A: soft-delete mailboxes + aliases and enqueue delete jobs.
	needsEngineDelete := make([]string, 0, len(mailboxes))
	mailboxesDeleted := 0
	if len(mailboxes) > 0 {
		tx, beginErr := pool.Begin(ctx)
		if beginErr != nil {
			return nil, databaseError(beginErr)
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		for _, box := range mailboxes {
			if box.status != "deleted" {
				if _, execErr := tx.Exec(ctx, `
					UPDATE mailboxes SET status='deleted', suspended_by_ban=false, updated_at=now()
					WHERE id=$1::uuid`, box.id); execErr != nil {
					return nil, databaseError(execErr)
				}
				if _, execErr := tx.Exec(ctx, `
					UPDATE mail_aliases SET status='deleted', updated_at=now()
					WHERE mailbox_id=$1::uuid AND status='active'`, box.id); execErr != nil {
					return nil, databaseError(execErr)
				}
				// Enqueue the delete job unconditionally: the reconciler treats a
				// missing provider id as "look up by local part" and is idempotent.
				if _, execErr := tx.Exec(ctx, `
					INSERT INTO mail_jobs (action, mailbox_id) VALUES ('delete', $1::uuid)
					ON CONFLICT DO NOTHING`, box.id); execErr != nil {
					return nil, databaseError(execErr)
				}
			}
			if mailEnabled || box.provider != nil {
				// The engine account may exist (or the mail service will drive the
				// delete job): its destruction must be confirmed before the account
				// is deleted (Phase A.2).
				needsEngineDelete = append(needsEngineDelete, box.id)
				mailboxesDeleted++
			} else {
				// No mail service and no engine account: a delete job would never
				// run in this process, so release the address and remove the row now.
				if _, execErr := tx.Exec(ctx, `
					UPDATE mail_addresses SET status='deleted', updated_at=now()
					WHERE status='active' AND (
					  (owner_kind='mailbox' AND owner_id=$1::uuid)
					  OR (owner_kind='alias' AND owner_id IN (SELECT id FROM mail_aliases WHERE mailbox_id=$1::uuid))
					)`, box.id); execErr != nil {
					return nil, databaseError(execErr)
				}
				if _, execErr := tx.Exec(ctx, `DELETE FROM mail_jobs WHERE mailbox_id=$1::uuid`, box.id); execErr != nil {
					return nil, databaseError(execErr)
				}
				if _, execErr := tx.Exec(ctx, `DELETE FROM mailboxes WHERE id=$1::uuid`, box.id); execErr != nil {
					return nil, databaseError(execErr)
				}
				mailboxesDeleted++
			}
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return nil, databaseError(commitErr)
		}
	}

	// Phase A.2: drive the reconciler until engine deletions are confirmed.
	if len(needsEngineDelete) > 0 {
		if mailSvc == nil || !mailSvc.Enabled() {
			// Provider-backed mailbox without a mail service: never delete the
			// account while the engine account may still be alive.
			return nil, cleanupRetryable(fmt.Sprintf(
				"本 run 有 %d 个带邮件引擎账号的邮箱，但当前邮件服务未启用；为避免孤儿引擎账号暂不删除账号，请启用邮件服务后重试", len(needsEngineDelete)))
		}
		if apiErr := waitMailDeletesDrained(ctx, pool, mailSvc, needsEngineDelete, opts); apiErr != nil {
			return nil, apiErr
		}
	}

	// Phase B: delete run accounts + fixture audit noise + summary audit + mark
	// cleaned, all in one transaction.
	tx, beginErr := pool.Begin(ctx)
	if beginErr != nil {
		return nil, databaseError(beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := sqlcgen.New(tx)

	accountsDeleted := 0
	auditRowsRemoved := 0
	if len(accountIDs) > 0 {
		// Collect token + attachment ids belonging to the run so fixture audit
		// rows keyed on them (token.create, agent.attachment.*) are removed too.
		targetIDs := make([]string, 0, len(accountIDs)+len(mailboxes)+8)
		targetIDs = append(targetIDs, accountIDs...)
		for _, box := range mailboxes {
			targetIDs = append(targetIDs, box.id)
		}
		tokRows, tokErr := tx.Query(ctx, `SELECT id::text FROM api_tokens WHERE account_id = ANY($1::uuid[])`, accountIDs)
		if tokErr != nil {
			return nil, databaseError(tokErr)
		}
		for tokRows.Next() {
			var id string
			if scanErr := tokRows.Scan(&id); scanErr != nil {
				tokRows.Close()
				return nil, databaseError(scanErr)
			}
			targetIDs = append(targetIDs, id)
		}
		tokRows.Close()
		if rowsErr := tokRows.Err(); rowsErr != nil {
			return nil, databaseError(rowsErr)
		}
		attRows, attErr := tx.Query(ctx, `
			SELECT id::text FROM agent_attachments
			WHERE agent_account_id = ANY($1::uuid[]) OR mentor_account_id = ANY($1::uuid[])`, accountIDs)
		if attErr != nil {
			return nil, databaseError(attErr)
		}
		for attRows.Next() {
			var id string
			if scanErr := attRows.Scan(&id); scanErr != nil {
				attRows.Close()
				return nil, databaseError(scanErr)
			}
			targetIDs = append(targetIDs, id)
		}
		attRows.Close()
		if rowsErr := attRows.Err(); rowsErr != nil {
			return nil, databaseError(rowsErr)
		}

		delAudit, execErr := tx.Exec(ctx, `
			DELETE FROM audit_events
			WHERE account_id = ANY($1::uuid[])
			   OR target_id = ANY($2::text[])`, accountIDs, targetIDs)
		if execErr != nil {
			return nil, databaseError(execErr)
		}
		auditRowsRemoved = int(delAudit.RowsAffected())

		delAccounts, execErr := tx.Exec(ctx, `DELETE FROM accounts WHERE id = ANY($1::uuid[])`, accountIDs)
		if execErr != nil {
			if isRestrictViolation(execErr) {
				return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
					"夹具账号仍被外部数据引用（如 orgs/pay），无法删除").
					WithHint("夹具不创建 orgs/pay；请先解除引用后重试清理").
					WithDetails(apierr.Detail{Message: truncateRunes(execErr.Error(), 300)})
			}
			return nil, databaseError(execErr)
		}
		accountsDeleted = int(delAccounts.RowsAffected())
	}

	// One summary cleanup audit (no secrets).
	targetRun := runID
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  actorName(actor),
		EventType:  AuditRunCleanup,
		Summary:    audit.Summary(AuditRunCleanup, ""),
		Severity:   audit.SeverityInfo,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		TargetKind: "test_fixture",
		TargetID:   &targetRun,
		Meta: map[string]any{
			"runId":            runID,
			"fixtureRunId":     runID,
			"accountsDeleted":  accountsDeleted,
			"mailboxesDeleted": mailboxesDeleted,
			"auditRowsRemoved": auditRowsRemoved,
			"state":            StateCleaned,
		},
	}); auditErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "写入夹具清理审计失败，已回滚")
	}

	// Mark cleaned; keep the row for history and store final counts in meta.
	meta := parseRunMetaFromTx(ctx, tx, runID)
	meta.CleaningSince = nil
	meta.Cleanup = &runMetaClean{
		AccountsDeleted:  accountsDeleted,
		MailboxesDeleted: mailboxesDeleted,
		AuditRowsRemoved: auditRowsRemoved,
	}
	finalMeta, marshalErr := json.Marshal(meta)
	if marshalErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "序列化夹具元数据失败")
	}
	if _, execErr := tx.Exec(ctx, `
		UPDATE test_fixture_runs SET state='cleaned', cleaned_at=$2, error='', meta=$3::jsonb WHERE id=$1::uuid`,
		runID, now, string(finalMeta)); execErr != nil {
		return nil, databaseError(execErr)
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, databaseError(commitErr)
	}
	return &CleanupResult{
		RunID:            runID,
		State:            StateCleaned,
		AccountsDeleted:  accountsDeleted,
		MailboxesDeleted: mailboxesDeleted,
		AuditRowsRemoved: auditRowsRemoved,
	}, nil
}

// waitMailDeletesDrained drives the mail reconciler in a bounded loop until
// every mailbox in ids has its delete job 'done'. Failed delete jobs are
// requeued a bounded number of times so a transient engine error self-heals;
// if the bound expires a retryable error is returned and the run stays
// 'cleaning' (accounts are NOT deleted — no orphan engine accounts).
func waitMailDeletesDrained(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, ids []string, opts Options) *apierr.Error {
	timeout := opts.reconcileTimeout()
	poll := opts.reconcilePoll()
	deadline := time.Now().Add(timeout)
	for {
		// Re-arm delete jobs BEFORE the pass so a transient engine error
		// self-heals within the bounded loop: failed jobs are requeued, and
		// pending jobs pushed out by the reconciler's backoff (a failed attempt
		// schedules +1 minute) become due immediately for THIS run's mailboxes.
		if _, retryErr := pool.Exec(ctx, `
			UPDATE mail_jobs
			SET status='pending', attempts=0, next_attempt_at=now(), last_error=NULL, updated_at=now()
			WHERE action = 'delete' AND mailbox_id = ANY($1::uuid[])
			  AND (status = 'failed' OR (status = 'pending' AND next_attempt_at > now()))`, ids); retryErr != nil {
			return databaseError(retryErr)
		}
		mailSvc.ReconcileOnce(ctx)

		var pending, failed int
		if err := pool.QueryRow(ctx, `
			SELECT
			  count(*) FILTER (
			    WHERE m.id IS NOT NULL AND m.status = 'deleted'
			      AND NOT EXISTS (
			        SELECT 1 FROM mail_jobs j
			        WHERE j.mailbox_id = m.id AND j.action = 'delete' AND j.status = 'done'
			      )
			  ),
			  count(*) FILTER (
			    WHERE EXISTS (
			      SELECT 1 FROM mail_jobs j
			      WHERE j.mailbox_id = m.id AND j.action = 'delete' AND j.status = 'failed'
			    )
			  )
			FROM (SELECT unnest($1::uuid[]) AS id) req
			LEFT JOIN mailboxes m ON m.id = req.id`, ids).Scan(&pending, &failed); err != nil {
			return databaseError(err)
		}
		if pending == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			reason := fmt.Sprintf("等待邮件引擎销毁账号超时（仍有 %d 个邮箱的 delete 作业未完成）", pending)
			if failed > 0 {
				reason = fmt.Sprintf("邮件引擎删除作业失败（%d 个），未确认销毁前不删除账号", failed)
			}
			return cleanupRetryable(reason + "；run 保持 cleaning，请稍后重试清理")
		}
		if sleepErr := sleepCtx(ctx, poll); sleepErr != nil {
			return databaseError(sleepErr)
		}
	}
}

func cleanupRetryable(message string) *apierr.Error {
	if strings.TrimSpace(message) == "" {
		message = "清理尚未完成，请稍后重试"
	}
	return apierr.New(http.StatusConflict, apierr.CodeConflict, message).
		WithHint("run 保持 cleaning 状态，清理可重试；未确认邮件引擎账号销毁前不会删除账号").
		WithDetailsObject(map[string]any{"retryable": true})
}

// markCleanupFailed records a cleanup failure on the run. Retryable failures
// (mail engine not drained) keep the run in 'cleaning' so a later call resumes;
// other failures move it to 'failed' and write one cleanup.fail audit fact.
func markCleanupFailed(ctx context.Context, pool *pgxpool.Pool, actor Actor, runID string, failure *apierr.Error) {
	msg := truncateRunes(failure.Message, 500)
	retryable := false
	if details, ok := failure.Details.(map[string]any); ok {
		if flag, ok := details["retryable"].(bool); ok {
			retryable = flag
		}
	}
	_, _ = pool.Exec(ctx, `
		UPDATE test_fixture_runs
		SET state = CASE WHEN $2 THEN 'cleaning' ELSE 'failed' END,
		    error = $3
		WHERE id = $1::uuid AND state = 'cleaning'`, runID, retryable, msg)
	if retryable {
		// Expected "not drained yet" state: the run error already carries the
		// reason; auditing every poll would flood the audit log.
		return
	}
	_ = audit.Insert(ctx, sqlcgen.New(pool), audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  actorName(actor),
		EventType:  AuditRunCleanupFail,
		Summary:    audit.Summary(AuditRunCleanupFail, ""),
		Severity:   audit.SeverityWarning,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		TargetKind: "test_fixture",
		TargetID:   &runID,
		Result:     audit.ResultFailed,
		Meta: map[string]any{
			"runId": runID, "fixtureRunId": runID, "error": truncateRunes(failure.Message, 200),
		},
	})
}

// CleanupExpired sweeps runs that are active|failed, auto_cleanup=true and
// expired (expires_at < now), cleaning each through Cleanup. Individual failures
// are collected and left for retry; real accounts are never touched. It is a
// pure function of the database state (the background janitor only calls it on
// a ticker), so tests drive it directly.
func CleanupExpired(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, opts Options) (*ExpiredResult, *apierr.Error) {
	if pool == nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "数据库未配置")
	}
	now := opts.now()
	limit := opts.sweepLimit()
	rows, err := pool.Query(ctx, `
		SELECT id::text
		FROM test_fixture_runs
		WHERE state IN ('active', 'failed')
		  AND auto_cleanup = true
		  AND expires_at IS NOT NULL
		  AND expires_at < $1
		ORDER BY expires_at
		LIMIT $2`, now, limit)
	if err != nil {
		return nil, databaseError(err)
	}
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			rows.Close()
			return nil, databaseError(scanErr)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, databaseError(rowsErr)
	}
	result := &ExpiredResult{Scanned: len(ids)}
	for _, id := range ids {
		if _, cleanErr := Cleanup(ctx, pool, mailSvc, SystemActor(), id, opts); cleanErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, id+": "+cleanErr.Message)
			continue
		}
		result.Cleaned++
	}
	return result, nil
}

// StartJanitor runs the TTL janitor loop until ctx is cancelled: every
// interval it calls CleanupExpired and logs the outcome (errors are logged and
// left for retry; a failing run never stops the loop). It is started by
// `hive serve` alongside the mail reconciler only when fixtures are enabled.
func StartJanitor(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, interval time.Duration, opts Options, logf func(msg string, args ...any)) {
	if pool == nil {
		return
	}
	if interval <= 0 {
		interval = 60 * time.Second
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			result, apiErr := CleanupExpired(sweepCtx, pool, mailSvc, opts)
			cancel()
			if apiErr != nil {
				logf("test fixture janitor sweep failed", "error", apiErr.Message)
				continue
			}
			if result.Cleaned > 0 || result.Failed > 0 {
				logf("test fixture janitor completed", "scanned", result.Scanned, "cleaned", result.Cleaned, "failed", result.Failed)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func uuidLike(raw string) bool {
	if len(raw) != 36 {
		return false
	}
	for i, r := range raw {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				return false
			}
		}
	}
	return true
}

func parseRunMeta(raw json.RawMessage) runMeta {
	var meta runMeta
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &meta)
	}
	return meta
}

func loadRunState(ctx context.Context, pool *pgxpool.Pool, runID string) (string, *time.Time, json.RawMessage, error) {
	var state string
	var cleanedAt *time.Time
	var meta json.RawMessage
	err := pool.QueryRow(ctx, `SELECT state, cleaned_at, meta FROM test_fixture_runs WHERE id = $1::uuid`, runID).
		Scan(&state, &cleanedAt, &meta)
	return state, cleanedAt, meta, err
}

func parseRunMetaFromTx(ctx context.Context, tx pgx.Tx, runID string) runMeta {
	var raw json.RawMessage
	if err := tx.QueryRow(ctx, `SELECT meta FROM test_fixture_runs WHERE id = $1::uuid`, runID).Scan(&raw); err != nil {
		return runMeta{}
	}
	return parseRunMeta(raw)
}
