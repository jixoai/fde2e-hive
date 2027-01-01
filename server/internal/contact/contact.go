// Package contact implements the contact-hub control plane: public form
// submissions, the admin lead list/status/export, notification subscriptions
// and the contact@ mailbox worker (form notifications + inbound forwarding).
//
// The mail data plane stays in Stalwart: this package only uses the existing
// mail control plane (mailbox provisioning) and the Webmail BFF (JMAP send /
// list / get). There is no second SMTP or JMAP client here.
//
// Invariants:
//   - submissions are persisted before any notification is attempted; a mail
//     failure updates contact_mail_jobs and never rolls the lead back;
//   - all subscriber addresses are stored lowercase and validated once;
//   - inbound mails are deduplicated by JMAP email id (contact_mail_seen), and
//     the first ever pass records the existing inbox as skipped_initial so a
//     deployment never forwards history.
package contact

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/webmail"
)

// DefaultPollInterval is CONTACT_POLL_SECONDS' default.
const DefaultPollInterval = 60 * time.Second

// Socket labels used by the worker audit facts.
const (
	workerActorName = "contact-hub"
	mailboxOwnerRef = "contact-hub"
	mailboxName     = "FDE2E Contact"
)

// Errors surfaced to the HTTP layer.
var (
	ErrDisabled           = errors.New("contact: disabled")
	ErrNotFound           = errors.New("contact: not found")
	ErrInvalidStatus      = errors.New("contact: invalid status")
	ErrInvalidFilter      = errors.New("contact: invalid filter")
	ErrInvalidEmail       = errors.New("contact: invalid email")
	ErrTooManySubscribers = errors.New("contact: too many active subscribers")
	ErrSubmitRateLimited  = errors.New("contact: hourly submission cap reached")
	ErrSubmitBacklog      = errors.New("contact: notification backlog cap reached")
)

// MailControl is the mail control-plane surface contact needs. *mail.Service
// satisfies it.
type MailControl interface {
	Enabled() bool
	Config() mail.Config
	CreateMailbox(ctx context.Context, p mail.CreateMailboxParams) (*mail.Mailbox, error)
}

// Webmail is the JMAP surface contact needs. *webmail.Service satisfies it.
type Webmail interface {
	Mailboxes(ctx context.Context, mb *mail.Mailbox) (*webmail.MailboxList, error)
	Emails(ctx context.Context, mb *mail.Mailbox, q webmail.EmailQuery) (*webmail.EmailList, error)
	Email(ctx context.Context, mb *mail.Mailbox, id string, allowRemoteImages bool) (*webmail.EmailDetail, error)
	Send(ctx context.Context, mb *mail.Mailbox, req webmail.SendRequest, idempotencyKey string, actor mail.Actor) (*webmail.SendResult, error)
	SetKeywords(ctx context.Context, mb *mail.Mailbox, id string, changes map[string]bool) (map[string]bool, error)
}

// Config is the CONTACT_* configuration.
type Config struct {
	// Enabled is CONTACT_ENABLED. Without it every contact API answers 503 and
	// no worker starts, mirroring an unconfigured mail service.
	Enabled bool
	// Mailbox is CONTACT_MAILBOX (default contact@MAIL_DOMAIN).
	Mailbox string
	// PollInterval is CONTACT_POLL_SECONDS (default 60s).
	PollInterval time.Duration
	// SeedSubscribers is CONTACT_SEED_SUBSCRIBERS, inserted once (idempotent).
	SeedSubscribers []string
	// AdminUsername is HIVE_ADMIN_USERNAME: the preferred default mentor for the
	// contact-hub AI employee account. Empty or unmatched falls back to the
	// earliest active internal human admin.
	AdminUsername string
	// AgentUsername overrides the contact-hub AI employee username (default:
	// normalized mailboxOwnerRef "contacthub"). Deployments leave it empty; tests
	// inject a unique value so they never depend on shared database state.
	AgentUsername string
}

// Service owns the contact tables and the contact@ worker.
type Service struct {
	cfg     Config
	pool    *pgxpool.Pool
	mailSvc MailControl
	webmail Webmail
	log     *slog.Logger
	local   string // contact mailbox local part (lowercase)
	domain  string // contact mailbox domain (lowercase)
	now     func() time.Time
	// agentUsername is the normalized contact-hub AI employee username
	// (Config.AgentUsername override or the historical "contacthub").
	agentUsername string

	// subMu guards subscribers: the admin SSE endpoint subscribes to change
	// notifications and the write paths broadcast after commit. The hub is
	// in-process because Hive runs one API instance; a future multi-instance
	// deployment should switch this to PostgreSQL LISTEN/NOTIFY.
	subMu       sync.Mutex
	subscribers map[chan struct{}]struct{}
}

