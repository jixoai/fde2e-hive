/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "accountsSubList",
  "method": "GET",
  "path": "/api/accounts/sub",
  "group": [
    "accounts",
    "sub"
  ],
  "name": "list",
  "summary": "列出子账号（分页；admin 可指定父账号）",
  "audience": "user",
  "scopes": [
    "account:read"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [
    {
      "name": "parent-account-id",
      "kind": "string",
      "field": "parentAccountId",
      "in": "query",
      "description": "父账号过滤（admin 可用；主账号缺省＝自己）"
    },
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
      "description": "每页条数（缺省 20，上限 100）"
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
