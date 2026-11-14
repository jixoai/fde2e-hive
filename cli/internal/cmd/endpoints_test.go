package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// httpCall is one request captured by newCallLogApp.
type httpCall struct {
	Method        string
	Path          string
	Query         url.Values
	Body          []byte
	Authorization string
}

type callLog struct {
	mu    sync.Mutex
	calls []httpCall
}

func (l *callLog) append(call httpCall) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, call)
}

func (l *callLog) snapshot() []httpCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]httpCall(nil), l.calls...)
}

func (l *callLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.calls)
}

// newCallLogApp starts a test server that records every request and answers
// through respond(index, call). Handlers must not call t.Fatal (they run in the
// server goroutine); assertions belong in the test body after runCLI returns.
func newCallLogApp(t *testing.T, respond func(index int, call httpCall) (int, string)) (*App, *callLog) {
	t.Helper()
	log := &callLog{}
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call := httpCall{
			Method:        r.Method,
			Path:          r.URL.Path,
			Query:         r.URL.Query(),
			Body:          body,
			Authorization: r.Header.Get("Authorization"),
		}
		log.mu.Lock()
		index := len(log.calls)
		log.calls = append(log.calls, call)
		log.mu.Unlock()
		status, payload := respond(index, call)
		writeJSON(w, status, payload)
	}))
	return app, log
}

func decodeCallBody(t *testing.T, body []byte) map[string]any {
	t.Helper()
	if len(body) == 0 {
		return map[string]any{}
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("request body is not JSON：%v\n%s", err, body)
	}
	return payload
}

func mustContain(t *testing.T, haystack, needle, label string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Fatalf("%s missing %q:\n%s", label, needle, haystack)
	}
}

func mustNotContain(t *testing.T, haystack, needle, label string) {
	t.Helper()
	if strings.Contains(haystack, needle) {
		t.Fatalf("%s must not contain %q:\n%s", label, needle, haystack)
	}
}

const endpointIDFixture = "11111111-2222-3333-4444-555555555555"

const endpointProxyFixture = `{
  "id": "` + endpointIDFixture + `",
  "userId": "acct-1",
  "username": "alice",
  "label": "app-alice",
  "fqdn": "app-alice.site.fde2e.com",
  "url": "https://app-alice.site.fde2e.com",
  "publicUrl": "https://app-alice.site.fde2e.com",
  "mode": "proxy",
  "protocol": "https",
  "client": "",
  "status": "active",
  "targetUrl": "https://upstream.example",
  "upstreamPathMode": "prefix",
  "targetHost": null,
  "targetPort": null,
  "remotePort": null,
  "headerNames": ["X-Api-Key"],
  "bandwidthKbps": 4000,
  "bandwidthMode": "fixed",
  "bandwidthWeight": 1,
  "effectiveBandwidthKbps": 4000,
  "expiresAt": null,
  "createdAt": "2026-01-01T00:00:00Z",
  "revokedAt": null,
  "lastSeenAt": null
}`

const endpointTunnelFixture = `{
  "id": "` + endpointIDFixture + `",
  "userId": "acct-1",
  "username": "alice",
  "label": "tunnel-alice",
  "fqdn": "tunnel-alice.site.fde2e.com",
  "url": "https://tunnel-alice.site.fde2e.com",
  "publicUrl": "https://tunnel-alice.site.fde2e.com",
  "mode": "tunnel",
  "protocol": "http",
  "client": "frpc",
  "status": "active",
  "targetUrl": null,
  "upstreamPathMode": "prefix",
  "targetHost": "127.0.0.1",
  "targetPort": 8080,
  "remotePort": null,
  "headerNames": null,
  "bandwidthKbps": 0,
  "bandwidthMode": "elastic",
  "bandwidthWeight": 2,
  "effectiveBandwidthKbps": 5300,
  "expiresAt": null,
  "createdAt": "2026-01-01T00:00:00Z",
  "revokedAt": null,
  "lastSeenAt": null
}`

