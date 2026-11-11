package httpapi_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Resources slice contract tests (domains / tunnels / TURN). They run against
// the isolated Go dev database and clean up through seedAccount's cascade.

func promoteToAdmin(t *testing.T, pool *pgxpool.Pool, accountID string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("promote account %s to admin: %v", accountID, err)
	}
}

func objectField(t *testing.T, object map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := object[key].(map[string]any)
	if !ok {
		t.Fatalf("field %q is not an object: %v", key, object)
	}
	return value
}

func stringField(t *testing.T, object map[string]any, key string) string {
	t.Helper()
	value, ok := object[key].(string)
	if !ok {
		t.Fatalf("field %q is not a string: %v", key, object)
	}
	return value
}

func numberField(t *testing.T, object map[string]any, key string) float64 {
	t.Helper()
	value, ok := object[key].(float64)
	if !ok {
		t.Fatalf("field %q is not a number: %v", key, object)
	}
	return value
}

func itemsField(t *testing.T, body []byte) []any {
	t.Helper()
	items, ok := decode(t, body)["items"].([]any)
	if !ok {
		t.Fatalf("response has no items array: %s", body)
	}
	return items
}

func resourceSettingsEnv(t *testing.T) {
	t.Helper()
	t.Setenv("FRPS_SUBDOMAIN_HOST", "site.fde2e.com")
	t.Setenv("DOMAIN_COOLDOWN_DAYS", "30")
	t.Setenv("TARGET_MAX_LENGTH", "255")
	t.Setenv("TUNNEL_MAX_ACTIVE_CHANNELS", "5")
	t.Setenv("TUNNEL_DAILY_CREATE_LIMIT", "10")
	t.Setenv("TUNNEL_DEFAULT_EXPIRES_DAYS", "30")
	t.Setenv("TUNNEL_FRPS_SERVER_ADDR", "tunnel.fde2e.com")
	t.Setenv("TUNNEL_FRPS_SERVER_PORT", "13790")
	t.Setenv("TUNNEL_FRPS_TLS", "true")
	t.Setenv("TUNNEL_DEFAULT_TARGET_HOST", "127.0.0.1")
	t.Setenv("TUNNEL_DEFAULT_TARGET_PORT", "8788")
}

// TestResourcesAuthAndScope covers the fail-closed session gate and the
// admin-only widening rules (all=true / userId) for both list endpoints.
func TestResourcesAuthAndScope(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)

	anonymous := newTestEnv(t, pool, nil)
	for _, path := range []string{"/api/domains", "/api/tunnels", "/api/domains/options", "/api/tunnels/options", "/api/webrtc/ice", "/api/webrtc/usage"} {
		res := anonymous.do(t, http.MethodGet, path, "", nil)
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s without session status = %d, want 401 (body %s)", path, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != apierrCodeUnauthenticated {
			t.Errorf("%s code = %v, want E_UNAUTHENTICATED", path, code)
		}
	}

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "r" + suffix
	password := "resources scope password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	for _, path := range []string{
		"/api/domains?page=1&pageSize=20&all=true",
		"/api/tunnels?page=1&pageSize=20&all=true",
		fmt.Sprintf("/api/domains?page=1&pageSize=20&userId=%s", accountID),
		fmt.Sprintf("/api/tunnels?page=1&pageSize=20&userId=%s", accountID),
	} {
		res := env.do(t, http.MethodGet, path, "", nil)
		if res.status != http.StatusForbidden {
			t.Errorf("%s status = %d, want 403 (body %s)", path, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_FORBIDDEN" {
			t.Errorf("%s code = %v, want E_FORBIDDEN", path, code)
		}
	}

	if res := env.do(t, http.MethodGet, "/api/domains?page=1&pageSize=20&status=bogus", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("invalid domain status = %d, want 400 (body %s)", res.status, res.body)
	}
	if res := env.do(t, http.MethodGet, "/api/tunnels?page=1&pageSize=20&status=bogus", "", nil); res.status != http.StatusBadRequest {
		t.Errorf("invalid tunnel status = %d, want 400 (body %s)", res.status, res.body)
	}

	adminName := "a" + suffix
	adminPassword := "resources admin password 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: adminPassword})
	promoteToAdmin(t, pool, adminID)
	loginOK(t, env, adminName, adminPassword)

	all := env.do(t, http.MethodGet, "/api/domains?page=1&pageSize=5&all=true", "", nil)
	if all.status != http.StatusOK {
		t.Fatalf("admin all=true status = %d, body %s", all.status, all.body)
	}
	allTunnels := env.do(t, http.MethodGet, "/api/tunnels?page=1&pageSize=5&all=true", "", nil)
	if allTunnels.status != http.StatusOK {
		t.Fatalf("admin tunnels all=true status = %d, body %s", allTunnels.status, allTunnels.body)
	}
}