// New builds the service. mailSvc/webmailSvc may be nil; Enabled then reports
// false and every write path returns ErrDisabled.
func New(pool *pgxpool.Pool, mailSvc MailControl, webmailSvc Webmail, cfg Config, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = DefaultPollInterval
	}
	if cfg.PollInterval < 5*time.Second {
		cfg.PollInterval = 5 * time.Second
	}
	address := strings.ToLower(strings.TrimSpace(cfg.Mailbox))
	local, domain := splitAddress(address)
	agentUsername := contactAgentUsername()
	if strings.TrimSpace(cfg.AgentUsername) != "" {
		agentUsername = normalizeAgentUsername(cfg.AgentUsername)
	}
	s := &Service{
		cfg:           cfg,
		pool:          pool,
		mailSvc:       mailSvc,
		webmail:       webmailSvc,
		log:           logger,
		local:         local,
		domain:        domain,
		now:           time.Now,
		agentUsername: agentUsername,
		subscribers:   make(map[chan struct{}]struct{}),
	}
	return s
}

// Subscribe registers a change listener for the admin SSE endpoint. The
// returned cancel func is idempotent and must be called when the stream ends.
func (s *Service) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.subMu.Lock()
	s.subscribers[ch] = struct{}{}
	s.subMu.Unlock()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			s.subMu.Lock()
			delete(s.subscribers, ch)
			s.subMu.Unlock()
		})
	}
	return ch, cancel
}

// notify wakes every listener without blocking a writer when one stream is
// slow; each listener coalesces bursts because the channel has capacity one.
func (s *Service) notify() {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Config returns the normalized configuration.
func (s *Service) Config() Config { return s.cfg }

// Address is the normalized contact mailbox address.
func (s *Service) Address() string {
	if s.local == "" || s.domain == "" {
		return ""
	}
	return s.local + "@" + s.domain
}

// Enabled reports whether the hub may persist submissions and run its worker:
// explicit enablement, a database, and an enabled mail control plane whose
// primary domain matches the contact mailbox.
func (s *Service) Enabled() bool {
	if s == nil || !s.cfg.Enabled || s.pool == nil || s.webmail == nil {
		return false
	}
	if s.mailSvc == nil || !s.mailSvc.Enabled() {
		return false
	}
	if s.local == "" || s.domain == "" {
		return false
	}
	return s.domain == s.mailSvc.Config().Domain
}

// ActorFromSession renders the audit identity for a console caller.
func ActorFromSession(accountID, username string, ip, userAgent *string) mail.Actor {
	return mail.Actor{AccountID: &accountID, Name: username, IP: ip, UserAgent: userAgent}
}

// splitAddress lowercases and splits a full address. Empty parts mean invalid.
func splitAddress(address string) (local, domain string) {
	at := strings.LastIndex(address, "@")
	if at <= 0 || at == len(address)-1 {
		return "", ""
	}
	return address[:at], address[at+1:]
}

// insertAudit writes one contact fact inside the caller's transaction.
func insertAudit(ctx context.Context, tx pgx.Tx, actor mail.Actor, eventType, summary, targetKind, targetID string, meta map[string]any) error {
	name := strings.TrimSpace(actor.Name)
	if name == "" {
		name = "system"
	}
	var target *string
	if targetID != "" {
		target = &targetID
	}
	return audit.Insert(ctx, sqlcgen.New(tx), audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  name,
		EventType:  eventType,
		TargetKind: targetKind,
		TargetID:   target,
		Summary:    summary,
		Severity:   audit.SeverityInfo,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		Meta:       meta,
	})
}

// inTx runs fn in one transaction; the caller sees exactly one commit point.
func (s *Service) inTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("contact: begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("contact: commit transaction: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Status labels (shared by the API and CSV).
// ---------------------------------------------------------------------------

// Status values accepted by contact_submissions.status.
const (
	StatusNew      = "new"
	StatusReached  = "reached"
	StatusWon      = "won"
	StatusArchived = "archived"
)

// StatusLabels maps stored status to the console wording.
var StatusLabels = map[string]string{
	StatusNew:      "未处理",
	StatusReached:  "已跟进",
	StatusWon:      "已成交",
	StatusArchived: "归档",
}

// ValidStatus reports whether status is accepted by PATCH.
func ValidStatus(status string) bool {
	_, ok := StatusLabels[status]
	return ok
}

// StatusLabel renders the Chinese label (falls back to the raw value).
func StatusLabel(status string) string {
	if label, ok := StatusLabels[status]; ok {
		return label
	}
	return status
}
