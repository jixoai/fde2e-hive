import type { Context } from "hono";
import { ApiError, ErrorCodes, errorResponse } from "./errors.ts";
import { isTransientDbErrorDeep } from "./helpers.ts";

/**
 * 统一异常出口（change feat-auth-worker-introspect 从 app.ts 抽出为共享模块）：
 * 主应用与独立 auth worker app 使用同一份错误语义，避免两处漂移。
 *
 * - `ApiError`：按声明状态与 code 返回，503 统一带 `Retry-After`（退避语义，复核 N1）；
 * - 瞬态 DB 故障（池超时/锁超时/语句超时/连接故障，含 cause 链）：503 E_UNAVAILABLE + Retry-After；
 * - 其余：500 E_INTERNAL（日志只打印错误对象，不含请求体/凭据）。
 */
export function apiErrorHandler(err: unknown, c: Context) {
  if (err instanceof ApiError) {
    // 统一退避语义（复核 N1）：所有 503 E_UNAVAILABLE 都带 Retry-After——无论来自
    // 本层瞬态判定还是路由映射（mapRegistrationError 等）。
    if (err.status === 503) c.header("Retry-After", "5");
    return errorResponse(c, err.status, err.code, err.message, err.extra);
  }
  // 连接预算耗尽/瞬态 DB 故障＝暂时不可用（非内部错误）：503 + Retry-After，客户端可退避重试。
  // 遍历 cause 链（复核 N1）：引擎把 pg-pool 超时包进 APIError.cause，直检必漏 → /me 等过引擎路径曾 500。
  if (isTransientDbErrorDeep(err)) {
    console.error("[api] 数据库暂不可用（连接池/瞬态故障）：", err);
    c.header("Retry-After", "5");
    return errorResponse(c, 503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
  console.error("[api] 未处理异常：", err);
  return errorResponse(c, 500, ErrorCodes.E_INTERNAL, "服务器内部错误");
}
