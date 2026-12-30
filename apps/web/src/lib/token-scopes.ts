// FDE2E Hive web —— API 令牌 scope ↔ 权限选择器适配层（change hive-console-ux-v2 W2.7）
//
// 原始需求：/tokens 的创建对话框与 /capabilities、/invite-registrations 共用同一个 PermissionPicker；
// 但令牌 scope 仍是后端的 **白名单**（`资源:动作`），不能被能力目录顶替。
//
// 正交意图（≤5）：
//   1. 白名单的唯一定义：slug 即提交值，risk 只取 read|write（令牌永远没有 danger 项）；
//   2. 资源组与中文组名的适配（`account` / `turn` 不在 22 项目录的组表里）；
//   3. 令牌专用预设（CI 只读 / 部署 / 全权）——不把 22 项目录的「CI 部署」塞进令牌；
//   4. 提交往返：选择值原样提交，不擅自补隐含关系（写权限不自动包含读权限）。
//
// 纯数据 + 纯函数，无 React 依赖。

import type { PermissionItem } from "./permission-picker-model";
import type { PermissionPreset } from "./permission-presets";
import { capabilityLabel } from "./capability-labels";

type TokenScopeRisk = "read" | "write";

type TokenScopeMeta = {
  /** 原样提交的后端 scope 字符串。 */
  slug: string;
  description: string;
  group: string;
  risk: TokenScopeRisk;
};

/**
 * scope 白名单（与后端 `server/internal/httpapi/security.go::tokenScopeOrder` 一一对应）。
 * 顺序＝目录展示顺序：账户 / 审计 / 隧道 / TURN / 令牌。
 * domains:* 随域名管理（feat-hive-domain-dns）恢复；旧 tunnels 两对已合并为 tunnels:*。
 */
export const TOKEN_SCOPE_META: readonly TokenScopeMeta[] = [
  { slug: "account:read", group: "account", risk: "read", description: "读取账户资料与身份" },
  { slug: "dive:read", group: "dive", risk: "read", description: "读取 Dive 配置档/设备并同步配置" },
  { slug: "dive:write", group: "dive", risk: "write", description: "管理 Dive 配置档、设备选档与保存" },
  { slug: "models:read", group: "models", risk: "read", description: "读取模型配置档/设备并拉取同步快照" },
  { slug: "models:write", group: "models", risk: "write", description: "管理模型配置档、设备选档与另存副本" },
  { slug: "tokenapi:read", group: "tokenapi", risk: "read", description: "读取 Token API 授权码、模板与设备" },
  { slug: "tokenapi:write", group: "tokenapi", risk: "write", description: "管理 Token API 授权码、模板与设备" },
  { slug: "tokenapi:reveal", group: "tokenapi", risk: "write", description: "查看 Token API 授权码明文（可随时再次查看）" },
  { slug: "audit:read", group: "audit", risk: "read", description: "查看自己的操作记录" },
  { slug: "mail:read", group: "mail", risk: "read", description: "读取邮箱、邮件、附件与通讯录" },
  {
    slug: "mail:write",
    group: "mail",
    risk: "write",
    description: "写邮箱数据：草稿、标签、已读/星标、移动、通讯录、附件与签名",
  },
  {
    slug: "mail:send",
    group: "mail",
    risk: "write",
    description: "以本人邮箱发信（收件人由调用方指定，外发不可撤回）",
  },
  {
    slug: "mail:admin",
    group: "mail",
    risk: "write",
    description: "管理员：创建/修改/删除邮箱与别名，重置邮箱密码",
  },
  { slug: "sms:read", group: "sms", risk: "read", description: "查看全部短信分组、模板与发送记录" },
  { slug: "sms:send", group: "sms", risk: "write", description: "通过阿里云已审核通过（approved）模板发送短信" },
  { slug: "sms:write", group: "sms", risk: "write", description: "配置短信模板与签名、提交阿里云审核、从阿里云同步列表" },
  { slug: "domains:read", group: "domains", risk: "read", description: "读取域名列表与解析记录" },
  { slug: "domains:write", group: "domains", risk: "write", description: "管理域名通道与解析记录" },
  { slug: "pay:read", group: "pay", risk: "read", description: "进入交易模块并查看应用、渠道、订单、流水与通知" },
  { slug: "pay:operate", group: "pay", risk: "write", description: "创建/关闭订单、测试渠道、重试与补发通知" },
  { slug: "pay:secrets", group: "pay", risk: "write", description: "查看与轮换应用 API 密钥、通知签名密钥明文（敏感操作）" },
  { slug: "pay:reconcile", group: "pay", risk: "write", description: "人工认款、撤销确认与争议登记（需与 pay:operate 同持）" },
  { slug: "pay:admin", group: "pay", risk: "write", description: "全局交易视图、系统任务、渠道停用恢复与管理员级操作" },
  { slug: "tunnels:read", group: "tunnels", risk: "read", description: "查看隧道列表与连接配置" },
  {
    slug: "tunnels:write",
    group: "tunnels",
    risk: "write",
    description: "创建、修改或停用隧道（含轮换隧道令牌）",
  },
  { slug: "turn:read", group: "turn", risk: "read", description: "申请临时 TURN 凭证（计入日额度）" },
  { slug: "tokens:read", group: "tokens", risk: "read", description: "查看令牌列表与元数据" },
  { slug: "tokens:write", group: "tokens", risk: "write", description: "创建或吊销令牌" },
];

