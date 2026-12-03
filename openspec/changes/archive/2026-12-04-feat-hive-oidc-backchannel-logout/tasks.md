# Tasks: feat-hive-oidc-backchannel-logout

- [x] 1.1 迁移 0021 + sqlc：`backchannel_logout_uri`、目标 client 查询
- [x] 1.2 Client/DTO/admin API 支持字段；discovery 声明支持
- [x] 1.3 签名 logout_token（kid/iss/aud/iat/jti/sub/sid/events）
- [x] 1.4 异步投递 + 3 次重试 + 审计（无 token）
- [x] 1.5 触发：登出、停用、改密、撤销授权
- [x] 2.1 单测：claims、重试、4xx 不重试、目标筛选
- [x] 2.2a 集成：停用测试账号 / 浏览器登出 → mock RP 收到 token（sid 对齐）
- [x] 2.2b Echo 真实端点 E2E：Hive 登录→Echo 会话 200→Hive 登出→Echo 401；审计 delivered/httpStatus=200
- [x] 3.1a 配置 echo-web URI；生产 discovery/部署验证；对接文档
- [x] 3.1b 归档 change；关闭 hive#3
