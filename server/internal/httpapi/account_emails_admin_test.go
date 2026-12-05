package httpapi_test

// Contract tests for the account email identity administration slice (change
// feat-hive-email-identity, task 3.3): list / add / soft-disable / re-enable /
// primary switch, plus the audit and last-active invariants. Every fixture uses
// a unique suffix; seedAccount cleanup deletes the account and account_emails
// cascades with it.

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func accountEmailStatus(t *testing.T, pool *pgxpool.Pool, id string) (status string, primary bool) {
	t.Helper()
	if err := pool.QueryRow(context.Background(),
		`SELECT status, is_primary FROM account_emails WHERE id = $1::uuid`, id,
	).Scan(&status, &primary); err != nil {
		t.Fatalf("load account email %s: %v", id, err)
	}
	return status, primary
}

func countActiveAccountEmailsFor(t *testing.T, pool *pgxpool.Pool, accountID string) int {
	t.Helper()
	return countRows(t, pool,
		`SELECT count(*) FROM account_emails WHERE account_id = $1::uuid AND status = 'active'`, accountID)
}

func countActivePrimariesFor(t *testing.T, pool *pgxpool.Pool, accountID string) int {
	t.Helper()
	return countRows(t, pool,
		`SELECT count(*) FROM account_emails WHERE account_id = $1::uuid AND is_primary AND status = 'active'`, accountID)
}

