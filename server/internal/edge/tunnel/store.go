package tunnel

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

const targetKindTunnel = "tunnel"

// ErrTunnelInactive means the row stopped being usable between the read-only
// lookup and the transactional touch (revoked, expired, or the owning account
// was banned). The caller must reject the frps operation.
var ErrTunnelInactive = errors.New("tunnel is no longer active")

// Tunnel is the plugin auth snapshot read from `tunnels` + `accounts`.
type Tunnel struct {
	ID            string
	AccountID     string
	Username      string
	Name          string
	Subdomain     string
	TokenHash     string
	TargetHost    string
	TargetPort    int
	Status        string
	AccountStatus string
	ExpiresAt     time.Time
}

// AuditRecord is one audit fact plus the optional business write that must
// commit in the same transaction (Touch updates tunnels.last_seen_at).
type AuditRecord struct {
	EventType string
	Summary   string
	Severity  string
	TunnelID  string
	AccountID *string
	ActorName string
	IP        string
	Meta      map[string]any
	// Touch marks a successful login/proxy establishment: last_seen_at is
	// updated in the same transaction and an inactive row aborts with
	// ErrTunnelInactive.
	Touch bool
}

// Store is the data-plane persistence surface. PgStore is the production
// implementation; tests may substitute a fake.
type Store interface {
	Lookup(ctx context.Context, tunnelID string) (*Tunnel, error)
	Record(ctx context.Context, rec AuditRecord) error
	Ping(ctx context.Context) error
}

// PgStore reads tunnel identity and writes fail-closed audit facts.
type PgStore struct {
	pool *pgxpool.Pool
}

// NewPgStore wraps an existing pool. The caller owns the pool.
func NewPgStore(pool *pgxpool.Pool) *PgStore {
	return &PgStore{pool: pool}
}

// Lookup returns the tunnel row without status filtering so the handler can
// audit the precise rejection reason. A missing row is (nil, nil).
func (s *PgStore) Lookup(ctx context.Context, tunnelID string) (*Tunnel, error) {
	// TODO(sqlc): GetTunnelAuthByID — the generated GetTunnelByID omits
	// token_hash/target_host/target_port and the owning account status, which
	// the frps plugin needs for authentication.
	const query = `
SELECT t.id::text,
       t.account_id::text,
       a.username,
       t.name,
       t.subdomain,
       t.token_hash,
       t.target_host,
       t.target_port,
       t.status,
       t.expires_at,
       a.status
  FROM tunnels t
  JOIN accounts a ON a.id = t.account_id
 WHERE t.id = $1::uuid`

	var (
		snapshot   Tunnel
		targetPort int32
	)
	err := s.pool.QueryRow(ctx, query, tunnelID).Scan(
		&snapshot.ID,
		&snapshot.AccountID,
		&snapshot.Username,
		&snapshot.Name,
		&snapshot.Subdomain,
		&snapshot.TokenHash,
		&snapshot.TargetHost,
		&targetPort,
		&snapshot.Status,
		&snapshot.ExpiresAt,
		&snapshot.AccountStatus,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup tunnel %s: %w", tunnelID, err)
	}
	snapshot.TargetPort = int(targetPort)
	return &snapshot, nil
}

// Record writes the audit fact and, for successful operations, touches
// last_seen_at in the same transaction. Any failure rolls the whole unit back:
// an unauditable success is a rejection.
func (s *PgStore) Record(ctx context.Context, rec AuditRecord) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tunnel audit transaction: %w", err)
	}
	defer func() {
		// Rollback after commit is a no-op. Use a non-cancelled context so
		// cleanup still runs if the request context was cancelled.
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	if rec.Touch {
		// TODO(sqlc): TouchTunnelLastSeen — guards the race between the
		// read-only lookup and this write (revoked/expired/banned).
		const touch = `
UPDATE tunnels t
   SET last_seen_at = now()
  FROM accounts a
 WHERE t.id = $1::uuid
   AND a.id = t.account_id
   AND a.status = 'active'
   AND t.status = 'active'
   AND t.expires_at > now()`
		tag, err := tx.Exec(ctx, touch, rec.TunnelID)
		if err != nil {
			return fmt.Errorf("touch tunnel %s: %w", rec.TunnelID, err)
		}
		if tag.RowsAffected() == 0 {
			return ErrTunnelInactive
		}
	}

	event := audit.Event{
		AccountID:  rec.AccountID,
		ActorName:  rec.ActorName,
		EventType:  rec.EventType,
		TargetKind: targetKindTunnel,
		TargetID:   optionalString(rec.TunnelID),
		Summary:    rec.Summary,
		Severity:   rec.Severity,
		IP:         optionalString(rec.IP),
		Meta:       rec.Meta,
	}
	if err := audit.Insert(ctx, sqlcgen.New(tx), event); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tunnel audit transaction: %w", err)
	}
	return nil
}

// Ping is the /readyz database probe.
func (s *PgStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
