package contact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	netmail "net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/contact/export"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// Submission is one contact_submissions row.
type Submission struct {
	ID             string
	Source         string
	Company        string
	Industry       string
	ContactName    string
	Contact        string
	Payload        []byte
	Status         string
	EmailMessageID *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// PayloadFields are the payload keys the console/CSV render separately.
type PayloadFields struct {
	Scale           string           `json:"scale"`
	Topics          []string         `json:"topics"`
	OpenA           string           `json:"openA"`
	OpenB           string           `json:"openB"`
	ProfileCompany  string           `json:"profileCompany"`
	ProfileRole     string           `json:"profileRole"`
	ProfileIndustry string           `json:"profileIndustry"`
	Depts           []map[string]any `json:"depts"`
	PainPoints      []map[string]any `json:"painPoints"`
	HumanReview     any              `json:"humanReview"`
	Expectation     any              `json:"expectation"`
}

// Fields decodes the payload; malformed jsonb falls back to zero values
// instead of breaking the list.
func (s Submission) Fields() PayloadFields {
	var fields PayloadFields
	if len(s.Payload) > 0 {
		_ = json.Unmarshal(s.Payload, &fields)
	}
	return fields
}

// Personal reports the personal-lead marker using the stored payload.
func (s Submission) Personal() bool {
	return IsPersonal(s.Industry, s.Fields().OpenB)
}

// ListFilter is the admin list/export query.
type ListFilter struct {
	Status   string
	Type     string // "" | "personal" | "company"
	Q        string
	IDs      []string // optional export subset; empty means no id filter
	Page     int
	PageSize int
}

// personalExpr is shared by the list, count and export queries so a filtered
// page always matches its total. It is a constant expression, not user input.
// `payload.mode=personal` is included because the export view model and the web
// client already treat it as a personal lead; leaving it out made type filters
// and summary counts diverge for historical rows.
const personalExpr = `(regexp_replace(industry, '^[[:space:]]+|[[:space:]]+$', '', 'g') = '个人联系' OR regexp_replace(COALESCE(payload->>'openB', ''), '[[:space:]]', '', 'g') ~ '(^|;)page=contact-personal(;|$)' OR COALESCE(payload->>'mode', '') = 'personal')`

const submissionSelect = `
SELECT id::text, source, company, industry, contact_name, contact, payload, status,
       email_message_id, created_at, updated_at
FROM contact_submissions`

// Abuse bounds for the anonymous form. The per-IP HTTP limiter stops one
// source; these global bounds stop a distributed source from filling the mail
// quota, the notification outbox or the database without limit.
const (
	maxFormSubmissionsPerHour = 30
	maxPendingFormJobs        = 200
	// submitLockKey serializes the rolling-hour check and insert so two
	// concurrent submitters cannot both pass the cap.
	submitLockKey int64 = 0x636f6e73 // "cons"
)

// Submit validates and persists a public form submission plus its notification
// job. Validation errors are *ValidationError; ErrDisabled means the hub is off.
func (s *Service) Submit(ctx context.Context, in SubmitInput) (string, error) {
	norm, vErr := Normalize(in)
	if vErr != nil {
		return "", vErr
	}
	return s.SubmitNormalized(ctx, norm)
}

// SubmitNormalized persists an already validated submission.
func (s *Service) SubmitNormalized(ctx context.Context, n Normalized) (string, error) {
	if !s.Enabled() {
		return "", ErrDisabled
	}
	payload, err := n.Payload()
	if err != nil {
		return "", fmt.Errorf("contact: encode payload: %w", err)
	}
	var id string
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, submitLockKey); err != nil {
			return fmt.Errorf("contact: lock submissions: %w", err)
		}
		var recent, pending int
		if err := tx.QueryRow(ctx, `
SELECT count(*) FROM contact_submissions
WHERE source = 'form' AND created_at > now() - interval '1 hour'`).Scan(&recent); err != nil {
			return fmt.Errorf("contact: count recent submissions: %w", err)
		}
		if recent >= maxFormSubmissionsPerHour {
			return ErrSubmitRateLimited
		}
		if err := tx.QueryRow(ctx, `
SELECT count(*) FROM contact_mail_jobs
WHERE kind = 'form' AND status IN ('pending', 'running')`).Scan(&pending); err != nil {
			return fmt.Errorf("contact: count pending form jobs: %w", err)
		}
		if pending >= maxPendingFormJobs {
			return ErrSubmitBacklog
		}
		if err := tx.QueryRow(ctx, `
INSERT INTO contact_submissions (source, company, industry, contact_name, contact, payload)
VALUES ('form', $1, $2, $3, $4, $5::jsonb)
RETURNING id::text`,
			n.Company, n.Industry, n.ContactName, n.Contact, payload).Scan(&id); err != nil {
			return fmt.Errorf("contact: insert submission: %w", err)
		}
		// The notification job is part of the same commit: a stored lead always
		// has exactly one form job (unique partial index). Sending is async.
		if _, err := tx.Exec(ctx, `
INSERT INTO contact_mail_jobs (submission_id, kind) VALUES ($1::uuid, 'form')
ON CONFLICT DO NOTHING`, id); err != nil {
			return fmt.Errorf("contact: enqueue notification: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	s.notify()
	return id, nil
}

// List returns one page of submissions plus the matching total.
func (s *Service) List(ctx context.Context, filter ListFilter) ([]Submission, int, error) {
	if !s.Enabled() {
		return nil, 0, ErrDisabled
	}
	where, args, apiErr := submissionWhere(filter)
	if apiErr != nil {
		return nil, 0, apiErr
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM contact_submissions`+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("contact: count submissions: %w", err)
	}
	_, pageSize, offset := normalizeContactPage(filter.Page, filter.PageSize)
	args = append(args, pageSize, offset)
	rows, err := s.pool.Query(ctx, submissionSelect+clause+
		fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("contact: list submissions: %w", err)
	}
	defer rows.Close()
	items := make([]Submission, 0, pageSize)
	for rows.Next() {
		item, scanErr := scanSubmission(rows)
		if scanErr != nil {
			return nil, 0, fmt.Errorf("contact: scan submission: %w", scanErr)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("contact: iterate submissions: %w", err)
	}
	return items, total, nil
}

// ExportCSV returns every matching submission as an 18-column CSV document
// (UTF-8 BOM included). The export is not paginated, but it is bounded by the
// same row budget as the other tabular formats.
func (s *Service) ExportCSV(ctx context.Context, filter ListFilter) ([]byte, error) {
	max := export.MaxLeadsFor(export.FormatCSV)
	items, err := s.exportSubmissions(ctx, filter, max+1)
	if err != nil {
		return nil, err
	}
	if len(items) > max {
		return nil, fmt.Errorf("%w: csv supports at most %d leads", export.ErrTooManyLeads, max)
	}
	return RenderCSV(items), nil
}

// ExportResult is one rendered export document.
type ExportResult struct {
	Bytes       []byte
	Filename    string
	ContentType string
}

// ExportDocument renders every matching submission in the requested format
// (csv|xlsx|html|pdf|png). CSV keeps the legacy 18-column contract; the other
// formats share the solid-glass presentation model in internal/contact/export.
func (s *Service) ExportDocument(ctx context.Context, filter ListFilter, format export.Format) (ExportResult, error) {
	max := export.MaxLeadsFor(format)
	items, err := s.exportSubmissions(ctx, filter, max+1)
	if err != nil {
		return ExportResult{}, err
	}
	if len(items) > max {
		return ExportResult{}, fmt.Errorf("%w: %s supports at most %d leads", export.ErrTooManyLeads, format, max)
	}
	now := s.now()
	docFilter := export.Filter{
		Status: filter.Status, Type: filter.Type, Query: filter.Q, IDs: len(filter.IDs),
	}
	var csvPayload []byte
	if format == export.FormatCSV {
		csvPayload = RenderCSV(items)
	}
	doc := export.NewDocument(toExportSubmissions(items), docFilter, csvPayload, now)
	payload, err := doc.Render(format)
	if err != nil {
		return ExportResult{}, err
	}
	return ExportResult{
		Bytes:       payload,
		Filename:    export.Filename(format, now),
		ContentType: format.ContentType(),
	}, nil
}

func toExportSubmissions(items []Submission) []export.Submission {
	out := make([]export.Submission, 0, len(items))
	for _, item := range items {
		out = append(out, export.Submission{
			ID:          item.ID,
			Source:      item.Source,
			Company:     item.Company,
			Industry:    item.Industry,
			ContactName: item.ContactName,
			Contact:     item.Contact,
			Payload:     item.Payload,
			Status:      item.Status,
			CreatedAt:   item.CreatedAt,
		})
	}
	return out
}

func (s *Service) exportSubmissions(ctx context.Context, filter ListFilter, limit int) ([]Submission, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	filter.Page = 0
	where, args, apiErr := submissionWhere(filter)
	if apiErr != nil {
		return nil, apiErr
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	query := submissionSelect + clause + ` ORDER BY created_at DESC, id DESC`
	if limit > 0 {
		args = append(args, limit)
		query += fmt.Sprintf(" LIMIT $%d", len(args))
	}
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("contact: export submissions: %w", err)
	}
	defer rows.Close()
	items := make([]Submission, 0, 128)
	for rows.Next() {
		item, scanErr := scanSubmission(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("contact: scan export row: %w", scanErr)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("contact: iterate export rows: %w", err)
	}
	return items, nil
}

// PatchStatus moves one lead to another status and writes the audit fact in
// the same transaction.
func (s *Service) PatchStatus(ctx context.Context, id, status string, actor mail.Actor) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	status = strings.TrimSpace(status)
	if !ValidStatus(status) {
		return ErrInvalidStatus
	}
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var previous string
		err := tx.QueryRow(ctx, `
SELECT status FROM contact_submissions WHERE id = $1::uuid FOR UPDATE`, id).Scan(&previous)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("contact: load submission for update: %w", err)
		}
		if previous == status {
			return nil
		}
		if _, err := tx.Exec(ctx, `
UPDATE contact_submissions SET status = $2, updated_at = now() WHERE id = $1::uuid`, id, status); err != nil {
			return fmt.Errorf("contact: update submission status: %w", err)
		}
		return insertAudit(ctx, tx, actor, "contact.submission.update",
			"更新联系线索状态："+StatusLabel(previous)+" → "+StatusLabel(status),
			"contact_submission", id, map[string]any{
				"submissionId": id, "from": previous, "to": status,
			})
	})
	if err != nil {
		return err
	}
	s.notify()
	return nil
}

// ---------------------------------------------------------------------------
// Subscriptions
// ---------------------------------------------------------------------------

// Subscription is one contact_subscriptions row.
type Subscription struct {
	ID            string
	Email         string
	Active        bool
	CreatedAt     time.Time
	CreatedByName string
}

// ListSubscriptions returns every subscription, active first. The creator name
// is part of the admin contract: when an account loses contact:manage, the
// operator must be able to see which subscriptions it added.
func (s *Service) ListSubscriptions(ctx context.Context) ([]Subscription, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	rows, err := s.pool.Query(ctx, `
SELECT s.id::text, s.email, s.active, s.created_at, COALESCE(a.username, '')
FROM contact_subscriptions s
LEFT JOIN accounts a ON a.id = s.created_by
ORDER BY s.active DESC, s.created_at DESC, s.id DESC`)
	if err != nil {
		return nil, fmt.Errorf("contact: list subscriptions: %w", err)
	}
	defer rows.Close()
	items := make([]Subscription, 0, 8)
	for rows.Next() {
		var item Subscription
		if err := rows.Scan(&item.ID, &item.Email, &item.Active, &item.CreatedAt, &item.CreatedByName); err != nil {
			return nil, fmt.Errorf("contact: scan subscription: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// maxActiveSubscribers matches webmail.Send's 100-recipient ceiling; adding a
// 101st would make every notification fail as a whole.
const (
	maxActiveSubscribers = 100
	// subscriptionLockKey serializes add/reactivate decisions so two concurrent
	// requests cannot both pass the 100-slot pre-check. Distinct from the
	// worker's session-level "cont" lock.
	subscriptionLockKey int64 = 0x636f6e75
)

// ActiveSubscriberEmails returns the lowercase addresses that receive form
// notifications and inbound forwards. Invalid historical rows are skipped so
// one bad address cannot fail the entire Bcc batch.
func (s *Service) ActiveSubscriberEmails(ctx context.Context) ([]string, error) {
	if s.pool == nil {
		return nil, ErrDisabled
	}
	rows, err := s.pool.Query(ctx, `
SELECT email FROM contact_subscriptions WHERE active ORDER BY email LIMIT $1`, maxActiveSubscribers)
	if err != nil {
		return nil, fmt.Errorf("contact: list active subscribers: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0, 8)
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, fmt.Errorf("contact: scan subscriber: %w", err)
		}
		normalized, normErr := NormalizeSubscriptionEmail(email)
		if normErr != nil {
			s.log.Warn("contact: skip invalid subscriber", "error", normErr)
			continue
		}
		out = append(out, normalized)
	}
	return out, rows.Err()
}

// AddSubscription inserts or re-activates a subscriber and audits the write.
func (s *Service) AddSubscription(ctx context.Context, email string, createdBy *string, actor mail.Actor) (Subscription, error) {
	if !s.Enabled() {
		return Subscription{}, ErrDisabled
	}
	normalized, err := NormalizeSubscriptionEmail(email)
	if err != nil {
		return Subscription{}, err
	}
	var item Subscription
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, subscriptionLockKey); err != nil {
			return fmt.Errorf("contact: lock subscriptions: %w", err)
		}
		var existingActive bool
		existingErr := tx.QueryRow(ctx, `SELECT active FROM contact_subscriptions WHERE email = $1`, normalized).Scan(&existingActive)
		switch {
		case errors.Is(existingErr, pgx.ErrNoRows):
			var active int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM contact_subscriptions WHERE active`).Scan(&active); err != nil {
				return fmt.Errorf("contact: count active subscriptions: %w", err)
			}
			if active >= maxActiveSubscribers {
				return ErrTooManySubscribers
			}
		case existingErr != nil:
			return fmt.Errorf("contact: load subscription: %w", existingErr)
		case !existingActive:
			// Reactivation must enforce the same cap. Counting only on the
			// insert path let 100 active rows plus a reactivated row become 101,
			// while ActiveSubscriberEmails silently truncated the batch.
			var active int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM contact_subscriptions WHERE active`).Scan(&active); err != nil {
				return fmt.Errorf("contact: count active subscriptions: %w", err)
			}
			if active >= maxActiveSubscribers {
				return ErrTooManySubscribers
			}
		}
		if err := tx.QueryRow(ctx, `
INSERT INTO contact_subscriptions (email, created_by) VALUES ($1, $2::uuid)
ON CONFLICT (email) DO UPDATE
SET active = true,
    created_by = COALESCE(contact_subscriptions.created_by, EXCLUDED.created_by),
    updated_at = now()
RETURNING id::text, email, active, created_at`,
			normalized, createdBy).Scan(&item.ID, &item.Email, &item.Active, &item.CreatedAt); err != nil {
			return fmt.Errorf("contact: add subscription: %w", err)
		}
		return insertAudit(ctx, tx, actor, "contact.subscription.add",
			"新增联系订阅邮箱："+normalized, "contact_subscription", item.ID, map[string]any{
				"subscriptionId": item.ID, "email": normalized,
			})
	})
	if err != nil {
		return Subscription{}, err
	}
	s.notify()
	return item, nil
}

// DisableSubscription deactivates a subscriber (soft delete) and audits it.
func (s *Service) DisableSubscription(ctx context.Context, id string, actor mail.Actor) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var email string
		err := tx.QueryRow(ctx, `
UPDATE contact_subscriptions SET active = false, updated_at = now()
WHERE id = $1::uuid
RETURNING email`, id).Scan(&email)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("contact: disable subscription: %w", err)
		}
		return insertAudit(ctx, tx, actor, "contact.subscription.remove",
			"停用联系订阅邮箱："+email, "contact_subscription", id, map[string]any{
				"subscriptionId": id, "email": email,
			})
	})
	if err != nil {
		return err
	}
	s.notify()
	return nil
}

// DisableSubscriptionsCreatedBy deactivates every active subscription added by
// one account. Called when that account loses contact:manage or is banned, so a
// revoked principal stops receiving new lead PII. Returns the disabled count.
func (s *Service) DisableSubscriptionsCreatedBy(ctx context.Context, accountID string, actor mail.Actor) (int64, error) {
	if !s.Enabled() {
		return 0, ErrDisabled
	}
	type row struct{ id, email string }
	var disabled int64
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, subscriptionLockKey); err != nil {
			return fmt.Errorf("contact: lock subscriptions: %w", err)
		}
		rows, err := tx.Query(ctx, `
SELECT id::text, email FROM contact_subscriptions
WHERE created_by = $1::uuid AND active
FOR UPDATE`, accountID)
		if err != nil {
			return fmt.Errorf("contact: list subscriptions by creator: %w", err)
		}
		var items []row
		for rows.Next() {
			var item row
			if err := rows.Scan(&item.id, &item.email); err != nil {
				rows.Close()
				return fmt.Errorf("contact: scan subscription by creator: %w", err)
			}
			items = append(items, item)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("contact: read subscriptions by creator: %w", err)
		}
		if len(items) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `
UPDATE contact_subscriptions SET active = false, updated_at = now()
WHERE created_by = $1::uuid AND active`, accountID); err != nil {
			return fmt.Errorf("contact: disable subscriptions by creator: %w", err)
		}
		for _, item := range items {
			if err := insertAudit(ctx, tx, actor, "contact.subscription.remove",
				"自动停用联系订阅邮箱（创建者失去管理能力）："+item.email,
				"contact_subscription", item.id, map[string]any{
					"subscriptionId": item.id, "email": item.email,
					"creatorAccountId": accountID, "reason": "creator_lost_manage",
				}); err != nil {
				return err
			}
		}
		disabled = int64(len(items))
		return nil
	})
	if err != nil {
		return 0, err
	}
	if disabled > 0 {
		s.notify()
	}
	return disabled, nil
}

// DisableOrphanedSubscriptions is the periodic safety net for subscriptions
// whose creator lost access without going through the revoke/ban handlers
// (expired grants, missed hooks, future removal paths). It disables rows whose
// creator is banned or has no unexpired contact:manage from self/parent.
func (s *Service) DisableOrphanedSubscriptions(ctx context.Context) (int64, error) {
	if !s.Enabled() {
		return 0, ErrDisabled
	}
	type row struct{ id, email string }
	var disabled int64
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, subscriptionLockKey); err != nil {
			return fmt.Errorf("contact: lock subscriptions: %w", err)
		}
		rows, err := tx.Query(ctx, `
SELECT s.id::text, s.email
FROM contact_subscriptions s
JOIN accounts a ON a.id = s.created_by
LEFT JOIN accounts p ON p.id = a.parent_id
WHERE s.active
  AND (
    a.status <> 'active'
    OR (p.id IS NOT NULL AND p.status <> 'active')
    OR (
      a.role <> 'admin'
      AND NOT EXISTS (
        SELECT 1 FROM capability_grants g
        WHERE g.capability_slug = 'contact:manage'
          AND (g.account_id = a.id OR (a.parent_id IS NOT NULL AND g.account_id = a.parent_id))
          AND (g.expires_at IS NULL OR g.expires_at > now())
      )
    )
  )
FOR UPDATE OF s`)
		if err != nil {
			return fmt.Errorf("contact: list orphaned subscriptions: %w", err)
		}
		var items []row
		for rows.Next() {
			var item row
			if err := rows.Scan(&item.id, &item.email); err != nil {
				rows.Close()
				return fmt.Errorf("contact: scan orphaned subscription: %w", err)
			}
			items = append(items, item)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("contact: read orphaned subscriptions: %w", err)
		}
		if len(items) == 0 {
			return nil
		}
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.id)
		}
		if _, err := tx.Exec(ctx, `
UPDATE contact_subscriptions SET active = false, updated_at = now()
WHERE id = ANY($1::uuid[])`, ids); err != nil {
			return fmt.Errorf("contact: disable orphaned subscriptions: %w", err)
		}
		actor := mail.Actor{Name: workerActorName}
		for _, item := range items {
			if err := insertAudit(ctx, tx, actor, "contact.subscription.remove",
				"自动停用联系订阅邮箱（创建者已失去管理能力）："+item.email,
				"contact_subscription", item.id, map[string]any{
					"subscriptionId": item.id, "email": item.email,
					"reason": "creator_inactive_or_unmanaged",
				}); err != nil {
				return err
			}
		}
		disabled = int64(len(items))
		return nil
	})
	if err != nil {
		return 0, err
	}
	if disabled > 0 {
		s.notify()
	}
	return disabled, nil
}

// subscriptionEmailPattern is deliberately conservative: lowercase local part
// plus at least one dot in the domain. webmail.Send re-validates with net/mail.
var subscriptionEmailPattern = regexp.MustCompile(`^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// NormalizeSubscriptionEmail lowercases and validates a subscriber address.
func NormalizeSubscriptionEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "\x00", "")))
	if email == "" || len(email) > 320 || strings.Contains(email, "..") || !subscriptionEmailPattern.MatchString(email) {
		return "", ErrInvalidEmail
	}
	// webmail.Send re-validates every recipient with net/mail; reject the same
	// shapes here so one malformed subscription cannot fail the whole batch.
	parsed, err := netmail.ParseAddress(email)
	if err != nil || parsed.Name != "" || !strings.EqualFold(parsed.Address, email) {
		return "", ErrInvalidEmail
	}
	return email, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func submissionWhere(filter ListFilter) ([]string, []any, error) {
	var where []string
	var args []any
	if filter.Status != "" {
		if !ValidStatus(filter.Status) {
			return nil, nil, ErrInvalidFilter
		}
		args = append(args, filter.Status)
		where = append(where, fmt.Sprintf("status = $%d", len(args)))
	}
	switch filter.Type {
	case "":
	case "personal":
		where = append(where, personalExpr)
	case "company":
		where = append(where, "NOT "+personalExpr)
	default:
		return nil, nil, ErrInvalidFilter
	}
	if q := strings.TrimSpace(filter.Q); q != "" {
		args = append(args, "%"+q+"%")
		idx := len(args)
		where = append(where, fmt.Sprintf(
			"(company ILIKE $%d OR contact ILIKE $%d OR contact_name ILIKE $%d OR COALESCE(payload->>'openA','') ILIKE $%d)",
			idx, idx, idx, idx))
	}
	if len(filter.IDs) > 0 {
		args = append(args, filter.IDs)
		where = append(where, fmt.Sprintf("id = ANY($%d::uuid[])", len(args)))
	}
	return where, args, nil
}

func normalizeContactPage(page, pageSize int) (int, int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize, (page - 1) * pageSize
}

func scanSubmission(row pgx.Row) (Submission, error) {
	var item Submission
	err := row.Scan(
		&item.ID, &item.Source, &item.Company, &item.Industry, &item.ContactName,
		&item.Contact, &item.Payload, &item.Status, &item.EmailMessageID,
		&item.CreatedAt, &item.UpdatedAt,
	)
	return item, err
}
