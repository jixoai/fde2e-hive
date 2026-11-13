package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func TestEndpointsQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	ownerName := queryTestUsername(suffix, "qd")
	ownerID := seedQueryAccount(t, pool, ownerName, "user", "active", "personal", nil)
	otherID := seedQueryAccount(t, pool, queryTestUsername(suffix, "qe"), "user", "active", "personal", nil)

	future := time.Now().Add(7 * 24 * time.Hour).UTC().Truncate(time.Second)
	past := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)

	proxyLabel := "docs-" + suffix
	proxyFqdn := proxyLabel + ".site.fde2e.com"
	target := "https://example.com/api"
	proxyRow, err := q.CreateEndpoint(ctx, sqlcgen.CreateEndpointParams{
		AccountID:        ownerID,
		Label:            proxyLabel,
		Fqdn:             proxyFqdn,
		Mode:             "proxy",
		Protocol:         "https",
		TargetUrl:        &target,
		UpstreamPathMode: "strip",
		BandwidthKbps:    4000,
		BandwidthMode:    "fixed",
		BandwidthWeight:  1,
		ExpiresAt:        pgTimestamptz(future),
	})
	if err != nil {
		t.Fatalf("CreateEndpoint(proxy): %v", err)
	}
	if proxyRow.Status != "active" || proxyRow.Fqdn != proxyFqdn || proxyRow.UpstreamPathMode != "strip" {
		t.Errorf("created proxy = %+v", proxyRow)
	}

	// Active fqdn is globally unique.
	if _, err := q.CreateEndpoint(ctx, sqlcgen.CreateEndpointParams{
		AccountID: otherID, Label: proxyLabel, Fqdn: proxyFqdn, Mode: "proxy",
		Protocol: "https", TargetUrl: &target, UpstreamPathMode: "prefix", BandwidthKbps: 1000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1,
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active fqdn error = %v, want unique violation", err)
	}
	// One active endpoint per (account, label).
	if _, err := q.CreateEndpoint(ctx, sqlcgen.CreateEndpointParams{
		AccountID: ownerID, Label: proxyLabel, Fqdn: "other-" + proxyFqdn, Mode: "proxy",
		Protocol: "https", TargetUrl: &target, UpstreamPathMode: "prefix", BandwidthKbps: 1000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1,
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active label error = %v, want unique violation", err)
	}

	tunnelLabel := "app-" + suffix
	tunnelFqdn := tunnelLabel + ".site.fde2e.com"
	tokenHash := sha256HexOf("tunnel-" + suffix)
	targetHost := "127.0.0.1"
	targetPort := int32(8788)
	tunnelRow, err := q.CreateEndpoint(ctx, sqlcgen.CreateEndpointParams{
		AccountID:        ownerID,
		Label:            tunnelLabel,
		Fqdn:             tunnelFqdn,
		Mode:             "tunnel",
		Protocol:         "http",
		UpstreamPathMode: "prefix",
		TargetHost:       &targetHost,
		TargetPort:       &targetPort,
		TokenHash:        &tokenHash,
		BandwidthKbps:    8000,
		BandwidthMode:    "fixed",
		BandwidthWeight:  1,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint(tunnel): %v", err)
	}
	if tunnelRow.Status != "active" || tunnelRow.TargetHost == nil || *tunnelRow.TargetHost != "127.0.0.1" {
		t.Errorf("created tunnel = %+v", tunnelRow)
	}
	// Token hashes are unique across tunnel endpoints.
	otherToken := sha256HexOf("tunnel-other-" + suffix)
	if _, err := q.CreateEndpoint(ctx, sqlcgen.CreateEndpointParams{
		AccountID: otherID, Label: tunnelLabel, Fqdn: tunnelFqdn, Mode: "tunnel",
		Protocol: "http", UpstreamPathMode: "prefix", TargetHost: &targetHost,
		TargetPort: &targetPort, TokenHash: &otherToken, BandwidthKbps: 1000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1,
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active fqdn (tunnel) error = %v, want unique violation", err)
	}

	// List / count / filters.
	listed, err := q.ListEndpoints(ctx, sqlcgen.ListEndpointsParams{
		AccountID: &ownerID, Page: 1, PageSize: 10,
	})
	if err != nil || len(listed) != 2 {
		t.Fatalf("ListEndpoints(owner) = %d rows, %v", len(listed), err)
	}
	if total, err := q.CountEndpoints(ctx, sqlcgen.CountEndpointsParams{AccountID: &ownerID}); err != nil || total != 2 {
		t.Fatalf("CountEndpoints(owner) = %d, %v", total, err)
	}
	proxyMode := "proxy"
	filtered, err := q.ListEndpoints(ctx, sqlcgen.ListEndpointsParams{
		AccountID: &ownerID, Mode: &proxyMode, Page: 1, PageSize: 10,
	})
	if err != nil || len(filtered) != 1 || filtered[0].ID != proxyRow.ID {
		t.Fatalf("ListEndpoints(mode=proxy) = %+v, %v", filtered, err)
	}
	search := suffix
	found, err := q.ListEndpoints(ctx, sqlcgen.ListEndpointsParams{
		AccountID: &ownerID, Search: &search, Page: 1, PageSize: 10,
	})
	if err != nil || len(found) != 2 {
		t.Fatalf("ListEndpoints(search) = %d, %v; want 2", len(found), err)
	}
	if otherListed, err := q.ListEndpoints(ctx, sqlcgen.ListEndpointsParams{AccountID: &otherID, Page: 1, PageSize: 10}); err != nil || len(otherListed) != 0 {
		t.Fatalf("ListEndpoints(other) = %d, %v; want 0", len(otherListed), err)
	}

	// Resolver lookup: active + not expired.
	resolved, err := q.GetActiveEndpointByFQDN(ctx, proxyFqdn)
	if err != nil || resolved.ID != proxyRow.ID || resolved.Mode != "proxy" ||
		resolved.TargetUrl != target || resolved.UpstreamPathMode != "strip" {
		t.Fatalf("GetActiveEndpointByFQDN = %+v, %v", resolved, err)
	}

	detail, err := q.GetEndpointByID(ctx, proxyRow.ID)
	if err != nil || detail.Fqdn != proxyFqdn || detail.Username != ownerName || detail.EffectiveStatus != "active" {
		t.Fatalf("GetEndpointByID = %+v, %v", detail, err)
	}
	if pre, err := q.GetActiveEndpointByAccountLabel(ctx, sqlcgen.GetActiveEndpointByAccountLabelParams{
		AccountID: ownerID, Label: proxyLabel,
	}); err != nil || pre.ID != proxyRow.ID {
		t.Fatalf("GetActiveEndpointByAccountLabel = %+v, %v", pre, err)
	}

	// Bandwidth aggregation only counts effective-active rows, and only fixed
	// rows reserve from the pool.
	usage, err := q.GetAccountEndpointBandwidthUsage(ctx, ownerID)
	if err != nil || usage.FixedKbps != 12000 || usage.ElasticWeightTotal != 0 {
		t.Fatalf("GetAccountEndpointBandwidthUsage = %+v, %v; want fixed 12000 / weight 0", usage, err)
	}

	// Header CRUD (ciphertext is opaque to the query layer).
	if err := q.InsertEndpointHeader(ctx, sqlcgen.InsertEndpointHeaderParams{
		EndpointID: proxyRow.ID, Name: "x-api-key", ValueEnc: []byte("sealed-value-0123456789abcdef"),
	}); err != nil {
		t.Fatalf("InsertEndpointHeader: %v", err)
	}
	names, err := q.ListEndpointHeaderNames(ctx, proxyRow.ID)
	if err != nil || len(names) != 1 || names[0] != "x-api-key" {
		t.Fatalf("ListEndpointHeaderNames = %v, %v", names, err)
	}
	headers, err := q.ListEndpointHeaders(ctx, proxyRow.ID)
	if err != nil || len(headers) != 1 || string(headers[0].ValueEnc) != "sealed-value-0123456789abcdef" {
		t.Fatalf("ListEndpointHeaders = %+v, %v", headers, err)
	}
	// Lowercase-only names are enforced in the database.
	if err := q.InsertEndpointHeader(ctx, sqlcgen.InsertEndpointHeaderParams{
		EndpointID: proxyRow.ID, Name: "X-Bad", ValueEnc: []byte("0123456789012345678901234567890123"),
	}); err == nil {
		t.Fatal("uppercase header name accepted by the schema")
	}
	if err := q.DeleteEndpointHeaders(ctx, proxyRow.ID); err != nil {
		t.Fatalf("DeleteEndpointHeaders: %v", err)
	}
	if names, err = q.ListEndpointHeaderNames(ctx, proxyRow.ID); err != nil || len(names) != 0 {
		t.Fatalf("headers after delete = %v, %v", names, err)
	}

	// Update mutable fields (bandwidth + path mode + expiry).
	nextExpiry := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second)
	updated, err := q.UpdateEndpoint(ctx, sqlcgen.UpdateEndpointParams{
		Protocol: "https", TargetUrl: &target, UpstreamPathMode: "prefix",
		BandwidthKbps:   5000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1, ExpiresAt: pgTimestamptz(nextExpiry), EndpointID: proxyRow.ID,
	})
	if err != nil || updated.BandwidthKbps != 5000 || updated.UpstreamPathMode != "prefix" {
		t.Fatalf("UpdateEndpoint = %+v, %v", updated, err)
	}
	if usage, err = q.GetAccountEndpointBandwidthUsage(ctx, ownerID); err != nil || usage.FixedKbps != 13000 {
		t.Fatalf("fixed usage after update = %+v, %v; want 13000", usage, err)
	}

	// Token rotation writes the auth hash and the sealed copy atomically and
	// only touches tunnel rows.
	rotatedHash := sha256HexOf("rotated-" + suffix)
	rotatedSealed := []byte("nonce1234567ciphertext-and-tag-0123456789")
	rotated, err := q.UpdateEndpointToken(ctx, sqlcgen.UpdateEndpointTokenParams{
		TokenHash: rotatedHash, TokenSealed: rotatedSealed, EndpointID: tunnelRow.ID,
	})
	if err != nil || rotated.ID != tunnelRow.ID {
		t.Fatalf("UpdateEndpointToken = %+v, %v", rotated, err)
	}
	if _, err := q.UpdateEndpointToken(ctx, sqlcgen.UpdateEndpointTokenParams{
		TokenHash: sha256HexOf("proxy-should-fail"), TokenSealed: rotatedSealed, EndpointID: proxyRow.ID,
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("token rotation on proxy error = %v, want ErrNoRows", err)
	}
	auth, err := q.GetEndpointAuthByID(ctx, tunnelRow.ID)
	if err != nil || auth.Label != tunnelLabel || auth.TokenHash == nil || *auth.TokenHash != rotatedHash {
		t.Fatalf("GetEndpointAuthByID = %+v, %v", auth, err)
	}
	// The frps subdomain is the first label of the stored fqdn, so the data
	// plane and the site gateway can never disagree about the routing key.
	if auth.Subdomain != tunnelLabel {
		t.Errorf("GetEndpointAuthByID subdomain = %q, want %q (first fqdn label)", auth.Subdomain, tunnelLabel)
	}
	if auth.Fqdn != tunnelFqdn {
		t.Errorf("GetEndpointAuthByID fqdn = %q, want %q", auth.Fqdn, tunnelFqdn)
	}
	sealed, err := q.GetEndpointTokenSealed(ctx, tunnelRow.ID)
	if err != nil || string(sealed) != string(rotatedSealed) {
		t.Fatalf("GetEndpointTokenSealed = %q, %v; want the rotated ciphertext", sealed, err)
	}
	if _, err := q.GetEndpointTokenSealed(ctx, proxyRow.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetEndpointTokenSealed(proxy) error = %v, want ErrNoRows", err)
	}
	if auth.ExpiresAt.Valid {
		t.Errorf("tunnel expiry = %v, want NULL (never expires)", auth.ExpiresAt)
	}
	if _, err := q.GetEndpointAuthByID(ctx, proxyRow.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetEndpointAuthByID(proxy) error = %v, want ErrNoRows", err)
	}

	// Touch only an active, unexpired tunnel.
	if n, err := q.TouchEndpointLastSeen(ctx, tunnelRow.ID); err != nil || n != 1 {
		t.Fatalf("TouchEndpointLastSeen = %d, %v", n, err)
	}

	// Expiry derivation and global sweep.
	if _, err := pool.Exec(ctx,
		`UPDATE endpoints SET expires_at = $2 WHERE id = $1::uuid`, proxyRow.ID, past); err != nil {
		t.Fatalf("set past expiry: %v", err)
	}
	detail, err = q.GetEndpointByID(ctx, proxyRow.ID)
	if err != nil || detail.EffectiveStatus != "expired" {
		t.Fatalf("expired detail = %+v, %v", detail, err)
	}
	if _, err := q.GetActiveEndpointByFQDN(ctx, proxyFqdn); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("resolver saw an expired endpoint: %v", err)
	}
	expired := "expired"
	if rows, err := q.ListEndpoints(ctx, sqlcgen.ListEndpointsParams{
		AccountID: &ownerID, Status: &expired, Page: 1, PageSize: 10,
	}); err != nil || len(rows) != 1 {
		t.Fatalf("ListEndpoints(status=expired) = %d, %v", len(rows), err)
	}
	if n, err := q.ExpireAllStaleEndpoints(ctx); err != nil || n < 1 {
		t.Fatalf("ExpireAllStaleEndpoints = %d, %v; want >= 1", n, err)
	}
	if detail, err = q.GetEndpointByID(ctx, proxyRow.ID); err != nil || detail.Status != "expired" {
		t.Fatalf("stored status after sweep = %+v, %v", detail, err)
	}
	// Reviving by moving the deadline into the future restores active.
	if updated, err = q.UpdateEndpoint(ctx, sqlcgen.UpdateEndpointParams{
		Protocol: "https", TargetUrl: &target, UpstreamPathMode: "prefix",
		BandwidthKbps:   5000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1, ExpiresAt: pgTimestamptz(nextExpiry), EndpointID: proxyRow.ID,
	}); err != nil || updated.Status != "active" {
		t.Fatalf("revive endpoint = %+v, %v", updated, err)
	}

	// Revoke is a one-shot transition; a second call yields no row.
	revoked, err := q.RevokeEndpoint(ctx, tunnelRow.ID)
	if err != nil || revoked.Status != "revoked" || !revoked.RevokedAt.Valid {
		t.Fatalf("RevokeEndpoint = %+v, %v", revoked, err)
	}
	if _, err := q.RevokeEndpoint(ctx, tunnelRow.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("second RevokeEndpoint error = %v, want ErrNoRows", err)
	}
	if n, err := q.TouchEndpointLastSeen(ctx, tunnelRow.ID); err != nil || n != 0 {
		t.Fatalf("TouchEndpointLastSeen(revoked) = %d, %v; want 0", n, err)
	}

	// Account bandwidth pool: read defaults and update the TURN reservation.
	bandwidth, err := q.GetAccountBandwidth(ctx, ownerID)
	if err != nil || bandwidth.BandwidthKbps != 20000 || bandwidth.TurnBandwidthKbps != 2000 {
		t.Fatalf("GetAccountBandwidth defaults = %+v, %v", bandwidth, err)
	}
	updatedBandwidth, err := q.UpdateAccountTurnBandwidth(ctx, sqlcgen.UpdateAccountTurnBandwidthParams{
		TurnBandwidthKbps: 3000,
		AccountID:         ownerID,
	})
	if err != nil || updatedBandwidth.TurnBandwidthKbps != 3000 {
		t.Fatalf("UpdateAccountTurnBandwidth = %+v, %v", updatedBandwidth, err)
	}
}
