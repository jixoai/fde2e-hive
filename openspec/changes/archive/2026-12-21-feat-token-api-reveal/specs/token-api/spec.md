# token-api Specification

## MODIFIED Requirements

### Requirement: 授权码与设备席位

Hive SHALL 为账号提供授权码生成、列表、详情、修改（名称/席位上限）、注销、恢复、删除
与 reveal；授权码默认 `max_devices = 3`，后台可改但 MUST NOT 低于已绑定设备数；授权码
明文 SHALL 在创建响应返回，并可在任意时刻通过显式 reveal 再次查看（授权码不是一次性
凭据；每次 reveal MUST 写入审计），库内只存 sha256 hash 与 AES-256-GCM 密文。

#### Scenario: 生成与注销
- GIVEN 已登录用户
- WHEN 创建授权码（未指定 maxDevices）
- THEN 返回 `TK-` 开头的 4 组授权码明文与 `maxDevices=3`；注销后状态为 `revoked`，在线
  WebSocket 收到 `revoked` 并断开，后续 `hello` 返回 `code_revoked`。

#### Scenario: 授权码始终可查看
- GIVEN 授权码已创建并已绑定设备
- WHEN 属主或管理员再次点击「查看授权码」/ 调用 reveal
- THEN 返回与创建时相同的完整明文；关闭弹窗后仍可再次点击查看，且不依赖剪贴板保留。

#### Scenario: 席位上限
- GIVEN 授权码 `max_devices=1` 且已绑定设备 A
- WHEN 设备 B 通过 WebSocket `hello` 绑定该授权码
- THEN 服务端返回 `device_limit` 错误并关闭，不新增设备行；设备 A 仍在线。

#### Scenario: 设备可见席位与其它设备
- GIVEN 授权码绑定设备 A 与 B，A 在线、B 离线
- WHEN 设备 A 发送 `hello` 并通过校验
- THEN `welcome.data.seats` 包含 `maxDevices=2`、`used=2` 与两台设备（A `self=true`,
  B `self=false`、`online=false`）；B 上线后 A 收到 `seats` 广播。

#### Scenario: 跨账号隔离
- GIVEN 账号 X 的授权码/模板
- WHEN 账号 Y（非 admin）读取/修改/注销/应用
- THEN 返回 404，不泄露存在性或配置。

### Requirement: Token scope 与 CLI 契约

Token API 读写操作 SHALL 受 `tokenapi:read` / `tokenapi:write` scope 约束，reveal MUST
要求 `tokenapi:reveal` scope（`tokenapi:read` 与 `tokenapi:write` 均不足以 reveal，除非
同时带有 `tokenapi:reveal`；浏览器会话按 `requireScope` 语义放行并保持属主/管理员边界）；
`tokenapi:reveal` MUST 属于 scope 白名单。所有 HTTP 操作 MUST 登记 CLI projection 并通过
`hive spec check`、`hive spec lint-cli` 与 CLI `gen --check`；`hive token-api me --api-key`
MUST 覆盖 `POST /api/token-api/magpie/me`。

#### Scenario: 只读令牌拒绝写操作
- GIVEN 仅有 `tokenapi:read` 的 PAT
- WHEN 调用创建授权码/应用模板
- THEN 返回 403；列表/详情读取成功。

#### Scenario: reveal 需要 tokenapi:reveal
- GIVEN 仅有 `tokenapi:read` 或仅有 `tokenapi:write` 的 PAT
- WHEN 调用 `POST /api/token-api/codes/{id}/reveal`
- THEN 返回 403；带有 `tokenapi:reveal` 的 PAT 返回 200 与完整明文并写审计。

#### Scenario: 契约无漂移
- GIVEN 改动已提交
- WHEN 运行 `go run ./cmd/hive spec check` 与 `go run ./cmd/hive spec lint-cli` 及 CLI `hive gen --check`
- THEN 均以 0 退出；`hive token-api me` 与 `hive token-api codes reveal` 均可解析执行。
