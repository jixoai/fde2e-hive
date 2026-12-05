package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// fakeMailEngine is the data-plane stub for the control-plane API tests.
type fakeMailEngine struct {
	mu        sync.Mutex
	accounts  map[string]string
	passwords map[string]string
	aliases   map[string][]string
	disabled  map[string]bool
	created   int
	deleted   int
	// failPassword makes SetAccountPassword fail (sync must not block login).
	failPassword bool
}

func newFakeMailEngine() *fakeMailEngine {
	return &fakeMailEngine{
		accounts:  map[string]string{},
		passwords: map[string]string{},
		aliases:   map[string][]string{},
		disabled:  map[string]bool{},
	}
}

func (f *fakeMailEngine) EnsureDomain(context.Context, string) (string, error) {
	return "domain-1", nil
}

func (f *fakeMailEngine) CreateAccount(_ context.Context, _, localPart, password string, _ int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.accounts[localPart]; ok {
		return id, nil
	}
	id := "acct-" + localPart
	f.accounts[localPart] = id
	f.passwords[id] = password
	f.created++
	return id, nil
}

func (f *fakeMailEngine) UpdateAccount(context.Context, string, int64) error { return nil }

func (f *fakeMailEngine) FindAccountID(_ context.Context, _, localPart string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.accounts[localPart]; ok {
		return id, nil
	}
	return "", mail.ErrNotFound
}

func (f *fakeMailEngine) SetAccountPassword(_ context.Context, accountID, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failPassword {
		return errors.New("fake engine password update failure")
	}
	f.passwords[accountID] = password
	return nil
}

func (f *fakeMailEngine) setFailPassword(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failPassword = fail
}

func (f *fakeMailEngine) passwordOf(accountID string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.passwords[accountID]
}

func (f *fakeMailEngine) SetAccountDisabled(_ context.Context, accountID string, disabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disabled[accountID] = disabled
	return nil
}

func (f *fakeMailEngine) SetAccountAliases(_ context.Context, accountID, _ string, aliases []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aliases[accountID] = append([]string(nil), aliases...)
	return nil
}

func (f *fakeMailEngine) GetAccountUsage(context.Context, string) (int64, error) { return 0, nil }

func (f *fakeMailEngine) DeleteAccount(_ context.Context, accountID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted++
	delete(f.passwords, accountID)
	return nil
}

func (f *fakeMailEngine) Health(context.Context) error { return nil }

