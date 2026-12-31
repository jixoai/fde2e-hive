# Tasks: fix-agent-attachment-hardening

## S. 规格

- [x] S1 proposal + specs 增量（`agent-attachment` MODIFIED×1：挂靠令牌 mustChange 豁免与 WS 共用谓词；
  `token-browser-login` MODIFIED×1：账号与 Hive vhost（含 80 口重定向块）日志不含 query/Referer）；requirement 正文 ≤500 字符

## B. 后端（#61/#62 已合入）

- [x] B1 #61 `middleware.go` mustChangeGate 豁免 attachment 机器令牌；测试 must_change AI 员工挂靠 Bearer 业务端点 200、同账号自助 PAT 与人类 PAT 仍 403
- [x] B2 #62 `mustChangeExempt` 共享谓词 + `models_ws.go` 复用；测试 `TestModelsWebSocketMustChangeExemptsAttachmentBearer`（挂靠 Bearer 过 WS、自助 PAT 403、令牌登录 cookie 会话 200）+ 变异回退自证

## N. nginx 日志（#61/#62 + 本 PR）

- [x] N1 #61 三 vhost `log_format` 只记 `$uri`、无 `$args`/`$request_uri`/`$query_string`/`args=`/`$http_referer`
- [x] N2 #62 旧域 `log_format` 整段精确正则 pin + 变异自证（`$arg_token`/`$request`/`$args`/`$query_string`/`$http_referer`/`$request_uri`）
- [x] N3 本 PR：三个 `listen 80;` server 块显式 `access_log … <同名 safe 格式>`（不继承 `main`）；测试断言每块必须有 safe access_log + 删除变异自证
- [x] N4 本 PR：旧域精确正则抽为 `LEGACY_SAFE_LOG_FORMAT_PIN` 常量两处复用

## V. 验证

- [x] V1 门禁：`node --test deploy/hive/nginx/nginx-config.test.mjs`（16/16，含新断言与变异自证）；`gofmt -l .`/`go vet ./...`/`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`；fresh 临时库 go test（已 DROP）；`git diff --check`；`openspec validate fix-agent-attachment-hardening --strict` 0 issues；归档后受影响 specs strict 0 issues
