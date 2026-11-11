package apiclient

import (
	"encoding/json"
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
