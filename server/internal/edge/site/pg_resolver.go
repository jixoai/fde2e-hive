package site

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

// EndpointStore is the minimal read surface the PostgreSQL resolver needs.
// *sqlcgen.Queries implements it in production; tests pass a fake.
type EndpointStore interface {
	GetActiveTunnelByFQDN(ctx context.Context, fqdn string) (sqlcgen.GetActiveTunnelByFQDNRow, error)
	ListTunnelHeaders(ctx context.Context, tunnelID string) ([]sqlcgen.ListTunnelHeadersRow, error)
}

// PgResolver reads active endpoints straight from PostgreSQL (read-only; it
// only touches `tunnel_endpoints`, `tunnel_endpoint_headers` and `accounts`).
//
// Mode mapping:
//
//   - `proxy`: the stored target_url is used verbatim (user-supplied, SSRF
//     guarded) and the endpoint's upstream_path_mode selects prefix vs strip.
//   - `tunnel`: the target is the configured frps vhost (SITE_CHANNEL_TARGET)
//     and the original Host is preserved so frps can select the proxy. Tunnel
//     targets are operator-controlled and therefore trusted.
//
// Custom header values are decrypted here with the key derived from
// AUTH_SECRET. A missing key or a failed decryption is an error (fail closed):
// silently dropping a configured secret header would change upstream auth.
type PgResolver struct {
	store         EndpointStore
	channelTarget string
	headerKey     []byte
}

// NewPgResolver builds the resolver. channelTarget is the absolute http(s) URL
// of the frps vhost listener; headerKey is the AES key from endpointcrypto.
func NewPgResolver(store EndpointStore, channelTarget string, headerKey []byte) *PgResolver {
	return &PgResolver{store: store, channelTarget: channelTarget, headerKey: headerKey}
}

// Resolve implements Resolver.
func (r *PgResolver) Resolve(ctx context.Context, host string) (*Route, error) {
	row, err := r.store.GetActiveTunnelByFQDN(ctx, host)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resolve site route %q: %w", host, err)
	}

	route := &Route{
		Host:            host,
		AccountID:       row.AccountID,
		Mode:            row.Mode,
		PathMode:        PathModePrefix,
		TrustedUpstream: row.Mode == ModeTunnel,
	}
	switch row.Mode {
	case ModeProxy:
		route.Target = row.TargetUrl
		if row.UpstreamPathMode == PathModeStrip {
			route.PathMode = PathModeStrip
		}
		headers, headerErr := r.resolveHeaders(ctx, row.ID)
		if headerErr != nil {
			return nil, headerErr
		}
		route.Headers = headers
	case ModeTunnel:
		route.Target = r.channelTarget
	default:
		// Unknown mode (schema forbids it): leave the target empty so the
		// gateway answers the branded 502 instead of guessing.
		route.Target = ""
	}
	return route, nil
}

// resolveHeaders decrypts one endpoint's custom headers. The AAD binds each
// ciphertext to its row so a database dump cannot be replayed elsewhere.
func (r *PgResolver) resolveHeaders(ctx context.Context, tunnelID string) (map[string]string, error) {
	rows, err := r.store.ListTunnelHeaders(ctx, tunnelID)
	if err != nil {
		return nil, fmt.Errorf("load endpoint headers %s: %w", tunnelID, err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if len(r.headerKey) != endpointcrypto.KeySize {
		return nil, fmt.Errorf("endpoint %s has encrypted headers but AUTH_SECRET is not configured for the site data plane", tunnelID)
	}
	headers := make(map[string]string, len(rows))
	for _, row := range rows {
		name := NormalizeHeaderName(row.Name)
		// Defense in depth: the control plane and the schema already reject
		// these, but a corrupted row must never be injected.
		if IsForbiddenRequestHeader(name) {
			continue
		}
		plaintext, decryptErr := endpointcrypto.Decrypt(r.headerKey, row.ValueEnc, endpointcrypto.HeaderAAD(tunnelID, name))
		if decryptErr != nil {
			return nil, fmt.Errorf("decrypt endpoint header %s/%s: %w", tunnelID, name, decryptErr)
		}
		value := string(plaintext)
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, fmt.Errorf("endpoint header %s/%s contains forbidden control characters", tunnelID, name)
		}
		headers[name] = value
	}
	if len(headers) == 0 {
		return nil, nil
	}
	return headers, nil
}
