/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "adminAccountsCapabilitiesGet",
  "method": "GET",
  "path": "/api/admin/accounts/{id}/capabilities",
  "group": [
    "admin",
    "accounts",
    "capabilities"
  ],
  "name": "get",
  "summary": "账号能力（直接行 + 有效集与继承标注）",
  "audience": "admin",
  "scopes": [
    "admin:*"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [
    {
      "name": "id",
      "required": true,
      "description": "账号 ID"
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
