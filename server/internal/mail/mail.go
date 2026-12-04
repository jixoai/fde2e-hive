// Package mail implements the Hive mail control plane: mailbox/alias records,
// the provisioning outbox and the Stalwart engine adapter.
//
// The mail data plane (SMTP/IMAP/JMAP/storage) is Stalwart. This package never
// proxies mail traffic; it only creates/suspends engine accounts and keeps the
// PostgreSQL control-plane facts in sync.
package mail

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config is the mail control-plane configuration (MAIL_* env).
type Config struct {
	Enabled       bool
	EngineURL     string
	AdminUser     string
	AdminPassword string
	Domain        string
	// Domains is the comma-separated MAIL_DOMAIN list. Domain is always the
	// primary (first) entry; additional entries are reconciled into
	// mail_domains with active=false and are not routed by the engine.
	Domains           []string
	Hostname          string
	RelayHost         string
	RelayPort         int
	RelayUser         string
	RelayPassword     string
	RelaySecurity     string
	AutoProvision     bool
	DefaultQuotaBytes int64
	MaxQuotaBytes     int64
	DailySendLimit    int
	WebmailURL        string
}

// Engine is the mail data-plane adapter (Stalwart in production, fake in tests).
type Engine interface {
	EnsureDomain(ctx context.Context, domain string) (domainID string, err error)
	CreateAccount(ctx context.Context, domainID, localPart, password string, quotaBytes int64) (accountID string, err error)
	FindAccountID(ctx context.Context, domainID, localPart string) (accountID string, err error)
	UpdateAccount(ctx context.Context, accountID string, quotaBytes int64) error
	SetAccountPassword(ctx context.Context, accountID, password string) error
	SetAccountDisabled(ctx context.Context, accountID string, disabled bool) error
	SetAccountAliases(ctx context.Context, accountID, domainID string, aliases []string) error
	GetAccountUsage(ctx context.Context, accountID string) (usedBytes int64, err error)
	DeleteAccount(ctx context.Context, accountID string) error
	Health(ctx context.Context) error
}

// Service owns the control-plane facts and the outbox reconciler.
type Service struct {
	cfg    Config
	pool   *pgxpool.Pool
	engine Engine
	log    *slog.Logger

	domainMu sync.Mutex
	domainID string

	// reconcileMu serialises the background loop and the admin-triggered pass
	// in this process; the advisory lock still guards other instances.
	reconcileMu sync.Mutex

	limitsMu         sync.Mutex
	passwordAttempts map[string]passwordAttempt
}

// Errors surfaced to the HTTP layer (mapped to E_MAIL_* codes).
var (
	ErrDisabled          = errors.New("mail: disabled")
	ErrNotFound          = errors.New("mail: not found")
	ErrAddressConflict   = errors.New("mail: address conflict")
	ErrOwnerConflict     = errors.New("mail: owner already has a mailbox")
	ErrInvalidAddress    = errors.New("mail: invalid address")
	ErrQuotaRange        = errors.New("mail: quota out of range")
	ErrInvalidState      = errors.New("mail: invalid state")
	ErrMailboxPending    = errors.New("mail: mailbox is still pending")
	ErrEngineUnavailable = errors.New("mail: engine unavailable")
)

// New builds the service. engine may be nil; when cfg.Enabled is true a
// Stalwart engine is constructed from cfg.
func New(pool *pgxpool.Pool, cfg Config, engine Engine, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	cfg = normalizeConfig(cfg)
	if engine == nil && cfg.Enabled {
		engine = NewStalwartEngine(cfg)
	}
	return &Service{cfg: cfg, pool: pool, engine: engine, log: logger}
}

// Config returns the normalized configuration.
func (s *Service) Config() Config { return s.cfg }

// Domains returns the configured domains with the primary domain first.
func (s *Service) Domains() []string {
	return append([]string(nil), s.cfg.Domains...)
}

// MailboxForAccount returns the account's non-deleted mailbox. It is the
// control-plane lookup used by the Webmail BFF; a disabled service returns
// ErrDisabled so callers can surface a readable 503.
func (s *Service) MailboxForAccount(ctx context.Context, accountID string) (*Mailbox, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	return GetMailboxByAccount(ctx, s.pool, accountID)
}

