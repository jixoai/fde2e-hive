package db_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func TestAPITokenQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	ownerID := seedQueryAccount(t, pool, queryTestUsername(suffix, "qk"), "user", "active", "personal", nil)
	otherID := seedQueryAccount(t, pool, queryTestUsername(suffix, "ql"), "user", "active", "personal", nil)

	future := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	first, err := q.CreateAPIToken(ctx, sqlcgen.CreateAPITokenParams{
		AccountID: ownerID,
		Name:      "ci-" + suffix,
		Prefix:    "hvt_" + suffix[:6],
		TokenHash: sha256HexOf("token-1-" + suffix),
		Scopes:    []string{"chat.basic", "files.read"},
		ExpiresAt: pgTimestamptz(future),
		IssuedVia: "self_service",
	})
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	if len(first.Scopes) != 2 || first.RevokedAt.Valid {
		t.Errorf("created token = %+v", first)
	}
	expired, err := q.CreateAPIToken(ctx, sqlcgen.CreateAPITokenParams{
		AccountID: ownerID,
		Name:      "old-" + suffix,
		Prefix:    "hvt_old" + suffix[:3],
		TokenHash: sha256HexOf("token-2-" + suffix),
		Scopes:    []string{"chat.basic"},
		ExpiresAt: pgTimestamptz(past),
		IssuedVia: "self_service",
	})
	if err != nil {
		t.Fatalf("CreateAPIToken(expired): %v", err)
	}
	revokedToken, err := q.CreateAPIToken(ctx, sqlcgen.CreateAPITokenParams{
		AccountID: ownerID,
		Name:      "gone-" + suffix,
		Prefix:    "hvt_gone" + suffix[:2],
		TokenHash: sha256HexOf("token-3-" + suffix),
		Scopes:    []string{"files.read"},
		IssuedVia: "self_service",
	})
	if err != nil {
		t.Fatalf("CreateAPIToken(revoke): %v", err)
	}
	if _, err := q.RevokeAPIToken(ctx, sqlcgen.RevokeAPITokenParams{TokenID: revokedToken.ID, AccountID: ownerID}); err != nil {
		t.Fatalf("RevokeAPIToken: %v", err)
	}

	if _, err := q.CreateAPIToken(ctx, sqlcgen.CreateAPITokenParams{
		AccountID: otherID,
		Name:      "dup-" + suffix,
		Prefix:    "hvt_dup" + suffix[:3],
		TokenHash: sha256HexOf("token-1-" + suffix),
		Scopes:    []string{"chat.basic"},
		IssuedVia: "self_service",
	}); !isUniqueViolation(err) {
		t.Fatalf("duplicate token hash error = %v, want unique violation", err)
	}

	all, err := q.ListAPITokens(ctx, sqlcgen.ListAPITokensParams{AccountID: &ownerID, Page: 1, PageSize: 10})
	if err != nil || len(all) != 3 {
		t.Fatalf("ListAPITokens = %d rows, %v; want 3", len(all), err)
	}
	if total, err := q.CountAPITokens(ctx, sqlcgen.CountAPITokensParams{AccountID: &ownerID}); err != nil || total != 3 {
		t.Fatalf("CountAPITokens = %d, %v; want 3", total, err)
	}
	activeStatus := "active"
	activeRows, err := q.ListAPITokens(ctx, sqlcgen.ListAPITokensParams{AccountID: &ownerID, Status: &activeStatus, Page: 1, PageSize: 10})
	if err != nil || len(activeRows) != 1 || activeRows[0].ID != first.ID {
		t.Fatalf("active tokens = %+v, %v", activeRows, err)
	}
	expiredStatus := "expired"
	if rows, err := q.ListAPITokens(ctx, sqlcgen.ListAPITokensParams{AccountID: &ownerID, Status: &expiredStatus, Page: 1, PageSize: 10}); err != nil || len(rows) != 1 || rows[0].ID != expired.ID {
		t.Fatalf("expired tokens = %+v, %v", rows, err)
	}
	revokedStatus := "revoked"
	if rows, err := q.ListAPITokens(ctx, sqlcgen.ListAPITokensParams{AccountID: &ownerID, Status: &revokedStatus, Page: 1, PageSize: 10}); err != nil || len(rows) != 1 || rows[0].ID != revokedToken.ID {
		t.Fatalf("revoked tokens = %+v, %v", rows, err)
	}
	// Search matches name or prefix.
	search := "gone-" + suffix
	if rows, err := q.ListAPITokens(ctx, sqlcgen.ListAPITokensParams{AccountID: &ownerID, Search: &search, Page: 1, PageSize: 10}); err != nil || len(rows) != 1 {
		t.Fatalf("searched tokens = %d, %v", len(rows), err)
	}
	pageOne, err := q.ListAPITokens(ctx, sqlcgen.ListAPITokensParams{AccountID: &ownerID, Page: 1, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	pageTwo, err := q.ListAPITokens(ctx, sqlcgen.ListAPITokensParams{AccountID: &ownerID, Page: 2, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(pageOne) != 2 || len(pageTwo) != 1 {
		t.Errorf("token pages = %d/%d rows, want 2/1", len(pageOne), len(pageTwo))
	}

	// Bearer validation returns the account snapshot even before the handler
	// applies revoked/expired/banned decisions.
	validated, err := q.GetAPITokenByHash(ctx, sha256HexOf("token-1-"+suffix))
	if err != nil {
		t.Fatalf("GetAPITokenByHash: %v", err)
	}
	if validated.ID != first.ID || validated.TokenStatus != "active" || validated.AccountStatus != "active" {
		t.Errorf("validated token = %+v", validated)
	}
	if validated.Username == "" || validated.Role != "user" || validated.Realm != "internal" || validated.ActorKind != "human" {
		t.Errorf("validated account snapshot = %+v", validated)
	}
	if validated.RevokedAt.Valid {
		t.Error("fresh token unexpectedly revoked")
	}

	if n, err := q.TouchAPITokenLastUsed(ctx, first.ID); err != nil || n != 1 {
		t.Fatalf("TouchAPITokenLastUsed = %d, %v", n, err)
	}
	rows, err := q.ListAPITokens(ctx, sqlcgen.ListAPITokensParams{AccountID: &ownerID, Status: &activeStatus, Page: 1, PageSize: 10})
	if err != nil || len(rows) != 1 || !rows[0].LastUsedAt.Valid {
		t.Fatalf("token after touch = %+v, %v", rows, err)
	}

	if _, err := q.RevokeAPIToken(ctx, sqlcgen.RevokeAPITokenParams{TokenID: first.ID, AccountID: otherID}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("revoke with wrong owner error = %v, want ErrNoRows", err)
	}
	if _, err := q.RevokeAPIToken(ctx, sqlcgen.RevokeAPITokenParams{TokenID: first.ID, AccountID: ownerID}); err != nil {
		t.Fatalf("owner revoke: %v", err)
	}
	if _, err := q.RevokeAPIToken(ctx, sqlcgen.RevokeAPITokenParams{TokenID: first.ID, AccountID: ownerID}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("second revoke error = %v, want ErrNoRows", err)
	}
	validated, err = q.GetAPITokenByHash(ctx, sha256HexOf("token-1-"+suffix))
	if err != nil {
		t.Fatalf("GetAPITokenByHash after revoke: %v", err)
	}
	if !validated.RevokedAt.Valid {
		t.Error("revoked token still has revoked_at NULL")
	}

	// Password-change style bulk revoke: only still-live rows count.
	if n, err := q.RevokeAllAPITokensForAccount(ctx, ownerID); err != nil || n != 1 {
		t.Fatalf("RevokeAllAPITokensForAccount = %d, %v; want 1", n, err)
	}
	if n, err := q.RevokeAllAPITokensForAccount(ctx, ownerID); err != nil || n != 0 {
		t.Fatalf("second RevokeAllAPITokensForAccount = %d, %v; want 0", n, err)
	}
}

var errInviteUnavailable = errors.New("invite unavailable")

func TestInvitesQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	creatorID := seedQueryAccount(t, pool, queryTestUsername(suffix, "qi"), "admin", "active", "personal", nil)
	redeemerID := seedQueryAccount(t, pool, queryTestUsername(suffix, "qj"), "user", "active", "personal", nil)
	alphaSlug := "qinv.a" + suffix + ".alpha"
	betaSlug := "qinv.a" + suffix + ".beta"
	seedQueryCapabilityDefinition(t, pool, alphaSlug, "Invite Alpha", "qinv-"+suffix)
	seedQueryCapabilityDefinition(t, pool, betaSlug, "Invite Beta", "qinv-"+suffix)

	baselineAll, err := q.CountInviteRegistrations(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	baselineActive, err := q.CountInviteRegistrations(ctx, strPtr("active"))
	if err != nil {
		t.Fatal(err)
	}

	future := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)

	activeInvite, err := q.CreateInviteRegistration(ctx, sqlcgen.CreateInviteRegistrationParams{
		Realm:      "external",
		CodeHash:   sha256HexOf("invite-active-" + suffix),
		CodeHint:   "****" + suffix[:4],
		CreatedBy:  &creatorID,
		MaxUses:    2,
		GrantSlugs: []string{alphaSlug},
		ExpiresAt:  pgTimestamptz(future),
	})
	if err != nil {
		t.Fatalf("CreateInviteRegistration: %v", err)
	}
	cleanupQueryInvite(t, pool, activeInvite.ID)
	expiredInvite, err := q.CreateInviteRegistration(ctx, sqlcgen.CreateInviteRegistrationParams{
		Realm:     "external",
		CodeHash:  sha256HexOf("invite-expired-" + suffix),
		CodeHint:  "****e" + suffix[:3],
		CreatedBy: &creatorID,
		MaxUses:   1,
		ExpiresAt: pgTimestamptz(past),
	})
	if err != nil {
		t.Fatalf("CreateInviteRegistration(expired): %v", err)
	}
	cleanupQueryInvite(t, pool, expiredInvite.ID)
	exhaustedInvite, err := q.CreateInviteRegistration(ctx, sqlcgen.CreateInviteRegistrationParams{
		Realm:     "external",
		CodeHash:  sha256HexOf("invite-exhausted-" + suffix),
		CodeHint:  "****x" + suffix[:3],
		CreatedBy: &creatorID,
		MaxUses:   1,
		ExpiresAt: pgTimestamptz(future),
	})
	if err != nil {
		t.Fatalf("CreateInviteRegistration(exhausted): %v", err)
	}
	cleanupQueryInvite(t, pool, exhaustedInvite.ID)
	if _, err := pool.Exec(ctx, `UPDATE invite_registrations SET used_count = max_uses WHERE id = $1::text::uuid`, exhaustedInvite.ID); err != nil {
		t.Fatalf("mark exhausted: %v", err)
	}
	revokedInvite, err := q.CreateInviteRegistration(ctx, sqlcgen.CreateInviteRegistrationParams{
		Realm:     "external",
		CodeHash:  sha256HexOf("invite-revoked-" + suffix),
		CodeHint:  "****r" + suffix[:3],
		CreatedBy: &creatorID,
		MaxUses:   1,
		ExpiresAt: pgTimestamptz(future),
	})
	if err != nil {
		t.Fatalf("CreateInviteRegistration(revoked): %v", err)
	}
	cleanupQueryInvite(t, pool, revokedInvite.ID)
	if _, err := q.RevokeInviteRegistration(ctx, revokedInvite.ID); err != nil {
		t.Fatalf("RevokeInviteRegistration: %v", err)
	}
	if _, err := q.RevokeInviteRegistration(ctx, revokedInvite.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("second RevokeInviteRegistration error = %v, want ErrNoRows", err)
	}

	afterAll, err := q.CountInviteRegistrations(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if afterAll-baselineAll != 4 {
		t.Errorf("invite total delta = %d, want 4", afterAll-baselineAll)
	}
	afterActive, err := q.CountInviteRegistrations(ctx, strPtr("active"))
	if err != nil {
		t.Fatal(err)
	}
	if afterActive-baselineActive != 1 {
		t.Errorf("active invite delta = %d, want 1", afterActive-baselineActive)
	}

	listed, err := q.ListInviteRegistrations(ctx, sqlcgen.ListInviteRegistrationsParams{Page: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("ListInviteRegistrations: %v", err)
	}
	found := map[string]string{}
	for _, row := range listed {
		found[row.ID] = row.DerivedStatus
	}
	if found[activeInvite.ID] != "active" || found[expiredInvite.ID] != "expired" ||
		found[exhaustedInvite.ID] != "exhausted" || found[revokedInvite.ID] != "revoked" {
		t.Errorf("derived statuses = %v", found)
	}
	activeRows, err := q.ListInviteRegistrations(ctx, sqlcgen.ListInviteRegistrationsParams{Status: strPtr("active"), Page: 1, PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range activeRows {
		if row.ID == activeInvite.ID {
			if row.CreatedBy != creatorID || row.CreatedByUsername == "" || len(row.GrantSlugs) != 1 || row.GrantSlugs[0] != alphaSlug {
				t.Errorf("active invite row = %+v", row)
			}
		}
	}
	detail, err := q.GetInviteRegistrationByID(ctx, activeInvite.ID)
	if err != nil || detail.DerivedStatus != "active" || detail.MaxUses != 2 {
		t.Fatalf("GetInviteRegistrationByID = %+v, %v", detail, err)
	}

	// FOR UPDATE redemption: exactly one of two concurrent redeemers wins.
	raceInvite, err := q.CreateInviteRegistration(ctx, sqlcgen.CreateInviteRegistrationParams{
		Realm:      "external",
		CodeHash:   sha256HexOf("invite-race-" + suffix),
		CodeHint:   "****c" + suffix[:3],
		CreatedBy:  &creatorID,
		MaxUses:    1,
		GrantSlugs: []string{alphaSlug},
		ExpiresAt:  pgTimestamptz(future),
	})
	if err != nil {
		t.Fatalf("CreateInviteRegistration(race): %v", err)
	}
	cleanupQueryInvite(t, pool, raceInvite.ID)

	start := make(chan struct{})
	results := make(chan error, 2)
	redeem := func() error {
		return db.WithTx(ctx, pool, func(ctx context.Context, txq *sqlcgen.Queries) error {
			locked, err := txq.GetInviteRegistrationByCodeHashForUpdate(ctx, sha256HexOf("invite-race-"+suffix))
			if err != nil {
				return err
			}
			if locked.DerivedStatus != "active" {
				return errInviteUnavailable
			}
			if _, err := txq.IncrementInviteRegistrationUsedCount(ctx, locked.ID); err != nil {
				return err
			}
			return txq.InsertInviteRegistrationRedemption(ctx, sqlcgen.InsertInviteRegistrationRedemptionParams{
				InviteRegistrationID: locked.ID,
				AccountID:            redeemerID,
				Ip:                   strPtr("127.0.0.1"),
			})
		})
	}
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			results <- redeem()
		}()
	}
	close(start)
	var successes, unavailable int
	for i := 0; i < 2; i++ {
		err := <-results
		switch {
		case err == nil:
			successes++
		case errors.Is(err, errInviteUnavailable):
			unavailable++
		default:
			t.Errorf("unexpected redemption error: %v", err)
		}
	}
	if successes != 1 || unavailable != 1 {
		t.Fatalf("concurrent redemption = %d success / %d unavailable, want 1/1", successes, unavailable)
	}
	var usedCount, redemptionCount int
	if err := pool.QueryRow(ctx, `SELECT used_count FROM invite_registrations WHERE id = $1::text::uuid`, raceInvite.ID).Scan(&usedCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM invite_registration_redemptions WHERE invite_registration_id = $1::text::uuid`, raceInvite.ID,
	).Scan(&redemptionCount); err != nil {
		t.Fatal(err)
	}
	if usedCount != 1 || redemptionCount != 1 {
		t.Errorf("redemption state = used %d / rows %d, want 1/1", usedCount, redemptionCount)
	}
	if err := q.InsertInviteRegistrationRedemption(ctx, sqlcgen.InsertInviteRegistrationRedemptionParams{
		InviteRegistrationID: raceInvite.ID,
		AccountID:            redeemerID,
	}); !isUniqueViolation(err) {
		t.Errorf("duplicate redemption error = %v, want unique violation", err)
	}

	// Preset grants are materialized from the invite, idempotently.
	if n, err := q.InsertInviteRegistrationGrants(ctx, sqlcgen.InsertInviteRegistrationGrantsParams{AccountID: redeemerID, InviteRegistrationID: raceInvite.ID}); err != nil || n != 1 {
		t.Fatalf("InsertInviteRegistrationGrants = %d, %v; want 1", n, err)
	}
	if n, err := q.InsertInviteRegistrationGrants(ctx, sqlcgen.InsertInviteRegistrationGrantsParams{AccountID: redeemerID, InviteRegistrationID: raceInvite.ID}); err != nil || n != 0 {
		t.Fatalf("second InsertInviteRegistrationGrants = %d, %v; want 0", n, err)
	}
	var grantSource string
	if err := pool.QueryRow(ctx,
		`SELECT source FROM capability_grants WHERE account_id = $1::text::uuid AND capability_slug = $2`,
		redeemerID, alphaSlug,
	).Scan(&grantSource); err != nil {
		t.Fatalf("load invite grant: %v", err)
	}
	if grantSource != "invite" {
		t.Errorf("invite grant source = %q, want invite", grantSource)
	}
}

func TestSettingsQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	// The shared dev database is also used by browser E2E runs that flip the
	// registration mode; pin the seed values so this test asserts the query
	// layer instead of whatever the last human/agent left behind.
	prevMode, prevErr := q.GetSetting(ctx, "auth.registration_mode")
	prevTTL, prevTTLErr := q.GetSetting(ctx, "auth.initial_password_ttl_hours")
	if _, err := q.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{Key: "auth.registration_mode", Value: json.RawMessage(`"open"`)}); err != nil {
		t.Fatalf("reset registration mode: %v", err)
	}
	if _, err := q.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{Key: "auth.initial_password_ttl_hours", Value: json.RawMessage(`72`)}); err != nil {
		t.Fatalf("reset initial password ttl: %v", err)
	}
	t.Cleanup(func() {
		if prevErr == nil {
			_, _ = q.UpsertSetting(context.Background(), sqlcgen.UpsertSettingParams{Key: prevMode.Key, Value: prevMode.Value})
		}
		if prevTTLErr == nil {
			_, _ = q.UpsertSetting(context.Background(), sqlcgen.UpsertSettingParams{Key: prevTTL.Key, Value: prevTTL.Value})
		}
	})

	auth, err := q.GetAuthSettings(ctx)
	if err != nil {
		t.Fatalf("GetAuthSettings: %v", err)
	}
	if auth.RegistrationMode != "open" || auth.InitialPasswordTtlHours != 72 {
		t.Errorf("auth settings = %+v, want open/72", auth)
	}
	mode, err := q.GetSetting(ctx, "auth.registration_mode")
	if err != nil {
		t.Fatalf("GetSetting(registration_mode): %v", err)
	}
	if strings.TrimSpace(string(mode.Value)) != `"open"` {
		t.Errorf("registration mode raw = %s, want %q", mode.Value, `"open"`)
	}
	if _, err := q.GetSetting(ctx, "qtest."+suffix+".missing"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("missing setting error = %v, want ErrNoRows", err)
	}

	key := "qtest." + suffix + ".flag"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM settings WHERE key = $1`, key)
	})
	written, err := q.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{
		Key:   key,
		Value: mustJSON(t, map[string]any{"enabled": true}),
	})
	if err != nil {
		t.Fatalf("UpsertSetting: %v", err)
	}
	if string(written.Value) != `{"enabled": true}` {
		t.Errorf("upserted value = %s", written.Value)
	}
	read, err := q.GetSetting(ctx, key)
	if err != nil || string(read.Value) != `{"enabled": true}` {
		t.Fatalf("GetSetting(custom) = %+v, %v", read, err)
	}
	if _, err := q.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{
		Key:   key,
		Value: mustJSON(t, map[string]any{"enabled": false}),
	}); err != nil {
		t.Fatalf("second UpsertSetting: %v", err)
	}
	read, err = q.GetSetting(ctx, key)
	if err != nil || string(read.Value) != `{"enabled": false}` {
		t.Fatalf("GetSetting(custom after update) = %+v, %v", read, err)
	}
	all, err := q.ListSettings(ctx)
	if err != nil {
		t.Fatalf("ListSettings: %v", err)
	}
	found := false
	for _, setting := range all {
		if setting.Key == key {
			found = true
		}
	}
	if !found {
		t.Errorf("custom setting missing from ListSettings")
	}
}

func TestAuditReadQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	accountA := seedQueryAccount(t, pool, queryTestUsername(suffix, "qa"), "user", "active", "personal", nil)
	accountB := seedQueryAccount(t, pool, queryTestUsername(suffix, "qb"), "user", "active", "personal", nil)
	actorA := queryTestUsername(suffix, "qaa")
	actorB := queryTestUsername(suffix, "qbb")
	cleanupQueryAuditActors(t, pool, actorA, actorB)

	now := time.Now().UTC().Truncate(time.Second)
	id1 := insertQueryAudit(t, pool, &accountA, actorA, "login.ok", "登录成功", "info", "127.0.0.1", now.Add(-3*time.Hour))
	id2 := insertQueryAudit(t, pool, &accountA, actorA, "domain.apply", "申请域名", "info", "127.0.0.1", now.Add(-2*time.Hour))
	id3 := insertQueryAudit(t, pool, &accountB, actorB, "login.ok", "登录成功", "info", "127.0.0.2", now.Add(-1*time.Hour))
	id4 := insertQueryAudit(t, pool, &accountB, actorB, "token.create", "创建令牌", "info", "", now)
	id5 := insertQueryAudit(t, pool, &accountA, actorA, "login.fail", "登录失败", "warning", "127.0.0.1", now.Add(-30*time.Minute))

	byAccount, err := q.ListAuditEventsRead(ctx, sqlcgen.ListAuditEventsReadParams{
		AccountID: &accountA,
		PageSize:  10,
	})
	if err != nil {
		t.Fatalf("ListAuditEventsRead(account): %v", err)
	}
	if len(byAccount) != 3 {
		t.Fatalf("account audit rows = %d, want 3", len(byAccount))
	}
	if byAccount[0].ID != id5 || byAccount[1].ID != id2 || byAccount[2].ID != id1 {
		t.Errorf("account audit order = %d,%d,%d; want %d,%d,%d",
			byAccount[0].ID, byAccount[1].ID, byAccount[2].ID, id5, id2, id1)
	}
	if byAccount[0].ActorName != actorA || byAccount[0].Severity != "warning" || byAccount[0].Summary != "登录失败" {
		t.Errorf("audit row = %+v", byAccount[0])
	}

	prefix := "login"
	byType, err := q.ListAuditEventsRead(ctx, sqlcgen.ListAuditEventsReadParams{
		AccountID:       &accountA,
		EventTypePrefix: &prefix,
		PageSize:        10,
	})
	if err != nil || len(byType) != 2 {
		t.Fatalf("type prefix rows = %d, %v; want 2", len(byType), err)
	}
	byActor, err := q.ListAuditEventsRead(ctx, sqlcgen.ListAuditEventsReadParams{
		ActorName: strPtr(suffix[:6]),
		PageSize:  10,
	})
	if err != nil || len(byActor) != 5 {
		t.Fatalf("actor search rows = %d, %v; want 5", len(byActor), err)
	}

	since := pgTimestamptz(now.Add(-150 * time.Minute))
	until := pgTimestamptz(now.Add(-90 * time.Minute))
	// Scope to this test's account: the shared dev database may contain
	// unrelated audit facts (other worktrees' test runs) inside the window.
	windowed, err := q.ListAuditEventsRead(ctx, sqlcgen.ListAuditEventsReadParams{
		AccountID: &accountA,
		Since:     since,
		Until:     until,
		PageSize:  10,
	})
	if err != nil {
		t.Fatalf("time window: %v", err)
	}
	windowIDs := map[int64]bool{}
	for _, row := range windowed {
		windowIDs[row.ID] = true
	}
	if !windowIDs[id2] || windowIDs[id1] || windowIDs[id3] || windowIDs[id4] || windowIDs[id5] {
		t.Errorf("time window ids = %v, want only %d", windowIDs, id2)
	}

	// Cursor pagination over the account feed: no duplicates, no gaps.
	firstPage, err := q.ListAuditEventsRead(ctx, sqlcgen.ListAuditEventsReadParams{
		AccountID: &accountA,
		PageSize:  2,
	})
	if err != nil || len(firstPage) != 2 {
		t.Fatalf("first page = %d rows, %v", len(firstPage), err)
	}
	cursorID := firstPage[len(firstPage)-1].ID
	secondPage, err := q.ListAuditEventsRead(ctx, sqlcgen.ListAuditEventsReadParams{
		AccountID:       &accountA,
		CursorCreatedAt: firstPage[len(firstPage)-1].CreatedAt,
		CursorID:        &cursorID,
		PageSize:        2,
	})
	if err != nil || len(secondPage) != 1 {
		t.Fatalf("second page = %d rows, %v", len(secondPage), err)
	}
	if secondPage[0].ID != id1 {
		t.Errorf("second page id = %d, want %d", secondPage[0].ID, id1)
	}
	// A half-filled cursor is ignored rather than matching nothing.
	partialPage, err := q.ListAuditEventsRead(ctx, sqlcgen.ListAuditEventsReadParams{
		AccountID: &accountA,
		CursorID:  &cursorID,
		PageSize:  2,
	})
	if err != nil || len(partialPage) != 2 || partialPage[0].ID != firstPage[0].ID {
		t.Fatalf("partial cursor page = %+v, %v", partialPage, err)
	}

	detail, err := q.GetAuditEventReadByID(ctx, id1)
	if err != nil {
		t.Fatalf("GetAuditEventReadByID: %v", err)
	}
	if detail.ID != id1 || detail.AccountID != accountA || !strings.HasPrefix(detail.Ip, "127.0.0.1") || string(detail.Meta) != "{}" {
		t.Errorf("audit detail = %+v", detail)
	}
	if _, err := q.GetAuditEventReadByID(ctx, 9223372036854775807); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("missing audit detail error = %v, want ErrNoRows", err)
	}
}

func TestUsageDailyQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	actor := queryTestUsername(suffix, "qu")
	cleanupQueryAuditActors(t, pool, actor)
	accountID := seedQueryAccount(t, pool, actor, "user", "active", "personal", nil)

	// UTC day buckets keep the assertion independent of the machine timezone.
	today := time.Now().UTC().Truncate(24 * time.Hour)
	insertQueryAudit(t, pool, &accountID, actor, "domain.apply", "申请域名", "info", "", today.Add(time.Minute))
	insertQueryAudit(t, pool, &accountID, actor, "domain.apply", "申请域名", "info", "", today.Add(2*time.Minute))
	insertQueryAudit(t, pool, &accountID, actor, "login.ok", "登录成功", "info", "", today.Add(3*time.Minute))
	insertQueryAudit(t, pool, &accountID, actor, "tunnel.channel.create", "创建通道", "info", "", today.AddDate(0, 0, -1).Add(time.Minute))
	insertQueryAudit(t, pool, &accountID, actor, "webrtc.credential.issue", "领取 TURN 凭证", "info", "", today.AddDate(0, 0, -3).Add(time.Minute))
	insertQueryAudit(t, pool, &accountID, actor, "domain.apply", "申请域名", "info", "", today.AddDate(0, 0, -10).Add(time.Minute))

	week, err := q.ListDailyUsageEvents(ctx, sqlcgen.ListDailyUsageEventsParams{AccountID: &accountID, Days: 7})
	if err != nil {
		t.Fatalf("ListDailyUsageEvents(7): %v", err)
	}
	if len(week) != 3 {
		t.Fatalf("week rows = %d, want 3: %+v", len(week), week)
	}
	byDay := map[string]sqlcgen.ListDailyUsageEventsRow{}
	for _, row := range week {
		byDay[row.Day] = row
	}
	todayKey := today.Format("2006-01-02")
	yesterdayKey := today.AddDate(0, 0, -1).Format("2006-01-02")
	threeDaysKey := today.AddDate(0, 0, -3).Format("2006-01-02")
	if byDay[todayKey].Domains != 2 || byDay[todayKey].Tunnels != 0 || byDay[todayKey].Credentials != 0 {
		t.Errorf("today bucket = %+v, want domains=2", byDay[todayKey])
	}
	if byDay[yesterdayKey].Tunnels != 1 {
		t.Errorf("yesterday bucket = %+v, want tunnels=1", byDay[yesterdayKey])
	}
	if byDay[threeDaysKey].Credentials != 1 {
		t.Errorf("three-days-ago bucket = %+v, want credentials=1", byDay[threeDaysKey])
	}
	if _, ok := byDay[today.AddDate(0, 0, -10).Format("2006-01-02")]; ok {
		t.Error("10-day-old event leaked into the 7-day window")
	}
	if week[0].Day > week[1].Day || week[1].Day > week[2].Day {
		t.Errorf("rows not ascending by day: %+v", week)
	}

	short, err := q.ListDailyUsageEvents(ctx, sqlcgen.ListDailyUsageEventsParams{AccountID: &accountID, Days: 2})
	if err != nil {
		t.Fatalf("ListDailyUsageEvents(2): %v", err)
	}
	if len(short) != 2 {
		t.Errorf("two-day rows = %d, want 2: %+v", len(short), short)
	}
}
