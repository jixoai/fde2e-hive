package site

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// RowQuerier is the minimal read surface the PostgreSQL resolver needs. The
// production value is *pgxpool.Pool; tests may pass a fake.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PgResolver reads active tenant domains straight from PostgreSQL (read-only;
// it only touches `domains` and `accounts`).
//
// Target derivation follows the schema contract (0002_domains_target.sql):
//
//   - `kind='channel'`: domains.target is NULL by CHECK constraint; the target
//     is the configured frps vhost (SITE_CHANNEL_TARGET) and the original Host
//     is preserved so frps can select the proxy.
//   - `kind='upstream'`: domains.target is mandatory and used verbatim.
type PgResolver struct {
	pool          RowQuerier
	channelTarget string
}

// NewPgResolver builds the PostgreSQL resolver. channelTarget is the absolute
// http(s) URL of the frps vhost listener (for example
// "http://127.0.0.1:18080").
func NewPgResolver(pool RowQuerier, channelTarget string) *PgResolver {
	return &PgResolver{pool: pool, channelTarget: channelTarget}
}

// Resolve implements Resolver.
func (r *PgResolver) Resolve(ctx context.Context, host string) (*Route, error) {
	const query = `
SELECT d.account_id::text, d.kind, a.status, COALESCE(d.target, '')
  FROM domains d
  JOIN accounts a ON a.id = d.account_id
 WHERE d.fqdn = $1 AND d.status = 'active'`

	var (
		accountID     string
		kind          string
		accountStatus string
		target        string
	)
	err := r.pool.QueryRow(ctx, query, host).Scan(&accountID, &kind, &accountStatus, &target)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resolve site route %q: %w", host, err)
	}

	// A banned account stops serving its sites immediately; the branded 404
	// leaks nothing about the account state.
	if accountStatus != "active" {
		return nil, nil
	}

	switch kind {
	case KindChannel:
		target = r.channelTarget
	case KindUpstream:
		// target stays as stored ("" only for legacy/foreign rows).
	default:
		target = ""
	}

	return &Route{
		Host:      host,
		AccountID: accountID,
		Kind:      kind,
		Target:    target,
		// Only the configured frps vhost is operator-controlled. Every target
		// stored in domains.target is user-supplied and must stay untrusted.
		TrustedUpstream: kind == KindChannel,
	}, nil
}
