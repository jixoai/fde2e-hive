package contact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/contact/export"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/webmail"
)

// contact_mail_seen.outcome values. Besides forwarded/failed, the skip values
// make "nothing was forwarded, and why" a durable fact instead of an implicit
// re-scan every tick.
const (
	OutcomeForwarded            = "forwarded"
	OutcomeSkippedSubscriber    = "skipped_subscriber"
	OutcomeSkippedInitial       = "skipped_initial"
	OutcomeSkippedNoSubscribers = "skipped_no_subscribers"
	OutcomeSkippedSelf          = "skipped_self"
	OutcomeSkippedAuto          = "skipped_auto"
	OutcomeSkippedThrottled     = "skipped_throttled"
	OutcomeFailed               = "failed"
)

// maxInboundForwardsPerHour bounds contact@ forwarding for one rolling hour.
// The daily mail quota is shared with form notifications; without this cap a
// mail bomb sent to contact@ can consume the whole day and starve the form
// channel. Throttled mails are recorded and marked read, never retried.
const maxInboundForwardsPerHour = 30

// inboundBatch is the page size. A pass walks pages until it hits a page that
// contains an already-seen id (steady state: the first page) or the cap below.
// This closes the burst hole where >50 messages arrived between two polls and
// the oldest ones could never re-enter a fixed latest-50 window.
const inboundBatch = 50

// baselineSentinelID is a durable "first pass done" marker. Without it an
// empty Inbox at deployment writes no contact_mail_seen rows, so the first real
// message would still look like history and be swallowed by the baseline.
const baselineSentinelID = "__hive_contact_baseline_done__"

// inboundScanLimit bounds one pass (20 pages); the baseline pass may walk
// further because it must mark the pre-existing history.
const (
	inboundScanLimit         = 20 * inboundBatch
	inboundBaselineScanLimit = 100 * inboundBatch
)

// SeenRecord is one contact_mail_seen row.
type SeenRecord struct {
	EmailID    string
	FromEmail  string
	Subject    string
	ReceivedAt *time.Time
	Outcome    string
}

// SeenStore is the dedupe/baseline store for inbound mail. It is an interface
// so the first-run baseline and subscriber exclusion are unit-testable without
// PostgreSQL.
type SeenStore interface {
	Contains(ctx context.Context, ids []string) (map[string]bool, error)
	Record(ctx context.Context, rec SeenRecord) error
	// Empty reports whether no mail has ever been recorded (first ever pass).
	Empty(ctx context.Context) (bool, error)
	// FailedIDs returns retryable rows even when they sit below an already-seen
	// page (the normal newest-first page break would otherwise never reach them).
	FailedIDs(ctx context.Context, limit int) ([]string, error)
	// RecentOutcomeCount counts rows with one outcome since a timestamp; the
	// worker uses it to enforce the rolling inbound forwarding budget.
	RecentOutcomeCount(ctx context.Context, outcome string, since time.Time) (int, error)
}

// InboundStats summarizes one poll.
type InboundStats struct {
	Scanned              int
	Forwarded            int
	SkippedSubscriber    int
	SkippedInitial       int
	SkippedSelf          int
	SkippedNoSubscribers int
	SkippedAuto          int
	SkippedThrottled     int
	Failed               int
}

// Any reports whether the pass recorded anything new (seen-but-unchanged polls
// stay quiet in the log).
func (s InboundStats) Any() bool {
	return s.Forwarded+s.SkippedSubscriber+s.SkippedInitial+s.SkippedSelf+
		s.SkippedNoSubscribers+s.SkippedAuto+s.SkippedThrottled+s.Failed > 0
}

