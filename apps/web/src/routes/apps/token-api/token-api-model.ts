// FDE2E Hive web —— Token API 纯函数与默认值（模板占位符识别 / 参数元数据 / 批量应用表单）
import type { TokenAPICode, TokenAPITemplate, TokenAPITemplateParam } from "@/lib/api";

/** 与后端 tokenAPIParamPattern 一致：{{ key }} 内的参数名。 */
const TEMPLATE_PARAM_PATTERN = /\{\{\s*([A-Za-z_][A-Za-z0-9_.-]*)\s*\}\}/g;

/** 与后端 tokenAPIDefaultSecretRegex 一致：凭据类参数名默认按敏感字段处理。 */
const DEFAULT_SECRET_PATTERN = /key|secret|token|password/i;

/** 新建模板时预填的示例内容（含 {{apiKey}} 占位符）。 */
export const DEFAULT_TEMPLATE_BODY = `{
  "listen": "127.0.0.1:18899",
  "apiKey": "{{apiKey}}",
  "injectHeaders": {
    "X-API-Key": "{{apiKey}}"
  },
  "routes": [
    {
      "id": "magpie",
      "server": "magpie.aiweb.xin:28444",
      "serverName": "magpie.aiweb.xin",
      "kind": "proxy",
      "enabled": true
    }
  ]
}`;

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
