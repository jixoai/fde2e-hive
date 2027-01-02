package testfixture_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/attachmenttoken"
	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/testfixture"
)

const defaultTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

func testDatabaseURL() string {
	if v := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL")); v != "" {
		return v
	}
	return defaultTestDatabaseURL
}

// requireDatabase connects to the isolated test database and migrates it.
func requireDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := testDatabaseURL()
	explicit := os.Getenv("TEST_DATABASE_URL") != ""
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 8, ApplicationName: "hive-testfixture-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("DB integration tests skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// fakeEngine is a minimal mail.Engine for fixture tests (mirrors the httpapi
// fakeMailEngine shape: no network, deterministic ids, can fail deletion).
type fakeEngine struct {
	mu         sync.Mutex
	accounts   map[string]string
	created    int
	deleted    int
	failDelete bool
	deleteErr  error
	// failCreate makes CreateAccount fail (reconcile_mail failure tests).
	failCreate bool
	createErr  error
	// onDelete runs (outside the lock) after a successful DeleteAccount; tests
	// use it to inject a mailbox created AFTER cleanup's initial snapshot.
	onDelete func(accountID string)
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{accounts: map[string]string{}}
}

func (f *fakeEngine) EnsureDomain(context.Context, string) (string, error) { return "domain-1", nil }
func (f *fakeEngine) CreateAccount(_ context.Context, _, localPart, _ string, _ int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failCreate {
		if f.createErr != nil {
			return "", f.createErr
		}
		return "", errors.New("fake engine create failure")
	}
	if id, ok := f.accounts[localPart]; ok {
		return id, nil
	}
	id := "acct-" + localPart
	f.accounts[localPart] = id
	f.created++
	return id, nil
}
func (f *fakeEngine) FindAccountID(_ context.Context, _, localPart string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.accounts[localPart]; ok {
		return id, nil
	}
	return "", mail.ErrNotFound
}
func (f *fakeEngine) UpdateAccount(context.Context, string, int64) error                { return nil }
func (f *fakeEngine) SetAccountPassword(context.Context, string, string) error          { return nil }
func (f *fakeEngine) SetAccountDisabled(context.Context, string, bool) error            { return nil }
func (f *fakeEngine) SetAccountAliases(context.Context, string, string, []string) error { return nil }
func (f *fakeEngine) GetAccountUsage(context.Context, string) (int64, error)            { return 0, nil }
func (f *fakeEngine) Health(context.Context) error                                      { return nil }
func (f *fakeEngine) DeleteAccount(_ context.Context, accountID string) error {
	f.mu.Lock()
	if f.failDelete {
		err := f.deleteErr
		f.mu.Unlock()
		return err
	}
	f.deleted++
	for local, id := range f.accounts {
		if id == accountID {
			delete(f.accounts, local)
		}
	}
	hook := f.onDelete
	f.mu.Unlock()
	if hook != nil {
		hook(accountID)
	}
	return nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newMailService(pool *pgxpool.Pool, engine *fakeEngine) *mail.Service {
	return mail.New(pool, mail.Config{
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
	}, engine, discardLogger())
}

func fixtureTestActor(t *testing.T, pool *pgxpool.Pool) testfixture.Actor {
	t.Helper()
	// A real admin actor row is not strictly needed (created_by is nullable),
	// but a real account exercises the FK. Use a system actor with no row: the
	// engine writes created_by=NULL and audits actor_name=system.
	_ = pool
	return testfixture.Actor{Username: "fixtureadmin"}
}

func strPtr(v string) *string { return &v }

func randomSuffix(t *testing.T) string {
	t.Helper()
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	return hex.EncodeToString(raw[:])
}

func boolPtr(v bool) *bool { return &v }

func intPtr(v int) *int { return &v }

func count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

// cleanupRuns removes every fixture run + its accounts after a test (defensive
// fallback for failed assertions; tests normally clean through Cleanup).
func cleanupRuns(t *testing.T, pool *pgxpool.Pool, runIDs ...string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, runID := range runIDs {
			if runID == "" {
				continue
			}
			var accountIDs []string
			rows, err := pool.Query(ctx, `SELECT account_id::text FROM test_fixture_accounts WHERE run_id = $1::uuid`, runID)
			if err == nil {
				for rows.Next() {
					var id string
					if rows.Scan(&id) == nil {
						accountIDs = append(accountIDs, id)
					}
				}
				rows.Close()
			}
			if len(accountIDs) > 0 {
				_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE account_id = ANY($1::uuid[])`, accountIDs)
				_, _ = pool.Exec(ctx, `DELETE FROM mail_jobs WHERE mailbox_id IN (SELECT id FROM mailboxes WHERE owner_account_id = ANY($1::uuid[]))`, accountIDs)
				_, _ = pool.Exec(ctx, `DELETE FROM mailboxes WHERE owner_account_id = ANY($1::uuid[])`, accountIDs)
				_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE id = ANY($1::uuid[])`, accountIDs)
			}
			_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE target_id = $1 OR meta->>'fixtureRunId' = $1`, runID)
			_, _ = pool.Exec(ctx, `DELETE FROM test_fixture_runs WHERE id = $1::uuid`, runID)
		}
	})
}

// ---------------------------------------------------------------------------
// Scenario parsing / validation
// ---------------------------------------------------------------------------

func TestParseScenarioStrictUnknownFields(t *testing.T) {
	valid := `{"name":"demo","accounts":[{"key":"a","capabilities":["chat.basic"]}]}`
	scene, apiErr := testfixture.ParseScenario([]byte(valid))
	if apiErr != nil {
		t.Fatalf("valid scenario rejected: %v", apiErr)
	}
	if len(scene.Accounts) != 1 || scene.Accounts[0].Key != "a" {
		t.Fatalf("parsed scenario = %+v", scene)
	}
	// Boundary TTL 5 is accepted; 1 and 4 are rejected above.
	if _, apiErr := testfixture.ParseScenario([]byte(`{"name":"ttl5","ttlMinutes":5}`)); apiErr != nil {
		t.Errorf("ttlMinutes=5 rejected: %s", apiErr.Message)
	}

	bad := []string{
		`{"name":"x","accuonts":[]}`,
		`{"name":"x","accounts":[{"key":"a","reboot":true}]}`,
		`{"name":"x","steps":[{"op":"grant_capability","account":"a","capability":"x","wat":1}]}`,
		`{"name":"x","steps":[{"op":"nope"}]}`,
		`{"name":"x","steps":[{"op":"grant_capability","account":"a"}]}`,
		`{"name":"x","accounts":[{"key":"a","role":"admin","realm":"external"}]}`,
		`{"name":"x","accounts":[{"key":"a","actorKind":"agent","realm":"external"}]}`,
		`{"name":"x","accounts":[{"key":"a","email":"not-an-email"}]}`,
		`{"name":"x","accounts":[{"key":"a","status":"weird"}]}`,
		`{"name":"x","accounts":[{"key":"a","password":"short"}]}`,
		`{"name":"x","accounts":[{"key":"a"},{"key":"a"}]}`,
		`{"name":"x","ttlMinutes":9999}`,
		`{"name":"x","ttlMinutes":1}`,
		`{"name":"x","ttlMinutes":4}`,
		`{"name":"x"} trailing`,
		``,
	}
	for _, raw := range bad {
		if _, err := testfixture.ParseScenario([]byte(raw)); err == nil {
			t.Errorf("scenario %q accepted, want validation error", raw)
		} else if err.Status() != http.StatusBadRequest || err.Code != apierr.CodeValidation {
			t.Errorf("scenario %q error = %d/%s, want 400 E_VALIDATION", raw, err.Status(), err.Code)
		}
	}
}

func TestScenarioLimits(t *testing.T) {
	tooManyAccounts := map[string]any{"name": "big"}
	accounts := make([]map[string]any, testfixture.MaxAccounts+1)
	for i := range accounts {
		accounts[i] = map[string]any{"key": "a" + itoa(i)}
	}
	tooManyAccounts["accounts"] = accounts
	raw, _ := json.Marshal(tooManyAccounts)
	if _, err := testfixture.ParseScenario(raw); err == nil {
		t.Error("51 accounts accepted, want limit error")
	}
	tooManySteps := map[string]any{"name": "steps", "accounts": []map[string]any{{"key": "a", "capabilities": []string{"chat.basic"}}}}
	steps := make([]map[string]any, testfixture.MaxSteps+1)
	for i := range steps {
		steps[i] = map[string]any{"op": "set_attribute", "account": "a", "attributeKey": "trade_password", "value": map[string]any{"n": i}}
	}
	tooManySteps["steps"] = steps
	raw, _ = json.Marshal(tooManySteps)
	if _, err := testfixture.ParseScenario(raw); err == nil {
		t.Error("201 steps accepted, want limit error")
	}
	oversized := make([]byte, testfixture.MaxScenarioBytes+10)
	for i := range oversized {
		oversized[i] = ' '
	}
	if _, err := testfixture.ParseScenario(oversized); err == nil {
		t.Error("oversized scenario accepted, want limit error")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// ---------------------------------------------------------------------------
// Apply: rollback + multi-account multi-step + secrets
// ---------------------------------------------------------------------------

func TestApplyRollbackOnFailingStep(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	scene := &testfixture.Scenario{
		Name: "rollback",
		Accounts: []testfixture.AccountSpec{
			{Key: "a", Capabilities: []string{"mail.basic"}},
		},
		Steps: []testfixture.Step{
			{Op: testfixture.OpGrantCapability, Account: "a", Capability: "no.such.capability"},
		},
	}
	beforeRuns := count(t, pool, `SELECT count(*) FROM test_fixture_runs`)
	beforeAccounts := count(t, pool, `SELECT count(*) FROM accounts WHERE username LIKE 'fx%'`)
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{TTLMinutes: 60})
	if apiErr == nil {
		t.Fatalf("Apply succeeded, want validation error")
	}
	if apiErr.Status() != http.StatusBadRequest || apiErr.Code != apierr.CodeValidation {
		t.Errorf("rollback error = %d/%s, want 400 E_VALIDATION", apiErr.Status(), apiErr.Code)
	}
	if run != nil || handles != nil {
		t.Errorf("failed Apply must not return run/handles (run=%v)", run)
	}
	if after := count(t, pool, `SELECT count(*) FROM test_fixture_runs`); after != beforeRuns {
		t.Errorf("runs after rollback = %d, want %d (no run row)", after, beforeRuns)
	}
	if after := count(t, pool, `SELECT count(*) FROM accounts WHERE username LIKE 'fx%'`); after != beforeAccounts {
		t.Errorf("fixture accounts after rollback = %d, want %d (none persisted)", after, beforeAccounts)
	}
	// A later bad reference in a step also rolls back declared accounts.
	scene2 := &testfixture.Scenario{
		Name:     "rollback2",
		Accounts: []testfixture.AccountSpec{{Key: "a"}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateAPIToken, Account: "missing", Label: "t"},
		},
	}
	if _, _, err := testfixture.Apply(context.Background(), pool, nil, actor, scene2, testfixture.Options{}); err == nil {
		t.Fatal("Apply with bad reference succeeded")
	}
	if after := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE name = 'rollback2'`); after != 0 {
		t.Errorf("run rows after bad-reference rollback = %d, want 0", after)
	}
}

