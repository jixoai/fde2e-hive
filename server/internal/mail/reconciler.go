package mail

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// Actor is the audit identity for a control-plane write.
type Actor struct {
	AccountID *string
	Name      string
	IP        *string
	UserAgent *string
}

// CreateMailboxParams is one admin/scan mailbox creation.
type CreateMailboxParams struct {
	OwnerType      string
	OwnerAccountID *string
	OwnerRef       *string
	LocalPart      string
	DisplayName    string
	QuotaBytes     int64
	CreatedBy      *string
	Actor          Actor
}

// UpdateMailboxParams is an admin patch.
type UpdateMailboxParams struct {
	ID          string
	DisplayName *string
	QuotaBytes  *int64
	Status      *string
	Actor       Actor
}

// CreateAliasParams creates a receive-only address.
type CreateAliasParams struct {
	MailboxID string
	Address   string
	CreatedBy *string
	Actor     Actor
}

// HealthStatus is returned by the admin health endpoint.
type HealthStatus struct {
	Enabled         bool   `json:"enabled"`
	EngineOK        bool   `json:"engineOk"`
	EngineError     string `json:"engineError,omitempty"`
	MXHost          string `json:"mxHost,omitempty"`
	MXError         string `json:"mxError,omitempty"`
	SPFOK           bool   `json:"spfOk"`
	DMARCOK         bool   `json:"dmarcOk"`
	RelayHost       string `json:"relayHost,omitempty"`
	RelayConfigured bool   `json:"relayConfigured"`
	RelayOK         bool   `json:"relayOk"`
	RelayError      string `json:"relayError,omitempty"`
	PendingJobs     int    `json:"pendingJobs"`
	FailedJobs      int    `json:"failedJobs"`
	DailySendLimit  int    `json:"dailySendLimit"`
	// 进程内存快照：GOMEMLIMIT 约束的是 Sys-HeapReleased（memoryUsedBytes），
	// 不是 Alloc；接近软限时提前告警，避免 48MiB api 容器被 OOM kill。
	// memoryLimitBytes=0 既表示未设置限制（runtime MaxInt64 哨兵归一），也表示
	// 显式 GOMEMLIMIT=0 的零预算；两种情况下均不触发 memoryWarning。
	MemoryAllocBytes int64 `json:"memoryAllocBytes"`
	MemorySysBytes   int64 `json:"memorySysBytes"`
	MemoryUsedBytes  int64 `json:"memoryUsedBytes"`
	MemoryLimitBytes int64 `json:"memoryLimitBytes"`
	MemoryWarning    bool  `json:"memoryWarning"`
}

// memoryWarningRatio is the share of the GOMEMLIMIT soft limit at which the
// admin health payload flags memory pressure. 85% leaves headroom for GC and
// in-flight request buffers before the kernel would OOM the 48MiB container.
const memoryWarningRatio = 0.85

// normalizeMemoryLimit maps the runtime's "unlimited" sentinel
// (math.MaxInt64) and negative values to 0 so JSON consumers can distinguish
// "no configured limit" from a real byte budget.
func normalizeMemoryLimit(limitBytes int64) int64 {
	if limitBytes <= 0 || limitBytes == math.MaxInt64 {
		return 0
	}
	return limitBytes
}

// calculateMemoryUsed returns the memory the Go runtime counts against
// GOMEMLIMIT: total Sys memory minus memory already released to the OS,
// clamped at zero.
func calculateMemoryUsed(sysBytes, heapReleasedBytes int64) int64 {
	used := sysBytes - heapReleasedBytes
	if used < 0 {
		return 0
	}
	return used
}

// readMemoryStatus snapshots the Go runtime heap. debug.SetMemoryLimit(-1)
// returns the current soft limit without changing it; normalizeMemoryLimit
// turns the unset sentinel into 0.
func readMemoryStatus() (allocBytes, sysBytes, usedBytes, limitBytes int64) {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	sysBytes = int64(stats.Sys)
	return int64(stats.Alloc), sysBytes,
		calculateMemoryUsed(sysBytes, int64(stats.HeapReleased)),
		normalizeMemoryLimit(debug.SetMemoryLimit(-1))
}

// calculateMemoryWarning reports whether memory used against GOMEMLIMIT has
// reached 85% of the configured soft limit. A non-positive limit disables the
// warning.
func calculateMemoryWarning(usedBytes, limitBytes int64) bool {
	if usedBytes <= 0 || limitBytes <= 0 {
		return false
	}
	return float64(usedBytes) >= float64(limitBytes)*memoryWarningRatio
}

