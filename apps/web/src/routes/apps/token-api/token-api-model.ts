// FDE2E Hive web —— Token API 纯函数与默认值（模板占位符识别 / 参数元数据 / 批量应用表单 / 主体辅助）
import type {
  TokenAPICode,
  TokenAPICodeKind,
  TokenAPITemplate,
  TokenAPITemplateParam,
} from "@/lib/api";

/** 与后端 tokenAPIParamPattern 一致：{{ key }} 内的参数名。 */
const TEMPLATE_PARAM_PATTERN = /\{\{\s*([A-Za-z_][A-Za-z0-9_.-]*)\s*\}\}/g;

/** 与后端 tokenAPIDefaultSecretRegex 一致：凭据类参数名默认按敏感字段处理。 */
const DEFAULT_SECRET_PATTERN = /key|secret|token|password/i;

/** FDE2E 默认双线路模板（新建模板时默认预填）：客户端双线路 + 服务端 Magpie 查询配置。 */
export const FDE2E_DEFAULT_TEMPLATE_BODY = `{
  "client": {
    "listen": "127.0.0.1:18899",
    "apiKey": "{{apiKey}}",
    "injectHeaders": {
      "X-API-Key": "{{apiKey}}"
    },
    "routes": [
      {
        "id": "fde2e-ip-direct",
        "server": "154.81.12.236:28444",
        "serverName": "fde2e.aiweb.xin",
        "kind": "direct",
        "enabled": true
      },
      {
        "id": "fde2e-service-direct",
        "server": "fde2e.aiweb.xin:443",
        "serverName": "fde2e.aiweb.xin",
        "kind": "service",
        "enabled": true
      }
    ]
  },
  "server": {
    "url": "https://fde2e.aiweb.xin",
    "webKey": "{{MAGPIE_WEB_KEY}}",
    "apiKey": "{{apiKey}}"
  }
}`;

/** Magpie 旧双线路模板（保留为可选预设）：magpie.aiweb.xin 客户端线路 + 服务端 Magpie 查询配置。 */
export const MAGPIE_TEMPLATE_BODY = `{
  "client": {
    "listen": "127.0.0.1:18899",
    "apiKey": "{{apiKey}}",
    "injectHeaders": {
      "X-API-Key": "{{apiKey}}"
    },
    "routes": [
      {
        "id": "ip-direct",
        "server": "154.81.12.236:28444",
        "serverName": "magpie.aiweb.xin",
        "kind": "direct",
        "enabled": true
      },
      {
        "id": "service-direct",
        "server": "magpie.aiweb.xin:443",
        "serverName": "magpie.aiweb.xin",
        "kind": "service",
        "enabled": true
      }
    ]
  },
  "server": {
    "url": "https://magpie.aiweb.xin",
    "webKey": "{{MAGPIE_WEB_KEY}}",
    "apiKey": "{{apiKey}}"
  }
}`;

/** 新建模板时预填的默认内容（FDE2E 双线路）。 */
export const DEFAULT_TEMPLATE_BODY = FDE2E_DEFAULT_TEMPLATE_BODY;

export type TokenApiTemplatePreset = {
  id: "fde2e" | "magpie";
  name: string;
  description: string;
  body: string;
};

/** 新建模板可选的预填预设：默认 FDE2E，保留旧 Magpie 线路。 */
export const TEMPLATE_PRESETS: readonly TokenApiTemplatePreset[] = [
  {
    id: "fde2e",
    name: "FDE2E 默认线路",
    description: "FDE2E 双线路：IP 直连 154.81.12.236:28444 + fde2e.aiweb.xin:443（按容量动态分担）；服务端查询走 fde2e.aiweb.xin",
    body: FDE2E_DEFAULT_TEMPLATE_BODY,
  },
  {
    id: "magpie",
    name: "Magpie 旧线路",
    description: "Magpie 双线路：magpie.aiweb.xin 直连与服务直连（按容量动态分担）；服务端查询走 magpie.aiweb.xin",
    body: MAGPIE_TEMPLATE_BODY,
  },
];

export type TemplateParamMeta = {
  label: string;
  placeholder: string;
  secret: boolean;
};

export function defaultParamSecret(key: string): boolean {
  return DEFAULT_SECRET_PATTERN.test(key);
}

/** 按首次出现顺序去重识别模板 body 中的 {{param}} 占位符。 */
export function detectTemplateParamKeys(body: string): string[] {
  const seen = new Set<string>();
  const keys: string[] = [];
  for (const match of body.matchAll(TEMPLATE_PARAM_PATTERN)) {
    const key = match[1];
    if (!key || seen.has(key)) continue;
    seen.add(key);
    keys.push(key);
  }
  return keys;
}

export function defaultParamMeta(key: string): TemplateParamMeta {
  return { label: key, placeholder: "", secret: defaultParamSecret(key) };
}

export function initialParamMeta(
  keys: readonly string[],
  params: readonly TokenAPITemplateParam[] = [],
): Record<string, TemplateParamMeta> {
  const byKey = new Map(params.map((param) => [param.key, param]));
  const meta: Record<string, TemplateParamMeta> = {};
  for (const key of keys) {
    const existing = byKey.get(key);
    meta[key] = existing
      ? {
          label: existing.label || key,
          placeholder: existing.placeholder ?? "",
          secret: existing.secret,
        }
      : defaultParamMeta(key);
  }
  return meta;
}