func TestEndpointsListQueryAndOutput(t *testing.T) {
	app, log := newCallLogApp(t, func(_ int, call httpCall) (int, string) {
		return http.StatusOK, `{"total":1,"page":2,"pageSize":5,"items":[` + endpointProxyFixture + `]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "list",
		"--page", "2", "--page-size", "5", "--status", "active", "--mode", "proxy",
		"--search", "app", "--all", "--user-id", "acct-9")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	call := calls[0]
	if call.Method != http.MethodGet || call.Path != "/api/endpoints" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	wantQuery := map[string]string{
		"page": "2", "pageSize": "5", "status": "active", "mode": "proxy",
		"search": "app", "all": "true", "userId": "acct-9",
	}
	for key, want := range wantQuery {
		if got := call.Query.Get(key); got != want {
			t.Errorf("query %s = %q, want %q", key, got, want)
		}
	}
	if call.Authorization != "Bearer api-test-value" {
		t.Errorf("Authorization = %q", call.Authorization)
	}
	for _, want := range []string{"ID", "LABEL", "FQDN", "MODE", "CLIENT", "BANDWIDTH", "EXPIRES", "STATUS",
		"11111111", "app-alice.site.fde2e.com", "HTTPS", "4 Mbps", "永不过期", "active"} {
		mustContain(t, stdout, want, "table")
	}
	mustNotContain(t, stdout, "PROTOCOL", "table header")

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "list", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(stdout), &items); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if len(items) != 1 || items[0]["id"] != endpointIDFixture {
		t.Fatalf("items = %#v", items)
	}

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "list", "-o", "yaml")
	if code != 0 {
		t.Fatalf("yaml exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "fqdn: app-alice.site.fde2e.com", "yaml")
	mustContain(t, stdout, "id: "+endpointIDFixture, "yaml")
}

func TestEndpointsListEmptyState(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"total":0,"page":1,"pageSize":20,"items":[]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "list", "-o", "json")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "[]" {
		t.Fatalf("stdout = %q", stdout)
	}
	mustContain(t, stderr, "暂无接入点", "empty hint")
	mustContain(t, stderr, "hive endpoints create", "empty hint")
}

func TestEndpointsListRejectsBadFilters(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("must not call the API for invalid filters")
		return http.StatusOK, `{}`
	})
	for _, args := range [][]string{
		{"endpoints", "list", "--page", "0"},
		{"endpoints", "list", "--page-size", "101"},
		{"endpoints", "list", "--status", "weird"},
		{"endpoints", "list", "--mode", "weird"},
	} {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}

func TestEndpointsGet(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"endpoint":` + endpointProxyFixture + `}`
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "get", endpointIDFixture)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"ID", "app-alice.site.fde2e.com", "https://upstream.example", "X-Api-Key", "alice"} {
		mustContain(t, stdout, want, "detail table")
	}
	mustNotContain(t, stdout, "token", "detail table")

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "get", endpointIDFixture, "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var endpoint map[string]any
	if err := json.Unmarshal([]byte(stdout), &endpoint); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if endpoint["id"] != endpointIDFixture || endpoint["mode"] != "proxy" {
		t.Fatalf("endpoint = %#v", endpoint)
	}
}

func TestEndpointsGetNotFound(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusNotFound, `{"code":"E_NOT_FOUND","message":"接入点不存在"}`
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "get", "missing")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	mustContain(t, stderr, "接入点不存在", "stderr")
	mustContain(t, stderr, "hive endpoints list", "action")
}

func TestEndpointsCreateProxyNeedsConfirmation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, `{"endpoint":` + endpointProxyFixture + `}`
	})
	args := []string{"endpoints", "create", "--mode", "proxy", "--label", "app-alice",
		"--target-url", "https://upstream.example", "--header", "X-Api-Key=super-secret",
		"--bandwidth-kbps", "4000", "--expires-in", "30d"}
	code, stdout, stderr := runCLI(t, app, "", args...)
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("refusal must not call the API (calls=%d)", log.count())
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	for _, want := range []string{"计划", "创建接入点（proxy）", "上游：https://upstream.example", "--yes"} {
		mustContain(t, stderr, want, "refusal output")
	}
	mustContain(t, stderr, "X-Api-Key（值不显示）", "plan hides header values")
	mustNotContain(t, stderr, "super-secret", "plan")

	code, stdout, stderr = runCLI(t, app, "", append(args, "--yes")...)
	if code != 0 {
		t.Fatalf("yes exit = %d\nstderr=%s", code, stderr)
	}
	mustNotContain(t, stdout+stderr, "super-secret", "output")
	calls := log.snapshot()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	call := calls[0]
	if call.Method != http.MethodPost || call.Path != "/api/endpoints" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	body := decodeCallBody(t, call.Body)
	if body["mode"] != "proxy" || body["label"] != "app-alice" {
		t.Fatalf("body = %#v", body)
	}
	if body["targetUrl"] != "https://upstream.example" {
		t.Fatalf("targetUrl = %#v", body["targetUrl"])
	}
	if body["bandwidthKbps"] != float64(4000) {
		t.Fatalf("bandwidthKbps = %#v", body["bandwidthKbps"])
	}
	headers, _ := body["headers"].(map[string]any)
	if headers["X-Api-Key"] != "super-secret" {
		t.Fatalf("headers = %#v", body["headers"])
	}
	expiresRaw, _ := body["expiresAt"].(string)
	expires, err := time.Parse(time.RFC3339, expiresRaw)
	if err != nil || !expires.After(time.Now()) {
		t.Fatalf("expiresAt = %#v (err=%v)", body["expiresAt"], err)
	}
	mustContain(t, stdout, "app-alice.site.fde2e.com", "created table")
}

func TestEndpointsCreateProxyOmitsUntouchedFields(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, `{"endpoint":` + endpointProxyFixture + `}`
	})
	code, _, stderr := runCLI(t, app, "", "endpoints", "create", "--mode", "proxy",
		"--label", "app-alice", "--target-url", "https://upstream.example", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	for _, absent := range []string{"bandwidthKbps", "expiresAt", "protocol", "upstreamPathMode", "headers"} {
		if _, ok := body[absent]; ok {
			t.Errorf("body should omit %q: %#v", absent, body)
		}
	}
}

