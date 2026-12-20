# 验收记录

## 通过

- `gofmt -l` 与 `go vet ./...` 通过。
- 新建 fresh PostgreSQL 18.7 测试库（`hive_test_authz`）后执行 `go test -race ./... -count=1`；除下方已知基线失败外全部包通过（`internal/httpapi` 全包通过）。
- 新增/调整回归测试：
  - `TestServiceAuthValidDistinguishesInvalidIdentityFromDependencyErrors`：取消上下文的数据库操作错误不被归类为身份无效；过期 session 返回 `errServiceAuthorizationInvalid`；`renewServiceLeases` 对操作错误与确定无效返回不同分类。
  - `TestPrivateServiceTransferRejectsSessionRevokedBeforeCommit`：撤销事务持有未提交 session DELETE 锁时，transfer 提交事务阻塞且不写入 `completed_at`；撤销提交后 commit 观察到身份无效并拒绝，transfer 转为 `unavailable`。
- 全量 `internal/httpapi` race 测试通过（含既有 transfer/P2P 回退、重复 ready、回调 lease、custody 轮换测试）。
- `openspec validate --strict fix-service-authz-race-and-transient-errors` 通过。

## 已知无关失败

- `internal/httpapi/TestOIDCPromptLoginAndMaxAge/max_age=0_forces_reauthentication` 仍在未修改 `HEAD` 基线复现（与本 change 无关）。

## 实现要点与边界

- 最终提交授权在 `completeServiceTransfer` 同一事务内完成：先 `FOR SHARE` 锁两端 session/PAT 与账号并复核，再按设备 ID 排序锁设备行并复核当前/previous 凭据及有效期，最后才更新 `completed_at`。
- 周期复核与 provider 续租共享“身份无效/依赖错误”分类；只有确定身份无效才失败任务，依赖错误断开/停止当前路径并保留恢复空间。
- 竞态测试以 session logout 为确定性撤销事务；PAT revoke、account ban、设备 credential overlap 由同一事务内授权函数与既有身份测试覆盖。
