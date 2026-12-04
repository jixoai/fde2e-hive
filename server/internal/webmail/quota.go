package webmail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// dailySendLimit returns the configured per-mailbox outbound budget; 0 means
// unlimited (the feature is disabled).
func (s *Service) dailySendLimit() int {
	if s == nil || s.mailSvc == nil {
		return 0
	}
	return s.mailSvc.Config().DailySendLimit
}

func (s *Service) sendQuota(ctx context.Context, mb *mail.Mailbox) *SendQuota {
	limit := s.dailySendLimit()
	if limit <= 0 || s.pool == nil {
		return nil
	}
	used, err := sqlcgen.New(s.pool).GetMailDailySend(ctx, strings.ToLower(mb.Address))
	if err != nil {
		if s.log != nil {
			s.log.Warn("webmail: daily send usage read failed", "mailbox", mb.ID, "error", err)
		}
		return nil
	}
	if int(used) > limit {
		used = int32(limit)
	}
	remaining := limit - int(used)
	if remaining < 0 {
		remaining = 0
	}
	return &SendQuota{
		Limit:     limit,
		Used:      int(used),
		Remaining: remaining,
		ResetsAt:  nextUTCMidnight().Format(time.RFC3339),
	}
}

// reserveDailySend atomically reserves one outbound slot. It returns
// ErrDailySendLimit when the budget is exhausted; the slot is released if the
// subsequent submission fails before acceptance.
func (s *Service) reserveDailySend(ctx context.Context, mb *mail.Mailbox) error {
	limit := s.dailySendLimit()
	if limit <= 0 {
		return nil
	}
	if s.pool == nil {
		return fmt.Errorf("%w: daily send limit requires a database", ErrUpstream)
	}
	_, err := sqlcgen.New(s.pool).ReserveMailDailySend(ctx, sqlcgen.ReserveMailDailySendParams{
		Address: strings.ToLower(mb.Address),
		Sent:    int32(limit),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDailySendLimit
	}
	if err != nil {
		return fmt.Errorf("%w: reserve daily send: %v", ErrUpstream, err)
	}
	return nil
}

func (s *Service) releaseDailySend(ctx context.Context, mb *mail.Mailbox) {
	if s.dailySendLimit() <= 0 || s.pool == nil {
		return
	}
	if err := sqlcgen.New(s.pool).ReleaseMailDailySend(ctx, strings.ToLower(mb.Address)); err != nil && s.log != nil {
		s.log.Warn("webmail: release daily send failed", "mailbox", mb.ID, "error", err)
	}
}

func nextUTCMidnight() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
}
