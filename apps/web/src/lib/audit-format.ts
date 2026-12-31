// FDE2E Hive web —— 审计事件展示映射（类型中文名 / 语义徽章 / 一句话摘要）
//
// 单一展示层：`/audit` 页与总览「最近活动」共用。类型全集见
// apps/api/src/domain/audit.ts AUTH_EVENT_TYPES；未知类型显示「其他事件」，
// 原始 type 只在详情「技术信息」区出现（一级视图不铺原始枚举）。
import type { AuditEvent } from "@/lib/api";
import { capabilityLabelInfo } from "@/lib/capability-labels";
import { formatDateTime, formatRelative } from "@/lib/format";
import type { StatusTone } from "@/lib/status";

/** 旧版 Badge variant（总览/最近活动仍直接用 Badge；新代码请用 auditTypeStatusTone）。 */
export type AuditTone = "default" | "secondary" | "destructive" | "outline";

type AuditTypeMeta = { label: string; tone: StatusTone };

/**
 * 事件语义色调：审计是事实流，**不按「成功/失败」铺色**——
 * 常规事件 neutral；限流类 warning；真正破坏性动作（登录失败、越权、各类吊销/封禁/释放）
 * danger。禁止把所有事件都染绿（会失去扫读信号）。
 */
const AUDIT_TYPE_META: Record<string, AuditTypeMeta> = {
  "register.open": { label: "开放注册", tone: "neutral" },
  "register.invite": { label: "邀请注册", tone: "neutral" },
  "register.internal": { label: "管理员开号", tone: "neutral" },
  "login.ok": { label: "登录成功", tone: "neutral" },
  "login.fail": { label: "登录失败", tone: "danger" },
  "login.rate_limited": { label: "登录限流", tone: "warning" },
  logout: { label: "退出登录", tone: "neutral" },
  "password.change": { label: "修改密码", tone: "neutral" },
  "password.reset": { label: "重置密码", tone: "neutral" },
  "invite.create": { label: "创建邀请注册", tone: "neutral" },
  "invite.revoke": { label: "吊销邀请注册", tone: "danger" },
  "invite.redeem": { label: "核销邀请注册", tone: "neutral" },
  "invite.reject": { label: "邀请注册被拒", tone: "neutral" },
  "account.ban": { label: "封禁账户", tone: "danger" },
  "account.unban": { label: "解禁账户", tone: "neutral" },
  "account.create": { label: "创建账户", tone: "neutral" },
  "account.sub.create": { label: "加入组织成员", tone: "neutral" },
  "capability.grant": { label: "授予能力", tone: "neutral" },
  "capability.revoke": { label: "回收能力", tone: "danger" },
  "settings.update": { label: "更新注册策略", tone: "neutral" },
  "authz.denied": { label: "越权拒绝", tone: "danger" },
  "domain.apply": { label: "申请域名", tone: "neutral" },
  "domain.release": { label: "释放域名", tone: "danger" },
  "domain.reject": { label: "域名申请被拒", tone: "neutral" },
  "tunnel.create": { label: "创建隧道", tone: "neutral" },
  "tunnel.update": { label: "修改隧道", tone: "neutral" },
  "tunnel.revoke": { label: "停用隧道", tone: "danger" },
  "tunnel.release": { label: "释放隧道", tone: "danger" },
  "tunnel.token.rotate": { label: "轮换隧道令牌", tone: "warning" },
  "tunnel.credentials.reveal": { label: "查看隧道凭据", tone: "neutral" },
  "tunnel.bandwidth.update": { label: "调整 TURN 预留", tone: "neutral" },
  "tunnel.login.ok": { label: "隧道登录成功", tone: "success" },
  "tunnel.login.fail": { label: "隧道登录被拒", tone: "warning" },
  "tunnel.proxy.open": { label: "隧道代理建立", tone: "success" },
  "tunnel.proxy.reject": { label: "隧道代理被拒", tone: "warning" },
  "tunnel.workconn.reject": { label: "隧道数据连接被拒", tone: "warning" },
  "tunnel.ping.reject": { label: "隧道心跳被拒", tone: "warning" },
  "tunnel.plugin.reject": { label: "隧道插件拒绝", tone: "warning" },
  "tunnel.channel.create": { label: "创建通道（历史）", tone: "neutral" },
  "tunnel.channel.revoke": { label: "吊销通道（历史）", tone: "danger" },
  "webrtc.credential.issue": { label: "领取 TURN 凭证", tone: "neutral" },
  "webrtc.credential.rate_limited": { label: "TURN 领用限流", tone: "warning" },
  "token.create": { label: "创建令牌", tone: "neutral" },
  "token.revoke": { label: "吊销令牌", tone: "danger" },
  "cli.authorize": { label: "CLI 授权", tone: "neutral" },
  "cli.token.exchange": { label: "CLI 换取令牌", tone: "neutral" },
  "points.transfer.create": { label: "发起积分转账", tone: "neutral" },
  "points.transfer.confirm": { label: "确认积分转账并结算", tone: "neutral" },
  "points.transfer.cancel": { label: "取消积分转账", tone: "neutral" },
};

/** StatusTone → 旧 Badge variant（仅兼容未迁移的 Badge 调用点，语义与 StatusBadge 同源）。 */
const LEGACY_BADGE_VARIANT: Record<StatusTone, AuditTone> = {
  success: "secondary",
  warning: "outline",
  danger: "destructive",
  info: "outline",
  neutral: "outline",
};