func TestEndpointsCreateValidation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("validation failures must not call the API")
		return http.StatusOK, `{}`
	})
	cases := [][]string{
		{"endpoints", "create", "--label", "x"},
		{"endpoints", "create", "--mode", "weird", "--label", "x"},
		{"endpoints", "create", "--mode", "proxy", "--label", "x"},
		{"endpoints", "create", "--mode", "proxy", "--label", "x", "--target-url", "http://a", "--target-host", "b"},
		{"endpoints", "create", "--mode", "proxy", "--label", "x", "--target-url", "http://a", "--config-out", "/tmp/x"},
		{"endpoints", "create", "--mode", "tunnel", "--label", "x", "--target-url", "http://a"},
		{"endpoints", "create", "--mode", "tunnel", "--label", "x", "--header", "A=b"},
		{"endpoints", "create", "--mode", "tunnel", "--label", "x", "--protocol", "tcp"},
		{"endpoints", "create", "--mode", "tunnel", "--label", "x", "--target-port", "70000"},
		{"endpoints", "create", "--mode", "proxy", "--label", "x", "--target-url", "http://a", "--header", "broken"},
		{"endpoints", "create", "--mode", "proxy", "--label", "x", "--target-url", "http://a", "--expires-in", "soon"},
	}
	for _, args := range cases {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}

func TestEndpointsCreateTunnelPrintsSecretOnce(t *testing.T) {
	const token = "hive_tunnel_TOKEN_VALUE"
	frpcToml := "# FDE2E 接入点 frpc 配置（令牌仅本次显示，请妥善保存）\n" +
		"metadatas.channelToken = \"" + token + "\"\n"
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, fmt.Sprintf(
			`{"endpoint":%s,"token":%q,"frpcToml":%q}`, endpointTunnelFixture, token, frpcToml)
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "create", "--mode", "tunnel",
		"--label", "tunnel-alice", "--target-host", "127.0.0.1", "--target-port", "8080", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	combined := stdout + stderr
	if count := strings.Count(combined, token); count != 1 {
		t.Fatalf("one-time token printed %d times, want 1:\nstdout=%s\nstderr=%s", count, stdout, stderr)
	}
	mustContain(t, stderr, "hive endpoints credentials", "reveal guidance")
	mustContain(t, stderr, "frpc", "frpc config")
	mustNotContain(t, stdout, token, "stdout")
	mustNotContain(t, stdout, "frpcToml", "stdout")

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "create", "--mode", "tunnel",
		"--label", "tunnel-alice", "--target-port", "8080", "-o", "json", "--yes")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var endpoint map[string]any
	if err := json.Unmarshal([]byte(stdout), &endpoint); err != nil {
		t.Fatalf("stdout is not a single JSON object: %v\n%s", err, stdout)
	}
	if endpoint["mode"] != "tunnel" {
		t.Fatalf("endpoint = %#v", endpoint)
	}
}

func TestEndpointsCreateTunnelConfigOut(t *testing.T) {
	const token = "hive_tunnel_TOKEN_VALUE"
	frpcToml := "# frpc\nmetadatas.channelToken = \"" + token + "\"\n"
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, fmt.Sprintf(
			`{"endpoint":%s,"token":%q,"frpcToml":%q}`, endpointTunnelFixture, token, frpcToml)
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "frpc.toml")
	// A pre-existing world-readable file must be tightened to 0600.
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "create", "--mode", "tunnel",
		"--label", "tunnel-alice", "--target-port", "8080", "--config-out", path, "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(content) != frpcToml {
		t.Fatalf("content = %q, want %q", content, frpcToml)
	}
	combined := stdout + stderr
	if count := strings.Count(combined, token); count != 0 {
		t.Fatalf("token printed %d times with --config-out, want 0:\n%s", count, combined)
	}
	if strings.Contains(combined, "metadatas.channelToken") {
		t.Fatalf("config content must not be printed when --config-out is used:\n%s", combined)
	}
	mustContain(t, stderr, path, "config-out confirmation")
	mustContain(t, stderr, "0600", "config-out confirmation")
}

func TestEndpointsUpdate(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"endpoint":` + endpointProxyFixture + `}`
	})
	code, _, stderr := runCLI(t, app, "", "endpoints", "update", endpointIDFixture)
	if code != 2 {
		t.Fatalf("empty update exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "没有需要修改的字段", "usage")

	code, stdout, stderr := runCLI(t, app, "", "endpoints", "update", endpointIDFixture,
		"--bandwidth-kbps", "8000", "--expires-in", "never", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 || calls[0].Method != http.MethodPatch {
		t.Fatalf("calls = %#v", calls)
	}
	body := decodeCallBody(t, calls[0].Body)
	if len(body) != 2 {
		t.Fatalf("body = %#v", body)
	}
	if body["bandwidthKbps"] != float64(8000) {
		t.Fatalf("bandwidthKbps = %#v", body["bandwidthKbps"])
	}
	expires, ok := body["expiresAt"]
	if !ok {
		t.Fatalf("expiresAt must be present (explicit null): %#v", body)
	}
	if expires != nil {
		t.Fatalf("expiresAt = %#v, want null", expires)
	}
	mustContain(t, stdout, "app-alice.site.fde2e.com", "updated table")

	code, _, stderr = runCLI(t, app, "", "endpoints", "update", endpointIDFixture,
		"--clear-headers", "--header", "A=b", "--yes")
	if code != 2 {
		t.Fatalf("clear+header exit = %d, want 2\nstderr=%s", code, stderr)
	}

	code, _, stderr = runCLI(t, app, "", "endpoints", "update", endpointIDFixture,
		"--clear-headers", "--yes")
	if code != 0 {
		t.Fatalf("clear exit = %d\nstderr=%s", code, stderr)
	}
	body = decodeCallBody(t, log.snapshot()[1].Body)
	headers, ok := body["headers"].(map[string]any)
	if !ok || len(headers) != 0 {
		t.Fatalf("headers = %#v, want empty object", body["headers"])
	}
}

func TestEndpointsUpdateNeedsConfirmation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"endpoint":` + endpointProxyFixture + `}`
	})
	code, _, stderr := runCLI(t, app, "", "endpoints", "update", endpointIDFixture, "--bandwidth-kbps", "8000")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
	mustContain(t, stderr, "--yes", "refusal")
}

