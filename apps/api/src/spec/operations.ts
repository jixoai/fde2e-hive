/**
 * hive API 操作目录（operation catalogue）—— 命令树生成的唯一信源。
 *
 * 定位（change `hive-cli` design §8「hive API 规格化最小方案」阶段一）：
 * - 本文件是**人工维护**的单一信源：`operations.ts` → `scripts/emit-openapi.ts` →
 *   committed 的 `openapi/hive.openapi.json` → CLI 生成器（apps/cli）生成命令树。
 * - 新增/修改路由时 MUST 同步登记本目录；`pnpm spec:check` 的完整性门比对
 *   「目录 method+path 集合 == createApp() 实际注册路由集合」，两侧任一多出即红。
 * - 本文件只承载数据与自校验，不改变运行时行为（除 `../http/errors.ts` 的错误码枚举，
 *   不 import 任何路由/引擎代码）。
 *
 * audience 语义（访问面分类；emit 按此产出 `x-hive-audience`，可参数过滤）：
 * - `public`   免会话（登录/注册/可用性/策略等公开面）
 * - `user`     需账号会话（含封禁兜底与强改密门）
 * - `admin`    需 admin 角色（adminGuard 后端强制）
 * - `internal` 运维/服务间面，MUST NOT 出现在 CLI 用户命令树
 *
 * 波 C（apps/cli 生成器）消费契约（openapi/hive.openapi.json）：
 * - 标准字段：`operationId` / `method` / `path`（Hono 风格 `:param`）/ `tags`（组路径，
 *   首段即根命令）/ `summary` / `parameters` / `requestBody` / `responses`；
 * - 扩展键：`x-hive-audience`（每条操作都有）、`x-hive-name`（命令叶名）、
 *   `x-hive-scopes`（令牌 scope，`资源:动作`，按 auth/tokenScopes.ts v1 白名单映射；
 *   admin 面标 `admin:*`＝个人令牌永不可达）、错误响应上的 `x-hive-error-codes`（数组）。
 */
import { SERVICE_SLUGS, TARGET_KINDS } from "@fde2e-hive/shared";
import { z } from "zod";
import { ErrorCodes, type ErrorCode } from "../http/errors.ts";

/** 目录覆盖的 HTTP 方法集（与实际注册一致；新增方法须同改此表与生成器） */
export const HTTP_METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE"] as const;
export type HttpMethod = (typeof HTTP_METHODS)[number];

/** 字段/值的 JSON 类型（生成侧映射到 OpenAPI schema 与 CLI flag 类型） */
export const JSON_TYPES = ["string", "number", "integer", "boolean", "object", "array"] as const;
export type JsonType = (typeof JSON_TYPES)[number];

/** 访问面分类（见文件头注释） */
export const AUDIENCES = ["public", "user", "admin", "internal"] as const;
export type Audience = (typeof AUDIENCES)[number];

/** 值形状（response 字段/数组项/嵌套对象） */
export type ValueShape = {
  type: JsonType;
  description?: string;
  nullable?: boolean;
  enum?: (string | number | boolean)[];
  format?: string;
  /** type=object 时的属性表 */
  fields?: FieldSpec[];
  /** type=array 时的元素形状 */
  items?: ValueShape;
};

/** 命名字段（path 参数/query/body/response 顶层属性） */
export type FieldSpec = ValueShape & {
  name: string;
  /** 缺省 false（可选）；path 参数一律必填（emit 强制 in:path required） */
  required?: boolean;
};

const JsonTypeSchema = z.enum(JSON_TYPES);

const ValueShapeSchema: z.ZodType<ValueShape, ValueShape> = z.lazy(() =>
  z.object({
    type: JsonTypeSchema,
    description: z.string().optional(),
    nullable: z.boolean().optional(),
    enum: z.array(z.union([z.string(), z.number(), z.boolean()])).optional(),
    format: z.string().optional(),
    fields: z.array(FieldSpecSchema).optional(),
    items: ValueShapeSchema.optional(),
  }),
);

const FieldSpecSchema: z.ZodType<FieldSpec, FieldSpec> = z.lazy(() =>
  z.object({
    name: z.string().min(1),
    type: JsonTypeSchema,
    required: z.boolean().optional(),
    description: z.string().optional(),
    nullable: z.boolean().optional(),
    enum: z.array(z.union([z.string(), z.number(), z.boolean()])).optional(),
    format: z.string().optional(),
    fields: z.array(FieldSpecSchema).optional(),
    items: ValueShapeSchema.optional(),
  }),
);

export const ErrorEntrySchema = z.object({
  status: z.number().int().min(400).max(599),
  /** 引用 `../http/errors.ts` 的错误码枚举（单一信源，非字符串自造） */
  code: z.enum(ErrorCodes),
});

export const OperationSpecSchema = z.object({
  operationId: z.string().regex(/^[a-z][a-zA-Z0-9]*$/, "operationId 须为 camelCase"),
  method: z.enum(HTTP_METHODS),
  /** Hono 风格路径（`:param`），与实际注册逐字一致（完整性门强断言） */
  path: z.string().regex(/^\/[A-Za-z0-9._~:/-]*$/, "path 须以 / 开头且为 ASCII 路径"),
  summary: z.string().min(1),
  /** 命令叶名（生成命令用；与 tags 拼出完整命令路径） */
  name: z.string().regex(/^[a-z][a-z0-9-]*$/, "name 须为小写 kebab-case"),
  /** 命令组路径（首段=根命令；同时作为 OpenAPI tags） */
  tags: z.array(z.string().regex(/^[a-z][a-z0-9-]*$/)).min(1),
  audience: z.enum(AUDIENCES),
  /** 令牌 scope 名单（`资源:动作`；白名单见 ../auth/tokenScopes.ts；admin 面＝`admin:*`） */
  scopes: z.array(z.string().min(1)).default([]),
  /** 破坏性操作（释放/吊销/封禁/重置密码/删除）：CLI 生成器据此注入 `--force/-f` 确认 */
  destructive: z.boolean().default(false),
  pathParams: z.array(FieldSpecSchema).default([]),
  query: z.array(FieldSpecSchema).default([]),
  /** JSON body 字段表；null＝无 body */
  body: z.array(FieldSpecSchema).nullable().default(null),
  response: z.object({
    /** 成功状态码（缺省 200） */
    status: z.number().int().min(200).max(299).default(200),
    description: z.string().min(1),
    fields: z.array(FieldSpecSchema).default([]),
  }),
  errors: z.array(ErrorEntrySchema).default([]),
});

export type OperationSpec = z.infer<typeof OperationSpecSchema>;
export type OperationSpecInput = z.input<typeof OperationSpecSchema>;
export type ErrorEntry = z.infer<typeof ErrorEntrySchema>;

/**
 * 构造即验：形状（zod）+ 跨条一致性（重复 operationId / method+path 冲突 /
 * 命令路径冲突 / path 与 pathParams 不一致 / 字段名重复 / 错误码重复）任一违反即抛。
 */
