package contact

import (
	"context"
	"time"
)

// tickTimeout bounds one worker pass so a hung JMAP call cannot stall the loop
// forever; the next tick starts fresh.
const tickTimeout = 3 * time.Minute

// advisoryLockKey is "cont" — distinct from the mail reconciler's "mail" key.
const advisoryLockKey int64 = 0x636f6e74

// Run starts the single-instance contact worker until ctx is cancelled. It
// provisions the contact mailbox, seeds subscribers, then ticks the outbox and
// the inbox. Multi-instance deployments are protected by a PostgreSQL
// advisory lock: a second process logs and returns without a worker.
func (s *Service) Run(ctx context.Context) {
	if s == nil || !s.Enabled() {
		return
	}
	// Pin one pooled connection for the lock; session-level advisory locks die
	// with the connection, so a crash releases the lock automatically.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		s.log.Error("contact: acquire worker connection failed", "error", err)
		return
	}
	defer conn.Release()
	var locked bool
	for {
		if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, advisoryLockKey).Scan(&locked); err != nil {
			s.log.Error("contact: advisory lock failed", "error", err)
			return
		}
		if locked {
			break
		}
		// Rolling deploy: the old API process may still hold the lock for a few
		// seconds. Keep retrying instead of silently running without a worker
		// until the next restart.
		s.log.Warn("contact: worker already running elsewhere; retrying lock")
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, advisoryLockKey)
	}()

	s.seedSubscribers(ctx)
	s.tick(ctx)

	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

// tick runs one worker pass: ensure mailbox, retry abandoned jobs, send form
// notifications, then poll the inbox.
func (s *Service) tick(ctx context.Context) {
	tickCtx, cancel := context.WithTimeout(ctx, tickTimeout)
	defer cancel()
	mb, err := s.ensureMailbox(tickCtx)
	if err != nil {
		s.log.Error("contact: ensure mailbox failed", "error", err)
		return
	}
	s.reapStaleFormJobs(tickCtx)
	// Safety net: a subscription whose creator was banned, lost manage, or let
	// the grant expire must stop receiving PII even if no handler ran. Fail
	// closed: if the sweep cannot run, skip inbound/form delivery this tick
	// rather than sending to a possibly-unmanaged subscriber.
	if _, err := s.DisableOrphanedSubscriptions(tickCtx); err != nil {
		s.log.Error("contact: disable orphaned subscriptions failed; skipping mail this tick", "error", err)
		return
	}
	// Inbound forwarding runs before the form outbox: both share the daily mail
	// quota, and a backlog of form notifications must not starve a legitimate
	// external mail to contact@.
	s.processInbound(tickCtx, mb)
	s.processFormJobs(tickCtx)
}

// seedSubscribers inserts CONTACT_SEED_SUBSCRIBERS once. Existing rows (active
// or disabled) are never rewritten: an operator's decision wins.
func (s *Service) seedSubscribers(ctx context.Context) {
	for _, raw := range s.cfg.SeedSubscribers {
		email, err := NormalizeSubscriptionEmail(raw)
		if err != nil {
			s.log.Warn("contact: invalid seed subscriber", "value", raw)
			continue
		}
		var active int
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM contact_subscriptions WHERE active`).Scan(&active); err != nil {
			s.log.Warn("contact: count active subscribers before seed failed", "error", err)
			continue
		}
		if active >= maxActiveSubscribers {
			s.log.Warn("contact: seed skipped, active subscriber cap reached", "limit", maxActiveSubscribers)
			continue
		}
		tag, err := s.pool.Exec(ctx, `
INSERT INTO contact_subscriptions (email) VALUES ($1)
ON CONFLICT (email) DO NOTHING`, email)
		if err != nil {
			s.log.Warn("contact: seed subscriber failed", "error", err)
			continue
		}
		if tag.RowsAffected() > 0 {
			s.log.Info("contact: seeded subscriber", "email", email)
		}
	}
}