// CreateMailbox validates and inserts a pending mailbox + provision job.
// The engine call happens asynchronously in the reconciler.
func (s *Service) CreateMailbox(ctx context.Context, p CreateMailboxParams) (*Mailbox, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	ownerType := strings.ToLower(strings.TrimSpace(p.OwnerType))
	if ownerType != "account" {
		return nil, ErrInvalidAddress
	}
	localRaw := p.LocalPart
	display := strings.TrimSpace(p.DisplayName)
	if p.OwnerAccountID == nil || strings.TrimSpace(*p.OwnerAccountID) == "" {
		return nil, ErrNotFound
	}
	var username, name, realm string
	err := s.pool.QueryRow(ctx, `SELECT username, display_name, realm FROM accounts WHERE id=$1::uuid AND status='active'`, *p.OwnerAccountID).Scan(&username, &name, &realm)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail: load account: %w", err)
	}
	// Only internal staff (human or AI employee) may own a work mailbox.
	if realm != "internal" {
		return nil, ErrInvalidAddress
	}
	if localRaw == "" {
		localRaw = username
	}
	if display == "" {
		display = name
	}

	local, err := NormalizeLocalPart(localRaw, false)
	if err != nil {
		return nil, err
	}
	quota, err := s.ValidateQuota(p.QuotaBytes)
	if err != nil {
		return nil, err
	}
	address := s.Address(local)
	if display == "" {
		display = local
	}
	if len([]rune(display)) > 64 {
		display = string([]rune(display)[:64])
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("mail: begin create: %w", err)
	}
	defer tx.Rollback(ctx)

	// Register every configured domain as a first-class row so additional
	// MAIL_DOMAIN entries do not fail the mailbox FK. The primary domain stays
	// the only one used for address generation; additional domains are
	// registry-only and are inserted inactive.
	if err := ensureConfiguredDomains(ctx, tx, s.cfg.Domain, s.cfg.Domains); err != nil {
		return nil, err
	}

	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO mailboxes
		  (address, local_part, domain, owner_type, owner_account_id,
		   display_name, status, quota_bytes, created_by)
		VALUES ($1,$2,$3,$4,$5::uuid,$6,'pending',$7,$8::uuid)
		RETURNING id::text`,
		address, local, s.cfg.Domain, ownerType, p.OwnerAccountID,
		display, quota, p.CreatedBy).Scan(&id)
	if err != nil {
		return nil, ErrFromUnique(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO mail_addresses (address, owner_kind, owner_id)
		VALUES ($1,'mailbox',$2::uuid)`, address, id); err != nil {
		return nil, ErrFromUnique(err)
	}
	// Email identity linkage: a mailbox address becomes the account's primary
	// Hive email. An address already owned by a different account identity is
	// a conflict (otherwise an OTP sent to this mailbox could resolve to the
	// other account). Agent mailboxes never create a Hive login identity, but
	// still may not shadow one.
	var existingIdentity string
	err = tx.QueryRow(ctx, `
		SELECT account_id::text FROM account_emails
		WHERE address = $1 AND status = 'active'`, address).Scan(&existingIdentity)
	switch {
	case err == nil:
		if existingIdentity != *p.OwnerAccountID {
			return nil, ErrAddressConflict
		}
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return nil, fmt.Errorf("mail: check existing email identity: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE account_emails
		SET is_primary = false, updated_at = now()
		WHERE account_id = $1::uuid AND status = 'active'
		  AND address <> $2 AND is_primary`, *p.OwnerAccountID, address); err != nil {
		return nil, fmt.Errorf("mail: demote previous primary email: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
		VALUES ($1::uuid, $2, 'mailbox', true, now())
		ON CONFLICT (address) WHERE status = 'active'
		DO UPDATE SET source = 'mailbox', is_primary = true,
		              verified_at = COALESCE(account_emails.verified_at, now()),
		              updated_at = now()
		WHERE account_emails.account_id = EXCLUDED.account_id`,
		*p.OwnerAccountID, address); err != nil {
		return nil, fmt.Errorf("mail: link account email identity: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO mail_jobs (action, mailbox_id) VALUES ('provision',$1::uuid)
		ON CONFLICT DO NOTHING`, id); err != nil {
		return nil, fmt.Errorf("mail: enqueue provision: %w", err)
	}
	if err := grantMailCapability(ctx, tx, *p.OwnerAccountID); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, tx, p.Actor, "mail.mailbox.create", "开通工作邮箱："+address, id, map[string]any{
		"address": address, "ownerType": ownerType, "quotaBytes": quota,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("mail: commit create: %w", err)
	}
	return GetMailboxByID(ctx, s.pool, id)
}

func nullableText(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// UpdateMailbox patches display name, quota or status (suspend/resume).
func (s *Service) UpdateMailbox(ctx context.Context, p UpdateMailboxParams) (*Mailbox, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("mail: begin update: %w", err)
	}
	defer tx.Rollback(ctx)

	current, err := GetMailboxByID(ctx, tx, p.ID)
	if err != nil {
		return nil, err
	}
	if current.Status == "deleted" {
		return nil, ErrNotFound
	}

	event := "mail.mailbox.update"
	summary := "更新工作邮箱：" + current.Address

	if p.DisplayName != nil {
		name := strings.TrimSpace(*p.DisplayName)
		if name == "" || len([]rune(name)) > 64 {
			return nil, ErrInvalidState
		}
		if _, err := tx.Exec(ctx, `UPDATE mailboxes SET display_name=$2, updated_at=now() WHERE id=$1::uuid`, p.ID, name); err != nil {
			return nil, fmt.Errorf("mail: update display name: %w", err)
		}
	}
	if p.QuotaBytes != nil {
		quota, err := s.ValidateQuota(*p.QuotaBytes)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE mailboxes SET quota_bytes=$2, updated_at=now() WHERE id=$1::uuid`, p.ID, quota); err != nil {
			return nil, fmt.Errorf("mail: update quota: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail_jobs (action, mailbox_id) VALUES ('update',$1::uuid) ON CONFLICT DO NOTHING`, p.ID); err != nil {
			return nil, fmt.Errorf("mail: enqueue update: %w", err)
		}
	}
	if p.Status != nil {
		switch strings.ToLower(strings.TrimSpace(*p.Status)) {
		case "suspended":
			if current.Status != "active" && current.Status != "pending" {
				return nil, ErrInvalidState
			}
			if _, err := tx.Exec(ctx, `
				UPDATE mailboxes SET status='suspended', suspended_by_ban=false, updated_at=now()
				WHERE id=$1::uuid`, p.ID); err != nil {
				return nil, fmt.Errorf("mail: suspend: %w", err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO mail_jobs (action, mailbox_id) VALUES ('suspend',$1::uuid) ON CONFLICT DO NOTHING`, p.ID); err != nil {
				return nil, fmt.Errorf("mail: enqueue suspend: %w", err)
			}
			event, summary = "mail.mailbox.suspend", "停用工作邮箱："+current.Address
		case "active":
			if current.Status != "suspended" {
				return nil, ErrInvalidState
			}
			if _, err := tx.Exec(ctx, `
				UPDATE mailboxes SET status='active', suspended_by_ban=false, updated_at=now()
				WHERE id=$1::uuid`, p.ID); err != nil {
				return nil, fmt.Errorf("mail: resume: %w", err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO mail_jobs (action, mailbox_id) VALUES ('resume',$1::uuid) ON CONFLICT DO NOTHING`, p.ID); err != nil {
				return nil, fmt.Errorf("mail: enqueue resume: %w", err)
			}
			event, summary = "mail.mailbox.resume", "恢复工作邮箱："+current.Address
		default:
			return nil, ErrInvalidState
		}
	}
	if err := s.writeAudit(ctx, tx, p.Actor, event, summary, p.ID, map[string]any{
		"address": current.Address,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("mail: commit update: %w", err)
	}
	return GetMailboxByID(ctx, s.pool, p.ID)
}

// DeleteMailbox soft-deletes the Hive record and enqueues engine deletion.
func (s *Service) DeleteMailbox(ctx context.Context, id string, actor Actor) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail: begin delete: %w", err)
	}
	defer tx.Rollback(ctx)

	current, err := GetMailboxByID(ctx, tx, id)
	if err != nil {
		return err
	}
	if current.Status == "deleted" {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE mailboxes SET status='deleted', suspended_by_ban=false, updated_at=now() WHERE id=$1::uuid`, id); err != nil {
		return fmt.Errorf("mail: delete mailbox: %w", err)
	}
	// Addresses stay reserved until the engine account is actually destroyed.
	// Releasing them here would let a new mailbox reuse the address while an
	// old delete job still points at the shared engine account.
	if _, err := tx.Exec(ctx, `UPDATE mail_aliases SET status='deleted', updated_at=now() WHERE mailbox_id=$1::uuid AND status='active'`, id); err != nil {
		return fmt.Errorf("mail: delete aliases: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mail_jobs (action, mailbox_id) VALUES ('delete',$1::uuid) ON CONFLICT DO NOTHING`, id); err != nil {
		return fmt.Errorf("mail: enqueue delete: %w", err)
	}
	if err := s.writeAudit(ctx, tx, actor, "mail.mailbox.delete", "删除工作邮箱："+current.Address, id, map[string]any{
		"address": current.Address,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ResetPassword sets a new random engine password (compatibility entry point;
// mode=random in the HTTP API) and returns the one-time secret.
func (s *Service) ResetPassword(ctx context.Context, id string, actor Actor) (string, error) {
	password, err := GeneratePassword()
	if err != nil {
		return "", err
	}
	if err := s.SetMailboxPassword(ctx, id, password, actor); err != nil {
		return "", err
	}
	return password, nil
}

// SetMailboxPassword applies an independent mailbox app password chosen by the
// caller (random/manual). It never stores the plaintext; only password_set_at is
// persisted. The password never follows or syncs with the FDE2E login password.
func (s *Service) SetMailboxPassword(ctx context.Context, id, password string, actor Actor) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	if len(password) < 8 || len(password) > 256 {
		return ErrInvalidState
	}
	current, err := GetMailboxByID(ctx, s.pool, id)
	if err != nil {
		return err
	}
	if current.Status != "active" {
		return ErrMailboxPending
	}
	if current.ProviderAccountID == nil || *current.ProviderAccountID == "" {
		return ErrEngineUnavailable
	}
	if err := s.engine.SetAccountPassword(ctx, *current.ProviderAccountID, password); err != nil {
		s.log.Warn("mail: engine password update failed", "mailbox", id, "error", err)
		return ErrEngineUnavailable
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE mailboxes
		SET password_set_at = now(), updated_at = now()
		WHERE id = $1::uuid`, id); err != nil {
		return fmt.Errorf("mail: record password update: %w", err)
	}
	if err := s.writeAudit(ctx, s.pool, actor, "mail.mailbox.password.reset", "重置邮箱密码："+current.Address, id, map[string]any{
		"address": current.Address,
	}); err != nil {
		s.log.Warn("mail: password update audit failed", "mailbox", id, "error", err)
	}
	return nil
}

// CreateAlias adds one receive-only alias and enqueues a sync.
func (s *Service) CreateAlias(ctx context.Context, p CreateAliasParams) (*Alias, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	localRaw := strings.TrimSpace(p.Address)
	var local string
	var err error
	if strings.Contains(localRaw, "@") {
		local, err = s.SplitAddress(localRaw)
	} else {
		local, err = NormalizeLocalPart(localRaw, true)
	}
	if err != nil {
		return nil, err
	}
	address := s.Address(local)
	mailbox, err := GetMailboxByID(ctx, s.pool, p.MailboxID)
	if err != nil {
		return nil, err
	}
	if mailbox.Status == "deleted" {
		return nil, ErrNotFound
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("mail: begin alias: %w", err)
	}
	defer tx.Rollback(ctx)

	// An alias may not shadow another account's Hive login identity: an OTP
	// sent to that address would otherwise be delivered to this mailbox.
	var identityOwner string
	err = tx.QueryRow(ctx, `
		SELECT account_id::text FROM account_emails
		WHERE address = $1 AND status = 'active'`, address).Scan(&identityOwner)
	switch {
	case err == nil:
		if mailbox.OwnerAccountID == nil || *mailbox.OwnerAccountID != identityOwner {
			return nil, ErrAddressConflict
		}
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return nil, fmt.Errorf("mail: check alias email identity: %w", err)
	}

	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO mail_aliases (address, local_part, domain, mailbox_id, created_by)
		VALUES ($1,$2,$3,$4::uuid,$5::uuid)
		RETURNING id::text`, address, local, s.cfg.Domain, p.MailboxID, p.CreatedBy).Scan(&id); err != nil {
		return nil, ErrFromUnique(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mail_addresses (address, owner_kind, owner_id) VALUES ($1,'alias',$2::uuid)`, address, id); err != nil {
		return nil, ErrFromUnique(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mail_jobs (action, mailbox_id) VALUES ('alias_sync',$1::uuid) ON CONFLICT DO NOTHING`, p.MailboxID); err != nil {
		return nil, fmt.Errorf("mail: enqueue alias sync: %w", err)
	}
	if err := s.writeAuditTarget(ctx, tx, p.Actor, "mail_alias", "mail.alias.create", "新增邮箱别名："+address+" → "+mailbox.Address, id, audit.SeverityInfo, map[string]any{
		"address": address, "mailboxId": p.MailboxID,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("mail: commit alias: %w", err)
	}
	return GetAliasByID(ctx, s.pool, id)
}

// DeleteAlias soft-deletes an alias and enqueues a sync.
func (s *Service) DeleteAlias(ctx context.Context, id string, actor Actor) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	current, err := GetAliasByID(ctx, s.pool, id)
	if err != nil {
		return err
	}
	if current.Status == "deleted" {
		return ErrNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail: begin alias delete: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE mail_aliases SET status='deleted', updated_at=now() WHERE id=$1::uuid`, id); err != nil {
		return fmt.Errorf("mail: delete alias: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE mail_addresses SET status='deleted', updated_at=now() WHERE owner_kind='alias' AND owner_id=$1::uuid AND status='active'`, id); err != nil {
		return fmt.Errorf("mail: release alias address: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mail_jobs (action, mailbox_id) VALUES ('alias_sync',$1::uuid) ON CONFLICT DO NOTHING`, current.MailboxID); err != nil {
		return fmt.Errorf("mail: enqueue alias sync: %w", err)
	}
	if err := s.writeAuditTarget(ctx, tx, actor, "mail_alias", "mail.alias.delete", "删除邮箱别名："+current.Address, id, audit.SeverityInfo, map[string]any{
		"address": current.Address, "mailboxId": current.MailboxID,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// HasMailCapability reports whether the account holds the mail.basic grant.
func (s *Service) HasMailCapability(ctx context.Context, db DB, accountID string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1 FROM capability_grants g
		  WHERE g.account_id=$1::uuid AND g.capability_slug='mail.basic'
		    AND (g.expires_at IS NULL OR g.expires_at > now())
		)`, accountID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("mail: check capability: %w", err)
	}
	return ok, nil
}

func grantMailCapability(ctx context.Context, db DB, accountID string) error {
	_, err := db.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source, granted_by)
		VALUES ($1::uuid, 'mail.basic', 'manual', NULL)
		ON CONFLICT (account_id, capability_slug) DO UPDATE
		SET expires_at = NULL
		WHERE capability_grants.expires_at IS NOT NULL AND capability_grants.expires_at <= now()`, accountID)
	if err != nil {
		return fmt.Errorf("mail: grant capability: %w", err)
	}
	return nil
}

func (s *Service) writeAudit(ctx context.Context, db DB, actor Actor, eventType, summary, targetID string, meta map[string]any) error {
	return s.writeAuditTarget(ctx, db, actor, "mailbox", eventType, summary, targetID, audit.SeverityInfo, meta)
}

func (s *Service) writeAuditTarget(ctx context.Context, db DB, actor Actor, targetKind, eventType, summary, targetID, severity string, meta map[string]any) error {
	name := strings.TrimSpace(actor.Name)
	if name == "" {
		name = "system"
	}
	return audit.Insert(ctx, sqlcgen.New(db), audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  name,
		EventType:  eventType,
		TargetKind: targetKind,
		TargetID:   &targetID,
		Summary:    summary,
		Severity:   severity,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		Meta:       meta,
	})
}

// RecordReconcile records an admin-triggered outbox pass.
func (s *Service) RecordReconcile(ctx context.Context, actor Actor) {
	if err := s.writeAuditTarget(ctx, s.pool, actor, "mail_control",
		"mail.reconcile.run", "手动触发邮件同步", "reconcile", audit.SeverityInfo, map[string]any{"source": "admin"}); err != nil {
		s.log.Warn("mail: reconcile audit failed", "error", err)
	}
}

// RetryFailedJobs requeues failed outbox rows so an admin can recover from a
// transient engine outage without touching the database by hand.
func (s *Service) RetryFailedJobs(ctx context.Context, mailboxID string, actor Actor) (int64, error) {
	if !s.Enabled() {
		return 0, ErrDisabled
	}
	if mailboxID != "" {
		if _, err := GetMailboxByID(ctx, s.pool, mailboxID); err != nil {
			return 0, err
		}
	}
	count, err := RetryFailedJobs(ctx, s.pool, mailboxID)
	if err != nil {
		return 0, err
	}
	target := "failed"
	if mailboxID != "" {
		target = mailboxID
	}
	if err := s.writeAuditTarget(ctx, s.pool, actor, "mail_control",
		"mail.jobs.retry", "重试失败邮件任务", target, audit.SeverityInfo, map[string]any{"retried": count}); err != nil {
		s.log.Warn("mail: retry audit failed", "error", err)
	}
	return count, nil
}

// Run starts the single-instance reconciler loop until ctx is cancelled.
func (s *Service) Run(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		s.log.Error("mail: reconciler acquire connection failed", "error", err)
		return
	}
	defer conn.Release()
	const lockKey int64 = 0x6d61696c // "mail"
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err != nil || !locked {
		if err != nil {
			s.log.Error("mail: reconciler lock failed", "error", err)
		} else {
			s.log.Warn("mail: reconciler already running elsewhere")
		}
		return
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, lockKey)
	}()

	s.ReconcileOnce(ctx)
	jobTicker := time.NewTicker(15 * time.Second)
	defer jobTicker.Stop()
	scanTicker := time.NewTicker(60 * time.Second)
	defer scanTicker.Stop()
	usageTicker := time.NewTicker(5 * time.Minute)
	defer usageTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-jobTicker.C:
			if s.reconcileMu.TryLock() {
				s.processJobs(ctx)
				s.reconcileMu.Unlock()
			}
		case <-scanTicker.C:
			if s.reconcileMu.TryLock() {
				s.reapStaleJobs(ctx)
				s.scanNewAccounts(ctx)
				s.scanAccountStatus(ctx)
				s.reconcileMu.Unlock()
			}
		case <-usageTicker.C:
			if s.reconcileMu.TryLock() {
				s.syncUsage(ctx)
				s.reconcileMu.Unlock()
			}
		}
	}
}

// ProcessMailboxJobs processes the mail outbox for ONLY the given mailbox ids.
//
// It is the targeted counterpart of ReconcileOnce for callers that must never
// touch unrelated accounts (the test fixture harness): it drives the existing
// per-job handlers (provision/update/suspend/resume/alias_sync/delete via
// processJob + CompleteJob/RetryJob) but NEVER runs the global passes
// (reconcileDomains, reapStaleJobs, scanNewAccounts, scanAccountStatus,
// syncUsage). It therefore can never auto-provision a mailbox for an unrelated
// account or for a fixture account the caller did not explicitly equip.
//
// Jobs are claimed from the pending lane for those mailboxes:
//   - due jobs (next_attempt_at <= now()) are claimed and processed;
//   - failed jobs for the new mailbox delete action are requeued a bounded
//     number of times (maxAttempts from RetryJob, i.e. 8) so a transient engine
//     error self-heals; once a delete job is terminal ('failed' after the
//     attempts ceiling) it is left as failed for the caller to observe;
//   - pending jobs whose next_attempt_at lies in the future (RetryJob backoff)
//     are NOT pulled forward implicitly; pass forceRetry=true to drive them now
//     (the fixture cleanup loop does so while waiting for engine destruction).
//
// Processing is serialised against the in-process reconciler via reconcileMu
// (the same mutex ReconcileOnce uses) so a background pass cannot interleave
// half-processed jobs for the same mailbox. The cross-instance advisory lock
// held by Service.Run is intentionally NOT required: each per-mailbox job claim
// uses FOR UPDATE SKIP LOCKED, so concurrent claimers cannot double-process.
func (s *Service) ProcessMailboxJobs(ctx context.Context, mailboxIDs []string, forceRetry bool) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	if len(mailboxIDs) == 0 {
		return nil
	}
	if !s.reconcileMu.TryLock() {
		// Another pass (background or another caller) is running right now:
		// do not block; the caller's bounded poll loop will retry.
		return nil
	}
	defer s.reconcileMu.Unlock()

	if forceRetry {
		// Pull backoff-delayed pending jobs (RetryJob schedules +1m/+5m/… for
		// failed attempts) up to now, and requeue failed delete jobs so the
		// bounded cleanup loop converges. Only this run's mailboxes are touched.
		if _, err := s.pool.Exec(ctx, `
			UPDATE mail_jobs
			SET status='pending', attempts=0, next_attempt_at=now(), last_error=NULL, updated_at=now()
			WHERE mailbox_id = ANY($1::uuid[])
			  AND (
			    (action = 'delete' AND status = 'failed')
			    OR (status = 'pending' AND next_attempt_at > now())
			  )`, mailboxIDs); err != nil {
			return fmt.Errorf("mail: re-arm mailbox jobs: %w", err)
		}
	}

	// Claim in batches (mirrors ClaimDueJobs but scoped to the given mailboxes).
	total := 0
	for {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("mail: begin targeted job claim: %w", err)
		}
		jobs, claimErr := claimDueJobsForMailboxes(ctx, tx, mailboxIDs, 20)
		if claimErr != nil {
			_ = tx.Rollback(ctx)
			return claimErr
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("mail: commit targeted job claim: %w", err)
		}
		if len(jobs) == 0 {
			return nil
		}
		for _, job := range jobs {
			total++
			if err := s.processJob(ctx, job); err != nil {
				s.log.Warn("mail: targeted job failed", "action", job.Action, "mailbox", job.MailboxID, "attempts", job.Attempts+1, "error", err)
				_ = RetryJob(ctx, s.pool, job.ID, job.Attempts+1, err)
			} else {
				_ = CompleteJob(ctx, s.pool, job.ID)
			}
		}
		// Guard against a flood of jobs for one mailbox; the outer bounded loop
		// re-drives when needed.
		if total >= 200 {
			return nil
		}
	}
}