func TestInteractiveConfirmation(t *testing.T) {
	respond := func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true,"revoked":true,"endpoint":` + endpointProxyFixture + `}`
	}

	app, log := newCallLogApp(t, respond)
	app.IsTerminal = func() bool { return true }
	code, stdout, stderr := runCLI(t, app, "y\n", "endpoints", "revoke", endpointIDFixture)
	if code != 0 {
		t.Fatalf("y exit = %d\nstderr=%s", code, stderr)
	}
	if log.count() != 1 {
		t.Fatalf("requests = %d", log.count())
	}
	mustContain(t, stdout, "已生效", "revoke output")

	app, log = newCallLogApp(t, respond)
	app.IsTerminal = func() bool { return true }
	code, _, stderr = runCLI(t, app, "n\n", "endpoints", "revoke", endpointIDFixture)
	if code != 2 {
		t.Fatalf("n exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
	mustContain(t, stderr, "已取消", "cancellation")

	app, log = newCallLogApp(t, respond)
	app.IsTerminal = func() bool { return true }
	code, _, stderr = runCLI(t, app, "", "endpoints", "revoke", endpointIDFixture)
	if code != 2 {
		t.Fatalf("eof exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}

func TestEndpointsRevokeAndRelease(t *testing.T) {
	app, log := newCallLogApp(t, func(index int, call httpCall) (int, string) {
		revoked := index == 0
		return http.StatusOK, fmt.Sprintf(`{"ok":true,"revoked":%t,"endpoint":%s}`, revoked, endpointProxyFixture)
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "revoke", endpointIDFixture, "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "已生效", "first revoke")
	if calls := log.snapshot(); len(calls) != 1 || calls[0].Path != "/api/endpoints/"+endpointIDFixture+"/revoke" {
		t.Fatalf("calls = %#v", calls)
	}

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "revoke", endpointIDFixture, "--yes")
	if code != 0 {
		t.Fatalf("second exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "此前已停用", "idempotent revoke")

	code, _, stderr = runCLI(t, app, "", "endpoints", "release", endpointIDFixture, "--yes")
	if code != 0 {
		t.Fatalf("release exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if calls[len(calls)-1].Path != "/api/endpoints/"+endpointIDFixture+"/release" {
		t.Fatalf("release path = %s", calls[len(calls)-1].Path)
	}
}

func TestEndpointsRotateToken(t *testing.T) {
	const token = "hive_rotated_TOKEN"
	frpcToml := "metadatas.channelToken = \"" + token + "\"\n"
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, fmt.Sprintf(`{"endpoint":%s,"token":%q,"frpcToml":%q}`,
			endpointTunnelFixture, token, frpcToml)
	})
	code, _, stderr := runCLI(t, app, "", "endpoints", "rotate-token", endpointIDFixture)
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
	mustContain(t, stderr, "旧令牌立即失效", "plan")

	code, stdout, stderr := runCLI(t, app, "", "endpoints", "rotate-token", endpointIDFixture, "--yes")
	if code != 0 {
		t.Fatalf("yes exit = %d\nstderr=%s", code, stderr)
	}
	if count := strings.Count(stdout+stderr, token); count != 1 {
		t.Fatalf("token printed %d times, want 1\n%s", count, stdout+stderr)
	}
	if calls := log.snapshot(); calls[0].Path != "/api/endpoints/"+endpointIDFixture+"/rotate-token" {
		t.Fatalf("path = %s", calls[0].Path)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "frpc.toml")
	code, _, stderr = runCLI(t, app, "", "endpoints", "rotate-token", endpointIDFixture,
		"--config-out", path, "--yes")
	if code != 0 {
		t.Fatalf("config-out exit = %d\nstderr=%s", code, stderr)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode = %v (err=%v)", info, err)
	}
}

func TestEndpointsListClientAndBandwidthColumns(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"total":2,"page":1,"pageSize":20,"items":[` +
			endpointProxyFixture + `,` + endpointTunnelFixture + `]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "list")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"HTTPS", "FRPC", "4 Mbps", "弹性 ×2 · 约5.3 Mbps"} {
		mustContain(t, stdout, want, "table")
	}
	mustNotContain(t, stdout, "4000 kbps", "fixed bandwidth must render in Mbps")

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "list", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(stdout), &items); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if len(items) != 2 {
		t.Fatalf("items = %#v", items)
	}
	if items[0]["client"] != "" || items[0]["bandwidthMode"] != "fixed" || items[0]["bandwidthWeight"] != float64(1) {
		t.Fatalf("proxy item = %#v", items[0])
	}
	if items[1]["client"] != "frpc" || items[1]["bandwidthMode"] != "elastic" ||
		items[1]["bandwidthWeight"] != float64(2) || items[1]["effectiveBandwidthKbps"] != float64(5300) {
		t.Fatalf("tunnel item = %#v", items[1])
	}

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "list", "-o", "yaml")
	if code != 0 {
		t.Fatalf("yaml exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "bandwidthMode: elastic", "yaml")
	mustContain(t, stdout, "effectiveBandwidthKbps: 5300", "yaml")
}

func TestEndpointsGetShowsClientAndBandwidthMode(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"endpoint":` + endpointTunnelFixture + `}`
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "get", endpointIDFixture)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"CLIENT", "FRPC", "BANDWIDTH MODE", "elastic",
		"BANDWIDTH WEIGHT", "弹性 ×2 · 约5.3 Mbps"} {
		mustContain(t, stdout, want, "detail table")
	}
}

