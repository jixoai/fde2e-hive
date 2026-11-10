// FDE2E Hive web —— 审计事件展示映射（类型中文名 / 语义徽章 / 一句话摘要）
//
// 单一展示层：`/audit` 页与总览「最近活动」共用。类型全集见
// apps/api/src/domain/audit.ts AUTH_EVENT_TYPES；未知类型原样显示（新事件先可见，后补文案）。
import { format } from "date-fns";

import type { AuditEvent } from "@/lib/api";

export type AuditTone = "default" | "secondary" | "destructive" | "outline";

type AuditTypeMeta = { label: string; tone: AuditTone };

const AUDIT_TYPE_META: Record<string, AuditTypeMeta> = {
  "register.open": { label: "开放注册", tone: "secondary" },
  "register.invite": { label: "邀请注册", tone: "secondary" },
  "register.internal": { label: "管理员开号", tone: "secondary" },
  "login.ok": { label: "登录成功", tone: "secondary" },
  "login.fail": { label: "登录失败", tone: "destructive" },
  "login.rate_limited": { label: "登录限流", tone: "outline" },
  logout: { label: "退出登录", tone: "outline" },
  "password.change": { label: "修改密码", tone: "secondary" },
  "password.reset": { label: "重置密码", tone: "secondary" },
  "invite.create": { label: "创建邀请码", tone: "secondary" },
  "invite.revoke": { label: "吊销邀请码", tone: "destructive" },
  "invite.redeem": { label: "核销邀请码", tone: "secondary" },
  "invite.reject": { label: "邀请码被拒", tone: "outline" },
  "account.ban": { label: "封禁账户", tone: "destructive" },
  "account.unban": { label: "解禁账户", tone: "secondary" },
  "account.create": { label: "创建账户", tone: "secondary" },
  "account.sub.create": { label: "开通子账号", tone: "secondary" },
  "capability.grant": { label: "授予能力", tone: "secondary" },
  "capability.revoke": { label: "回收能力", tone: "destructive" },
  "settings.update": { label: "更新注册策略", tone: "outline" },
  "authz.denied": { label: "越权拒绝", tone: "destructive" },
  "domain.apply": { label: "申请域名", tone: "secondary" },
  "domain.release": { label: "释放域名", tone: "destructive" },
  "domain.reject": { label: "域名申请被拒", tone: "outline" },
  "tunnel.channel.create": { label: "创建通道", tone: "secondary" },
  "tunnel.channel.revoke": { label: "吊销通道", tone: "destructive" },
  "webrtc.credential.issue": { label: "领取 TURN 凭证", tone: "secondary" },
  "webrtc.credential.rate_limited": { label: "TURN 领用限流", tone: "outline" },
  "token.create": { label: "创建令牌", tone: "secondary" },
  "token.revoke": { label: "吊销令牌", tone: "destructive" },
  "cli.authorize": { label: "CLI 授权", tone: "secondary" },
  "cli.token.exchange": { label: "CLI 换取令牌", tone: "secondary" },
};

/** 工具条的类型前缀筛选（服务端按 left(type, n) 前缀匹配） */
export const AUDIT_TYPE_FILTERS: ReadonlyArray<{ label: string; prefix: string }> = [
  { label: "全部类型", prefix: "" },
  { label: "登录", prefix: "login" },
  { label: "注册", prefix: "register" },
  { label: "账户", prefix: "account" },
  { label: "能力", prefix: "capability" },
  { label: "邀请码", prefix: "invite" },
  { label: "域名", prefix: "domain" },
  { label: "通道", prefix: "tunnel" },
  { label: "WebRTC", prefix: "webrtc" },
  { label: "API 令牌", prefix: "token" },
  { label: "CLI 授权", prefix: "cli" },
  { label: "注册策略", prefix: "settings" },
  { label: "越权拒绝", prefix: "authz" },
];

/** 常见 `meta.reason` 机器码 → 中文（未知码原样保留，不隐藏事实） */
const REASON_LABELS: Record<string, string> = {
  malformed: "凭据格式不合法",
  banned: "账号已被禁用",
  password_change: "密码已修改",
  initial_password_expired: "初始密码已过期",
  not_found: "不存在",
  revoked: "已吊销",
  expired: "已过期",
  exhausted: "已用尽",
  already_active: "域名已被占用",
  cooldown: "冷却期内",
  target: "目标地址非法",
  service_slug: "服务名不在白名单",
  reserved_host: "系统保留域名",
  host_too_long: "域名过长",
  no_username: "账号缺少用户名",
  token_banned: "令牌所属账号被禁用",
  token_not_allowed: "管理员操作不支持 API 令牌",
  password_reset: "密码被重置",
  compensation_failed: "补偿失败",
};

export function auditTypeLabel(type: string): string {
  return AUDIT_TYPE_META[type]?.label ?? type;
}

export function auditTypeTone(type: string): AuditTone {
  return AUDIT_TYPE_META[type]?.tone ?? "outline";
}

export function auditReasonLabel(reason: unknown): string | null {
  if (typeof reason !== "string" || reason.trim() === "") return null;
  return REASON_LABELS[reason] ?? reason;
}

/**
 * 一句话摘要（只用服务端脱敏后的 meta 事实字段）：
 * 优先对象标识（域名/通道/能力/令牌/账号/邀请码/CLI 设备），其次原因。
 */
export function auditSummary(event: AuditEvent): string {
  const meta = event.meta ?? {};
  const facts: string[] = [];
  const fqdn = meta.fqdn;
  if (typeof fqdn === "string" && fqdn) facts.push(fqdn);
  const capability = meta.capability;
  if (typeof capability === "string" && capability) facts.push(`能力 ${capability}`);
  const tokenName = meta.name;
  const tokenId = meta.tokenId;
  if (typeof tokenName === "string" && tokenName) facts.push(`令牌 ${tokenName}`);
  else if (typeof tokenId === "string" && tokenId) facts.push(`令牌 ${tokenId}`);
  const username = meta.username;
  if (typeof username === "string" && username) facts.push(`账号 ${username}`);
  const inviteId = meta.inviteId;
  if (typeof inviteId === "string" && inviteId) facts.push(`邀请码 ${inviteId}`);
  const deviceName = meta.deviceName;
  const redirectHost = meta.redirectHost;
  if (typeof deviceName === "string" && deviceName) facts.push(`设备 ${deviceName}`);
  else if (typeof redirectHost === "string" && redirectHost) facts.push(`回跳 ${redirectHost}`);
  const reason = auditReasonLabel(meta.reason);
  if (reason) facts.push(`原因：${reason}`);
  return facts.length > 0 ? facts.join(" · ") : "—";
}

/** 时间显示（本地时区，秒级；审计是事实流，精确到秒即可读） */
export function formatAuditTime(value: string): string {
  return format(new Date(value), "yyyy-MM-dd HH:mm:ss");
}
