# Tasks: hive-go-rewrite

> 前置：`ops-deploy-hardening` 完成（生产机不再编译 + 部署锁 + 内存预检）。
> 纪律：契约先行；一服务一阶段；每阶段可独立上线/回滚；上一版 Node 镜像保留 ≥2 周。

## B0. 骨架与契约门

- [ ] B0.1 `server/` Go module + `cmd/hive` 多子命令骨架（serve/migrate/bootstrap-admin/spec/cli）
      - 验收：`go build ./...` 绿；`hive --help` 列出子命令；配置读取现有 env 变量
- [ ] B0.2 配置层（沿用 `apps/api/src/config.ts` 语义与变量名）与 `slog` JSON 日志
- [ ] B0.3 DB 层：pgxpool + 迁移 runner（兼容 `schema_migrations`、编号升序、单事务）
      - 验收：对测试库重跑 0001–0006 幂等；与 Node runner 对同一库互操作
- [ ] B0.4 操作目录迁移到 `internal/spec/operations.go`（44 操作 + audience/scopes）
- [ ] B0.5 `hive spec emit/check` 产出 `openapi/hive.openapi.json`
      - 验收：与现有 JSON **字节一致**；`spec:check` 绿；CLI `generate --check` 绿
- [ ] B0.6 CI：Go build/test + spec check + 契约测试骨架

## B1. webrtc-worker → Go

- [ ] B1.1 TURN REST 风格凭证签发（HMAC、TTL、用户标识）+ 并发/日配额 + 限流
- [ ] B1.2 ICE 下发（含 TURN/STUN 组合）与错误码枚举（`Retry-After` 语义）
- [ ] B1.3 契约测试（现有 webrtc 路由全部）+ coturn 真实 Allocate E2E
- [ ] B1.4 双跑对拍（同一 DB/同一请求集，响应差异为 0）
- [ ] B1.5 生产切换 + 观察 24h + 回滚演练

## B2. site-worker → Go

- [ ] B2.1 Host 路由（租户子域/自定义域/回滚）+ 1s 路由缓存 + 反代（超时/头处理/错误页）
- [ ] B2.2 缓存与指纹语义对拍（禁止「优化性改动」）
- [ ] B2.3 验收：`app-hivsmoke1109.site.fde2e.com` + 真实租户域全链路；p99 不劣于 Node
- [ ] B2.4 生产切换 + 观察 24h + 回滚演练

## B3. tunnel-worker → Go

- [ ] B3.1 frps server plugin 协议（Login/NewProxy/Ping/NewWorkConn/CloseProxy）用官方类型
- [ ] B3.2 每通道令牌校验、吊销即时生效、配额/冷却、审计 fail-closed
- [ ] B3.3 e2e：frpc 容器真连（登录→建通道→转发→吊销→拒连）
- [ ] B3.4 生产切换 + 观察 24h + 回滚演练

## B4. api → Go（含 auth）

- [ ] B4.1 中间件：会话鉴权、PAT 鉴权（scope）、限流、审计 fail-closed、错误映射、CORS/Origin
- [ ] B4.2 auth：登录/登出/me/改密（{{SECRET_jd5gyuek}} PHC 兼容）/注册三模式/用户名可用性
- [ ] B4.3 邀请核销事务（行锁 + 唯一索引 + 同事务 grants/审计）
- [ ] B4.4 账户域：子账号 CRUD/封禁/解禁/重置初始密码/能力分配/角色（新增端点）
- [ ] B4.5 域名域：申请/释放/冷却/作用域；通道域：创建/吊销/选项/健康
- [ ] B4.6 令牌域：创建（一次性明文）/列表（分页）/吊销/校验；CLI 授权（PKCE S256 + 交换）
- [ ] B4.7 审计读面（可读字段 + cursor + 过滤）与能力目录
- [ ] B4.8 44 操作契约测试（方法/路径/参数/状态码/错误码）+ 兼容矩阵（Node↔Go 双向）
- [ ] B4.9 影子流量对拍（Go 监听 15435，只读回放，差异报告为 0 才切）
- [ ] B4.10 生产切换（维护窗口，一次性重登；PAT 兼容或重发）+ 观察 7 天 + 回滚演练

## B5. CLI → Go（建议）

- [ ] B5.1 命令树生成（OpenAPI → cobra/flag）与手写命令（auth/settings/search/schema/products）
- [ ] B5.2 `hive auth login` PKCE 全流程 + 令牌存储（0600）+ 错误人话
- [ ] B5.3 分发：单二进制（darwin/linux × amd64/arm64）+ 校验和；替代 npm 私发通道
- [ ] B5.4 E2E：登录→令牌→产品命令→退出；与现版命令树对照

## B6. 下线与收口

- [ ] B6.1 删除 Node 服务实现与镜像/依赖；compose 只引用 Go 镜像
- [ ] B6.2 复测基线：内存/镜像/冷启动/错误率；写入文档
- [ ] B6.3 更新 `deploy/hive/README.md`、`.agents/docs/PROJECT-MAP.md`、发布 skill 指针
- [ ] B6.4 归档本 change；在 E2E-REPORTS 登记报告

## 验证门（每阶段）

- [ ] 单测/集成绿；契约测试绿；`hive spec check` 绿；镜像可构建；回滚演练通过
- [ ] 生产只读 smoke（前后计数一致、零意外写入）；无孤儿进程
- [ ] 报告：`.agents/reports/hive/hive-go-rewrite-<phase>/` + 公网链接
