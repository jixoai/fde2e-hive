package tunnel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeStore struct {
	mu        sync.Mutex
	tunnels   map[string]*Tunnel
	lookupErr error
	pingErr   error
	recordErr error
	records   []AuditRecord
	pingCalls int
}

func (f *fakeStore) Lookup(_ context.Context, tunnelID string) (*Tunnel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	return f.tunnels[tunnelID], nil
}

func (f *fakeStore) Record(_ context.Context, rec AuditRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, rec)
	return f.recordErr
}

func (f *fakeStore) Ping(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pingCalls++
	return f.pingErr
}

func (f *fakeStore) recorded() []AuditRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]AuditRecord, len(f.records))
	copy(out, f.records)
	return out
}

func testConfig() Config {
	return Config{
		PluginAddr:         "127.0.0.1:0",
		PluginSecret:       strings.Repeat("s", MinPluginSecretLength),
		DatabaseURL:        "postgres://hive:hive@127.0.0.1:15432/hive_go_dev",
		SubdomainHost:      "site.fde2e.com",
		MaxActiveChannels:  DefaultMaxActiveChannels,
		DailyCreateLimit:   DefaultDailyCreateLimit,
		DefaultExpiresDays: DefaultExpiresDays,
		LogLevel:           slog.LevelError,
		ShutdownTimeout:    2 * time.Second,
		ReadyTimeout:       time.Second,
	}
}

func newTestServer(t *testing.T, store Store) *Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server, err := NewServer(testConfig(), store, logger)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return server
}

func sampleTunnel(token string) *Tunnel {
	hash := sha256.Sum256([]byte(token))
	expiresAt := time.Now().Add(time.Hour)
	return &Tunnel{
		ID:                     "11111111-1111-4111-8111-111111111111",
		AccountID:              "22222222-2222-4222-8222-222222222222",
		Username:               "tuser",
		Name:                   "app",
		Subdomain:              "app-tuser",
		TokenHash:              hex.EncodeToString(hash[:]),
		Mode:                   "tunnel",
		Protocol:               "http",
		TargetHost:             "127.0.0.1",
		TargetPort:             8788,
		EffectiveBandwidthKbps: 4000,
		Status:                 "active",
		AccountStatus:          "active",
		ExpiresAt:              &expiresAt,
	}
}

func sampleTCPTunnel(token string) *Tunnel {
	channel := sampleTunnel(token)
	channel.Protocol = "tcp"
	channel.RemotePort = 20001
	return channel
}

func loginBody(tunnelID, token string) map[string]any {
	return map[string]any{
		"version": "0.62.1",
		"op":      "Login",
		"content": map[string]any{
			"user":           "",
			"run_id":         "run-login",
			"metas":          map[string]string{"channelId": tunnelID, "channelToken": token},
			"client_address": "203.0.113.9:12345",
		},
	}
}

func newProxyBody(tunnelID, token string) map[string]any {
	return map[string]any{
		"version": "0.62.1",
		"op":      "NewProxy",
		"content": map[string]any{
			"user": map[string]any{
				"user":   "",
				"run_id": "run-proxy",
				"metas":  map[string]string{"channelId": tunnelID, "channelToken": token},
			},
			"channelToken":   token,
			"proxy_name":     TunnelProxyName(tunnelID),
			"proxy_type":     "http",
			"subdomain":      "app-tuser",
			"custom_domains": []string{},
			"metas": map[string]string{
				"channelId":    tunnelID,
				"channelToken": token,
				"targetHost":   "evil.example",
				"targetPort":   "1",
			},
		},
	}
}

func postPlugin(t *testing.T, server *Server, secret string, body any) (*httptest.ResponseRecorder, pluginResponse) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal plugin body: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/frps/plugin/"+secret, bytes.NewReader(raw))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)

	var response pluginResponse
	if recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode plugin response %q: %v", recorder.Body.String(), err)
		}
	}
	return recorder, response
}