func TestMailControlPlane(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeMailEngine()
	svc := mail.New(pool, mail.Config{
		Enabled:           true,
		EngineURL:         "http://fake",
		AdminUser:         "admin@fde2e.com",
		AdminPassword:     "fake-secret",
		Domain:            "fde2e.com",
		Hostname:          "mail.fde2e.com",
		AutoProvision:     true,
		DefaultQuotaBytes: 512 << 20,
		MaxQuotaBytes:     2 << 30,
		WebmailURL:        "https://mail.fde2e.com",
	}, engine, nil)

	adminEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	userEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	anonEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	ctx := context.Background()
	suffix := randomSuffix(t)
	adminName := "mailadm" + suffix
	userName := "mailusr" + suffix

	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: "admin password 123"})
	if _, err := pool.Exec(ctx, `UPDATE accounts SET role='admin' WHERE id=$1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	userID := seedAccount(t, pool, accountSeed{Username: userName, Password: "user password 123"})
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM mail_addresses WHERE owner_id NOT IN (SELECT id FROM mailboxes)`)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM mail_addresses WHERE owner_id IN (SELECT id FROM mailboxes WHERE owner_account_id=$1::uuid)`, userID)
	})

	// Anonymous gates.
	if res := anonEnv.do(t, http.MethodGet, "/api/admin/mailboxes", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous admin list status = %d, want 401 (body %s)", res.status, res.body)
	}
	if res := anonEnv.do(t, http.MethodGet, "/api/mail/me", "", nil); res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous self mail status = %d, want 401 (body %s)", res.status, res.body)
	}

	loginOK(t, adminEnv, adminName, "admin password 123")

	body := fmt.Sprintf(`{"ownerType":"account","ownerAccountId":%q,"displayName":"Test Mailbox"}`, userID)
	res := adminEnv.do(t, http.MethodPost, "/api/admin/mailboxes", body, nil)
	if res.status != http.StatusCreated {
		t.Fatalf("create mailbox status = %d, body %s", res.status, res.body)
	}
	created := decode(t, res.body)
	mailbox := created["mailbox"].(map[string]any)
	mailboxID, _ := mailbox["id"].(string)
	address, _ := mailbox["address"].(string)
	localPart, _ := mailbox["localPart"].(string)
	if mailboxID == "" || address == "" {
		t.Fatalf("create mailbox response missing id/address: %s", res.body)
	}

	// Alias created while the mailbox is still pending must survive provisioning.
	res = adminEnv.do(t, http.MethodPost, "/api/admin/mail-aliases",
		fmt.Sprintf(`{"mailboxId":%q,"address":%q}`, mailboxID, "early"+suffix), nil)
	if res.status != http.StatusOK {
		t.Fatalf("create pending-time alias status = %d, body %s", res.status, res.body)
	}

	// Provision through the reconciler.
	svc.ReconcileOnce(context.Background())

	providerID := "acct-" + localPart
	engine.mu.Lock()
	earlySynced := false
	for _, alias := range engine.aliases[providerID] {
		if alias == "early"+suffix {
			earlySynced = true
		}
	}
	engine.mu.Unlock()
	if !earlySynced {
		t.Fatalf("pending-time alias was not synced to the engine: %v", engine.aliases[providerID])
	}

	res = adminEnv.do(t, http.MethodGet, "/api/admin/mailboxes?q="+userName, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("list mailboxes status = %d, body %s", res.status, res.body)
	}
	list := decode(t, res.body)
	items, _ := list["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("mailbox not listed after reconcile: %s", res.body)
	}
	got := items[0].(map[string]any)
	if got["status"] != "active" {
		t.Fatalf("mailbox status = %v, want active (%s)", got["status"], res.body)
	}

	// Admin password reset: one-time secret + no-store.
	res = adminEnv.do(t, http.MethodPost, "/api/admin/mailboxes/"+mailboxID+"/reset-password", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("reset password status = %d, body %s", res.status, res.body)
	}
	if res.header.Get("Cache-Control") != "no-store" {
		t.Errorf("reset password Cache-Control = %q, want no-store", res.header.Get("Cache-Control"))
	}
	reset := decode(t, res.body)
	if pw, _ := reset["password"].(string); pw == "" {
		t.Fatalf("reset password response has empty password: %s", res.body)
	}

	// Self view and self reset.
	loginOK(t, userEnv, userName, "user password 123")
	if res := userEnv.do(t, http.MethodGet, "/api/admin/mailboxes", "", nil); res.status != http.StatusForbidden {
		t.Fatalf("non-admin list status = %d, want 403 (body %s)", res.status, res.body)
	}
	res = userEnv.do(t, http.MethodGet, "/api/mail/me", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("self mail status = %d, body %s", res.status, res.body)
	}
	self := decode(t, res.body)
	if self["address"] != address {
		t.Fatalf("self address = %v, want %s", self["address"], address)
	}
	if client, ok := self["client"].(map[string]any); !ok || client["imapHost"] != "mail.fde2e.com" {
		t.Fatalf("self client settings missing/wrong: %s", res.body)
	}

	res = userEnv.do(t, http.MethodPost, "/api/mail/me/password", `{"currentPassword":"wrong password 1"}`, nil)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("wrong current password status = %d, want 401 (body %s)", res.status, res.body)
	}
	res = userEnv.do(t, http.MethodPost, "/api/mail/me/password", `{"currentPassword":"user password 123"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("self reset status = %d, body %s", res.status, res.body)
	}

	// Five wrong current-password attempts lock the self reset for the window.
	for i := 0; i < 5; i++ {
		res = userEnv.do(t, http.MethodPost, "/api/mail/me/password", `{"currentPassword":"wrong password"}`, nil)
		if res.status != http.StatusUnauthorized {
			t.Fatalf("wrong attempt %d status = %d, want 401 (body %s)", i+1, res.status, res.body)
		}
	}
	res = userEnv.do(t, http.MethodPost, "/api/mail/me/password", `{"currentPassword":"user password 123"}`, nil)
	if res.status != http.StatusTooManyRequests {
		t.Fatalf("rate-limited reset status = %d, want 429 (body %s)", res.status, res.body)
	}

	// Alias create + sync (local part and full-address forms).
	res = adminEnv.do(t, http.MethodPost, "/api/admin/mail-aliases",
		fmt.Sprintf(`{"mailboxId":%q,"address":%q}`, mailboxID, "hello"+suffix), nil)
	if res.status != http.StatusOK {
		t.Fatalf("create alias status = %d, body %s", res.status, res.body)
	}
	res = adminEnv.do(t, http.MethodPost, "/api/admin/mail-aliases",
		fmt.Sprintf(`{"mailboxId":%q,"address":%q}`, mailboxID, "alias"+suffix+"@fde2e.com"), nil)
	if res.status != http.StatusOK {
		t.Fatalf("create full-address alias status = %d, body %s", res.status, res.body)
	}
	svc.ReconcileOnce(context.Background())
	res = adminEnv.do(t, http.MethodGet, "/api/admin/mail-aliases?mailboxId="+mailboxID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("list aliases status = %d, body %s", res.status, res.body)
	}
	aliases := decode(t, res.body)
	if aliases["total"].(float64) != 3 {
		t.Fatalf("alias total = %v, want 3 (%s)", aliases["total"], res.body)
	}

	// Ban/unban scan: suspended_by_ban only; admin manual suspension is not
	// auto-resumed (the admin update path sets the flag false).
	if _, err := pool.Exec(ctx, `UPDATE accounts SET status='banned' WHERE id=$1::uuid`, userID); err != nil {
		t.Fatalf("ban target: %v", err)
	}
	svc.ReconcileOnce(context.Background())
	res = adminEnv.do(t, http.MethodGet, "/api/admin/mailboxes/"+mailboxID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("get banned mailbox status = %d, body %s", res.status, res.body)
	}
	var bannedDetail map[string]any
	if err := json.Unmarshal(res.body, &bannedDetail); err != nil {
		t.Fatalf("decode banned detail: %v", err)
	}
	if bannedDetail["status"] != "suspended" {
		t.Fatalf("banned mailbox status = %v, want suspended", bannedDetail["status"])
	}
	engine.mu.Lock()
	bannedDisabled := engine.disabled[providerID]
	engine.mu.Unlock()
	if !bannedDisabled {
		t.Fatalf("banned mailbox engine account was not disabled")
	}
	if _, err := pool.Exec(ctx, `UPDATE accounts SET status='active' WHERE id=$1::uuid`, userID); err != nil {
		t.Fatalf("unban target: %v", err)
	}
	svc.ReconcileOnce(context.Background())
	res = adminEnv.do(t, http.MethodGet, "/api/admin/mailboxes/"+mailboxID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("get unbanned mailbox status = %d, body %s", res.status, res.body)
	}
	var activeDetail map[string]any
	if err := json.Unmarshal(res.body, &activeDetail); err != nil {
		t.Fatalf("decode active detail: %v", err)
	}
	if activeDetail["status"] != "active" {
		t.Fatalf("unbanned mailbox status = %v, want active", activeDetail["status"])
	}
	engine.mu.Lock()
	unbanDisabled := engine.disabled[providerID]
	engine.mu.Unlock()
	if unbanDisabled {
		t.Fatalf("unbanned mailbox engine account is still disabled")
	}

	// Delete requires the exact address.
	res = adminEnv.do(t, http.MethodDelete, "/api/admin/mailboxes/"+mailboxID, `{"confirmAddress":"wrong@fde2e.com"}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("delete wrong confirm status = %d, want 400 (body %s)", res.status, res.body)
	}
	res = adminEnv.do(t, http.MethodDelete, "/api/admin/mailboxes/"+mailboxID,
		fmt.Sprintf(`{"confirmAddress":%q}`, address), nil)
	if res.status != http.StatusOK {
		t.Fatalf("delete status = %d, body %s", res.status, res.body)
	}
	svc.ReconcileOnce(context.Background())
	res = adminEnv.do(t, http.MethodGet, "/api/admin/mailboxes/"+mailboxID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("get deleted mailbox status = %d, body %s", res.status, res.body)
	}
	var detail map[string]any
	if err := json.Unmarshal(res.body, &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail["status"] != "deleted" {
		t.Fatalf("deleted mailbox status = %v", detail["status"])
	}
	if !strings.Contains(string(res.body), address) {
		t.Fatalf("deleted detail lost address: %s", res.body)
	}

	// Failed outbox rows can be requeued from the admin surface.
	if _, err := pool.Exec(ctx, `
		INSERT INTO mail_jobs (action, mailbox_id, status, attempts, last_error)
		VALUES ('delete', $1::uuid, 'failed', 8, 'simulated failure')`, mailboxID); err != nil {
		t.Fatalf("seed failed job: %v", err)
	}
	res = adminEnv.do(t, http.MethodPost, "/api/admin/mail/jobs/retry", `{}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("retry failed jobs status = %d, body %s", res.status, res.body)
	}
	retried := decode(t, res.body)
	if retried["retried"].(float64) < 1 {
		t.Fatalf("retry failed jobs returned %v, want >= 1 (%s)", retried["retried"], res.body)
	}
	svc.ReconcileOnce(context.Background())

	// A deleted mailbox must not be recreated by the auto-provision scan.
	var liveMailboxes int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM mailboxes
		WHERE owner_account_id=$1::uuid AND status <> 'deleted'`, userID).Scan(&liveMailboxes); err != nil {
		t.Fatalf("count live mailboxes: %v", err)
	}
	if liveMailboxes != 0 {
		t.Fatalf("deleted mailbox was recreated by scan: %d live rows", liveMailboxes)
	}
}

// TestMailboxLinksAccountEmailIdentity pins the account_emails linkage: an
// account mailbox becomes the primary login email, deleting the mailbox keeps
// the identity (mailbox lifecycle is independent), and another account cannot
// claim an address that is already a Hive email identity.
func TestMailboxLinksAccountEmailIdentity(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeMailEngine()
	svc := mail.New(pool, mail.Config{
		Enabled:           true,
		EngineURL:         "http://fake",
		AdminPassword:     "fake-secret",
		Domain:            "fde2e.com",
		AutoProvision:     false,
		DefaultQuotaBytes: 512 << 20,
		MaxQuotaBytes:     2 << 30,
	}, engine, nil)
	ctx := context.Background()
	suffix := randomSuffix(t)

	ownerID := seedAccount(t, pool, accountSeed{Username: "link" + suffix, Password: "mailbox link password 123"})
	actor := mail.Actor{AccountID: &ownerID, Name: "link" + suffix}
	mailbox, err := svc.CreateMailbox(ctx, mail.CreateMailboxParams{
		OwnerType:      "account",
		OwnerAccountID: &ownerID,
		CreatedBy:      &ownerID,
		Actor:          actor,
	})
	if err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	var address, source string
	var primary bool
	var verifiedAt *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT address, source, is_primary, verified_at
		FROM account_emails WHERE account_id = $1::uuid AND status = 'active'`, ownerID,
	).Scan(&address, &source, &primary, &verifiedAt); err != nil {
		t.Fatalf("load linked identity: %v", err)
	}
	if address != mailbox.Address || source != "mailbox" || !primary {
		t.Errorf("linked identity = {%s %s %v}, want {%s mailbox true}", address, source, primary, mailbox.Address)
	}
	if verifiedAt == nil {
		t.Error("mailbox identity is not verified")
	}

	if err := svc.DeleteMailbox(ctx, mailbox.ID, actor); err != nil {
		t.Fatalf("delete mailbox: %v", err)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM account_emails WHERE account_id = $1::uuid AND status = 'active'`, ownerID); n != 1 {
		t.Errorf("identity rows after mailbox delete = %d, want 1 (login identity survives)", n)
	}

	// A second account cannot create a mailbox on an address already owned as
	// another account's email identity.
	otherID := seedAccount(t, pool, accountSeed{Username: "othr" + suffix, Password: "other mailbox password 123"})
	if _, err := svc.CreateMailbox(ctx, mail.CreateMailboxParams{
		OwnerType:      "account",
		OwnerAccountID: &otherID,
		LocalPart:      mailbox.LocalPart,
		CreatedBy:      &otherID,
		Actor:          mail.Actor{AccountID: &otherID, Name: "othr" + suffix},
	}); err == nil {
		t.Fatal("cross-account email identity conflict was not rejected")
	} else if !errors.Is(err, mail.ErrAddressConflict) {
		t.Fatalf("cross-account conflict error = %v, want ErrAddressConflict", err)
	}
}

// newMailTestService builds an enabled mail control plane with the fake
// engine used by the password-follow tests.
func newMailTestService(pool *pgxpool.Pool) (*mail.Service, *fakeMailEngine) {
	engine := newFakeMailEngine()
	svc := mail.New(pool, mail.Config{
		Enabled:           true,
		EngineURL:         "http://fake",
		AdminPassword:     "fake-secret",
		Domain:            "fde2e.com",
		AutoProvision:     false,
		DefaultQuotaBytes: 512 << 20,
		MaxQuotaBytes:     2 << 30,
	}, engine, nil)
	return svc, engine
}

// seedActiveMailbox creates a mailbox and flips it to active with a provider
// id so the fake engine can accept password updates immediately.
func seedActiveMailbox(t *testing.T, pool *pgxpool.Pool, svc *mail.Service, accountID, providerID string) *mail.Mailbox {
	t.Helper()
	actor := mail.Actor{AccountID: &accountID, Name: "mail-test"}
	mailbox, err := svc.CreateMailbox(context.Background(), mail.CreateMailboxParams{
		OwnerType:      "account",
		OwnerAccountID: &accountID,
		CreatedBy:      &accountID,
		Actor:          actor,
	})
	if err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `
		UPDATE mailboxes SET status='active', provider_account_id=$2, updated_at=now()
		WHERE id=$1::uuid`, mailbox.ID, providerID); err != nil {
		t.Fatalf("activate mailbox: %v", err)
	}
	return mailbox
}

func TestAdminResetInitialPasswordSyncsFollowMailbox(t *testing.T) {
	pool := requireDatabase(t)
	svc, engine := newMailTestService(pool)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	suffix := randomSuffix(t)
	adminName := "mra" + suffix
	seedAdminAccount(t, pool, adminName, "admin mail sync password 123")
	loginOK(t, env, adminName, "admin mail sync password 123")

	targetName := "mrt" + suffix
	oldPassword := "old follow password 123"
	targetID := seedAccount(t, pool, accountSeed{Username: targetName, Password: oldPassword})
	providerID := "provider-" + suffix
	seedActiveMailbox(t, pool, svc, targetID, providerID)
	if err := engine.SetAccountPassword(context.Background(), providerID, oldPassword); err != nil {
		t.Fatalf("prime engine password: %v", err)
	}

	res := env.do(t, http.MethodPost, "/api/admin/accounts/"+targetID+"/reset-initial-password", "", nil)
	body := assertStatus(t, res, http.StatusOK)
	newPassword := stringField(t, body, "initialPassword")
	if newPassword == "" || newPassword == oldPassword {
		t.Fatalf("unexpected reset password")
	}
	// The old Hive password must not remain valid for Webmail/IMAP.
	waitForEnginePassword(t, engine, providerID, newPassword)
}

func waitForEnginePassword(t *testing.T, engine *fakeMailEngine, providerID, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if engine.passwordOf(providerID) == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("engine password = %q, want %q", engine.passwordOf(providerID), want)
}

func waitForAuditEvent(t *testing.T, pool *pgxpool.Pool, eventType string, accountID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := pool.QueryRow(context.Background(), `
			SELECT count(*) FROM audit_events
			WHERE event_type=$1 AND account_id=$2::uuid`, eventType, accountID).Scan(&n); err != nil {
			t.Fatalf("count %s audit: %v", eventType, err)
		}
		if n > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("missing %s audit for account %s", eventType, accountID)
}

func TestMailPasswordFollowsHiveOnLogin(t *testing.T) {
	pool := requireDatabase(t)
	svc, engine := newMailTestService(pool)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	suffix := randomSuffix(t)
	username := "flw" + suffix
	password := "follow hive login 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	providerID := "acct-" + suffix
	seedActiveMailbox(t, pool, svc, accountID, providerID)

	res := env.login(t, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("login status = %d (body %s)", res.status, res.body)
	}
	waitForEnginePassword(t, engine, providerID, password)
	var passwordSet bool
	if err := pool.QueryRow(context.Background(), `
		SELECT password_set_at IS NOT NULL FROM mailboxes WHERE owner_account_id=$1::uuid`, accountID).Scan(&passwordSet); err != nil {
		t.Fatalf("load password_set_at: %v", err)
	}
	if !passwordSet {
		t.Error("password_set_at was not updated after the Hive login sync")
	}
	waitForAuditEvent(t, pool, "mail.password.sync", accountID)
}

func TestMailPasswordSyncFailureDoesNotBlockLogin(t *testing.T) {
	pool := requireDatabase(t)
	svc, engine := newMailTestService(pool)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	suffix := randomSuffix(t)
	username := "flwf" + suffix
	password := "follow hive failure 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	providerID := "acct-" + suffix
	seedActiveMailbox(t, pool, svc, accountID, providerID)
	engine.setFailPassword(true)

	res := env.login(t, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("login status = %d, want 200 despite sync failure (body %s)", res.status, res.body)
	}
	waitForAuditEvent(t, pool, "mail.password.sync.fail", accountID)
	if got := engine.passwordOf(providerID); got == password {
		t.Error("failed engine update somehow stored the Hive password")
	}
}

func TestHivePasswordChangeSyncsMailbox(t *testing.T) {
	pool := requireDatabase(t)
	svc, engine := newMailTestService(pool)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	suffix := randomSuffix(t)
	username := "flwc" + suffix
	oldPassword := "follow hive change old 123"
	newPassword := "follow hive change new 456"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: oldPassword})
	providerID := "acct-" + suffix
	seedActiveMailbox(t, pool, svc, accountID, providerID)

	loginOK(t, env, username, oldPassword)
	waitForEnginePassword(t, engine, providerID, oldPassword)

	res := env.do(t, http.MethodPost, "/api/auth/password",
		mustJSON(t, map[string]any{"oldPassword": oldPassword, "newPassword": newPassword}), nil)
	assertStatus(t, res, http.StatusOK)
	waitForEnginePassword(t, engine, providerID, newPassword)
}

func TestMailPasswordModes(t *testing.T) {
	pool := requireDatabase(t)
	svc, engine := newMailTestService(pool)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	suffix := randomSuffix(t)
	username := "modes" + suffix
	hivePassword := "mail modes hive 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: hivePassword})
	providerID := "acct-" + suffix
	mailbox := seedActiveMailbox(t, pool, svc, accountID, providerID)
	loginOK(t, env, username, hivePassword)
	waitForEnginePassword(t, engine, providerID, hivePassword)

	resetPath := "/api/mail/me/password"
	// manual: mismatch and policy failures are 400 and do not touch the engine.
	mismatch := env.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{
		"currentPassword": hivePassword, "mode": "manual",
		"newPassword": "manual password 123", "confirmPassword": "manual password 124",
	}), nil)
	assertErrorCode(t, assertStatus(t, mismatch, http.StatusBadRequest), "E_VALIDATION")
	short := env.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{
		"currentPassword": hivePassword, "mode": "manual",
		"newPassword": "short", "confirmPassword": "short",
	}), nil)
	assertErrorCode(t, assertStatus(t, short, http.StatusBadRequest), "E_VALIDATION")

	manualPassword := "manual mailbox password 123"
	manual := env.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{
		"currentPassword": hivePassword, "mode": "manual",
		"newPassword": manualPassword, "confirmPassword": manualPassword,
	}), nil)
	assertStatus(t, manual, http.StatusOK)
	if _, present := decode(t, manual.body)["password"]; present {
		t.Error("manual mode returned a one-time password")
	}
	if decode(t, manual.body)["passwordFollowsHive"] != false {
		t.Error("manual mode must clear passwordFollowsHive")
	}
	waitForEnginePassword(t, engine, providerID, manualPassword)
	var follows bool
	if err := pool.QueryRow(context.Background(),
		`SELECT password_follows_hive FROM mailboxes WHERE id=$1::uuid`, mailbox.ID).Scan(&follows); err != nil {
		t.Fatalf("load follow flag: %v", err)
	}
	if follows {
		t.Error("manual mode kept password_follows_hive=true")
	}

	// A later Hive password change must not overwrite the independent mailbox.
	changedHive := "mail modes hive changed 456"
	assertStatus(t, env.do(t, http.MethodPost, "/api/auth/password", mustJSON(t, map[string]any{
		"oldPassword": hivePassword, "newPassword": changedHive,
	}), nil), http.StatusOK)
	time.Sleep(300 * time.Millisecond)
	if got := engine.passwordOf(providerID); got != manualPassword {
		t.Errorf("independent mailbox password was overwritten: %q", got)
	}

	// follow_hive restores synchronization using the current Hive password.
	follow := env.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{
		"currentPassword": changedHive, "mode": "follow_hive",
	}), nil)
	assertStatus(t, follow, http.StatusOK)
	if _, present := decode(t, follow.body)["password"]; present {
		t.Error("follow_hive mode returned a one-time password")
	}
	if decode(t, follow.body)["passwordFollowsHive"] != true {
		t.Error("follow_hive mode did not set passwordFollowsHive")
	}
	waitForEnginePassword(t, engine, providerID, changedHive)

	// random returns the one-time secret and clears the follow flag.
	random := env.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{
		"currentPassword": changedHive, "mode": "random",
	}), nil)
	assertStatus(t, random, http.StatusOK)
	randomPassword, _ := decode(t, random.body)["password"].(string)
	if randomPassword == "" {
		t.Fatal("random mode did not return a password")
	}
	if decode(t, random.body)["passwordFollowsHive"] != false {
		t.Error("random mode did not clear passwordFollowsHive")
	}
	waitForEnginePassword(t, engine, providerID, randomPassword)
}

func TestAdminMailboxPasswordModes(t *testing.T) {
	pool := requireDatabase(t)
	svc, engine := newMailTestService(pool)
	adminEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	suffix := randomSuffix(t)
	adminName := "madmin" + suffix
	adminPassword := "mail admin password 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: adminPassword})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role='admin' WHERE id=$1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	userID := seedAccount(t, pool, accountSeed{Username: "muser" + suffix, Password: "mail user password 123"})
	providerID := "acct-" + suffix
	mailbox := seedActiveMailbox(t, pool, svc, userID, providerID)
	loginOK(t, adminEnv, adminName, adminPassword)

	resetPath := "/api/admin/mailboxes/" + mailbox.ID + "/reset-password"
	manualPassword := "admin manual mailbox 123"
	manual := adminEnv.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{
		"mode": "manual", "newPassword": manualPassword, "confirmPassword": manualPassword,
	}), nil)
	assertStatus(t, manual, http.StatusOK)
	if _, present := decode(t, manual.body)["password"]; present {
		t.Error("admin manual mode returned a one-time password")
	}
	waitForEnginePassword(t, engine, providerID, manualPassword)

	mismatch := adminEnv.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{
		"mode": "manual", "newPassword": "admin manual mailbox 123", "confirmPassword": "different",
	}), nil)
	assertErrorCode(t, assertStatus(t, mismatch, http.StatusBadRequest), "E_VALIDATION")

	random := adminEnv.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{"mode": "random"}), nil)
	assertStatus(t, random, http.StatusOK)
	randomPassword, _ := decode(t, random.body)["password"].(string)
	if randomPassword == "" {
		t.Fatal("admin random mode did not return a password")
	}
	waitForEnginePassword(t, engine, providerID, randomPassword)

	follow := adminEnv.do(t, http.MethodPost, resetPath, mustJSON(t, map[string]any{"mode": "follow_hive"}), nil)
	if follow.status != http.StatusBadRequest {
		t.Fatalf("admin follow_hive status = %d, want 400 (body %s)", follow.status, follow.body)
	}

	// No mode keeps the legacy random behavior. An empty body (pre-change
	// clients) must also be accepted, not just an empty JSON object.
	legacy := adminEnv.do(t, http.MethodPost, resetPath, `{}`, nil)
	assertStatus(t, legacy, http.StatusOK)
	if legacyPassword, _ := decode(t, legacy.body)["password"].(string); legacyPassword == "" {
		t.Error("missing mode did not fall back to random")
	}
	noBody := adminEnv.do(t, http.MethodPost, resetPath, "", nil)
	assertStatus(t, noBody, http.StatusOK)
}

func TestAdminMailTokenScopes(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newMailTestService(pool)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	suffix := randomSuffix(t)
	adminID := seedAccount(t, pool, accountSeed{Username: "mscope" + suffix, Password: "mail scope password 123"})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role='admin' WHERE id=$1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	targetID := seedAccount(t, pool, accountSeed{Username: "mscopeuser" + suffix, Password: "mail scope user 123"})

	readToken := "hive_pat_mailread_" + suffix
	adminToken := "hive_pat_mailadmin_" + suffix
	writeOnlyToken := "hive_pat_mailwrite_" + suffix
	seedPAT(t, pool, adminID, readToken, "{mail:read}")
	seedPAT(t, pool, adminID, adminToken, "{mail:read,mail:admin}")
	seedPAT(t, pool, adminID, writeOnlyToken, "{mail:admin}")

	res := env.doToken(t, http.MethodGet, "/api/admin/mailboxes", "", readToken)
	if res.status != http.StatusOK {
		t.Fatalf("mail:read list status = %d, body %s", res.status, res.body)
	}
	createBody := fmt.Sprintf(`{"ownerType":"account","ownerAccountId":%q,"displayName":"Scope Mailbox"}`, targetID)
	res = env.doToken(t, http.MethodPost, "/api/admin/mailboxes", createBody, readToken)
	if res.status != http.StatusForbidden {
		t.Fatalf("mail:read create status = %d, want 403 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_FORBIDDEN" {
		t.Errorf("mail:read create code = %v, want E_FORBIDDEN", code)
	}
	res = env.doToken(t, http.MethodGet, "/api/admin/mailboxes", "", adminToken)
	if res.status != http.StatusOK {
		t.Fatalf("mail:admin list status = %d (read grant included)", res.status)
	}
	res = env.doToken(t, http.MethodPost, "/api/admin/mailboxes", createBody, adminToken)
	if res.status != http.StatusCreated {
		t.Fatalf("mail:admin create status = %d, body %s", res.status, res.body)
	}
	res = env.doToken(t, http.MethodGet, "/api/admin/mailboxes", "", writeOnlyToken)
	if res.status != http.StatusForbidden {
		t.Fatalf("mail:admin-only list status = %d, want 403 (body %s)", res.status, res.body)
	}

	// The new self-service mail scopes must never widen the admin console:
	// an admin account holding mail:write/mail:send still cannot create a
	// mailbox (that needs mail:admin), and a non-admin account cannot reach the
	// admin surface even with mail:admin.
	selfServiceToken := "hive_pat_mailself_" + suffix
	seedPAT(t, pool, adminID, selfServiceToken, "{mail:read,mail:write,mail:send}")
	res = env.doToken(t, http.MethodGet, "/api/admin/mailboxes", "", selfServiceToken)
	if res.status != http.StatusOK {
		t.Fatalf("mail:read admin list status = %d (body %s)", res.status, res.body)
	}
	res = env.doToken(t, http.MethodPost, "/api/admin/mailboxes", createBody, selfServiceToken)
	if res.status != http.StatusForbidden {
		t.Fatalf("mail:write create status = %d, want 403 (body %s)", res.status, res.body)
	}
	nonAdminToken := "hive_pat_mailadminuser_" + suffix
	seedPAT(t, pool, targetID, nonAdminToken, "{mail:read,mail:admin}")
	res = env.doToken(t, http.MethodGet, "/api/admin/mailboxes", "", nonAdminToken)
	if res.status != http.StatusForbidden {
		t.Fatalf("non-admin mail:admin list status = %d, want 403 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_FORBIDDEN" {
		t.Errorf("non-admin mail:admin code = %v, want E_FORBIDDEN", code)
	}
}

// TestAdminMailResetPasswordRateLimitedHTTP exercises the rate limit through
// the real router/Huma response path: ten requests consume the reset budget
// (each stops at UUID validation with 400), and the eleventh is a rendered 429
// with a positive Retry-After.
func TestAdminMailResetPasswordRateLimitedHTTP(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newMailTestService(pool)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
	suffix := randomSuffix(t)
	adminName := "mrl" + suffix
	seedAdminAccount(t, pool, adminName, "admin mail limit password 123")
	loginOK(t, env, adminName, "admin mail limit password 123")

	path := "/api/admin/mailboxes/not-a-uuid/reset-password"
	for i := 0; i < 10; i++ {
		res := env.do(t, http.MethodPost, path, "", nil)
		if res.status != http.StatusBadRequest {
			t.Fatalf("request %d status = %d, want 400 before the limiter trips (body %s)", i+1, res.status, res.body)
		}
	}
	res := env.do(t, http.MethodPost, path, "", nil)
	body := assertStatus(t, res, http.StatusTooManyRequests)
	assertErrorCode(t, body, "E_RATE_LIMITED")
	raw := res.header.Get("Retry-After")
	seconds, err := strconv.Atoi(raw)
	if err != nil || seconds < 1 {
		t.Fatalf("Retry-After = %q, want a positive integer", raw)
	}
}
