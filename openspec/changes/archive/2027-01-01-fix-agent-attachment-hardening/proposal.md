# Proposal: fix-agent-attachment-hardening —— 挂靠令牌加固收尾（mustChange 豁免 / 无 query 日志 / 80 口日志 / spec 补齐）

## Why

PR #57 独立复核与后续 #61/#62 复核留下三项收尾，并指出 #61/#62 为直接修复合入、未走 OpenSpec change
（违「一切任务走 OpenSpec change」红线）：

1. **mustChange 门与 `/api/models/ws` 口径不一**：挂靠令牌（`issued_via=attachment` 的机器令牌）作为
   Bearer 时与同一令牌换来的令牌登录会话应同口径豁免首登强改密门；HTTP 路径已在 #61 修复，
   但 `/api/models/ws`（挂在 session middleware 之外、自做鉴权）曾单独检查 `MustChangePassword`，
   #62 抽出 `mustChangeExempt` 共享谓词并接入 WS。
2. **nginx 访问日志脱敏不彻底**：`?token=` 可能出现在首访 URL；#61 起账号与 Hive vhost（account/hive/旧域 accounts）访问日志改为只记
   `$uri`（不含 args）且不记 `$http_referer`，但 `listen 80;` 重定向 server 块未显式声明 `access_log`，
   会继承 http 级 `main` 格式（`$request` 含 query，会把 token 写进 access.log / 容器 stdout）。本 PR 为
   三个 80 块显式加 safe 格式 `access_log`，并补测试钉住（含变异自证）。
3. **测试质量**：旧域 `log_format` 断言去重为单个精确正则常量并由变异自证守护；80 块 access_log
   断言删除后测试必须变红。

## What Changes

- `server/internal/httpapi/middleware.go`：`mustChangeExempt(snap)` 共享谓词（`TokenSession()` 或
  `Machine() && TokenIssuedVia == IssuedViaAttachment`），`mustChangeGate` 与 `modelsWSAuthenticate` 共用。
- `server/internal/httpapi/models_ws.go`：独立 `MustChangePassword` 检查改走同一谓词。
- `deploy/hive/nginx/{account,accounts,hive}.fde2e.com.conf`：三个 `listen 80` 块显式
  `access_log … <同名 safe 格式>`，不再继承 `main`。
- `deploy/hive/nginx/nginx-config.test.mjs`：80 块 access_log 断言 + 变异自证；旧域精确正则常量复用。
- 本 change 补齐 `agent-attachment` 与 `token-browser-login` spec 的对应要求与场景。

## 对应提交（均已合入 main）

- #61 `47feffd5`：mustChange 豁免挂靠 Bearer（HTTP）、无 query 日志格式、测试假绿修正、死代码清理。
- #62 `7d686e5a`：`mustChangeExempt` 共享谓词 + `/api/models/ws` 接入；旧域日志格式精确 pin + 变异自证。
- 本 PR（基于 `7d686e5a`）：80 口 safe access_log、旧域正则常量去重、spec 补齐。
