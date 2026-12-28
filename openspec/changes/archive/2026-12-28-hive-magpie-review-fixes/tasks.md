# Tasks

- [x] 1.1 后端：`clearWebKey` 写入空 bytea；首个服务强制 `isDefault=true`；UI 首个实例默认开关打开
- [x] 1.2 后端：新增 `RevokeChatSessionsByAccount` 查询；改密/邮箱重置/管理员重置/封禁事务内吊销 chat 会话并记录审计计数
- [x] 1.3 后端：首次绑定失败清理孤儿 Magpie Key（并发/上限/落库/审计/提交）；绑定与余额更新失败回滚 Magpie 状态
- [x] 1.4 后端：`AddCallerKey` 仅按掩码匹配；chat 配置响应 `balanceCents`/`concurrency` 不含 omitempty；修正 `chat-runtime-config` browser-only 理由
- [x] 1.5 测试：服务清空 Key/首个默认、封禁/改密/重置吊销 chat 会话、首次绑定失败无孤儿、绑定与余额回滚、同名 Key 掩码匹配
- [x] 1.6 OpenAPI/CLI 重新生成与校验；OpenSpec 校验、归档与提交推送、重部署
