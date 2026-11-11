// FDE2E Hive web —— API 令牌 scope ↔ 权限选择器适配层（change hive-console-ux-v2 W2.7）
//
// 原始需求：/tokens 的创建对话框与 /capabilities、/invites 共用同一个 PermissionPicker；
// 但令牌 scope 仍是后端的 **9 项白名单**（`资源:动作`），不能被 22 项能力目录顶替。
//
// 正交意图（≤5）：
//   1. 9 项白名单的唯一定义：slug 即提交值，risk 只取 read|write（令牌永远没有 danger 项）；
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
 * scope 白名单（与后端 `apps/api/src/auth/tokenScopes.ts` 一一对应）。
 * 顺序＝目录展示顺序：域名 / 通道 / 令牌 / 账户 / 审计 / TURN。
 */
export const TOKEN_SCOPE_META: readonly TokenScopeMeta[] = [
  { slug: "domains:read", group: "domains", risk: "read", description: "查看域名列表与状态" },
  { slug: "domains:write", group: "domains", risk: "write", description: "申请或释放域名" },
  { slug: "tunnels:read", group: "tunnels", risk: "read", description: "查看通道列表与连接配置" },
  { slug: "tunnels:write", group: "tunnels", risk: "write", description: "创建或吊销通道" },
  { slug: "tokens:read", group: "tokens", risk: "read", description: "查看令牌列表与元数据" },
  { slug: "tokens:write", group: "tokens", risk: "write", description: "创建或吊销令牌" },
  { slug: "account:read", group: "account", risk: "read", description: "读取账户资料与身份" },
  { slug: "audit:read", group: "audit", risk: "read", description: "查看自己的操作记录" },
  { slug: "turn:read", group: "turn", risk: "read", description: "申请临时 TURN 凭证（计入日额度）" },
];

/** 组 id → 中文组名（`account`/`turn` 由本适配层命名，其余与能力目录同名）。 */
export const TOKEN_SCOPE_GROUP_NAMES: Readonly<Record<string, string>> = {
  domains: "域名",
  tunnels: "通道",
  tokens: "令牌",
  account: "账户",
  audit: "审计",
  turn: "TURN 凭证",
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
    description: "读写域名与通道，不碰令牌",
    slugs: ["account:read", "domains:read", "domains:write", "tunnels:read", "tunnels:write"],
  },
  {
    id: "full",
    name: "全权",
    description: "包含全部 9 项作用域",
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
