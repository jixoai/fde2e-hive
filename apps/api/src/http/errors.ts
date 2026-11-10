import type { Context } from "hono";

/** 错误约定（design §4）：HTTP 状态码 + { code, message }；code 机器可读（E_*），message 中文人话 */
export const ErrorCodes = {
  E_VALIDATION: "E_VALIDATION",
  E_UNAUTHENTICATED: "E_UNAUTHENTICATED",
  E_FORBIDDEN: "E_FORBIDDEN",
  E_PASSWORD_CHANGE_REQUIRED: "E_PASSWORD_CHANGE_REQUIRED",
  E_INVALID_CREDENTIALS: "E_INVALID_CREDENTIALS",
  E_INITIAL_PASSWORD_EXPIRED: "E_INITIAL_PASSWORD_EXPIRED",
  E_ACCOUNT_BANNED: "E_ACCOUNT_BANNED",
  E_RATE_LIMITED: "E_RATE_LIMITED",
  E_USERNAME_TAKEN: "E_USERNAME_TAKEN",
  E_USERNAME_INVALID: "E_USERNAME_INVALID",
  E_PASSWORD_INVALID: "E_PASSWORD_INVALID",
  E_REGISTRATION_CLOSED: "E_REGISTRATION_CLOSED",
  E_INVITE_INVALID: "E_INVITE_INVALID",
  E_ORIGIN_FORBIDDEN: "E_ORIGIN_FORBIDDEN",
  E_NOT_FOUND: "E_NOT_FOUND",
  E_CONFLICT: "E_CONFLICT",
  E_DOMAIN_CONFLICT: "E_DOMAIN_CONFLICT",
  E_DOMAIN_COOLDOWN: "E_DOMAIN_COOLDOWN",
  E_SUB_ACCOUNT_LIMIT: "E_SUB_ACCOUNT_LIMIT",
  E_TUNNEL_CONFLICT: "E_TUNNEL_CONFLICT",
  E_TUNNEL_QUOTA: "E_TUNNEL_QUOTA",
  /** auth worker 面（/v1/introspect）：验签失败（缺头/时间戳非法或超窗/body 篡改/签名不符） */
  E_SERVICE_AUTH: "E_SERVICE_AUTH",
  /** auth worker 面：无会话、会话过期/已吊销、账号行不存在（对外统一文案） */
  E_INVALID_SESSION: "E_INVALID_SESSION",
  /** 公共 TURN 凭证（worker 语义原样透传；无价格字段） */
  E_TURN_BANNED: "E_TURN_BANNED",
  E_TURN_CONCURRENT_QUOTA: "E_TURN_CONCURRENT_QUOTA",
  E_TURN_DAILY_QUOTA: "E_TURN_DAILY_QUOTA",
  /** API 令牌机器面（change hive-cli §A；design §5.2）：封禁账号的令牌一票否决 */
  E_TOKEN_BANNED: "E_TOKEN_BANNED",
  /** API 令牌 scope 不覆盖所请求操作（或该操作不开放给令牌——如 admin 面/改密） */
  E_TOKEN_SCOPE: "E_TOKEN_SCOPE",
  /** 依赖/连接预算暂时不可用（可退避重试；复核 F6 池超时映射） */
  E_UNAVAILABLE: "E_UNAVAILABLE",
  E_INTERNAL: "E_INTERNAL",
} as const;

export type ErrorCode = (typeof ErrorCodes)[keyof typeof ErrorCodes];

export class ApiError extends Error {
  readonly status: number;
  readonly code: ErrorCode;
  readonly extra: Record<string, unknown> | undefined;

  constructor(status: number, code: ErrorCode, message: string, extra?: Record<string, unknown>) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.extra = extra;
  }
}

export function errorBody(code: string, message: string, extra?: Record<string, unknown>) {
  return extra ? { code, message, ...extra } : { code, message };
}

export function errorResponse(c: Context, status: number, code: string, message: string, extra?: Record<string, unknown>) {
  return c.json(errorBody(code, message, extra), status as never);
}