/** 组 id → 中文组名（`account`/`turn` 由本适配层命名，其余与能力目录同名）。 */
export const TOKEN_SCOPE_GROUP_NAMES: Readonly<Record<string, string>> = {
  account: "账户",
  dive: "Dive 远程配置",
  models: "模型管理",
  tokenapi: "Token API",
  audit: "审计",
  mail: "邮件",
  tunnels: "隧道",
  turn: "TURN 凭证",
  sms: "短信服务",
  domains: "域名",
  pay: "交易",
  tokens: "令牌",
};

/** 供 PermissionPicker 消费的 9 项。`slug` 即 scope 字符串，`name` 走统一人话字典。 */
export const TOKEN_SCOPE_ITEMS: readonly PermissionItem[] = TOKEN_SCOPE_META.map((meta) => ({
  slug: meta.slug,
  name: capabilityLabel(meta.slug),
  group: meta.group,
  risk: meta.risk,
  description: meta.description,
}));

/** 白名单全集（保序）。 */
export const TOKEN_SCOPE_SLUGS: readonly string[] = TOKEN_SCOPE_ITEMS.map((item) => item.slug);

/** 读取类（安全）——创建向导的安全默认集。 */
export const DEFAULT_TOKEN_SCOPES: readonly string[] = TOKEN_SCOPE_ITEMS.filter(
  (item) => item.risk === "read",
).map((item) => item.slug);

/** 管理类（敏感）——提交前需要二次确认。 */
export const TOKEN_WRITE_SCOPES: readonly string[] = TOKEN_SCOPE_ITEMS.filter(
  (item) => item.risk === "write",
).map((item) => item.slug);

/**
 * 令牌专用预设。成员全部落在 9 项白名单内，避免 22 项目录的 slug 混进提交体。
 * 「CI 只读」是默认安全档，绝不含写权限。
 */
export const TOKEN_SCOPE_PRESETS: readonly PermissionPreset[] = [
  {
    id: "ci-read",
    name: "CI 只读",
    description: "只读全部资源，不含写权限",
    slugs: DEFAULT_TOKEN_SCOPES,
  },
  {
    id: "deploy",
    name: "部署",
    description: "读写隧道，不碰令牌",
    slugs: ["account:read", "tunnels:read", "tunnels:write"],
  },
  {
    id: "full",
    name: "全权",
    description: "包含全部白名单作用域（含邮件与发送）",
    slugs: TOKEN_SCOPE_SLUGS,
  },
];

export function isTokenScopeSlug(value: string): boolean {
  return TOKEN_SCOPE_ITEMS.some((item) => item.slug === value);
}

/** 选择器值 → 创建请求的 `scopes`。原样提交（不补隐含关系、不改顺序）。 */
export function toTokenScopesPayload(value: readonly string[]): string[] {
  return [...value];
}

/** 当前选择中的管理类 scope（用于创建前的二次确认文案）。 */
export function selectedWriteScopes(value: readonly string[]): string[] {
  const write = new Set(TOKEN_WRITE_SCOPES);
  return value.filter((scope) => write.has(scope));
}