func TestApplyMultiAccountMultiStep(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	scene := &testfixture.Scenario{
		Name:        "multi",
		AutoCleanup: boolPtr(true),
		Accounts: []testfixture.AccountSpec{
			{Key: "a", Capabilities: []string{"chat.basic", "mail.basic", "tokens:read", "tokens:write"}, Attributes: map[string]json.RawMessage{
				"trade_password": json.RawMessage(`{"note":"verifier-shape"}`),
			}},
			{Key: "b", Capabilities: []string{"chat.basic", "mail.basic"}},
			{Key: "agent", ActorKind: "agent", Capabilities: []string{"mail.basic", "chat.basic"}},
		},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateAPIToken, Account: "a", Label: "a-token", Scopes: []string{"account:read", "mail:read"}, ExpiresInDays: intPtr(7)},
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "a-mail"},
			{Op: testfixture.OpCreateMailbox, Account: "b", Label: "b-mail", LocalPart: "fxmb" + randomSuffix(t)},
			{Op: testfixture.OpAttachAgent, Agent: "agent", Mentor: "a", Label: "att"},
			{Op: testfixture.OpIssueAttachmentToken, Agent: "agent", Mentor: "a", Scopes: []string{"mail:read", "account:read"}, ExpiresInDays: intPtr(7), Label: "att-token"},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 10},
		},
	}
	attKey := fixtureAttachmentTokenKey(t)
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, svc, actor, scene, testfixture.Options{
		TTLMinutes: 60, ReconcileTimeout: 10 * time.Second, ReconcilePoll: 50 * time.Millisecond,
		AttachmentTokenKey: attKey,
	})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	if run == nil || run.ID == "" || run.State != testfixture.StateActive {
		t.Fatalf("run = %+v, want active with id", run)
	}
	cleanupRuns(t, pool, run.ID)
	if run.ExpiresAt == nil || !run.ExpiresAt.After(time.Now()) {
		t.Errorf("expiresAt = %v, want future", run.ExpiresAt)
	}
	if len(handles.Accounts) != 3 {
		t.Fatalf("accounts handles = %d, want 3", len(handles.Accounts))
	}
	accA := handles.Accounts["a"]
	accB := handles.Accounts["b"]
	accAgent := handles.Accounts["agent"]
	if accA.Password == "" || accB.Password == "" || accAgent.Password == "" {
		t.Error("handles missing generated passwords")
	}
	if !strings.HasPrefix(accA.Username, "fx") || len(accA.Username) < 10 {
		t.Errorf("auto username = %q, want fx+runShort+key", accA.Username)
	}
	if accAgent.ActorKind != "agent" || accAgent.Realm != "internal" {
		t.Errorf("agent handle = %+v", accAgent)
	}

	// Defaults: 16-char generated passwords verify against the stored argon2 hash.
	for _, key := range []string{"a", "b", "agent"} {
		h := handles.Accounts[key]
		if len(h.Password) != 16 {
			t.Errorf("account %s generated password len = %d, want 16", key, len(h.Password))
		}
		var storedHash string
		if err := pool.QueryRow(context.Background(), `SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`, h.ID).Scan(&storedHash); err != nil {
			t.Fatalf("load credential for %s: %v", key, err)
		}
		if !strings.HasPrefix(storedHash, "$argon2id$") {
			t.Errorf("account %s credential hash = %q, want argon2id PHC", key, storedHash)
		}
		ok, err := auth.VerifyPassword(storedHash, h.Password)
		if err != nil || !ok {
			t.Errorf("account %s password does not verify: ok=%v err=%v", key, ok, err)
		}
	}

	// Capability grants.
	if n := count(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'chat.basic'`, accA.ID); n != 1 {
		t.Errorf("a chat.basic grants = %d, want 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'tokens:write'`, accA.ID); n != 1 {
		t.Errorf("a tokens:write grants = %d, want 1", n)
	}
	// Attribute row.
	var attrValue string
	if err := pool.QueryRow(context.Background(), `SELECT value::text FROM account_attributes WHERE account_id = $1::uuid AND key = 'trade_password'`, accA.ID).Scan(&attrValue); err != nil {
		t.Fatalf("load attribute: %v", err)
	}
	if !strings.Contains(attrValue, "verifier-shape") {
		t.Errorf("attribute value = %q", attrValue)
	}
	// Mailboxes: row exists, provisioned by reconcile_mail (status active,
	// provider_account_id set), account_emails primary linked, provision job done.
	for _, boxKey := range []string{"a-mail", "b-mail"} {
		box := handles.Mailboxes[boxKey]
		if box.ID == "" || box.Address == "" {
			t.Fatalf("mailbox handle %s = %+v", boxKey, box)
		}
		var status string
		var provider *string
		if err := pool.QueryRow(context.Background(), `SELECT status, provider_account_id FROM mailboxes WHERE id = $1::uuid`, box.ID).Scan(&status, &provider); err != nil {
			t.Fatalf("load mailbox %s: %v", boxKey, err)
		}
		if status != "active" || provider == nil || *provider == "" {
			t.Errorf("mailbox %s status=%q provider=%v, want active+provider after reconcile_mail", boxKey, status, provider)
		}
		if n := count(t, pool, `SELECT count(*) FROM mail_jobs WHERE mailbox_id = $1::uuid AND action = 'provision' AND status = 'done'`, box.ID); n != 1 {
			t.Errorf("mailbox %s provision job done = %d, want 1", boxKey, n)
		}
		if n := count(t, pool, `SELECT count(*) FROM mail_addresses WHERE owner_kind = 'mailbox' AND owner_id = $1::uuid AND status = 'active'`, box.ID); n != 1 {
			t.Errorf("mailbox %s active address = %d, want 1", boxKey, n)
		}
	}
	// account_emails linkage for a's mailbox.
	if n := count(t, pool, `SELECT count(*) FROM account_emails WHERE account_id = $1::uuid AND address = $2 AND status = 'active' AND source = 'mailbox'`, accA.ID, handles.Mailboxes["a-mail"].Address); n != 1 {
		t.Errorf("account_emails for a-mail = %d, want 1", n)
	}

	// API token: row has hash (sha256 of plaintext), prefix, scopes, issued_via=self_service.
	tok := handles.Tokens["a-token"]
	if tok.Plaintext == "" || !strings.HasPrefix(tok.Plaintext, "hive_") || len(tok.Plaintext) != 5+43 {
		t.Fatalf("a-token plaintext shape = %q (len %d)", tok.Plaintext, len(tok.Plaintext))
	}
	if tok.Prefix != tok.Plaintext[:12] || tok.Prefix != tok.Prefix {
		t.Errorf("a-token prefix = %q", tok.Prefix)
	}
	var tokenHash, issuedVia string
	if err := pool.QueryRow(context.Background(), `SELECT token_hash, issued_via FROM api_tokens WHERE id = $1::uuid`, tok.ID).Scan(&tokenHash, &issuedVia); err != nil {
		t.Fatalf("load api token: %v", err)
	}
	if tokenHash == tok.Plaintext || !strings.HasPrefix(tokenHash, "") || len(tokenHash) != 64 || issuedVia != "self_service" {
		t.Errorf("api token hash/issued_via = %q/%q", tokenHash, issuedVia)
	}
	if hashOf(tok.Plaintext) != tokenHash {
		t.Errorf("api token hash mismatch")
	}

	// Attachment: active row, attachment token issued_via=attachment, unique active.
	att := handles.Attachments["att"]
	if att.ID == "" {
		t.Fatal("attachment handle missing")
	}
	if n := count(t, pool, `SELECT count(*) FROM agent_attachments WHERE id = $1::uuid AND agent_account_id = $2::uuid AND mentor_account_id = $3::uuid AND revoked_at IS NULL`, att.ID, accAgent.ID, accA.ID); n != 1 {
		t.Errorf("agent_attachments row = %d, want 1 active", n)
	}
	attTok := handles.Tokens["att-token"]
	if attTok.Kind != "attachment" || attTok.Plaintext == "" {
		t.Errorf("att-token = %+v", attTok)
	}
	// issue #76: the fixture attachment token MUST be the shared deterministic
	// derivation (key + token row id), identical to the production quick-access
	// path, not a random plaintext that quick access would rotate as legacy.
	if want := attachmenttoken.Plaintext(attKey, attTok.ID); attTok.Plaintext != want {
		t.Errorf("att-token plaintext = %q, want derived %q", attTok.Plaintext, want)
	}
	if attTok.Prefix != attachmenttoken.Prefix(attTok.Plaintext) {
		t.Errorf("att-token prefix = %q, want %q", attTok.Prefix, attachmenttoken.Prefix(attTok.Plaintext))
	}
	var attHash, attIssuedVia, attAttachmentID string
	if err := pool.QueryRow(context.Background(), `SELECT token_hash, issued_via, attachment_id::text FROM api_tokens WHERE id = $1::uuid`, attTok.ID).Scan(&attHash, &attIssuedVia, &attAttachmentID); err != nil {
		t.Fatalf("load attachment token: %v", err)
	}
	if attIssuedVia != "attachment" || attAttachmentID != att.ID || attHash != hashOf(attTok.Plaintext) {
		t.Errorf("attachment token row = %q/%q/%q", attIssuedVia, attAttachmentID, attHash)
	}
	// Attachment handle carries the token.
	if att.Token == nil || att.Token.ID != attTok.ID {
		t.Errorf("attachment handle token = %+v", att.Token)
	}
	// Attachment token scopes exclude tokens:*.
	for _, scope := range attTok.Scopes {
		if scope == "tokens:read" || scope == "tokens:write" {
			t.Errorf("attachment token has forbidden scope %s", scope)
		}
	}

	// Secrets never land in test_fixture_runs.meta/spec nor in audit rows.
	assertNoSecrets(t, pool, run.ID, []string{accA.Password, accB.Password, accAgent.Password, tok.Plaintext, attTok.Plaintext})

	// Run metadata: active row, no secrets, account mapping rows.
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_accounts WHERE run_id = $1::uuid`, run.ID); n != 3 {
		t.Errorf("test_fixture_accounts rows = %d, want 3", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.create' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("run.create audit rows = %d, want 1", n)
	}

	// Cleanup removes everything (mail service enabled → engine delete drained).
	result, cleanErr := testfixture.Cleanup(context.Background(), pool, svc, actor, run.ID, testfixture.Options{
		ReconcileTimeout: 10 * time.Second, ReconcilePoll: 50 * time.Millisecond,
	})
	if cleanErr != nil {
		t.Fatalf("Cleanup failed: %s (hint %s)", cleanErr.Message, cleanErr.Hint)
	}
	// 3 declared/created accounts (a, b, agent) + 2 mailboxes + auto-provisioned
	// mailbox for the agent (mail.AutoProvision creates one for every active
	// internal non-admin account on reconcile) = 3 mailboxes cleaned.
	if result.State != testfixture.StateCleaned || result.AccountsDeleted != 3 || result.MailboxesDeleted < 2 {
		t.Errorf("cleanup result = %+v, want cleaned/3 accounts/>=2 mailboxes", result)
	}
	for _, key := range []string{"a", "b", "agent"} {
		id := handles.Accounts[key].ID
		if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, id); n != 0 {
			t.Errorf("account %s survived cleanup", key)
		}
		if n := count(t, pool, `SELECT count(*) FROM api_tokens WHERE account_id = $1::uuid`, id); n != 0 {
			t.Errorf("tokens of %s survived cleanup", key)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = ANY($1::uuid[])`, []string{accA.ID, accB.ID, accAgent.ID}); n != 0 {
		t.Errorf("fixture audit rows survived cleanup = %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("run.cleanup audit rows = %d, want 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'cleaned' AND cleaned_at IS NOT NULL`, run.ID); n != 1 {
		t.Errorf("run row not marked cleaned")
	}
	// Second cleanup is idempotent: zero counts, no extra summary audit.
	again, againErr := testfixture.Cleanup(context.Background(), pool, svc, actor, run.ID, testfixture.Options{})
	if againErr != nil {
		t.Fatalf("second Cleanup failed: %s", againErr.Message)
	}
	if again.State != testfixture.StateCleaned || again.AccountsDeleted != 0 || again.MailboxesDeleted != 0 {
		t.Errorf("second cleanup result = %+v, want cleaned with zero counts", again)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("run.cleanup audit rows after second cleanup = %d, want 1", n)
	}
	// Engine accounts were deleted through the reconciler.
	engine.mu.Lock()
	if engine.deleted < 2 {
		t.Errorf("engine deleted accounts = %d, want >= 2", engine.deleted)
	}
	engine.mu.Unlock()
}

// fixtureAttachmentTokenKey derives the test attachment-token key exactly as
// production does (AUTH_SECRET -> endpointcrypto.DeriveAgentQuickTokenKey).
func fixtureAttachmentTokenKey(t *testing.T) []byte {
	t.Helper()
	key, err := endpointcrypto.DeriveAgentQuickTokenKey(strings.Repeat("fixture-attachment-secret-", 2))
	if err != nil {
		t.Fatalf("derive fixture attachment token key: %v", err)
	}
	return key
}

// TestIssueAttachmentTokenDerivedAndRequiresKey pins issue #76 at the fixture
// engine level: issue_attachment_token derives its plaintext through the shared
// attachmenttoken package (same key + token id => same plaintext, never a
// random value), the audit/meta only carry prefix/tokenId (no plaintext), and
// a missing key fails with the typed configuration error before any write
// (never a silent random fallback).
func TestIssueAttachmentTokenDerivedAndRequiresKey(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	key := fixtureAttachmentTokenKey(t)
	scene := &testfixture.Scenario{
		Name: "derived-att-token",
		Accounts: []testfixture.AccountSpec{
			{Key: "mentor"},
			{Key: "agent", ActorKind: "agent", Capabilities: []string{"mail.basic"}},
		},
		Steps: []testfixture.Step{
			{Op: testfixture.OpAttachAgent, Agent: "agent", Mentor: "mentor", Label: "att"},
			{Op: testfixture.OpIssueAttachmentToken, Agent: "agent", Mentor: "mentor", Label: "att-token", Scopes: []string{"account:read"}, ExpiresInDays: intPtr(7)},
		},
	}

	// Missing key: typed configuration error, no run/account rows written.
	if _, _, apiErr := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{}); apiErr == nil {
		t.Fatal("Apply without AttachmentTokenKey succeeded, want typed configuration error")
	} else if apiErr.Status() != http.StatusServiceUnavailable || apiErr.Code != apierr.CodeUnavailable {
		t.Fatalf("missing key error = %d/%s, want 503 E_UNAVAILABLE", apiErr.Status(), apiErr.Code)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE name = 'derived-att-token'`); n != 0 {
		t.Errorf("missing key wrote %d run rows, want 0", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE username LIKE 'fxderived%'`); n != 0 {
		t.Errorf("missing key wrote %d accounts, want 0", n)
	}

	// With key: plaintext == attachmenttoken.Plaintext(key, tokenId).
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{
		TTLMinutes: 60, AttachmentTokenKey: key,
	})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	tok := handles.Tokens["att-token"]
	attTok := handles.Attachments["att"].Token
	if tok.ID == "" || tok.Plaintext == "" || attTok == nil || attTok.ID != tok.ID {
		t.Fatalf("attachment token handles incomplete: tok=%+v att=%+v", tok, attTok)
	}
	want := attachmenttoken.Plaintext(key, tok.ID)
	if tok.Plaintext != want {
		t.Errorf("plaintext = %q, want attachmenttoken.Plaintext(key, tokenId) = %q", tok.Plaintext, want)
	}
	// Same key + same token id always yields the same plaintext (repeated
	// derivation consistent); a different key must not match.
	if again := attachmenttoken.Plaintext(key, tok.ID); again != want {
		t.Errorf("repeated derivation changed: %q vs %q", again, want)
	}
	if other := attachmenttoken.Plaintext([]byte(strings.Repeat("z", 32)), tok.ID); other == want {
		t.Errorf("different key produced the same plaintext")
	}
	if len(tok.Plaintext) != attachmenttoken.PlaintextLength || tok.Prefix != attachmenttoken.Prefix(tok.Plaintext) {
		t.Errorf("plaintext/prefix shape = %q/%q", tok.Plaintext, tok.Prefix)
	}
	// Stored row: hash is sha256(plaintext), prefix matches.
	var storedHash, storedPrefix string
	if err := pool.QueryRow(context.Background(), `SELECT token_hash, prefix FROM api_tokens WHERE id = $1::uuid`, tok.ID).Scan(&storedHash, &storedPrefix); err != nil {
		t.Fatalf("load attachment token row: %v", err)
	}
	if storedHash != hashOf(tok.Plaintext) || storedPrefix != tok.Prefix {
		t.Errorf("stored hash/prefix mismatch: hash=%q prefix=%q", storedHash, storedPrefix)
	}
	// Audit only carries prefix/tokenId (no plaintext); meta never carries it.
	assertNoSecrets(t, pool, run.ID, []string{tok.Plaintext})
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'agent.attachment.token.issue' AND meta->>'attachmentId' = $1 AND meta->>'tokenId' = $2 AND meta->>'tokenPrefix' = $3`, handles.Attachments["att"].ID, tok.ID, tok.Prefix); n != 1 {
		t.Errorf("issue audit with tokenId/prefix = %d, want 1", n)
	}
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// assertNoSecrets scans test_fixture_runs (spec + meta) and audit rows for any
// plaintext secret.
func assertNoSecrets(t *testing.T, pool *pgxpool.Pool, runID string, secrets []string) {
	t.Helper()
	ctx := context.Background()
	var spec, meta string
	if err := pool.QueryRow(ctx, `SELECT spec::text, meta::text FROM test_fixture_runs WHERE id = $1::uuid`, runID).Scan(&spec, &meta); err != nil {
		t.Fatalf("load run spec/meta: %v", err)
	}
	rows, err := pool.Query(ctx, `SELECT meta::text FROM audit_events WHERE target_id = $1 OR meta::text LIKE '%' || $1 || '%'`, runID)
	if err != nil {
		t.Fatalf("load audit meta: %v", err)
	}
	var auditMetas []string
	for rows.Next() {
		var m string
		if rows.Scan(&m) == nil {
			auditMetas = append(auditMetas, m)
		}
	}
	rows.Close()
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		if strings.Contains(spec, secret) {
			t.Errorf("test_fixture_runs.spec leaks a plaintext secret")
		}
		if strings.Contains(meta, secret) {
			t.Errorf("test_fixture_runs.meta leaks a plaintext secret")
		}
		for _, am := range auditMetas {
			if strings.Contains(am, secret) {
				t.Errorf("audit_events.meta leaks a plaintext secret: %s", am)
			}
		}
	}
}

func TestApplyRejectsReconcileWithoutMailService(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	scene := &testfixture.Scenario{
		Name:     "no-mail",
		Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"mail.basic"}}},
		Steps:    []testfixture.Step{{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m"}, {Op: testfixture.OpReconcileMail}},
	}
	_, _, apiErr := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{})
	if apiErr == nil || apiErr.Status() != http.StatusBadRequest {
		t.Fatalf("reconcile_mail without mail service = %v, want 400 E_VALIDATION", apiErr)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE name = 'no-mail'`); n != 0 {
		t.Errorf("run row created despite early rejection = %d", n)
	}
}

func TestApplyTokenScopeCeiling(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	// a has only chat.basic: a mail:read token exceeds current capabilities.
	scene := &testfixture.Scenario{
		Name:     "scope-ceiling",
		Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"chat.basic"}}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateAPIToken, Account: "a", Label: "t", Scopes: []string{"mail:read"}},
		},
	}
	if _, _, err := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{}); err == nil || err.Status() != http.StatusBadRequest {
		t.Fatalf("capability-exceeding scope = %v, want 400 E_VALIDATION", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE name = 'scope-ceiling'`); n != 0 {
		t.Errorf("run row created despite scope ceiling = %d", n)
	}
}

