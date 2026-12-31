# chat-model-params — Tasks

- [x] 1.1 `server/internal/httpapi/apps_chat.go`：`chatModelConfig`/`chatModelConfigInput` 增 `temperature`（0..1）与 `thinkingBudgetTokens`（1024..1000000）；校验/克隆/存储解码/旧模型升级/分组合并贯通
- [x] 1.2 `chatUpgradeLegacyModels` 与 `chatNormalizeModelConfigs` 字段校验并输出六字段（未设置 null）
- [x] 1.3 测试 `apps_chat_test.go`：PUT 保存/回显/校验（temperature 越界、budget 过小/过大/非整数、0→null）、legacy 升级 null 字段、分组继承透传、public-config/models 字段
- [x] 1.4 P2-1/P2-2：非法类型（thinkingBudgetTokens 1024.5/字符串/布尔、temperature 字符串/布尔及其 groupOverrides）统一 400 E_VALIDATION + 字段 location（`internal/apierr/huma.go` 对 PUT `/api/apps/chat/config` 422→400）；OpenAPI 通过 `DropChatConfigValidationError422` 移除 PUT 的自动 422 响应（responses 仅 200/400/401/403/500/503），`spec emit/check` 通过；`apps_chat_test.go` 已补用例
- [x] 1.5 复核 P2-2：`POST /api/apps/chat/test` 的 huma 422 非 spec 约定范围（未要求 400），保留默认行为并在此记录
- [x] 2.1 `go run ./cmd/hive spec emit` 更新 `server/api/openapi.json` + `go run ./cmd/hive spec check` 通过
- [x] 2.2 CLI `chat.go` 默认元数据补 null 字段；`cli/internal/cmd/chat_test.go` fixture/断言更新；`hive gen --check` 通过（无新 Operation，仅 OpenAPI schema 字段变化，按需重生成确认零漂移）
- [x] 3.1 Web `lib/api.ts` `ChatModelConfig` 增两字段；`chat-app.tsx` 模型行/分组表新增温度与最大思考量输入、校验与载荷；`chat-app.test.tsx` 更新 fixture 与断言
- [x] 3.2 Web `pnpm typecheck`/`test`（chat-app）通过（可行范围内）
- [x] 4.1 `openspec validate chat-model-params --strict` 通过；tasks 勾选状态真实

## 已实跑门禁（2026-12-31 自走查，证据）

- `cd server && go test ./internal/httpapi -run TestChat -count=1` → PASS
- `cd server && go run ./cmd/hive spec emit` + `spec check` → `spec check: OK (api/openapi.json)`
- `cd server && go run ./cmd/hive spec lint-cli` → `cli parity: OK (385 operations, 90 browser-only exceptions)`
- `cd server && go test ./internal/httpapi -run 'TestChatConfig' -count=1` → PASS（含新增 422→400 非法类型用例）
- `cd cli && go run . gen --check` → `gen check: OK`
- `cd cli && go test ./internal/cmd -count=1` → PASS
- `cd apps/web && npx vitest run src/routes/apps/chat-app.test.tsx` → 16 passed; `npx tsc --noEmit` → 0 errors
- `openspec validate chat-model-params --strict` → valid

## 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [ ] **A 安全红队**（独立子代理）：管理员权限边界/输入校验/审计无 Key —— 本阶段自走查+单测；独立子代理三轴审查列入交付前
- [ ] **B 功能与链路红队**（独立子代理）：配置保存→public-config/runtime-config 下发→客户端透传逐条复现（客户端探针在 chat-client worktree）—— 单测+Node 探针自走查；独立子代理审查待回填
- [ ] **C 视觉与设备红队**（独立子代理）：管理页四档截图 —— 待交付前（本阶段仅 vitest 交互断言）
- [ ] **P0/P1 清零**；P2 已进 backlog 并标注去向（C 轴截图在前端 UI 视觉走查时补齐）
- [ ] 缺陷分级表：本阶段自走查 P0=0/P1=0；独立三轴待回填

## 验收

- [ ] Go httpapi chat 单测、spec check、CLI 生成校验输出已贴报告
- [ ] 规格变更已回写 change
