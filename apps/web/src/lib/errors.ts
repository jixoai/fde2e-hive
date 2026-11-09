// FDE2E Hive web —— 通用错误呈现（错误信封 → 人话 + 限流提示）
import { ApiError } from "@/lib/api";

export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === "E_RATE_LIMITED") {
      const seconds = error.retryAfterSec ?? 60;
      const wait = seconds < 60 ? `${seconds} 秒` : `${Math.ceil(seconds / 60)} 分钟`;
      return `请求过于频繁，请 ${wait} 后再试`;
    }
    return error.message;
  }
  return "网络异常，请稍后重试";
}