func TestSecretAndTokenComparison(t *testing.T) {
	if SecretMatches("short", strings.Repeat("s", MinPluginSecretLength)) {
		t.Fatal("SecretMatches accepted a different secret")
	}
	if !SecretMatches(strings.Repeat("s", MinPluginSecretLength), strings.Repeat("s", MinPluginSecretLength)) {
		t.Fatal("SecretMatches rejected the configured secret")
	}
	if SecretMatches("", "") {
		t.Fatal("empty expected secret must never match")
	}

	const token = "channel-token-value"
	hash := sha256.Sum256([]byte(token))
	encoded := hex.EncodeToString(hash[:])
	if !TokenMatches(token, encoded) {
		t.Fatal("TokenMatches rejected the correct token")
	}
	if TokenMatches(token+"x", encoded) {
		t.Fatal("TokenMatches accepted a different token")
	}
	if TokenMatches(token, "not-hex") {
		t.Fatal("TokenMatches accepted a malformed hash")
	}
}

func TestPluginRejectsWrongSecret(t *testing.T) {
	store := &fakeStore{}
	server := newTestServer(t, store)

	recorder, response := postPlugin(t, server, "wrong-secret", loginBody(sampleTunnel("tok").ID, "tok"))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
	if !response.Reject || response.RejectReason != "插件路径未授权" {
		t.Fatalf("response = %+v", response)
	}
	if records := store.recorded(); len(records) != 0 {
		t.Fatalf("unauthorized path wrote %d audit rows", len(records))
	}

	missing := httptest.NewRecorder()
	server.Handler().ServeHTTP(missing, httptest.NewRequest(http.MethodPost, "/frps/plugin", strings.NewReader("{}")))
	if missing.Code != http.StatusUnauthorized {
		t.Fatalf("missing secret status = %d, want 401", missing.Code)
	}
}

func TestPluginLoginSuccess(t *testing.T) {
	const token = "valid-channel-token"
	channel := sampleTunnel(token)
	store := &fakeStore{tunnels: map[string]*Tunnel{channel.ID: channel}}
	server := newTestServer(t, store)

	recorder, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(channel.ID, token))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if response.Reject || !response.Unchange {
		t.Fatalf("response = %+v, want allow+unchange", response)
	}

	records := store.recorded()
	if len(records) != 1 {
		t.Fatalf("audit rows = %d, want 1", len(records))
	}
	record := records[0]
	if record.EventType != EventLoginOK || !record.Touch {
		t.Fatalf("record = %+v", record)
	}
	if record.TunnelID != channel.ID || record.AccountID == nil || *record.AccountID != channel.AccountID {
		t.Fatalf("record identity = %+v", record)
	}
	if record.IP != "203.0.113.9" {
		t.Fatalf("audit ip = %q, want the frpc client address", record.IP)
	}
	assertNoSecretInMeta(t, record.Meta, token)
}

