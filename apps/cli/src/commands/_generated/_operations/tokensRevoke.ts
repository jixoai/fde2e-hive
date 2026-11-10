/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "tokensRevoke",
  "method": "DELETE",
  "path": "/api/tokens/{id}",
  "group": [
    "tokens"
  ],
  "name": "revoke",
  "summary": "吊销 API 令牌（破坏性；幂等）",
  "audience": "user",
  "scopes": [
    "tokens:write"
  ],
  "destructive": true,
  "responseStatus": 200,
  "args": [
    {
      "name": "id",
      "required": true,
      "description": "令牌 ID"
    }
  ],
  "flags": [],
  "errors": [
    {
      "status": 401,
      "codes": [
        "E_UNAUTHENTICATED",
        "E_ACCOUNT_BANNED"
      ]
    },
    {
      "status": 403,
      "codes": [
        "E_ORIGIN_FORBIDDEN",
        "E_PASSWORD_CHANGE_REQUIRED",
        "E_TOKEN_SCOPE"
      ]
    },
    {
      "status": 429,
      "codes": [
        "E_RATE_LIMITED"
      ]
    },
    {
      "status": 500,
      "codes": [
        "E_INTERNAL"
      ]
    },
    {
      "status": 503,
      "codes": [
        "E_UNAVAILABLE"
      ]
    }
  ]
};
