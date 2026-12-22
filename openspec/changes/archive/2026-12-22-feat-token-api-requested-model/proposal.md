# Proposal: feat-token-api-requested-model

## Why

Magpie 用量响应同时携带请求模型（`req` / `req_name`）与实际提供服务的模型
（`served` / `model` / `model_name` 以及 `provider/served` 形式的 `modelAt`）。
客户端请求统计页展示 model 字段时会把实际模型 ID（如
`deepseek-v4.1-flash-eco-1214`）和实际模型显示名（如
`DeepSeek-V4.1-Flash (SG)`、`Hy4 flash (FREE)`）直接暴露给终端用户，
不符合 Owner 要求：「这里不要显示真实的模型 ID，只显示请求的模型。不但是前端
显示改动那么简单：后端接口在返回的时候就要对这个结构做一个转换」。

## What Changes

1. `server/internal/magpie` 在 `Usage()` 中 `scopeUsageResponse` 之后调用
   `transformUsageModels`，使 REST `POST /api/token-api/magpie/usage` 与 WS
   `usage.query` / `usage.subscribe` 共用同一转换：
   - 扫描 `rows` 建立实际模型（`served` + `model`，精确与大小写归一）→ 请求模型
     （`req`，空则退 `req_name`）映射；同一请求模型维护显示名 label（优先非空
     `req_name`，否则请求 id）。
   - `rows`：`model` 置为请求模型 id，`model_name` 置为请求显示名；删除
     `served` / `wire` / `routed` / `swapped` 等实际/替换模型字段；缺 `req` 与
     `req_name` 的行删除 `model` / `model_name`，绝不回退实际模型。时间、耗时、
     速度、tokens、cache、cost、provider、agent、状态等字段保留。
   - `by.model`、`by.modelAt`、`series[*].by.model`、`series[*].by.modelAt`：
     仅输出请求模型 id/显示名并按新 id 合并数值字段（`tps` 按合并后的
     `decode_out` / `decode_ms` 重算）；`modelAt` 保留 provider 前缀与
     `· ProviderName` 后缀。
   - `speeds`、`provider_speeds`：按请求模型（后者按 provider + 请求模型）合并，
     计数器求和，`tps` 按 `tps_n` 加权平均，`ttft_ms` / `ms` 按 `requests` 加权
     平均，`provider_speeds.asked` 映射为请求模型或删除。
   - 未映射条目零调用丢弃，有数据的归入稳定脱敏桶 `id="__unknown__"`、
     `name="未知模型"`（`modelAt` 保留 `provider/__unknown__` 脱敏形式），绝不回退
     输出真实 id/name。
   - `period` / `offset` / `total` / `callerKeys` / `by.provider` /
     `by.agent` / `by.callerKey` / `totals` / `cache` 等其它顶层字段与
     `scopeUsageResponse` 的 callerKey 隔离语义保持不变。
2. 更新 `server/internal/magpie/client_test.go` 与
   `server/internal/httpapi/tokenapi_test.go` 的 Magpie 用量夹具与断言，覆盖
   多实际模型→多请求模型映射、大小写/拼写差异、缺 `req` 行、各聚合段合并、
   未知/零调用脱敏以及 WS/REST 同构返回。
3. 更新 `openspec/specs/token-api/spec.md` 的「Magpie 用量查询」需求增量。

## Non-goals

- 不修改 `/api/token-api/magpie/me`（官方 `/v1/magpie/me` 代理）契约。
- 不改变前端展示组件；前端只需消费转换后的请求模型字段。
- 不保留旧方言兼容层（不存在兼容开关或双份字段输出）。

## Impact

- 规格：`openspec/specs/token-api/spec.md`（MODIFIED：Magpie 用量查询）。
- 后端：`server/internal/magpie/usage_requested_model.go`（新增）、
  `server/internal/magpie/client.go`、`server/internal/magpie/client_test.go`、
  `server/internal/httpapi/tokenapi_test.go`。
- 数据契约：用量响应各模型字段从实际 served 模型改为请求模型；`callerKey`
  隔离与其它顶层字段不变。
