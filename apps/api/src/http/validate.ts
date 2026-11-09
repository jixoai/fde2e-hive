import type { Context } from "hono";
import { z } from "zod";
import { containsControlChars } from "../auth/username.ts";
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

/**
 * 通用文本参数防护（F-R3-1/F-R3-2）：长度边界 + 控制字符（C0/DEL，含 U+0000）拦截。
 *
 * 为什么必须在输入侧拦：`\u0000` 会让 PostgreSQL 报 `22021 invalid byte sequence`——
 * 邀请码路径曾被核销异常分类误判为 503（可退避重试的假信号），displayName 路径则直接 500。
 * 控制字符对任何自由文本参数都无合法用途，统一 400 `E_VALIDATION`，绝不下传到 PG。
 */
export function safeText(options: {
  min?: number;
  max: number;
  label: string;
  requiredMessage?: string;
  tooLongMessage?: string;
}) {
  const { min = 0, max, label, requiredMessage, tooLongMessage } = options;
  return z
    .string()
    .min(min, requiredMessage)
    .max(max, tooLongMessage ?? `${label}过长`)
    .superRefine((value, ctx) => {
      if (containsControlChars(value)) {
        ctx.addIssue({ code: "custom", message: `${label}包含非法字符` });
      }
    });
}
