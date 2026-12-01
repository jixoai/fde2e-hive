package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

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
	f.passwords[accountID] = password
	return nil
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