export function defineOperations(entries: readonly OperationSpecInput[]): OperationSpec[] {
  const parsed = entries.map((entry, index) => {
    const result = OperationSpecSchema.safeParse(entry);
    if (!result.success) {
      const id =
        entry !== null &&
        typeof entry === "object" &&
        typeof (entry as { operationId?: unknown }).operationId === "string"
          ? (entry as { operationId: string }).operationId
          : "?";
      const issues = result.error.issues
        .map((issue) => `${issue.path.join(".") || "(root)"}: ${issue.message}`)
        .join("；");
      throw new Error(`操作目录第 ${index + 1} 条（${id}）形状非法：${issues}`);
    }
    return result.data;
  });

  const problems: string[] = [];
  const byOperationId = new Map<string, number>();
  const byRoute = new Map<string, string>();
  const byCommand = new Map<string, string>();

  parsed.forEach((op, index) => {
    const previousId = byOperationId.get(op.operationId);
    if (previousId !== undefined) {
      problems.push(`重复 operationId「${op.operationId}」（第 ${previousId + 1}、${index + 1} 条）`);
    } else {
      byOperationId.set(op.operationId, index);
    }

    const routeKey = `${op.method} ${op.path}`;
    const routeOwner = byRoute.get(routeKey);
    if (routeOwner !== undefined) {
      problems.push(`路径冲突：${routeKey} 被「${routeOwner}」与「${op.operationId}」同时登记`);
    } else {
      byRoute.set(routeKey, op.operationId);
    }

    const commandKey = `${op.tags.join("/")} ${op.name}`;
    const commandOwner = byCommand.get(commandKey);
    if (commandOwner !== undefined) {
      problems.push(`命令路径冲突：hive ${op.tags.join(" ")} ${op.name} 被「${commandOwner}」与「${op.operationId}」登记`);
    } else {
      byCommand.set(commandKey, op.operationId);
    }

    const declaredPathParams: string[] = [];
    for (const match of op.path.matchAll(/:([A-Za-z][A-Za-z0-9_]*)/g)) {
      const name = match[1];
      if (name !== undefined) declaredPathParams.push(name);
    }
    const specPathParams = op.pathParams.map((field) => field.name);
    for (const name of declaredPathParams) {
      if (!specPathParams.includes(name)) {
        problems.push(`${op.operationId}：path 中的 :${name} 未登记 pathParams`);
      }
    }
    for (const name of specPathParams) {
      if (!declaredPathParams.includes(name)) {
        problems.push(`${op.operationId}：pathParams「${name}」未出现在 path`);
      }
    }

    const sections: Array<[string, FieldSpec[]]> = [
      ["pathParams", op.pathParams],
      ["query", op.query],
      ["body", op.body ?? []],
      ["response.fields", op.response.fields],
    ];
    for (const [section, fields] of sections) {
      const seen = new Set<string>();
      for (const field of fields) {
        if (seen.has(field.name)) {
          problems.push(`${op.operationId}：${section} 字段名重复「${field.name}」`);
        }
        seen.add(field.name);
      }
    }

    const seenErrors = new Set<string>();
    for (const entry of op.errors) {
      const key = `${entry.status} ${entry.code}`;
      if (seenErrors.has(key)) {
        problems.push(`${op.operationId}：错误码重复 ${key}`);
      }
      seenErrors.add(key);
    }

    if (op.method === "GET" && op.body !== null) {
      problems.push(`${op.operationId}：GET 操作不应有 body`);
    }
  });

  if (problems.length > 0) {
    throw new Error(`操作目录自校验失败：\n- ${problems.join("\n- ")}`);
  }
  return parsed;
}

// ---------------------------------------------------------------------------
// 字段构造小工具（保持目录条目紧凑可读；纯数据，不承载行为）
// ---------------------------------------------------------------------------

type FieldExtra = Omit<FieldSpec, "name" | "type">;

const field = (name: string, type: JsonType, extra: FieldExtra = {}): FieldSpec => ({
  name,
  type,
  ...extra,
});
const str = (name: string, extra?: FieldExtra): FieldSpec => field(name, "string", extra);
const num = (name: string, extra?: FieldExtra): FieldSpec => field(name, "number", extra);
const int = (name: string, extra?: FieldExtra): FieldSpec => field(name, "integer", extra);
const bool = (name: string, extra?: FieldExtra): FieldSpec => field(name, "boolean", extra);
const obj = (name: string, fields: FieldSpec[], extra?: FieldExtra): FieldSpec =>
  field(name, "object", { fields, ...extra });
const arr = (name: string, items: ValueShape, extra?: FieldExtra): FieldSpec =>
  field(name, "array", { items, ...extra });

const error = (status: number, code: ErrorCode): ErrorEntry => ({ status, code });

// ---------------------------------------------------------------------------
// 共享形状（DTO / 公共错误集）
// ---------------------------------------------------------------------------

/** 账号 DTO（对齐 `http/helpers.ts` toAccountDto） */
const ACCOUNT_DTO_FIELDS: FieldSpec[] = [
  str("id", { required: true, description: "账号 ID" }),
  str("username", { nullable: true, description: "用户名" }),
  str("displayName", { required: true, description: "显示名" }),
  str("email", { required: true, description: "合成占位邮箱（不真实收信）" }),
  str("role", { nullable: true, description: "角色（逗号分隔；admin 含管理面）" }),
  bool("banned", { required: true, description: "是否被封禁" }),
  str("kind", { required: true, enum: ["personal", "sub"], description: "账号类型" }),
  str("parentAccountId", { nullable: true, format: "uuid", description: "子账号的父账号" }),
  str("createdVia", { nullable: true, description: "建号来源（open/invite/internal）" }),
  bool("mustChangePassword", { required: true, description: "强改密旗标" }),
  str("initialPasswordExpiresAt", { nullable: true, format: "date-time" }),
  str("createdAt", { required: true, format: "date-time" }),
];

/** 直接能力行（管理面 items；对齐 domain/capabilities.ts CapabilityRow） */
const CAPABILITY_ROW_FIELDS: FieldSpec[] = [
  str("userId", { required: true }),
  str("capability", { required: true, description: "能力名" }),
  str("source", { required: true, enum: ["manual", "invite", "plan"] }),
  str("grantedBy", { nullable: true, description: "授予人" }),
  str("grantedAt", { required: true, format: "date-time" }),
  str("expiresAt", { nullable: true, format: "date-time" }),
];

/** 有效能力行（含继承标注；对齐 EffectiveCapabilityRow） */
const EFFECTIVE_CAPABILITY_FIELDS: FieldSpec[] = [
  ...CAPABILITY_ROW_FIELDS,
  bool("inheritedFromParent", { required: true, description: "是否来自父账号继承" }),
  str("inheritedFromUserId", { nullable: true, description: "继承来源账号（父）" }),
];

/** 域名 DTO（对齐 domain/domains.ts toDomainDto） */
const DOMAIN_DTO_FIELDS: FieldSpec[] = [
  str("id", { required: true, format: "uuid" }),
  str("userId", { required: true }),
  str("username", { required: true }),
  str("serviceSlug", { required: true, enum: [...SERVICE_SLUGS] }),
  str("fqdn", { required: true, description: "完整域名" }),
  str("url", { required: true, description: "https://<fqdn>" }),
  str("targetKind", { required: true, enum: [...TARGET_KINDS] }),
  str("target", { required: true, description: "目标地址" }),
  str("status", { required: true, enum: ["active", "released"] }),
  str("createdAt", { required: true, format: "date-time" }),
  str("releasedAt", { nullable: true, format: "date-time" }),
  str("cooldownUntil", { nullable: true, format: "date-time", description: "冷却期结束（可再次申请）" }),
];

