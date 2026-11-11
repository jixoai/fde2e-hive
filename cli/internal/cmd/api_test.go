package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
)

func apiTestApp(t *testing.T, handler http.Handler) (*App, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	app := testApp(t, server)
	seedCredential(t, app, credentials.Credential{
		Token:     "api-test-value",
		TokenID:   "tok-1",
		Origin:    server.URL,
		ExpiresAt: "2030-01-01T00:00:00Z",
	})
	return app, server
}

func TestAPIErrorMapping(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		body         string
		wantCode     int
		wantContains []string
	}{
		{
			name:         "unauthenticated",
			status:       http.StatusUnauthorized,
			body:         `{"code":"E_UNAUTHENTICATED","message":"请先登录","hint":"登录状态可能已过期","action":"请重新登录"}`,
			wantCode:     1,
			wantContains: []string{"请先登录", "E_UNAUTHENTICATED", "hive auth login"},
		},
		{
			name:         "banned",
			status:       http.StatusForbidden,
			body:         `{"code":"E_ACCOUNT_BANNED","message":"账号已被禁用，请联系管理员"}`,
			wantCode:     1,
			wantContains: []string{"账号已被禁用", "联系 Hive 管理员"},
		},
		{
			name:         "password change required",
			status:       http.StatusForbidden,
			body:         `{"code":"E_PASSWORD_CHANGE_REQUIRED","message":"首次登录须先修改初始密码"}`,
			wantCode:     1,
			wantContains: []string{"首次登录须先修改初始密码", "网页端修改"},
		},
		{
			name:         "validation details",
			status:       http.StatusBadRequest,
			body:         `{"code":"E_VALIDATION","message":"参数校验失败","technical":{"details":[{"message":"pageSize 越界","location":"query.pageSize"}]}}`,
			wantCode:     1,
			wantContains: []string{"参数校验失败", "[query.pageSize] pageSize 越界"},
		},
		{
			name:         "non-hive body",
			status:       http.StatusBadGateway,
			body:         `<html>bad gateway</html>`,
			wantCode:     1,
			wantContains: []string{"不是 Hive 错误格式"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			code, stdout, stderr := runCLI(t, app, "", "api", "GET", "/api/anything")
			if code != tc.wantCode {
				t.Fatalf("exit code = %d, want %d\nstderr=%s", code, tc.wantCode, stderr)
			}
			if stdout != "" {
				t.Fatalf("stdout should be empty on error, got %q", stdout)
			}
			for _, want := range tc.wantContains {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr missing %q:\n%s", want, stderr)
				}
			}
			if strings.Contains(stdout+stderr, "api-test-value") {
				t.Fatal("credential leaked into command output")
			}
		})
	}
}

func TestAPISendsAuthAndBody(t *testing.T) {
	var seenMethod, seenAuth, seenBody string
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod = r.Method
		seenAuth = r.Header.Get("Authorization")
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		encoded, _ := json.Marshal(payload)
		seenBody = string(encoded)
		writeJSON(w, http.StatusOK, `{"ok":true,"id":"tok-2"}`)
	}))
	_ = server

	code, stdout, stderr := runCLI(t, app, "", "api", "post", "/api/tokens", "-d", `{"name":"ci"}`)
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	if seenMethod != http.MethodPost {
		t.Fatalf("method = %q", seenMethod)
	}
	if seenAuth != "Bearer api-test-value" {
		t.Fatalf("Authorization = %q", seenAuth)
	}
	if seenBody != `{"name":"ci"}` {
		t.Fatalf("body = %q", seenBody)
	}
	if !strings.Contains(stdout, `"ok": true`) {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestAPIYAMLOutput(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{"name":"hive","count":2}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "api", "GET", "/api/meta", "-o", "yaml")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "name: hive") || !strings.Contains(stdout, "count: 2") {
		t.Fatalf("yaml output = %s", stdout)
	}
}

func TestAPINonJSONSuccessPassthrough(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("plain response"))
	}))
	code, stdout, _ := runCLI(t, app, "", "api", "GET", "/healthz")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if stdout != "plain response\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestAPIUsageErrors(t *testing.T) {
	app, _ := apiTestApp(t, http.NotFoundHandler())
	cases := [][]string{
		{"api", "GET"},
		{"api", "TRACE", "/api/auth/me"},
		{"api", "GET", "api/auth/me"},
		{"api", "GET", "/api/auth/me", "-d", "not-json"},
		{"api", "GET", "/api/auth/me", "-o", "table"},
	}
	for _, args := range cases {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit code = %d, want 2", args, code)
		}
	}
}

func TestAPIRefusesRedirects(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example.com/steal", http.StatusFound)
	}))
	code, _, stderr := runCLI(t, app, "", "api", "GET", "/api/auth/me")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "重定向") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestAPIRequiresLogin(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	code, _, stderr := runCLI(t, app, "", "api", "GET", "/api/auth/me")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "未登录") {
		t.Fatalf("stderr = %s", stderr)
	}
}
