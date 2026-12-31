package audit

import (
	"strings"
	"testing"
)

func TestSummaryIsHumanAndReasonAware(t *testing.T) {
	cases := []struct {
		eventType string
		reason    string
		want      string
	}{
		{"login.ok", "", "登录成功"},
		{"login.fail", "invalid_credentials", "登录失败：用户名或密码错误"},
		{"login.fail", "banned", "登录失败：账号已被禁用"},
		{"login.fail", "unknown-reason", "登录失败"},
		{"logout", "", "退出登录"},
		{"token.create", "", "创建令牌"},
		{"me.order.cancelled", "", "取消订单"},
		{"something.unmapped", "", "其他事件"},
	}
	for _, tc := range cases {
		if got := Summary(tc.eventType, tc.reason); got != tc.want {
			t.Errorf("Summary(%q, %q) = %q, want %q", tc.eventType, tc.reason, got, tc.want)
		}
	}
}

func TestCleanIPRejectsMalformedValues(t *testing.T) {
	valid := "127.0.0.1"
	if got := cleanIP(&valid); got == nil || *got != valid {
		t.Errorf("cleanIP(%q) = %v, want the value", valid, got)
	}
	for _, bad := range []string{"", "   ", "1.2.3.4; DROP TABLE", "not-an-ip", "127.0.0.1\u0000"} {
		value := bad
		if got := cleanIP(&value); got != nil {
			t.Errorf("cleanIP(%q) = %q, want nil", bad, *got)
		}
	}
	if got := cleanIP(nil); got != nil {
		t.Errorf("cleanIP(nil) = %q, want nil", *got)
	}
}

func TestSanitizeMapStripsNulAndBoundsDepth(t *testing.T) {
	in := map[string]any{
		"username": "bad\u0000name",
		"nested": map[string]any{
			"deep": "a\u0000b",
		},
		"list": []any{"x\u0000", map[string]any{"k": "v\u0000"}},
	}
	out := sanitizeMap(in)
	if out["username"] != "badname" {
		t.Errorf("username = %q, want NUL stripped", out["username"])
	}
	nested := out["nested"].(map[string]any)
	if nested["deep"] != "ab" {
		t.Errorf("nested.deep = %q, want NUL stripped", nested["deep"])
	}
	list := out["list"].([]any)
	if list[0] != "x" {
		t.Errorf("list[0] = %q, want NUL stripped", list[0])
	}
	if list[1].(map[string]any)["k"] != "v" {
		t.Errorf("list[1].k = %q, want NUL stripped", list[1].(map[string]any)["k"])
	}
	if out := sanitizeMap(nil); out == nil || len(out) != 0 {
		t.Errorf("sanitizeMap(nil) = %v, want an empty map", out)
	}
}

func TestTruncateBoundsLongValues(t *testing.T) {
	long := strings.Repeat("好", 400)
	if got := truncate(long, 300); len([]rune(got)) != 300 {
		t.Errorf("truncate rune length = %d, want 300", len([]rune(got)))
	}
	if got := truncate("short", 300); got != "short" {
		t.Errorf("truncate(short) = %q", got)
	}
}