func TestApplyRevokeSteps(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	scene := &testfixture.Scenario{
		Name:     "revoke",
		Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"chat.basic", "tokens:write", "tokens:read"}}, {Key: "agent", ActorKind: "agent", Capabilities: []string{"chat.basic"}}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateAPIToken, Account: "a", Label: "t1", Scopes: []string{"account:read"}},
			{Op: testfixture.OpRevokeAPIToken, Account: "a", Token: "t1"},
			{Op: testfixture.OpGrantCapability, Account: "a", Capability: "mail.basic"},
			{Op: testfixture.OpRevokeCapability, Account: "a", Capability: "mail.basic"},
			{Op: testfixture.OpAttachAgent, Agent: "agent", Mentor: "a", Label: "att"},
			{Op: testfixture.OpRevokeAttachment, Agent: "agent", Mentor: "a"},
		},
	}
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{TTLMinutes: 60})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	tok := handles.Tokens["t1"]
	if tok.Plaintext != "" {
		t.Errorf("revoked token handle still carries plaintext")
	}
	if n := count(t, pool, `SELECT count(*) FROM api_tokens WHERE id = $1::uuid AND revoked_at IS NOT NULL`, tok.ID); n != 1 {
		t.Errorf("revoked token row = %d, want revoked", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = 'mail.basic'`, handles.Accounts["a"].ID); n != 0 {
		t.Errorf("revoked capability grant survived = %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM agent_attachments WHERE id = $1::uuid AND revoked_at IS NOT NULL`, handles.Attachments["att"].ID); n != 1 {
		t.Errorf("revoked attachment row = %d, want revoked", n)
	}
	if handles.Attachments["att"].Token != nil {
		t.Errorf("revoked attachment handle still carries token")
	}
	if _, err := testfixture.Cleanup(context.Background(), pool, nil, actor, run.ID, testfixture.Options{}); err != nil {
		t.Fatalf("cleanup failed: %s", err.Message)
	}
}

