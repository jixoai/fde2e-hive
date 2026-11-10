/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "tunnelsCreate",
  "method": "POST",
  "path": "/api/tunnels",
  "group": [
    "tunnels"
  ],
  "name": "create",
  "summary": "创建通道（一次性通道令牌 + frpc 配置片段）",
  "audience": "user",
  "scopes": [
    "tunnels:write"
  ],
  "destructive": false,
  "responseStatus": 201,
  "args": [],
  "flags": [
    {
      "name": "service-slug",
      "kind": "string",
      "field": "serviceSlug",
      "in": "body",
      "required": true,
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
      "name": "target-host",
      "kind": "string",
      "field": "targetHost",
      "in": "body",
      "description": "目标主机（缺省＝服务端默认）"
    },
    {
      "name": "target-port",
      "kind": "number",
      "field": "targetPort",
      "in": "body",
      "description": "目标端口 1-65535（缺省＝服务端默认）"
    },
    {
      "name": "expires-in-days",
      "kind": "integer",
      "field": "expiresInDays",
      "in": "body",
      "description": "有效天数 1-365（缺省＝服务端默认）"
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
        "E_TUNNEL_CONFLICT",
        "E_TUNNEL_QUOTA"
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
