# tasks: feat-token-api-requested-model

- [x] 1.1 新增 `server/internal/magpie/usage_requested_model.go`：基于 rows 的
  served/model → req/req_name 映射索引（精确 + 小写归一、确定性冲突裁决、
  请求显示名 label）
- [x] 1.2 转换 `rows`：`model` / `model_name` 改为请求模型，删除
  `served` / `wire` / `routed` / `swapped` 等实际模型字段；缺 req 行删除
  model 字段；保留时间/耗时/tokens/cache/cost/provider/agent/状态等字段
- [x] 1.3 转换并合并 `by.model` / `by.modelAt`（数值字段与 rates 递归求和、
  tps 按合并后 decode_out/decode_ms 重算；modelAt 保留 provider 前缀与显示名）
- [x] 1.4 转换并合并 `series[*].by.model` / `series[*].by.modelAt`（保持其它
  split 与 series 字段不变）
- [x] 1.5 转换并合并 `speeds` / `provider_speeds`（计数器求和、tps 按 tps_n
  加权平均、ttft_ms/ms 按 requests 加权平均、asked 映射或删除）
- [x] 1.6 未映射条目处理：零调用丢弃，有数据归稳定脱敏桶 `__unknown__` /
  `未知模型`，不输出真实 id/name
- [x] 1.7 `Usage()` 在 `scopeUsageResponse` 后调用 `transformUsageModels`，
  REST 与 WS 共用同一转换；`scopeUsageResponse` 与 `/v1/magpie/me` 不动
- [x] 2.1 更新 `server/internal/magpie/client_test.go` 夹具与断言
  （多模型映射、大小写/拼写差异、req_name、缺 req、合并数值、未知桶）
- [x] 2.2 更新 `server/internal/httpapi/tokenapi_test.go` 夹具与 WS/REST
  用量断言，校验只返回请求模型且无实际模型字段
- [x] 3.1 `cd server && go test ./internal/magpie -count=1`
- [x] 3.2 `cd server && go test ./internal/httpapi -run 'TestTokenAPI' -count=1`
- [x] 3.3 `cd server && go test ./internal/spec -count=1`
- [x] 3.4 `cd server && go vet ./internal/magpie`
- [x] 3.5 `openspec validate feat-token-api-requested-model --strict`
- [x] 4.1 显式路径提交到当前分支（不 push），保留 change 目录未归档