func TestEndpointsCreateBandwidthModes(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusCreated, `{"endpoint":` + endpointProxyFixture + `}`
	})
	code, _, stderr := runCLI(t, app, "", "endpoints", "create", "--mode", "proxy", "--label", "app-alice",
		"--target-url", "https://upstream.example",
		"--bandwidth-mode", "fixed", "--bandwidth-kbps", "8000", "--yes")
	if code != 0 {
		t.Fatalf("fixed exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	if body["bandwidthMode"] != "fixed" || body["bandwidthKbps"] != float64(8000) {
		t.Fatalf("fixed body = %#v", body)
	}
	if _, ok := body["bandwidthWeight"]; ok {
		t.Fatalf("fixed body must omit bandwidthWeight: %#v", body)
	}

	code, _, stderr = runCLI(t, app, "", "endpoints", "create", "--mode", "proxy", "--label", "app-alice",
		"--target-url", "https://upstream.example",
		"--bandwidth-mode", "elastic", "--bandwidth-weight", "3", "--yes")
	if code != 0 {
		t.Fatalf("elastic exit = %d\nstderr=%s", code, stderr)
	}
	body = decodeCallBody(t, log.snapshot()[1].Body)
	if body["bandwidthMode"] != "elastic" || body["bandwidthWeight"] != float64(3) {
		t.Fatalf("elastic body = %#v", body)
	}
	if _, ok := body["bandwidthKbps"]; ok {
		t.Fatalf("elastic body must omit bandwidthKbps: %#v", body)
	}

	// An omitted weight lets the server apply its contract default (1).
	code, _, stderr = runCLI(t, app, "", "endpoints", "create", "--mode", "proxy", "--label", "app-alice",
		"--target-url", "https://upstream.example", "--bandwidth-mode", "elastic", "--yes")
	if code != 0 {
		t.Fatalf("elastic default exit = %d\nstderr=%s", code, stderr)
	}
	body = decodeCallBody(t, log.snapshot()[2].Body)
	if _, ok := body["bandwidthWeight"]; ok {
		t.Fatalf("default weight must be omitted: %#v", body)
	}
	if _, ok := body["bandwidthKbps"]; ok {
		t.Fatalf("elastic default must omit bandwidthKbps: %#v", body)
	}
}