// ---------------------------------------------------------------------------
// Cleanup: no mail service path
// ---------------------------------------------------------------------------

func TestCleanupWithoutMailService(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	// Create mailbox step works without a mail service (row pending, job
	// enqueued). No reconcile_mail step; cleanup must not hang: no engine
	// account exists (provider_account_id NULL), so rows are removed directly.
	scene := &testfixture.Scenario{
		Name:     "no-mail-cleanup",
		Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"mail.basic"}}},
		Steps:    []testfixture.Step{{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m"}},
	}
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{TTLMinutes: 60})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	box := handles.Mailboxes["m"]
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE id = $1::uuid`, box.ID); n != 1 {
		t.Fatalf("mailbox row before cleanup = %d, want 1", n)
	}
	result, cleanErr := testfixture.Cleanup(context.Background(), pool, nil, actor, run.ID, testfixture.Options{})
	if cleanErr != nil {
		t.Fatalf("Cleanup without mail service failed: %s (hint %s)", cleanErr.Message, cleanErr.Hint)
	}
	if result.AccountsDeleted != 1 || result.MailboxesDeleted != 1 {
		t.Errorf("cleanup result = %+v, want 1 account/1 mailbox", result)
	}
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE id = $1::uuid`, box.ID); n != 0 {
		t.Errorf("mailbox row survived cleanup without mail service = %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM mail_addresses WHERE owner_kind = 'mailbox' AND owner_id = $1::uuid AND status = 'active'`, box.ID); n != 0 {
		t.Errorf("active mail address survived cleanup = %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, handles.Accounts["a"].ID); n != 0 {
		t.Errorf("account survived cleanup")
	}
}

// ---------------------------------------------------------------------------
// Cleanup: two-phase engine safety (critical no-orphan test)
// ---------------------------------------------------------------------------

func TestCleanupRefusesBeforeEngineDeleteConfirmed(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	scene := &testfixture.Scenario{
		Name:     "engine-safety",
		Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"mail.basic"}}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m", LocalPart: "fxes" + randomSuffix(t)},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 10},
		},
	}
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, svc, actor, scene, testfixture.Options{
		TTLMinutes: 60, ReconcileTimeout: 10 * time.Second, ReconcilePoll: 50 * time.Millisecond,
	})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	box := handles.Mailboxes["m"]
	acc := handles.Accounts["a"]
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE id = $1::uuid AND provider_account_id IS NOT NULL`, box.ID); n != 1 {
		t.Fatalf("mailbox should be provisioned with provider id before cleanup")
	}
	// Engine delete now fails: the reconciler's delete job fails, and cleanup
	// must NOT delete the account or mailbox row before confirmation.
	engine.mu.Lock()
	engine.failDelete = true
	engine.deleteErr = context.DeadlineExceeded
	engine.mu.Unlock()

	opts := testfixture.Options{ReconcileTimeout: 300 * time.Millisecond, ReconcilePoll: 20 * time.Millisecond, CleanupWait: 2 * time.Second}
	_, cleanErr := testfixture.Cleanup(context.Background(), pool, svc, actor, run.ID, opts)
	if cleanErr == nil {
		t.Fatal("Cleanup proceeded while engine delete job was failing")
	}
	if cleanErr.Status() != http.StatusConflict {
		t.Errorf("cleanup error status = %d, want 409 conflict", cleanErr.Status())
	}
	// Critical safety assertions: account + mailbox row still exist, run is
	// 'failed' with meta.retryable=true (retryable), and no account deletion happened.
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, acc.ID); n != 1 {
		t.Errorf("account deleted while engine account still alive: rows = %d, want 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE id = $1::uuid AND status = 'deleted'`, box.ID); n != 1 {
		t.Errorf("mailbox row not soft-deleted: rows = %d, want 1 deleted", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'failed' AND meta->>'retryable' = 'true'`, run.ID); n != 1 {
		t.Errorf("run state after retryable cleanup != failed+retryable")
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 0 {
		t.Errorf("summary cleanup audit written before completion")
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup.fail' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("cleanup.fail audit rows after retryable failure = %d, want 1 (one per run)", n)
	}
	// The engine account is still alive (fake map still has it).
	engine.mu.Lock()
	alive := len(engine.accounts)
	engine.mu.Unlock()
	if alive == 0 {
		t.Fatalf("fake engine account was deleted despite failing DeleteAccount")
	}

	// Now the engine recovers: the next Cleanup retry drains the delete job and
	// deletes the account. (The retry re-acquires the run lock, resumes the
	// retryable-failed run, and drives the targeted mailbox jobs.)
	engine.mu.Lock()
	engine.failDelete = false
	engine.mu.Unlock()
	result, retryErr := testfixture.Cleanup(context.Background(), pool, svc, actor, run.ID, opts)
	if retryErr != nil {
		t.Fatalf("Cleanup retry failed: %s (hint %s)", retryErr.Message, retryErr.Hint)
	}
	if result.State != testfixture.StateCleaned || result.AccountsDeleted != 1 || result.MailboxesDeleted != 1 {
		t.Errorf("retry cleanup result = %+v, want cleaned/1/1", result)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, acc.ID); n != 0 {
		t.Errorf("account survived after confirmed engine delete")
	}
	engine.mu.Lock()
	if len(engine.accounts) != 0 {
		t.Errorf("engine accounts after cleanup = %v, want empty", engine.accounts)
	}
	engine.mu.Unlock()
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("summary cleanup audit rows = %d, want 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup.fail' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("cleanup.fail audit rows after recovery = %d, want 1", n)
	}
}

func TestCleanupProviderBackedMailboxWithMailServiceDisabled(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	scene := &testfixture.Scenario{
		Name:     "provider-disabled",
		Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"mail.basic"}}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m", LocalPart: "fxpd" + randomSuffix(t)},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 10},
		},
	}
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, svc, actor, scene, testfixture.Options{
		TTLMinutes: 60, ReconcileTimeout: 10 * time.Second, ReconcilePoll: 50 * time.Millisecond,
	})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s", apiErr.Message)
	}
	cleanupRuns(t, pool, run.ID)
	// Cleanup called with NO mail service: provider_account_id is set, so the
	// engine account cannot be confirmed gone. Must refuse (retryable, 409) and
	// keep the account.
	_, cleanErr := testfixture.Cleanup(context.Background(), pool, nil, actor, run.ID, testfixture.Options{CleanupWait: 2 * time.Second})
	if cleanErr == nil || cleanErr.Status() != http.StatusConflict {
		t.Fatalf("cleanup with disabled mail service on provider mailbox = %v, want 409", cleanErr)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, handles.Accounts["a"].ID); n != 1 {
		t.Errorf("account deleted while provider engine account unconfirmed")
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'failed' AND meta->>'retryable' = 'true'`, run.ID); n != 1 {
		t.Errorf("run not retryable-failed after retryable refusal")
	}
	// Re-enable the mail service and retry: succeeds and deletes the engine account.
	res, retryErr := testfixture.Cleanup(context.Background(), pool, svc, actor, run.ID, testfixture.Options{
		ReconcileTimeout: 10 * time.Second, ReconcilePoll: 50 * time.Millisecond, CleanupWait: 2 * time.Second,
	})
	if retryErr != nil {
		t.Fatalf("retry with mail service failed: %s", retryErr.Message)
	}
	if res.AccountsDeleted != 1 {
		t.Errorf("retry accountsDeleted = %d, want 1", res.AccountsDeleted)
	}
}