// TestResourcesDomainLifecycle covers options, upstream apply, duplicate
// conflict, release + cooldown and the fail-closed audit write.
func TestResourcesDomainLifecycle(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "d" + suffix
	password := "domain lifecycle password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	options := env.do(t, http.MethodGet, "/api/domains/options", "", nil)
	if options.status != http.StatusOK {
		t.Fatalf("domain options status = %d, body %s", options.status, options.body)
	}
	optionsBody := decode(t, options.body)
	if optionsBody["siteDomain"] != "site.fde2e.com" {
		t.Errorf("siteDomain = %v", optionsBody["siteDomain"])
	}
	if optionsBody["cooldownDays"] != float64(30) || optionsBody["maxTargetLength"] != float64(255) {
		t.Errorf("options numbers = %v", optionsBody)
	}
	if optionsBody["username"] != username {
		t.Errorf("options username = %v, want %s", optionsBody["username"], username)
	}
	slugs, ok := optionsBody["serviceSlugs"].([]any)
	if !ok || len(slugs) == 0 {
		t.Fatalf("serviceSlugs missing: %s", options.body)
	}
	if optionsBody["example"] != fmt.Sprintf("app-%s.site.fde2e.com", username) {
		t.Errorf("example = %v", optionsBody["example"])
	}

	applyBody := fmt.Sprintf(`{"serviceSlug":"app","targetKind":"upstream","target":"https://example.com/app"}`)
	applied := env.do(t, http.MethodPost, "/api/domains", applyBody, nil)
	if applied.status != http.StatusOK {
		t.Fatalf("apply status = %d, body %s", applied.status, applied.body)
	}
	domain := objectField(t, decode(t, applied.body), "domain")
	domainID := stringField(t, domain, "id")
	wantFqdn := fmt.Sprintf("app-%s.site.fde2e.com", username)
	if domain["fqdn"] != wantFqdn || domain["url"] != "https://"+wantFqdn {
		t.Errorf("domain fqdn/url = %v/%v", domain["fqdn"], domain["url"])
	}
	if domain["userId"] != accountID || domain["username"] != username {
		t.Errorf("domain owner = %v/%v", domain["userId"], domain["username"])
	}
	if domain["serviceSlug"] != "app" || domain["targetKind"] != "upstream" || domain["target"] != "https://example.com/app" {
		t.Errorf("domain fields = %v", domain)
	}
	if domain["status"] != "active" || domain["releasedAt"] != nil || domain["cooldownUntil"] != nil {
		t.Errorf("new domain state = %v", domain)
	}
	if _, err := time.Parse(time.RFC3339Nano, stringField(t, domain, "createdAt")); err != nil {
		t.Errorf("createdAt is not RFC3339: %v", err)
	}

	var auditCount int
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_events
		WHERE account_id = $1::uuid AND event_type = 'domain.apply' AND target_id = $2`,
		accountID, domainID).Scan(&auditCount); err != nil {
		t.Fatalf("count domain.apply audit: %v", err)
	}
	if auditCount != 1 {
		t.Errorf("domain.apply audits = %d, want 1", auditCount)
	}

	// Duplicate (same service) is a 409; a missing upstream target is a 400.
	if duplicate := env.do(t, http.MethodPost, "/api/domains", applyBody, nil); duplicate.status != http.StatusConflict {
		t.Errorf("duplicate apply status = %d, want 409 (body %s)", duplicate.status, duplicate.body)
	}
	missingTarget := env.do(t, http.MethodPost, "/api/domains",
		`{"serviceSlug":"web","targetKind":"upstream","target":""}`, nil)
	if missingTarget.status != http.StatusBadRequest {
		t.Errorf("missing upstream target status = %d, want 400 (body %s)", missingTarget.status, missingTarget.body)
	}
	badSlug := env.do(t, http.MethodPost, "/api/domains",
		`{"serviceSlug":"nope","targetKind":"upstream","target":"https://example.com"}`, nil)
	if badSlug.status != http.StatusBadRequest {
		t.Errorf("bad service slug status = %d, want 400 (body %s)", badSlug.status, badSlug.body)
	}
	badTarget := env.do(t, http.MethodPost, "/api/domains",
		`{"serviceSlug":"web","targetKind":"upstream","target":"ftp://example.com"}`, nil)
	if badTarget.status != http.StatusBadRequest {
		t.Errorf("bad target status = %d, want 400 (body %s)", badTarget.status, badTarget.body)
	}

	released := env.do(t, http.MethodPost, "/api/domains/"+domainID+"/release", "", nil)
	if released.status != http.StatusOK {
		t.Fatalf("release status = %d, body %s", released.status, released.body)
	}
	releasedBody := decode(t, released.body)
	if releasedBody["ok"] != true {
		t.Errorf("release ok = %v", releasedBody["ok"])
	}
	releasedDomain := objectField(t, releasedBody, "domain")
	if releasedDomain["status"] != "released" {
		t.Errorf("released status = %v", releasedDomain["status"])
	}
	releasedAt, err := time.Parse(time.RFC3339Nano, stringField(t, releasedDomain, "releasedAt"))
	if err != nil {
		t.Fatalf("releasedAt is not RFC3339: %v", err)
	}
	cooldownUntil, err := time.Parse(time.RFC3339Nano, stringField(t, releasedDomain, "cooldownUntil"))
	if err != nil {
		t.Fatalf("cooldownUntil is not RFC3339: %v", err)
	}
	if cooldownUntil.Sub(releasedAt) < 29*24*time.Hour {
		t.Errorf("cooldown = %v, want ~30 days", cooldownUntil.Sub(releasedAt))
	}

	if again := env.do(t, http.MethodPost, "/api/domains/"+domainID+"/release", "", nil); again.status != http.StatusConflict {
		t.Errorf("second release status = %d, want 409 (body %s)", again.status, again.body)
	}
	if reapply := env.do(t, http.MethodPost, "/api/domains", applyBody, nil); reapply.status != http.StatusConflict {
		t.Errorf("re-apply during cooldown status = %d, want 409 (body %s)", reapply.status, reapply.body)
	}

	// List scoping and status filters.
	activeList := env.do(t, http.MethodGet, "/api/domains?page=1&pageSize=20&status=active", "", nil)
	if activeList.status != http.StatusOK || len(itemsField(t, activeList.body)) != 0 {
		t.Errorf("active list = %d %s", activeList.status, activeList.body)
	}
	releasedList := env.do(t, http.MethodGet, "/api/domains?page=1&pageSize=20&status=released", "", nil)
	if releasedList.status != http.StatusOK || len(itemsField(t, releasedList.body)) != 1 {
		t.Errorf("released list = %d %s", releasedList.status, releasedList.body)
	}
	allList := env.do(t, http.MethodGet, "/api/domains?page=1&pageSize=20", "", nil)
	if allList.status != http.StatusOK || len(itemsField(t, allList.body)) != 1 {
		t.Errorf("default list = %d %s", allList.status, allList.body)
	}
}

// TestResourcesDomainChannelDerived verifies the Go baseline semantic: channel
// domains have no stored target and require a live same-name tunnel.
func TestResourcesDomainChannelDerived(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "c" + suffix
	password := "channel domain password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	// Without the same-name tunnel the request is a state conflict.
	missing := env.do(t, http.MethodPost, "/api/domains",
		`{"serviceSlug":"app","targetKind":"channel","target":""}`, nil)
	if missing.status != http.StatusConflict {
		t.Fatalf("channel without tunnel status = %d, want 409 (body %s)", missing.status, missing.body)
	}

	created := env.do(t, http.MethodPost, "/api/tunnels", `{"serviceSlug":"app"}`, nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create tunnel status = %d, body %s", created.status, created.body)
	}

	applied := env.do(t, http.MethodPost, "/api/domains",
		`{"serviceSlug":"app","targetKind":"channel","target":""}`, nil)
	if applied.status != http.StatusOK {
		t.Fatalf("channel apply status = %d, body %s", applied.status, applied.body)
	}
	domain := objectField(t, decode(t, applied.body), "domain")
	wantTarget := fmt.Sprintf("https://app-%s.site.fde2e.com", username)
	if domain["target"] != wantTarget {
		t.Errorf("derived channel target = %v, want %s", domain["target"], wantTarget)
	}
	if domain["targetKind"] != "channel" {
		t.Errorf("targetKind = %v", domain["targetKind"])
	}
}

// TestResourcesTunnelQuotaAndRevoke covers the create response (one-shot
// token + frpc TOML), quota enforcement and idempotent revoke.
func TestResourcesTunnelQuotaAndRevoke(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TUNNEL_MAX_ACTIVE_CHANNELS", "1")
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "t" + suffix
	password := "tunnel quota password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	options := env.do(t, http.MethodGet, "/api/tunnels/options", "", nil)
	if options.status != http.StatusOK {
		t.Fatalf("tunnel options status = %d, body %s", options.status, options.body)
	}
	optionsBody := decode(t, options.body)
	if optionsBody["maxActiveChannels"] != float64(1) || optionsBody["dailyCreateLimit"] != float64(10) ||
		optionsBody["expiresDays"] != float64(30) {
		t.Errorf("tunnel options = %v", optionsBody)
	}
	frps := objectField(t, optionsBody, "frps")
	if frps["serverAddr"] != "tunnel.fde2e.com" || frps["serverPort"] != float64(13790) || frps["tls"] != true {
		t.Errorf("frps options = %v", frps)
	}
	defaultTarget := objectField(t, optionsBody, "defaultTarget")
	if defaultTarget["host"] != "127.0.0.1" || defaultTarget["port"] != float64(8788) {
		t.Errorf("defaultTarget = %v", defaultTarget)
	}

	created := env.do(t, http.MethodPost, "/api/tunnels", `{"serviceSlug":"app"}`, nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create tunnel status = %d, body %s", created.status, created.body)
	}
	createdBody := decode(t, created.body)
	channel := objectField(t, createdBody, "channel")
	channelID := stringField(t, channel, "id")
	token := stringField(t, createdBody, "token")
	if len(token) < 40 {
		t.Errorf("token length = %d, want a 256-bit token", len(token))
	}
	wantFqdn := fmt.Sprintf("app-%s.site.fde2e.com", username)
	if channel["fqdn"] != wantFqdn || channel["url"] != "https://"+wantFqdn {
		t.Errorf("channel fqdn/url = %v/%v", channel["fqdn"], channel["url"])
	}
	if channel["serviceSlug"] != "app" || channel["subdomain"] != fmt.Sprintf("app-%s", username) {
		t.Errorf("channel slug/subdomain = %v/%v", channel["serviceSlug"], channel["subdomain"])
	}
	if channel["userId"] != accountID || channel["username"] != username || channel["status"] != "active" {
		t.Errorf("channel owner/status = %v", channel)
	}
	if channel["proxyName"] != "tunnel-"+channelID {
		t.Errorf("proxyName = %v", channel["proxyName"])
	}
	frpc := objectField(t, channel, "frpc")
	if frpc["customDomain"] != wantFqdn || frpc["subdomainHost"] != "site.fde2e.com" ||
		frpc["serverAddr"] != "tunnel.fde2e.com" || frpc["serverPort"] != float64(13790) ||
		frpc["tls"] != true || frpc["targetHost"] != "127.0.0.1" || frpc["targetPort"] != float64(8788) {
		t.Errorf("frpc = %v", frpc)
	}
	if _, exists := frpc["token"]; exists {
		t.Errorf("frpc carries a token field: %v", frpc)
	}

	frpcToml := stringField(t, createdBody, "frpcToml")
	for _, want := range []string{
		`serverAddr = "tunnel.fde2e.com"`,
		"serverPort = 13790",
		"transport.tls.enable = true",
		"metadatas.channelId = \"" + channelID + "\"",
		"metadatas.channelToken = \"" + token + "\"",
		"name = \"tunnel-" + channelID + "\"",
		`localIP = "127.0.0.1"`,
		"localPort = 8788",
	} {
		if !strings.Contains(frpcToml, want) {
			t.Errorf("frpcToml missing %q:\n%s", want, frpcToml)
		}
	}

	// Database stores only sha256(token).
	var storedHash string
	if err := pool.QueryRow(context.Background(),
		`SELECT token_hash FROM tunnels WHERE id = $1::uuid`, channelID).Scan(&storedHash); err != nil {
		t.Fatalf("load tunnel token hash: %v", err)
	}
	sum := sha256.Sum256([]byte(token))
	if storedHash != hex.EncodeToString(sum[:]) {
		t.Errorf("stored token_hash = %s, want sha256(token)", storedHash)
	}
	if storedHash == token {
		t.Error("stored token_hash is the plaintext token")
	}

	// List never echoes the token and keeps the derived effective status.
	list := env.do(t, http.MethodGet, "/api/tunnels?page=1&pageSize=20", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("list tunnels status = %d, body %s", list.status, list.body)
	}
	listBody := decode(t, list.body)
	if listBody["total"] != float64(1) {
		t.Errorf("list total = %v, want 1", listBody["total"])
	}
	item := itemsField(t, list.body)[0].(map[string]any)
	if _, exists := item["token"]; exists {
		t.Errorf("list item leaks a token: %v", item)
	}
	if item["status"] != "active" {
		t.Errorf("list status = %v", item["status"])
	}

	// Active quota: a different service still hits the per-account cap.
	quota := env.do(t, http.MethodPost, "/api/tunnels", `{"serviceSlug":"web"}`, nil)
	if quota.status != http.StatusConflict {
		t.Errorf("quota status = %d, want 409 (body %s)", quota.status, quota.body)
	}
	if hint := stringField(t, decode(t, quota.body), "hint"); hint != "quota=active" {
		t.Errorf("quota hint = %q, want quota=active", hint)
	}

	detail := env.do(t, http.MethodGet, "/api/tunnels/"+channelID, "", nil)
	if detail.status != http.StatusOK {
		t.Errorf("tunnel detail status = %d, body %s", detail.status, detail.body)
	}
	if stringField(t, objectField(t, decode(t, detail.body), "channel"), "id") != channelID {
		t.Errorf("detail id mismatch: %s", detail.body)
	}

	revoked := env.do(t, http.MethodDelete, "/api/tunnels/"+channelID, "", nil)
	if revoked.status != http.StatusOK {
		t.Fatalf("revoke status = %d, body %s", revoked.status, revoked.body)
	}
	revokedBody := decode(t, revoked.body)
	if revokedBody["ok"] != true || revokedBody["revoked"] != true {
		t.Errorf("revoke body = %v", revokedBody)
	}
	if stringField(t, objectField(t, revokedBody, "channel"), "status") != "revoked" {
		t.Errorf("revoked channel status = %v", revokedBody)
	}
	again := env.do(t, http.MethodDelete, "/api/tunnels/"+channelID, "", nil)
	if again.status != http.StatusOK {
		t.Errorf("second revoke status = %d, want 200 (body %s)", again.status, again.body)
	}
	if decode(t, again.body)["revoked"] != false {
		t.Errorf("second revoke body = %s, want revoked=false", again.body)
	}

	// Free capacity after revoke.
	if next := env.do(t, http.MethodPost, "/api/tunnels", `{"serviceSlug":"web"}`, nil); next.status != http.StatusCreated {
		t.Errorf("create after revoke status = %d, want 201 (body %s)", next.status, next.body)
	}

	var createAudits, revokeAudits int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'tunnel.channel.create'`,
		accountID).Scan(&createAudits); err != nil {
		t.Fatalf("count tunnel create audits: %v", err)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'tunnel.channel.revoke'`,
		accountID).Scan(&revokeAudits); err != nil {
		t.Fatalf("count tunnel revoke audits: %v", err)
	}
	if createAudits != 2 || revokeAudits != 1 {
		t.Errorf("tunnel audits create=%d revoke=%d, want 2/1", createAudits, revokeAudits)
	}
}

// TestResourcesTunnelDailyQuota pins the 24h creation cap.
func TestResourcesTunnelDailyQuota(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TUNNEL_MAX_ACTIVE_CHANNELS", "5")
	t.Setenv("TUNNEL_DAILY_CREATE_LIMIT", "1")
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "y" + suffix
	password := "tunnel daily password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	if first := env.do(t, http.MethodPost, "/api/tunnels", `{"serviceSlug":"app"}`, nil); first.status != http.StatusCreated {
		t.Fatalf("first create status = %d, body %s", first.status, first.body)
	}
	second := env.do(t, http.MethodPost, "/api/tunnels", `{"serviceSlug":"web"}`, nil)
	if second.status != http.StatusConflict {
		t.Fatalf("daily quota status = %d, want 409 (body %s)", second.status, second.body)
	}
	if hint := stringField(t, decode(t, second.body), "hint"); hint != "quota=daily" {
		t.Errorf("daily quota hint = %q, want quota=daily", hint)
	}
}

// TestResourcesTunnelExpiredRowDoesNotBlockCreate pins the implicit expiry
// normalisation: the partial unique index only sees 'active', so a stale row
// must be flipped to 'expired' before the insert.
func TestResourcesTunnelExpiredRowDoesNotBlockCreate(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "x" + suffix
	password := "tunnel expired password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	subdomain := "app-" + username
	var staleID string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO tunnels (account_id, name, subdomain, token_hash, target_host, target_port, status, expires_at)
		VALUES ($1::uuid, 'app', $2, $3, '127.0.0.1', 8788, 'active', now() - interval '1 hour')
		RETURNING id::text`, accountID, subdomain, sha256HexString("stale-"+suffix)).Scan(&staleID); err != nil {
		t.Fatalf("seed stale tunnel: %v", err)
	}

	created := env.do(t, http.MethodPost, "/api/tunnels", `{"serviceSlug":"app"}`, nil)
	if created.status != http.StatusCreated {
		t.Fatalf("create over stale row status = %d, body %s", created.status, created.body)
	}
	var staleStatus string
	if err := pool.QueryRow(context.Background(),
		`SELECT status FROM tunnels WHERE id = $1::uuid`, staleID).Scan(&staleStatus); err != nil {
		t.Fatalf("load stale tunnel: %v", err)
	}
	if staleStatus != "expired" {
		t.Errorf("stale tunnel status = %s, want expired", staleStatus)
	}
}

