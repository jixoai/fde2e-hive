/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "adminSettingsAuthSet",
  "method": "PUT",
  "path": "/api/admin/settings/auth",
  "group": [
    "admin",
    "settings",
    "auth"
  ],
  "name": "set",
  "summary": "注册与初始密码设置（写；至少提供一项）",
  "audience": "admin",
  "scopes": [
    "admin:*"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [
    {
      "name": "registration-mode",
      "kind": "string",
      "field": "registrationMode",
      "in": "body",
      "choices": [
        "open",
        "invite",
        "closed"
      ]
    },
    {
      "name": "initial-password-ttl-hours",
      "kind": "integer",
      "field": "initialPasswordTtlHours",
      "in": "body",
      "description": "1-720 小时"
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
