# Proposal: feat-token-api-reveal

## Why

Token API 授权码不是密码：它用于客户端绑定设备，需要随时复核与交付，而不是只在创建时
一次性显示。当前 reveal 接口仅凭 `tokenapi:write` 即可调用，Web 端点击后只自动复制到
剪贴板、明文不留在页面上，并且文案反复强调「只显示一次 / 关闭后无法再次查看」，与
Owner 需求「授权码始终可以查看，通过新增一个权限实现」不符；同时 CLI 生成表已声明
`hive token-api me` 但命令树缺少该子命令。

## What Changes

1. 新增 PAT scope `tokenapi:reveal` 并加入白名单；`reveal` 只接受 `tokenapi:reveal`
   （`tokenapi:read` / `tokenapi:write` 均不再能 reveal，除非同时持有 reveal）；浏览器会话
   仍按既有 `requireScope` 语义放行，管理员/属主边界不变。
2. Web `/apps/token-api` 授权码卡片改为「查看授权码」：点击调用 reveal 打开查看弹窗，
   显示完整明文（等宽、可复制、可关闭），支持 loading/错误，关闭后可再次打开查看；创建
   成功弹窗改为可复制并提示「之后可在列表随时再次查看」，删除一次性文案。
3. 前端 scope 字典/中文名/测试、权限不足文案与 OpenAPI 描述同步补充 `tokenapi:reveal`。
4. CLI 补齐 `hive token-api me --api-key <key>`（`POST /api/token-api/magpie/me`），更新
   README 中 Token API 命令段与 `reveal` 权限说明。
5. 更新 `token-api` 规格（授权码可随时查看、`tokenapi:reveal`）与相关测试。

## Impact

- 规格：`openspec/specs/token-api/spec.md`（MODIFIED：授权码与设备席位、Token scope 与 CLI 契约）。
- 后端：`server/internal/httpapi/tokenapi.go`、`security.go`、`security_test.go`、`tokenapi_test.go`。
- 前端：`apps/web/src/lib/token-scopes.ts`、`capability-labels.ts`、测试；`/apps/token-api` 面板/弹窗/状态文案。
- CLI：`cli/internal/cmd/tokenapi.go`、新增 `tokenapi_test.go`、`cli/README.md`；OpenAPI/生成表重新生成。
- 安全边界：授权码明文仍只在创建响应与显式 reveal 返回，库内仍只存 hash + 密文；每次 reveal 写审计。
