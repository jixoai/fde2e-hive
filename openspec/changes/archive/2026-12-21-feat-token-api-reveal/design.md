# Design: feat-token-api-reveal

## 权限模型

- `tokenapi:read`：读取模板/授权码/设备、`usage`、`me`。
- `tokenapi:write`：创建/修改/注销/恢复/删除/解绑/应用模板。
- `tokenapi:reveal`：仅用于 `POST /api/token-api/codes/{id}/reveal` 返回授权码明文。

后端 `tokenAPIRevealCode` 改为 `tokenAPIRequireScope(ctx, tokenAPIScopeReveal)`。
`requireScope` 对浏览器会话恒通过（`HasScope` 只约束 machine credential），因此浏览器
管理台/属主的既有边界不变；自服务 PAT 即使同时带 `tokenapi:write`，没有
`tokenapi:reveal` 也返回 403。`tokenScopeOrder` 紧随 `tokenapi:write` 加入
`tokenapi:reveal`，CLI 浏览器授权默认签发全部 16 个 scope。

## Web 交互

- 授权码卡片按钮文案「查看授权码」。
- 点击后立即打开 `TokenApiRevealCodeDialog`（loading 态「正在解密授权码…」），调用
  `POST /api/token-api/codes/{id}/reveal`；成功后展示等宽只读输入框 + 「复制授权码」，
  失败在弹窗内 Alert 显示错误并 toast。
- 关闭清空明文；再次点击重新调用 reveal，因此始终可查看。
- 创建成功弹窗复用 `OneTimeSecretDialog`，但覆盖 `alertTitle="可随时再次查看"` 与
  `note`，不再出现「仅显示一次 / 关闭后无法再次查看」。
- scope 字典中 `tokenapi:reveal` 归 `tokenapi` 组，`risk: "write"`（它暴露明文，属于敏感
  能力；同时沿用令牌 scope 风险只取 read|write 的约定，测试按后缀 `:reveal` 归为写类）。

## CLI

- `hive token-api me --api-key <key>` 调 `POST /api/token-api/magpie/me`，必填 flag
  `--api-key`；输出走 `renderValue`（table 展示 name/readOnly/version/tiers/models/limits/
  usage/topModels，`-o json|yaml` 输出原样 JSON/Map）。
- 现有 `codes reveal` 已覆盖 reveal 操作；权限由服务端 `tokenapi:reveal` 校验，README 明确说明。
- OpenAPI `spec emit` 后运行 `hive gen` 刷新生成表；`spec check` / `lint-cli` 保持通过。

## 兼容性

- 既有 PAT 若需 reveal 需重建或创建含 `tokenapi:reveal` 的令牌；纯读取/写入令牌不再能
  reveal（有意收紧，符合新权限边界）。
- 授权码库结构、WS 协议、设备席位逻辑不变。
