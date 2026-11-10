/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "turnCredentialsGet",
  "method": "GET",
  "path": "/api/webrtc/ice",
  "group": [
    "turn",
    "credentials"
  ],
  "name": "get",
  "summary": "领取 TURN 临时凭证（全响应 no-store）",
  "audience": "user",
  "scopes": [
    "turn:read"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [],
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
        "E_PASSWORD_CHANGE_REQUIRED",
        "E_TURN_BANNED"
      ]
    },
    {
      "status": 429,
      "codes": [
        "E_RATE_LIMITED",
        "E_TURN_CONCURRENT_QUOTA",
        "E_TURN_DAILY_QUOTA"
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
