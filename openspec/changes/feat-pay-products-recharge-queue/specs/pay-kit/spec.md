# pay-kit Specification Delta

## MODIFIED Requirements

### Requirement: 金额槽位与渠道选择为纯函数

`amount` SHALL 以纯函数提供：整数分校验、有符号尾数槽位（`-0.10..+0.10` 元，即 `-10..+10` 分）
候选与冷却计算、以及固定/随机/加权渠道选择。函数 MUST 不访问数据库或系统时钟（时间与占用集合
由调用方传入），相同输入产生相同输出。

#### Scenario: 槽位耗尽与冷却

- **WHEN** 给定占用集合已满或处于冷却期
- **THEN** 返回无可用槽位/排除冷却中的槽位；输入不改写被调用的集合

#### Scenario: 有符号尾数优先负值（幸运红包）

- **WHEN** 以 `MaxOffset=10`（负值尾数上限 10）调用候选分配且集合为空
- **THEN** 选择 `Slot=-1`，`PayableCents = BaseCents - 1`；依次占用则 `-2..-10`，随后 `0`，随后 `+1..+10`；
  `PayableCents` 不低于 1（`BaseCents` 过小时跳过会让金额 ≤0 的负偏移）

#### Scenario: 加权选择

- **WHEN** 权重为 0 或总权重为 0
- **THEN** 权重 0 的渠道不参与；总权重 0 返回参数错误

## ADDED Requirements

### Requirement: 事件载荷允许有符号尾数

`webhook.ParseEvent` SHALL 接受合法的事件载荷金额边界 `requested_amount_cents >= 1`、
`payable_amount_cents >= 1`、`received_amount_cents >= 0`，MUST NOT 要求 `payable >= requested`，
以便「幸运红包」负尾数订单的 `PAYMENT_CONFIRMED` 事件通过解析。

#### Scenario: 负尾数事件可解析

- **WHEN** 事件 `requested_amount_cents=1000`、`payable_amount_cents=999`、`received_amount_cents=999`
- **THEN** `ParseEvent` 成功；`requested=1` 或 `payable=0` 或 `received<0` 仍被拒绝为 `INVALID_EVENT`
