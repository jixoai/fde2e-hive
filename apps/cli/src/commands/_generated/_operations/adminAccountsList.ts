/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "adminAccountsList",
  "method": "GET",
  "path": "/api/admin/accounts",
  "group": [
    "admin",
    "accounts"
  ],
  "name": "list",
  "summary": "列出全部账号（含封禁原因与能力）",
  "audience": "admin",
  "scopes": [
    "admin:*"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [
    {
      "name": "search",
      "kind": "string",
      "field": "search",
      "in": "query",
      "description": "用户名/显示名搜索"
    },
    {
      "name": "page",
      "kind": "integer",
      "field": "page",
      "in": "query",
      "description": "页码（缺省 1）"
    },
    {
      "name": "page-size",
      "kind": "integer",
      "field": "pageSize",
      "in": "query",
      "description": "每页条数（缺省 20）"
    }
  ],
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