func TestPluginLoginRejections(t *testing.T) {
	const token = "valid-channel-token"
	base := sampleTunnel(token)

	cases := []struct {
		name       string
		store      *fakeStore
		body       map[string]any
		wantReason string
		wantEvent  string
	}{
		{
			name:       "unknown tunnel",
			store:      &fakeStore{},
			body:       loginBody(base.ID, token),
			wantReason: "通道不存在",
			wantEvent:  EventLoginFail,
		},
		{
			name: "revoked tunnel",
			store: func() *fakeStore {
				channel := *base
				channel.Status = "revoked"
				return &fakeStore{tunnels: map[string]*Tunnel{channel.ID: &channel}}
			}(),
			body:       loginBody(base.ID, token),
			wantReason: "通道已停用",
			wantEvent:  EventLoginFail,
		},
		{
			name: "expired tunnel",
			store: func() *fakeStore {
				channel := *base
				past := time.Now().Add(-time.Minute)
				channel.ExpiresAt = &past
				return &fakeStore{tunnels: map[string]*Tunnel{channel.ID: &channel}}
			}(),
			body:       loginBody(base.ID, token),
			wantReason: "通道已过期",
			wantEvent:  EventLoginFail,
		},
		{
			name: "expired status",
			store: func() *fakeStore {
				channel := *base
				channel.Status = "expired"
				return &fakeStore{tunnels: map[string]*Tunnel{channel.ID: &channel}}
			}(),
			body:       loginBody(base.ID, token),
			wantReason: "通道已过期",
			wantEvent:  EventLoginFail,
		},
		{
			name: "banned account",
			store: func() *fakeStore {
				channel := *base
				channel.AccountStatus = "banned"
				return &fakeStore{tunnels: map[string]*Tunnel{channel.ID: &channel}}
			}(),
			body:       loginBody(base.ID, token),
			wantReason: "账号已停用",
			wantEvent:  EventLoginFail,
		},
		{
			name:       "invalid token",
			store:      &fakeStore{tunnels: map[string]*Tunnel{base.ID: base}},
			body:       loginBody(base.ID, "wrong-token"),
			wantReason: "通道令牌无效",
			wantEvent:  EventLoginFail,
		},
		{
			name:  "missing credentials",
			store: &fakeStore{tunnels: map[string]*Tunnel{base.ID: base}},
			body: map[string]any{
				"version": "0.62.1",
				"op":      "Login",
				"content": map[string]any{"metas": map[string]string{}},
			},
			wantReason: "缺少通道凭据",
			wantEvent:  EventLoginFail,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newTestServer(t, tc.store)
			recorder, response := postPlugin(t, server, testConfig().PluginSecret, tc.body)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d", recorder.Code)
			}
			if !response.Reject || response.RejectReason != tc.wantReason {
				t.Fatalf("response = %+v, want reject %q", response, tc.wantReason)
			}
			records := tc.store.recorded()
			if len(records) != 1 {
				t.Fatalf("audit rows = %d, want 1", len(records))
			}
			if records[0].EventType != tc.wantEvent || records[0].Touch {
				t.Fatalf("record = %+v", records[0])
			}
			assertNoSecretInMeta(t, records[0].Meta, token)
		})
	}
}

func TestPluginLoginUserMismatch(t *testing.T) {
	const token = "valid-channel-token"
	channel := sampleTunnel(token)
	store := &fakeStore{tunnels: map[string]*Tunnel{channel.ID: channel}}
	server := newTestServer(t, store)

	body := loginBody(channel.ID, token)
	body["content"].(map[string]any)["user"] = "someone-else"
	_, response := postPlugin(t, server, testConfig().PluginSecret, body)
	if !response.Reject || response.RejectReason != "登录用户与通道不匹配" {
		t.Fatalf("response = %+v", response)
	}
	if records := store.recorded(); len(records) != 1 || records[0].Meta["reason"] != "user_mismatch" {
		t.Fatalf("records = %+v", records)
	}
}

