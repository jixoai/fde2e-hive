# Tasks: feat-token-api-template-server-config

- [x] 1.1 定义模板 body `client` / `server` 分段 schema 与校验（client.routes/listen/apiKey/injectHeaders；server.url/webKey/apiKey）
- [x] 1.2 `tokenAPIRenderConfig` 拆分 client/server：下发客户端仅 client；服务端解析 server 段（含旧扁平模板兼容读取）
- [x] 1.3 按模板构造/缓存 Magpie client（url+webKey），WS usage/service 与 REST 用量/服务信息改用模板配置；全局 env 仅 fallback
- [x] 1.4 `tokenAPICodeUsageKey` 支持 server.apiKey/client.apiKey/injectHeaders；成员/访客批量应用参数含 MAGPIE_WEB_KEY
- [x] 1.5 默认 FDE2E/Magpie 模板预设加入 server 段与占位符；模板对话框说明参数（apiKey + MAGPIE_WEB_KEY）
- [x] 1.6 测试：模板校验/渲染分隔、server 段不下发、按模板 url+webKey 查询、缺 webKey 报错、既有用法回归
- [x] 1.7 更新 specs/README/env.example，跑 go test + web test + typecheck
