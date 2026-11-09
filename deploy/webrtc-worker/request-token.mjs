#!/usr/bin/env node
/**
 * 服务令牌签名头生成器（运维/联调工具；与 apps/webrtc-worker/src/auth/serviceToken.ts 同规范）。
 *
 * 用法（secret 只从环境读，禁止命令行传参）：
 *   SERVICE_SECRET=... node request-token.mjs POST /v1/turn-credentials '{"account":"u_demo"}' [service]
 *
 * 输出：可直接喂给 curl 的 JSON 头对象（含 timestamp/nonce/signature）。
 */
import { createHash, createHmac, randomBytes } from "node:crypto";

const [, , methodArg, pathArg, bodyArg = "", serviceArg = "ops"] = process.argv;
if (!methodArg || !pathArg) {
  console.error("用法：SERVICE_SECRET=... node request-token.mjs <METHOD> <PATH_WITH_QUERY> [BODY] [SERVICE]");
  process.exit(2);
}
const secret = process.env.SERVICE_SECRET?.trim();
if (!secret || secret.length < 32) {
  console.error("SERVICE_SECRET 未设置或长度 <32");
  process.exit(2);
}
if (!/^[a-z][a-z0-9._-]{1,31}$/.test(serviceArg)) {
  console.error("service 需匹配 ^[a-z][a-z0-9._-]{1,31}$");
  process.exit(2);
}

const timestamp = String(Math.floor(Date.now() / 1000));
const nonce = randomBytes(16).toString("base64url");
const bodyHash = createHash("sha256").update(bodyArg).digest("hex");
const canonical = [methodArg.toUpperCase(), pathArg, timestamp, nonce, bodyHash, serviceArg].join("\n");
const signature = createHmac("sha256", secret).update(canonical).digest("hex");

console.log(
  JSON.stringify(
    {
      "X-FDE2E-Service": serviceArg,
      "X-FDE2E-Timestamp": timestamp,
      "X-FDE2E-Nonce": nonce,
      "X-FDE2E-Signature": signature,
    },
    null,
    2,
  ),
);
