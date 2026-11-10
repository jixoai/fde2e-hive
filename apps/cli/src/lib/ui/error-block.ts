/**
 * 错误块渲染（design §6.3/§6.5）：`APIError [code] HTTP <status> <reason>` + message + 可行动 hint。
 *
 * - 后端错误码原样透出（CLI MUST NOT 自造 E_*）；
 * - status 级 hint：401→hive auth login；403→权限/能力指路（强改密→网页改密页；
 *   E_TOKEN_SCOPE→令牌 scope 指引）；404→资源名/ID；429→Retry-After；5xx→重试提示；
 * - 脱敏过滤器：任何输出路径上，已知令牌明文一律替换为 ***（日志卫生门）。
 */
import type { ApiError } from "../api.ts";
import type { Theme, OutputStreamLike } from "./theme.ts";

export const HTTP_REASONS: Record<number, string> = {
  400: "Bad Request",
  401: "Unauthorized",
  403: "Forbidden",
  404: "Not Found",
  405: "Method Not Allowed",
  409: "Conflict",
  410: "Gone",
  413: "Payload Too Large",
  415: "Unsupported Media Type",
  422: "Unprocessable Entity",
  429: "Too Many Requests",
  500: "Internal Server Error",
  502: "Bad Gateway",
  503: "Service Unavailable",
  504: "Gateway Timeout",
};

export type ErrorIo = {
  stderr: OutputStreamLike;
  theme: Theme;
  apiBaseUrl: string;
  /** 脱敏过滤器词表（令牌明文等） */
  secrets: readonly string[];
};

/** 令牌/敏感值脱敏（"" 不参与，避免全量替换） */
export function redactSecrets(text: string, secrets: readonly string[]): string {
  let out = text;
  for (const secret of secrets) {
    if (secret.length === 0) continue;
    out = out.split(secret).join("***");
  }
  return out;
}

/** 按 HTTP 状态/后端错误码产出 hint（无适用项返回 null） */
export function hintForApiError(
  apiBaseUrl: string,
  status: number | undefined,
  code: string | undefined,
): string | null {
  if (status === 401) return "运行 `hive auth login` 重新登录。";
  if (status === 403) {
    if (code === "E_PASSWORD_CHANGE_REQUIRED") {
      return `初始密码未修改：请登录网页端修改密码后重试（${apiBaseUrl}）。`;
    }
    if (code === "E_TOKEN_SCOPE") {
      return "令牌 scope 不足：请用 `hive tokens create` 重建令牌并补充所需 scope（命令所需 scope 见 `hive schema <命令>`）。";
    }
    if (code === "E_TOKEN_BANNED") return "账号已被禁用：请联系管理员。";
    return "当前账号无权执行该操作（权限或能力不足）。";
  }
  if (status === 404) return "资源不存在：请核对 ID 或名称。";
  if (status === 409) return "状态冲突：目标已被改动，请刷新后重试。";
  if (status === 429) return null; // 由调用方携带 Retry-After 秒数生成
  if (status !== undefined && status >= 500) return "服务端错误：请稍后重试。";
  return null;
}

function statusTail(theme: Theme, status: number | undefined): string {
  if (status === undefined) return "";
  const reason = HTTP_REASONS[status];
  const text = reason === undefined ? `HTTP ${status}` : `HTTP ${status} ${reason}`;
  return ` ${theme.dim(text)}`;
}

/** API 错误块：`APIError [code] HTTP <status>` + message + hint */
export function renderApiError(io: ErrorIo, err: ApiError): void {
  const codePart = err.code !== undefined ? ` [${io.theme.bold(err.code)}]` : "";
  const title = `${io.theme.red("APIError")}${codePart}${statusTail(io.theme, err.status)}`;
  const lines = [redactSecrets(title, io.secrets)];
  const message = err.message;
  if (message.length > 0) lines.push(`  ${redactSecrets(message, io.secrets)}`);

  let hint: string | null = null;
  if (err.kind === "network") {
    hint = `无法连接 hive API（${io.apiBaseUrl}）：请检查网络或 HIVE_API_URL 配置。`;
  } else if (err.kind === "timeout") {
    hint = "请求超时：请检查网络后重试。";
  } else if (err.status === 429 && err.retryAfterSec !== undefined) {
    hint = `请求过于频繁：请 ${err.retryAfterSec} 秒后重试。`;
  } else {
    hint = hintForApiError(io.apiBaseUrl, err.status, err.code);
  }
  if (hint !== null) lines.push(`  ${io.theme.cyan("→")} ${hint}`);
  io.stderr.write(`${lines.join("\n")}\n`);
}

/** 非 API 错误（CliError/UsageError/意外异常）的失败行 */
export function renderFailure(
  io: ErrorIo,
  options: { message: string; hint?: string | null; details?: readonly string[] },
): void {
  const lines = [`${io.theme.red("✘")} ${redactSecrets(options.message, io.secrets)}`];
  for (const detail of options.details ?? []) {
    lines.push(`  ${redactSecrets(detail, io.secrets)}`);
  }
  if (options.hint !== undefined && options.hint !== null) {
    lines.push(`  ${io.theme.cyan("→")} ${options.hint}`);
  }
  io.stderr.write(`${lines.join("\n")}\n`);
}
