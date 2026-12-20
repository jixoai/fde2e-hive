## Why

PR #12 复核补丁落地后，审查发现两个仍会影响安全边界与任务可用性的运行时缺陷：

1. transfer 最终提交前的授权复核与提交事务分离，存在撤销与提交之间的 TOCTOU 竞态。
2. 授权查询的临时数据库错误被当成身份撤销，listen loop 因此会把提供端活动任务标记失败并触发终态 callback。

## What Changes

- 将 transfer 最终提交的双方身份、scope、账号状态与设备凭据复核放进同一个数据库事务，并借助行锁与撤销操作串行化。
- 区分“确定身份无效”和“依赖暂时不可用”：只有前者触发立即失败任务；后者断开/停止当前路径，由租约与恢复机制接管，不误标任务失败。
- 保留周期授权检查作为提前停止手段，但最终提交以事务内复核结果为准。
- 新增事务竞态与临时数据库错误回归测试。

## Capabilities

### Modified Capabilities

- `private-device-services`：明确 transfer 提交授权原子性与临时依赖错误不得误判为凭据撤销。

## Impact

仅影响 `server/internal/httpapi/services_transport.go`、授权回归测试和对应 OpenSpec 记录；对外 API 不变。