func TestEndpointsCreateBandwidthValidation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("invalid bandwidth flags must not call the API")
		return http.StatusOK, `{}`
	})
	base := []string{"endpoints", "create", "--mode", "proxy", "--label", "app-alice",
		"--target-url", "https://upstream.example"}
	for _, extra := range [][]string{
		{"--bandwidth-mode", "weird"},
		{"--bandwidth-mode", "elastic", "--bandwidth-kbps", "4000"},
		{"--bandwidth-weight", "2"},
		{"--bandwidth-mode", "fixed", "--bandwidth-weight", "2"},
		{"--bandwidth-mode", "elastic", "--bandwidth-weight", "0"},
		{"--bandwidth-mode", "elastic", "--bandwidth-weight", "101"},
	} {
		args := append(append([]string{}, base...), extra...)
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", extra, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}

func TestEndpointsUpdateBandwidthModes(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"endpoint":` + endpointProxyFixture + `}`
	})
	code, _, stderr := runCLI(t, app, "", "endpoints", "update", endpointIDFixture,
		"--bandwidth-mode", "elastic", "--yes")
	if code != 0 {
		t.Fatalf("elastic exit = %d\nstderr=%s", code, stderr)
	}
	body := decodeCallBody(t, log.snapshot()[0].Body)
	if len(body) != 1 || body["bandwidthMode"] != "elastic" {
		t.Fatalf("elastic body = %#v", body)
	}

	code, _, stderr = runCLI(t, app, "", "endpoints", "update", endpointIDFixture,
		"--bandwidth-mode", "fixed", "--bandwidth-kbps", "8000", "--yes")
	if code != 0 {
		t.Fatalf("fixed exit = %d\nstderr=%s", code, stderr)
	}
	body = decodeCallBody(t, log.snapshot()[1].Body)
	if body["bandwidthMode"] != "fixed" || body["bandwidthKbps"] != float64(8000) {
		t.Fatalf("fixed body = %#v", body)
	}

	// Weight-only updates are valid on an endpoint that is already elastic; the
	// server owns that state check.
	code, _, stderr = runCLI(t, app, "", "endpoints", "update", endpointIDFixture,
		"--bandwidth-weight", "4", "--yes")
	if code != 0 {
		t.Fatalf("weight exit = %d\nstderr=%s", code, stderr)
	}
	body = decodeCallBody(t, log.snapshot()[2].Body)
	if len(body) != 1 || body["bandwidthWeight"] != float64(4) {
		t.Fatalf("weight body = %#v", body)
	}

	before := log.count()
	for _, extra := range [][]string{
		{"--bandwidth-mode", "elastic", "--bandwidth-kbps", "4000"},
		{"--bandwidth-mode", "fixed", "--bandwidth-weight", "2"},
		{"--bandwidth-mode", "weird"},
		{"--bandwidth-weight", "0"},
		{"--bandwidth-weight", "101"},
	} {
		args := append([]string{"endpoints", "update", endpointIDFixture}, extra...)
		args = append(args, "--yes")
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2\nstderr=%s", extra, code, stderr)
		}
	}
	if log.count() != before {
		t.Fatalf("invalid updates reached the API (calls=%d)", log.count()-before)
	}
}

const (
	endpointRevealToken  = "hive_revealed_TOKEN_42"
	endpointFrpcDocument = "# FDE2E 接入点 frpc 配置\nmetadatas.channelToken = \"" + endpointRevealToken + "\"\n"
)

// newCredentialsApp answers the detail read from the tunnel fixture and the
// /credentials call from the supplied status/body.
func newCredentialsApp(t *testing.T, status int, body string) (*App, *callLog) {
	t.Helper()
	return newCallLogApp(t, func(_ int, call httpCall) (int, string) {
		if strings.HasSuffix(call.Path, "/credentials") {
			return status, body
		}
		return http.StatusOK, `{"endpoint":` + endpointTunnelFixture + `}`
	})
}

func credentialsOKBody() string {
	return fmt.Sprintf(`{"token":%q,"frpcToml":%q}`, endpointRevealToken, endpointFrpcDocument)
}

func TestEndpointsCredentialsHidesTokenByDefault(t *testing.T) {
	app, log := newCredentialsApp(t, http.StatusOK, credentialsOKBody())
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 2 {
		t.Fatalf("calls = %d", len(calls))
	}
	if calls[0].Method != http.MethodGet || calls[0].Path != "/api/endpoints/"+endpointIDFixture {
		t.Fatalf("detail call = %s %s", calls[0].Method, calls[0].Path)
	}
	if calls[1].Method != http.MethodGet ||
		calls[1].Path != "/api/endpoints/"+endpointIDFixture+"/credentials" {
		t.Fatalf("credentials call = %s %s", calls[1].Method, calls[1].Path)
	}
	for _, want := range []string{"FQDN", "tunnel-alice.site.fde2e.com", "MODE", "tunnel",
		"弹性 ×2 · 约5.3 Mbps", "已隐藏"} {
		mustContain(t, stdout, want, "summary")
	}
	mustContain(t, stderr, "--show-token", "hidden hint")
	mustContain(t, stderr, "--config-out", "hidden hint")
	mustNotContain(t, stdout+stderr, endpointRevealToken, "default output")
	mustNotContain(t, stdout+stderr, "metadatas.channelToken", "default output")

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture, "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if _, ok := payload["token"]; ok {
		t.Fatalf("json must hide the token: %#v", payload)
	}
	if _, ok := payload["frpcToml"]; ok {
		t.Fatalf("json must hide the frpc document: %#v", payload)
	}
	if payload["fqdn"] != "tunnel-alice.site.fde2e.com" ||
		payload["bandwidth"] != "弹性 ×2 · 约5.3 Mbps" {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestEndpointsCredentialsShowToken(t *testing.T) {
	app, _ := newCredentialsApp(t, http.StatusOK, credentialsOKBody())
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture, "--show-token")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if count := strings.Count(stdout+stderr, endpointRevealToken); count != 1 {
		t.Fatalf("token printed %d times, want 1\nstdout=%s\nstderr=%s", count, stdout, stderr)
	}
	mustContain(t, stdout, endpointRevealToken, "stdout token")
	mustContain(t, stderr, "审计", "audit warning")
	mustNotContain(t, stdout, "metadatas.channelToken", "frpc document stays hidden")

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture, "-o", "json", "--show-token")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if payload["token"] != endpointRevealToken {
		t.Fatalf("token = %#v", payload["token"])
	}
	if _, ok := payload["frpcToml"]; ok {
		t.Fatalf("json must not embed the frpc document: %#v", payload)
	}
}

func TestEndpointsCredentialsConfigOut(t *testing.T) {
	app, _ := newCredentialsApp(t, http.StatusOK, credentialsOKBody())
	dir := t.TempDir()
	path := filepath.Join(dir, "frpc.toml")
	// A pre-existing world-readable file must be tightened to 0600.
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture, "--config-out", path)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(content) != endpointFrpcDocument {
		t.Fatalf("content = %q, want %q", content, endpointFrpcDocument)
	}
	mustContain(t, stderr, path, "config-out confirmation")
	mustContain(t, stderr, "0600", "config-out confirmation")
	mustNotContain(t, stdout+stderr, endpointRevealToken, "config-out output")
	mustNotContain(t, stdout+stderr, "metadatas.channelToken", "config-out output")

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture,
		"-o", "json", "--config-out", path)
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if payload["configOut"] != path {
		t.Fatalf("configOut = %#v", payload["configOut"])
	}
	if _, ok := payload["token"]; ok {
		t.Fatalf("json must hide the token: %#v", payload)
	}
}

func TestEndpointsCredentialsErrors(t *testing.T) {
	t.Run("legacy row 409", func(t *testing.T) {
		app, _ := newCredentialsApp(t, http.StatusConflict,
			`{"code":"E_CREDENTIAL_NOT_REVEALABLE","message":"该接入点没有保存可回显的凭据","hint":"早期接入点未保存可回显凭据，请轮换令牌后再查看","action":"轮换令牌"}`)
		code, stdout, stderr := runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture)
		if code != 1 {
			t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q", stdout)
		}
		for _, want := range []string{"没有保存可回显的凭据", "轮换令牌",
			"hive endpoints rotate-token " + endpointIDFixture, "--config-out"} {
			mustContain(t, stderr, want, "409 output")
		}
	})

	t.Run("proxy fails without a reveal attempt", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"endpoint":` + endpointProxyFixture + `}`
		})
		code, stdout, stderr := runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture)
		if code != 1 {
			t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q", stdout)
		}
		mustContain(t, stderr, "代理模式", "proxy message")
		mustContain(t, stderr, "没有隧道令牌", "proxy message")
		mustContain(t, stderr, "hive endpoints get", "proxy next step")
		if log.count() != 1 {
			t.Fatalf("proxy reveal must not call /credentials (calls=%d)", log.count())
		}
	})

	t.Run("server 400 validation", func(t *testing.T) {
		app, _ := newCredentialsApp(t, http.StatusBadRequest,
			`{"code":"E_VALIDATION","message":"只有隧道接入点拥有可回显的凭据"}`)
		code, stdout, stderr := runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture)
		if code != 1 {
			t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q", stdout)
		}
		mustContain(t, stderr, "只有隧道接入点拥有可回显的凭据", "400 message")
		mustContain(t, stderr, "hive endpoints get "+endpointIDFixture, "400 next step")
	})

	t.Run("404 keeps the uniform message", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusNotFound, `{"code":"E_NOT_FOUND","message":"接入点不存在"}`
		})
		code, stdout, stderr := runCLI(t, app, "", "endpoints", "credentials", "someone-elses-id")
		if code != 1 {
			t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q", stdout)
		}
		mustContain(t, stderr, "接入点不存在", "404 message")
		mustContain(t, stderr, "hive endpoints list", "404 next step")
		if log.count() != 1 {
			t.Fatalf("404 must stop before /credentials (calls=%d)", log.count())
		}
	})

	t.Run("bad config-out path fails before any request", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			t.Error("a bad --config-out must not reach the API")
			return http.StatusOK, `{}`
		})
		path := filepath.Join(t.TempDir(), "missing", "frpc.toml")
		code, _, stderr := runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture, "--config-out", path)
		if code != 2 {
			t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
		}
		mustContain(t, stderr, "凭据输出目录不可用", "path validation")
		if log.count() != 0 {
			t.Fatalf("requests = %d", log.count())
		}
	})

	t.Run("reads take no --yes flag", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			t.Error("--yes is a usage error for reads")
			return http.StatusOK, `{}`
		})
		code, _, stderr := runCLI(t, app, "", "endpoints", "credentials", endpointIDFixture, "--yes")
		if code != 2 {
			t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
		}
		mustContain(t, stderr, "unknown flag", "unknown flag")
		if log.count() != 0 {
			t.Fatalf("requests = %d", log.count())
		}
	})
}

