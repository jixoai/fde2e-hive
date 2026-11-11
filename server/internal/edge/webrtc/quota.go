package webrtc

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Account statuses (accounts.status in the baseline schema).
const (
	AccountStatusActive = "active"
	AccountStatusBanned = "banned"
)

// Denial codes returned by the issuance flow. They match the Node worker's
// API contract so the HTTP layer can map them 1:1.
const (
	CodeTurnBanned          = "E_TURN_BANNED"
	CodeTurnConcurrentQuota = "E_TURN_CONCURRENT_QUOTA"
	CodeTurnDailyQuota      = "E_TURN_DAILY_QUOTA"
)

// ErrAccountNotFound is returned when the account id does not exist. The
// greenfield model never auto-creates quota rows: provisioning (create the
// account / its limits) is a control-plane write the API layer owns.
var ErrAccountNotFound = errors.New("turn account not found")

// Account is the slice of accounts the data plane needs.
type Account struct {
	ID     string
	Status string
}

// Usage is the read-only quota snapshot derived from turn_leases.
type Usage struct {
	// ConcurrentUsed counts active (non-expired) `concurrent` leases.
	ConcurrentUsed int
	// DailyUsed is the `used` counter of the UTC-day `daily` bucket.
	DailyUsed int
	// NearestExpiry is the earliest active concurrent lease expiry (zero when
	// there is none).
	NearestExpiry time.Time
	// DailyResetAt is the next UTC midnight (daily bucket reset).
	DailyResetAt time.Time
}

// QuotaResolver reads accounts and TURN usage. The production implementation
// (PgResolver) is read-only by design; lease writes belong to the control
// plane.
type QuotaResolver interface {
	Account(ctx context.Context, accountID string) (Account, error)
	Usage(ctx context.Context, accountID string) (Usage, error)
}

// Limits are the per-account quota caps. Zero fields fall back to the Issuer's
// defaults.
type Limits struct {
	Concurrent int
	Daily      int
}

// DeniedError is a policy rejection (banned account or exhausted quota). The
// HTTP layer maps Status/Code/RetryAfter onto the response.
type DeniedError struct {
	Code       string
	Status     int
	Message    string
	RetryAfter time.Duration
}

func (e *DeniedError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// IssueRequest describes one credential issuance.
type IssueRequest struct {
	AccountID  string
	Sub        string
	TTLSeconds int
	Limits     Limits
}

// Issuer mints REST credentials after checking account state and quota usage.
// It is deliberately read-only: the caller persists the concurrent lease, the
// daily counter increment and the audit event in one transaction.
type Issuer struct {
	secret   string
	defaults Limits
	resolver QuotaResolver
	now      func() time.Time
}

// NewIssuer builds the read-only issuance service.
func NewIssuer(secret string, defaults Limits, resolver QuotaResolver) *Issuer {
	return &Issuer{secret: secret, defaults: defaults, resolver: resolver, now: time.Now}
}

// SetClock replaces the clock (tests).
func (i *Issuer) SetClock(now func() time.Time) {
	i.now = now
}

// Issue validates quota and returns a credential plus the post-issuance usage
// snapshot (used counters incremented by one, matching the Node response).
func (i *Issuer) Issue(ctx context.Context, req IssueRequest) (Credential, Usage, error) {
	if i.resolver == nil {
		return Credential{}, Usage{}, errors.New("turn issuer: resolver is required")
	}
	if req.AccountID == "" {
		return Credential{}, Usage{}, fmt.Errorf("%w: empty account", ErrInvalidSub)
	}
	sub := req.Sub
	if sub == "" {
		sub = req.AccountID
	}
	ttl := req.TTLSeconds
	if ttl == 0 {
		ttl = DefaultTTLSeconds
	}
	limits := i.defaults
	if req.Limits.Concurrent > 0 {
		limits.Concurrent = req.Limits.Concurrent
	}
	if req.Limits.Daily > 0 {
		limits.Daily = req.Limits.Daily
	}

	account, err := i.resolver.Account(ctx, req.AccountID)
	if err != nil {
		return Credential{}, Usage{}, err
	}
	if account.Status != AccountStatusActive {
		return Credential{}, Usage{}, &DeniedError{
			Code:    CodeTurnBanned,
			Status:  403,
			Message: "该账号已被封禁，无法签发 TURN 凭证",
		}
	}

	usage, err := i.resolver.Usage(ctx, req.AccountID)
	if err != nil {
		return Credential{}, Usage{}, err
	}
	now := i.now()

	if limits.Concurrent > 0 && usage.ConcurrentUsed >= limits.Concurrent {
		return Credential{}, Usage{}, &DeniedError{
			Code:       CodeTurnConcurrentQuota,
			Status:     429,
			Message:    "并发 TURN 凭证数已达上限，请等待现有凭证过期",
			RetryAfter: secondsUntil(usage.NearestExpiry, now, 60*time.Second),
		}
	}
	if limits.Daily > 0 && usage.DailyUsed >= limits.Daily {
		return Credential{}, Usage{}, &DeniedError{
			Code:       CodeTurnDailyQuota,
			Status:     429,
			Message:    "24 小时 TURN 凭证签发额度已用尽",
			RetryAfter: secondsUntil(usage.DailyResetAt, now, 60*time.Second),
		}
	}

	minted, err := Mint(i.secret, sub, ttl, now)
	if err != nil {
		return Credential{}, Usage{}, err
	}
	usage.ConcurrentUsed++
	usage.DailyUsed++
	return minted, usage, nil
}

// secondsUntil mirrors the Node helper: at least one second, rounded up, with
// a fallback when the relevant timestamp is unknown.
func secondsUntil(until, now time.Time, fallback time.Duration) time.Duration {
	if until.IsZero() {
		return fallback
	}
	delta := until.Sub(now)
	if delta < time.Second {
		return time.Second
	}
	seconds := (delta + time.Second - 1) / time.Second
	return seconds * time.Second
}