func countAuditEventsFor(t *testing.T, pool *pgxpool.Pool, accountID, eventType string) int {
	t.Helper()
	return countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = $2`, accountID, eventType)
}

func itemByID(t *testing.T, payload map[string]any, id string) map[string]any {
	t.Helper()
	for _, raw := range arrayField(t, payload, "items") {
		row := raw.(map[string]any)
		if row["id"] == id {
			return row
		}
	}
	t.Fatalf("identity %s not present in payload: %v", id, payload)
	return nil
}

func TestAccountEmailsAdmin(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminName := "emadm" + suffix
	adminPassword := "admin email identity 123"
	seedAdminAccount(t, pool, adminName, adminPassword)
	adminEnv := newLoggedInEnv(t, pool, adminName, adminPassword)

	userName := "emusr" + suffix
	userPassword := "user email identity 123"
	userID := seedAccount(t, pool, accountSeed{Username: userName, Password: userPassword})
	// The user starts with no identity at all; the first add must auto-promote.
	base := "/api/admin/accounts/" + userID + "/emails"

	// --- authorization ------------------------------------------------------
	anonEnv := newTestEnv(t, pool, nil)
	userEnv := newTestEnv(t, pool, nil)
	loginOK(t, userEnv, userName, userPassword)

	if res := anonEnv.do(t, http.MethodGet, base, "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous GET status = %d, want 401 (body %s)", res.status, res.body)
	}
	if res := userEnv.do(t, http.MethodGet, base, "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin GET status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := userEnv.do(t, http.MethodPost, base, `{"email":"x-y-z@fde2e.com"}`, nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin POST status = %d, want 403 (body %s)", res.status, res.body)
	}
	if res := userEnv.do(t, http.MethodPatch, base+"/019b0bad-0000-7000-8000-000000000000", `{"active":false}`, nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin PATCH status = %d, want 403 (body %s)", res.status, res.body)
	}

	// --- list: 404 for an unknown account, empty list for a fresh account ---
	if res := adminEnv.do(t, http.MethodGet, "/api/admin/accounts/019b0bad-0000-7000-8000-000000000000/emails", "", nil); res.status != http.StatusNotFound {
		t.Fatalf("unknown account status = %d, want 404 (body %s)", res.status, res.body)
	}
	empty := assertStatus(t, adminEnv.do(t, http.MethodGet, base, "", nil), http.StatusOK)
	if items := arrayField(t, empty, "items"); len(items) != 0 {
		t.Fatalf("fresh account items = %d, want 0 (%v)", len(items), empty)
	}
	if primary := empty["primaryEmail"]; primary != nil {
		t.Fatalf("fresh account primaryEmail = %v, want null", primary)
	}

	// --- add: invalid address is 400 ---------------------------------------
	invalid := adminEnv.do(t, http.MethodPost, base, `{"email":"not-an-email"}`, nil)
	if invalid.status != http.StatusBadRequest {
		t.Fatalf("invalid email status = %d, want 400 (body %s)", invalid.status, invalid.body)
	}
	assertErrorCode(t, decode(t, invalid.body), "E_VALIDATION")

	// --- add: first identity is trimmed/lowered and auto-promoted ----------
	firstAddress := userName + "@fde2e.com"
	first := assertStatus(t, adminEnv.do(t, http.MethodPost, base,
		fmt.Sprintf(`{"email":"  %s@FDE2E.com  "}`, userName), nil), http.StatusCreated)
	items := arrayField(t, first, "items")
	if len(items) != 1 {
		t.Fatalf("items after first add = %d, want 1 (%v)", len(items), first)
	}
	added := items[0].(map[string]any)
	addedID, _ := added["id"].(string)
	if got := added["address"]; got != firstAddress {
		t.Fatalf("address = %v, want %s", got, firstAddress)
	}
	if added["source"] != "manual" || added["isPrimary"] != true || added["active"] != true || added["status"] != "active" {
		t.Fatalf("first identity = %v, want manual+primary+active", added)
	}
	if added["verified"] != false {
		t.Fatalf("manual identity verified = %v, want false", added["verified"])
	}
	if primary := first["primaryEmail"]; primary != firstAddress {
		t.Fatalf("primaryEmail = %v, want %s", primary, firstAddress)
	}
	if n := countAuditEventsFor(t, pool, userID, "account.email.add"); n != 1 {
		t.Fatalf("account.email.add audit rows = %d, want 1", n)
	}

	// --- add: duplicate active address of this account is 409 --------------
	dup := adminEnv.do(t, http.MethodPost, base, fmt.Sprintf(`{"email":%q}`, firstAddress), nil)
	if dup.status != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409 (body %s)", dup.status, dup.body)
	}
	assertErrorCode(t, decode(t, dup.body), "E_CONFLICT")

	// --- add: an address held by another account is 409 (active + disabled) -
	otherName := "emoth" + suffix
	otherID := seedAccount(t, pool, accountSeed{Username: otherName, Password: "other email identity 123"})
	otherEmail := seedAccountEmail(t, pool, otherID, otherName+"@fde2e.com", "manual", true)
	crossAccount := adminEnv.do(t, http.MethodPost, base, fmt.Sprintf(`{"email":%q}`, otherName+"@fde2e.com"), nil)
	if crossAccount.status != http.StatusConflict {
		t.Fatalf("cross-account active status = %d, want 409 (body %s)", crossAccount.status, crossAccount.body)
	}
	assertErrorCode(t, decode(t, crossAccount.body), "E_CONFLICT")
	if _, err := pool.Exec(context.Background(),
		`UPDATE account_emails SET status='disabled', is_primary=false WHERE id=$1::uuid`, otherEmail); err != nil {
		t.Fatalf("disable seeded identity: %v", err)
	}
	crossDisabled := adminEnv.do(t, http.MethodPost, base, fmt.Sprintf(`{"email":%q}`, otherName+"@fde2e.com"), nil)
	if crossDisabled.status != http.StatusConflict {
		t.Fatalf("cross-account disabled status = %d, want 409 (body %s)", crossDisabled.status, crossDisabled.body)
	}

	// --- add: explicit primary promotion on an account that already has one --
	// Third identity: count-based assertions are all before this point.
	explicitAddress := "explicit-" + suffix + "@fde2e.com"
	explicit := assertStatus(t, adminEnv.do(t, http.MethodPost, base,
		fmt.Sprintf(`{"email":%q,"primary":true}`, explicitAddress), nil), http.StatusCreated)
	if got := explicit["primaryEmail"]; got != explicitAddress {
		t.Fatalf("explicit primary promotion result = %v", got)
	}
	if n := countActivePrimariesFor(t, pool, userID); n != 1 {
		t.Fatalf("active primaries after explicit promotion = %d, want 1", n)
	}
	if status, primary := accountEmailStatus(t, pool, addedID); status != "active" || primary {
		t.Fatalf("previous primary after explicit promotion = (%s %v), want active non-primary", status, primary)
	}
}

func TestAccountEmailsAdminMailboxOccupancy(t *testing.T) {
	// An address still owned by a mailbox/alias must not become a login
	// identity for any account (the handler precheck must name the case).
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminName := "emocc" + suffix
	adminPassword := "mailbox occupancy identity 123"
	seedAdminAccount(t, pool, adminName, adminPassword)
	adminEnv := newLoggedInEnv(t, pool, adminName, adminPassword)

	userID := seedAccount(t, pool, accountSeed{Username: "emocusr" + suffix, Password: "user occupancy 123"})
	base := "/api/admin/accounts/" + userID + "/emails"
	mailOwned := "mailowned-" + suffix + "@fde2e.com"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM mail_addresses WHERE address = $1`, mailOwned)
	})
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO mail_addresses (address, owner_kind, owner_id)
		VALUES ($1, 'mailbox', gen_random_uuid())`, mailOwned); err != nil {
		t.Fatalf("seed mail address occupancy: %v", err)
	}
	res := adminEnv.do(t, http.MethodPost, base, fmt.Sprintf(`{"email":%q}`, mailOwned), nil)
	if res.status != http.StatusConflict {
		t.Fatalf("mailbox-owned address status = %d, want 409 (body %s)", res.status, res.body)
	}
	assertErrorCode(t, decode(t, res.body), "E_CONFLICT")
	if n := countActiveAccountEmailsFor(t, pool, userID); n != 0 {
		t.Fatalf("identities after rejected add = %d, want 0", n)
	}
}

func TestAccountEmailsAdminSecondIdentity(t *testing.T) {
	// Second-identity default (non-primary), primary switch, disable rules and
	// auto-promotion live here so each test owns its fixtures.
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminName := "emtwo" + suffix
	adminPassword := "second identity 123"
	seedAdminAccount(t, pool, adminName, adminPassword)
	adminEnv := newLoggedInEnv(t, pool, adminName, adminPassword)

	userName := "emtusr" + suffix
	userID := seedAccount(t, pool, accountSeed{Username: userName, Password: "user second 123"})
	base := "/api/admin/accounts/" + userID + "/emails"
	firstAddress := userName + "@fde2e.com"

	first := assertStatus(t, adminEnv.do(t, http.MethodPost, base,
		fmt.Sprintf(`{"email":%q}`, firstAddress), nil), http.StatusCreated)
	var addedID string
	for _, raw := range arrayField(t, first, "items") {
		if row := raw.(map[string]any); row["address"] == firstAddress {
			addedID, _ = row["id"].(string)
		}
	}
	if addedID == "" {
		t.Fatalf("first identity missing: %v", first)
	}

	// --- add: a second identity is non-primary unless explicitly promoted ---
	secondAddress := "second-" + suffix + "@fde2e.com"
	second := assertStatus(t, adminEnv.do(t, http.MethodPost, base,
		fmt.Sprintf(`{"email":%q}`, secondAddress), nil), http.StatusCreated)
	if got := len(arrayField(t, second, "items")); got != 2 {
		t.Fatalf("items after second add = %d, want 2", got)
	}
	var secondID string
	for _, raw := range arrayField(t, second, "items") {
		row := raw.(map[string]any)
		if row["address"] == secondAddress {
			secondID, _ = row["id"].(string)
		}
	}
	if secondID == "" {
		t.Fatalf("second identity not present: %v", second)
	}
	if status, primary := accountEmailStatus(t, pool, secondID); status != "active" || primary {
		t.Fatalf("second identity = (%s %v), want active non-primary", status, primary)
	}

	// --- patch: primary switch keeps exactly one active primary ------------
	switched := assertStatus(t, adminEnv.do(t, http.MethodPatch, base+"/"+secondID, `{"isPrimary":true}`, nil), http.StatusOK)
	if n := countActivePrimariesFor(t, pool, userID); n != 1 {
		t.Fatalf("active primaries after switch = %d, want 1", n)
	}
	if status, primary := accountEmailStatus(t, pool, addedID); status != "active" || primary {
		t.Fatalf("old primary = (%s %v), want active non-primary", status, primary)
	}
	if status, primary := accountEmailStatus(t, pool, secondID); status != "active" || !primary {
		t.Fatalf("new primary = (%s %v), want active primary", status, primary)
	}
	if got := switched["primaryEmail"]; got != secondAddress {
		t.Fatalf("payload primaryEmail = %v, want %s", got, secondAddress)
	}
	if n := countAuditEventsFor(t, pool, userID, "account.email.primary"); n != 1 {
		t.Fatalf("account.email.primary audit rows = %d, want 1", n)
	}

	// --- patch: disabling the non-primary identity --------------------------
	if res := adminEnv.do(t, http.MethodPatch, base+"/"+addedID, `{"active":false}`, nil); res.status != http.StatusOK {
		t.Fatalf("disable non-primary status = %d, want 200 (body %s)", res.status, res.body)
	}
	if n := countAuditEventsFor(t, pool, userID, "account.email.disable"); n != 1 {
		t.Fatalf("account.email.disable audit rows = %d, want 1", n)
	}
	if n := countActiveAccountEmailsFor(t, pool, userID); n != 1 {
		t.Fatalf("active identities after disable = %d, want 1", n)
	}

	// --- patch: the last active identity cannot be disabled -----------------
	last := adminEnv.do(t, http.MethodPatch, base+"/"+secondID, `{"active":false}`, nil)
	if last.status != http.StatusConflict {
		t.Fatalf("disable last active status = %d, want 409 (body %s)", last.status, last.body)
	}
	assertErrorCode(t, decode(t, last.body), "E_CONFLICT")
	if n := countActiveAccountEmailsFor(t, pool, userID); n != 1 {
		t.Fatalf("active identities after rejected disable = %d, want 1", n)
	}

	// --- patch: 404 / 422 shapes -------------------------------------------
	if res := adminEnv.do(t, http.MethodPatch, base+"/019b0bad-0000-7000-8000-000000000000", `{"active":false}`, nil); res.status != http.StatusNotFound {
		t.Fatalf("unknown email id status = %d, want 404 (body %s)", res.status, res.body)
	}
	if res := adminEnv.do(t, http.MethodPatch, base+"/not-a-uuid", `{"active":false}`, nil); res.status != http.StatusNotFound {
		t.Fatalf("malformed email id status = %d, want 404", res.status)
	}
	if res := adminEnv.do(t, http.MethodPatch, base+"/"+addedID, `{}`, nil); res.status != http.StatusUnprocessableEntity {
		t.Fatalf("empty patch status = %d, want 422 (body %s)", res.status, res.body)
	}
	if res := adminEnv.do(t, http.MethodPatch, base+"/"+addedID, `{"isPrimary":false}`, nil); res.status != http.StatusUnprocessableEntity {
		t.Fatalf("isPrimary=false status = %d, want 422 (body %s)", res.status, res.body)
	}

	// --- patch: re-enable, then disabling the primary auto-promotes ---------
	reenabled := assertStatus(t, adminEnv.do(t, http.MethodPatch, base+"/"+addedID, `{"active":true}`, nil), http.StatusOK)
	if got := itemByID(t, reenabled, addedID)["active"]; got != true {
		t.Fatalf("re-enabled identity active = %v, want true", got)
	}
	if n := countAuditEventsFor(t, pool, userID, "account.email.enable"); n != 1 {
		t.Fatalf("account.email.enable audit rows = %d, want 1", n)
	}
	if n := countActiveAccountEmailsFor(t, pool, userID); n != 2 {
		t.Fatalf("active identities after re-enable = %d, want 2", n)
	}

	autoPromote := assertStatus(t, adminEnv.do(t, http.MethodPatch, base+"/"+secondID, `{"active":false}`, nil), http.StatusOK)
	if got := autoPromote["primaryEmail"]; got != firstAddress {
		t.Fatalf("primaryEmail after disabling primary = %v, want %s", got, firstAddress)
	}
	if status, primary := accountEmailStatus(t, pool, addedID); status != "active" || !primary {
		t.Fatalf("auto-promoted identity = (%s %v), want active primary", status, primary)
	}
	if n := countActivePrimariesFor(t, pool, userID); n != 1 {
		t.Fatalf("active primaries after auto-promote = %d, want 1", n)
	}

	// --- patch: a disabled identity cannot be promoted ----------------------
	if res := adminEnv.do(t, http.MethodPatch, base+"/"+secondID, `{"isPrimary":true}`, nil); res.status != http.StatusConflict {
		t.Fatalf("promote disabled status = %d, want 409 (body %s)", res.status, res.body)
	}

	// --- patch: re-enable and promote in one request -----------------------
	combined := assertStatus(t, adminEnv.do(t, http.MethodPatch, base+"/"+secondID,
		`{"active":true,"isPrimary":true}`, nil), http.StatusOK)
	if got := combined["primaryEmail"]; got != secondAddress {
		t.Fatalf("combined re-enable+promote primaryEmail = %v, want %s", got, secondAddress)
	}
	if status, primary := accountEmailStatus(t, pool, secondID); status != "active" || !primary {
		t.Fatalf("combined result = (%s %v), want active primary", status, primary)
	}
	if n := countActivePrimariesFor(t, pool, userID); n != 1 {
		t.Fatalf("active primaries after combined update = %d, want 1", n)
	}
	// Combining a disable with a promote is rejected before any write.
	if res := adminEnv.do(t, http.MethodPatch, base+"/"+secondID, `{"active":false,"isPrimary":true}`, nil); res.status != http.StatusConflict {
		t.Fatalf("disable+promote status = %d, want 409 (body %s)", res.status, res.body)
	}
	if n := countActiveAccountEmailsFor(t, pool, userID); n != 2 {
		t.Fatalf("active identities after rejected combined update = %d, want 2", n)
	}
}

// TestAccountEmailsAdminConcurrentFirstAdd proves two simultaneous "first
// identity" adds serialise through LockAccountEmailMutations: exactly one row
// ends up primary and both requests succeed (no 23505 leak from the partial
// unique index).
func TestAccountEmailsAdminConcurrentFirstAdd(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	adminName := "emcon" + suffix
	adminPassword := "concurrent email identity 123"
	seedAdminAccount(t, pool, adminName, adminPassword)

	// Admin sessions are per-request, so each goroutine gets its own env/jar.
	envs := make([]*testEnv, 2)
	for i := range envs {
		envs[i] = newLoggedInEnv(t, pool, adminName, adminPassword)
	}

	userID := seedAccount(t, pool, accountSeed{Username: "emusr" + suffix, Password: "user concurrent 123"})
	base := "/api/admin/accounts/" + userID + "/emails"
	addresses := []string{"conc-a-" + suffix + "@fde2e.com", "conc-b-" + suffix + "@fde2e.com"}

	type outcome struct {
		status int
		body   string
	}
	results := make(chan outcome, len(addresses))
	start := make(chan struct{})
	for i, address := range addresses {
		go func(env *testEnv, address string) {
			<-start
			res := env.do(t, http.MethodPost, base, fmt.Sprintf(`{"email":%q}`, address), nil)
			results <- outcome{status: res.status, body: string(res.body)}
		}(envs[i], address)
	}
	close(start)
	for range addresses {
		res := <-results
		if res.status != http.StatusCreated {
			t.Fatalf("concurrent first add status = %d, want 201 (body %s)", res.status, res.body)
		}
	}

	if n := countActiveAccountEmailsFor(t, pool, userID); n != 2 {
		t.Fatalf("active identities after concurrent adds = %d, want 2", n)
	}
	if n := countActivePrimariesFor(t, pool, userID); n != 1 {
		t.Fatalf("active primaries after concurrent adds = %d, want 1", n)
	}
	if n := countAuditEventsFor(t, pool, userID, "account.email.add"); n != 2 {
		t.Fatalf("account.email.add audit rows = %d, want 2", n)
	}
}