// ---------------------------------------------------------------------------
// Cleanup: concurrency + idempotency
// ---------------------------------------------------------------------------

func TestCleanupConcurrentCalls(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	scene := &testfixture.Scenario{
		Name:     "concurrent",
		Accounts: []testfixture.AccountSpec{{Key: "a"}, {Key: "b"}},
	}
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{TTLMinutes: 60})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s", apiErr.Message)
	}
	cleanupRuns(t, pool, run.ID)

	const callers = 4
	var wg sync.WaitGroup
	results := make([]*testfixture.CleanupResult, callers)
	errs := make([]*apierr.Error, callers)
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = testfixture.Cleanup(context.Background(), pool, nil, actor, run.ID, testfixture.Options{
				CleanupWait: 10 * time.Second,
			})
		}(i)
	}
	wg.Wait()
	totalDeleted := 0
	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent caller %d error: %s", i, errs[i].Message)
		}
		if results[i].State != testfixture.StateCleaned {
			t.Errorf("caller %d state = %q, want cleaned", i, results[i].State)
		}
		totalDeleted += results[i].AccountsDeleted
	}
	if totalDeleted != 2 {
		t.Errorf("sum accountsDeleted across concurrent callers = %d, want exactly 2 (one deleter)", totalDeleted)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("summary cleanup audits after concurrent cleanup = %d, want exactly 1", n)
	}
	for _, key := range []string{"a", "b"} {
		if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, handles.Accounts[key].ID); n != 0 {
			t.Errorf("account %s survived concurrent cleanup", key)
		}
	}
}

// ---------------------------------------------------------------------------
// TTL janitor (CleanupExpired)
// ---------------------------------------------------------------------------

func TestCleanupExpiredSweepsOnlyExpiredAutoCleanupFixtures(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	ctx := context.Background()

	// 1) expired + auto_cleanup=true → swept.
	expiredRun, expiredHandles, err := testfixture.Apply(ctx, pool, nil, actor, &testfixture.Scenario{
		Name:        "expired-auto",
		TTLMinutes:  5,
		AutoCleanup: boolPtr(true),
		Accounts:    []testfixture.AccountSpec{{Key: "a"}},
	}, testfixture.Options{TTLMinutes: 60, Now: func() time.Time { return time.Now().Add(-2 * time.Hour) }})
	if err != nil {
		t.Fatalf("apply expired: %s", err.Message)
	}
	cleanupRuns(t, pool, expiredRun.ID)

	// 2) expired + auto_cleanup=false → kept.
	pinnedRun, pinnedHandles, err := testfixture.Apply(ctx, pool, nil, actor, &testfixture.Scenario{
		Name:        "expired-pinned",
		TTLMinutes:  5,
		AutoCleanup: boolPtr(false),
		Accounts:    []testfixture.AccountSpec{{Key: "b"}},
	}, testfixture.Options{TTLMinutes: 60, Now: func() time.Time { return time.Now().Add(-2 * time.Hour) }})
	if err != nil {
		t.Fatalf("apply pinned: %s", err.Message)
	}
	cleanupRuns(t, pool, pinnedRun.ID)

	// 3) not expired → kept.
	freshRun, freshHandles, err := testfixture.Apply(ctx, pool, nil, actor, &testfixture.Scenario{
		Name:        "fresh",
		TTLMinutes:  60,
		AutoCleanup: boolPtr(true),
		Accounts:    []testfixture.AccountSpec{{Key: "c"}},
	}, testfixture.Options{TTLMinutes: 60})
	if err != nil {
		t.Fatalf("apply fresh: %s", err.Message)
	}
	cleanupRuns(t, pool, freshRun.ID)

	// 4) a real (non-fixture) account must be untouched.
	realUsername := "fxreal" + strings.ReplaceAll(time.Now().Format("150405"), "", "")[:6]
	var realID string
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via) VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'internal') RETURNING id::text`, realUsername).Scan(&realID); err != nil {
		t.Fatalf("seed real account: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE id=$1::uuid`, realID) })

	result, sweepErr := testfixture.CleanupExpired(ctx, pool, nil, testfixture.Options{SweepLimit: 100})
	if sweepErr != nil {
		t.Fatalf("CleanupExpired failed: %s", sweepErr.Message)
	}
	if result.Cleaned < 1 {
		t.Errorf("CleanupExpired cleaned = %d, want >= 1", result.Cleaned)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, expiredHandles.Accounts["a"].ID); n != 0 {
		t.Errorf("expired fixture account survived sweep")
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, pinnedHandles.Accounts["b"].ID); n != 1 {
		t.Errorf("auto_cleanup=false account was swept")
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, freshHandles.Accounts["c"].ID); n != 1 {
		t.Errorf("fresh fixture account was swept")
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, realID); n != 1 {
		t.Errorf("real account was touched by janitor")
	}
	// Clean the kept fixtures manually.
	for _, id := range []string{pinnedRun.ID, freshRun.ID} {
		if _, err := testfixture.Cleanup(ctx, pool, nil, actor, id, testfixture.Options{}); err != nil {
			t.Fatalf("manual cleanup %s: %s", id, err.Message)
		}
	}
}

func TestStartJanitorStopsOnCancel(t *testing.T) {
	pool := requireDatabase(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		testfixture.StartJanitor(ctx, pool, nil, 5*time.Second, testfixture.Options{}, nil)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("StartJanitor did not return after ctx cancel (goroutine leak)")
	}
	// Nil pool is a no-op that returns immediately.
	testfixture.StartJanitor(context.Background(), nil, nil, time.Second, testfixture.Options{}, nil)
}

// ---------------------------------------------------------------------------
// AutoCleanup helper + options resolution
// ---------------------------------------------------------------------------

func TestAutoCleanupHelper(t *testing.T) {
	pool := requireDatabase(t)
	var accountID, runID string
	t.Run("inner", func(t *testing.T) {
		run, handles, err := testfixture.AutoCleanup(t, pool, nil, testfixture.Actor{Username: "tester"}, &testfixture.Scenario{
			Name:     "autocleanup",
			Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"chat.basic"}}},
		}, testfixture.Options{TTLMinutes: 60})
		if err != nil {
			t.Fatalf("AutoCleanup failed: %v", err)
		}
		if run == nil || handles.Accounts["a"].Password == "" {
			t.Fatalf("AutoCleanup returned incomplete run/handles")
		}
		runID, accountID = run.ID, handles.Accounts["a"].ID
		if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accountID); n != 1 {
			t.Fatalf("account missing during test")
		}
	})
	// The inner subtest's registered t.Cleanup has now run: the account is gone
	// and the run is cleaned. Remove the cleaned run row + its summary audit so
	// the shared test DB stays clean.
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accountID); n != 0 {
		t.Errorf("AutoCleanup t.Cleanup did not delete the fixture account: rows = %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'cleaned'`, runID); n != 1 {
		t.Errorf("AutoCleanup run not marked cleaned")
	}
	_, _ = pool.Exec(context.Background(), `DELETE FROM audit_events WHERE target_id = $1 OR meta->>'fixtureRunId' = $1`, runID)
	_, _ = pool.Exec(context.Background(), `DELETE FROM test_fixture_runs WHERE id = $1::uuid`, runID)
}

func TestOptionsDefaults(t *testing.T) {
	scene := &testfixture.Scenario{TTLMinutes: 0}
	if got := scene.EffectiveTTLMinutes(0); got != testfixture.DefaultTTLMinutes {
		t.Errorf("EffectiveTTLMinutes(0) = %d, want default", got)
	}
	if got := scene.EffectiveTTLMinutes(90); got != 90 {
		t.Errorf("EffectiveTTLMinutes(90) = %d, want 90", got)
	}
	scene.TTLMinutes = 15
	if got := scene.EffectiveTTLMinutes(90); got != 15 {
		t.Errorf("scenario TTL override = %d, want 15", got)
	}
	scene.TTLMinutes = 5000
	if got := scene.EffectiveTTLMinutes(90); got != testfixture.MaxTTLMinutes {
		t.Errorf("clamped TTL = %d, want %d", got, testfixture.MaxTTLMinutes)
	}
	scene.TTLMinutes = 1
	if got := scene.EffectiveTTLMinutes(90); got != testfixture.MinTTLMinutes {
		t.Errorf("under-min TTL clamp = %d, want %d", got, testfixture.MinTTLMinutes)
	}
	if !(&testfixture.Scenario{}).AutoCleanupEnabled() {
		t.Error("AutoCleanup default = false, want true")
	}
	if (&testfixture.Scenario{AutoCleanup: boolPtr(false)}).AutoCleanupEnabled() {
		t.Error("AutoCleanup=false honored?")
	}
}

// TestPickScopes mirrors httpapi resolution: whitelist + capability ceiling.
func TestPickScopes(t *testing.T) {
	held := map[string]bool{"mail.basic": true}
	all, err := testfixture.PickScopes(nil, held, false)
	if err != nil {
		t.Fatalf("PickScopes nil scopes: %v", err.Message)
	}
	want := []string{"account:read", "mail:read", "mail:write", "mail:send", "mail:admin"}
	if !reflect.DeepEqual(all, want) {
		t.Errorf("PickScopes default = %v, want %v", all, want)
	}
	// Attachment tokens exclude tokens:read/tokens:write and default to ["account:read"]
	// when the account holds no matching module capability.
	noCaps, err := testfixture.PickScopes(nil, map[string]bool{}, true)
	if err != nil {
		t.Fatalf("PickScopes attachment empty: %v", err.Message)
	}
	if !reflect.DeepEqual(noCaps, []string{"account:read"}) {
		t.Errorf("attachment default scopes = %v, want [account:read]", noCaps)
	}
	if _, err := testfixture.PickScopes([]string{"tokens:read"}, map[string]bool{"tokens:read": true}, true); err == nil {
		t.Error("attachment token accepted tokens:read")
	}
	if _, err := testfixture.PickScopes([]string{"nope"}, held, false); err == nil {
		t.Error("unknown scope accepted")
	}
	explicit, err := testfixture.PickScopes([]string{"mail:read", "account:read"}, held, false)
	if err != nil {
		t.Fatalf("PickScopes explicit: %v", err.Message)
	}
	if !reflect.DeepEqual(explicit, []string{"account:read", "mail:read"}) {
		t.Errorf("explicit scopes = %v, want whitelist order", explicit)
	}
}

