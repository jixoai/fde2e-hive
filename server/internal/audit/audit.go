// Package audit writes append-only audit facts inside the caller's
// transaction. There is intentionally no "best effort" mode here: callers that
// must fail closed (login, logout) return a 5xx and roll back their business
// write when the audit insert fails.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/humanize"
)

// Severity values accepted by the audit_events CHECK constraint.
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityError    = "error"
	SeverityCritical = "critical"
)

// Event is one audit fact. Meta is sanitized before it reaches PostgreSQL.
type Event struct {
	AccountID  *string
	ActorName  string
	EventType  string
	TargetKind string
	TargetID   *string
	Summary    string
	Severity   string
	IP         *string
	UserAgent  *string
	Meta       map[string]any
	// Result is "ok" (default) or "failed". Failed management actions (403/400)
	// record result=failed with a readable reason.
	Result string
}

// Result values accepted by the audit_events.result CHECK constraint.
const (
	ResultOK     = "ok"
	ResultFailed = "failed"
)

// Summary returns the human sentence stored in audit_events.summary.
// `reason` is only meaningful for failures (e.g. login.fail).
func Summary(eventType, reason string) string {
	switch eventType {
	case "login.ok":
		return "登录成功"
	case "login.webauthn.ok":
		return "通行密钥登录成功"
	case "webauthn.credential.add":
		return "添加通行密钥"
	case "webauthn.credential.rename":
		return "重命名通行密钥"
	case "webauthn.credential.remove":
		return "删除通行密钥"
	case "login.fail":
		if label, ok := humanize.ReasonLabel(reason); ok {
			return "登录失败：" + label
		}
		return "登录失败"
	case "logout":
		return "退出登录"
	case "chat.login.ok":
		return "Chat 站点登录成功"
	case "account_attribute.set":
		return "设置账号属性"
	case "account_attribute.delete":
		return "删除账号属性"
	case "points.transfer.create":
		return "发起积分转账"
	case "points.transfer.confirm":
		return "确认积分转账并结算"
	case "points.transfer.cancel":
		return "取消积分转账"
	case "chat.recharge.order.created":
		return "创建 Chat 积分充值订单"
	case "chat.recharge.order.cancelled":
		return "取消 Chat 充值订单"
	case "me.order.cancelled":
		return "取消订单"
	case "chat.recharge.order.expired":
		return "Chat 充值订单过期"
	case "chat.recharge.order.recycled":
		return "回收 Chat 充值订单（队列重分配）"
	case "chat.recharge.queue.assigned":
		return "排队充值订单分配支付金额"
	case "chat.recharge.credited":
		return "Chat 积分充值到账"
	case "chat.recharge.failed":
		if label, ok := humanize.ReasonLabel(reason); ok {
			return "Chat 积分充值失败：" + label
		}
		return "Chat 积分充值失败"
	case "chat.recharge.disputed":
		return "Chat 积分充值收款争议"
	case "chat.recharge.config.update":
		return "更新 Chat 积分充值配置"
	case "chat.login.fail":
		if label, ok := humanize.ReasonLabel(reason); ok {
			return "Chat 站点登录失败：" + label
		}
		return "Chat 站点登录失败"
	case "login.email.ok":
		return "邮箱验证码登录成功"
	case "login.email.fail":
		if label, ok := humanize.ReasonLabel(reason); ok {
			return "邮箱验证码登录失败：" + label
		}
		return "邮箱验证码登录失败"
	case "password.reset.email":
		return "邮箱验证码重置密码"
	case "password.reset.email.fail":
		if label, ok := humanize.ReasonLabel(reason); ok {
			return "邮箱验证码重置密码失败：" + label
		}
		return "邮箱验证码重置密码失败"
	case "email.code.send":
		return "发送邮箱验证码"
	case "email.code.rate_limited":
		return "邮箱验证码发送限流"
	case "sso.exchange.fail":
		if label, ok := humanize.ReasonLabel(reason); ok {
			return "换取 hive 管理会话失败：" + label
		}
		return "换取 hive 管理会话失败"
	case "sso.exchange":
		return "换取 hive 管理会话"
	case "sso.issue":
		return "签发 SSO 授权码"
	case "sso.issue.fail":
		return "签发 SSO 授权码失败"
	case "sso.consent.approve":
		return "授权登录 Hive 管理端"
	case "sso.consent.deny":
		return "拒绝授权登录 Hive 管理端"
	case "test_fixture.run.create":
		return "创建测试夹具运行"
	case "test_fixture.run.create.fail":
		return "创建测试夹具运行失败"
	case "test_fixture.run.cleanup":
		return "清理测试夹具运行"
	case "test_fixture.run.cleanup.fail":
		return "清理测试夹具运行失败"
	case "session.switch":
		return "切换账号"
	case "avatar.update":
		return "更新头像"
	case "avatar.remove":
		return "移除头像"
	case "token.login":
		return "使用 URL 令牌登录"
	case "token.login.fail":
		if label, ok := humanize.ReasonLabel(reason); ok {
			return "URL 令牌登录失败：" + label
		}
		return "URL 令牌登录失败"
	case "agent.attachment.create":
		return "创建 AI 员工挂靠"
	case "agent.attachment.revoke":
		return "撤销 AI 员工挂靠"
	case "agent.attachment.revoke.fail":
		return "撤销 AI 员工挂靠失败"
	case "agent.attachment.token.issue":
		return "签发挂靠访问令牌"
	case "agent.attachment.token.rotate":
		return "轮换挂靠访问令牌"
	case "agent.attachment.token.revoke":
		return "吊销挂靠访问令牌"

	case "center.app.update":
		return "登记应用中心公开信息"
	case "center.app.publish":
		return "发布应用中心公开信息"
	case "center.icon.update":
		return "上传应用中心图标"
	case "center.icon.publish":
		return "发布应用中心图标"
	case "cloud.instance.start":
		return "启动云主机"
	case "cloud.instance.stop":
		return "停止云主机"
	case "cloud.instance.reboot":
		return "重启云主机"
	default:
		return humanize.EventTypeLabel(eventType)
	}
}

