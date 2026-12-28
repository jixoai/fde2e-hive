package humanize

import (
	"testing"
	"time"
)

func TestEnumLabels(t *testing.T) {
	cases := []struct {
		got, want string
	}{
		{RoleLabel("admin"), "管理员"},
		{RoleLabel("user"), "成员"},
		{RoleLabel("other"), "未知角色"},
		{KindLabel("personal"), "主账号"},
		{KindLabel("sub"), "子账号"},
		{KindLabel("user"), "普通用户"},
		{AccountStatusLabel("active"), "正常"},
		{AccountStatusLabel("banned"), "已封禁"},
		{CreatedViaLabel("internal"), "管理员代开"},
		{CapabilitySourceLabel("manual"), "手动授予"},
		{CapabilitySourceLabel("admin"), "管理员直通"},
		{SeverityLabel("warning"), "提醒"},
		{EventTypeLabel("login.ok"), "登录成功"},
		{EventTypeLabel("never.seen"), "其他事件"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("label = %q, want %q", tc.got, tc.want)
		}
	}
}

func TestRelativeTime(t *testing.T) {
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		at   time.Time
		want string
	}{
		{now.Add(-10 * time.Second), "刚刚"},
		{now.Add(-5 * time.Minute), "5 分钟前"},
		{now.Add(-3 * time.Hour), "3 小时前"},
		{now.Add(-2 * 24 * time.Hour), "2 天前"},
		{now.Add(2 * time.Minute), "刚刚"},
		{time.Time{}, "—"},
	}
	for _, tc := range cases {
		if got := RelativeTime(tc.at, now); got != tc.want {
			t.Errorf("RelativeTime(%v) = %q, want %q", tc.at, got, tc.want)
		}
	}
	old := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if got := RelativeTime(old, now); got != "2026-01-02" {
		t.Errorf("RelativeTime(old) = %q, want the date", got)
	}
}
