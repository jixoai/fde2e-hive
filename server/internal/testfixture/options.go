package testfixture

import (
	"time"
)

// Defaults for the fixture engine; the HTTP layer overrides them from
// configuration (TEST_FIXTURES_*) and tests may shorten the timing knobs.
const (
	DefaultTTLMinutes       = 60
	MinTTLMinutes           = 5
	DefaultReconcileTimeout = 30 * time.Second
	DefaultReconcilePoll    = 250 * time.Millisecond
	DefaultCleanupWait      = 15 * time.Second
	DefaultSweepLimit       = 50
	// DefaultCleaningStaleAfter bounds how long a 'cleaning' run may sit without
	// progress before the janitor treats it as an abandoned claim and retries.
	DefaultCleaningStaleAfter = 5 * time.Minute
)

// Actor is the audit identity for a fixture operation. The HTTP admin surface
// fills it from the session snapshot; the janitor uses a system actor (nil
// AccountID, Username "system").
type Actor struct {
	AccountID *string
	Username  string
	IP        *string
	UserAgent *string
}

// SystemActor is the audit identity for background/janitor cleanups.
func SystemActor() Actor {
	return Actor{Username: "system"}
}

// Options tunes the fixture engine. Zero values fall back to the defaults.
type Options struct {
	// TTLMinutes is the default run lifetime when the scenario omits
	// ttlMinutes (TEST_FIXTURES_TTL_MINUTES).
	TTLMinutes int
	// MailDomain is the fallback mailbox domain when no mail.Service is wired
	// (MAIL_DOMAIN / "fde2e.com").
	MailDomain string
	// ReconcileTimeout bounds waiting for the mail reconciler to finish the
	// run's provision/delete jobs.
	ReconcileTimeout time.Duration
	// ReconcilePoll is the interval between mail reconciler passes/polls.
	ReconcilePoll time.Duration
	// CleanupWait bounds how long a concurrent cleanup caller waits for another
	// caller's in-progress cleanup before answering retryable.
	CleanupWait time.Duration
	// SweepLimit caps how many expired runs one CleanupExpired pass handles.
	SweepLimit int
	// CleaningStaleAfter bounds how long a run may remain in 'cleaning' without
	// being touched before the janitor retries it (crash recovery).
	CleaningStaleAfter time.Duration
	// Now is a test hook for the clock (nil = time.Now).
	Now func() time.Time
	// AttachmentTokenKey is the deterministic attachment-token HMAC key
	// derived from AUTH_SECRET via endpointcrypto.DeriveAgentQuickTokenKey.
	// issue_attachment_token MUST derive its plaintext through
	// attachmenttoken.Plaintext with this key so a fixture-minted token is the
	// same derivation the production quick-access path expects (issue #76).
	// Required whenever a scenario contains issue_attachment_token (the admin
	// API always injects it); cleanup/janitor paths may leave it nil.
	AttachmentTokenKey []byte
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

func (o Options) ttlDefault() int {
	if o.TTLMinutes < MinTTLMinutes {
		return DefaultTTLMinutes
	}
	if o.TTLMinutes > MaxTTLMinutes {
		return MaxTTLMinutes
	}
	return o.TTLMinutes
}

func (o Options) reconcileTimeout() time.Duration {
	if o.ReconcileTimeout <= 0 {
		return DefaultReconcileTimeout
	}
	return o.ReconcileTimeout
}

func (o Options) reconcilePoll() time.Duration {
	if o.ReconcilePoll <= 0 {
		return DefaultReconcilePoll
	}
	return o.ReconcilePoll
}

func (o Options) cleanupWait() time.Duration {
	if o.CleanupWait <= 0 {
		return DefaultCleanupWait
	}
	return o.CleanupWait
}

func (o Options) sweepLimit() int {
	if o.SweepLimit <= 0 {
		return DefaultSweepLimit
	}
	return o.SweepLimit
}

func (o Options) cleaningStaleAfter() time.Duration {
	if o.CleaningStaleAfter <= 0 {
		return DefaultCleaningStaleAfter
	}
	return o.CleaningStaleAfter
}

func (o Options) mailDomain() string {
	if d := o.MailDomain; d != "" {
		return d
	}
	return "fde2e.com"
}