// Insert writes the event through q, which must be bound to the transaction
// that also performs the business write. Any error is returned to the caller;
// the caller is responsible for rolling back.
func Insert(ctx context.Context, q *sqlcgen.Queries, ev Event) error {
	eventType := strings.TrimSpace(ev.EventType)
	if eventType == "" {
		return fmt.Errorf("audit: empty event type")
	}
	actor := truncate(cleanString(ev.ActorName), 128)
	if actor == "" {
		actor = "system"
	}
	summary := truncate(cleanString(ev.Summary), 300)
	severity := ev.Severity
	switch severity {
	case SeverityInfo, SeverityWarning, SeverityError, SeverityCritical:
	default:
		severity = SeverityInfo
	}

	meta := sanitizeMap(ev.Meta)
	raw, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("audit: encode meta: %w", err)
	}

	result := ev.Result
	if result != ResultFailed {
		result = ResultOK
	}
	if err := q.InsertAuditEvent(ctx, sqlcgen.InsertAuditEventParams{
		AccountID:  ev.AccountID,
		ActorName:  actor,
		EventType:  eventType,
		TargetKind: truncate(cleanString(ev.TargetKind), 64),
		TargetID:   truncatePtr(ev.TargetID, 256),
		Summary:    summary,
		Ip:         cleanIP(ev.IP),
		Severity:   severity,
		Meta:       raw,
		Result:     result,
	}); err != nil {
		return fmt.Errorf("audit: insert %s event: %w", eventType, err)
	}
	return nil
}

// cleanIP drops malformed values instead of letting PostgreSQL reject the
// whole row with 22P02. Only values that parse as a real IP (or IP prefix,
// which is how PostgreSQL prints inet) survive.
func cleanIP(ip *string) *string {
	if ip == nil {
		return nil
	}
	v := strings.TrimSpace(*ip)
	if v == "" {
		return nil
	}
	if _, err := netip.ParseAddr(v); err == nil {
		return &v
	}
	if prefix, err := netip.ParsePrefix(v); err == nil {
		addr := prefix.Addr().String()
		return &addr
	}
	return nil
}

// sanitizeMap rebuilds the map with NUL-free keys/values (PostgreSQL text and
// jsonb reject U+0000). Depth is bounded so malformed structures cannot make
// the writer recurse forever.
func sanitizeMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[cleanString(k)] = sanitizeValue(v, 0)
	}
	return out
}

func sanitizeValue(v any, depth int) any {
	if depth >= 8 {
		return nil
	}
	switch value := v.(type) {
	case string:
		return cleanString(value)
	case []string:
		out := make([]string, len(value))
		for i, s := range value {
			out[i] = cleanString(s)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = sanitizeValue(item, depth+1)
		}
		return out
	case map[string]any:
		return sanitizeMap(value)
	default:
		return value
	}
}

func cleanString(s string) string {
	if strings.ContainsRune(s, '\x00') {
		return strings.ReplaceAll(s, "\x00", "")
	}
	return s
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

func truncatePtr(s *string, max int) *string {
	if s == nil {
		return nil
	}
	v := truncate(cleanString(*s), max)
	return &v
}