// claimDueJobsForMailboxes claims up to limit due pending jobs restricted to
// the given mailbox ids (scoped twin of ClaimDueJobs).
func claimDueJobsForMailboxes(ctx context.Context, tx pgx.Tx, mailboxIDs []string, limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := tx.Query(ctx, `
		WITH due AS (
		  SELECT id FROM mail_jobs
		  WHERE status = 'pending' AND next_attempt_at <= now()
		    AND mailbox_id = ANY($1::uuid[])
		  ORDER BY next_attempt_at
		  LIMIT $2
		  FOR UPDATE SKIP LOCKED
		)
		UPDATE mail_jobs j
		SET status = 'running', updated_at = now()
		FROM due
		WHERE j.id = due.id
		RETURNING j.id::text, j.action, j.mailbox_id::text, j.attempts, j.payload`, mailboxIDs, limit)
	if err != nil {
		return nil, fmt.Errorf("mail: claim mailbox jobs: %w", err)
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.Action, &j.MailboxID, &j.Attempts, &j.Payload); err != nil {
			return nil, fmt.Errorf("mail: scan mailbox job: %w", err)
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// ReconcileOnce runs one full pass (used by tests and the admin endpoint).
// It returns false when another pass is already running in this process.
func (s *Service) ReconcileOnce(ctx context.Context) bool {
	if !s.Enabled() {
		return false
	}
	if !s.reconcileMu.TryLock() {
		return false
	}
	defer s.reconcileMu.Unlock()
	s.reconcileDomains(ctx)
	s.reapStaleJobs(ctx)
	s.scanNewAccounts(ctx)
	s.scanAccountStatus(ctx)
	s.processJobs(ctx)
	s.syncUsage(ctx)
	return true
}

// ensureConfiguredDomains inserts configured domains into mail_domains.
//
// The primary domain is registered active=true because existing identity
// backfill (migration 0016) may select an active domain as username@domain.
// Additional domains are registry-only and are inserted active=false so they
// can never become that default. ON CONFLICT DO NOTHING keeps this idempotent
// and never rewrites an existing row's active flag: an operator-set value is
// left untouched.
func ensureConfiguredDomains(ctx context.Context, db execer, primary string, domains []string) error {
	for _, domain := range domains {
		active := domain == primary
		if _, err := db.Exec(ctx, `
			INSERT INTO mail_domains (domain, active) VALUES ($1, $2)
			ON CONFLICT (domain) DO NOTHING`, domain, active); err != nil {
			return fmt.Errorf("mail: ensure domain row %q: %w", domain, err)
		}
	}
	return nil
}

// mailDomainRow is one mail_domains row used by the pure classification step.
type mailDomainRow struct {
	Domain string
	Active bool
}

// mailDomainReport is the read-only drift summary for mail_domains.
type mailDomainReport struct {
	// PrimaryInactive means the configured primary domain exists but is not
	// active (identity/default-domain selection would skip it).
	PrimaryInactive bool
	// ActiveAdditional lists configured non-primary domains that are active.
	// They are still registry-only; delivery routing never consults this flag.
	ActiveAdditional []string
	// UnconfiguredActive lists active rows that MAIL_DOMAIN does not mention.
	// They are operator-managed and must not be deleted or deactivated here.
	UnconfiguredActive []string
}

// classifyMailDomains compares configured domains with mail_domains rows
// without deciding any writes. Only the primary domain is expected to be
// active; additional domains are expected to be inactive registry entries.
func classifyMailDomains(primary string, configured []string, rows []mailDomainRow) mailDomainReport {
	var report mailDomainReport
	configuredSet := make(map[string]struct{}, len(configured))
	for _, domain := range configured {
		configuredSet[domain] = struct{}{}
	}
	for _, row := range rows {
		if _, ok := configuredSet[row.Domain]; !ok {
			if row.Active {
				report.UnconfiguredActive = append(report.UnconfiguredActive, row.Domain)
			}
			continue
		}
		if row.Domain == primary {
			if !row.Active {
				report.PrimaryInactive = true
			}
			continue
		}
		if row.Active {
			report.ActiveAdditional = append(report.ActiveAdditional, row.Domain)
		}
	}
	return report
}

// reconcileDomains upserts every configured MAIL_DOMAIN entry into
// mail_domains and reports read-only drift. It never deletes or deactivates
// rows: extra rows may be operator-managed, and additional domains are
// registry-only until delivery routing is implemented.
func (s *Service) reconcileDomains(ctx context.Context) {
	if s.pool == nil || len(s.cfg.Domains) == 0 {
		return
	}
	if err := ensureConfiguredDomains(ctx, s.pool, s.cfg.Domain, s.cfg.Domains); err != nil {
		s.log.Error("mail: reconcile configured domains failed", "error", err)
		return
	}

	rows, err := s.pool.Query(ctx, `SELECT domain, active FROM mail_domains ORDER BY domain`)
	if err != nil {
		s.log.Warn("mail: read mail_domains failed", "error", err)
		return
	}
	defer rows.Close()
	var scanned []mailDomainRow
	for rows.Next() {
		var row mailDomainRow
		if err := rows.Scan(&row.Domain, &row.Active); err != nil {
			s.log.Warn("mail: scan mail_domains failed", "error", err)
			return
		}
		scanned = append(scanned, row)
	}
	if err := rows.Err(); err != nil {
		s.log.Warn("mail: iterate mail_domains failed", "error", err)
		return
	}

	report := classifyMailDomains(s.cfg.Domain, s.cfg.Domains, scanned)
	if report.PrimaryInactive {
		s.log.Warn("mail: primary domain is inactive in mail_domains", "domain", s.cfg.Domain)
	}
	if len(report.ActiveAdditional) > 0 {
		s.log.Info("mail: additional configured domain is active in mail_domains (registry-only; no delivery routing)",
			"domains", report.ActiveAdditional)
	}
	if len(report.UnconfiguredActive) > 0 {
		s.log.Info("mail: active mail_domains not listed in MAIL_DOMAIN", "domains", report.UnconfiguredActive)
	}
}

// reapStaleJobs recovers outbox rows left running by a crashed process. The
// inflight unique index would otherwise block every retry for that mailbox.
func (s *Service) reapStaleJobs(ctx context.Context) {
	count, err := ReapStaleRunningJobs(ctx, s.pool, 10*time.Minute)
	if err != nil {
		s.log.Error("mail: reap stale jobs failed", "error", err)
		return
	}
	if count > 0 {
		s.log.Warn("mail: requeued stale running jobs", "count", count)
	}
}

func (s *Service) ensureDomain(ctx context.Context) (string, error) {
	s.domainMu.Lock()
	defer s.domainMu.Unlock()
	if s.domainID != "" {
		return s.domainID, nil
	}
	id, err := s.engine.EnsureDomain(ctx, s.cfg.Domain)
	if err != nil {
		return "", err
	}
	s.domainID = id
	return id, nil
}

func (s *Service) scanNewAccounts(ctx context.Context) {
	if !s.cfg.AutoProvision {
		return
	}
	candidates, err := ActiveAccountsWithoutMailbox(ctx, s.pool, 50)
	if err != nil {
		s.log.Error("mail: scan accounts failed", "error", err)
		return
	}
	for _, candidate := range candidates {
		accountID := candidate.ID
		_, err := s.CreateMailbox(ctx, CreateMailboxParams{
			OwnerType:      "account",
			OwnerAccountID: &accountID,
			LocalPart:      candidate.Username,
			DisplayName:    candidate.DisplayName,
			Actor:          Actor{Name: "system"},
		})
		if err != nil && !errors.Is(err, ErrOwnerConflict) && !errors.Is(err, ErrAddressConflict) {
			s.log.Warn("mail: auto-provision enqueue failed", "account", candidate.Username, "error", err)
		}
	}
}

func (s *Service) scanAccountStatus(ctx context.Context) {
	// Ban: active mailbox -> suspended (only rows not already suspended by admin).
	if _, err := s.pool.Exec(ctx, `
		WITH changed AS (
		  UPDATE mailboxes m
		  SET status='suspended', suspended_by_ban=true, updated_at=now()
		  FROM accounts a
		  WHERE m.owner_account_id=a.id AND a.status='banned' AND m.status='active'
		  RETURNING m.id
		)
		INSERT INTO mail_jobs (action, mailbox_id)
		SELECT 'suspend', id FROM changed
		ON CONFLICT DO NOTHING`); err != nil {
		s.log.Error("mail: ban scan failed", "error", err)
	}

	// Unban: suspended-by-ban -> active (admin suspensions are untouched).
	if _, err := s.pool.Exec(ctx, `
		WITH changed AS (
		  UPDATE mailboxes m
		  SET status='active', suspended_by_ban=false, updated_at=now()
		  FROM accounts a
		  WHERE m.owner_account_id=a.id AND a.status='active'
		    AND m.status='suspended' AND m.suspended_by_ban=true
		  RETURNING m.id
		)
		INSERT INTO mail_jobs (action, mailbox_id)
		SELECT 'resume', id FROM changed
		ON CONFLICT DO NOTHING`); err != nil {
		s.log.Error("mail: unban scan failed", "error", err)
	}
}

func (s *Service) processJobs(ctx context.Context) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		s.log.Error("mail: begin job claim failed", "error", err)
		return
	}
	jobs, err := ClaimDueJobs(ctx, tx, 20)
	if err != nil {
		_ = tx.Rollback(ctx)
		s.log.Error("mail: claim jobs failed", "error", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		s.log.Error("mail: commit job claim failed", "error", err)
		return
	}
	for _, job := range jobs {
		if err := s.processJob(ctx, job); err != nil {
			s.log.Warn("mail: job failed", "action", job.Action, "mailbox", job.MailboxID, "attempts", job.Attempts+1, "error", err)
			_ = RetryJob(ctx, s.pool, job.ID, job.Attempts+1, err)
		} else {
			_ = CompleteJob(ctx, s.pool, job.ID)
		}
	}
}

func (s *Service) processJob(ctx context.Context, job Job) error {
	if job.MailboxID == nil {
		return nil
	}
	mailbox, err := GetMailboxByID(ctx, s.pool, *job.MailboxID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	if mailbox.Status == "deleted" && job.Action != "delete" {
		return nil
	}
	switch job.Action {
	case "provision":
		return s.provisionJob(ctx, mailbox)
	case "update":
		if mailbox.ProviderAccountID == nil {
			return nil
		}
		return s.engine.UpdateAccount(ctx, *mailbox.ProviderAccountID, mailbox.QuotaBytes)
	case "suspend":
		if mailbox.ProviderAccountID == nil {
			return nil
		}
		return s.engine.SetAccountDisabled(ctx, *mailbox.ProviderAccountID, true)
	case "resume":
		if mailbox.ProviderAccountID == nil {
			return nil
		}
		return s.engine.SetAccountDisabled(ctx, *mailbox.ProviderAccountID, false)
	case "delete":
		providerID := mailbox.ProviderAccountID
		if providerID == nil {
			// A crash between CreateAccount and the provider id write leaves an
			// orphan engine account; find it by local part before giving up.
			domainID, err := s.ensureDomain(ctx)
			if err != nil {
				return err
			}
			id, err := s.engine.FindAccountID(ctx, domainID, mailbox.LocalPart)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			if err == nil {
				providerID = &id
			}
		}
		if providerID != nil {
			if err := s.engine.DeleteAccount(ctx, *providerID); err != nil {
				return err
			}
		}
		// The engine account is gone; only now release mailbox and alias
		// addresses so a re-created address cannot share the old account.
		if _, err := s.pool.Exec(ctx, `
			UPDATE mail_addresses SET status='deleted', updated_at=now()
			WHERE status='active' AND (
			  (owner_kind='mailbox' AND owner_id=$1::uuid)
			  OR (owner_kind='alias' AND owner_id IN (
			    SELECT id FROM mail_aliases WHERE mailbox_id=$1::uuid
			  ))
			)`, mailbox.ID); err != nil {
			return fmt.Errorf("mail: release deleted addresses: %w", err)
		}
		_, err := s.pool.Exec(ctx, `UPDATE mailboxes SET status='deleted', updated_at=now() WHERE id=$1::uuid`, mailbox.ID)
		return err
	case "alias_sync":
		// A missing provider id means provisioning has not finished; the
		// provision job syncs the full alias set after creating the account.
		return s.syncAliases(ctx, mailbox)
	default:
		return nil
	}
}

// syncAliases replaces the engine alias set with the current active rows.
// It is idempotent and safe to call before provisioning (no provider id yet).
func (s *Service) syncAliases(ctx context.Context, mailbox *Mailbox) error {
	if mailbox.ProviderAccountID == nil {
		return nil
	}
	domainID, err := s.ensureDomain(ctx)
	if err != nil {
		return err
	}
	aliases, err := ListAliases(ctx, s.pool, mailbox.ID)
	if err != nil {
		return err
	}
	locals := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		locals = append(locals, alias.LocalPart)
	}
	return s.engine.SetAccountAliases(ctx, *mailbox.ProviderAccountID, domainID, locals)
}

func (s *Service) provisionJob(ctx context.Context, mailbox *Mailbox) error {
	domainID, err := s.ensureDomain(ctx)
	if err != nil {
		return err
	}
	password, err := GeneratePassword()
	if err != nil {
		return err
	}
	accountID, err := s.engine.CreateAccount(ctx, domainID, mailbox.LocalPart, password, mailbox.QuotaBytes)
	if err != nil {
		return err
	}
	status := "active"
	if mailbox.Status == "suspended" {
		status = "suspended"
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE mailboxes
		SET provider_account_id=$2, status=$3, suspended_by_ban=false, updated_at=now()
		WHERE id=$1::uuid AND status <> 'deleted'`, mailbox.ID, accountID, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// The mailbox was deleted while provisioning. Do not resurrect it and do
		// not leave the just-created engine account orphaned.
		if err := s.engine.DeleteAccount(ctx, accountID); err != nil {
			return err
		}
		return nil
	}
	if mailbox.OwnerAccountID != nil {
		if err := grantMailCapability(ctx, s.pool, *mailbox.OwnerAccountID); err != nil {
			return err
		}
	}
	// Aliases may have been created while the mailbox was pending; the earlier
	// alias_sync job completed without a provider id, so sync the full set now.
	updated := *mailbox
	updated.ProviderAccountID = &accountID
	updated.Status = status
	if err := s.syncAliases(ctx, &updated); err != nil {
		return err
	}
	// If the mailbox was suspended while provisioning, lock the fresh account.
	if status == "suspended" {
		return s.engine.SetAccountDisabled(ctx, accountID, true)
	}
	return nil
}

func (s *Service) syncUsage(ctx context.Context) {
	mailboxes, err := ActiveProviderMailboxes(ctx, s.pool, 100)
	if err != nil {
		s.log.Warn("mail: usage sync list failed", "error", err)
		return
	}
	for _, mailbox := range mailboxes {
		if mailbox.ProviderAccountID == nil {
			continue
		}
		used, err := s.engine.GetAccountUsage(ctx, *mailbox.ProviderAccountID)
		if err != nil {
			s.log.Debug("mail: usage sync failed", "mailbox", mailbox.ID, "error", err)
			continue
		}
		_, _ = s.pool.Exec(ctx, `UPDATE mailboxes SET used_bytes=$2, updated_at=now() WHERE id=$1::uuid`, mailbox.ID, used)
	}
}

// Health reports engine, DNS, relay and job state for the admin health page.
func (s *Service) Health(ctx context.Context) HealthStatus {
	allocBytes, sysBytes, usedBytes, limitBytes := readMemoryStatus()
	status := HealthStatus{
		Enabled:          s.Enabled(),
		RelayHost:        s.cfg.RelayHost,
		RelayConfigured:  s.cfg.RelayPassword != "",
		DailySendLimit:   s.cfg.DailySendLimit,
		MemoryAllocBytes: allocBytes,
		MemorySysBytes:   sysBytes,
		MemoryUsedBytes:  usedBytes,
		MemoryLimitBytes: limitBytes,
		MemoryWarning:    calculateMemoryWarning(usedBytes, limitBytes),
	}
	if !s.Enabled() {
		return status
	}
	if err := s.engine.Health(ctx); err != nil {
		status.EngineError = err.Error()
	} else {
		status.EngineOK = true
	}
	if mx, err := net.LookupMX(s.cfg.Domain); err != nil || len(mx) == 0 {
		if err != nil {
			status.MXError = err.Error()
		} else {
			status.MXError = "no MX records"
		}
	} else {
		status.MXHost = strings.TrimSuffix(mx[0].Host, ".")
	}
	if texts, err := net.LookupTXT(s.cfg.Domain); err == nil {
		for _, txt := range texts {
			if strings.HasPrefix(txt, "v=spf1") {
				status.SPFOK = true
			}
		}
	}
	if texts, err := net.LookupTXT("_dmarc." + s.cfg.Domain); err == nil {
		for _, txt := range texts {
			if strings.HasPrefix(txt, "v=DMARC1") {
				status.DMARCOK = true
			}
		}
	}
	if s.cfg.RelayHost != "" {
		conn, err := net.DialTimeout("tcp",
			net.JoinHostPort(s.cfg.RelayHost, strconv.Itoa(s.cfg.RelayPort)), 3*time.Second)
		if err != nil {
			status.RelayError = err.Error()
		} else {
			status.RelayOK = true
			_ = conn.Close()
		}
	}
	_ = s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE status='pending'),
		count(*) FILTER (WHERE status='failed')
		FROM mail_jobs`).Scan(&status.PendingJobs, &status.FailedJobs)
	return status
}