// ensureMailbox returns the contact@ control-plane row, provisioning it
// idempotently under the contact-hub AI employee account on first use.
func (s *Service) ensureMailbox(ctx context.Context) (*mail.Mailbox, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	address := s.Address()
	mb, err := mail.GetMailboxByAddress(ctx, s.pool, address)
	if err == nil {
		if !s.mailboxOwnedByHub(mb) {
			// Fail closed: never adopt an employee/self-registered account
			// mailbox that happens to use the configured address.
			return nil, fmt.Errorf("contact: mailbox %s is not owned by %s (owner=%s)", address, mailboxOwnerRef, mb.OwnerType)
		}
		return mb, nil
	}
	if !errors.Is(err, mail.ErrNotFound) {
		return nil, fmt.Errorf("contact: load mailbox %s: %w", address, err)
	}
	ownerAccountID, acctErr := s.ensureAgentAccount(ctx)
	if acctErr != nil {
		return nil, acctErr
	}
	created, createErr := s.mailSvc.CreateMailbox(ctx, mail.CreateMailboxParams{
		OwnerType:      "account",
		OwnerAccountID: &ownerAccountID,
		LocalPart:      s.local,
		DisplayName:    mailboxName,
		Actor:          mail.Actor{Name: workerActorName},
	})
	if createErr != nil {
		// A concurrent starter may have won the race; re-read before failing.
		if existing, retryErr := mail.GetMailboxByAddress(ctx, s.pool, address); retryErr == nil {
			if !s.mailboxOwnedByHub(existing) {
				return nil, fmt.Errorf("contact: mailbox %s was created by another owner (owner=%s)", address, existing.OwnerType)
			}
			return existing, nil
		}
		return nil, fmt.Errorf("contact: create mailbox %s: %w", address, createErr)
	}
	s.log.Info("contact: mailbox provisioned", "address", created.Address, "status", created.Status)
	return created, nil
}

// contactAgentUsername is the normalized username of the contact-hub AI
// employee account (matches migration 0044 owner_ref normalization).
func contactAgentUsername() string {
	return normalizeAgentUsername(mailboxOwnerRef)
}

// normalizeAgentUsername applies the migration 0044 owner_ref normalization
// (lowercase alnum, at most 30 chars, at least 3 by appending "agent").
func normalizeAgentUsername(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	clean := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			clean = append(clean, c)
		}
	}
	if len(clean) > 30 {
		clean = clean[:30]
	}
	if len(clean) < 3 {
		clean = append(clean, []byte("agent")...)
	}
	return string(clean)
}

// ensureAgentAccount finds or creates the contact-hub AI employee account
// (realm=internal, actor_kind=agent) that owns the contact mailbox, then
// idempotently ensures its default attachment to the HiveOwner (Owner
// requirement: every AI employee is attached to the super admin by default;
// change feat-agent-default-quick-access). Attach failures never fail mailbox
// provisioning; no qualifying admin skips silently.
//
// The username is globally unique (accounts_username_uq): a same-named
// human/external account MUST NOT be adopted as the contact agent (the reload
// path keeps the realm/actor_kind/status filter and fails clearly when the
// name belongs to another kind of account).
func (s *Service) ensureAgentAccount(ctx context.Context) (string, error) {
	username := s.agentUsername
	if username == "" {
		username = contactAgentUsername()
	}
	var id string
	err := s.pool.QueryRow(ctx, `
		SELECT id::text FROM accounts
		WHERE username = $1 AND realm = 'internal' AND actor_kind = 'agent' AND status = 'active'`, username).Scan(&id)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("contact: load agent account: %w", err)
		}
		err = s.pool.QueryRow(ctx, `
			INSERT INTO accounts (username, display_name, realm, actor_kind, role, status,
			                      must_change_password, initial_password_expires_at, created_via)
			VALUES ($1, 'FDE2E Contact', 'internal', 'agent', 'user', 'active',
			        true, now(), 'internal')
			ON CONFLICT (username) DO NOTHING
			RETURNING id::text`, username).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			// Lost the insert race or the username belongs to another account
			// kind: only an active internal agent may be adopted.
			if reloadErr := s.pool.QueryRow(ctx, `
				SELECT id::text FROM accounts
				WHERE username = $1 AND realm = 'internal' AND actor_kind = 'agent' AND status = 'active'`, username).Scan(&id); reloadErr != nil {
				return "", fmt.Errorf("contact: contact agent username %q is not an active internal agent account: %w", username, reloadErr)
			}
		} else if err != nil {
			return "", fmt.Errorf("contact: create agent account: %w", err)
		}
	}
	s.ensureDefaultAttachment(ctx, id)
	return id, nil
}