func TestPluginNewProxyChangeRewritesRouting(t *testing.T) {
	const token = "valid-channel-token"
	channel := sampleTunnel(token)
	store := &fakeStore{tunnels: map[string]*Tunnel{channel.ID: channel}}
	server := newTestServer(t, store)

	recorder, response := postPlugin(t, server, testConfig().PluginSecret, newProxyBody(channel.ID, token))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if response.Reject || response.Unchange {
		t.Fatalf("response = %+v, want reject=false unchange=false", response)
	}
	content, ok := response.Content.(map[string]any)
	if !ok {
		t.Fatalf("content type = %T", response.Content)
	}
	if content["proxy_name"] != TunnelProxyName(channel.ID) {
		t.Fatalf("proxy_name = %v", content["proxy_name"])
	}
	if content["proxy_type"] != "http" || content["subdomain"] != channel.Subdomain {
		t.Fatalf("canonical routing fields = %v / %v", content["proxy_type"], content["subdomain"])
	}
	if content["bandwidth_limit"] != "488.28125KB" || content["bandwidth_limit_mode"] != "server" {
		t.Fatalf("bandwidth = %v / %v, want 488.28125KB / server",
			content["bandwidth_limit"], content["bandwidth_limit_mode"])
	}
	if _, exists := content["remote_port"]; exists {
		t.Fatal("change content kept remote_port")
	}
	if _, exists := content["custom_domains"]; exists {
		t.Fatal("change content kept custom_domains")
	}
	metas, ok := content["metas"].(map[string]any)
	if !ok {
		t.Fatalf("metas type = %T", content["metas"])
	}
	if metas["targetHost"] != channel.TargetHost || metas["targetPort"] != "8788" {
		t.Fatalf("canonical target metas = %+v", metas)
	}
	if metas["fqdn"] != "app-tuser.site.fde2e.com" {
		t.Fatalf("fqdn meta = %v", metas["fqdn"])
	}
	user, ok := content["user"].(map[string]any)
	if !ok {
		t.Fatalf("user type = %T", content["user"])
	}
	userMetas, _ := user["metas"].(map[string]any)
	if _, exists := userMetas["channelToken"]; exists {
		t.Fatal("change content echoed channelToken")
	}

	records := store.recorded()
	if len(records) != 1 || records[0].EventType != EventProxyOpen || !records[0].Touch {
		t.Fatalf("records = %+v", records)
	}
	assertNoSecretInMeta(t, content, token)
	assertNoSecretInMeta(t, records[0].Meta, token)
	assertNoSecretInMeta(t, metas, token)
	assertNoSecretInMeta(t, userMetas, token)
}

func TestPluginNewProxyRejections(t *testing.T) {
	const token = "valid-channel-token"
	base := sampleTunnel(token)

	cases := []struct {
		name       string
		mutate     func(content map[string]any)
		wantReason string
		wantCode   string
	}{
		{"non-http type", func(c map[string]any) { c["proxy_type"] = "tcp" }, "仅支持 HTTP 类型通道", "proxy_type"},
		{"remote port", func(c map[string]any) { c["remote_port"] = 8080 }, "HTTP 通道不支持 remote_port 端口映射", "remote_port"},
		{"wrong proxy name", func(c map[string]any) { c["proxy_name"] = "tunnel-other" }, "代理名称与通道不匹配", "proxy_name_mismatch"},
		{"wrong subdomain", func(c map[string]any) { c["subdomain"] = "web-other" }, "子域与通道不匹配", "subdomain_mismatch"},
		{"custom domains", func(c map[string]any) { c["custom_domains"] = []string{"evil.example"} }, "不允许自定义域名", "custom_domains"},
		{"locations", func(c map[string]any) { c["locations"] = []string{"/admin"} }, "不支持路径路由", "locations"},
		{"group", func(c map[string]any) { c["group"] = "pool" }, "不支持代理分组", "group"},
		{"group key", func(c map[string]any) { c["group_key"] = "secret" }, "不支持代理分组", "group"},
		{"route by http user", func(c map[string]any) { c["route_by_http_user"] = "alice" }, "不支持按用户路由", "route_by_http_user"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{tunnels: map[string]*Tunnel{base.ID: base}}
			server := newTestServer(t, store)
			body := newProxyBody(base.ID, token)
			tc.mutate(body["content"].(map[string]any))
			_, response := postPlugin(t, server, testConfig().PluginSecret, body)
			if !response.Reject || response.RejectReason != tc.wantReason {
				t.Fatalf("response = %+v, want reject %q", response, tc.wantReason)
			}
			records := store.recorded()
			if len(records) != 1 || records[0].EventType != EventProxyReject {
				t.Fatalf("records = %+v", records)
			}
			if records[0].Meta["reason"] != tc.wantCode {
				t.Fatalf("audit reason = %v, want %s", records[0].Meta["reason"], tc.wantCode)
			}
			assertNoSecretInMeta(t, records[0].Meta, token)
		})
	}
}

func workConnBody(tunnelID, token string) map[string]any {
	return map[string]any{
		"version": "0.62.1",
		"op":      "NewWorkConn",
		"content": map[string]any{
			"user": map[string]any{
				"user":   "",
				"run_id": "run-work",
				"metas":  map[string]string{"channelId": tunnelID, "channelToken": token},
			},
			"run_id": "run-work",
		},
	}
}

