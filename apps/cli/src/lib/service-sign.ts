/**
 * 服务级请求签名（`hive auth introspect` 用）。
 *
 * 签名格式的契约源＝`packages/shared/src/service-auth.ts`（服务端验签单一信源）；
 * 本文件是 CLI 侧同构实现（避免 CLI 反向依赖服务端共享包），一致性由冻结向量测试把守
 * （test/service-sign.test.ts 的期望值由 shared 实现实算冻结）。
 *
 * signing string：`v1\n<METHOD>\n<PATH_WITH_QUERY>\n<timestampMs>\n<sha256(body)hex>`
 * 请求头：x-hive-ts（毫秒时间戳）、x-hive-sign（HMAC-SHA256 hex；验签侧亦接受 v1= 前缀）。
 */
import { createHash, createHmac } from "node:crypto";

export const SERVICE_TS_HEADER = "x-hive-ts";
export const SERVICE_SIGN_HEADER = "x-hive-sign";
export const SERVICE_SIGNATURE_VERSION = "v1";

export function hashServiceBody(body: string | undefined): string {
  return createHash("sha256").update(body ?? "").digest("hex");
}

export function buildServiceSigningString(input: {
  method: string;
  path: string;
  timestampMs: number;
  body?: string;
}): string {
  return [
    SERVICE_SIGNATURE_VERSION,
    input.method.toUpperCase(),
    input.path,
    String(input.timestampMs),
    hashServiceBody(input.body),
  ].join("\n");
}

export function signServiceRequest(input: {
  secret: string;
  method: string;
  path: string;
  body?: string;
  timestampMs?: number;
}): { timestampMs: number; signature: string } {
  const timestampMs = input.timestampMs ?? Date.now();
  const signing = buildServiceSigningString({
    method: input.method,
    path: input.path,
    timestampMs,
    body: input.body,
  });
  const signature = createHmac("sha256", input.secret).update(signing).digest("hex");
  return { timestampMs, signature };
}
