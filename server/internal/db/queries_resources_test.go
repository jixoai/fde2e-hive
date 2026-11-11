package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func TestDomainsQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	ownerName := queryTestUsername(suffix, "qd")
	ownerID := seedQueryAccount(t, pool, ownerName, "user", "active", "personal", nil)
	otherID := seedQueryAccount(t, pool, queryTestUsername(suffix, "qe"), "user", "active", "personal", nil)

	fqdn := "web-" + ownerName + ".site.fde2e.com"
	created, err := q.CreateDomain(ctx, sqlcgen.CreateDomainParams{
		AccountID:   ownerID,
		TargetKind:  "channel",
		ServiceSlug: "web",
		Fqdn:        fqdn,
	})
	if err != nil {
		t.Fatalf("CreateDomain: %v", err)
	}
	if created.Status != "active" || created.Fqdn != fqdn || created.TargetKind != "channel" {
		t.Errorf("created domain = %+v", created)
	}

	// Active fqdn is globally unique (partial unique index).
	if _, err := q.CreateDomain(ctx, sqlcgen.CreateDomainParams{
		AccountID:   otherID,
		TargetKind:  "upstream",
		ServiceSlug: "app",
		Fqdn:        fqdn,
		Target:      strPtr("https://example.com"),
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active fqdn error = %v, want unique violation", err)
	}
	// One active domain per (account, service).
	if _, err := q.CreateDomain(ctx, sqlcgen.CreateDomainParams{
		AccountID:   ownerID,
		TargetKind:  "channel",
		ServiceSlug: "web",
		Fqdn:        "web2-" + ownerName + ".site.fde2e.com",
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active service error = %v, want unique violation", err)
	}

	listed, err := q.ListDomains(ctx, sqlcgen.ListDomainsParams{AccountID: &ownerID, Page: 1, PageSize: 10})
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListDomains(owner) = %d rows, %v", len(listed), err)
	}
	if listed[0].Username != ownerName {
		t.Errorf("list username = %q, want %s", listed[0].Username, ownerName)
	}
	if total, err := q.CountDomains(ctx, sqlcgen.CountDomainsParams{AccountID: &ownerID}); err != nil || total != 1 {
		t.Fatalf("CountDomains(owner) = %d, %v", total, err)
	}
	active := "active"
	listed, err = q.ListDomains(ctx, sqlcgen.ListDomainsParams{AccountID: &ownerID, Status: &active, Page: 1, PageSize: 10})
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListDomains(status=active) = %d, %v", len(listed), err)
	}
	otherListed, err := q.ListDomains(ctx, sqlcgen.ListDomainsParams{AccountID: &otherID, Page: 1, PageSize: 10})
	if err != nil || len(otherListed) != 0 {
		t.Fatalf("ListDomains(other) = %d rows, %v; want 0", len(otherListed), err)
	}

	byFQDN, err := q.GetActiveDomainByFQDN(ctx, fqdn)
	if err != nil || byFQDN.ID != created.ID || byFQDN.AccountID != ownerID {
		t.Fatalf("GetActiveDomainByFQDN = %+v, %v", byFQDN, err)
	}
	detail, err := q.GetDomainByID(ctx, created.ID)
	if err != nil || detail.Fqdn != fqdn || detail.Username != ownerName {
		t.Fatalf("GetDomainByID = %+v, %v", detail, err)
	}

	released, err := q.ReleaseDomain(ctx, sqlcgen.ReleaseDomainParams{
		ReleasedBy:   &ownerID,
		CooldownDays: 30,
		DomainID:     created.ID,
	})
	if err != nil {
		t.Fatalf("ReleaseDomain: %v", err)
	}
	if released.Status != "released" || released.ReleasedBy != ownerID {
		t.Errorf("released domain = %+v", released)
	}
	if !released.CooldownUntil.Valid || released.CooldownUntil.Time.Before(time.Now().Add(29*24*time.Hour)) {
		t.Errorf("cooldown until = %v, want ~30 days out", released.CooldownUntil)
	}
	if _, err := q.ReleaseDomain(ctx, sqlcgen.ReleaseDomainParams{
		ReleasedBy:   &ownerID,
		CooldownDays: 30,
		DomainID:     created.ID,
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("second ReleaseDomain error = %v, want ErrNoRows", err)
	}
	if _, err := q.GetActiveDomainByFQDN(ctx, fqdn); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("active domain after release error = %v, want ErrNoRows", err)
	}
	cooldown, err := q.GetDomainCooldown(ctx, fqdn)
	if err != nil {
		t.Fatalf("GetDomainCooldown: %v", err)
	}
	if !cooldown.CooldownUntil.Valid || !cooldown.LastReleasedAt.Valid {
		t.Errorf("cooldown row = %+v", cooldown)
	}
	releasedStatus := "released"
	if rows, err := q.ListDomains(ctx, sqlcgen.ListDomainsParams{AccountID: &ownerID, Status: &releasedStatus, Page: 1, PageSize: 10}); err != nil || len(rows) != 1 {
		t.Fatalf("ListDomains(released) = %d, %v", len(rows), err)
	}

	// Gateway compensation restores the active row (and clears cooldown).
	if n, err := q.RevertDomainRelease(ctx, created.ID); err != nil || n != 1 {
		t.Fatalf("RevertDomainRelease = %d, %v", n, err)
	}
	if detail, err = q.GetDomainByID(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if detail.Status != "active" || detail.ReleasedAt.Valid || detail.CooldownUntil.Valid {
		t.Errorf("reverted domain = %+v", detail)
	}
	if tonly, err := q.ListDomains(ctx, sqlcgen.ListDomainsParams{AccountID: &ownerID, Status: &active, Page: 1, PageSize: 10}); err != nil || len(tonly) != 1 {
		t.Fatalf("active after revert = %d, %v", len(tonly), err)
	}

	slugs, err := q.ListDomainServiceSlugs(ctx)
	if err != nil {
		t.Fatalf("ListDomainServiceSlugs: %v", err)
	}
	found := false
	for _, slug := range slugs {
		if slug == "web" {
			found = true
		}
	}
	if !found {
		t.Errorf("service slugs = %v, want web", slugs)
	}
}

func TestTunnelsQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	ownerID := seedQueryAccount(t, pool, queryTestUsername(suffix, "qt"), "user", "active", "personal", nil)
	future := time.Now().Add(7 * 24 * time.Hour).UTC().Truncate(time.Second)
	past := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)

	subdomain := "app-" + suffix
	activeTunnel, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
		AccountID:  ownerID,
		Name:       "app-" + suffix,
		Subdomain:  subdomain,
		TokenHash:  sha256HexOf("tunnel-1-" + suffix),
		TargetHost: "127.0.0.1",
		TargetPort: 8080,
		ExpiresAt:  pgTimestamptz(future),
	})
	if err != nil {
		t.Fatalf("CreateTunnel: %v", err)
	}
	if activeTunnel.Status != "active" || activeTunnel.EffectiveStatus != "active" {
		t.Errorf("active tunnel = %+v", activeTunnel)
	}

	if _, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
		AccountID:  ownerID,
		Name:       "other-" + suffix,
		Subdomain:  subdomain,
		TokenHash:  sha256HexOf("tunnel-2-" + suffix),
		TargetHost: "127.0.0.1",
		TargetPort: 8081,
		ExpiresAt:  pgTimestamptz(future),
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active subdomain error = %v, want unique violation", err)
	}
	if _, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
		AccountID:  ownerID,
		Name:       "app-" + suffix,
		Subdomain:  "app2-" + suffix,
		TokenHash:  sha256HexOf("tunnel-3-" + suffix),
		TargetHost: "127.0.0.1",
		TargetPort: 8082,
		ExpiresAt:  pgTimestamptz(future),
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate active account/name error = %v, want unique violation", err)
	}

	expiredTunnel, err := q.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
		AccountID:  ownerID,
		Name:       "old-" + suffix,
		Subdomain:  "old-" + suffix,
		TokenHash:  sha256HexOf("tunnel-4-" + suffix),
		TargetHost: "localhost",
		TargetPort: 9000,
		ExpiresAt:  pgTimestamptz(past),
	})
	if err != nil {
		t.Fatalf("CreateTunnel(expired): %v", err)
	}
	if expiredTunnel.Status != "active" || expiredTunnel.EffectiveStatus != "expired" {
		t.Errorf("expired tunnel = %+v, want stored active / effective expired", expiredTunnel)
	}

	all, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{AccountID: &ownerID, Page: 1, PageSize: 10})
	if err != nil || len(all) != 2 {
		t.Fatalf("ListTunnels(all) = %d rows, %v; want 2", len(all), err)
	}
	if total, err := q.CountTunnels(ctx, sqlcgen.CountTunnelsParams{AccountID: &ownerID}); err != nil || total != 2 {
		t.Fatalf("CountTunnels(all) = %d, %v; want 2", total, err)
	}
	activeStatus := "active"
	activeRows, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{AccountID: &ownerID, Status: &activeStatus, Page: 1, PageSize: 10})
	if err != nil || len(activeRows) != 1 || activeRows[0].ID != activeTunnel.ID {
		t.Fatalf("ListTunnels(active) = %+v, %v", activeRows, err)
	}
	expiredStatus := "expired"
	expiredRows, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{AccountID: &ownerID, Status: &expiredStatus, Page: 1, PageSize: 10})
	if err != nil || len(expiredRows) != 1 || expiredRows[0].ID != expiredTunnel.ID {
		t.Fatalf("ListTunnels(expired) = %+v, %v", expiredRows, err)
	}
	search := "old-" + suffix
	searchRows, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{AccountID: &ownerID, Search: &search, Page: 1, PageSize: 10})
	if err != nil || len(searchRows) != 1 {
		t.Fatalf("ListTunnels(search) = %d rows, %v", len(searchRows), err)
	}

	detail, err := q.GetTunnelByID(ctx, activeTunnel.ID)
	if err != nil || detail.Subdomain != subdomain || detail.Username == "" {
		t.Fatalf("GetTunnelByID = %+v, %v", detail, err)
	}
	usage, err := q.GetTunnelQuotaUsage(ctx, ownerID)
	if err != nil {
		t.Fatalf("GetTunnelQuotaUsage: %v", err)
	}
	if usage.ActiveCount != 1 || usage.CreatedLast24h != 2 {
		t.Errorf("quota usage = %+v, want active=1 created24h=2", usage)
	}

	revoked, err := q.RevokeTunnel(ctx, activeTunnel.ID)
	if err != nil || revoked.Status != "revoked" || revoked.EffectiveStatus != "revoked" {
		t.Fatalf("RevokeTunnel = %+v, %v", revoked, err)
	}
	if _, err := q.RevokeTunnel(ctx, activeTunnel.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("second RevokeTunnel error = %v, want ErrNoRows", err)
	}
	revokedStatus := "revoked"
	if rows, err := q.ListTunnels(ctx, sqlcgen.ListTunnelsParams{AccountID: &ownerID, Status: &revokedStatus, Page: 1, PageSize: 10}); err != nil || len(rows) != 1 {
		t.Fatalf("ListTunnels(revoked) = %d, %v", len(rows), err)
	}
	usage, err = q.GetTunnelQuotaUsage(ctx, ownerID)
	if err != nil || usage.ActiveCount != 0 {
		t.Fatalf("quota usage after revoke = %+v, %v", usage, err)
	}
}
