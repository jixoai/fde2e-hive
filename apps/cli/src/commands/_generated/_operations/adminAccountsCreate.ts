/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "adminAccountsCreate",
  "method": "POST",
  "path": "/api/admin/accounts",
  "group": [
    "admin",
    "accounts"
  ],
  "name": "create",
  "summary": "内部开号（一次性初始密码 + 首登强改密）",
  "audience": "admin",
  "scopes": [
    "admin:*"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [
    {
      "name": "username",
      "kind": "string",
      "field": "username",
      "in": "body",
      "required": true
    },
    {
      "name": "display-name",
      "kind": "string",
      "field": "displayName",
      "in": "body",
      "description": "显示名（缺省＝用户名）"
    },
    {
      "name": "password",
      "kind": "string",
      "field": "password",
      "in": "body",
      "description": "初始密码（缺省＝服务端生成）"
    },
    {
      "name": "kind",
      "kind": "string",
      "field": "kind",
      "in": "body",
      "choices": [
        "personal",
        "sub"
      ]
    },
    {
      "name": "parent-account-id",
      "kind": "string",
      "field": "parentAccountId",
      "in": "body",
      "description": "kind=sub 时的父账号"
    }
  ],
  "errors": [
    {
      "status": 400,
      "codes": [
        "E_VALIDATION",
        "E_USERNAME_INVALID"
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
      "status": 409,
      "codes": [
        "E_USERNAME_TAKEN"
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