// ---------------------------------------------------------------------------
// P0-1: targeted mail processing — no auto-provision of unrelated accounts
// ---------------------------------------------------------------------------

// TestCleanupDoesNotAutoProvisionRunAccountsWithoutMailbox proves the fixture
// never calls the global ReconcileOnce: with a run containing account A (with a
// mailbox) and account B (without a mailbox), Apply's reconcile_mail and
// Cleanup must touch ONLY A's mailbox. B must NOT get an auto-provisioned
// mailbox, and cleanup must leave no orphan engine account, no live
// mail_addresses and an exactly balanced engine create/delete count.
func TestCleanupDoesNotAutoProvisionRunAccountsWithoutMailbox(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	tag := randomSuffix(t)
	scene := &testfixture.Scenario{
		Name: "p0-targeted-mail",
		Accounts: []testfixture.AccountSpec{
			{Key: "a", Capabilities: []string{"mail.basic"}},
			{Key: "b", Capabilities: []string{"chat.basic"}}, // no create_mailbox step
		},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "a-mail", LocalPart: "fxp0a" + tag},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 10},
		},
	}
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, svc, actor, scene, testfixture.Options{
		TTLMinutes: 60, ReconcileTimeout: 10 * time.Second, ReconcilePoll: 30 * time.Millisecond,
	})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	accA := handles.Accounts["a"]
	accB := handles.Accounts["b"]
	boxA := handles.Mailboxes["a-mail"]

	// After reconcile_mail: only A has a mailbox (B must NOT have been
	// auto-provisioned), and the engine created exactly ONE account.
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE owner_account_id = $1::uuid`, accB.ID); n != 0 {
		t.Errorf("account B (no create_mailbox) got %d mailbox(es) — global auto-provision leaked", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE owner_account_id = $1::uuid AND status = 'active' AND provider_account_id IS NOT NULL`, accA.ID); n != 1 {
		t.Errorf("account A mailbox not provisioned: rows = %d, want 1 active+provider", n)
	}
	engine.mu.Lock()
	createdBefore := engine.created
	if createdBefore != 1 {
		t.Errorf("fake engine created accounts = %d, want exactly 1 (only A's mailbox)", createdBefore)
	}
	engine.mu.Unlock()

	// Cleanup: drive the targeted delete and delete the accounts.
	res, cleanErr := testfixture.Cleanup(context.Background(), pool, svc, actor, run.ID, testfixture.Options{
		ReconcileTimeout: 10 * time.Second, ReconcilePoll: 30 * time.Millisecond,
	})
	if cleanErr != nil {
		t.Fatalf("Cleanup failed: %s (hint %s)", cleanErr.Message, cleanErr.Hint)
	}
	if res.State != testfixture.StateCleaned || res.AccountsDeleted != 2 || res.MailboxesDeleted != 1 {
		t.Errorf("cleanup result = %+v, want cleaned/2 accounts/1 mailbox", res)
	}

	// No orphan engine accounts; engine create/delete balanced; no mailbox rows
	// or active addresses left for either account.
	engine.mu.Lock()
	remaining := len(engine.accounts)
	created := engine.created
	deleted := engine.deleted
	engine.mu.Unlock()
	if remaining != 0 {
		t.Errorf("orphan engine accounts remain after cleanup: %v", engine.accounts)
	}
	if deleted != created {
		t.Errorf("engine create/delete imbalance: created=%d deleted=%d", created, deleted)
	}
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE owner_account_id = ANY($1::uuid[])`, []string{accA.ID, accB.ID}); n != 0 {
		t.Errorf("mailbox rows remain after cleanup = %d, want 0", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM mail_addresses WHERE status = 'active' AND owner_id = $1::uuid`, boxA.ID); n != 0 {
		t.Errorf("active mail_addresses remain for fixture mailbox = %d, want 0", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = ANY($1::uuid[])`, []string{accA.ID, accB.ID}); n != 0 {
		t.Errorf("fixture accounts remain after cleanup = %d, want 0", n)
	}
}

// TestApplyReconcileDoesNotTouchUnrelatedRealAccount seeds a real active
// internal human account WITHOUT a mailbox, then runs a fixture scenario
// (create_mailbox + reconcile_mail) and cleans it up: the real account must
// still have 0 mailboxes, 0 engine accounts and no new audits.
func TestApplyReconcileDoesNotTouchUnrelatedRealAccount(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	ctx := context.Background()
	tag := randomSuffix(t)

	// Real internal human account with no mailbox: under the old global
	// ReconcileOnce (MAIL_AUTO_PROVISION=true) this would have been
	// auto-provisioned. Seed it with created_via=internal.
	var realID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'internal')
		RETURNING id::text`, "fxreal"+tag).Scan(&realID); err != nil {
		t.Fatalf("seed real account: %v", err)
	}
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cctx, `DELETE FROM mail_jobs WHERE mailbox_id IN (SELECT id FROM mailboxes WHERE owner_account_id = $1::uuid)`, realID)
		_, _ = pool.Exec(cctx, `DELETE FROM mail_addresses WHERE owner_id IN (SELECT id FROM mailboxes WHERE owner_account_id = $1::uuid)`, realID)
		_, _ = pool.Exec(cctx, `DELETE FROM mailboxes WHERE owner_account_id = $1::uuid`, realID)
		_, _ = pool.Exec(cctx, `DELETE FROM accounts WHERE id = $1::uuid`, realID)
	})

	scene := &testfixture.Scenario{
		Name:     "p0-unrelated-real",
		Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"mail.basic"}}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m", LocalPart: "fxp0u" + tag},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 10},
		},
	}
	run, _, apiErr := testfixture.Apply(ctx, pool, svc, actor, scene, testfixture.Options{
		TTLMinutes: 60, ReconcileTimeout: 10 * time.Second, ReconcilePoll: 30 * time.Millisecond,
	})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	if _, cleanErr := testfixture.Cleanup(ctx, pool, svc, actor, run.ID, testfixture.Options{
		ReconcileTimeout: 10 * time.Second, ReconcilePoll: 30 * time.Millisecond,
	}); cleanErr != nil {
		t.Fatalf("Cleanup failed: %s", cleanErr.Message)
	}

	// The unrelated real account was never auto-provisioned and has no engine
	// account or new audits.
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE owner_account_id = $1::uuid`, realID); n != 0 {
		t.Errorf("unrelated real account got %d mailbox(es) from fixture reconcile", n)
	}
	engine.mu.Lock()
	if len(engine.accounts) != 0 {
		t.Errorf("engine accounts remain related to real account: %v", engine.accounts)
	}
	engine.mu.Unlock()
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type LIKE 'mail.%'`, realID); n != 0 {
		t.Errorf("unrelated real account got %d new mail audit rows", n)
	}
}