/** 新建/更新模板时提交的 params 元数据（顺序＝占位符在 body 中出现的顺序）。 */
export function buildTemplateParamsPayload(
  keys: readonly string[],
  meta: Readonly<Record<string, TemplateParamMeta>>,
) {
  return keys.map((key) => {
    const item = meta[key] ?? defaultParamMeta(key);
    const label = item.label.trim() || key;
    const placeholder = item.placeholder.trim();
    return {
      key,
      label,
      ...(placeholder ? { placeholder } : {}),
      secret: item.secret,
    };
  });
}

export type ApplyFormValues = Record<string, Record<string, string>>;

/** 某个授权码在切换/选中模板时的初始输入值：非敏感字段预填现值，敏感字段留空并掩码作提示。 */
export function initialApplyValues(
  code: TokenAPICode,
  template: TokenAPITemplate,
): Record<string, string> {
  const values: Record<string, string> = {};
  for (const param of template.params) {
    const existing = code.params?.[param.key] ?? "";
    values[param.key] = param.secret ? "" : existing;
  }
  return values;
}

export function applyValuesForCodes(
  codes: readonly TokenAPICode[],
  selectedIds: ReadonlySet<string>,
  template: TokenAPITemplate,
): ApplyFormValues {
  const values: ApplyFormValues = {};
  for (const code of codes) {
    if (!selectedIds.has(code.id)) continue;
    values[code.id] = initialApplyValues(code, template);
  }
  return values;
}

/** 敏感已有值用掩码占位，否则用模板声明的输入提示。 */
export function applyInputPlaceholder(
  code: TokenAPICode,
  param: TokenAPITemplateParam,
): string | undefined {
  if (param.secret) {
    const existing = code.params?.[param.key] ?? "";
    if (existing) return existing;
  }
  return param.placeholder || undefined;
}

// —— 授权主体（访客授权码 / 企业成员账号）辅助 ——

export type TokenApiTab = "members" | "codes" | "templates";

/** 兼容旧响应：缺省 kind 视为 guest。 */
export function tokenApiSubjectKind(subject: TokenAPICode): TokenAPICodeKind {
  return subject.kind === "member" ? "member" : "guest";
}

export function tokenApiSubjectIsMember(subject: TokenAPICode): boolean {
  return tokenApiSubjectKind(subject) === "member";
}

/** 卡片主标题：成员优先启用名称，其次 Hive 显示名/用户名；访客为授权码名称。 */
export function tokenApiSubjectTitle(subject: TokenAPICode): string {
  if (tokenApiSubjectIsMember(subject) && subject.member) {
    return subject.name || subject.member.displayName || subject.member.username;
  }
  return subject.name;
}

/** 成员用户名（访客返回 null）。 */
export function tokenApiSubjectUsername(subject: TokenAPICode): string | null {
  return tokenApiSubjectIsMember(subject) && subject.member ? subject.member.username : null;
}

/** 列表/弹窗里替代掩码授权码的副标识：成员为 @username，访客为 codeMasked。 */
export function tokenApiSubjectSecondary(subject: TokenAPICode): string {
  const username = tokenApiSubjectUsername(subject);
  if (username) return `@${username}`;
  return subject.codeMasked;
}

/** 成员显示名（访客返回 null）。 */
export function tokenApiSubjectDisplayName(subject: TokenAPICode): string | null {
  return tokenApiSubjectIsMember(subject) && subject.member
    ? subject.member.displayName || subject.member.username
    : null;
}

export function tokenApiKindNoun(kind: TokenAPICodeKind): string {
  return kind === "member" ? "成员账号" : "授权码";
}

export const MEMBER_DEFAULT_MAX_DEVICES = 3;

export type MemberFormField = "username" | "name" | "maxDevices";

export function validateMemberCreateForm(
  username: string,
  name: string,
  maxDevicesRaw: string,
): {
  errors: Partial<Record<MemberFormField, string>>;
  username: string;
  name: string;
  maxDevices: number;
} {
  const errors: Partial<Record<MemberFormField, string>> = {};
  const trimmedUsername = username.trim();
  if (trimmedUsername.length < 1) {
    errors.username = "请输入成员用户名";
  } else if (trimmedUsername.length > 64 || /\s/.test(trimmedUsername)) {
    errors.username = "用户名须为 1–64 个字符且不含空格";
  }
  const trimmedName = name.trim();
  if (trimmedName.length > 64) {
    errors.name = "名称不能超过 64 个字符";
  }
  const parsed = Number(maxDevicesRaw.trim());
  if (maxDevicesRaw.trim() === "" || !Number.isInteger(parsed) || parsed < 1 || parsed > 100) {
    errors.maxDevices = "设备席位上限须为 1–100 的整数";
  }
  return { errors, username: trimmedUsername, name: trimmedName, maxDevices: parsed };
}

export function validateMemberEditForm(
  name: string,
  maxDevicesRaw: string,
): {
  errors: Partial<Record<MemberFormField, string>>;
  name: string;
  maxDevices: number;
} {
  const errors: Partial<Record<MemberFormField, string>> = {};
  const trimmedName = name.trim();
  if (trimmedName.length < 1 || trimmedName.length > 64) {
    errors.name = "名称须为 1–64 个字符";
  }
  const parsed = Number(maxDevicesRaw.trim());
  if (maxDevicesRaw.trim() === "" || !Number.isInteger(parsed) || parsed < 1 || parsed > 100) {
    errors.maxDevices = "设备席位上限须为 1–100 的整数";
  }
  return { errors, name: trimmedName, maxDevices: parsed };
}
