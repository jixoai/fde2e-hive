/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "auditList",
  "method": "GET",
  "path": "/api/audit",
  "group": [
    "audit"
  ],
  "name": "list",
  "summary": "读取审计事件（本人；admin 可全站）",
  "audience": "user",
  "scopes": [
    "audit:read"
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
      "description": "admin：1＝全站，0/缺省＝仅本人",
      "choices": [
        "1",
        "0"
      ]
    },
    {
      "name": "type",
      "kind": "string",
      "field": "type",
      "in": "query",
      "description": "事件类型前缀（如 login / domain）"
    },
    {
      "name": "since",
      "kind": "string",
      "field": "since",
      "in": "query",
      "description": "起始时间（ISO 8601）"
    },
    {
      "name": "until",
      "kind": "string",
      "field": "until",
      "in": "query",
      "description": "截止时间（ISO 8601）"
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
