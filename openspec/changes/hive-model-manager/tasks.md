# hive-model-manager — Tasks

## 0. 规格与契约

- [x] 0.1 proposal / design / specs 增量落盘
- [x] 0.2 scope 白名单（`models:read` / `models:write`）与 CLI 元数据登记

## 1. 后端

- [x] 1.1 迁移 `0030_model_manager.sql`
- [x] 1.2 `internal/modeldoc`：Keel v2 归一模型文档严格校验 + 单测
- [x] 1.3 `httpapi/models.go`：profiles CRUD/copy、devices register/list/select/heartbeat/offline/sync
- [x] 1.4 WS revision 通知 `/api/models/ws`（订阅→HTTP 拉取）
- [x] 1.5 密钥 AES-256-GCM + 掩码/明文边界（仅 sync activeProfile 明文）
- [x] 1.6 审计/人话/审计 meta 白名单（不含密钥）
- [x] 1.7 OpenAPI `spec emit` + CLI `gen` + `spec check`

## 2. CLI

- [x] 2.1 `hive models profiles ...` / `hive models devices ...` 命令
- [x] 2.2 命令投影表与覆盖测试

## 3. Web

- [x] 3.1 `/apps/models` 控制台（配置档/设备，五态）
- [x] 3.2 表单纯函数、hooks、单测与 typecheck
- [x] 3.3 token scope 适配层与能力词典更新

## 4. 测试与证据

- [x] 4.1 Go 测试 `models_test.go`（auth/scope/生命周期/掩码/加密/隔离/W/长轮询/WS）
- [x] 4.2 `TEST_DATABASE_URL=... go test ./... -count=1`
- [x] 4.3 `pnpm test` / `pnpm typecheck` / `pnpm lint:cli`
- [x] 4.4 截图证据（四档视口 × 五态，mock 数据）
- [x] 4.5 OpenSpec validate + archive dry-run（临时副本）
- [x] 4.6 文档：Void 同步契约 + README 章节

## 审查门禁

- [x] A 安全（自检 + Go 测试）：未登录/错 scope/跨账号/跨设备/凭据泄露/WS 未授权与错 secret
- [x] B 功能：register→select→sync→更新→长轮询/WS 通知→copy（models_test.go 全过）
- [x] C 视觉：五态 × 四档视口截图 21 张（`evidence/web-console/`，mock 数据，dark）

## 证据

- Go：`TEST_DATABASE_URL=... go test ./... -count=1`（全绿，含 `TestModels*` 6 项与 modeldoc 单测）
- 契约：`hive spec emit` → `go test ./internal/spec`（spec check 门）→ `hive gen` → `pnpm lint:cli`
- Web：`pnpm test`（CLI 129 + Web 646 passed + contrast 40/40）、`pnpm typecheck`、`pnpm --filter @fde2e-hive/web build`
- OpenSpec：`openspec validate hive-model-manager --strict` 通过；临时副本 archive 干跑通过（+6 requirements）
- 截图：`node tools/screenshot-models.mjs`（preview 端口 15446 已回收）
- 残余（P2/后续）：WS 当前为进程内通知（多实例部署需跨实例广播）；仅 V1 快速单 provider 表单（底层 API 支持多 provider/全 kind）；
  Dive 旧接口未迁移到模型管理（后续可把 Dive 转化管道改为消费 `/api/models/*`）；未做设备解绑/secret reset。