func sha256HexString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// TestResourcesTunnelOwnership covers owner-only visibility and admin widening.
func TestResourcesTunnelOwnership(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	suffix := randomSuffix(t)

	ownerEnv := newTestEnv(t, pool, nil)
	ownerName := "o" + suffix
	ownerPassword := "tunnel owner password 123"
	ownerID := seedAccount(t, pool, accountSeed{Username: ownerName, Password: ownerPassword})
	loginOK(t, ownerEnv, ownerName, ownerPassword)
	created := ownerEnv.do(t, http.MethodPost, "/api/tunnels", `{"serviceSlug":"app"}`, nil)
	if created.status != http.StatusCreated {
		t.Fatalf("owner create status = %d, body %s", created.status, created.body)
	}
	channelID := stringField(t, objectField(t, decode(t, created.body), "channel"), "id")

	otherEnv := newTestEnv(t, pool, nil)
	otherName := "p" + suffix
	otherPassword := "tunnel other password 123"
	seedAccount(t, pool, accountSeed{Username: otherName, Password: otherPassword})
	loginOK(t, otherEnv, otherName, otherPassword)
	if detail := otherEnv.do(t, http.MethodGet, "/api/tunnels/"+channelID, "", nil); detail.status != http.StatusNotFound {
		t.Errorf("other detail status = %d, want 404 (body %s)", detail.status, detail.body)
	}
	if revoked := otherEnv.do(t, http.MethodDelete, "/api/tunnels/"+channelID, "", nil); revoked.status != http.StatusForbidden {
		t.Errorf("other revoke status = %d, want 403 (body %s)", revoked.status, revoked.body)
	}

	adminEnv := newTestEnv(t, pool, nil)
	adminName := "q" + suffix
	adminPassword := "tunnel admin password 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: adminPassword})
	promoteToAdmin(t, pool, adminID)
	loginOK(t, adminEnv, adminName, adminPassword)

	all := adminEnv.do(t, http.MethodGet, "/api/tunnels?page=1&pageSize=100&all=true", "", nil)
	if all.status != http.StatusOK {
		t.Fatalf("admin all list status = %d, body %s", all.status, all.body)
	}
	found := false
	for _, raw := range itemsField(t, all.body) {
		if raw.(map[string]any)["id"] == channelID {
			found = true
		}
	}
	if !found {
		t.Errorf("admin all list missing channel %s: %s", channelID, all.body)
	}
	byUser := adminEnv.do(t, http.MethodGet, "/api/tunnels?page=1&pageSize=100&userId="+ownerID, "", nil)
	if byUser.status != http.StatusOK || len(itemsField(t, byUser.body)) != 1 {
		t.Errorf("admin userId filter = %d %s", byUser.status, byUser.body)
	}
	if detail := adminEnv.do(t, http.MethodGet, "/api/tunnels/"+channelID, "", nil); detail.status != http.StatusOK {
		t.Errorf("admin detail status = %d, body %s", detail.status, detail.body)
	}
}