func TestPluginNewProxyStripsDangerousFields(t *testing.T) {
	const token = "valid-channel-token"
	channel := sampleTunnel(token)
	store := &fakeStore{tunnels: map[string]*Tunnel{channel.ID: channel}}
	server := newTestServer(t, store)

	body := newProxyBody(channel.ID, token)
	content := body["content"].(map[string]any)
	content["bandwidth_limit"] = "999MB"
	content["bandwidth_limit_mode"] = "client"
	content["host_header_rewrite"] = "evil.example"
	content["headers"] = map[string]string{"X-Injected": "1"}
	content["response_headers"] = map[string]string{"X-Leak": "1"}
	content["http_user"] = "user"
	content["http_pwd"] = "pwd"
	content["use_compression"] = true

	_, response := postPlugin(t, server, testConfig().PluginSecret, body)
	if response.Reject {
		t.Fatalf("response = %+v", response)
	}
	canonical, ok := response.Content.(map[string]any)
	if !ok {
		t.Fatalf("content type = %T", response.Content)
	}
	for _, key := range []string{
		"host_header_rewrite", "headers", "response_headers", "http_user", "http_pwd",
		"use_compression", "use_encryption",
	} {
		if _, exists := canonical[key]; exists {
			t.Errorf("dangerous field %q survived the canonical change", key)
		}
	}
	if canonical["bandwidth_limit"] != "488.28125KB" {
		t.Errorf("bandwidth_limit = %v, want DB-derived 488.28125KB", canonical["bandwidth_limit"])
	}
	if canonical["bandwidth_limit_mode"] != "server" {
		t.Errorf("bandwidth_limit_mode = %v, want server", canonical["bandwidth_limit_mode"])
	}
}

func TestPluginNewProxyTCPCanonical(t *testing.T) {
	const token = "tcp-channel-token"
	channel := sampleTCPTunnel(token)
	store := &fakeStore{tunnels: map[string]*Tunnel{channel.ID: channel}}
	server := newTestServer(t, store)

	body := newProxyBody(channel.ID, token)
	content := body["content"].(map[string]any)
	content["proxy_type"] = "tcp"
	content["remote_port"] = 20001
	delete(content, "subdomain")

	recorder, response := postPlugin(t, server, testConfig().PluginSecret, body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if response.Reject {
		t.Fatalf("response = %+v", response)
	}
	canonical := response.Content.(map[string]any)
	if canonical["proxy_type"] != "tcp" {
		t.Errorf("proxy_type = %v", canonical["proxy_type"])
	}
	if canonical["remote_port"] != float64(20001) {
		t.Errorf("remote_port = %v, want 20001", canonical["remote_port"])
	}
	if _, exists := canonical["subdomain"]; exists {
		t.Error("tcp canonical content kept subdomain")
	}
	if canonical["bandwidth_limit_mode"] != "server" {
		t.Errorf("bandwidth_limit_mode = %v", canonical["bandwidth_limit_mode"])
	}
	metas := canonical["metas"].(map[string]any)
	if metas["remotePort"] != "20001" || metas["protocol"] != "tcp" {
		t.Errorf("tcp metas = %+v", metas)
	}

	// A client-selected remote port must be rejected, not silently rewritten.
	badBody := newProxyBody(channel.ID, token)
	badContent := badBody["content"].(map[string]any)
	badContent["proxy_type"] = "tcp"
	badContent["remote_port"] = 20002
	_, badResponse := postPlugin(t, server, testConfig().PluginSecret, badBody)
	if !badResponse.Reject || badResponse.RejectReason != "remote_port 与接入点分配不一致" {
		t.Fatalf("bad tcp port response = %+v", badResponse)
	}
}

func TestPluginNewWorkConnRevocation(t *testing.T) {
	const token = "work-conn-token"
	channel := sampleTunnel(token)
	store := &fakeStore{tunnels: map[string]*Tunnel{channel.ID: channel}}
	server := newTestServer(t, store)

	// Login seeds the work-conn snapshot.
	if _, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(channel.ID, token)); response.Reject {
		t.Fatalf("login rejected: %+v", response)
	}
	if _, response := postPlugin(t, server, testConfig().PluginSecret, workConnBody(channel.ID, token)); response.Reject {
		t.Fatalf("work conn rejected before revocation: %+v", response)
	}
	if server.workConnCache.Len() != 1 {
		t.Fatalf("work conn cache len = %d, want 1", server.workConnCache.Len())
	}

	// Revocation is DB state in another process; the TTL is the convergence
	// bound. Deleting the cache entry models the post-TTL path immediately.
	revoked := *channel
	revoked.Status = "revoked"
	store.mu.Lock()
	store.tunnels[channel.ID] = &revoked
	store.mu.Unlock()
	server.workConnCache.Delete(channel.ID)

	_, response := postPlugin(t, server, testConfig().PluginSecret, workConnBody(channel.ID, token))
	if !response.Reject || response.RejectReason != "通道已停用" {
		t.Fatalf("revoked work conn response = %+v", response)
	}
	records := store.recorded()
	found := false
	for _, record := range records {
		if record.EventType == EventWorkConnReject {
			found = true
			if record.Meta["reason"] != "channel_inactive" {
				t.Errorf("audit reason = %v", record.Meta["reason"])
			}
		}
	}
	if !found {
		t.Errorf("no %s audit row in %+v", EventWorkConnReject, records)
	}
}

