# Tasks: feat-token-api-reveal

- [x] 1.1 后端新增 `tokenAPIScopeReveal = "tokenapi:reveal"`，reveal 改查该 scope；`tokenScopeOrder` 加入并更新 security 测试（16 scope）
- [x] 1.2 `tokenapi_test.go` 补 PAT reveal 测试（仅 read 403、仅 write 403、带 reveal 200，审计累计）
- [x] 1.3 Web scope 字典/中文名/单测更新（`tokenapi:reveal`、risk=write）；权限不足文案提示 reveal
- [x] 1.4 Web 授权码面板「查看授权码」→ 查看弹窗（loading/错误/明文/复制/关闭后再次查看）；创建弹窗改非一次性文案
- [x] 1.5 Web 单测更新：创建非一次性提示、reveal 弹窗展示完整明文、复制、关闭后再次 reveal、错误态
- [x] 1.6 CLI 新增 `hive token-api me --api-key <key>`（`POST /api/token-api/magpie/me`）并加入命令树；新增 CLI 测试
- [x] 1.7 CLI README 补 Token API 命令段与 reveal 权限说明
- [x] 1.8 重新生成 OpenAPI 与 CLI 生成表，`api:spec` / `api:spec:check` / `lint:cli` 通过
- [x] 1.9 更新 `openspec/specs/token-api/spec.md` 与 change delta；`openspec validate --strict` 通过
- [x] 1.10 运行后端 Go vet/单测/DB 集成测试、Web typecheck/vitest、CLI 测试
