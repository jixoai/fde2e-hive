package httpapi_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	serveroidc "github.com/jixoai/fde2e-hive/server/internal/oidc"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const defaultTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

func testDatabaseURL() string {
	if v := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL")); v != "" {
		return v
	}
	return defaultTestDatabaseURL
}

// requireDatabase connects to the isolated Go dev database and migrates it.
// When the default database is unreachable the DB tests skip; an explicit
// TEST_DATABASE_URL makes unreachability fatal.
func requireDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := testDatabaseURL()
	explicit := os.Getenv("TEST_DATABASE_URL") != ""

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 6, ApplicationName: "hive-httpapi-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("DB integration tests skipped: cannot reach %s (%v); set TEST_DATABASE_URL to run them", url, err)
	}
	t.Cleanup(pool.Close)

	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

type testEnv struct {
	server *httptest.Server
	client *http.Client
	pool   *pgxpool.Pool
	// oidc is set by helpers that enable the OIDC provider (chat exchange
	// tests need provider.Crypto to mint opaque access-token material).
	oidc *serveroidc.Provider
	// urlToken, when set, is injected as X-Hive-Token on every request sent
	// through do/doHost (URL-token identity per request; no cookie/session).
	urlToken string
}

func newTestEnv(t *testing.T, pool *pgxpool.Pool, mutate func(*httpapi.Config)) *testEnv {
	t.Helper()
	cfg := httpapi.Config{
		Addr:              "127.0.0.1:0",
		ReadHeaderTimeout: time.Second,
		Version:           "test",
		SessionTTL:        time.Hour,
		CookieSecure:      false, // httptest serves plain http, like local dev
		// Attachment tokens are deterministically derived from AUTH_SECRET
		// (change feat-agent-default-quick-access); tests that need an
		// unconfigured secret clear it in mutate.
		AuthSecret: testAuthSecret,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	var logWriter io.Writer = io.Discard
	if os.Getenv("HIVE_TEST_LOG") != "" {
		logWriter = os.Stderr
	}
	logger := slog.New(slog.NewTextHandler(logWriter, nil))
	server := httptest.NewServer(httpapi.NewHandler(cfg, pool, logger))
	t.Cleanup(server.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	return &testEnv{
		server: server,
		client: &http.Client{Jar: jar, Timeout: 15 * time.Second},
		pool:   pool,
		oidc:   cfg.OIDC,
	}
}

type httpResult struct {
	status int
	header http.Header
	body   []byte
}

func (e *testEnv) do(t *testing.T, method, path, body string, headers map[string]string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if e.urlToken != "" && req.Header.Get("X-Hive-Token") == "" {
		req.Header.Set("X-Hive-Token", e.urlToken)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func (e *testEnv) login(t *testing.T, username, password string) httpResult {
	t.Helper()
	return e.loginAs(t, username, password, "")
}

// loginAs keeps the legacy signature for existing call sites; unified login
// ignores the loginType value (the field is no longer part of the contract).
func (e *testEnv) loginAs(t *testing.T, username, password, _ string) httpResult {
	t.Helper()
	return e.do(t, http.MethodPost, "/api/auth/login",
		fmt.Sprintf(`{"identifier":%q,"password":%q}`, username, password),
		map[string]string{"User-Agent": "hive-httpapi-test/1.0"})
}

func decode(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode JSON %q: %v", string(body), err)
	}
	return out
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("read random: %v", err)
	}
	return hex.EncodeToString(buf)
}

type accountSeed struct {
	Username            string
	Password            string
	Kind                string // legacy test alias: user→external human; personal/sub→internal human
	ParentID            string // legacy, ignored (sub-account model removed)
	Realm               string // internal | external (overrides Kind)
	ActorKind           string // human | agent
	Status              string
	MustChangePassword  bool
	CredentialExpiresAt *time.Time
}

func seedAccount(t *testing.T, pool *pgxpool.Pool, seed accountSeed) string {
	t.Helper()
	ctx := context.Background()
	if seed.Password == "" {
		seed.Password = "seed password 123"
	}
	if seed.Status == "" {
		seed.Status = "active"
	}
	realm := seed.Realm
	actorKind := seed.ActorKind
	if realm == "" {
		switch seed.Kind {
		case "user":
			realm = "external"
		case "sub":
			realm = "external"
		default:
			realm = "internal"
		}
	}
	if actorKind == "" {
		actorKind = "human"
	}
	hash, err := auth.HashPassword(seed.Password)
	if err != nil {
		t.Fatalf("hash seed password: %v", err)
	}
	var expires any
	if seed.CredentialExpiresAt != nil {
		expires = *seed.CredentialExpiresAt
	}
	var id string
	err = pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status,
		                      must_change_password, created_via)
		VALUES ($1, $1, $2, $3, 'user', $4, $5, 'internal')
		RETURNING id::text`,
		seed.Username, realm, actorKind, seed.Status, seed.MustChangePassword,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert seed account %s: %v", seed.Username, err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO credentials (account_id, provider, password_hash, expires_at)
		VALUES ($1::uuid, 'password', $2, $3::timestamptz)`, id, hash, expires); err != nil {
		t.Fatalf("insert seed credential: %v", err)
	}
	cleanupAccount(t, pool, id)
	return id
}