func TestPluginPingRejectsRevokedAndForcesReconnect(t *testing.T) {
	const token = "ping-token"
	channel := sampleTunnel(token)
	store := &fakeStore{tunnels: map[string]*Tunnel{channel.ID: channel}}
	server := newTestServer(t, store)

	if _, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(channel.ID, token)); response.Reject {
		t.Fatalf("login rejected: %+v", response)
	}
	ping := map[string]any{
		"version": "0.62.1",
		"op":      "Ping",
		"content": map[string]any{
			"user": map[string]any{
				"user":   "",
				"run_id": "run-login",
				"metas":  map[string]string{"channelId": channel.ID, "channelToken": token},
			},
		},
	}
	if _, response := postPlugin(t, server, testConfig().PluginSecret, ping); response.Reject {
		t.Fatalf("active ping rejected: %+v", response)
	}

	revoked := *channel
	revoked.Status = "revoked"
	store.mu.Lock()
	store.tunnels[channel.ID] = &revoked
	store.mu.Unlock()
	server.workConnCache.Delete(channel.ID)
	if _, response := postPlugin(t, server, testConfig().PluginSecret, ping); !response.Reject || response.RejectReason != "通道已停用" {
		t.Fatalf("revoked ping response = %+v, want a reject that closes the frpc session", response)
	}
	found := false
	for _, record := range store.recorded() {
		if record.EventType == EventPingReject {
			found = true
		}
	}
	if !found {
		t.Errorf("no %s audit row", EventPingReject)
	}
}

func TestPluginCloseProxyClearsCache(t *testing.T) {
	const token = "close-proxy-token"
	channel := sampleTunnel(token)
	store := &fakeStore{tunnels: map[string]*Tunnel{channel.ID: channel}}
	server := newTestServer(t, store)

	if _, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(channel.ID, token)); response.Reject {
		t.Fatalf("login rejected: %+v", response)
	}
	closeBody := map[string]any{
		"version": "0.62.1",
		"op":      "CloseProxy",
		"content": map[string]any{
			"user": map[string]any{
				"user":   "",
				"run_id": "run-login",
				"metas":  map[string]string{"channelId": channel.ID, "channelToken": token},
			},
			"proxy_name": TunnelProxyName(channel.ID),
		},
	}
	if _, response := postPlugin(t, server, testConfig().PluginSecret, closeBody); response.Reject {
		t.Fatalf("close proxy rejected: %+v", response)
	}
	if server.workConnCache.Len() != 0 {
		t.Errorf("work conn cache len = %d after CloseProxy, want 0", server.workConnCache.Len())
	}
}