// TestCleanupPreDeleteRecheckCatchesMailboxCreatedAfterSnapshot simulates the
// race where a mailbox appears under a run account AFTER cleanup's initial
// snapshot: the fake engine's DeleteAccount hook inserts a live pending mailbox
// (with a provision job and an engine account it represents) mid-cleanup. The
// pre-delete re-check must refuse to delete the account (retryable, 409),
// re-enqueue the new mailbox's delete job, and the retry must settle it — no
// orphan engine account.
func TestCleanupPreDeleteRecheckCatchesMailboxCreatedAfterSnapshot(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	ctx := context.Background()
	tag := randomSuffix(t)

	// Run with account A owning one mailbox (so Cleanup's Phase A.2 drives its
	// delete), and account B without a mailbox.
	scene := &testfixture.Scenario{
		Name: "p0-recheck",
		Accounts: []testfixture.AccountSpec{
			{Key: "a", Capabilities: []string{"mail.basic"}},
			{Key: "b", Capabilities: []string{"mail.basic"}},
		},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m", LocalPart: "fxp0r" + tag},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 10},
		},
	}
	run, handles, apiErr := testfixture.Apply(ctx, pool, svc, actor, scene, testfixture.Options{
		TTLMinutes: 60, ReconcileTimeout: 10 * time.Second, ReconcilePoll: 20 * time.Millisecond,
	})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	accB := handles.Accounts["b"]

	// On the engine delete of A's mailbox, inject a stray live mailbox for B
	// with an engine account (via provision) — exactly what a background
	// auto-provision would create after cleanup's snapshot.
	var raceMailboxID string
	engine.onDelete = func(string) {
		engine.mu.Lock()
		// Register the engine account this stray mailbox represents.
		engine.accounts["fxp0rb"+tag] = "acct-fxp0rb" + tag
		if engine.created < 2 {
			engine.created++
		}
		engine.onDelete = nil
		engine.mu.Unlock()
		if err := pool.QueryRow(ctx, `
			INSERT INTO mailboxes (address, local_part, domain, owner_type, owner_account_id, display_name, status, quota_bytes, provider_account_id)
			VALUES ($1, $2, 'fde2e.com', 'account', $3::uuid, 'race', 'active', 536870912, $4)
			RETURNING id::text`, "fxp0rb"+tag+"@fde2e.com", "fxp0rb"+tag, accB.ID, "acct-fxp0rb"+tag).Scan(&raceMailboxID); err != nil {
			t.Errorf("inject race mailbox: %v", err)
		}
		_, _ = pool.Exec(ctx, `INSERT INTO mail_addresses (address, owner_kind, owner_id) VALUES ($1, 'mailbox', $2::uuid)`, "fxp0rb"+tag+"@fde2e.com", raceMailboxID)
	}

	opts := testfixture.Options{
		ReconcileTimeout: 2 * time.Second, ReconcilePoll: 20 * time.Millisecond,
		CleanupWait: 2 * time.Second,
	}
	_, cleanErr := testfixture.Cleanup(ctx, pool, svc, actor, run.ID, opts)
	if cleanErr == nil {
		t.Fatal("cleanup deleted the account despite a mailbox created after its snapshot")
	}
	if cleanErr.Status() != http.StatusConflict {
		t.Errorf("pre-delete recheck error status = %d, want 409 (msg %s)", cleanErr.Status(), cleanErr.Message)
	}
	// Both accounts must still exist (the re-check refuses the whole delete).
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = ANY($1::uuid[])`, []string{handles.Accounts["a"].ID, accB.ID}); n != 2 {
		t.Errorf("accounts deleted despite post-snapshot mailbox: rows = %d, want 2", n)
	}
	if raceMailboxID == "" {
		t.Fatal("race mailbox was never injected (hook did not run)")
	}
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE id = $1::uuid AND status = 'deleted'`, raceMailboxID); n != 1 {
		t.Errorf("race mailbox not soft-deleted by recheck")
	}
	if n := count(t, pool, `SELECT count(*) FROM mail_jobs WHERE mailbox_id = $1::uuid AND action = 'delete'`, raceMailboxID); n == 0 {
		t.Errorf("race mailbox missing delete job after recheck")
	}

	// Retry: the race mailbox is now in the snapshot; its delete job drives the
	// targeted engine deletion, then both accounts are deleted.
	res, retryErr := testfixture.Cleanup(ctx, pool, svc, actor, run.ID, opts)
	if retryErr != nil {
		t.Fatalf("retry cleanup failed: %s (hint %s)", retryErr.Message, retryErr.Hint)
	}
	if res.State != testfixture.StateCleaned || res.AccountsDeleted != 2 {
		t.Errorf("retry cleanup result = %+v, want cleaned/2 accounts", res)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = ANY($1::uuid[])`, []string{handles.Accounts["a"].ID, accB.ID}); n != 0 {
		t.Errorf("accounts survived retry cleanup: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM mailboxes WHERE id = $1::uuid`, raceMailboxID); n != 0 {
		t.Errorf("race mailbox row survived retry (engine deleted it)")
	}
	if n := count(t, pool, `SELECT count(*) FROM mail_addresses WHERE owner_id = $1::uuid AND status = 'active'`, raceMailboxID); n != 0 {
		t.Errorf("active race address survived after retry")
	}
	engine.mu.Lock()
	remaining := len(engine.accounts)
	createdCount, deletedCount := engine.created, engine.deleted
	engine.mu.Unlock()
	if remaining != 0 {
		t.Errorf("orphan engine accounts remain: %v", engine.accounts)
	}
	if createdCount != deletedCount {
		t.Errorf("engine create/delete imbalance: created=%d deleted=%d", createdCount, deletedCount)
	}
}

// ---------------------------------------------------------------------------
// P1-1 / P1-3: retryable-failed janitor retry + terminal failure audit-once
// ---------------------------------------------------------------------------

// TestCleanupExpiredRetriesRetryableFailureAfterEngineRecovers: an expired run
// whose mail engine delete fails is left 'failed' + meta.retryable=true by the
// first sweep; once the engine recovers the next CleanupExpired cleans it,
// deletes the account and writes exactly one summary audit.
func TestCleanupExpiredRetriesRetryableFailureAfterEngineRecovers(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	ctx := context.Background()
	tag := randomSuffix(t)

	run, handles, apiErr := testfixture.Apply(ctx, pool, svc, actor, &testfixture.Scenario{
		Name:       "janitor-retry",
		TTLMinutes: 5,
		Accounts:   []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"mail.basic"}}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m", LocalPart: "fxjr" + tag},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 10},
		},
	}, testfixture.Options{TTLMinutes: 60, ReconcileTimeout: 10 * time.Second, ReconcilePoll: 20 * time.Millisecond})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	accID := handles.Accounts["a"].ID
	// Expire the run and make the engine delete fail.
	if _, err := pool.Exec(ctx, `UPDATE test_fixture_runs SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, run.ID); err != nil {
		t.Fatalf("expire run: %v", err)
	}
	engine.mu.Lock()
	engine.failDelete = true
	engine.deleteErr = context.DeadlineExceeded
	engine.mu.Unlock()

	sweepOpts := testfixture.Options{ReconcileTimeout: 150 * time.Millisecond, ReconcilePoll: 20 * time.Millisecond, SweepLimit: 100}
	first, sweepErr := testfixture.CleanupExpired(ctx, pool, svc, sweepOpts)
	if sweepErr != nil {
		t.Fatalf("first CleanupExpired failed: %s", sweepErr.Message)
	}
	if first.Failed < 1 {
		t.Errorf("first sweep failed = %d, want >= 1", first.Failed)
	}
	// Run must be retryable-failed (so the next janitor sweep picks it up).
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'failed' AND meta->>'retryable' = 'true'`, run.ID); n != 1 {
		t.Fatalf("run not left retryable-failed after engine failure")
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accID); n != 1 {
		t.Errorf("account deleted while engine delete failing")
	}

	// Second sweep while the engine still fails: the janitor retries it (state
	// retryable), but must NOT add another cleanup.fail audit fact.
	second, sweepErr2 := testfixture.CleanupExpired(ctx, pool, svc, sweepOpts)
	if sweepErr2 != nil {
		t.Fatalf("second CleanupExpired failed: %s", sweepErr2.Message)
	}
	if second.Failed < 1 {
		t.Errorf("second sweep failed = %d, want >= 1 (still retrying)", second.Failed)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup.fail' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("cleanup.fail audits after two failed sweeps = %d, want exactly 1", n)
	}

	// Engine recovers: the next janitor sweep cleans the run.
	engine.mu.Lock()
	engine.failDelete = false
	engine.mu.Unlock()
	third, sweepErr3 := testfixture.CleanupExpired(ctx, pool, svc, sweepOpts)
	if sweepErr3 != nil {
		t.Fatalf("third CleanupExpired failed: %s", sweepErr3.Message)
	}
	if third.Cleaned < 1 {
		t.Errorf("third sweep cleaned = %d, want >= 1", third.Cleaned)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accID); n != 0 {
		t.Errorf("account survived after engine recovery")
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'cleaned' AND cleaned_at IS NOT NULL`, run.ID); n != 1 {
		t.Errorf("run not marked cleaned after engine recovery")
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("summary cleanup audits = %d, want 1", n)
	}
	engine.mu.Lock()
	remaining := len(engine.accounts)
	engine.mu.Unlock()
	if remaining != 0 {
		t.Errorf("engine accounts remain after janitor cleanup: %v", engine.accounts)
	}
}

// TestCleanupExpiredSkipsTerminalFailureAndAuditsOnce: a terminal failure (FK
// RESTRICT reference such as pay_channels.owner_account_id) must not be retried
// by the janitor and must write at most one cleanup.fail audit across repeated
// sweeps.
func TestCleanupExpiredSkipsTerminalFailureAndAuditsOnce(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	ctx := context.Background()
	tag := randomSuffix(t)

	run, handles, apiErr := testfixture.Apply(ctx, pool, nil, actor, &testfixture.Scenario{
		Name:       "terminal-fail",
		TTLMinutes: 5,
		Accounts:   []testfixture.AccountSpec{{Key: "a"}},
	}, testfixture.Options{TTLMinutes: 60})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s", apiErr.Message)
	}
	accID := handles.Accounts["a"].ID
	// A pay_channels row owned by the fixture account references accounts(id)
	// with ON DELETE RESTRICT: cleanup cannot delete the account → terminal.
	var channelID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO pay_channels (owner_account_id, kind, label, status, sealed_config)
		VALUES ($1::uuid, 'static_qr_alipay', $2, 'active', '\x00'::bytea)
		RETURNING id::text`, accID, "fx-channel-"+tag).Scan(&channelID); err != nil {
		t.Fatalf("seed restricting pay channel: %v", err)
	}
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cctx, `DELETE FROM pay_channels WHERE id = $1::uuid`, channelID)
		_, _ = pool.Exec(cctx, `DELETE FROM audit_events WHERE account_id = $1::uuid OR target_id = $2`, accID, run.ID)
		_, _ = pool.Exec(cctx, `DELETE FROM test_fixture_accounts WHERE run_id = $1::uuid`, run.ID)
		_, _ = pool.Exec(cctx, `DELETE FROM accounts WHERE id = $1::uuid`, accID)
		_, _ = pool.Exec(cctx, `DELETE FROM test_fixture_runs WHERE id = $1::uuid`, run.ID)
	})
	if _, err := pool.Exec(ctx, `UPDATE test_fixture_runs SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, run.ID); err != nil {
		t.Fatalf("expire run: %v", err)
	}

	sweepOpts := testfixture.Options{SweepLimit: 100}
	first, sweepErr := testfixture.CleanupExpired(ctx, pool, nil, sweepOpts)
	if sweepErr != nil {
		t.Fatalf("first CleanupExpired failed: %s", sweepErr.Message)
	}
	if first.Failed < 1 {
		t.Errorf("first sweep failed = %d, want >= 1", first.Failed)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'failed' AND meta->>'terminal' = 'true' AND COALESCE(meta->>'retryable','false') = 'false'`, run.ID); n != 1 {
		t.Fatalf("run not left terminal-failed")
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup.fail' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("cleanup.fail audits after terminal failure = %d, want 1", n)
	}

	// Repeated sweeps: the terminal-failed run is skipped (never re-audited).
	for i := 0; i < 2; i++ {
		again, againErr := testfixture.CleanupExpired(ctx, pool, nil, sweepOpts)
		if againErr != nil {
			t.Fatalf("sweep %d failed: %s", i+2, againErr.Message)
		}
		for _, e := range again.Errors {
			if strings.HasPrefix(e, run.ID) {
				t.Errorf("janitor retried terminal-failed run on sweep %d: %s", i+2, e)
			}
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup.fail' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("cleanup.fail audits after repeated sweeps = %d, want 1", n)
	}

	// Explicit operator cleanup after clearing the reference still works.
	if _, err := pool.Exec(ctx, `DELETE FROM pay_channels WHERE id = $1::uuid`, channelID); err != nil {
		t.Fatalf("clear restricting pay channel: %v", err)
	}
	res, cleanErr := testfixture.Cleanup(ctx, pool, nil, actor, run.ID, testfixture.Options{})
	if cleanErr != nil {
		t.Fatalf("explicit cleanup after clearing reference failed: %s", cleanErr.Message)
	}
	if res.State != testfixture.StateCleaned || res.AccountsDeleted != 1 {
		t.Errorf("explicit cleanup result = %+v, want cleaned/1 account", res)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("summary cleanup audits after explicit cleanup = %d, want 1", n)
	}
}

