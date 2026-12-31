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
		{RealmLabel("internal"), "内部"},
		{RealmLabel("external"), "外部"},
		{ActorKindLabel("human"), "人类"},
		{ActorKindLabel("agent"), "AI 员工"},
		{AccountStatusLabel("active"), "正常"},
		{AccountStatusLabel("banned"), "已封禁"},
		{CreatedViaLabel("internal"), "管理员代开"},
		{CapabilitySourceLabel("manual"), "手动授予"},
		{CapabilitySourceLabel("template"), "权限模板"},
		{CapabilitySourceLabel("app"), "应用授权"},
		{CapabilitySourceLabel("admin"), "管理员直通"},
		{SeverityLabel("warning"), "提醒"},
		{EventTypeLabel("login.ok"), "登录成功"},
		{EventTypeLabel("points.transfer.create"), "发起积分转账"},
		{EventTypeLabel("points.transfer.confirm"), "确认积分转账并结算"},
		{EventTypeLabel("points.transfer.cancel"), "取消积分转账"},
		{EventTypeLabel("me.order.cancelled"), "取消订单"},
		{EventTypeLabel("avatar.update"), "更新头像"},
		{EventTypeLabel("avatar.remove"), "移除头像"},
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

func TestReasonLabels(t *testing.T) {
	cases := []struct {
		reason string
		want   string
	}{
		{"invalid_token", "登录凭证无效或已过期"},
		{"client_mismatch", "令牌客户端不匹配"},
		{"client_disabled", "OIDC 客户端已停用"},
		{"invalid_scope", "令牌缺少必要权限范围"},
		{"account_inactive", "账号不可用"},
		{"password_change_required", "需要先修改初始密码"},
	}
	for _, tc := range cases {
		got, ok := ReasonLabel(tc.reason)
		if !ok || got != tc.want {
			t.Errorf("ReasonLabel(%q) = (%q, %v), want (%q, true)", tc.reason, got, ok, tc.want)
		}
	}
	if _, ok := ReasonLabel("never_seen"); ok {
		t.Error("ReasonLabel(never_seen) unexpectedly defined")
	}
}