// TestResourcesWebrtcIce covers the coturn REST credential, the quota leases,
// the audit fact and the cross-site guard.
func TestResourcesWebrtcIce(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TURN_SECRET", "turn-secret-for-tests-0123456789")
	t.Setenv("TURN_HOST", "turn.test.fde2e.com")
	t.Setenv("TURN_PORT", "3479")
	t.Setenv("TURN_TTL_SECONDS", "3600")
	t.Setenv("TURN_USER_QUOTA", "12")
	t.Setenv("TURN_DEFAULT_CONCURRENT_LIMIT", "12")

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "w" + suffix
	password := "webrtc password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	// Cross-site browser requests are refused before consuming quota.
	crossSite := env.do(t, http.MethodGet, "/api/webrtc/ice", "", map[string]string{"Sec-Fetch-Site": "cross-site"})
	if crossSite.status != http.StatusForbidden {
		t.Fatalf("cross-site ice status = %d, want 403 (body %s)", crossSite.status, crossSite.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM turn_leases WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("cross-site request consumed leases: %d", n)
	}

	ice := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if ice.status != http.StatusOK {
		t.Fatalf("ice status = %d, body %s", ice.status, ice.body)
	}
	if cache := ice.header.Get("Cache-Control"); cache != "no-store" {
		t.Errorf("ice Cache-Control = %q, want no-store", cache)
	}
	iceBody := decode(t, ice.body)

	servers, ok := iceBody["iceServers"].([]any)
	if !ok || len(servers) != 1 {
		t.Fatalf("iceServers = %v", iceBody["iceServers"])
	}
	server := servers[0].(map[string]any)
	urls, ok := server["urls"].([]any)
	if !ok || len(urls) != 2 {
		t.Fatalf("ice server urls = %v", server["urls"])
	}
	if urls[0] != "turn:turn.test.fde2e.com:3479?transport=udp" ||
		urls[1] != "turn:turn.test.fde2e.com:3479?transport=tcp" {
		t.Errorf("ice urls = %v", urls)
	}

	turnUsername := stringField(t, server, "username")
	parts := strings.SplitN(turnUsername, ":", 2)
	if len(parts) != 2 || parts[1] != accountID {
		t.Fatalf("turn username = %q, want <expiry>:%s", turnUsername, accountID)
	}
	var expiry int64
	if _, err := fmt.Sscanf(parts[0], "%d", &expiry); err != nil {
		t.Fatalf("turn username expiry = %q: %v", parts[0], err)
	}
	credential := stringField(t, server, "credential")
	mac := hmac.New(sha1.New, []byte("turn-secret-for-tests-0123456789"))
	mac.Write([]byte(turnUsername))
	wantCredential := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if credential != wantCredential {
		t.Errorf("credential = %q, want %q", credential, wantCredential)
	}

	if iceBody["ttl"] != float64(3600) {
		t.Errorf("ttl = %v", iceBody["ttl"])
	}
	expiresAt, err := time.Parse(time.RFC3339, stringField(t, iceBody, "expiresAt"))
	if err != nil {
		t.Fatalf("expiresAt = %v: %v", iceBody["expiresAt"], err)
	}
	if expiresAt.Unix() != expiry {
		t.Errorf("expiresAt = %d, username expiry = %d", expiresAt.Unix(), expiry)
	}

	quota := objectField(t, iceBody, "quota")
	if quota["used"] != float64(1) || quota["limit"] != float64(12) ||
		quota["concurrentUsed"] != float64(1) || quota["concurrentLimit"] != float64(12) {
		t.Errorf("first quota = %v", quota)
	}

	second := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if second.status != http.StatusOK {
		t.Fatalf("second ice status = %d, body %s", second.status, second.body)
	}
	secondQuota := objectField(t, decode(t, second.body), "quota")
	if secondQuota["used"] != float64(2) || secondQuota["concurrentUsed"] != float64(2) {
		t.Errorf("second quota = %v", secondQuota)
	}

	usage := env.do(t, http.MethodGet, "/api/webrtc/usage", "", nil)
	if usage.status != http.StatusOK {
		t.Fatalf("usage status = %d, body %s", usage.status, usage.body)
	}
	usageBody := decode(t, usage.body)
	if usageBody["used"] != float64(2) || usageBody["limit"] != float64(12) ||
		usageBody["concurrentUsed"] != float64(2) || usageBody["concurrentLimit"] != float64(12) {
		t.Errorf("usage = %v", usageBody)
	}

	var dailyUsed, concurrentLeases, auditCount int
	if err := pool.QueryRow(context.Background(), `
		SELECT COALESCE(sum(used), 0) FROM turn_leases
		WHERE account_id = $1::uuid AND kind = 'daily'`, accountID).Scan(&dailyUsed); err != nil {
		t.Fatalf("read daily lease: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM turn_leases
		WHERE account_id = $1::uuid AND kind = 'concurrent'`, accountID).Scan(&concurrentLeases); err != nil {
		t.Fatalf("read concurrent leases: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_events
		WHERE account_id = $1::uuid AND event_type = 'webrtc.credential.issue'`, accountID).Scan(&auditCount); err != nil {
		t.Fatalf("count webrtc audits: %v", err)
	}
	if dailyUsed != 2 || concurrentLeases != 2 || auditCount != 2 {
		t.Errorf("leases daily=%d concurrent=%d audits=%d, want 2/2/2", dailyUsed, concurrentLeases, auditCount)
	}

	var leaked int
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_events
		WHERE account_id = $1::uuid AND meta::text ILIKE '%credential%'`, accountID).Scan(&leaked); err != nil {
		t.Fatalf("check audit meta: %v", err)
	}
	if leaked != 0 {
		t.Errorf("audit meta mentions credential in %d rows", leaked)
	}
}

// TestResourcesWebrtcQuota pins the 429 path for the daily/concurrent cap.
func TestResourcesWebrtcQuota(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TURN_SECRET", "turn-secret-for-tests-0123456789")
	t.Setenv("TURN_USER_QUOTA", "1")
	t.Setenv("TURN_DEFAULT_CONCURRENT_LIMIT", "1")

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "z" + suffix
	password := "webrtc quota password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	if first := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil); first.status != http.StatusOK {
		t.Fatalf("first ice status = %d, body %s", first.status, first.body)
	}
	second := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if second.status != http.StatusTooManyRequests {
		t.Errorf("second ice status = %d, want 429 (body %s)", second.status, second.body)
	}
	if code := decode(t, second.body)["code"]; code != "E_RATE_LIMITED" {
		t.Errorf("second ice code = %v, want E_RATE_LIMITED", code)
	}
	if retryAfter := second.header.Get("Retry-After"); retryAfter == "" {
		t.Error("second ice response has no Retry-After header")
	}
}

// TestResourcesWebrtcUnconfigured: a missing TURN_SECRET is a 503, never an
// HMAC derived from an empty secret.
func TestResourcesWebrtcUnconfigured(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	t.Setenv("TURN_SECRET", "")

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "u" + suffix
	password := "webrtc unconfigured password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	ice := env.do(t, http.MethodGet, "/api/webrtc/ice", "", nil)
	if ice.status != http.StatusServiceUnavailable {
		t.Errorf("ice without TURN_SECRET status = %d, want 503 (body %s)", ice.status, ice.body)
	}
	if code := decode(t, ice.body)["code"]; code != "E_UNAVAILABLE" {
		t.Errorf("ice code = %v, want E_UNAVAILABLE", code)
	}
}
