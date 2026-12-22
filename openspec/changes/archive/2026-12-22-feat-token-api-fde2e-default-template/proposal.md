# Proposal: feat-token-api-fde2e-default-template

## Why

Owner 2026-12-22 要求后台新建模板默认改用 `fde2e.aiweb.xin`（源站 IP `154.81.12.236`），
同时保留原 `magpie.aiweb.xin` 模板。

## What Changes

1. Token API 新建模板默认预填 FDE2E 双线路：`fde2e-ip-direct`
   （`154.81.12.236:28444`，`serverName: fde2e.aiweb.xin`）与 `fde2e-service-direct`
   （`fde2e.aiweb.xin:443`，`serverName: fde2e.aiweb.xin`）。
2. 保留 Magpie 旧双线路（`ip-direct` `154.81.12.236:28444` + `service-direct`
   `magpie.aiweb.xin:443`）为可选预设；新建模板弹窗提供预设切换，默认 FDE2E。
3. 同步模板名称 placeholder、后端校验示例文案、截图 mock、OpenSpec 与测试。

## Non-goals

- 不改 Magpie 代理 `MAGPIE_WEB_URL` 默认值（Hive 服务端调用 Magpie Web 的地址）。
- 不迁移已保存的旧模板（用户历史模板保持原样）。

## Impact

- `apps/web/src/routes/apps/token-api/token-api-model.ts`、`token-api-template-dialog.tsx`、
  `token-api-app.test.tsx`、`tools/screenshot-token-api.mjs`、
  `server/internal/httpapi/tokenapi.go`、`tokenapi_test.go`、`openspec/specs/token-api/spec.md`。
