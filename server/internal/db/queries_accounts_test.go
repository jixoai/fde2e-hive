package db_test

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

type capabilityGrantJSON struct {
	Slug      string     `json:"slug"`
	Source    *string    `json:"source,omitempty"`
	ExpiresAt *time.Time `json:"expires_at"`
}

func TestAccountsAdminQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	parentName := queryTestUsername(suffix, "qa")
	parentID := seedQueryAccount(t, pool, parentName, "user", "active", "personal", nil)

	initialExpiry := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	subName := queryTestUsername(suffix, "qb")
	sub, err := q.CreateAccount(ctx, sqlcgen.CreateAccountParams{
		Username:                 subName,
		DisplayName:              "Sub " + suffix,
		Realm:                    "external",
		ActorKind:                "human",
		Role:                     "user",
		MustChangePassword:       true,
		InitialPasswordExpiresAt: pgTimestamptz(initialExpiry),
		CreatedVia:               "internal",
		CreatedBy:                &parentID,
		PasswordHash:             "$test$" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateAccount(sub): %v", err)
	}
	trackQueryAccount(t, pool, sub.ID)
	if sub.Realm != "external" || sub.ActorKind != "human" || !sub.MustChangePassword {
		t.Errorf("created sub = %+v, want realm=external human mustChange=true", sub)
	}
	if !sub.InitialPasswordExpiresAt.Valid || !sub.InitialPasswordExpiresAt.Time.Equal(initialExpiry) {
		t.Errorf("initial password expiry = %v, want %v", sub.InitialPasswordExpiresAt, initialExpiry)
	}
	var credHash string
	var credExpiry pgtype.Timestamptz
	if err := pool.QueryRow(ctx,
		`SELECT password_hash, expires_at FROM credentials WHERE account_id = $1::text::uuid AND provider = 'password'`,
		sub.ID,
	).Scan(&credHash, &credExpiry); err != nil {
		t.Fatalf("load created credential: %v", err)
	}
	if credHash != "$test$"+suffix {
		t.Errorf("credential hash = %q", credHash)
	}
	if !credExpiry.Valid || !credExpiry.Time.Equal(initialExpiry) {
		t.Errorf("credential expiry = %v, want %v", credExpiry, initialExpiry)
	}

	adminName := queryTestUsername(suffix, "qc")
	admin, err := q.CreateAccount(ctx, sqlcgen.CreateAccountParams{
		Username:           adminName,
		DisplayName:        "Admin " + suffix,
		Realm:              "internal",
		ActorKind:          "human",
		Role:               "admin",
		MustChangePassword: false,
		CreatedVia:         "internal",
		PasswordHash:       "$test$admin" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateAccount(admin): %v", err)
	}
	trackQueryAccount(t, pool, admin.ID)

	// Search is a substring match on username/display name; the suffix is unique
	// to this test, so only our three accounts match.
	search := suffix
	all := sqlcgen.ListAccountsAdminParams{Search: &search, Page: 1, PageSize: 10}
	rows, err := q.ListAccountsAdmin(ctx, all)
	if err != nil {
		t.Fatalf("ListAccountsAdmin: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("ListAccountsAdmin rows = %d, want 3", len(rows))
	}
	total, err := q.CountAccountsAdmin(ctx, sqlcgen.CountAccountsAdminParams{Search: &search})
	if err != nil || total != 3 {
		t.Fatalf("CountAccountsAdmin = %d, %v; want 3", total, err)
	}

	role := "admin"
	adminRows, err := q.ListAccountsAdmin(ctx, sqlcgen.ListAccountsAdminParams{Search: &search, Role: &role, Page: 1, PageSize: 10})
	if err != nil || len(adminRows) != 1 || adminRows[0].ID != admin.ID {
		t.Fatalf("admin role filter = %+v, %v", adminRows, err)
	}
	realm := "external"
	subRows, err := q.ListAccountsAdmin(ctx, sqlcgen.ListAccountsAdminParams{Search: &search, Realm: &realm, Page: 1, PageSize: 10})
	if err != nil || len(subRows) != 1 {
		t.Fatalf("realm filter = %d rows, %v; want 1", len(subRows), err)
	}
	actorKind := "human"
	if rowsAll, err := q.ListAccountsAdmin(ctx, sqlcgen.ListAccountsAdminParams{Search: &search, ActorKind: &actorKind, Page: 1, PageSize: 10}); err != nil || len(rowsAll) != 3 {
		t.Fatalf("actorKind filter = %d rows, %v; want 3", len(rowsAll), err)
	}

	// Pagination is stable and total ignores the page window.
	pageOne, err := q.ListAccountsAdmin(ctx, sqlcgen.ListAccountsAdminParams{Search: &search, Page: 1, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	pageTwo, err := q.ListAccountsAdmin(ctx, sqlcgen.ListAccountsAdminParams{Search: &search, Page: 2, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(pageOne) != 2 || len(pageTwo) != 1 {
		t.Errorf("pages = %d/%d rows, want 2/1", len(pageOne), len(pageTwo))
	}
	if pageOne[0].ID == pageTwo[0].ID {
		t.Errorf("page 1 and page 2 overlap on %s", pageOne[0].ID)
	}

	detail, err := q.GetAccountAdminByID(ctx, sub.ID)
	if err != nil {
		t.Fatalf("GetAccountAdminByID: %v", err)
	}
	if detail.Realm != "external" || detail.ActorKind != "human" {
		t.Errorf("detail realm/actorKind = %s/%s, want external/human", detail.Realm, detail.ActorKind)
	}
	if !detail.CredentialExpiresAt.Valid {
		t.Error("detail credential expiry missing")
	}

	// Ban revokes live sessions in the same transaction; repeated transitions
	// are no-ops (no row) so the handler can choose idempotent semantics.
	sessionHash := sha256HexOf("session-" + suffix)
	if _, err := pool.Exec(ctx,
		`INSERT INTO sessions (token_hash, account_id, expires_at) VALUES ($1, $2::text::uuid, now() + interval '1 hour')`,
		sessionHash, sub.ID,
	); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	banned, err := q.BanAccount(ctx, sub.ID)
	if err != nil || banned.Status != "banned" {
		t.Fatalf("BanAccount = %+v, %v", banned, err)
	}
	revoked, err := q.DeleteSessionsByAccount(ctx, sub.ID)
	if err != nil || revoked != 1 {
		t.Fatalf("DeleteSessionsByAccount = %d, %v; want 1", revoked, err)
	}
	if _, err := q.BanAccount(ctx, sub.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("second BanAccount error = %v, want ErrNoRows", err)
	}
	unbanned, err := q.UnbanAccount(ctx, sub.ID)
	if err != nil || unbanned.Status != "active" {
		t.Fatalf("UnbanAccount = %+v, %v", unbanned, err)
	}
	if _, err := q.UnbanAccount(ctx, sub.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("second UnbanAccount error = %v, want ErrNoRows", err)
	}

	// Reset initial password: credential upsert + forced change flag + expiry.
	resetExpiry := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	resetHash := "$reset$" + suffix
	reset, err := q.ResetInitialPassword(ctx, sqlcgen.ResetInitialPasswordParams{
		InitialPasswordExpiresAt: pgTimestamptz(resetExpiry),
		AccountID:                sub.ID,
		PasswordHash:             resetHash,
	})
	if err != nil {
		t.Fatalf("ResetInitialPassword: %v", err)
	}
	if !reset.MustChangePassword {
		t.Error("ResetInitialPassword did not set must_change_password")
	}
	if !reset.InitialPasswordExpiresAt.Valid || !reset.InitialPasswordExpiresAt.Time.Equal(resetExpiry) {
		t.Errorf("reset expiry = %v, want %v", reset.InitialPasswordExpiresAt, resetExpiry)
	}
	if err := pool.QueryRow(ctx,
		`SELECT password_hash, expires_at FROM credentials WHERE account_id = $1::text::uuid AND provider = 'password'`,
		sub.ID,
	).Scan(&credHash, &credExpiry); err != nil {
		t.Fatalf("reload credential: %v", err)
	}
	if credHash != resetHash || !credExpiry.Valid || !credExpiry.Time.Equal(resetExpiry) {
		t.Errorf("reset credential = (%q, %v), want (%q, %v)", credHash, credExpiry, resetHash, resetExpiry)
	}
	if _, err := q.ResetInitialPassword(ctx, sqlcgen.ResetInitialPasswordParams{
		InitialPasswordExpiresAt: pgTimestamptz(resetExpiry),
		AccountID:                "00000000-0000-0000-0000-000000000000",
		PasswordHash:             resetHash,
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("reset for missing account error = %v, want ErrNoRows", err)
	}

	// Username availability ignores credential state (half-provisioned accounts
	// still reserve the name).
	if present, err := q.UsernameExists(ctx, subName); err != nil || !present {
		t.Errorf("UsernameExists(existing) = %v, %v; want true", present, err)
	}
	if present, err := q.UsernameExists(ctx, queryTestUsername(suffix, "qz")); err != nil || present {
		t.Errorf("UsernameExists(missing) = %v, %v; want false", present, err)
	}

	// Self-service password rotation: hash replaced, expiry cleared, forced
	// change flow exited, other sessions revoked while the current one stays.
	credential, err := q.GetPasswordCredential(ctx, sub.ID)
	if err != nil || credential.PasswordHash != resetHash || !credential.ExpiresAt.Valid {
		t.Fatalf("GetPasswordCredential = %+v, %v", credential, err)
	}
	finalHash := "$final$" + suffix
	rotated, err := q.UpdatePassword(ctx, sqlcgen.UpdatePasswordParams{AccountID: sub.ID, PasswordHash: finalHash})
	if err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if rotated.MustChangePassword {
		t.Error("UpdatePassword left must_change_password set")
	}
	credential, err = q.GetPasswordCredential(ctx, sub.ID)
	if err != nil || credential.PasswordHash != finalHash || credential.ExpiresAt.Valid {
		t.Fatalf("credential after rotation = %+v, %v", credential, err)
	}
	if detail, err = q.GetAccountAdminByID(ctx, sub.ID); err != nil || detail.InitialPasswordExpiresAt.Valid {
		t.Fatalf("account after rotation = %+v, %v", detail, err)
	}
	keepHash := sha256HexOf("keep-" + suffix)
	otherHash := sha256HexOf("other-" + suffix)
	if _, err := pool.Exec(ctx,
		`INSERT INTO sessions (token_hash, account_id, expires_at)
		 VALUES ($1, $2::text::uuid, now() + interval '1 hour'),
		        ($3, $2::text::uuid, now() + interval '1 hour')`,
		keepHash, sub.ID, otherHash,
	); err != nil {
		t.Fatalf("seed sessions for rotation: %v", err)
	}
	removedSessions, err := q.DeleteOtherSessionsByAccount(ctx, sqlcgen.DeleteOtherSessionsByAccountParams{
		AccountID:     sub.ID,
		KeepTokenHash: keepHash,
	})
	if err != nil || removedSessions != 1 {
		t.Fatalf("DeleteOtherSessionsByAccount = %d, %v; want 1", removedSessions, err)
	}
	var remainingHash string
	if err := pool.QueryRow(ctx,
		`SELECT token_hash FROM sessions WHERE account_id = $1::text::uuid`, sub.ID,
	).Scan(&remainingHash); err != nil {
		t.Fatalf("load remaining session: %v", err)
	}
	if remainingHash != keepHash {
		t.Errorf("remaining session = %q, want %q", remainingHash, keepHash)
	}

	// An external account cannot be promoted to admin (DB constraint).
	if _, err := q.UpdateAccountRole(ctx, sqlcgen.UpdateAccountRoleParams{Role: "admin", AccountID: sub.ID}); err == nil {
		t.Fatalf("UpdateAccountRole(external->admin) succeeded, want constraint violation")
	} else if !isCheckViolation(err) {
		t.Fatalf("UpdateAccountRole(external->admin) error = %v, want 23514", err)
	}

	// Batch capability replacement: upsert twice is idempotent, then a smaller
	// keep-set revokes the rest.
	alphaSlug := "qtest.a" + suffix + ".alpha"
	betaSlug := "qtest.a" + suffix + ".beta"
	seedQueryCapabilityDefinition(t, pool, alphaSlug, "Alpha", "qtest-"+suffix)
	seedQueryCapabilityDefinition(t, pool, betaSlug, "Beta", "qtest-"+suffix)
	grantExpiry := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	sourceInvite := "invite"
	grants := []capabilityGrantJSON{
		{Slug: alphaSlug},
		{Slug: betaSlug, Source: &sourceInvite, ExpiresAt: &grantExpiry},
	}
	upsert := func(items []capabilityGrantJSON) []sqlcgen.UpsertCapabilityGrantsRow {
		t.Helper()
		out, err := q.UpsertCapabilityGrants(ctx, sqlcgen.UpsertCapabilityGrantsParams{
			AccountID: sub.ID,
			GrantedBy: &parentID,
			Grants:    mustJSON(t, items),
		})
		if err != nil {
			t.Fatalf("UpsertCapabilityGrants: %v", err)
		}
		return out
	}
	first := upsert(grants)
	if len(first) != 2 {
		t.Fatalf("first upsert returned %d rows, want 2", len(first))
	}
	second := upsert(grants)
	if len(second) != 2 {
		t.Fatalf("second upsert returned %d rows, want 2", len(second))
	}
	var grantCount int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM capability_grants WHERE account_id = $1::text::uuid`, sub.ID,
	).Scan(&grantCount); err != nil || grantCount != 2 {
		t.Fatalf("grant rows after idempotent upsert = %d, %v; want 2", grantCount, err)
	}
	batch, err := q.ListDirectCapabilityGrantsForAccounts(ctx, []string{sub.ID, parentID})
	if err != nil || len(batch) != 2 {
		t.Fatalf("ListDirectCapabilityGrantsForAccounts = %d rows, %v; want 2", len(batch), err)
	}
	for _, row := range batch {
		if row.AccountID != sub.ID {
			t.Errorf("batch grant account = %s, want %s", row.AccountID, sub.ID)
		}
	}
	direct, err := q.ListDirectCapabilityGrants(ctx, sub.ID)
	if err != nil || len(direct) != 2 {
		t.Fatalf("ListDirectCapabilityGrants = %d rows, %v", len(direct), err)
	}
	bySlug := map[string]sqlcgen.ListDirectCapabilityGrantsRow{}
	for _, row := range direct {
		bySlug[row.Slug] = row
	}
	if bySlug[alphaSlug].Source != "manual" || bySlug[alphaSlug].ExpiresAt.Valid {
		t.Errorf("alpha grant = %+v, want manual/no expiry", bySlug[alphaSlug])
	}
	if bySlug[betaSlug].Source != "invite" || !bySlug[betaSlug].ExpiresAt.Valid {
		t.Errorf("beta grant = %+v, want invite/expiry", bySlug[betaSlug])
	}

	removed, err := q.DeleteCapabilityGrantsNotIn(ctx, sqlcgen.DeleteCapabilityGrantsNotInParams{
		AccountID: sub.ID,
		KeepSlugs: []string{alphaSlug},
	})
	if err != nil || removed != 1 {
		t.Fatalf("DeleteCapabilityGrantsNotIn = %d, %v; want 1", removed, err)
	}
	if direct, err = q.ListDirectCapabilityGrants(ctx, sub.ID); err != nil || len(direct) != 1 || direct[0].Slug != alphaSlug {
		t.Fatalf("grants after keep-set = %+v, %v", direct, err)
	}

	sourcePlan := "plan"
	planExpiry := time.Now().Add(6 * time.Hour).UTC().Truncate(time.Second)
	upsert([]capabilityGrantJSON{{Slug: alphaSlug, Source: &sourcePlan, ExpiresAt: &planExpiry}})
	direct, err = q.ListDirectCapabilityGrants(ctx, sub.ID)
	if err != nil || len(direct) != 1 || direct[0].Source != "plan" || !direct[0].ExpiresAt.Valid {
		t.Fatalf("updated grant = %+v, %v", direct, err)
	}

	if n, err := q.DeleteCapabilityGrant(ctx, sqlcgen.DeleteCapabilityGrantParams{
		AccountID:      sub.ID,
		CapabilitySlug: alphaSlug,
	}); err != nil || n != 1 {
		t.Fatalf("DeleteCapabilityGrant = %d, %v; want 1", n, err)
	}
	if n, err := q.DeleteCapabilityGrant(ctx, sqlcgen.DeleteCapabilityGrantParams{
		AccountID:      sub.ID,
		CapabilitySlug: alphaSlug,
	}); err != nil || n != 0 {
		t.Fatalf("second DeleteCapabilityGrant = %d, %v; want 0", n, err)
	}
}

func TestWithTxRollsBackOnError(t *testing.T) {
	pool := requireDatabase(t)
	suffix := queryTestSuffix(t)
	username := queryTestUsername(suffix, "qr")
	boom := errors.New("boom")

	err := db.WithTx(context.Background(), pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.CreateAccount(ctx, sqlcgen.CreateAccountParams{
			Username:           username,
			DisplayName:        "Rollback",
			Realm:              "internal",
			ActorKind:          "human",
			Role:               "user",
			MustChangePassword: false,
			CreatedVia:         "internal",
			PasswordHash:       "$test$" + suffix,
		}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("WithTx error = %v, want boom", err)
	}
	var count int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM accounts WHERE username = $1`, username,
	).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("account rows after rollback = %d, want 0", count)
	}
}

func TestCapabilityCatalogAndEffectiveSet(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	groups := []struct {
		slug  string
		name  string
		group string
	}{
		{"qcat.a" + suffix + ".one", "One", "zeta-" + suffix},
		{"qcat.a" + suffix + ".two", "Two", "zeta-" + suffix},
		{"qcat.a" + suffix + ".three", "Three", "alpha-" + suffix},
	}
	for _, item := range groups {
		seedQueryCapabilityDefinition(t, pool, item.slug, item.name, item.group)
	}

	all, err := q.ListCapabilityDefinitions(ctx)
	if err != nil {
		t.Fatalf("ListCapabilityDefinitions: %v", err)
	}
	found := map[string]bool{}
	for _, row := range all {
		if row.GroupKey == "zeta-"+suffix || row.GroupKey == "alpha-"+suffix {
			found[row.Slug] = true
		}
	}
	if len(found) != 3 {
		t.Errorf("catalog contains %d of our definitions, want 3", len(found))
	}
	groupRows, err := q.ListCapabilityDefinitionsByGroup(ctx, "zeta-"+suffix)
	if err != nil || len(groupRows) != 2 {
		t.Fatalf("group rows = %d, %v; want 2", len(groupRows), err)
	}
	def, err := q.GetCapabilityDefinition(ctx, groups[0].slug)
	if err != nil || def.Name != "One" {
		t.Fatalf("GetCapabilityDefinition = %+v, %v", def, err)
	}
	if _, err := q.GetCapabilityDefinition(ctx, "qcat.a"+suffix+".missing"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("missing definition error = %v, want ErrNoRows", err)
	}

	// Organization inheritance: member inherits active org grants; an expired own
	// row does not shadow the org grant; an active own row wins.
	orgOwner := seedQueryAccountRealm(t, pool, queryTestUsername(suffix, "qp"), "user", "active", "external", "human")
	childID := seedQueryAccountRealm(t, pool, queryTestUsername(suffix, "qc"), "user", "active", "external", "human")
	var orgID string
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO orgs (name, owner_account_id) VALUES ($1, $2::uuid) RETURNING id::text`,
		"Org "+suffix, orgOwner).Scan(&orgID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert org: %v", err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner'), ($1::uuid, $3::uuid, 'member')`,
		orgID, orgOwner, childID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert org members: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id = $1::text::uuid`, orgID)
	})

	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	future := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	if _, err := pool.Exec(ctx,
		`INSERT INTO org_capability_grants (org_id, capability_slug, source) VALUES ($1::uuid, $2, 'manual'), ($1::uuid, $3, 'manual')`,
		orgID, groups[0].slug, groups[1].slug); err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertCapabilityGrants(ctx, sqlcgen.UpsertCapabilityGrantsParams{
		AccountID: childID,
		Grants: mustJSON(t, []capabilityGrantJSON{
			{Slug: groups[1].slug, ExpiresAt: &past},   // expired own row must not shadow org
			{Slug: groups[2].slug, ExpiresAt: &future}, // active own row wins
		}),
	}); err != nil {
		t.Fatal(err)
	}

	effective, err := q.ListEffectiveCapabilities(ctx, childID)
	if err != nil {
		t.Fatalf("ListEffectiveCapabilities: %v", err)
	}
	if len(effective) != 3 {
		t.Fatalf("effective capabilities = %d, want 3: %+v", len(effective), effective)
	}
	got := map[string]sqlcgen.ListEffectiveCapabilitiesRow{}
	slugs := make([]string, 0, len(effective))
	for _, row := range effective {
		got[row.Slug] = row
		slugs = append(slugs, row.Slug)
	}
	sort.Strings(slugs)
	if slugs[0] != groups[0].slug || slugs[1] != groups[2].slug || slugs[2] != groups[1].slug {
		t.Errorf("effective slugs = %v", slugs)
	}
	if !got[groups[0].slug].Inherited {
		t.Error("org-only grant should be inherited")
	}
	if !got[groups[1].slug].Inherited {
		t.Error("expired own grant must not shadow the organization grant")
	}
	if got[groups[2].slug].Inherited {
		t.Error("active own grant must not be marked inherited")
	}
	if !got[groups[2].slug].ExpiresAt.Valid {
		t.Error("active own grant expiry missing")
	}
}
