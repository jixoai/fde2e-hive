/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "tunnelsList",
  "method": "GET",
  "path": "/api/tunnels",
  "group": [
    "tunnels"
  ],
  "name": "list",
  "summary": "列出通道（分页）",
  "audience": "user",
  "scopes": [
    "tunnels:read"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [
    {
      "name": "all",
      "kind": "string",
      "field": "all",
      "in": "query",
      "description": "admin：全库（缺省仅自己）",
      "choices": [
        "true",
        "false"
      ]
    },
    {
      "name": "user-id",
      "kind": "string",
      "field": "userId",
      "in": "query",
      "description": "admin：按账号过滤"
    },
    {
      "name": "status",
      "kind": "string",
      "field": "status",
      "in": "query",
      "choices": [
        "active",
        "revoked",
        "expired"
      ]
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
      "description": "每页条数（缺省 20，上限 100）"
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
