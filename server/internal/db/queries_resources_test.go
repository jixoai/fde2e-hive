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
	proxyRow, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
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
		t.Fatalf("CreateTunnel(proxy): %v", err)
	}
	if proxyRow.Status != "active" || proxyRow.Fqdn != proxyFqdn || proxyRow.UpstreamPathMode != "strip" {
		t.Errorf("created proxy = %+v", proxyRow)
	}

	// Active fqdn is globally unique.
	if _, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
		AccountID: otherID, Label: proxyLabel, Fqdn: proxyFqdn, Mode: "proxy",
		Protocol: "https", TargetUrl: &target, UpstreamPathMode: "prefix", BandwidthKbps: 1000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1,
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active fqdn error = %v, want unique violation", err)
	}
	// One active endpoint per (account, label).
	if _, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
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
	tunnelRow, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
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
		t.Fatalf("CreateTunnel(tunnel): %v", err)
	}
	if tunnelRow.Status != "active" || tunnelRow.TargetHost == nil || *tunnelRow.TargetHost != "127.0.0.1" {
		t.Errorf("created tunnel = %+v", tunnelRow)
	}
	// Token hashes are unique across tunnel endpoints.
	otherToken := sha256HexOf("tunnel-other-" + suffix)
	if _, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
		AccountID: otherID, Label: tunnelLabel, Fqdn: tunnelFqdn, Mode: "tunnel",
		Protocol: "http", UpstreamPathMode: "prefix", TargetHost: &targetHost,
		TargetPort: &targetPort, TokenHash: &otherToken, BandwidthKbps: 1000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1,
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active fqdn (tunnel) error = %v, want unique violation", err)
	}

	// List / count / filters.
	listed, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{
		AccountID: &ownerID, Page: 1, PageSize: 10,
	})
	if err != nil || len(listed) != 2 {
		t.Fatalf("ListTunnels(owner) = %d rows, %v", len(listed), err)
	}
	if total, err := q.CountTunnels(ctx, sqlcgen.CountTunnelsParams{AccountID: &ownerID}); err != nil || total != 2 {
		t.Fatalf("CountTunnels(owner) = %d, %v", total, err)
	}
	proxyMode := "proxy"
	filtered, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{
		AccountID: &ownerID, Mode: &proxyMode, Page: 1, PageSize: 10,
	})
	if err != nil || len(filtered) != 1 || filtered[0].ID != proxyRow.ID {
		t.Fatalf("ListTunnels(mode=proxy) = %+v, %v", filtered, err)
	}
	search := suffix
	found, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{
		AccountID: &ownerID, Search: &search, Page: 1, PageSize: 10,
	})
	if err != nil || len(found) != 2 {
		t.Fatalf("ListTunnels(search) = %d, %v; want 2", len(found), err)
	}
	if otherListed, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{AccountID: &otherID, Page: 1, PageSize: 10}); err != nil || len(otherListed) != 0 {
		t.Fatalf("ListTunnels(other) = %d, %v; want 0", len(otherListed), err)
	}

	// Resolver lookup: active + not expired.
	resolved, err := q.GetActiveTunnelByFQDN(ctx, proxyFqdn)
	if err != nil || resolved.ID != proxyRow.ID || resolved.Mode != "proxy" ||
		resolved.TargetUrl != target || resolved.UpstreamPathMode != "strip" {
		t.Fatalf("GetActiveTunnelByFQDN = %+v, %v", resolved, err)
	}

	detail, err := q.GetTunnelByID(ctx, proxyRow.ID)
	if err != nil || detail.Fqdn != proxyFqdn || detail.Username != ownerName || detail.EffectiveStatus != "active" {
		t.Fatalf("GetTunnelByID = %+v, %v", detail, err)
	}
	if pre, err := q.GetActiveTunnelByAccountLabel(ctx, sqlcgen.GetActiveTunnelByAccountLabelParams{
		AccountID: ownerID, Label: proxyLabel,
	}); err != nil || pre.ID != proxyRow.ID {
		t.Fatalf("GetActiveTunnelByAccountLabel = %+v, %v", pre, err)
	}

	// Bandwidth aggregation only counts effective-active rows, and only fixed
	// rows reserve from the pool.
	usage, err := q.GetAccountTunnelBandwidthUsage(ctx, ownerID)
	if err != nil || usage.FixedKbps != 12000 || usage.ElasticWeightTotal != 0 {
		t.Fatalf("GetAccountTunnelBandwidthUsage = %+v, %v; want fixed 12000 / weight 0", usage, err)
	}

	// Header CRUD (ciphertext is opaque to the query layer).
	if err := q.InsertTunnelHeader(ctx, sqlcgen.InsertTunnelHeaderParams{
		TunnelID: proxyRow.ID, Name: "x-api-key", ValueEnc: []byte("sealed-value-0123456789abcdef"),
	}); err != nil {
		t.Fatalf("InsertTunnelHeader: %v", err)
	}
	names, err := q.ListTunnelHeaderNames(ctx, proxyRow.ID)
	if err != nil || len(names) != 1 || names[0] != "x-api-key" {
		t.Fatalf("ListTunnelHeaderNames = %v, %v", names, err)
	}
	headers, err := q.ListTunnelHeaders(ctx, proxyRow.ID)
	if err != nil || len(headers) != 1 || string(headers[0].ValueEnc) != "sealed-value-0123456789abcdef" {
		t.Fatalf("ListTunnelHeaders = %+v, %v", headers, err)
	}
	// Lowercase-only names are enforced in the database.
	if err := q.InsertTunnelHeader(ctx, sqlcgen.InsertTunnelHeaderParams{
		TunnelID: proxyRow.ID, Name: "X-Bad", ValueEnc: []byte("0123456789012345678901234567890123"),
	}); err == nil {
		t.Fatal("uppercase header name accepted by the schema")
	}
	if err := q.DeleteTunnelHeaders(ctx, proxyRow.ID); err != nil {
		t.Fatalf("DeleteTunnelHeaders: %v", err)
	}
	if names, err = q.ListTunnelHeaderNames(ctx, proxyRow.ID); err != nil || len(names) != 0 {
		t.Fatalf("headers after delete = %v, %v", names, err)
	}

	// Update mutable fields (bandwidth + path mode + expiry).
	nextExpiry := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second)
	updated, err := q.UpdateTunnel(ctx, sqlcgen.UpdateTunnelParams{
		Protocol: "https", TargetUrl: &target, UpstreamPathMode: "prefix",
		BandwidthKbps:   5000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1, ExpiresAt: pgTimestamptz(nextExpiry), TunnelID: proxyRow.ID,
	})
	if err != nil || updated.BandwidthKbps != 5000 || updated.UpstreamPathMode != "prefix" {
		t.Fatalf("UpdateTunnel = %+v, %v", updated, err)
	}
	if usage, err = q.GetAccountTunnelBandwidthUsage(ctx, ownerID); err != nil || usage.FixedKbps != 13000 {
		t.Fatalf("fixed usage after update = %+v, %v; want 13000", usage, err)
	}

	// Token rotation writes the auth hash and the sealed copy atomically and
	// only touches tunnel rows.
	rotatedHash := sha256HexOf("rotated-" + suffix)
	rotatedSealed := []byte("nonce1234567ciphertext-and-tag-0123456789")
	rotated, err := q.UpdateTunnelToken(ctx, sqlcgen.UpdateTunnelTokenParams{
		TokenHash: rotatedHash, TokenSealed: rotatedSealed, TunnelID: tunnelRow.ID,
	})
	if err != nil || rotated.ID != tunnelRow.ID {
		t.Fatalf("UpdateTunnelToken = %+v, %v", rotated, err)
	}
	if _, err := q.UpdateTunnelToken(ctx, sqlcgen.UpdateTunnelTokenParams{
		TokenHash: sha256HexOf("proxy-should-fail"), TokenSealed: rotatedSealed, TunnelID: proxyRow.ID,
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("token rotation on proxy error = %v, want ErrNoRows", err)
	}
	auth, err := q.GetTunnelAuthByID(ctx, tunnelRow.ID)
	if err != nil || auth.Label != tunnelLabel || auth.TokenHash == nil || *auth.TokenHash != rotatedHash {
		t.Fatalf("GetTunnelAuthByID = %+v, %v", auth, err)
	}
	// The frps subdomain is the first label of the stored fqdn, so the data
	// plane and the site gateway can never disagree about the routing key.
	if auth.Subdomain != tunnelLabel {
		t.Errorf("GetTunnelAuthByID subdomain = %q, want %q (first fqdn label)", auth.Subdomain, tunnelLabel)
	}
	if auth.Fqdn != tunnelFqdn {
		t.Errorf("GetTunnelAuthByID fqdn = %q, want %q", auth.Fqdn, tunnelFqdn)
	}
	sealed, err := q.GetTunnelTokenSealed(ctx, tunnelRow.ID)
	if err != nil || string(sealed) != string(rotatedSealed) {
		t.Fatalf("GetTunnelTokenSealed = %q, %v; want the rotated ciphertext", sealed, err)
	}
	if _, err := q.GetTunnelTokenSealed(ctx, proxyRow.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetTunnelTokenSealed(proxy) error = %v, want ErrNoRows", err)
	}
	if auth.ExpiresAt.Valid {
		t.Errorf("tunnel expiry = %v, want NULL (never expires)", auth.ExpiresAt)
	}
	if _, err := q.GetTunnelAuthByID(ctx, proxyRow.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetTunnelAuthByID(proxy) error = %v, want ErrNoRows", err)
	}

	// Touch only an active, unexpired tunnel.
	if n, err := q.TouchTunnelLastSeen(ctx, tunnelRow.ID); err != nil || n != 1 {
		t.Fatalf("TouchTunnelLastSeen = %d, %v", n, err)
	}

	// Expiry derivation and global sweep.
	if _, err := pool.Exec(ctx,
		`UPDATE tunnel_endpoints SET expires_at = $2 WHERE id = $1::uuid`, proxyRow.ID, past); err != nil {
		t.Fatalf("set past expiry: %v", err)
	}
	detail, err = q.GetTunnelByID(ctx, proxyRow.ID)
	if err != nil || detail.EffectiveStatus != "expired" {
		t.Fatalf("expired detail = %+v, %v", detail, err)
	}
	if _, err := q.GetActiveTunnelByFQDN(ctx, proxyFqdn); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("resolver saw an expired endpoint: %v", err)
	}
	expired := "expired"
	if rows, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{
		AccountID: &ownerID, Status: &expired, Page: 1, PageSize: 10,
	}); err != nil || len(rows) != 1 {
		t.Fatalf("ListTunnels(status=expired) = %d, %v", len(rows), err)
	}
	if n, err := q.ExpireAllStaleTunnels(ctx); err != nil || n < 1 {
		t.Fatalf("ExpireAllStaleTunnels = %d, %v; want >= 1", n, err)
	}
	if detail, err = q.GetTunnelByID(ctx, proxyRow.ID); err != nil || detail.Status != "expired" {
		t.Fatalf("stored status after sweep = %+v, %v", detail, err)
	}
	// Reviving by moving the deadline into the future restores active.
	if updated, err = q.UpdateTunnel(ctx, sqlcgen.UpdateTunnelParams{
		Protocol: "https", TargetUrl: &target, UpstreamPathMode: "prefix",
		BandwidthKbps:   5000,
		BandwidthMode:   "fixed",
		BandwidthWeight: 1, ExpiresAt: pgTimestamptz(nextExpiry), TunnelID: proxyRow.ID,
	}); err != nil || updated.Status != "active" {
		t.Fatalf("revive endpoint = %+v, %v", updated, err)
	}

	// Revoke is a one-shot transition; a second call yields no row.
	revoked, err := q.RevokeTunnel(ctx, tunnelRow.ID)
	if err != nil || revoked.Status != "revoked" || !revoked.RevokedAt.Valid {
		t.Fatalf("RevokeTunnel = %+v, %v", revoked, err)
	}
	if _, err := q.RevokeTunnel(ctx, tunnelRow.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("second RevokeTunnel error = %v, want ErrNoRows", err)
	}
	if n, err := q.TouchTunnelLastSeen(ctx, tunnelRow.ID); err != nil || n != 0 {
		t.Fatalf("TouchTunnelLastSeen(revoked) = %d, %v; want 0", n, err)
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