func cleanupAccount(t *testing.T, pool *pgxpool.Pool, accountID string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx,
			`DELETE FROM audit_events WHERE account_id = $1::uuid OR target_id = $1::text`, accountID); err != nil {
			t.Logf("cleanup audit rows for %s: %v", accountID, err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM accounts WHERE id = $1::uuid`, accountID); err != nil {
			t.Logf("cleanup account %s: %v", accountID, err)
		}
	})
}

// seedExternalChatAccount seeds an external customer with the customer-default
// template capability (chat.basic) so Chat OIDC exchange/usage paths exercise
// an authorized customer after the account-domains migration.
func seedExternalChatAccount(t *testing.T, pool *pgxpool.Pool, seed accountSeed) string {
	t.Helper()
	if seed.Realm == "" {
		seed.Realm = "external"
	}
	if seed.Kind != "" && seed.Realm == "external" {
		seed.Kind = ""
	}
	id := seedAccount(t, pool, seed)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'chat.basic', 'template')
		ON CONFLICT (account_id, capability_slug) DO NOTHING`, id); err != nil {
		t.Fatalf("grant chat.basic to %s: %v", seed.Username, err)
	}
	return id
}

func seedCapabilityDefinition(t *testing.T, pool *pgxpool.Pool, slug, name, group string) {
	t.Helper()
	ctx := context.Background()
	// Definitions reference capability_groups (0003); test groups are upserted.
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_groups (key, name, sort_order) VALUES ($1, $1, 999)
		ON CONFLICT (key) DO NOTHING`, group); err != nil {
		t.Fatalf("insert capability group %s: %v", group, err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_definitions (slug, name, description, group_key, realm_scope)
		VALUES ($1, $2, $3, $4, 'both')
		ON CONFLICT (slug) DO NOTHING`, slug, name, name+" 说明", group); err != nil {
		t.Fatalf("insert capability definition %s: %v", slug, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// Grants reference the definition with ON DELETE RESTRICT and may be
		// removed later (account cascade), so drop grants first.
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM capability_grants WHERE capability_slug = $1`, slug)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM org_capability_grants WHERE capability_slug = $1`, slug)
		if _, err := pool.Exec(cleanupCtx, `DELETE FROM capability_definitions WHERE slug = $1`, slug); err != nil {
			t.Logf("cleanup capability definition %s: %v", slug, err)
		}
	})
}

// defaultModuleCapabilities mirrors migration 0035's backfill of the
// self-service module capabilities for pre-existing accounts.
var defaultModuleCapabilities = []string{
	"tunnels:read", "tunnels:write", "tunnels:release",
	"webrtc:read", "webrtc:issue",
	"dive:read", "dive:write",
	"models:read", "models:write",
	"tokenapi:read", "tokenapi:write", "tokenapi:reveal",
}

// grantDefaultModuleCapabilities grants the 0034 backfill set to one account.
func grantDefaultModuleCapabilities(t *testing.T, pool *pgxpool.Pool, accountID string) {
	t.Helper()
	for _, slug := range defaultModuleCapabilities {
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO capability_grants (account_id, capability_slug, source)
			VALUES ($1::uuid, $2, 'plan')
			ON CONFLICT (account_id, capability_slug) DO NOTHING`, accountID, slug); err != nil {
			t.Fatalf("grant default capability %s: %v", slug, err)
		}
	}
}

// seedAccountWithDefaults seeds an account with the 0035 module capabilities so
// module API tests exercise the ordinary pre-upgrade account path.
func seedAccountWithDefaults(t *testing.T, pool *pgxpool.Pool, seed accountSeed) string {
	t.Helper()
	id := seedAccount(t, pool, seed)
	grantDefaultModuleCapabilities(t, pool, id)
	return id
}

func grantCapability(t *testing.T, pool *pgxpool.Pool, accountID, slug string, expires *time.Time) {
	t.Helper()
	var expiresAny any
	if expires != nil {
		expiresAny = *expires
	}
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source, expires_at)
		VALUES ($1::uuid, $2, 'manual', $3::timestamptz)`, accountID, slug, expiresAny); err != nil {
		t.Fatalf("grant %s: %v", slug, err)
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return n
}

func loginOK(t *testing.T, env *testEnv, username, password string) map[string]any {
	t.Helper()
	res := env.login(t, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("login status = %d, body %s", res.status, res.body)
	}
	// 管理端测试辅助：internal admin 浏览器登录后，生产由 accounts 登录再经
	// POST /api/auth/sso/exchange 换取 hive host-only 会话；这里把该账号刚建立的
	// 测试会话的 audience 置为 hive，等价于已完成 SSO 换取（专用 SSO/audience
	// 负例测试使用 env.login 原始会话，不经此提升）。
	var role, realm, actorKind string
	if err := env.pool.QueryRow(context.Background(), `
		SELECT role, realm, actor_kind FROM accounts WHERE username = $1`, username).
		Scan(&role, &realm, &actorKind); err == nil && role == "admin" && realm == "internal" && actorKind == "human" {
		promoteAdminSessionAudience(t, env.pool, username)
	}
	return decode(t, res.body)
}

// promoteAdminSessionAudience mirrors the accounts-login -> SSO-exchange step
// for tests that log in an internal admin with env.login directly.
func promoteAdminSessionAudience(t *testing.T, pool *pgxpool.Pool, username string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE sessions SET audience = 'hive' WHERE account_id = (SELECT id FROM accounts WHERE username = $1)`,
		username); err != nil {
		t.Fatalf("promote admin session audience for %s: %v", username, err)
	}
}

func sessionCookie(t *testing.T, env *testEnv, username, password string) string {
	t.Helper()
	cookies := env.client.Jar.Cookies(serverURL(t, env))
	for _, c := range cookies {
		if c.Name == session.CookieName {
			return c.Value
		}
	}
	t.Fatalf("no %s cookie after login", session.CookieName)
	return ""
}

func serverURL(t *testing.T, env *testEnv) *url.URL {
	t.Helper()
	u, err := url.Parse(env.server.URL)
	if err != nil {
		t.Fatalf("parse test server url %s: %v", env.server.URL, err)
	}
	return u
}
