/**
 * API 令牌 scope 字典（change hive-cli §A；design §5.2「scope 语义（v1 白名单）」）。
 *
 * 命名＝`资源:动作`；v1 白名单即下方全集——**admin 类操作不可授予个人令牌**
 * （admin 面仍限网页会话，见 middleware.adminGuard）。scope 序列化为 better-auth
 * `permissions` statements（`{资源: [动作…]}`）随 `apikey.permissions` 落库。
 *
 * 权限收敛（E_TOKEN_SCOPE）的**每操作映射**走操作目录单一信源（wave B 的
 * `src/spec/operations.ts`）；wave A 只落地本字典、创建期白名单校验与
 * 路由级 `tokenScopeGate` 最小实现，不做全站映射（勿过度设计）。
 */
export const TOKEN_SCOPES = [
  "account:read",
  "audit:read",
  "domains:read",
  "domains:write",
  "tunnels:read",
  "tunnels:write",
  "turn:read",
  "tokens:read",
  "tokens:write",
] as const;

export type TokenScope = (typeof TOKEN_SCOPES)[number];

const SCOPE_SET: ReadonlySet<string> = new Set(TOKEN_SCOPES);

export function isTokenScope(value: string): value is TokenScope {
  return SCOPE_SET.has(value);
}

/** 首版令牌「全权」默认集＝白名单全集（create 未给 scopes 时使用） */
export const DEFAULT_TOKEN_SCOPES: readonly TokenScope[] = TOKEN_SCOPES;

/**
 * CLI 浏览器授权签发的令牌 scope（change hive-cli §5.3「scope 固定集合」）。
 *
 * 最小完备集＝个人面白名单全集：`hive auth login` 换来的凭据要能运行 CLI 的全部个人命令
 * （accounts/capabilities/domains/tunnels/turn/tokens），任一缺项都会让某条命令立刻 403。
 * **admin 面不在此集合内**（个人令牌永不可达，见 middleware.adminGuard）。
 * 服务端固定写入，不接受客户端在授权/换票请求里指定 scope。
 */
export const CLI_TOKEN_SCOPES: readonly TokenScope[] = TOKEN_SCOPES;

/** scopes（`资源:动作`）→ statements（`{资源: [动作…]}`，引擎存储形态，去重保序） */
export function scopesToStatements(scopes: readonly TokenScope[]): Record<string, string[]> {
  const statements: Record<string, string[]> = {};
  for (const scope of scopes) {
    const [resource, action] = scope.split(":") as [string, string];
    const actions = statements[resource] ?? (statements[resource] = []);
    if (!actions.includes(action)) actions.push(action);
  }
  return statements;
}

/**
 * statements（库内形态）→ scope 列表（白名单序，忽略未知项——版本演进时旧值安全降级）。
 * 非对象/畸形一律视为空集。
 */
export function statementsToScopes(statements: unknown): TokenScope[] {
  if (statements === null || typeof statements !== "object" || Array.isArray(statements)) return [];
  const record = statements as Record<string, unknown>;
  const out: TokenScope[] = [];
  for (const scope of TOKEN_SCOPES) {
    const [resource, action] = scope.split(":") as [string, string];
    const actions = record[resource];
    if (Array.isArray(actions) && actions.includes(action)) out.push(scope);
  }
  return out;
}
