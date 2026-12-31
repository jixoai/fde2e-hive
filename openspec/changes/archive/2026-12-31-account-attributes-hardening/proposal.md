# account-attributes-hardening — 账号属性 API 复核 P2 硬化（Hive 侧）

## 背景

账号属性 change `account-attributes`（`8b0f88a9`，已归档 `2026-12-31-account-attributes`）独立复核
MERGE（0 P0/P1），留 7 项 P2（`/private/tmp/hive-review-account-attributes-verdict.md`）：
路径前缀判定三份拷贝；`contract.md` CORS 头与 `setChatCORS` 不一致；死类型 `tradePasswordVerifier`；
`r.URL.Path` 与 chi `RawPath` 编码斜杠不一致（fail-closed 401 但难推理）；非规范 base64url 尾比特被接受；
PUT 仍用 huma 默认 1MiB body 上限；无效 cookie + 有效 chat Bearer 回退 200 未写入契约。

本 change 只做 Hive 侧硬化，不改 API 契约语义（除更严格的非法输入拒绝）。

## 决定

- 单源 `isAccountAttributesPath(path)`，`sessionMiddleware`/`originGuard`/`chatCORSMiddleware` 共用。
- 入口拒绝含编码斜杠 `%2f`/`%5c`（大小写）或 `..` 段（含 `%2e%2e`）的 `/api/*` 路径 → 400 `E_VALIDATION`
  （`/api/apps/skills/skills/{name}` 的 `%2F` 单段技能名为既有唯一例外，点段仍拒）。
- `trade_password` 的 `hash` 必须规范 base64url（解码后重编码相等），否则 400 `E_VALIDATION`。
- `me-attribute-put` 设 `MaxBodyBytes: 8192`。
- 删死类型 `tradePasswordVerifier`。
- `server/docs/contract.md`：CORS 头按 `setChatCORS` 实际值校正；写明无效 cookie + 有效 chat Bearer 的回退语义。

## 非目标

- 不改 value shape 字段、allowlist、鉴权主体、审计 meta。

## 验收

- `go build ./...`、`go vet ./...`；`go test ./internal/httpapi -run 'TestAccountAttributes|TestEncodedPath' -count=1` 绿
  （临时库，跑完 DROP，不碰 `hive_go_dev`）；`go run ./cmd/hive spec check`、`spec lint-cli`、`cli go run . gen --check` 绿；
  `openspec validate account-attributes-hardening --type change --strict --json` 0 issue；独立子代理复核 MERGE。
