import type { Context } from "hono";
import { ErrorCodes } from "./errors.ts";

/** 与 @hono/zod-validator 的 Hook result 结构兼容的最小类型（避免与其内部泛型纠缠） */
export type ValidationIssueLike = {
  path?: Array<string | number | symbol>;
  message?: string;
};

export type ValidationResultLike = {
  success: boolean;
  error?: { issues: ValidationIssueLike[] };
};

/** zod 校验失败 → 统一 400 { code: E_VALIDATION, message } 约定 */
export function validationHook(result: ValidationResultLike, c: Context) {
  if (!result.success && result.error) {
    const issue = result.error.issues[0];
    const field = issue?.path?.length ? `${issue.path.map(String).join(".")}：` : "";
    return c.json(
      { code: ErrorCodes.E_VALIDATION, message: `参数校验失败：${field}${issue?.message ?? ""}` },
      400,
    );
  }
  return undefined;
}
