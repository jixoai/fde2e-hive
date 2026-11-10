/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。
 * 来源：openapi/hive.openapi.json（apps/api/src/spec/operations.ts 操作目录单一信源）。
 * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */
import type { GeneratedOperation } from "../../../lib/runtime/types.ts";

export const operation: GeneratedOperation = {
  "operationId": "tunnelsOptions",
  "method": "GET",
  "path": "/api/tunnels/options",
  "group": [
    "tunnels"
  ],
  "name": "options",
  "summary": "通道申请选项（frps 地址/配额/默认目标）",
  "audience": "user",
  "scopes": [
    "tunnels:read"
  ],
  "destructive": false,
  "responseStatus": 200,
  "args": [],
  "flags": [],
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
