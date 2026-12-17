## 1. 工作流与契约

- [x] 1.1 将所有 CLI workflow job 改为 GitHub-hosted `ubuntu-latest` runner。
- [x] 1.2 移除 self-hosted 持久 Go cache 步骤，启用 setup-go 官方缓存。
- [x] 1.3 在 push 与 pull_request 路径过滤器中包含服务端 API、OpenAPI 与 CLI workflow 变更。
- [x] 1.4 增加 cli-parity 的 CI runner 规格和场景。

## 2. 验收

- [x] 2.1 strict 校验 OpenSpec change 与主规格。
- [x] 2.2 检查 workflow YAML、工作流过滤条件和 cache 路径。
- [x] 2.3 运行本地 OpenAPI、CLI parity、代码生成检查。GitHub Actions 运行结果将在推送此 workflow 更新后由 CI 检查。
