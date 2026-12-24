# Tasks

- [x] 1.1 `magpie.Client` 网关模式与 `/v1/magpie/usage/requests` 查询（丢弃 tz、保持脱敏/隔离）
- [x] 1.2 `server.webKey` 可选；默认模板只保留 `server.url` + `apiKey` 占位
- [x] 1.3 旧扁平模板按线路 origin 推断网关查询（宿主 magpie 仍走全局 Web fallback）
- [x] 1.4 Hive Go/Web 测试、规格与部署示例同步
- [x] 1.5 提交推送、生产 Hive 重新部署并验证请求列表查询（go-202612241245，WS usage.query 返回请求列表，welcome 无 server 段泄露）
