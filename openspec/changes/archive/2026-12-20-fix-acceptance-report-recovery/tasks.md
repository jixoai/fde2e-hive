## 1. CLI 受理失败恢复

- [x] 1.1 新增 `errServiceAcceptancePending` 与 `reportServiceJobAccepted`，覆盖首次执行与恢复路径的 `accepted` 上报。
- [x] 1.2 `serviceJobReconciler.Schedule` 按失败原因选择 `input_ready` / `resume_running`。
- [x] 1.3 新增真实 `servePrivateServices` 事件循环回归测试：无输入与有输入（复用本地文件、不重新上传）首次 `accepted` 503 后重试并只执行一次；首次 `succeeded` 503 重试不重跑。

## 2. Server 受理幂等

- [x] 2.1 `accepted` 对同一租约、同一输入的 `running` 任务幂等返回成功，不重复增加 `attempts`、审计或状态通知。
- [x] 2.2 新增幂等受理与旧租约拒绝测试。

## 3. 验收

- [x] 3.1 运行 CLI/Server 受影响包测试、fresh PostgreSQL `-race` 测试、go vet、gofmt 与 OpenSpec strict validation。
- [x] 3.2 记录验证结果并归档 change。