// ensureDefaultAttachment idempotently attaches the contact AI employee to the
// default HiveOwner (HIVE_ADMIN_USERNAME when it resolves to an active internal
// human admin, otherwise the earliest active internal human admin). Only an
// actual insert writes the audit fact; a missing admin skips silently.
func (s *Service) ensureDefaultAttachment(ctx context.Context, agentAccountID string) {
	mentorID, err := defaultMentorAccountID(ctx, s.pool, s.cfg.AdminUsername)
	if err != nil {
		s.log.Warn("contact: resolve default mentor failed", "error", err)
		return
	}
	if mentorID == "" || mentorID == agentAccountID {
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		s.log.Warn("contact: begin default attachment tx failed", "error", err)
		return
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// Validate the attachment target inside the tx: only an active internal
	// agent account may be attached (the agent may have been banned or its row
	// replaced between ensureAgentAccount and here).
	var targetRealm, targetKind, targetStatus string
	if err := tx.QueryRow(ctx, `
		SELECT realm, actor_kind, status FROM accounts WHERE id = $1::text::uuid FOR UPDATE`, agentAccountID).
		Scan(&targetRealm, &targetKind, &targetStatus); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.Warn("contact: load agent for default attachment failed", "error", err)
		}
		return
	}
	if targetRealm != "internal" || targetKind != "agent" || targetStatus != "active" {
		s.log.Warn("contact: skip default attachment: target is not an active internal agent",
			"agent_account_id", agentAccountID, "realm", targetRealm, "actor_kind", targetKind, "status", targetStatus)
		return
	}
	var attachmentID string
	// created_by = the admin (non-null): NULL is reserved for migration 0061
	// backfilled rows so migration Down never touches runtime attachments.
	err = tx.QueryRow(ctx, `
INSERT INTO agent_attachments (agent_account_id, mentor_account_id, expires_at, created_by)
SELECT $1::text::uuid, $2::text::uuid, NULL, $2::text::uuid
WHERE EXISTS (SELECT 1 FROM accounts m WHERE m.id = $2::text::uuid)
  AND EXISTS (SELECT 1 FROM accounts a WHERE a.id = $1::text::uuid AND a.realm = 'internal' AND a.actor_kind = 'agent' AND a.status = 'active')
ON CONFLICT (agent_account_id, mentor_account_id) WHERE revoked_at IS NULL DO NOTHING
RETURNING id::text`, agentAccountID, mentorID).Scan(&attachmentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return // already attached (idempotent)
	}
	if err != nil {
		s.log.Warn("contact: ensure default attachment failed", "error", err)
		return
	}
	if auditErr := audit.Insert(ctx, sqlcgen.New(tx), audit.Event{
		AccountID:  &agentAccountID,
		ActorName:  "contact",
		EventType:  "agent.attachment.create",
		Summary:    "默认挂靠 contact AI 员工到 HiveOwner",
		Severity:   audit.SeverityInfo,
		TargetKind: "agent_attachment",
		TargetID:   &attachmentID,
		Meta: map[string]any{
			"attachmentId":    attachmentID,
			"agentAccountId":  agentAccountID,
			"mentorAccountId": mentorID,
			"auto":            true,
			"reason":          "default_owner",
			"source":          "contact",
		},
	}); auditErr != nil {
		s.log.Warn("contact: default attachment audit failed", "error", auditErr)
		return
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		s.log.Warn("contact: commit default attachment failed", "error", commitErr)
	}
}

