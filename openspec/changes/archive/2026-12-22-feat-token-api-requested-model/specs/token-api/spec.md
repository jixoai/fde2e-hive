# token-api Specification (delta: feat-token-api-requested-model)

## MODIFIED Requirements

### Requirement: Magpie 用量查询

Hive SHALL 提供基于 API-KEY 的 Magpie 用量查询：`POST /api/token-api/magpie/usage`
（Hive 认证）、WebSocket `usage.query`（单次查询）以及 WebSocket `usage.subscribe`
（服务端驱动的推送订阅；`usage.unsubscribe` 取消，新订阅替换旧订阅）。服务端 MUST 用
`MAGPIE_WEB_KEY` 登录 Magpie Web，解析 API-KEY 对应 caller key，代理
`/api/usage/requests`；返回 JSON MUST 保持 Magpie 顶层结构一致，且 `callerKeys` /
`by.callerKey` / `series[*].by.callerKey` 只包含该 API-KEY 自身，不泄露其它 key 的用量。
周期值 MUST 规范化为 Magpie 原生 id：`24h` 映射为 `last:24h`（Magpie 对未识别的周期会
静默回退 30d），并支持 `today/last:24h/7d/30d/all`。`usage.subscribe` 首帧立即返回
结果（无 push 标志），随后按间隔（默认 5s）与配置推送时推送 `push=true` 的
`usage.result`，直至会话关闭或取消订阅。

REST 与 WebSocket 用量响应 MUST 在返回前完成「实际 served 模型 → 请求模型」结构转换：
响应中的模型标识与显示名 MUST 只反映请求模型（`req`，空则退 `req_name`），MUST NOT
暴露实际 served / wire / routed / swapped 模型 ID 或显示名。

- `rows`：每行 `model` MUST 置为请求模型 id，`model_name` MUST 置为请求显示名
  （优先非空 `req_name`，否则请求 id）；`served` / `wire` / `routed` / `swapped`
  等实际/替换模型字段 MUST 被删除；`req` 与 `req_name` 均为空的行 MUST 删除
  `model` / `model_name`，MUST NOT 回退为实际模型；时间、耗时/速度、tokens、
  cache、cost、provider、agent、状态等业务字段保留。
- 服务端 MUST 先扫描全部 `rows` 建立实际模型（每行 `served` 与 `model`，支持精确与
  小写归一匹配）到请求模型的映射，并为同一请求模型维护显示名 label（优先非空
  `req_name`，否则请求模型 id）；同一实际模型映射到多个请求模型时 MUST 以确定性
  规则裁决（优先直接请求 `req` 非空、其次出现次数多、再按首次出现顺序），不得报错。
- `by.model` / `by.modelAt` / `series[*].by.model` / `series[*].by.modelAt`：模型
  条目或 map 键 MUST 映射为请求模型 id、名称 MUST 映射为请求显示名 label；
  `modelAt` 形如 `provider/served-model` MUST 保留 provider 前缀并输出
  `provider/requested-model`，显示名保留 ` · providerName` 后缀（providerName 可取
  自 `by.provider` 条目 id→name）。映射后同一 id/key 的条目 MUST 合并：数值聚合字段
  （calls/errors/retried/canceled/input/output/cache_read/cache_write/reasoning/
  cost/unpriced/timed/ttft_ms/decode_ms/decode_out/decode_n/up_*/down_bytes 等）与
  嵌套 `rates` 计数求和；若条目含 `tps`，MUST 按合并后的 `decode_out` / `decode_ms`
  重算；按原顺序输出到首次出现位置。
- `speeds`：条目 `model` / `name` MUST 映射为请求模型 id 与请求显示名；同一请求模型
  MUST 合并：`requests` / `tps_n` 求和，`tps` 按 `tps_n`（无则 `requests`）加权
  平均，`ttft_ms` / `ms` 按 `requests` 加权平均（无 `requests` 时按等权处理）。
- `provider_speeds`：按 provider + 请求模型合并，`model` / `name` 为请求模型 id 与
  显示名，`requests` / `tries` / `failed` / `swapped` 求和，`tps` 按 `tps_n` 加权
  平均，`ttft_ms` / `ms` 按 `requests` 加权平均，保留 provider / provider_name /
  icon；`asked` 若存在 MUST 映射为请求模型或删除，MUST NOT 暴露实际模型。
- 未映射条目：`calls` / 总量为零的条目 MUST 丢弃；有数据但无法映射的条目 MUST 合并
  到稳定脱敏桶 `id="__unknown__"`、`name="未知模型"`（`modelAt` 使用
  `provider/__unknown__` 与 `未知模型 · providerName`），MUST NOT 输出真实模型
  id/name。
- 其它顶层字段（period/offset/total/callerKeys/by.provider/by.agent/by.callerKey/
  totals/cache 等）与 `scopeUsageResponse` 的 callerKey 隔离语义保持不变；
  `POST /api/token-api/magpie/me` 的代理契约不因本需求改变。

#### Scenario: 未配置 Magpie
- GIVEN 服务端未配置 `MAGPIE_WEB_KEY`
- WHEN 调用用量查询
- THEN 返回 503 `E_APP_NOT_CONFIGURED`。

#### Scenario: 按 API-KEY 查询
- GIVEN `MAGPIE_WEB_KEY` 已配置且 API-KEY 匹配某 caller key
- WHEN 调用用量查询（指定 period=24h 等筛选）
- THEN 返回包含 `rows/total/callerKeys/by/series` 的 Magpie 结构；rows 仅含该 key，
  callerKeys/by.callerKey/series[*].by.callerKey 仅含该 key，其它 key 不出现在响应中；
  请求 Magpie 时 period 被映射为 `last:24h` 并原样返回 `period: "last:24h"`；
  响应中模型字段只展示请求模型，不含 served/wire 等实际模型 ID 或显示名。

#### Scenario: 模型字段转换为请求模型
- GIVEN Magpie 返回 rows 含 `req=deepseek-v4.1-flash`、`served=deepseek-v4.1-flash-eco-1214`、
  `model_name=DeepSeek-V4.1-Flash (SG)`，by.model/by.modelAt/series/speeds/provider_speeds
  含实际模型 ID 与显示名
- WHEN 客户端通过 REST 或 WebSocket 调用用量查询
- THEN rows.model 为请求模型 id、model_name 为请求显示名且无 served/wire 字段；
  by.model/by.modelAt/series/speeds/provider_speeds 只含请求模型并按新键合并数值；
  `__unknown__` 脱敏桶承接有数据但未映射的条目，零调用未映射条目被丢弃。

#### Scenario: 缺请求模型的行不泄露实际模型
- GIVEN 某行 `req` 与 `req_name` 均为空，但 `served` / `model` 为实际模型
- WHEN 用量响应返回
- THEN 该行删除 `model` / `model_name`，响应中不出现该实际模型 ID 或名称。

#### Scenario: WebSocket 订阅推送
- GIVEN 设备已连接并发送 `usage.subscribe`（含 id 与 period/offset/limit 参数）
- WHEN 首帧查询完成
- THEN 立即返回同 id 的 `usage.result`（不带 `push`）；随后服务端按间隔或配置变更推送
  `push=true`、同 id 的 `usage.result`；发送 `usage.unsubscribe` 后不再推送。

#### Scenario: 未知 API-KEY
- GIVEN 提供的 API-KEY 不在 Magpie caller keys 中
- WHEN 调用用量查询
- THEN 返回 404 可读错误，不泄露任何用量数据。