func TestPluginProtocolErrors(t *testing.T) {
	store := &fakeStore{}
	server := newTestServer(t, store)

	request := httptest.NewRequest(http.MethodPost, "/frps/plugin/"+testConfig().PluginSecret, strings.NewReader("{"))
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("invalid json status = %d, want 200 with a frp reject", recorder.Code)
	}
	var response pluginResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.Reject || response.RejectReason != "请求格式无效" {
		t.Fatalf("invalid json response = %+v", response)
	}

	_, unsupported := postPlugin(t, server, testConfig().PluginSecret, map[string]any{
		"version": "0.62.1",
		"op":      "NotAnOp",
		"content": map[string]any{},
	})
	if !unsupported.Reject || unsupported.RejectReason != "不支持的插件操作" {
		t.Fatalf("unsupported response = %+v", unsupported)
	}

	records := store.recorded()
	if len(records) != 2 || records[0].EventType != EventPluginReject {
		t.Fatalf("records = %+v", records)
	}
}

func TestPluginStoreFailureRejects(t *testing.T) {
	const token = "valid-channel-token"
	channel := sampleTunnel(token)

	t.Run("audit failure is a rejection", func(t *testing.T) {
		store := &fakeStore{
			tunnels:   map[string]*Tunnel{channel.ID: channel},
			recordErr: errors.New("audit table unavailable"),
		}
		server := newTestServer(t, store)
		_, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(channel.ID, token))
		if !response.Reject || response.RejectReason != "服务暂时不可用，请稍后重试" {
			t.Fatalf("response = %+v", response)
		}
	})

	t.Run("inactive race is a rejection", func(t *testing.T) {
		store := &fakeStore{
			tunnels:   map[string]*Tunnel{channel.ID: channel},
			recordErr: ErrTunnelInactive,
		}
		server := newTestServer(t, store)
		_, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(channel.ID, token))
		if !response.Reject || response.RejectReason != "通道已失效" {
			t.Fatalf("response = %+v", response)
		}
	})

	t.Run("lookup failure is a rejection", func(t *testing.T) {
		store := &fakeStore{lookupErr: errors.New("database down")}
		server := newTestServer(t, store)
		_, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(channel.ID, token))
		if !response.Reject || response.RejectReason != "服务暂时不可用，请稍后重试" {
			t.Fatalf("response = %+v", response)
		}
	})
}

func TestHealthEndpoints(t *testing.T) {
	store := &fakeStore{pingErr: errors.New("database down")}
	server := newTestServer(t, store)

	health := httptest.NewRecorder()
	server.Handler().ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"ok":true`) {
		t.Fatalf("healthz = %d %s", health.Code, health.Body.String())
	}

	ready := httptest.NewRecorder()
	server.Handler().ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if ready.Code != http.StatusServiceUnavailable || !strings.Contains(ready.Body.String(), `"ok":false`) {
		t.Fatalf("readyz = %d %s", ready.Code, ready.Body.String())
	}

	store.mu.Lock()
	store.pingErr = nil
	store.mu.Unlock()
	ready = httptest.NewRecorder()
	server.Handler().ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if ready.Code != http.StatusOK || !strings.Contains(ready.Body.String(), `"ok":true`) {
		t.Fatalf("readyz after recovery = %d %s", ready.Code, ready.Body.String())
	}
}

func TestServeGracefulShutdownReleasesPort(t *testing.T) {
	server := newTestServer(t, &fakeStore{})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, listener) }()

	deadline := time.Now().Add(3 * time.Second)
	for {
		response, err := http.Get("http://" + address + "/healthz")
		if err == nil {
			response.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("server did not start: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after shutdown")
	}

	relisten, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("listener port was not released: %v", err)
	}
	relisten.Close()
}

func assertNoSecretInMeta(t *testing.T, meta map[string]any, secret string) {
	t.Helper()
	text := fmt.Sprintf("%v", meta)
	if strings.Contains(text, secret) {
		t.Fatalf("audit/change metadata echoed the secret: %v", meta)
	}
}