/** 通道载荷（对齐 tunnels.ts toChannelPayload；frpc 段为接入配置） */
const TUNNEL_CHANNEL_FIELDS: FieldSpec[] = [
  str("id", { required: true, format: "uuid" }),
  str("userId", { required: true }),
  str("username", { required: true }),
  str("serviceSlug", { required: true, enum: [...SERVICE_SLUGS] }),
  str("subdomain", { required: true }),
  str("proxyName", { required: true }),
  str("fqdn", { required: true }),
  str("url", { required: true }),
  str("targetHost", { required: true }),
  num("targetPort", { required: true }),
  str("status", { required: true, enum: ["active", "revoked", "expired"] }),
  str("expiresAt", { required: true, format: "date-time" }),
  str("createdAt", { required: true, format: "date-time" }),
  str("revokedAt", { nullable: true, format: "date-time" }),
  obj("frpc", [
    str("serverAddr", { required: true }),
    num("serverPort", { required: true }),
    bool("tls", { required: true }),
    str("customDomain", { required: true }),
    str("subdomain", { required: true }),
    str("subdomainHost", { required: true }),
    str("proxyName", { required: true }),
    str("targetHost", { required: true }),
    num("targetPort", { required: true }),
  ], { required: true }),
];

/** 邀请码 DTO（对齐 admin.ts InviteDto＝InviteRow + status） */
const INVITE_DTO_FIELDS: FieldSpec[] = [
  str("id", { required: true, format: "uuid" }),
  str("code", { required: true, description: "邀请码（管理面可见）" }),
  str("createdBy", { nullable: true }),
  str("note", { nullable: true }),
  int("maxUses", { required: true }),
  int("usedCount", { required: true }),
  arr("grants", { type: "string", description: "预置能力名" }, { required: true }),
  str("expiresAt", { nullable: true, format: "date-time" }),
  str("revokedAt", { nullable: true, format: "date-time" }),
  str("createdAt", { required: true, format: "date-time" }),
  str("status", { required: true, enum: ["active", "revoked", "expired", "exhausted"] }),
];

/** API 令牌 DTO（对齐 domain/tokens.ts TokenDto；永不含明文/哈希——SELECT 面恒定排除 key 列） */
const TOKEN_DTO_FIELDS: FieldSpec[] = [
  str("id", { required: true, description: "令牌 ID" }),
  str("name", { nullable: true }),
  str("start", { nullable: true, description: "前缀（辨识用，非凭据）" }),
  arr("scopes", { type: "string", description: "scope 列表（资源:动作，见 tokenScopes.ts 白名单）" }, { required: true }),
  str("expiresAt", { nullable: true, format: "date-time" }),
  str("createdAt", { required: true, format: "date-time" }),
  str("lastRequest", { nullable: true, format: "date-time" }),
];

/** 审计事件 DTO（change hive-console-redesign G3.1；meta 读取侧白名单脱敏，见 domain/audit.ts） */
const AUDIT_EVENT_FIELDS: FieldSpec[] = [
  str("id", { required: true, description: "事件 ID（bigint 字符串）" }),
  str("type", { required: true, description: "事件类型（如 login.ok / domain.apply）" }),
  obj("actor", [
    str("id", { required: true }),
    str("username", { nullable: true }),
  ], { nullable: true, description: "操作者（系统事件为 null）" }),
  str("ip", { nullable: true, description: "来源 IP" }),
  obj("meta", [], { required: true, description: "事件事实（读取侧白名单脱敏，凭据类字段永不出现）" }),
  str("createdAt", { required: true, format: "date-time" }),
];

/** 审计读面公共错误 */
const AUDIT_ERRORS: ErrorEntry[] = [
  error(400, ErrorCodes.E_VALIDATION),
  error(401, ErrorCodes.E_UNAUTHENTICATED),
  error(401, ErrorCodes.E_ACCOUNT_BANNED),
  error(403, ErrorCodes.E_FORBIDDEN),
  error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
  error(403, ErrorCodes.E_TOKEN_SCOPE),
  error(429, ErrorCodes.E_RATE_LIMITED),
  error(500, ErrorCodes.E_INTERNAL),
  error(503, ErrorCodes.E_UNAVAILABLE),
];

/** 令牌面公共错误（change hive-cli §A：机器面 scope 收敛 + 会话面同款） */
const TOKEN_ERRORS: ErrorEntry[] = [
  error(401, ErrorCodes.E_UNAUTHENTICATED),
  error(401, ErrorCodes.E_ACCOUNT_BANNED),
  error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
  error(403, ErrorCodes.E_TOKEN_SCOPE),
  error(429, ErrorCodes.E_RATE_LIMITED),
  error(500, ErrorCodes.E_INTERNAL),
  error(503, ErrorCodes.E_UNAVAILABLE),
];

/** 会话面公共错误：未登录 / 封禁兜底 / 强改密门 / 意外异常 / 瞬态 DB */
const SESSION_ERRORS: ErrorEntry[] = [
  error(401, ErrorCodes.E_UNAUTHENTICATED),
  error(401, ErrorCodes.E_ACCOUNT_BANNED),
  error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
  error(500, ErrorCodes.E_INTERNAL),
  error(503, ErrorCodes.E_UNAVAILABLE),
];

const ADMIN_ERRORS: ErrorEntry[] = [error(403, ErrorCodes.E_FORBIDDEN), ...SESSION_ERRORS];

/** 非 GET 的 /api/* 统一 Origin 门（浏览器跨源 403） */
const ORIGIN_ERROR: ErrorEntry = error(403, ErrorCodes.E_ORIGIN_FORBIDDEN);

/** 公共读面（登录/注册/策略/探活等）的常见错误 */
const PUBLIC_READ_ERRORS: ErrorEntry[] = [
  error(500, ErrorCodes.E_INTERNAL),
  error(503, ErrorCodes.E_UNAVAILABLE),
];

// ---------------------------------------------------------------------------
// 操作目录（以 apps/api/src/http/routes/* 现状代码为准逐一登记）
// ---------------------------------------------------------------------------

