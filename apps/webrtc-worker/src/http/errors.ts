import type { Context } from "hono";

/** 错误约定：HTTP 状态 + { code, message, ...extra }；code 机器可读、message 中文人话 */
export const ErrorCodes = {
  E_VALIDATION: "E_VALIDATION",
  E_SERVICE_UNAUTHENTICATED: "E_SERVICE_UNAUTHENTICATED",
  E_TURN_BANNED: "E_TURN_BANNED",
  E_TURN_CONCURRENT_QUOTA: "E_TURN_CONCURRENT_QUOTA",
  E_TURN_DAILY_QUOTA: "E_TURN_DAILY_QUOTA",
  E_NOT_FOUND: "E_NOT_FOUND",
  E_METHOD_NOT_ALLOWED: "E_METHOD_NOT_ALLOWED",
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

export function errorResponse(
  c: Context,
  status: number,
  code: string,
  message: string,
  extra?: Record<string, unknown>,
) {
  return c.json(errorBody(code, message, extra), status as never);
}