/** 工具条的类型前缀筛选（服务端按 left(type, n) 前缀匹配） */
export const AUDIT_TYPE_FILTERS: ReadonlyArray<{ label: string; prefix: string }> = [
  { label: "全部类型", prefix: "" },
  { label: "登录", prefix: "login" },
  { label: "注册", prefix: "register" },
  { label: "账户", prefix: "account" },
  { label: "能力", prefix: "capability" },
  { label: "邀请注册", prefix: "invite" },
  { label: "隧道", prefix: "tunnel" },
  { label: "域名（旧）", prefix: "domain" },
  { label: "WebRTC", prefix: "webrtc" },
  { label: "API 令牌", prefix: "token" },
  { label: "CLI 授权", prefix: "cli" },
  { label: "注册策略", prefix: "settings" },
  { label: "越权拒绝", prefix: "authz" },
];

/** 常见 `meta.reason` 机器码 → 中文；未知码不进一级摘要（原始值仍保留在详情 meta）。 */
const REASON_LABELS: Record<string, string> = {
  malformed: "凭据格式不合法",
  invalid_credentials: "用户名或密码错误",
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
  return AUDIT_TYPE_META[type]?.label ?? "其他事件";
}

export function auditTypeStatusTone(type: string): StatusTone {
  return AUDIT_TYPE_META[type]?.tone ?? "neutral";
}

/** @deprecated 新代码用 `auditTypeStatusTone` + `StatusBadge`；本函数只服务旧 Badge 调用点。 */
export function auditTypeTone(type: string): AuditTone {
  return LEGACY_BADGE_VARIANT[auditTypeStatusTone(type)];
}

export function auditReasonLabel(reason: unknown): string | null {
  if (typeof reason !== "string" || reason.trim() === "") return null;
  return REASON_LABELS[reason] ?? null;
}

/**
 * 一句话摘要（只用服务端脱敏后的 meta 事实字段）：
 * 优先可读对象（域名/通道名/能力人话/令牌名/账号/设备），其次原因；
 * 长 id（tokenId/inviteId）与未知枚举不进一级摘要（原始 meta 仍在详情）。
 * 无事实时返回 `null`——表格据此「有值才显示」，不铺占位破折号。
 */
export function auditSummaryFact(event: AuditEvent): string | null {
  const meta = event.meta ?? {};
  const facts: string[] = [];
  const fqdn = meta.fqdn;
  if (typeof fqdn === "string" && fqdn) facts.push(fqdn);
  const capability = meta.capability;
  if (typeof capability === "string") {
    /* 能力人话与 /capabilities、令牌作用域同源（lib/capability-labels）；未知标识不进摘要。 */
    const info = capabilityLabelInfo(capability);
    if (info.known) facts.push(`能力 ${info.label}`);
  }
  const tokenName = meta.name;
  if (typeof tokenName === "string" && tokenName) {
    facts.push(`${event.type.startsWith("webauthn.") ? "通行密钥" : "令牌"} ${tokenName}`);
  }
  const username = meta.username;
  if (typeof username === "string" && username) facts.push(`账号 ${username}`);
  const deviceName = meta.deviceName;
  const redirectHost = meta.redirectHost;
  if (typeof deviceName === "string" && deviceName) facts.push(`设备 ${deviceName}`);
  else if (typeof redirectHost === "string" && redirectHost) facts.push(`回跳 ${redirectHost}`);
  const reason = auditReasonLabel(meta.reason);
  if (reason) facts.push(`原因：${reason}`);
  return facts.length > 0 ? facts.join(" · ") : null;
}

/** 兼容旧调用（总览「最近活动」）：无事实时保留破折号占位。 */
export function auditSummary(event: AuditEvent): string {
  return auditSummaryFact(event) ?? "—";
}

/** 操作者人话标签：系统事件与未命名账号都不把 subject id 铺到一级视图。 */
export function auditActorLabel(event: AuditEvent): string {
  if (!event.actor) return "系统";
  const username = event.actor.username?.trim();
  return username ? username : "未命名账号";
}

/** 回环判定（含 IPv4-mapped IPv6：`::ffff:127.0.0.1` 仍是本机）。 */
function isLoopbackAddress(address: string): boolean {
  const normalized = address.toLowerCase();
  if (normalized === "::1" || normalized === "localhost") return true;
  const ipv4 = normalized.startsWith("::ffff:") ? normalized.slice("::ffff:".length) : normalized;
  return ipv4.startsWith("127.");
}

/**
 * 来源人话（一级视图）：回环地址→「本机」，其余只说明「外部网络」。
 * **原始 IP 属技术标识**（PII/可追踪地址），只在详情「技术信息」展示——
 * 列表与卡片不得铺出完整地址（spec console-ux 技术标识收进技术详情）。
 */
export function auditIpLabel(ip: string | null): string | null {
  if (!ip) return null;
  const address = ip.split("/")[0]?.trim() ?? "";
  if (!address) return null;
  return isLoopbackAddress(address) ? "本机" : "外部网络";
}

/** 时间显示（本地时区，秒级；审计是事实流，精确到秒即可读）——委托 `lib/format` 单源。 */
export function formatAuditTime(value: string): string {
  return formatDateTime(value, { seconds: true });
}

/**
 * 相对时间（事件流扫读用；精确时间保留在详情）。
 * `now` 可注入：页面每 60s 用最新时间重算一次，避免长停留页面显示过期相对时间。
 * 与 `lib/format::formatRelative` 同一 date-fns 配置，措辞逐字一致。
 */
export function formatAuditRelative(value: string, now: number = Date.now()): string {
  return formatRelative(value, now);
}