// RecordAudit writes one mail-domain audit fact using the service's shared
// audit writer. Callers that must fail closed can return the error; Webmail
// records send facts after the irreversible submission and only logs failures.
func (s *Service) RecordAudit(ctx context.Context, actor Actor, eventType, summary, targetID string, meta map[string]any) error {
	return s.RecordAuditWithSeverity(ctx, actor, eventType, summary, targetID, "info", meta)
}

// RecordAuditWithSeverity is RecordAudit with an explicit severity.
func (s *Service) RecordAuditWithSeverity(ctx context.Context, actor Actor, eventType, summary, targetID, severity string, meta map[string]any) error {
	return s.writeAuditTarget(ctx, s.pool, actor, "mailbox", eventType, summary, targetID, severity, meta)
}

// Enabled reports whether the service has an engine and a domain.
func (s *Service) Enabled() bool {
	return s.cfg.Enabled && s.engine != nil && s.pool != nil && s.cfg.Domain != ""
}

// Hostname is the public mail hostname (MX/webmail/SMTP).
func (s *Service) Hostname() string { return s.cfg.Hostname }

// Relay security modes accepted by MAIL_RELAY_SECURITY. The config package
// rejects anything else during startup; NormalizeRelaySecurity is the shared
// contract used here and in tests.
const (
	RelaySecurityImplicit = "implicit"
	RelaySecuritySTARTTLS = "starttls"
)

// NormalizeRelaySecurity lowercases and validates MAIL_RELAY_SECURITY. An
// empty value keeps the historical Resend 465 behaviour (implicit TLS).
func NormalizeRelaySecurity(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return RelaySecurityImplicit, nil
	}
	switch value {
	case RelaySecurityImplicit, RelaySecuritySTARTTLS:
		return value, nil
	default:
		return "", fmt.Errorf("MAIL_RELAY_SECURITY must be one of implicit|starttls, got %q", raw)
	}
}

func normalizeConfig(cfg Config) Config {
	cfg.Domains = normalizeMailDomains(cfg.Domain, cfg.Domains)
	cfg.Domain = cfg.Domains[0]
	cfg.Hostname = strings.ToLower(strings.TrimSpace(cfg.Hostname))
	if cfg.Hostname == "" {
		cfg.Hostname = "mail." + cfg.Domain
	}
	cfg.AdminUser = strings.TrimSpace(cfg.AdminUser)
	if cfg.AdminUser == "" {
		cfg.AdminUser = "admin@" + cfg.Domain
	}
	if cfg.DefaultQuotaBytes <= 0 {
		cfg.DefaultQuotaBytes = 512 << 20 // 512 MiB
	}
	if cfg.MaxQuotaBytes < cfg.DefaultQuotaBytes {
		cfg.MaxQuotaBytes = cfg.DefaultQuotaBytes
	}
	if cfg.RelayPort <= 0 || cfg.RelayPort > 65535 {
		cfg.RelayPort = 465
	}
	if security, err := NormalizeRelaySecurity(cfg.RelaySecurity); err == nil {
		cfg.RelaySecurity = security
	} else {
		// Config.Load rejects this before New runs; keep the normalized raw
		// value for direct constructions instead of silently rewriting it.
		cfg.RelaySecurity = strings.ToLower(strings.TrimSpace(cfg.RelaySecurity))
	}
	return cfg
}

// normalizeMailDomains lowercases, trims and deduplicates Domain + Domains.
// Domain, when set, stays primary even if it is not first in Domains.
func normalizeMailDomains(primary string, domains []string) []string {
	out := make([]string, 0, len(domains)+1)
	seen := make(map[string]struct{}, len(domains)+1)
	add := func(raw string) {
		domain := strings.ToLower(strings.TrimSpace(raw))
		if domain == "" {
			return
		}
		if _, ok := seen[domain]; ok {
			return
		}
		seen[domain] = struct{}{}
		out = append(out, domain)
	}
	add(primary)
	for _, domain := range domains {
		add(domain)
	}
	if len(out) == 0 {
		out = append(out, "fde2e.com")
	}
	return out
}

// ValidateQuota clamps a requested quota to the configured bounds.
func (s *Service) ValidateQuota(requested int64) (int64, error) {
	if requested <= 0 {
		return s.cfg.DefaultQuotaBytes, nil
	}
	if requested > s.cfg.MaxQuotaBytes {
		return 0, ErrQuotaRange
	}
	if requested < 64<<20 { // 64 MiB floor
		return 0, ErrQuotaRange
	}
	return requested, nil
}

// address validation -------------------------------------------------------

var localPartRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,62}[a-z0-9]$`)

var reservedLocalParts = map[string]bool{
	"postmaster": true, "abuse": true, "admin": true, "root": true,
	"mailer-daemon": true, "hostmaster": true, "webmaster": true,
	"noreply": false, // allowed as an alias/local part
}

// NormalizeLocalPart lowercases and validates a mailbox local part.
// The same rule applies to aliases; mailbox local parts must not be reserved.
func NormalizeLocalPart(raw string, allowReserved bool) (string, error) {
	local := strings.ToLower(strings.TrimSpace(raw))
	if local == "" || !localPartRE.MatchString(local) || strings.Contains(local, "..") {
		return "", ErrInvalidAddress
	}
	if !allowReserved && reservedLocalParts[local] {
		return "", ErrInvalidAddress
	}
	return local, nil
}

// Address joins a validated local part and the configured domain.
func (s *Service) Address(local string) string { return local + "@" + s.cfg.Domain }

// SplitAddress normalizes a full address and returns its local part, requiring
// the configured domain.
func (s *Service) SplitAddress(raw string) (string, error) {
	address := strings.ToLower(strings.TrimSpace(raw))
	suffix := "@" + s.cfg.Domain
	if !strings.HasSuffix(address, suffix) {
		return "", ErrInvalidAddress
	}
	local, err := NormalizeLocalPart(strings.TrimSuffix(address, suffix), true)
	if err != nil {
		return "", err
	}
	return local, nil
}

// GeneratePassword returns a 32-byte URL-safe secret (no padding).
func GeneratePassword() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("mail: generate password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// PublicConfig is the non-secret client configuration shown to users.
type PublicConfig struct {
	Domain         string
	Hostname       string
	WebmailURL     string
	IMAPPort       int
	IMAPSecure     bool
	SMTPPort       int
	SMTPSecure     bool
	SubmissionPort int
}

// PublicConfig returns the client settings. Ports are fixed by the deployment
// contract (993 IMAPS, 465 SMTPS, 587 submission).
func (s *Service) PublicConfig() PublicConfig {
	return PublicConfig{
		Domain:         s.cfg.Domain,
		Hostname:       s.cfg.Hostname,
		WebmailURL:     s.cfg.WebmailURL,
		IMAPPort:       993,
		IMAPSecure:     true,
		SMTPPort:       465,
		SMTPSecure:     true,
		SubmissionPort: 587,
	}
}

// timeNow is replaceable in tests (reconciler backoff).
var timeNow = time.Now

// Password reset is a sensitive self-service action: bound wrong-password
// attempts per account so a stolen Hive session cannot brute-force the login
// password (and burn argon2 CPU indefinitely).
const (
	passwordAttemptLimit  = 5
	passwordAttemptWindow = time.Hour
)

type passwordAttempt struct {
	failures int
	inflight int
	resetAt  time.Time
}

// BeginPasswordAttempt atomically reserves one verification slot. It counts
// in-flight checks as well as failures so parallel requests cannot all pass
// the limit before any failure is recorded.
func (s *Service) BeginPasswordAttempt(accountID string) (bool, time.Duration) {
	s.limitsMu.Lock()
	defer s.limitsMu.Unlock()
	now := timeNow()
	if s.passwordAttempts == nil {
		s.passwordAttempts = make(map[string]passwordAttempt)
	}
	entry, ok := s.passwordAttempts[accountID]
	if !ok || now.After(entry.resetAt) {
		entry = passwordAttempt{resetAt: now.Add(passwordAttemptWindow)}
	}
	if entry.failures+entry.inflight >= passwordAttemptLimit {
		return false, entry.resetAt.Sub(now)
	}
	entry.inflight++
	s.passwordAttempts[accountID] = entry
	return true, 0
}

// FinishPasswordAttempt releases the reservation and records the outcome.
func (s *Service) FinishPasswordAttempt(accountID string, success bool) {
	s.limitsMu.Lock()
	defer s.limitsMu.Unlock()
	if success {
		delete(s.passwordAttempts, accountID)
		return
	}
	now := timeNow()
	entry, ok := s.passwordAttempts[accountID]
	if !ok || now.After(entry.resetAt) {
		entry = passwordAttempt{resetAt: now.Add(passwordAttemptWindow)}
	}
	if entry.inflight > 0 {
		entry.inflight--
	}
	entry.failures++
	s.passwordAttempts[accountID] = entry
}