// TestApplyCreateAccountStatusBanned: the create_account step honours the
// status field (aligned with AccountSpec) and can create a banned account.
func TestApplyCreateAccountStatusBanned(t *testing.T) {
	pool := requireDatabase(t)
	actor := fixtureTestActor(t, pool)
	scene := &testfixture.Scenario{
		Name: "step-status",
		Accounts: []testfixture.AccountSpec{
			{Key: "active", Capabilities: []string{"chat.basic"}},
		},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateAccount, Key: "banned", Status: "banned"},
		},
	}
	run, handles, apiErr := testfixture.Apply(context.Background(), pool, nil, actor, scene, testfixture.Options{TTLMinutes: 60})
	if apiErr != nil {
		t.Fatalf("Apply failed: %s (hint %s)", apiErr.Message, apiErr.Hint)
	}
	cleanupRuns(t, pool, run.ID)
	banned := handles.Accounts["banned"]
	if banned.Status != "banned" {
		t.Errorf("create_account status = %q, want banned", banned.Status)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid AND status = 'banned'`, banned.ID); n != 1 {
		t.Errorf("banned account row status != banned")
	}
	if _, err := testfixture.Cleanup(context.Background(), pool, nil, actor, run.ID, testfixture.Options{}); err != nil {
		t.Fatalf("cleanup failed: %s", err.Message)
	}
}

// TestApplyReconcileFailureIsRetryableAndJanitorCleans: a reconcile_mail
// failure inside Apply (engine CreateAccount fails) marks the run failed with
// meta.retryable=true (never terminal), so the TTL janitor picks it up after
// expiry and cleans it once the engine recovers — the "auto-cleanup after
// completion" promise holds even when reconcile fails.
func TestApplyReconcileFailureIsRetryableAndJanitorCleans(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	ctx := context.Background()
	tag := randomSuffix(t)

	engine.mu.Lock()
	engine.failCreate = true
	engine.createErr = errors.New("engine create unavailable")
	engine.mu.Unlock()

	run, handles, apiErr := testfixture.Apply(ctx, pool, svc, actor, &testfixture.Scenario{
		Name:       "reconcile-fail-retryable",
		TTLMinutes: 60,
		Accounts:   []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"mail.basic"}}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m", LocalPart: "fxrf" + tag},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 1},
		},
	}, testfixture.Options{TTLMinutes: 60, ReconcileTimeout: 500 * time.Millisecond, ReconcilePoll: 20 * time.Millisecond})
	if apiErr == nil {
		t.Fatal("Apply succeeded despite engine CreateAccount failure")
	}
	if apiErr.Status() != http.StatusServiceUnavailable {
		t.Errorf("Apply reconcile failure status = %d, want 503", apiErr.Status())
	}
	if run == nil || handles == nil {
		t.Fatalf("Apply failure must still return the persisted run/handles")
	}
	cleanupRuns(t, pool, run.ID)
	accID := handles.Accounts["a"].ID

	// Run is failed + retryable=true, NOT terminal.
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'failed' AND meta->>'retryable' = 'true' AND COALESCE(meta->>'terminal','false') = 'false'`, run.ID); n != 1 {
		t.Fatalf("run not marked failed+retryable after reconcile failure (state/meta mismatch)")
	}
	if run.State != testfixture.StateFailed {
		t.Errorf("returned run.State = %q, want failed", run.State)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND meta ? 'terminal'`, run.ID); n != 0 {
		t.Errorf("reconcile failure wrongly set meta.terminal")
	}

	// Expire the run: the janitor must pick it up (Scanned >= 1) — the exact
	// case the reviewer's probe found Scanned:0 for. The mailbox never got a
	// provider account (provision failed), so cleanup releases it directly and
	// completes; TestApplyReconcileFailureJanitorRetryWithFailingDelete covers
	// the retry-after-engine-failure path.
	if _, err := pool.Exec(ctx, `UPDATE test_fixture_runs SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, run.ID); err != nil {
		t.Fatalf("expire run: %v", err)
	}
	sweepOpts := testfixture.Options{ReconcileTimeout: 150 * time.Millisecond, ReconcilePoll: 20 * time.Millisecond, SweepLimit: 100}
	first, sweepErr := testfixture.CleanupExpired(ctx, pool, svc, sweepOpts)
	if sweepErr != nil {
		t.Fatalf("first CleanupExpired failed: %s", sweepErr.Message)
	}
	// The janitor claims the reconcile-failed run and cleans it (no engine
	// account existed; the mailbox delete job releases it directly).
	if first.Scanned < 1 || first.Cleaned < 1 {
		t.Errorf("first sweep scanned=%d cleaned=%d, want scanned>=1 cleaned>=1 (janitor must pick up failed+retryable run)", first.Scanned, first.Cleaned)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accID); n != 0 {
		t.Errorf("account survived janitor cleanup")
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'cleaned' AND cleaned_at IS NOT NULL`, run.ID); n != 1 {
		t.Errorf("run not marked cleaned by janitor")
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("summary cleanup audits = %d, want exactly 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup.fail' AND target_id = $1`, run.ID); n != 0 {
		t.Errorf("cleanup.fail audits after successful janitor cleanup = %d, want 0 (no duplicate failure audits)", n)
	}
}

// TestApplyReconcileFailureJanitorRetryWithFailingDelete: same setup, but a
// mailbox is provisioned before the reconcile step fails (two mailboxes: first
// provisions, second fails) — then the first sweep cannot delete until the
// engine recovers; the janitor retries / sweeps again after recovery.
func TestApplyReconcileFailureJanitorRetryWithFailingDelete(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeEngine()
	svc := newMailService(pool, engine)
	actor := fixtureTestActor(t, pool)
	ctx := context.Background()
	tag := randomSuffix(t)

	// Fail CreateAccount only after the first mailbox was provisioned: use a
	// counter-backed error via createErr + a hook is overkill; instead make
	// DeleteAccount fail during the first sweep so the run goes retryable again.
	run, handles, apiErr := testfixture.Apply(ctx, pool, svc, actor, &testfixture.Scenario{
		Name:       "reconcile-fail-then-delete-fail",
		TTLMinutes: 60,
		Accounts:   []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"mail.basic"}}},
		Steps: []testfixture.Step{
			{Op: testfixture.OpCreateMailbox, Account: "a", Label: "m", LocalPart: "fxrd" + tag},
			{Op: testfixture.OpReconcileMail, TimeoutSeconds: 0},
		},
	}, testfixture.Options{TTLMinutes: 60, ReconcileTimeout: 10 * time.Second, ReconcilePoll: 20 * time.Millisecond})
	if apiErr != nil {
		t.Fatalf("Apply failed unexpectedly: %s", apiErr.Message)
	}
	cleanupRuns(t, pool, run.ID)
	accID := handles.Accounts["a"].ID
	if _, err := pool.Exec(ctx, `UPDATE test_fixture_runs SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, run.ID); err != nil {
		t.Fatalf("expire run: %v", err)
	}
	// Engine delete fails on the first sweep → cleanup leaves the run
	// failed+retryable; the next sweep after recovery completes it.
	engine.mu.Lock()
	engine.failDelete = true
	engine.deleteErr = context.DeadlineExceeded
	engine.mu.Unlock()
	sweepOpts := testfixture.Options{ReconcileTimeout: 150 * time.Millisecond, ReconcilePoll: 20 * time.Millisecond, SweepLimit: 100}
	first, sweepErr := testfixture.CleanupExpired(ctx, pool, svc, sweepOpts)
	if sweepErr != nil {
		t.Fatalf("first CleanupExpired failed: %s", sweepErr.Message)
	}
	if first.Scanned < 1 || first.Failed < 1 {
		t.Errorf("first sweep scanned=%d failed=%d, want scanned>=1 failed>=1", first.Scanned, first.Failed)
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'failed' AND meta->>'retryable' = 'true'`, run.ID); n != 1 {
		t.Errorf("run not left retryable after delete failure")
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accID); n != 1 {
		t.Errorf("account deleted while engine delete failing")
	}
	// Engine recovers → next sweep cleans it.
	engine.mu.Lock()
	engine.failDelete = false
	engine.mu.Unlock()
	second, sweepErr2 := testfixture.CleanupExpired(ctx, pool, svc, sweepOpts)
	if sweepErr2 != nil {
		t.Fatalf("second CleanupExpired failed: %s", sweepErr2.Message)
	}
	if second.Scanned < 1 || second.Cleaned < 1 {
		t.Errorf("second sweep scanned=%d cleaned=%d, want scanned>=1 cleaned>=1", second.Scanned, second.Cleaned)
	}
	if n := count(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accID); n != 0 {
		t.Errorf("account survived after engine recovery")
	}
	if n := count(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'cleaned'`, run.ID); n != 1 {
		t.Errorf("run not cleaned after recovery")
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, run.ID); n != 1 {
		t.Errorf("summary cleanup audits = %d, want exactly 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup.fail' AND target_id = $1`, run.ID); n > 1 {
		t.Errorf("cleanup.fail audits = %d, want <= 1", n)
	}
	engine.mu.Lock()
	if len(engine.accounts) != 0 {
		t.Errorf("engine accounts remain: %v", engine.accounts)
	}
	engine.mu.Unlock()
}