export const OPERATIONS: OperationSpec[] = defineOperations([
  // ---- 系统面（internal） -------------------------------------------------
  {
    operationId: "healthz",
    method: "GET",
    path: "/healthz",
    summary: "进程存活探针",
    name: "health",
    tags: ["system"],
    audience: "internal",
    response: { description: "进程存活", fields: [bool("ok", { required: true })] },
  },
  {
    operationId: "authWorkerHealthz",
    method: "GET",
    path: "/v1/healthz",
    summary: "auth worker 依赖探活（DB 可用性）",
    name: "healthz",
    tags: ["auth-worker"],
    audience: "internal",
    response: { description: "依赖可用（DB 故障时 503 {ok:false}）", fields: [bool("ok", { required: true })] },
  },
  {
    operationId: "authWorkerIntrospect",
    method: "POST",
    path: "/v1/introspect",
    summary: "服务级会话核验（服务签名；账号快照 + 有效能力集）",
    name: "introspect",
    tags: ["auth-worker"],
    audience: "internal",
    body: [
      str("cookie", { required: true, description: "被核验会话的原始 Cookie 头值（签名覆盖 body）" }),
    ],
    response: {
      description: "账号快照 + 会话过期时间",
      fields: [
        bool("ok", { required: true }),
        obj("account", [
          str("id", { required: true }),
          str("username", { required: true }),
          str("displayName", { required: true }),
          str("kind", { required: true, enum: ["personal", "sub"] }),
          str("parentAccountId", { nullable: true }),
          str("status", { required: true, enum: ["active", "banned"] }),
          bool("banned", { required: true }),
          bool("mustChangePassword", { required: true }),
          str("createdVia", { nullable: true }),
          arr("capabilities", { type: "string" }, { required: true }),
        ], { required: true }),
        obj("session", [str("expiresAt", { required: true, format: "date-time" })], { required: true }),
      ],
    },
    errors: [
      error(400, ErrorCodes.E_VALIDATION),
      error(401, ErrorCodes.E_SERVICE_AUTH),
      error(401, ErrorCodes.E_INVALID_SESSION),
      error(429, ErrorCodes.E_RATE_LIMITED),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },

  // ---- 认证面（公开） ------------------------------------------------------
  {
    operationId: "authRegistrationPolicy",
    method: "GET",
    path: "/api/auth/registration-policy",
    summary: "注册策略（当前模式与用户名规则）",
    name: "registration-policy",
    tags: ["auth"],
    audience: "public",
    response: {
      description: "注册策略",
      fields: [
        str("mode", { required: true, enum: ["open", "invite", "closed"] }),
        str("usernamePattern", { required: true }),
        int("usernameMinLength", { required: true }),
        int("usernameMaxLength", { required: true }),
      ],
    },
    errors: PUBLIC_READ_ERRORS,
  },
  {
    operationId: "authUsernameAvailable",
    method: "GET",
    path: "/api/auth/username-available",
    summary: "用户名可用性预检（宽松限流）",
    name: "username-available",
    tags: ["auth"],
    audience: "public",
    query: [str("username", { required: true, description: "待预检用户名（未规范化值亦可）" })],
    response: {
      description: "可用性结果",
      fields: [
        str("username", { required: true, description: "规范化后的用户名" }),
        bool("available", { required: true }),
        str("reason", { nullable: true, description: "不可用原因（taken/格式原因）；可用为 null" }),
      ],
    },
    errors: [error(429, ErrorCodes.E_RATE_LIMITED), ...PUBLIC_READ_ERRORS],
  },
  {
    operationId: "authRegisterOpen",
    method: "POST",
    path: "/api/auth/register/open",
    summary: "开放注册（建号即会话）",
    name: "register-open",
    tags: ["auth"],
    audience: "public",
    body: [
      str("username", { required: true, description: "用户名（3-30 位小写字母或数字）" }),
      str("password", { required: true, description: "密码（8-72 位）" }),
      str("displayName", { description: "显示名（缺省＝用户名）" }),
    ],
    response: {
      description: "建号成功（下发会话 cookie）",
      fields: [
        obj("account", ACCOUNT_DTO_FIELDS, { required: true }),
        bool("mustChangePassword", { required: true }),
      ],
    },
    errors: [
      error(400, ErrorCodes.E_VALIDATION),
      error(400, ErrorCodes.E_USERNAME_INVALID),
      ORIGIN_ERROR,
      error(403, ErrorCodes.E_REGISTRATION_CLOSED),
      error(409, ErrorCodes.E_USERNAME_TAKEN),
      error(429, ErrorCodes.E_RATE_LIMITED),
      ...PUBLIC_READ_ERRORS,
    ],
  },
  {
    operationId: "authRegisterInvite",
    method: "POST",
    path: "/api/auth/register/invite",
    summary: "邀请注册（消耗邀请码）",
    name: "register-invite",
    tags: ["auth"],
    audience: "public",
    body: [
      str("username", { required: true, description: "用户名（3-30 位小写字母或数字）" }),
      str("password", { required: true, description: "密码（8-72 位）" }),
      str("displayName", { description: "显示名（缺省＝用户名）" }),
      str("inviteCode", { required: true, description: "邀请码" }),
    ],
    response: {
      description: "建号成功（核销邀请码；下发会话 cookie）",
      fields: [
        obj("account", ACCOUNT_DTO_FIELDS, { required: true }),
        bool("mustChangePassword", { required: true }),
      ],
    },
    errors: [
      error(400, ErrorCodes.E_VALIDATION),
      error(400, ErrorCodes.E_USERNAME_INVALID),
      error(400, ErrorCodes.E_INVITE_INVALID),
      ORIGIN_ERROR,
      error(403, ErrorCodes.E_REGISTRATION_CLOSED),
      error(409, ErrorCodes.E_USERNAME_TAKEN),
      error(429, ErrorCodes.E_RATE_LIMITED),
      ...PUBLIC_READ_ERRORS,
    ],
  },
  {
    operationId: "authLogin",
    method: "POST",
    path: "/api/auth/login",
    summary: "登录（建立会话 cookie）",
    name: "login",
    tags: ["auth"],
    audience: "public",
    body: [
      str("username", { required: true }),
      str("password", { required: true }),
    ],
    response: {
      description: "登录成功（下发会话 cookie）",
      fields: [
        obj("account", ACCOUNT_DTO_FIELDS, { required: true }),
        bool("mustChangePassword", { required: true }),
      ],
    },
    errors: [
      error(400, ErrorCodes.E_VALIDATION),
      error(401, ErrorCodes.E_INVALID_CREDENTIALS),
      ORIGIN_ERROR,
      error(403, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_INITIAL_PASSWORD_EXPIRED),
      error(429, ErrorCodes.E_RATE_LIMITED),
      ...PUBLIC_READ_ERRORS,
    ],
  },
  {
    operationId: "authLogout",
    method: "POST",
    path: "/api/auth/logout",
    summary: "登出（幂等；无会话也返回成功）",
    name: "logout",
    tags: ["auth"],
    audience: "public",
    response: { description: "已登出", fields: [bool("ok", { required: true })] },
    errors: [ORIGIN_ERROR, error(500, ErrorCodes.E_INTERNAL)],
  },
  {
    operationId: "authInitialPasswordTtl",
    method: "GET",
    path: "/api/auth/initial-password-ttl",
    summary: "初始密码有效期（小时；前端提示语用）",
    name: "initial-password-ttl",
    tags: ["auth"],
    audience: "public",
    response: { description: "有效期小时数", fields: [int("hours", { required: true })] },
    errors: PUBLIC_READ_ERRORS,
  },

  // ---- 认证面（会话） ------------------------------------------------------
  {
    operationId: "authMe",
    method: "GET",
    path: "/api/auth/me",
    summary: "当前账号（含能力回声与强改密旗标）",
    name: "me",
    tags: ["accounts"],
    audience: "user",
    scopes: ["account:read"],
    response: {
      description: "当前账号快照",
      fields: [
        obj("account", ACCOUNT_DTO_FIELDS, { required: true }),
        bool("mustChangePassword", { required: true }),
        arr("capabilities", {
          type: "object",
          fields: [
            str("capability", { required: true }),
            str("source", { required: true, enum: ["manual", "invite", "plan"] }),
            str("grantedAt", { required: true, format: "date-time" }),
            str("expiresAt", { nullable: true, format: "date-time" }),
            bool("inheritedFromParent", { required: true }),
            str("inheritedFromUserId", { nullable: true }),
          ],
        }, { required: true }),
      ],
    },
    errors: [...SESSION_ERRORS],
  },
  {
    operationId: "authPasswordChange",
    method: "POST",
    path: "/api/auth/password",
    summary: "修改密码（吊销他端会话；清强改密旗标）",
    name: "password-change",
    tags: ["auth"],
    audience: "user",
    body: [
      str("oldPassword", { required: true, description: "当前密码" }),
      str("newPassword", { required: true, description: "新密码（8-72 位，不得与当前相同）" }),
    ],
    response: {
      description: "改密成功",
      fields: [bool("ok", { required: true }), bool("mustChangePassword", { required: true })],
    },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_VALIDATION),
      error(400, ErrorCodes.E_PASSWORD_INVALID),
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },

  // ---- 有效能力（会话；change hive-cli tasks A6 薄路由） -------------------
  {
    operationId: "capabilitiesList",
    method: "GET",
    path: "/api/capabilities",
    summary: "当前账号有效能力集（子账号含父账号继承标注）",
    name: "list",
    tags: ["capabilities"],
    audience: "user",
    scopes: ["account:read"],
    response: {
      description: "有效能力（can 语义：子账号＝父∪自身，自身同名覆盖）",
      fields: [
        int("total", { required: true }),
        arr("items", { type: "object", fields: EFFECTIVE_CAPABILITY_FIELDS }, { required: true }),
      ],
    },
    errors: [...SESSION_ERRORS],
  },

  // ---- 子账号（会话） ------------------------------------------------------
  {
    operationId: "accountsSubList",
    method: "GET",
    path: "/api/accounts/sub",
    summary: "列出子账号（分页；admin 可指定父账号）",
    name: "list",
    tags: ["accounts", "sub"],
    audience: "user",
    scopes: ["account:read"],
    query: [
      str("parentAccountId", { description: "父账号过滤（admin 可用；主账号缺省＝自己）" }),
      str("search", { description: "用户名/显示名搜索" }),
      int("page", { description: "页码（缺省 1）" }),
      int("pageSize", { description: "每页条数（缺省 20，上限 100）" }),
    ],
    response: {
      description: "子账号分页",
      fields: [
        int("total", { required: true }),
        int("page", { required: true }),
        int("pageSize", { required: true }),
        int("limit", { required: true, description: "每个主账号的子账号配额" }),
        arr("items", { type: "object", fields: [...ACCOUNT_DTO_FIELDS, str("parentUsername", { nullable: true })] }, { required: true }),
      ],
    },
    errors: [
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_FORBIDDEN),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },
  {
    operationId: "accountsSubCreate",
    method: "POST",
    path: "/api/accounts/sub",
    summary: "开通子账号（一次性初始密码 + 首登强改密）",
    name: "create",
    tags: ["accounts", "sub"],
    audience: "user",
    body: [
      str("username", { required: true }),
      str("displayName", { description: "显示名（缺省＝用户名）" }),
      str("password", { description: "初始密码（缺省＝服务端生成）" }),
      str("parentAccountId", { description: "父账号（admin 可指定；主账号缺省＝自己）" }),
    ],
    response: {
      description: "子账号已创建（明文初始密码仅本次回显）",
      fields: [
        obj("account", ACCOUNT_DTO_FIELDS, { required: true }),
        str("initialPassword", { required: true, description: "一次性明文初始密码" }),
        bool("generated", { required: true, description: "是否服务端生成" }),
        str("parentAccountId", { required: true }),
      ],
    },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_VALIDATION),
      error(400, ErrorCodes.E_USERNAME_INVALID),
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_FORBIDDEN),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(409, ErrorCodes.E_USERNAME_TAKEN),
      error(409, ErrorCodes.E_SUB_ACCOUNT_LIMIT),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },

  // ---- 租户域名（会话） ----------------------------------------------------
  {
    operationId: "domainsOptions",
    method: "GET",
    path: "/api/domains/options",
    summary: "域名申请选项（服务白名单/冷却/示例）",
    name: "options",
    tags: ["domains"],
    audience: "user",
    scopes: ["domains:read"],
    response: {
      description: "选项单一信源",
      fields: [
        str("siteDomain", { required: true }),
        arr("serviceSlugs", { type: "string" }, { required: true }),
        arr("targetKinds", { type: "string" }, { required: true }),
        int("cooldownDays", { required: true }),
        int("maxTargetLength", { required: true }),
        str("username", { required: true }),
        str("example", { required: true }),
      ],
    },
    errors: [...SESSION_ERRORS],
  },
  {
    operationId: "domainsCreate",
    method: "POST",
    path: "/api/domains",
    summary: "申请域名（service slug + 目标地址）",
    name: "create",
    tags: ["domains"],
    audience: "user",
    scopes: ["domains:write"],
    body: [
      str("serviceSlug", { required: true, enum: [...SERVICE_SLUGS], description: "服务名（白名单）" }),
      str("targetKind", { required: true, enum: [...TARGET_KINDS] }),
      str("target", { required: true, description: "目标地址（http(s) URL）" }),
    ],
    response: {
      description: "域名已申请并同步到网关",
      fields: [obj("domain", DOMAIN_DTO_FIELDS, { required: true })],
    },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_VALIDATION),
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(409, ErrorCodes.E_DOMAIN_CONFLICT),
      error(409, ErrorCodes.E_DOMAIN_COOLDOWN),
      error(429, ErrorCodes.E_RATE_LIMITED),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },
  {
    operationId: "domainsList",
    method: "GET",
    path: "/api/domains",
    summary: "列出域名（分页）",
    name: "list",
    tags: ["domains"],
    audience: "user",
    scopes: ["domains:read"],
    query: [
      str("all", { enum: ["true", "false"], description: "admin：全库（缺省仅自己）" }),
      str("userId", { description: "admin：按账号过滤" }),
      str("status", { enum: ["active", "released"] }),
      int("page", { description: "页码（缺省 1）" }),
      int("pageSize", { description: "每页条数（缺省 20）" }),
    ],
    response: {
      description: "域名分页",
      fields: [
        int("total", { required: true }),
        int("page", { required: true }),
        int("pageSize", { required: true }),
        arr("items", { type: "object", fields: DOMAIN_DTO_FIELDS }, { required: true }),
      ],
    },
    errors: [
      error(400, ErrorCodes.E_VALIDATION),
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_FORBIDDEN),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },
  {
    operationId: "domainsRelease",
    method: "POST",
    path: "/api/domains/:id/release",
    summary: "释放域名（破坏性；进入冷却期）",
    name: "release",
    tags: ["domains"],
    audience: "user",
    scopes: ["domains:write"],
    destructive: true,
    pathParams: [str("id", { required: true, format: "uuid", description: "域名 ID" })],
    response: {
      description: "已释放（网关路由已吊销）",
      fields: [bool("ok", { required: true }), obj("domain", DOMAIN_DTO_FIELDS, { required: true })],
    },
    errors: [
      ORIGIN_ERROR,
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_FORBIDDEN),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(404, ErrorCodes.E_NOT_FOUND),
      error(409, ErrorCodes.E_CONFLICT),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },

  // ---- 官方通道（会话） ----------------------------------------------------
  {
    operationId: "tunnelsOptions",
    method: "GET",
    path: "/api/tunnels/options",
    summary: "通道申请选项（frps 地址/配额/默认目标）",
    name: "options",
    tags: ["tunnels"],
    audience: "user",
    scopes: ["tunnels:read"],
    response: {
      description: "选项单一信源",
      fields: [
        str("siteDomain", { required: true }),
        arr("serviceSlugs", { type: "string" }, { required: true }),
        int("maxActiveChannels", { required: true }),
        int("dailyCreateLimit", { required: true }),
        int("expiresDays", { required: true }),
        obj("frps", [
          str("serverAddr", { required: true }),
          num("serverPort", { required: true }),
          bool("tls", { required: true }),
        ], { required: true }),
        obj("defaultTarget", [
          str("host", { required: true }),
          num("port", { required: true }),
        ], { required: true }),
        str("username", { required: true }),
        str("example", { required: true }),
      ],
    },
    errors: [...SESSION_ERRORS],
  },
  {
    operationId: "tunnelsCreate",
    method: "POST",
    path: "/api/tunnels",
    summary: "创建通道（一次性通道令牌 + frpc 配置片段）",
    name: "create",
    tags: ["tunnels"],
    audience: "user",
    scopes: ["tunnels:write"],
    body: [
      str("serviceSlug", { required: true, enum: [...SERVICE_SLUGS] }),
      str("targetHost", { description: "目标主机（缺省＝服务端默认）" }),
      num("targetPort", { description: "目标端口 1-65535（缺省＝服务端默认）" }),
      int("expiresInDays", { description: "有效天数 1-365（缺省＝服务端默认）" }),
    ],
    response: {
      status: 201,
      description: "通道已创建（明文令牌仅本次回显）",
      fields: [
        obj("channel", TUNNEL_CHANNEL_FIELDS, { required: true }),
        str("token", { required: true, description: "一次性通道令牌（frpc 用）" }),
        str("frpcToml", { required: true, description: "可落盘的 frpc 配置片段" }),
      ],
    },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_VALIDATION),
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(409, ErrorCodes.E_TUNNEL_CONFLICT),
      error(409, ErrorCodes.E_TUNNEL_QUOTA),
      error(429, ErrorCodes.E_RATE_LIMITED),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },
  {
    operationId: "tunnelsList",
    method: "GET",
    path: "/api/tunnels",
    summary: "列出通道（分页）",
    name: "list",
    tags: ["tunnels"],
    audience: "user",
    scopes: ["tunnels:read"],
    query: [
      str("all", { enum: ["true", "false"], description: "admin：全库（缺省仅自己）" }),
      str("userId", { description: "admin：按账号过滤" }),
      str("status", { enum: ["active", "revoked", "expired"] }),
      int("page", { description: "页码（缺省 1）" }),
      int("pageSize", { description: "每页条数（缺省 20，上限 100）" }),
    ],
    response: {
      description: "通道分页（永不含通道令牌）",
      fields: [
        int("total", { required: true }),
        int("page", { required: true }),
        int("pageSize", { required: true }),
        arr("items", { type: "object", fields: TUNNEL_CHANNEL_FIELDS }, { required: true }),
      ],
    },
    errors: [
      error(400, ErrorCodes.E_VALIDATION),
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_FORBIDDEN),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },
  {
    operationId: "tunnelsShow",
    method: "GET",
    path: "/api/tunnels/:id",
    summary: "单通道详情（属主或 admin；无权限与不存在统一 404）",
    name: "show",
    tags: ["tunnels"],
    audience: "user",
    scopes: ["tunnels:read"],
    pathParams: [str("id", { required: true, format: "uuid", description: "通道 ID" })],
    response: {
      description: "通道详情（永不含通道令牌）",
      fields: [obj("channel", TUNNEL_CHANNEL_FIELDS, { required: true })],
    },
    errors: [
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(403, ErrorCodes.E_TOKEN_SCOPE),
      error(404, ErrorCodes.E_NOT_FOUND),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },
  {
    operationId: "tunnelsRevoke",
    method: "DELETE",
    path: "/api/tunnels/:id",
    summary: "吊销通道（破坏性）",
    name: "revoke",
    tags: ["tunnels"],
    audience: "user",
    scopes: ["tunnels:write"],
    destructive: true,
    pathParams: [str("id", { required: true, format: "uuid", description: "通道 ID" })],
    response: {
      description: "已吊销（网关路由已同步撤销）",
      fields: [
        bool("ok", { required: true }),
        bool("revoked", { required: true }),
        obj("channel", TUNNEL_CHANNEL_FIELDS, { required: true }),
      ],
    },
    errors: [
      ORIGIN_ERROR,
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_FORBIDDEN),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(404, ErrorCodes.E_NOT_FOUND),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },

  // ---- TURN 凭证（会话） ---------------------------------------------------
  {
    operationId: "turnCredentialsGet",
    method: "GET",
    path: "/api/webrtc/ice",
    summary: "领取 TURN 临时凭证（全响应 no-store）",
    name: "get",
    tags: ["turn", "credentials"],
    audience: "user",
    scopes: ["turn:read"],
    response: {
      description: "临时凭证（只签当前账号；不入库不落日志）",
      fields: [
        arr("iceServers", { type: "object" }, { required: true, description: "RTCIceServer 列表" }),
        int("ttl", { required: true, description: "凭证有效期（秒）" }),
        str("expiresAt", { required: true, format: "date-time" }),
        obj("quota", [
          int("used", { required: true }),
          int("limit", { required: true }),
          int("concurrentUsed", { required: true }),
          int("concurrentLimit", { required: true }),
        ], { required: true }),
      ],
    },
    errors: [
      error(400, ErrorCodes.E_VALIDATION),
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      ORIGIN_ERROR,
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(403, ErrorCodes.E_TURN_BANNED),
      error(429, ErrorCodes.E_RATE_LIMITED),
      error(429, ErrorCodes.E_TURN_CONCURRENT_QUOTA),
      error(429, ErrorCodes.E_TURN_DAILY_QUOTA),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },

  // ---- 管理面（admin） -----------------------------------------------------
  {
    operationId: "adminAccountsList",
    method: "GET",
    path: "/api/admin/accounts",
    summary: "列出全部账号（含封禁原因与能力）",
    name: "list",
    tags: ["admin", "accounts"],
    audience: "admin",
    scopes: ["admin:*"],
    query: [
      str("search", { description: "用户名/显示名搜索" }),
      int("page", { description: "页码（缺省 1）" }),
      int("pageSize", { description: "每页条数（缺省 20）" }),
    ],
    response: {
      description: "账号分页",
      fields: [
        int("total", { required: true }),
        int("page", { required: true }),
        int("pageSize", { required: true }),
        arr("items", {
          type: "object",
          fields: [
            ...ACCOUNT_DTO_FIELDS,
            str("banReason", { nullable: true }),
            str("banExpires", { nullable: true, format: "date-time" }),
            arr("capabilities", {
              type: "object",
              fields: [
                str("capability", { required: true }),
                str("source", { required: true, enum: ["manual", "invite", "plan"] }),
                str("expiresAt", { nullable: true, format: "date-time" }),
              ],
            }, { required: true }),
          ],
        }, { required: true }),
      ],
    },
    errors: [...ADMIN_ERRORS],
  },
  {
    operationId: "adminAccountsCreate",
    method: "POST",
    path: "/api/admin/accounts",
    summary: "内部开号（一次性初始密码 + 首登强改密）",
    name: "create",
    tags: ["admin", "accounts"],
    audience: "admin",
    scopes: ["admin:*"],
    body: [
      str("username", { required: true }),
      str("displayName", { description: "显示名（缺省＝用户名）" }),
      str("password", { description: "初始密码（缺省＝服务端生成）" }),
      str("kind", { enum: ["personal", "sub"] }),
      str("parentAccountId", { description: "kind=sub 时的父账号" }),
    ],
    response: {
      description: "账号已创建（明文初始密码仅本次回显）",
      fields: [
        obj("account", ACCOUNT_DTO_FIELDS, { required: true }),
        str("initialPassword", { required: true, description: "一次性明文初始密码" }),
        bool("generated", { required: true }),
      ],
    },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_VALIDATION),
      error(400, ErrorCodes.E_USERNAME_INVALID),
      error(409, ErrorCodes.E_USERNAME_TAKEN),
      ...ADMIN_ERRORS,
    ],
  },
  {
    operationId: "adminAccountsBan",
    method: "POST",
    path: "/api/admin/accounts/:id/ban",
    summary: "封禁账号（破坏性；原子吊销全部会话）",
    name: "ban",
    tags: ["admin", "accounts"],
    audience: "admin",
    scopes: ["admin:*"],
    destructive: true,
    pathParams: [str("id", { required: true, format: "uuid", description: "账号 ID" })],
    body: [str("reason", { description: "封禁原因（可查询、可对账）" })],
    response: { description: "已封禁", fields: [bool("ok", { required: true })] },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_CONFLICT),
      error(404, ErrorCodes.E_NOT_FOUND),
      ...ADMIN_ERRORS,
    ],
  },
  {
    operationId: "adminAccountsUnban",
    method: "POST",
    path: "/api/admin/accounts/:id/unban",
    summary: "解禁账号",
    name: "unban",
    tags: ["admin", "accounts"],
    audience: "admin",
    scopes: ["admin:*"],
    pathParams: [str("id", { required: true, format: "uuid", description: "账号 ID" })],
    response: { description: "已解禁", fields: [bool("ok", { required: true })] },
    errors: [ORIGIN_ERROR, error(404, ErrorCodes.E_NOT_FOUND), ...ADMIN_ERRORS],
  },
  {
    operationId: "adminAccountsResetInitialPassword",
    method: "POST",
    path: "/api/admin/accounts/:id/reset-initial-password",
    summary: "重置初始密码（破坏性；吊销全部会话 + 重新强改密）",
    name: "reset-initial-password",
    tags: ["admin", "accounts"],
    audience: "admin",
    scopes: ["admin:*"],
    destructive: true,
    pathParams: [str("id", { required: true, format: "uuid", description: "账号 ID" })],
    response: {
      description: "新初始密码（仅本次回显）",
      fields: [str("initialPassword", { required: true }), bool("mustChangePassword", { required: true })],
    },
    errors: [ORIGIN_ERROR, error(404, ErrorCodes.E_NOT_FOUND), ...ADMIN_ERRORS],
  },
  {
    operationId: "adminAccountsCapabilitiesGet",
    method: "GET",
    path: "/api/admin/accounts/:id/capabilities",
    summary: "账号能力（直接行 + 有效集与继承标注）",
    name: "get",
    tags: ["admin", "accounts", "capabilities"],
    audience: "admin",
    scopes: ["admin:*"],
    pathParams: [str("id", { required: true, format: "uuid", description: "账号 ID" })],
    response: {
      description: "能力快照",
      fields: [
        arr("items", { type: "object", fields: CAPABILITY_ROW_FIELDS }, { required: true }),
        arr("effective", { type: "object", fields: EFFECTIVE_CAPABILITY_FIELDS }, { required: true }),
        str("parentAccountId", { nullable: true }),
        bool("inheritedFromParent", { required: true }),
      ],
    },
    errors: [error(404, ErrorCodes.E_NOT_FOUND), ...ADMIN_ERRORS],
  },
  {
    operationId: "adminAccountsCapabilitiesSet",
    method: "PUT",
    path: "/api/admin/accounts/:id/capabilities",
    summary: "整套替换能力（幂等；逐项 diff 审计）",
    name: "set",
    tags: ["admin", "accounts", "capabilities"],
    audience: "admin",
    scopes: ["admin:*"],
    pathParams: [str("id", { required: true, format: "uuid", description: "账号 ID" })],
    body: [
      arr("grants", {
        type: "object",
        fields: [
          str("capability", { required: true, description: "能力名（^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$，≤64）" }),
          str("expiresAt", { format: "date-time", description: "过期时间（缺省＝永久）" }),
        ],
      }, { required: true, description: "目标状态（未列出的直接能力被回收）" }),
    ],
    response: {
      description: "替换后的能力快照（与 GET 同形）",
      fields: [
        arr("items", { type: "object", fields: CAPABILITY_ROW_FIELDS }, { required: true }),
        arr("effective", { type: "object", fields: EFFECTIVE_CAPABILITY_FIELDS }, { required: true }),
        str("parentAccountId", { nullable: true }),
        bool("inheritedFromParent", { required: true }),
      ],
    },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_VALIDATION),
      error(404, ErrorCodes.E_NOT_FOUND),
      ...ADMIN_ERRORS,
    ],
  },
  {
    operationId: "adminAccountsCapabilitiesGrant",
    method: "POST",
    path: "/api/admin/accounts/:id/capabilities",
    summary: "授予单项能力",
    name: "grant",
    tags: ["admin", "accounts", "capabilities"],
    audience: "admin",
    scopes: ["admin:*"],
    pathParams: [str("id", { required: true, format: "uuid", description: "账号 ID" })],
    body: [
      str("capability", { required: true, description: "能力名（同 SET 规则）" }),
      str("expiresAt", { format: "date-time", description: "过期时间（缺省＝永久）" }),
    ],
    response: {
      description: "已授予",
      fields: [obj("capability", CAPABILITY_ROW_FIELDS, { required: true })],
    },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_VALIDATION),
      error(404, ErrorCodes.E_NOT_FOUND),
      ...ADMIN_ERRORS,
    ],
  },
  {
    operationId: "adminAccountsCapabilitiesRevoke",
    method: "DELETE",
    path: "/api/admin/accounts/:id/capabilities/:capability",
    summary: "回收单项能力（破坏性）",
    name: "revoke",
    tags: ["admin", "accounts", "capabilities"],
    audience: "admin",
    scopes: ["admin:*"],
    destructive: true,
    pathParams: [
      str("id", { required: true, format: "uuid", description: "账号 ID" }),
      str("capability", { required: true, description: "能力名" }),
    ],
    response: { description: "已回收", fields: [bool("ok", { required: true })] },
    errors: [ORIGIN_ERROR, error(404, ErrorCodes.E_NOT_FOUND), ...ADMIN_ERRORS],
  },
  {
    operationId: "adminInvitesCreate",
    method: "POST",
    path: "/api/admin/invites",
    summary: "创建邀请码（可预置能力与用量/过期）",
    name: "create",
    tags: ["admin", "invites"],
    audience: "admin",
    scopes: ["admin:*"],
    body: [
      str("note", { description: "备注（≤200）" }),
      int("maxUses", { description: "可用次数 1-100（缺省 1）" }),
      str("expiresAt", { format: "date-time", description: "过期时间（必须为未来）" }),
      arr("grants", { type: "string", description: "预置能力名（≤50 项）" }),
    ],
    response: {
      description: "邀请码已创建",
      fields: [obj("invite", INVITE_DTO_FIELDS, { required: true })],
    },
    errors: [ORIGIN_ERROR, error(400, ErrorCodes.E_VALIDATION), ...ADMIN_ERRORS],
  },
  {
    operationId: "adminInvitesList",
    method: "GET",
    path: "/api/admin/invites",
    summary: "列出邀请码（分页）",
    name: "list",
    tags: ["admin", "invites"],
    audience: "admin",
    scopes: ["admin:*"],
    query: [
      int("page", { description: "页码（缺省 1）" }),
      int("pageSize", { description: "每页条数（缺省 20）" }),
    ],
    response: {
      description: "邀请码分页",
      fields: [
        int("total", { required: true }),
        int("page", { required: true }),
        int("pageSize", { required: true }),
        arr("items", { type: "object", fields: INVITE_DTO_FIELDS }, { required: true }),
      ],
    },
    errors: [...ADMIN_ERRORS],
  },
  {
    operationId: "adminInvitesRevoke",
    method: "POST",
    path: "/api/admin/invites/:id/revoke",
    summary: "吊销邀请码（破坏性）",
    name: "revoke",
    tags: ["admin", "invites"],
    audience: "admin",
    scopes: ["admin:*"],
    destructive: true,
    pathParams: [str("id", { required: true, format: "uuid", description: "邀请码 ID" })],
    response: {
      description: "已吊销",
      fields: [bool("ok", { required: true }), obj("invite", INVITE_DTO_FIELDS, { required: true })],
    },
    errors: [
      ORIGIN_ERROR,
      error(404, ErrorCodes.E_NOT_FOUND),
      error(409, ErrorCodes.E_CONFLICT),
      ...ADMIN_ERRORS,
    ],
  },
  {
    operationId: "adminSettingsAuthGet",
    method: "GET",
    path: "/api/admin/settings/auth",
    summary: "注册与初始密码设置（读）",
    name: "get",
    tags: ["admin", "settings", "auth"],
    audience: "admin",
    scopes: ["admin:*"],
    response: {
      description: "当前设置",
      fields: [
        str("registrationMode", { required: true, enum: ["open", "invite", "closed"] }),
        int("initialPasswordTtlHours", { required: true }),
      ],
    },
    errors: [...ADMIN_ERRORS],
  },
  {
    operationId: "adminSettingsAuthSet",
    method: "PUT",
    path: "/api/admin/settings/auth",
    summary: "注册与初始密码设置（写；至少提供一项）",
    name: "set",
    tags: ["admin", "settings", "auth"],
    audience: "admin",
    scopes: ["admin:*"],
    body: [
      str("registrationMode", { enum: ["open", "invite", "closed"] }),
      int("initialPasswordTtlHours", { description: "1-720 小时" }),
    ],
    response: {
      description: "写入后的设置（与 GET 同形）",
      fields: [
        str("registrationMode", { required: true, enum: ["open", "invite", "closed"] }),
        int("initialPasswordTtlHours", { required: true }),
      ],
    },
    errors: [ORIGIN_ERROR, error(400, ErrorCodes.E_VALIDATION), ...ADMIN_ERRORS],
  },

  // ---- API 令牌（机器凭据面；change hive-cli §A） --------------------------
  {
    operationId: "tokensCreate",
    method: "POST",
    path: "/api/tokens",
    summary: "创建 API 令牌（明文 token 仅本次回显）",
    name: "create",
    tags: ["tokens"],
    audience: "user",
    scopes: ["tokens:write"],
    body: [
      str("name", { required: true, description: "令牌名称（1-64 字）" }),
      arr("scopes", { type: "string", description: "scope 白名单（资源:动作）；缺省＝白名单全集" }),
      int("expiresInDays", { description: "有效天数 1-90（缺省 30）" }),
    ],
    response: {
      status: 201,
      description: "令牌已创建（明文 token 仅此一次回显）",
      fields: [
        str("token", { required: true, description: "一次性明文令牌（此后任何接口不再回显）" }),
        obj("apiKey", TOKEN_DTO_FIELDS, { required: true }),
      ],
    },
    errors: [ORIGIN_ERROR, error(400, ErrorCodes.E_VALIDATION), ...TOKEN_ERRORS],
  },
  {
    operationId: "tokensList",
    method: "GET",
    path: "/api/tokens",
    summary: "列出本人 API 令牌（永不含明文）",
    name: "list",
    tags: ["tokens"],
    audience: "user",
    scopes: ["tokens:read"],
    response: {
      description: "令牌列表",
      fields: [
        int("total", { required: true }),
        arr("items", { type: "object", fields: TOKEN_DTO_FIELDS }, { required: true }),
      ],
    },
    errors: [...TOKEN_ERRORS],
  },
  {
    operationId: "tokensRevoke",
    method: "DELETE",
    path: "/api/tokens/:id",
    summary: "吊销 API 令牌（破坏性；幂等）",
    name: "revoke",
    tags: ["tokens"],
    audience: "user",
    scopes: ["tokens:write"],
    destructive: true,
    pathParams: [str("id", { required: true, description: "令牌 ID" })],
    response: {
      description: "已吊销（不存在/非属主/已吊销时 revoked:false）",
      fields: [
        bool("ok", { required: true }),
        bool("revoked", { required: true }),
        obj("apiKey", TOKEN_DTO_FIELDS, { nullable: true }),
      ],
    },
    errors: [ORIGIN_ERROR, ...TOKEN_ERRORS],
  },

  // ---- 审计读面（change hive-console-redesign G3.1；specs/audit-log） -------
  {
    operationId: "auditList",
    method: "GET",
    path: "/api/audit",
    summary: "读取审计事件（本人；admin 可全站）",
    name: "list",
    tags: ["audit"],
    audience: "user",
    scopes: ["audit:read"],
    query: [
      str("all", { enum: ["1", "0"], description: "admin：1＝全站，0/缺省＝仅本人" }),
      str("type", { description: "事件类型前缀（如 login / domain）" }),
      str("since", { description: "起始时间（ISO 8601）" }),
      str("until", { description: "截止时间（ISO 8601）" }),
      int("page", { description: "页码（缺省 1）" }),
      int("pageSize", { description: "每页条数（缺省 20，上限 100）" }),
    ],
    response: {
      description: "审计事件分页（只读、时间倒序；meta 已脱敏）",
      fields: [
        int("total", { required: true }),
        arr("items", { type: "object", fields: AUDIT_EVENT_FIELDS }, { required: true }),
      ],
    },
    errors: [...AUDIT_ERRORS],
  },

  // ---- CLI 浏览器授权（change hive-cli §5.3 路径 A；tasks A6 先决件） -------
  {
    operationId: "cliToken",
    method: "POST",
    path: "/api/cli/token",
    summary: "CLI 授权签发（会话）/ 授权码换票（公开，PKCE S256）",
    name: "token",
    tags: ["cli"],
    audience: "public",
    body: [
      str("state", { description: "签发模式：CSRF nonce（原样回显）" }),
      str("codeChallenge", { description: "签发模式：PKCE S256 challenge（43-128）" }),
      str("method", { enum: ["S256"], description: "签发模式：PKCE 方法（仅 S256）" }),
      str("redirectUri", { description: "签发模式必填：回环回跳地址（http://127.0.0.1|localhost:<port>）；换票模式可选校验" }),
      str("deviceName", { description: "设备展示名（令牌名为 cli-<deviceName>）" }),
      str("decision", { enum: ["approve", "deny"], description: "签发模式：批准/拒绝（缺省 approve）" }),
      str("code", { description: "换票模式：一次性授权码（明文仅批准响应一次）" }),
      str("codeVerifier", { description: "换票模式：PKCE S256 verifier（32-128）" }),
    ],
    response: {
      description: "签发模式返回一次性 code（deny 时 error=access_denied）；换票模式返回一次性明文令牌",
      fields: [
        str("decision", { nullable: true, enum: ["approve", "deny"] }),
        str("code", { nullable: true, description: "一次性授权码（仅签发响应出现一次）" }),
        str("error", { nullable: true, enum: ["access_denied"] }),
        str("redirectUri", { nullable: true }),
        str("state", { nullable: true }),
        str("expiresAt", { nullable: true, format: "date-time" }),
        str("token", { nullable: true, description: "一次性明文 API 令牌（仅换票响应出现一次）" }),
        str("tokenId", { nullable: true }),
        str("name", { nullable: true }),
        arr("scopes", { type: "string", description: "令牌 scope（服务端固定集合）" }),
      ],
    },
    errors: [
      ORIGIN_ERROR,
      error(400, ErrorCodes.E_VALIDATION),
      error(401, ErrorCodes.E_UNAUTHENTICATED),
      error(401, ErrorCodes.E_ACCOUNT_BANNED),
      error(403, ErrorCodes.E_PASSWORD_CHANGE_REQUIRED),
      error(403, ErrorCodes.E_TOKEN_BANNED),
      error(429, ErrorCodes.E_RATE_LIMITED),
      error(500, ErrorCodes.E_INTERNAL),
      error(503, ErrorCodes.E_UNAVAILABLE),
    ],
  },
]);
