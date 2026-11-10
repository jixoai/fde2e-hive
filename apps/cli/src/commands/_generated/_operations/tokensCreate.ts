/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "tokensCreate",
  "method": "POST",
  "path": "/api/tokens",
  "group": [
    "tokens"
  ],
  "name": "create",
  "summary": "创建 API 令牌（明文 token 仅本次回显）",
  "audience": "user",
  "scopes": [
    "tokens:write"
  ],
  "destructive": false,
  "responseStatus": 201,
  "args": [],
  "flags": [
    {
      "name": "name",
      "kind": "string",
      "field": "name",
      "in": "body",
      "required": true,
      "description": "令牌名称（1-64 字）"
    },
    {
      "name": "scopes",
      "kind": "array",
      "field": "scopes",
      "in": "body"
    },
    {
      "name": "expires-in-days",
      "kind": "integer",
      "field": "expiresInDays",
      "in": "body",
      "description": "有效天数 1-90（缺省 30）"
    }
  ],
  "errors": [
    {
      "status": 400,
      "codes": [
        "E_VALIDATION"
      ]
    },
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
