/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "adminAccountsBan",
  "method": "POST",
  "path": "/api/admin/accounts/{id}/ban",
  "group": [
    "admin",
    "accounts"
  ],
  "name": "ban",
  "summary": "封禁账号（破坏性；原子吊销全部会话）",
  "audience": "admin",
  "scopes": [
    "admin:*"
  ],
  "destructive": true,
  "responseStatus": 200,
  "args": [
    {
      "name": "id",
      "required": true,
      "description": "账号 ID"
    }
  ],
  "flags": [
    {
      "name": "reason",
      "kind": "string",
      "field": "reason",
      "in": "body",
      "description": "封禁原因（可查询、可对账）"
    }
  ],
  "errors": [
    {
      "status": 400,
      "codes": [
        "E_CONFLICT"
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
        "E_FORBIDDEN",
        "E_PASSWORD_CHANGE_REQUIRED"
      ]
    },
    {
      "status": 404,
      "codes": [
        "E_NOT_FOUND"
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
