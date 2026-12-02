/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "adminInviteRegistrationsCreate",
  "method": "POST",
  "path": "/api/admin/invite-registrations",
  "group": [
    "admin",
    "invite-registrations"
  ],
  "name": "create",
  "summary": "创建邀请注册（可预置能力与用量/过期）",
  "audience": "admin",
  "scopes": [
    "admin:*"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [
    {
      "name": "note",
      "kind": "string",
      "field": "note",
      "in": "body",
      "description": "备注（≤200）"
    },
    {
      "name": "max-uses",
      "kind": "integer",
      "field": "maxUses",
      "in": "body",
      "description": "可用次数 1-100（缺省 1）"
    },
    {
      "name": "expires-at",
      "kind": "string",
      "field": "expiresAt",
      "in": "body",
      "description": "过期时间（必须为未来）"
    },
    {
      "name": "grants",
      "kind": "array",
      "field": "grants",
      "in": "body"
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
