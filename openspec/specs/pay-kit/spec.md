# pay-kit Specification

## Purpose
定义公开原子套件 jixoai/pay-kit：无状态签名/webhook/易支付/金额槽位/收款码/渠道契约/账本原语与冻结向量，不含业务聚合与 HTTP/DB/页面。

## Requirements

### Requirement: 原子套件不聚合业务

`jixoai/pay-kit`（module `github.com/jixoai/pay-kit`，public）SHALL 只提供无状态原子包：签名、
webhook、易支付协议、金额槽位、收款码、渠道契约、账本原语与测试向量。kit MUST NOT 包含 HTTP
服务入口、数据库访问/schema、页面、应用/渠道/归属实体或业务策略。

#### Scenario: 包边界由门禁守住

- **WHEN** 运行 kit 的边界门禁测试（AST/依赖扫描）
- **THEN** 任一包出现 `http.ListenAndServe`/`http.Server`、`database/sql` 或 `.sql` 迁移文件时测试失败；
  `go list ./...` 不含服务入口包

#### Scenario: 公开仓库文档干净

- **WHEN** 检查 pay-kit 仓库 README/AGENTS/docs/注释
- **THEN** 不出现任何内部项目名或业务裁决信息；具备 CONTRIBUTING、CODE_OF_CONDUCT、SECURITY、
  CHANGELOG 与 CI/CD 工作流（测试矩阵、CodeQL、依赖更新、tag 发布）

### Requirement: 原生签名与通知验签

`sign` SHALL 实现 `PERPAY-HMAC-SHA256` v1 请求签名（方法、规范化目标、秒时间戳、nonce、body
SHA-256、clientId 八行原文、常量时间比较）；`webhook` SHALL 实现 `perpay:webhook:v1` 七行通知签名
与 ACK 契约。实现 MUST 通过冻结向量：PerPay 文档的 api 与 webhook 向量逐字节一致。

#### Scenario: 向量逐字节一致

- **WHEN** 用向量中的 secret/method/target/body/时间戳/nonce 调用 kit 签名函数
- **THEN** 输出与向量 signature 完全一致；篡改任一段或 body 则验签失败

#### Scenario: 时间与重放拒绝

- **WHEN** 时间戳超出允许窗口或 nonce 格式非法
- **THEN** 验签返回明确错误类型（不含秘密值）

### Requirement: 易支付 V1/V2 协议

`epay` SHALL 支持易支付 V1（MD5）与 V2（RSA-SHA256）的参数解析、签名、验签与回调字段白名单；
金额 MUST 在「元字符串两位小数」与「整数分」间无损转换；重复参数名、数组参数、非 UTF-8 与未知字段
MUST 被拒绝；V2 MUST 校验时间戳窗口（±300 秒）；重放状态由装配层保存。

#### Scenario: V1 与 V2 签名

- **WHEN** 用同一组下单参数分别按 V1/V2 规则签名
- **THEN** 输出符合各自协议；篡改金额或订单号后验签失败；V2 超窗被拒绝（重放由装配层测试覆盖）

#### Scenario: 金额无损转换

- **WHEN** 输入合法「元两位小数」字符串
- **THEN** 转整数分后可精确还原；非法格式、负数、超过两位小数或溢出被拒绝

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

### Requirement: 收款码校验与渲染

`qr` SHALL 校验收款码 payload（可信 scheme 白名单、长度与字符约束）并输出确定性 SVG；
SVG MUST 转义文本/属性，MUST NOT 引入外部资源或网络请求，相同输入产生相同字节输出。

#### Scenario: 非法 payload 拒绝

- **WHEN** payload 为空白、含控制字符或非白名单 scheme
- **THEN** 校验返回错误；渲染函数不输出 SVG

### Requirement: 渠道适配器契约

`channel` SHALL 定义统一渠道契约（创建/查询/关闭支付、回调验签、能力矩阵、配置字段）与注册表
（code 规则 `^[a-z][a-z0-9_-]{1,63}$`，空能力与重复注册拒绝），并以接口类型区分两类渠道：
`StaticQRReconciler`（静态码查账匹配）与 `MerchantTradeGateway`（动态下单 + 异步通知）。契约 MUST NOT
绑定具体 HTTP 路径或存储实现。

#### Scenario: 两类渠道并列

- **WHEN** 装配层为静态码渠道与动态商户渠道分别实现契约
- **THEN** 上层应用协议不感知差异；能力矩阵如实声明 create/query/close/refund/notify 支持度

### Requirement: 复式记账原语

`ledger` SHALL 提供整数分记账原语：借贷平衡校验（每张凭证借贷差额为 0）、幂等键约束与金额格式化；
不平衡、零值或溢出的凭证 MUST 被拒绝。

#### Scenario: 借贷平衡

- **WHEN** 提交借贷合计不相等的凭证
- **THEN** 返回不平衡错误且不产生已平衡记录

### Requirement: 向量与一致性测试可复用

`testkit` SHALL 提供共享冻结向量加载与协议一致性测试辅助；Hive 装配层测试 MUST 以
`testkit.Vectors()` 读取锁定 kit 版本的向量并对拍，向量不一致时测试失败而非静默通过。

#### Scenario: 上游向量升级

- **WHEN** kit 升级向量或行为
- **THEN** Hive 协议一致性测试随之运行；向量不一致时测试失败而非静默通过

### Requirement: 事件载荷允许有符号尾数

`webhook.ParseEvent` SHALL 接受合法的事件载荷金额边界 `requested_amount_cents >= 1`、
`payable_amount_cents >= 1`、`received_amount_cents >= 0`，MUST NOT 要求 `payable >= requested`，
以便「幸运红包」负尾数订单的 `PAYMENT_CONFIRMED` 事件通过解析。

#### Scenario: 负尾数事件可解析

- **WHEN** 事件 `requested_amount_cents=1000`、`payable_amount_cents=999`、`received_amount_cents=999`
- **THEN** `ParseEvent` 成功；`requested=1` 或 `payable=0` 或 `received<0` 仍被拒绝为 `INVALID_EVENT`
