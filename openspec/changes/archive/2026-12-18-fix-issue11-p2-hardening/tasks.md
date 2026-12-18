## 1. 轮换与签名安全

- [x] 1.1 修复 Android/Apple 轮换在 API 超时或本地落盘失败时的状态核实，pending 状态只有 Hive 状态一致后才可清除。
- [x] 1.2 修复 Android 新包回滚请求，回滚需携带服务端要求的旧/新包身份并验证结果。
- [x] 1.3 非 lineage Android 签名后检查 APK 实际 signer 指纹等于 Hive 绑定指纹。
- [x] 1.4 区分活动密钥到期与 lineage 历史证书到期，保留可验证的有效历史并拒绝重复证书指纹歧义。
- [x] 1.5 增加唯一指纹约束和 lineage 引用的同提供端数据库校验，并补旧记录迁移测试。

## 2. 任务和设备生命周期

- [x] 2.1 服务设备凭据加入过期时间与幂等安全轮换 API/CLI，响应丢失时可取回同一凭据，轮换期间旧凭据仅在明确窗口内有效。
- [x] 2.2 fetch、download event 和 transfer 统一拒绝已过期 job，覆盖边界与并发。
- [x] 2.3 修复 tar 输入格式校验、接收和执行契约，使注册预设格式定义唯一且一致。
- [x] 2.4 实现有界批量清理过期 service_jobs/service_transfers，并安全清理过期提供端 `.output`、manifest 和临时任务文件。
- [x] 2.5 对相对命令记录提供端工作目录，serve 时在该目录运行并拒绝危险路径/符号链接状态。
- [x] 2.6 下载/公证任务由有界 worker 处理；下载事件使用可靠轮询/补投，不阻塞唯一任务循环。
- [x] 2.7 设备 revoke、listen、transfer-pair 生命周期串行一致，补竞态测试。

## 3. 负载与数据边界

- [x] 3.1 清理或限制 serviceHub provider/transfer、租约 token、任务 controller 等内存表，避免长期增长。
- [x] 3.2 给 job create 与 fetch 增加有界账户级速率限制；支持幂等键并防止重试创建重复任务/下载。
- [x] 3.3 验证 multipart/frame 以及 requester/device/account/group 的关联约束，补拒绝越界写入的数据库测试。
- [x] 3.4 验证当前 main 的 contact/Dive OpenAPI 映射：没有 hive CLI 子命令的浏览器/桌面客户端操作应标为明确的非 CLI 例外，不保留无法执行的 command 名称。

## 4. CI 与全量验收

- [x] 4.1 CI 在 GitHub-hosted runner 启动 PostgreSQL 并运行服务端全量 Go 测试。
- [x] 4.2 CI 运行 Web 全量测试与类型检查，保持 CLI/OpenAPI 与交叉构建检查。
- [x] 4.3 调整 migration 编号至 `0029`–`0032`，在全新数据库验证所有迁移按序可重放且 idempotent。
- [x] 4.4 全量 Go、Web、类型检查、OpenAPI、CLI parity、OpenSpec strict、actionlint、race/diff 验证。
