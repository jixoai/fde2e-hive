package webrtc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// PgTurnAuthStore reads the persisted TURN credential/account state for the
// dataplane AuthHandler and revocation watcher. It is read-only.
type PgTurnAuthStore struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// NewPgTurnAuthStore wraps an existing pool (the caller owns it).
func NewPgTurnAuthStore(pool *pgxpool.Pool) *PgTurnAuthStore {
	return &PgTurnAuthStore{pool: pool, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *PgTurnAuthStore) SetClock(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

// ResolveTurnAuth implements TurnAuthResolver.
func (s *PgTurnAuthStore) ResolveTurnAuth(ctx context.Context, username string) (TurnAuthDecision, error) {
	row, err := sqlcgen.New(s.pool).GetTurnCredentialAuth(ctx, username)
	if errors.Is(err, pgx.ErrNoRows) {
		return TurnAuthDecision{Username: username, Allowed: false, Reason: DenyMissingCredential}, nil
	}
	if err != nil {
		return TurnAuthDecision{}, fmt.Errorf("load turn credential %q: %w", username, err)
	}

	decision := TurnAuthDecision{
		Username:      row.Username,
		AccountID:     row.AccountID,
		BandwidthKbps: int(row.TurnBandwidthKbps),
	}
	if row.ExpiresAt.Valid {
		decision.ExpiresAt = row.ExpiresAt.Time
	}

	now := s.now()
	switch {
	case row.RevokedAt.Valid:
		decision.Reason = DenyRevoked
	case row.ExpiresAt.Valid && !row.ExpiresAt.Time.After(now):
		decision.Reason = DenyExpired
	case row.AccountStatus != AccountStatusActive:
		decision.Reason = DenyAccountBanned
	case row.TurnBandwidthKbps <= 0:
		decision.Reason = DenyBandwidthZero
	case int64(row.TurnBandwidthKbps)+row.AllocatedKbps > int64(row.BandwidthKbps):
		decision.Reason = DenyBandwidthExceeded
	default:
		decision.Allowed = true
	}
	return decision, nil
}

// ResolveTurnAccountStates implements TurnAuthResolver.
func (s *PgTurnAuthStore) ResolveTurnAccountStates(ctx context.Context, usernames []string) (map[string]TurnAccountState, error) {
	out := make(map[string]TurnAccountState, len(usernames))
	if len(usernames) == 0 {
		return out, nil
	}
	rows, err := sqlcgen.New(s.pool).ListTurnCredentialStates(ctx, usernames)
	if err != nil {
		return nil, fmt.Errorf("load turn credential states: %w", err)
	}
	now := s.now()
	for _, row := range rows {
		state := TurnAccountState{
			Username:      row.Username,
			AccountID:     row.AccountID,
			AccountStatus: row.AccountStatus,
			BandwidthKbps: int(row.TurnBandwidthKbps),
			Found:         true,
			Revoked:       row.RevokedAt.Valid,
		}
		if row.ExpiresAt.Valid && !row.ExpiresAt.Time.After(now) {
			state.Expired = true
		}
		out[row.Username] = state
	}
	return out, nil
}
