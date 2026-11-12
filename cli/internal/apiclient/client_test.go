package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestParseErrorContract(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"code":    "E_VALIDATION",
		"message": "参数校验失败",
		"hint":    "检查字段",
		"action":  "修改后重试",
		"technical": map[string]any{
			"details": []map[string]string{{"message": "越界", "location": "query.pageSize"}},
		},
	})
	apiErr := parseError(400, payload)
	if apiErr.Code != "E_VALIDATION" || apiErr.Status != 400 {
		t.Fatalf("error = %#v", apiErr)
	}
	if got := apiErr.Error(); got != "参数校验失败（E_VALIDATION）" {
		t.Fatalf("Error() = %q", got)
	}
	if len(apiErr.Details) != 1 || apiErr.Details[0].Location != "query.pageSize" {
		t.Fatalf("details = %#v", apiErr.Details)
	}
}

func TestParseErrorNonHiveBody(t *testing.T) {
	apiErr := parseError(502, []byte("<html>bad gateway</html>"))
	if apiErr.Status != 502 || apiErr.Code != "" {
		t.Fatalf("error = %#v", apiErr)
	}
	if got := apiErr.Error(); got != "请求失败（HTTP 502），响应不是 Hive 错误格式" {
		t.Fatalf("Error() = %q", got)
	}
}

func TestFriendlyMessages(t *testing.T) {
	cases := []struct {
		code       string
		wantHint   string
		wantAction string
	}{
		{"E_UNAUTHENTICATED", "", "hive auth login"},
		{"E_ACCOUNT_BANNED", "账号已被管理员禁用", "联系 Hive 管理员"},
		{"E_PASSWORD_CHANGE_REQUIRED", "", "网页端修改初始密码"},
		{"E_RATE_LIMITED", "", "稍后重试"},
	}
	for _, tc := range cases {
		apiErr := &Error{Status: 403, Code: tc.code}
		if tc.wantHint != "" {
			if got := apiErr.HintText(); !strings.Contains(got, tc.wantHint) {
				t.Errorf("%s hint = %q, want %q", tc.code, got, tc.wantHint)
			}
		}
		if got := apiErr.ActionText(); !strings.Contains(got, tc.wantAction) {
			t.Errorf("%s action = %q, want %q", tc.code, got, tc.wantAction)
		}
	}
}

func TestWithQuery(t *testing.T) {
	values := url.Values{}
	values.Set("b", "2")
	values.Set("a", "1")
	if got := WithQuery("/api/audit", values); got != "/api/audit?a=1&b=2" {
		t.Fatalf("WithQuery = %q", got)
	}
	if got := WithQuery("/api/audit?existing=1", values); got != "/api/audit?existing=1&a=1&b=2" {
		t.Fatalf("WithQuery existing = %q", got)
	}
	if got := WithQuery("/api/audit", url.Values{}); got != "/api/audit" {
		t.Fatalf("WithQuery empty = %q", got)
	}
}

func TestFriendlyMessagesApps(t *testing.T) {
	cases := map[string][]string{
		"E_APP_NOT_CONFIGURED":  {"该应用尚未接入 Hive", "管理员"},
		"E_APP_UPSTREAM_DENIED": {"应用拒绝了本次访问", "应用侧授权"},
		"E_APP_UNAVAILABLE":     {"应用暂时不可用", "稍后重试"},
		"E_RATE_LIMITED":        {"请求过于频繁", "稍后重试"},
	}
	for code, wants := range cases {
		apiErr := &Error{Status: 503, Code: code}
		text := apiErr.Error() + " " + apiErr.HintText() + " " + apiErr.ActionText()
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s text = %q, missing %q", code, text, want)
			}
		}
	}
}

func TestErrorHintAndActionOverrides(t *testing.T) {
	apiErr := &Error{Status: 403, Code: "E_FORBIDDEN", Message: "此操作需要能力：skills:read",
		Hint: "当前账号未被授予该能力"}
	apiErr.AddHint("本命令需要 skills:read 能力。")
	if got := apiErr.HintText(); !strings.Contains(got, "当前账号未被授予该能力") ||
		!strings.Contains(got, "本命令需要 skills:read 能力") {
		t.Fatalf("AddHint result = %q", got)
	}

	notFound := &Error{Status: 404, Code: "E_NOT_FOUND", Message: "不存在"}
	notFound.OverrideAction("用 `hive skills catalog` 确认名称")
	if got := notFound.ActionText(); got != "用 `hive skills catalog` 确认名称" {
		t.Fatalf("OverrideAction result = %q", got)
	}
	// The server-provided action must stay reachable for codes without an
	// override, otherwise error bodies lose their own next step.
	plain := &Error{Status: 400, Code: "E_VALIDATION", Action: "修改后重试"}
	if got := plain.ActionText(); got != "修改后重试" {
		t.Fatalf("server action lost: %q", got)
	}
}

func TestStreamCopiesBodyAndMapsErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write([]byte("tarball"))
		case "/missing":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"E_NOT_FOUND","message":"不存在"}`))
		default:
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(http.StatusFound)
		}
	}))
	t.Cleanup(server.Close)

	client := New(server.URL, "token-value", server.Client(), "hive-cli/test")
	var buffer bytes.Buffer
	written, _, err := client.Stream(context.Background(), Request{Method: "GET", Path: "/ok"}, &buffer)
	if err != nil {
		t.Fatalf("Stream ok: %v", err)
	}
	if written != int64(len("tarball")) || buffer.String() != "tarball" {
		t.Fatalf("written=%d body=%q", written, buffer.String())
	}

	var discarded bytes.Buffer
	if _, _, err := client.Stream(context.Background(), Request{Method: "GET", Path: "/missing"}, &discarded); err == nil {
		t.Fatal("expected *Error for a 404")
	} else {
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.Code != "E_NOT_FOUND" {
			t.Fatalf("err = %#v", err)
		}
	}
	if discarded.Len() != 0 {
		t.Fatalf("error body must not reach the writer: %q", discarded.String())
	}

	if _, _, err := client.Stream(context.Background(), Request{Method: "GET", Path: "/redirect"}, &discarded); err == nil {
		t.Fatal("redirects must be refused")
	}
}
