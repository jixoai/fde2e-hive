package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DB is satisfied by *pgxpool.Pool and pgx.Tx. The mail slice uses this narrow
// interface so the same helpers work inside or outside a transaction.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// execer is the minimal write surface used by domain reconciliation; both
// *pgxpool.Pool and pgx.Tx satisfy it. Keeping it narrow makes the offline
// regression test independent of a real database.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Mailbox is one control-plane mailbox row plus its owner snapshot.
type Mailbox struct {
	ID                string     `json:"id"`
	Address           string     `json:"address"`
	LocalPart         string     `json:"localPart"`
	Domain            string     `json:"domain"`
	OwnerType         string     `json:"ownerType"`
	OwnerAccountID    *string    `json:"ownerAccountId"`
	OwnerRef          *string    `json:"ownerRef"`
	OwnerUsername     *string    `json:"ownerUsername"`
	OwnerActorKind    string     `json:"-"`
	OwnerDisplayName  *string    `json:"ownerDisplayName"`
	DisplayName       string     `json:"displayName"`
	Status            string     `json:"status"`
	SuspendedByBan    bool       `json:"suspendedByBan"`
	QuotaBytes        int64      `json:"quotaBytes"`
	UsedBytes         int64      `json:"usedBytes"`
	ProviderAccountID *string    `json:"-"`
	PasswordSetAt     *time.Time `json:"passwordSetAt"`
	// PasswordFollowsHive means the mailbox password tracks the Hive login
	// password (default true); random/manual resets clear it.
	PasswordFollowsHive bool      `json:"passwordFollowsHive"`
	CreatedAt           time.Time `json:"createdAt"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

// Alias is a receive-only address routed to a mailbox.
type Alias struct {
	ID        string    `json:"id"`
	Address   string    `json:"address"`
	LocalPart string    `json:"localPart"`
	Domain    string    `json:"domain"`
	MailboxID string    `json:"mailboxId"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

// Job is one outbox row claimed by the reconciler.
type Job struct {
	ID        string
	Action    string
	MailboxID *string
	Attempts  int
	Payload   []byte
}

// ListFilter is the admin mailbox list query.
type ListFilter struct {
	Status    string
	OwnerType string
	Realm     string
	Q         string
	Page      int
	PageSize  int
}

const mailboxSelect = `
SELECT m.id::text, m.address, m.local_part, m.domain, m.owner_type,
       m.owner_account_id::text, m.display_name, m.status,
       m.suspended_by_ban, m.quota_bytes, m.used_bytes, m.provider_account_id,
       m.password_set_at, m.password_follows_hive, m.created_at, m.updated_at,
       a.username, a.display_name, a.actor_kind
FROM mailboxes m
LEFT JOIN accounts a ON a.id = m.owner_account_id`

func scanMailbox(row pgx.Row) (*Mailbox, error) {
	var m Mailbox
	var actorKind *string
	if err := row.Scan(
		&m.ID, &m.Address, &m.LocalPart, &m.Domain, &m.OwnerType,
		&m.OwnerAccountID, &m.DisplayName, &m.Status,
		&m.SuspendedByBan, &m.QuotaBytes, &m.UsedBytes, &m.ProviderAccountID,
		&m.PasswordSetAt, &m.PasswordFollowsHive, &m.CreatedAt, &m.UpdatedAt,
		&m.OwnerUsername, &m.OwnerDisplayName, &actorKind,
	); err != nil {
		return nil, err
	}
	if actorKind != nil {
		m.OwnerActorKind = *actorKind
	}
	return &m, nil
}

// GetMailboxByID returns one mailbox including soft-deleted rows (admin view).
func GetMailboxByID(ctx context.Context, db DB, id string) (*Mailbox, error) {
	m, err := scanMailbox(db.QueryRow(ctx, mailboxSelect+` WHERE m.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail: get mailbox: %w", err)
	}
	return m, nil
}

// GetMailboxByAccount returns the account's non-deleted mailbox.
func GetMailboxByAccount(ctx context.Context, db DB, accountID string) (*Mailbox, error) {
	m, err := scanMailbox(db.QueryRow(ctx, mailboxSelect+
		` WHERE m.owner_account_id = $1::uuid AND m.status <> 'deleted'`, accountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail: get account mailbox: %w", err)
	}
	return m, nil
}

// GetMailboxByAddress returns the non-deleted mailbox for an address.
func GetMailboxByAddress(ctx context.Context, db DB, address string) (*Mailbox, error) {
	m, err := scanMailbox(db.QueryRow(ctx, mailboxSelect+
		` WHERE m.address = $1 AND m.status <> 'deleted'`, strings.ToLower(address)))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail: get address mailbox: %w", err)
	}
	return m, nil
}

// ListMailboxes returns a page of admin-visible mailboxes plus the total count.
func ListMailboxes(ctx context.Context, db DB, f ListFilter) ([]Mailbox, int, error) {
	page, pageSize, offset := normalizeListPage(f.Page, f.PageSize)
	var where []string
	var args []any
	add := func(clause string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	if f.Status != "" {
		add("m.status = $%d", f.Status)
	}
	if f.OwnerType != "" {
		add("m.owner_type = $%d", f.OwnerType)
	}
	if f.Realm != "" {
		add("a.realm = $%d", f.Realm)
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		args = append(args, "%"+q+"%")
		idx := len(args)
		where = append(where, fmt.Sprintf(
			"(m.address ILIKE $%d OR m.display_name ILIKE $%d OR COALESCE(a.username,'') ILIKE $%d OR COALESCE(a.display_name,'') ILIKE $%d)",
			idx, idx, idx, idx))
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM mailboxes m LEFT JOIN accounts a ON a.id = m.owner_account_id`+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("mail: count mailboxes: %w", err)
	}

	args = append(args, pageSize, offset)
	rows, err := db.Query(ctx, mailboxSelect+clause+
		fmt.Sprintf(` ORDER BY m.created_at DESC, m.id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("mail: list mailboxes: %w", err)
	}
	defer rows.Close()

	items := make([]Mailbox, 0, pageSize)
	for rows.Next() {
		m, err := scanMailbox(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("mail: scan mailbox: %w", err)
		}
		items = append(items, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("mail: iterate mailboxes: %w", err)
	}
	_ = page
	return items, total, nil
}

func normalizeListPage(page, size int) (int, int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return page, size, (page - 1) * size
}

// ListAliases returns the non-deleted aliases of one mailbox.
func ListAliases(ctx context.Context, db DB, mailboxID string) ([]Alias, error) {
	rows, err := db.Query(ctx, `
		SELECT id::text, address, local_part, domain, mailbox_id::text, status, created_at
		FROM mail_aliases
		WHERE mailbox_id = $1::uuid AND status = 'active'
		ORDER BY created_at, id`, mailboxID)
	if err != nil {
		return nil, fmt.Errorf("mail: list aliases: %w", err)
	}
	defer rows.Close()
	var out []Alias
	for rows.Next() {
		var a Alias
		if err := rows.Scan(&a.ID, &a.Address, &a.LocalPart, &a.Domain, &a.MailboxID, &a.Status, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("mail: scan alias: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAliasByID returns one alias (active or deleted).
func GetAliasByID(ctx context.Context, db DB, id string) (*Alias, error) {
	var a Alias
	err := db.QueryRow(ctx, `
		SELECT id::text, address, local_part, domain, mailbox_id::text, status, created_at
		FROM mail_aliases WHERE id = $1::uuid`, id).
		Scan(&a.ID, &a.Address, &a.LocalPart, &a.Domain, &a.MailboxID, &a.Status, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail: get alias: %w", err)
	}
	return &a, nil
}

// ClaimDueJobs marks up to limit due jobs running and returns them.
func ClaimDueJobs(ctx context.Context, tx pgx.Tx, limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := tx.Query(ctx, `
		WITH due AS (
		  SELECT id FROM mail_jobs
		  WHERE status = 'pending' AND next_attempt_at <= now()
		  ORDER BY next_attempt_at
		  LIMIT $1
		  FOR UPDATE SKIP LOCKED
		)
		UPDATE mail_jobs j
		SET status = 'running', updated_at = now()
		FROM due
		WHERE j.id = due.id
		RETURNING j.id::text, j.action, j.mailbox_id::text, j.attempts, j.payload`, limit)
	if err != nil {
		return nil, fmt.Errorf("mail: claim jobs: %w", err)
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.Action, &j.MailboxID, &j.Attempts, &j.Payload); err != nil {
			return nil, fmt.Errorf("mail: scan job: %w", err)
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// CompleteJob marks a job done and clears its error.
func CompleteJob(ctx context.Context, db DB, id string) error {
	_, err := db.Exec(ctx, `UPDATE mail_jobs SET status='done', last_error=NULL, updated_at=now() WHERE id=$1::uuid`, id)
	return err
}

// RetryJob increments attempts and schedules the next run (or fails after max).
func RetryJob(ctx context.Context, db DB, id string, attempts int, cause error) error {
	maxAttempts := 8
	next := timeNow().Add(backoff(attempts))
	status := "pending"
	if attempts >= maxAttempts {
		status = "failed"
	}
	msg := ""
	if cause != nil {
		msg = truncateError(cause.Error(), 500)
	}
	_, err := db.Exec(ctx, `
		UPDATE mail_jobs
		SET status=$2, attempts=$3, last_error=$4, next_attempt_at=$5, updated_at=now()
		WHERE id=$1::uuid`, id, status, attempts, msg, next)
	return err
}

func backoff(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return time.Minute
	case attempts == 2:
		return 5 * time.Minute
	case attempts == 3:
		return 15 * time.Minute
	case attempts == 4:
		return time.Hour
	default:
		return 6 * time.Hour
	}
}

func truncateError(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// ReapStaleRunningJobs requeues jobs whose process died between claim and
// completion. A live worker refreshes updated_at while handling; engine calls
// are bounded by the HTTP client timeout, so age must exceed the claim batch.
func ReapStaleRunningJobs(ctx context.Context, db DB, age time.Duration) (int64, error) {
	tag, err := db.Exec(ctx, `
		UPDATE mail_jobs
		SET status='pending',
		    last_error=coalesce(last_error || ' | ', '') || 'recovered stale running job',
		    next_attempt_at=now(),
		    updated_at=now()
		WHERE status='running' AND updated_at < now() - make_interval(secs => $1)`,
		age.Seconds())
	if err != nil {
		return 0, fmt.Errorf("mail: reap stale jobs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// RetryFailedJobs requeues terminal failed jobs (optionally one mailbox).
func RetryFailedJobs(ctx context.Context, db DB, mailboxID string) (int64, error) {
	var (
		tag pgconn.CommandTag
		err error
	)
	if mailboxID == "" {
		tag, err = db.Exec(ctx, `
			UPDATE mail_jobs
			SET status='pending', attempts=0, next_attempt_at=now(), last_error=NULL, updated_at=now()
			WHERE status='failed'`)
	} else {
		tag, err = db.Exec(ctx, `
			UPDATE mail_jobs
			SET status='pending', attempts=0, next_attempt_at=now(), last_error=NULL, updated_at=now()
			WHERE status='failed' AND mailbox_id=$1::uuid`, mailboxID)
	}
	if err != nil {
		return 0, fmt.Errorf("mail: retry failed jobs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// AccountCandidate is one active account without a mailbox.
type AccountCandidate struct {
	ID          string
	Username    string
	DisplayName string
}

// ActiveAccountsWithoutMailbox returns active personal/sub accounts that have
// never had a mailbox. Deleted rows count: deleting a mailbox must not be
// undone by the next auto-provision scan; admins can still create one manually.
func ActiveAccountsWithoutMailbox(ctx context.Context, db DB, limit int) ([]AccountCandidate, error) {
	rows, err := db.Query(ctx, `
		SELECT a.id::text, a.username, a.display_name
		FROM accounts a
		WHERE a.status = 'active'
		  AND a.realm = 'internal'
		  AND a.actor_kind = 'human'
		  AND a.role <> 'admin' 
		  AND NOT EXISTS (
		    SELECT 1 FROM mailboxes m
		    WHERE m.owner_account_id = a.id
		  )
		ORDER BY a.created_at
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("mail: scan accounts: %w", err)
	}
	defer rows.Close()
	var out []AccountCandidate
	for rows.Next() {
		var c AccountCandidate
		if err := rows.Scan(&c.ID, &c.Username, &c.DisplayName); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ActiveProviderMailboxes returns active mailboxes that have an engine id.
func ActiveProviderMailboxes(ctx context.Context, db DB, limit int) ([]Mailbox, error) {
	rows, err := db.Query(ctx, mailboxSelect+`
		WHERE m.status = 'active' AND m.provider_account_id IS NOT NULL
		ORDER BY m.updated_at
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("mail: list usage mailboxes: %w", err)
	}
	defer rows.Close()
	var out []Mailbox
	for rows.Next() {
		m, err := scanMailbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// isUnique maps PostgreSQL 23505 to a domain conflict.
func isUnique(err error) (constraint string, ok bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return pgErr.ConstraintName, true
	}
	return "", false
}

// ErrFromUnique maps a unique violation to ErrAddressConflict/ErrOwnerConflict.
func ErrFromUnique(err error) error {
	constraint, ok := isUnique(err)
	if !ok {
		return err
	}
	switch constraint {
	case "mailboxes_account_uq", "mailboxes_agent_uq":
		return ErrOwnerConflict
	case "mailboxes_address_uq", "mail_aliases_address_uq", "mail_addresses_active_uq":
		return ErrAddressConflict
	default:
		return ErrAddressConflict
	}
}
