# app-catalog Specification (delta: fix-accounts-layout-apps)

## ADDED Requirements

### Requirement: 应用图标展示与回退

accounts 用户端「我的应用」与首页快捷卡 MUST 为每个应用渲染图标 tile（40px）：图标源为官方图标库名称路由
`{centerOrigin}/icons/{appKey}/{size}.png`（`VITE_CENTER_ORIGIN` 可覆盖，默认 `https://center.fde2e.com`，
按 tile 逻辑尺寸选 2× 档，取 64/128 档）；图标加载失败或该 key 未在图标库收录时 MUST 回退为 lucide 单色字形
tile（不出现破图占位、不阻塞卡片渲染）。图标为装饰（`aria-hidden`），应用名称仍以文本呈现；
卡片 MUST NOT 以图标请求失败显示错误态或阻塞「打开」入口。

#### Scenario: 有母图应用渲染图标库图

- **WHEN** 外部客户打开 accounts「我的应用」，服务端返回 `chat`、`dive`、`tokenapi`
- **THEN** 对应卡片图标 tile 内为 `<img src="https://center.fde2e.com/icons/chat/64.png">`（dive/tokenapi 同构），
  图片 `aria-hidden`，卡片名称为可读文本

#### Scenario: 加载失败或无母图时回退字形

- **WHEN** `<img>` 触发 `error` 事件，或应用 key 不在图标库（如 `bugsink`、`magpie`、未知 key）
- **THEN** 同一 tile 内改渲染对应 lucide 字形（无图 key 用映射字形；未映射 key 用默认字形），不显示破图

#### Scenario: 图标库环境变量可覆盖

- **WHEN** 构建时设置 `VITE_CENTER_ORIGIN=https://alpha-center.fde2e.com`
- **THEN** `appIconUrl` 返回 `https://alpha-center.fde2e.com/icons/{key}/{size}.png`（去除重复尾斜杠）
