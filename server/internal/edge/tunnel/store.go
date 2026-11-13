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

// Tunnel is the plugin auth snapshot read from `endpoints` (mode='tunnel') +
// `accounts`. The type keeps the data-plane vocabulary (Tunnel/Subdomain)
// because the frps plugin contract calls the row a tunnel channel.
type Tunnel struct {
	ID         string
	AccountID  string
	Username   string
	Name       string
	Subdomain  string
	TokenHash  string
	Mode       string
	Protocol   string
	TargetHost string
	TargetPort int
	// RemotePort is the DB-assigned frps remote port for tunnel/tcp rows and 0
	// for HTTP tunnels. The plugin never trusts a client-supplied port.
	RemotePort int
	// EffectiveBandwidthKbps is the DB-authoritative per-endpoint cap the plugin
	// renders as frps `bandwidth_limit` (bytes/second) with server mode forced.
	// Fixed endpoints expose their reservation; elastic endpoints expose the
	// share of the account pool that was valid when the row was read, so frps
	// applies the current allocation at proxy registration (a reconnect picks up
	// later changes).
	EffectiveBandwidthKbps int
	Status                 string
	AccountStatus          string
	// ExpiresAt is nil when the endpoint never expires (the default).
	ExpiresAt *time.Time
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

// Lookup returns the endpoint row without status filtering so the handler can
// audit the precise rejection reason. A missing row is (nil, nil).
func (s *PgStore) Lookup(ctx context.Context, tunnelID string) (*Tunnel, error) {
	row, err := sqlcgen.New(s.pool).GetEndpointAuthByID(ctx, tunnelID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup tunnel %s: %w", tunnelID, err)
	}
	tokenHash := ""
	if row.TokenHash != nil {
		tokenHash = *row.TokenHash
	}
	var expiresAt *time.Time
	if row.ExpiresAt.Valid {
		value := row.ExpiresAt.Time
		expiresAt = &value
	}
	return &Tunnel{
		ID:        row.ID,
		AccountID: row.AccountID,
		Username:  row.Username,
		Name:      row.Label,
		// Subdomain is the first label of the stored fqdn (`<label>-<username>`),
		// the same key the site gateway resolves. Never re-derive it here.
		Subdomain:              row.Subdomain,
		TokenHash:              tokenHash,
		Mode:                   row.Mode,
		Protocol:               row.Protocol,
		TargetHost:             row.TargetHost,
		TargetPort:             int(row.TargetPort),
		RemotePort:             int(row.RemotePort),
		EffectiveBandwidthKbps: int(row.EffectiveBandwidthKbps),
		Status:                 row.Status,
		AccountStatus:          row.AccountStatus,
		ExpiresAt:              expiresAt,
	}, nil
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
		// Guards the race between the read-only lookup and this write
		// (revoked/expired/banned); the query re-checks every lifecycle fact.
		n, err := sqlcgen.New(tx).TouchEndpointLastSeen(ctx, rec.TunnelID)
		if err != nil {
			return fmt.Errorf("touch tunnel %s: %w", rec.TunnelID, err)
		}
		if n == 0 {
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
