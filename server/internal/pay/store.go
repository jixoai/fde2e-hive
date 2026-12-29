package pay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

// Actor is the audit identity for one PAY write.
type Actor struct {
	AccountID *string
	Name      string
	IP        *string
	UserAgent *string
}

// SystemActor is the actor used by scheduler-driven writes.
func SystemActor() Actor { return Actor{Name: "system"} }

func (a Actor) name() string {
	if n := strings.TrimSpace(a.Name); n != "" {
		return n
	}
	return "system"
}

// Store owns the PAY tables behind the domain layer.
type Store struct {
	pool *pgxpool.Pool
	key  []byte

	// Now overrides the clock (tests). Defaults to time.Now.
	Now func() time.Time
	// OrderTTL is the default order lifetime (design: 300s constant).
	OrderTTL time.Duration
	// AllowLocalhostCallbacks permits http/localhost notification origins and
	// delivery targets (development only). Default false = https public only.
	AllowLocalhostCallbacks bool
	// DeliveryHTTPClient overrides the outbound webhook HTTP client (tests).
	// When nil a netguard-guarded client with no redirects and 10s timeout is used.
	DeliveryHTTPClient *http.Client
	// DeliveryLease is how long a claimed delivery is leased to one sender.
	DeliveryLease time.Duration
	// NewLedgerProvider overrides the channel adapter factory (tests inject a
	// fake LedgerProvider).
	NewLedgerProvider func(cfg ChannelConfig) (LedgerProvider, error)
}

// NewStore derives the PAY encryption key from authSecret and builds a store.
func NewStore(pool *pgxpool.Pool, authSecret string) (*Store, error) {
	key, err := endpointcrypto.DerivePayKey(authSecret)
	if err != nil {
		return nil, fmt.Errorf("pay: derive key: %w", err)
	}
	return &Store{
		pool:          pool,
		key:           key,
		Now:           time.Now,
		OrderTTL:      5 * time.Minute,
		DeliveryLease: 60 * time.Second,
	}, nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) inTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errInternal("开启事务失败")
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return errInternal("提交事务失败")
	}
	return nil
}

func (s *Store) auditTx(ctx context.Context, tx pgx.Tx, actor Actor, eventType, summary, targetKind, targetID string, severity string, meta map[string]any) error {
	if severity == "" {
		severity = audit.SeverityInfo
	}
	var target *string
	if targetID != "" {
		target = &targetID
	}
	if err := audit.Insert(ctx, sqlcgen.New(tx), audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  actor.name(),
		EventType:  eventType,
		TargetKind: targetKind,
		TargetID:   target,
		Summary:    summary,
		Severity:   severity,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		Meta:       meta,
	}); err != nil {
		return errInternal("写入审计失败")
	}
	return nil
}

// recordFailureAudit writes a failure audit fact in its own transaction so a
// rolled-back business write still leaves the failure record. It is best
// effort (the caller already returns the original typed error).
func (s *Store) recordFailureAudit(ctx context.Context, actor Actor, eventType, summary, targetKind, targetID string, meta map[string]any) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := s.auditTx(ctx, tx, actor, eventType, summary, targetKind, targetID, audit.SeverityWarning, meta); err != nil {
		return
	}
	_ = tx.Commit(ctx)
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return strings.Contains(err.Error(), "duplicate key")
}

func tsPtr(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}
	v := ts.Time
	return &v
}

func boolPtr(b pgtype.Bool) *bool {
	if !b.Valid {
		return nil
	}
	v := b.Bool
	return &v
}

func int64Ptr(v pgtype.Int8) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func int32Ptr(v pgtype.Int4) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int32)
	return &n
}

func textPtr(v pgtype.Text) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func tsValue(t time.Time) pgtype.Timestamptz {
	if t.IsZero() {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t, Valid: true}
}

func textValue(s *string) pgtype.Text {
	if s == nil || strings.TrimSpace(*s) == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func jsonRaw(v []byte) string {
	if len(v) == 0 {
		return "{}"
	}
	return string(v)
}

// canonicalJSON re-encodes JSON with sorted keys and no insignificant
// whitespace, or returns "{}" for empty input.
func canonicalJSON(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "{}", nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	if v == nil {
		return "{}", nil
	}
	out, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