// defaultMentorAccountID resolves the default HiveOwner mentor: the configured
// HIVE_ADMIN_USERNAME when it matches an active internal human admin, otherwise
// the earliest active internal human admin. Empty means no qualifying admin.
func defaultMentorAccountID(ctx context.Context, pool *pgxpool.Pool, adminUsername string) (string, error) {
	if name := strings.ToLower(strings.TrimSpace(adminUsername)); name != "" {
		var id string
		err := pool.QueryRow(ctx, `
			SELECT id::text FROM accounts
			WHERE username = $1 AND realm = 'internal' AND actor_kind = 'human'
			  AND role = 'admin' AND status = 'active'`, name).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	var id string
	err := pool.QueryRow(ctx, `
		SELECT id::text FROM accounts
		WHERE realm = 'internal' AND actor_kind = 'human' AND role = 'admin' AND status = 'active'
		ORDER BY created_at ASC, id ASC
		LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

// mailboxOwnedByHub is the single ownership predicate for the contact mailbox:
// an account-type mailbox owned by an internal AI employee whose username is
// the normalized contact-hub agent username.
func mailboxOwnedByHub(mb *mail.Mailbox) bool {
	return mailboxOwnedByAgentUsername(mb, contactAgentUsername())
}

// mailboxOwnedByAgentUsername is mailboxOwnedByHub parameterised by the
// expected agent username (Service-level override for tests).
func mailboxOwnedByAgentUsername(mb *mail.Mailbox, agentUsername string) bool {
	if mb == nil || mb.OwnerType != "account" || mb.OwnerActorKind != "agent" || mb.OwnerUsername == nil {
		return false
	}
	return *mb.OwnerUsername == agentUsername
}

func (s *Service) mailboxOwnedByHub(mb *mail.Mailbox) bool {
	username := s.agentUsername
	if username == "" {
		username = contactAgentUsername()
	}
	return mailboxOwnedByAgentUsername(mb, username)
}

// processInbound runs one inbox pass for the already-ensured mailbox.
func (s *Service) processInbound(ctx context.Context, mb *mail.Mailbox) {
	if mb.Status != "active" {
		s.log.Debug("contact: mailbox not active; inbound skipped", "address", mb.Address, "status", mb.Status)
		return
	}
	emails, err := s.ActiveSubscriberEmails(ctx)
	if err != nil {
		s.log.Error("contact: load subscribers for inbound failed", "error", err)
		return
	}
	subscribers := make(map[string]struct{}, len(emails))
	for _, email := range emails {
		subscribers[email] = struct{}{}
	}
	stats, err := RunInboundPass(ctx, s.webmail, &pgSeenStore{pool: s.pool}, mb, subscribers, s.log)
	if err != nil {
		s.log.Warn("contact: inbound pass failed", "error", err)
		return
	}
	if stats.Any() {
		s.log.Info("contact: inbound pass",
			"scanned", stats.Scanned, "forwarded", stats.Forwarded,
			"skippedSubscriber", stats.SkippedSubscriber, "skippedInitial", stats.SkippedInitial,
			"skippedSelf", stats.SkippedSelf, "skippedNoSubscribers", stats.SkippedNoSubscribers,
			"skippedAuto", stats.SkippedAuto, "failed", stats.Failed)
	}
}

// RunInboundPass polls the contact inbox once:
//   - the first ever pass (seen store empty) records the existing inbox as
//     skipped_initial and forwards nothing;
//   - subsequent passes ignore already-seen ids, skip mails whose sender is a
//     subscriber (loop protection) or the contact address itself, and forward
//     everything else to all active subscribers.
func RunInboundPass(ctx context.Context, w Webmail, seen SeenStore, mb *mail.Mailbox, subscribers map[string]struct{}, log *slog.Logger) (InboundStats, error) {
	var stats InboundStats
	if log == nil {
		log = slog.Default()
	}
	if w == nil || seen == nil || mb == nil {
		return stats, ErrDisabled
	}
	list, err := w.Mailboxes(ctx, mb)
	if err != nil {
		return stats, fmt.Errorf("contact: list mailboxes: %w", err)
	}
	inboxID := ""
	for _, item := range list.Items {
		if item.Role == "inbox" {
			inboxID = item.ID
			break
		}
	}
	if inboxID == "" {
		return stats, fmt.Errorf("contact: inbox mailbox not found for %s", mb.Address)
	}
	// A durable sentinel, not "any seen row", decides whether the first-run
	// baseline is complete. That also handles a crash mid-baseline: the remaining
	// history is still treated as history, never as new mail.
	sentinel, err := seen.Contains(ctx, []string{baselineSentinelID})
	if err != nil {
		return stats, fmt.Errorf("contact: read baseline sentinel: %w", err)
	}
	baseline := !sentinel[baselineSentinelID]
	forwardBudget := maxInboundForwardsPerHour
	if !baseline {
		recent, err := seen.RecentOutcomeCount(ctx, OutcomeForwarded, time.Now().Add(-time.Hour))
		if err != nil {
			return stats, fmt.Errorf("contact: count recent inbound forwards: %w", err)
		}
		if recent >= maxInboundForwardsPerHour {
			forwardBudget = 0
		} else {
			forwardBudget -= recent
		}
	}
	maxPages := inboundScanLimit / inboundBatch
	if baseline {
		maxPages = inboundBaselineScanLimit / inboundBatch
	}
	failedThisPass := map[string]bool{}
	pages := 0
	for pages < maxPages {
		// Query unread mail only. We mark each processed message $seen, so the
		// unread set shrinks as we work; new arrivals during a pass cannot shift
		// a fixed offset and older messages cannot fall out of a latest-N window.
		mails, err := w.Emails(ctx, mb, webmail.EmailQuery{
			MailboxID: inboxID, Unread: true, Limit: inboundBatch,
		})
		if err != nil {
			return stats, fmt.Errorf("contact: list unread inbox mails: %w", err)
		}
		if len(mails.Items) == 0 {
			break
		}
		ids := make([]string, 0, len(mails.Items))
		for _, item := range mails.Items {
			ids = append(ids, item.ID)
		}
		handled, err := seen.Contains(ctx, ids)
		if err != nil {
			return stats, fmt.Errorf("contact: read seen ids: %w", err)
		}
		for _, summary := range mails.Items {
			stats.Scanned++
			if summary.ID == "" {
				continue
			}
			if handled[summary.ID] {
				// Seen earlier but still unread (e.g. a mark-read failure or a
				// failure row being replayed); mark it so it leaves the query.
				if err := markInboundSeen(ctx, w, mb, summary.ID); err != nil {
					return stats, err
				}
				continue
			}
			_, fromEmail := firstAddress(summary.From)
			receivedAt := parseMailTime(summary.ReceivedAt)
			record := SeenRecord{
				EmailID: summary.ID, FromEmail: strings.ToLower(fromEmail),
				Subject: summary.Subject, ReceivedAt: receivedAt,
			}
			switch {
			case baseline:
				record.Outcome = OutcomeSkippedInitial
				stats.SkippedInitial++
			case strings.EqualFold(fromEmail, mb.Address):
				record.Outcome = OutcomeSkippedSelf
				stats.SkippedSelf++
			case isSubscriber(fromEmail, subscribers):
				record.Outcome = OutcomeSkippedSubscriber
				stats.SkippedSubscriber++
			case isAutoGenerated(fromEmail, summary.Subject):
				record.Outcome = OutcomeSkippedAuto
				stats.SkippedAuto++
			case len(subscribers) == 0:
				record.Outcome = OutcomeSkippedNoSubscribers
				stats.SkippedNoSubscribers++
			case forwardBudget <= 0:
				record.Outcome = OutcomeSkippedThrottled
				stats.SkippedThrottled++
			default:
				if err := forwardInbound(ctx, w, mb, summary.ID, subscribers); err != nil {
					log.Warn("contact: forward inbound failed", "email", summary.ID, "from", fromEmail, "error", err)
					record.Outcome = OutcomeFailed
					failedThisPass[summary.ID] = true
					stats.Failed++
				} else {
					record.Outcome = OutcomeForwarded
					forwardBudget--
					stats.Forwarded++
				}
			}
			if err := seen.Record(ctx, record); err != nil {
				// Abort before marking read: an unrecorded but read message would
				// disappear from the unread cursor and could never be retried.
				return stats, fmt.Errorf("contact: record inbound outcome for %s: %w", summary.ID, err)
			}
			// Mark read after recording: failed rows stay in the seen table for
			// the explicit FailedIDs retry, while leaving the unread query stable.
			if err := markInboundSeen(ctx, w, mb, summary.ID); err != nil {
				return stats, err
			}
		}
		pages++
		if len(mails.Items) < inboundBatch {
			break
		}
	}
	if pages >= maxPages {
		log.Warn("contact: inbound unread page cap reached", "scanned", stats.Scanned, "pages", pages, "baseline", baseline)
	}
	if !baseline && len(subscribers) > 0 && forwardBudget > 0 {
		// Retry failed rows explicitly: a failed message older than the first
		// already-seen page would never be revisited by the page break above.
		failed, err := seen.FailedIDs(ctx, 20)
		if err != nil {
			log.Warn("contact: load failed inbound ids failed", "error", err)
		} else {
			for _, id := range failed {
				if failedThisPass[id] {
					continue
				}
				if err := forwardInbound(ctx, w, mb, id, subscribers); err != nil {
					log.Warn("contact: retry failed inbound failed", "email", id, "error", err)
					continue
				}
				if err := seen.Record(ctx, SeenRecord{EmailID: id, Outcome: OutcomeForwarded}); err != nil {
					log.Warn("contact: record retried inbound failed", "email", id, "error", err)
				}
				stats.Forwarded++
				forwardBudget--
				if forwardBudget <= 0 {
					break
				}
			}
		}
	}
	if baseline && pages < maxPages {
		// Record the baseline fact even when the Inbox was empty; otherwise the
		// next real message would be treated as history and silently skipped.
		// If the page cap was reached, leave the sentinel absent so the next tick
		// continues the baseline instead of forwarding the remaining history.
		if err := seen.Record(ctx, SeenRecord{
			EmailID: baselineSentinelID, Subject: "contact baseline marker",
			Outcome: OutcomeSkippedInitial,
		}); err != nil {
			return stats, fmt.Errorf("contact: mark baseline: %w", err)
		}
	}
	return stats, nil
}

func markInboundSeen(ctx context.Context, w Webmail, mb *mail.Mailbox, id string) error {
	if _, err := w.SetKeywords(ctx, mb, id, map[string]bool{"$seen": true}); err != nil {
		return fmt.Errorf("contact: mark inbound mail %s read: %w", id, err)
	}
	return nil
}

// isAutoGenerated filters DSNs, bounce senders and auto-replies. Forwarding
// those can create a self-sustaining loop: a failed forward bounces back to
// contact@ with a new JMAP id, which would be forwarded again. This is a
// heuristic because the BFF summary does not expose Auto-Submitted yet.
func isAutoGenerated(fromEmail, subject string) bool {
	fromEmail = strings.TrimSpace(fromEmail)
	if fromEmail == "" {
		return true // DSNs may have a null envelope sender
	}
	local := strings.ToLower(fromEmail)
	if at := strings.LastIndex(local, "@"); at > 0 {
		local = local[:at]
	}
	switch local {
	case "mailer-daemon", "postmaster", "mail-daemon", "no-reply", "noreply",
		"bounce", "bounces", "dsn", "delivery-status", "autoreply":
		return true
	}
	for _, prefix := range []string{"microsoftexchange", "maildeliverysubsystem", "bounce+", "exchange+"} {
		if strings.HasPrefix(local, prefix) {
			return true
		}
	}
	s := strings.ToLower(subject)
	for _, marker := range []string{
		"undelivered mail", "undeliverable", "delivery status notification",
		"mail delivery failed", "delivery has failed", "delivery incomplete",
		"message not delivered", "cannot be delivered", "returned mail",
		"failure notice", "automatic reply", "auto-reply", "auto reply",
		"out of office", "autoreply", "退信", "投递失败", "无法投递",
		"自动回复", "自动答复",
	} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// forwardInbound loads the full mail and sends a text-only copy to every
// subscriber. Attachments are intentionally not forwarded in phase one.
func forwardInbound(ctx context.Context, w Webmail, mb *mail.Mailbox, emailID string, subscribers map[string]struct{}) error {
	detail, err := w.Email(ctx, mb, emailID, false)
	if err != nil {
		return fmt.Errorf("load mail %s: %w", emailID, err)
	}
	if detail.ID == "" {
		return fmt.Errorf("load mail %s: empty detail", emailID)
	}
	fromName, fromEmail := firstAddress(detail.From)
	if fromName == "" {
		fromName = "未知发件人"
	}
	subject := strings.TrimSpace(detail.Subject)
	if subject == "" {
		subject = "（无主题）"
	}
	received := detail.ReceivedAt
	if received == "" {
		received = time.Now().UTC().Format(time.RFC3339)
	}
	text := detail.Text
	if strings.TrimSpace(text) == "" {
		if strings.TrimSpace(detail.HTML) != "" {
			text = "（该邮件只有 HTML 正文；一期转发不包含 HTML，请在原邮箱查看）"
		} else {
			text = "（无正文）"
		}
	}

	var b strings.Builder
	b.WriteString("这是一封发往 contact 邮箱的外部来信（自动转发）。\n\n")
	fmt.Fprintf(&b, "原发件人：%s <%s>\n", fromName, strings.TrimSpace(fromEmail))
	fmt.Fprintf(&b, "原主题：%s\n", subject)
	fmt.Fprintf(&b, "收到时间：%s\n", received)
	fmt.Fprintf(&b, "原收件邮箱：%s\n", mb.Address)
	b.WriteString("（附件一期不转发）\n\n")
	b.WriteString("---------------- 原始正文 ----------------\n")
	b.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}

	emails := make([]string, 0, len(subscribers))
	for email := range subscribers {
		emails = append(emails, email)
	}
	key := forwardIdempotencyKey(emailID)
	result, err := w.Send(ctx, mb, webmail.SendRequest{
		RequestID: key,
		Bcc:       subscriberInputs(emails),
		Subject:   clipRunes("[转发] "+subject, 900),
		Text:      b.String(),
		HTML:      export.MailForwardHTML(fromName, fromEmail, subject, received, text, mb.Address, time.Now()),
	}, key, mail.Actor{Name: workerActorName})
	if err != nil {
		return fmt.Errorf("send forward: %w", err)
	}
	if !result.Sent {
		return fmt.Errorf("send forward: Sent copy failed: %s", result.SentError)
	}
	return nil
}

// forwardIdempotencyKey hashes the JMAP id so the key is always visible ASCII,
// independent of engine id characters.
func forwardIdempotencyKey(emailID string) string {
	sum := sha256.Sum256([]byte(emailID))
	return "contact-fwd-" + hex.EncodeToString(sum[:16])
}

func firstAddress(addresses []webmail.EmailAddress) (name, email string) {
	if len(addresses) == 0 {
		return "", ""
	}
	return strings.TrimSpace(addresses[0].Name), strings.TrimSpace(addresses[0].Email)
}

func isSubscriber(fromEmail string, subscribers map[string]struct{}) bool {
	email := strings.ToLower(strings.TrimSpace(fromEmail))
	if email == "" {
		return false
	}
	_, ok := subscribers[email]
	return ok
}

func parseMailTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			parsed = parsed.UTC()
			return &parsed
		}
	}
	return nil
}

// pgSeenStore is the PostgreSQL SeenStore.
type pgSeenStore struct {
	pool *pgxpool.Pool
}

func (p *pgSeenStore) Contains(ctx context.Context, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, `
SELECT email_id FROM contact_mail_seen WHERE email_id = ANY($1::text[]) AND outcome <> 'failed'`, ids)
	if err != nil {
		return nil, fmt.Errorf("contact: query seen ids: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("contact: scan seen id: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (p *pgSeenStore) Record(ctx context.Context, rec SeenRecord) error {
	_, err := p.pool.Exec(ctx, `
INSERT INTO contact_mail_seen (email_id, from_email, subject, received_at, outcome)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (email_id) DO UPDATE SET
  from_email = EXCLUDED.from_email,
  subject = EXCLUDED.subject,
  received_at = EXCLUDED.received_at,
  outcome = EXCLUDED.outcome`,
		rec.EmailID, clipRunes(rec.FromEmail, 320), clipRunes(cleanText(rec.Subject), 500),
		rec.ReceivedAt, rec.Outcome)
	if err != nil {
		return fmt.Errorf("contact: record seen mail: %w", err)
	}
	return nil
}

func (p *pgSeenStore) RecentOutcomeCount(ctx context.Context, outcome string, since time.Time) (int, error) {
	var count int
	if err := p.pool.QueryRow(ctx, `
SELECT count(*) FROM contact_mail_seen
WHERE outcome = $1 AND created_at >= $2`, outcome, since).Scan(&count); err != nil {
		return 0, fmt.Errorf("contact: count recent seen outcomes: %w", err)
	}
	return count, nil
}

func (p *pgSeenStore) FailedIDs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := p.pool.Query(ctx, `
SELECT email_id FROM contact_mail_seen WHERE outcome = 'failed' ORDER BY created_at LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("contact: query failed ids: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("contact: scan failed id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (p *pgSeenStore) Empty(ctx context.Context) (bool, error) {
	var empty bool
	if err := p.pool.QueryRow(ctx, `
SELECT NOT EXISTS (SELECT 1 FROM contact_mail_seen)`).Scan(&empty); err != nil {
		return false, fmt.Errorf("contact: check seen baseline: %w", err)
	}
	return empty, nil
}