func TestEndpointsBandwidth(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"limitKbps":16000,"allocatedKbps":8000,"fixedKbps":8000,
"elasticPoolKbps":6000,"elasticWeightTotal":3,"turnKbps":2000,"availableKbps":6000}`
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "bandwidth")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"总额度", "16000 kbps", "固定已预留", "8000 kbps",
		"弹性共享池", "6000 kbps", "弹性权重和", "TURN 预留", "2000 kbps", "剩余可固定"} {
		mustContain(t, stdout, want, "bandwidth table")
	}

	// The documented path is the flat sibling `hive endpoints set-turn`.
	code, _, stderr = runCLI(t, app, "", "endpoints", "set-turn", "--kbps", "3000")
	if code != 2 {
		t.Fatalf("set-turn exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 1 {
		t.Fatalf("requests = %d", log.count())
	}

	// The pre-fix nested path must not be executable any more.
	if code, _, _ := runCLI(t, app, "", "endpoints", "bandwidth", "set-turn", "--kbps", "3000", "--yes"); code != 2 {
		t.Errorf("nested bandwidth set-turn exit = %d, want 2 (usage error)", code)
	}

	code, _, stderr = runCLI(t, app, "", "endpoints", "set-turn", "--kbps", "3000", "--yes")
	if code != 0 {
		t.Fatalf("set-turn yes exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	call := calls[len(calls)-1]
	if call.Method != http.MethodPut || call.Path != "/api/endpoints/bandwidth" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	body := decodeCallBody(t, call.Body)
	if body["turnBandwidthKbps"] != float64(3000) {
		t.Fatalf("body = %#v", body)
	}

	for _, args := range [][]string{
		{"endpoints", "set-turn", "--yes"},
		{"endpoints", "set-turn", "--kbps", "-1", "--yes"},
		{"endpoints", "set-turn", "--kbps", "10000001", "--yes"},
	} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestEndpointsOptions(t *testing.T) {
	const options = `{"siteDomain":"site.fde2e.com","labelPattern":"^[a-z0-9]([a-z0-9-]{0,29}[a-z0-9])?$",
"maxLabelLength":31,"reservedLabels":["www"],"modes":["proxy","tunnel"],"protocols":["http","https","tcp"],
"pathModes":["prefix","strip"],"bandwidthModes":["fixed","elastic"],"defaultBandwidthKbps":4000,
"minBandwidthKbps":100,"maxBandwidthKbps":1000000,"defaultBandwidthWeight":1,"maxBandwidthWeight":100,
"accountBandwidthKbps":16000,"turnBandwidthKbps":2000,"allocatedKbps":8000,"fixedAllocatedKbps":8000,
"elasticPoolKbps":6000,"elasticWeightTotal":3,"availableKbps":6000,"maxHeaders":10,"maxHeaderValueBytes":4096,
"defaultTarget":{"host":"127.0.0.1","port":8788},"frps":{"serverAddr":"tunnel.fde2e.com","serverPort":13790,"tls":true},
"username":"alice","labelSuffix":"-alice","example":"app-alice-alice.site.fde2e.com"}`
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, options
	})
	code, stdout, stderr := runCLI(t, app, "", "endpoints", "options")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("default output must be JSON: %v\n%s", err, stdout)
	}
	if decoded["siteDomain"] != "site.fde2e.com" {
		t.Fatalf("siteDomain = %#v", decoded["siteDomain"])
	}

	code, stdout, stderr = runCLI(t, app, "", "endpoints", "options", "-o", "table")
	if code != 0 {
		t.Fatalf("table exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "siteDomain", "table")
	mustContain(t, stdout, "site.fde2e.com", "table")
	for _, want := range []string{"bandwidthModes", "fixed elastic", "defaultBandwidthWeight",
		"maxBandwidthWeight", "elasticPoolKbps", "labelSuffix"} {
		mustContain(t, stdout, want, "options table")
	}
}

func TestEndpointsErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantStderr []string
	}{
		{
			name:       "401",
			status:     http.StatusUnauthorized,
			body:       `{"code":"E_UNAUTHENTICATED","message":"请先登录"}`,
			wantStderr: []string{"请先登录", "hive auth login"},
		},
		{
			name:       "403 admin",
			status:     http.StatusForbidden,
			body:       `{"code":"E_FORBIDDEN","message":"此操作需要管理员权限"}`,
			wantStderr: []string{"此操作需要管理员权限", "需要管理员能力"},
		},
		{
			name:       "409 label conflict",
			status:     http.StatusConflict,
			body:       `{"code":"E_CONFLICT","message":"label 已被占用","hint":"换一个 label"}  `,
			wantStderr: []string{"label 已被占用", "换一个名称"},
		},
		{
			name:       "409 bandwidth",
			status:     http.StatusConflict,
			body:       `{"code":"E_BANDWIDTH_EXHAUSTED","message":"带宽额度不足","hint":"limit=16000 allocated=15000 turn=2000"}`,
			wantStderr: []string{"带宽额度不足", "limit=16000", "hive endpoints bandwidth"},
		},
		{
			name:       "503 non-hive",
			status:     http.StatusServiceUnavailable,
			body:       `gateway down`,
			wantStderr: []string{"HTTP 503", "服务暂时不可用"},
		},
		{
			name:       "404",
			status:     http.StatusNotFound,
			body:       `{"code":"E_NOT_FOUND","message":"接入点不存在"}`,
			wantStderr: []string{"接入点不存在", "hive endpoints list"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
				return tc.status, tc.body
			})
			code, stdout, stderr := runCLI(t, app, "", "endpoints", "get", "whatever")
			if code != 1 {
				t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
			}
			if stdout != "" {
				t.Fatalf("stdout = %q", stdout)
			}
			for _, want := range tc.wantStderr {
				mustContain(t, stderr, want, "stderr")
			}
		})
	}
}

func TestParseExpiryFlag(t *testing.T) {
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		raw     string
		wantSet bool
		wantNil bool
		wantErr bool
	}{
		{"", false, true, false},
		{"never", true, true, false},
		{"NEVER", true, true, false},
		{"30d", true, false, false},
		{"168h", true, false, false},
		{"2027-01-01T00:00:00Z", true, false, false},
		{"soon", false, false, true},
		{"0d", false, false, true},
		{"2020-01-01T00:00:00Z", false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			value, set, err := parseExpiryFlag(tc.raw, now)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr=%v", err, tc.wantErr)
			}
			if err != nil {
				return
			}
			if set != tc.wantSet {
				t.Fatalf("set = %v, want %v", set, tc.wantSet)
			}
			if tc.wantNil {
				if value != nil {
					t.Fatalf("value = %#v, want nil", value)
				}
				return
			}
			if value == nil {
				t.Fatal("value = nil")
			}
			parsed, parseErr := time.Parse(time.RFC3339, *value)
			if parseErr != nil || !parsed.After(now) {
				t.Fatalf("value = %q (err=%v)", *value, parseErr)
			}
		})
	}
	if value, _, _ := parseExpiryFlag("30d", now); value == nil ||
		*value != "2026-12-11T12:00:00Z" {
		t.Fatalf("30d = %#v", value)
	}
	if value, _, _ := parseExpiryFlag("168h", now); value == nil ||
		*value != "2026-11-18T12:00:00Z" {
		t.Fatalf("168h = %#v", value)
	}
}

func TestParseHeaderFlags(t *testing.T) {
	headers, err := parseHeaderFlags([]string{"A=1", "B=x=y"})
	if err != nil || headers["A"] != "1" || headers["B"] != "x=y" {
		t.Fatalf("headers = %#v (err=%v)", headers, err)
	}
	if _, err := parseHeaderFlags([]string{"no-equals secret"}); err == nil {
		t.Fatal("expected an error for a malformed header")
	} else if strings.Contains(err.Error(), "secret") {
		t.Fatalf("error leaked the header value: %v", err)
	}
	if _, err := parseHeaderFlags([]string{"A=1", "A=2"}); err == nil {
		t.Fatal("expected a duplicate-key error")
	}
}
