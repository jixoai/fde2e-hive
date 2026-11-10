/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "domainsCreate",
  "method": "POST",
  "path": "/api/domains",
  "group": [
    "domains"
  ],
  "name": "create",
  "summary": "申请域名（service slug + 目标地址）",
  "audience": "user",
  "scopes": [
    "domains:write"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [
    {
      "name": "service-slug",
      "kind": "string",
      "field": "serviceSlug",
      "in": "body",
      "required": true,
      "description": "服务名（白名单）",
      "choices": [
        "app",
        "web",
        "docs",
        "portal",
        "console",
        "chat",
        "blog",
        "shop",
        "status"
      ]
    },
    {
      "name": "target-kind",
      "kind": "string",
      "field": "targetKind",
      "in": "body",
      "required": true,
      "choices": [
        "channel",
        "upstream"
      ]
    },
    {
      "name": "target",
      "kind": "string",
      "field": "target",
      "in": "body",
      "required": true,
      "description": "目标地址（http(s) URL）"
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
        "E_PASSWORD_CHANGE_REQUIRED"
      ]
    },
    {
      "status": 409,
      "codes": [
        "E_DOMAIN_CONFLICT",
        "E_DOMAIN_COOLDOWN"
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
