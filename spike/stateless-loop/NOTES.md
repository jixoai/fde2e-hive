# NOTES — stateless AgentLoop spike 的实验记录

> 目的：记录实现细节、pi-durable / pi-ai 契约实测与「证明了什么 / 没证明什么」。
> 结论回写 `openspec/changes/stateless-agent-loop-mvp/`（design.md §4/§5 为准）。

## 1. 运行方式与工具链

```bash
npm install          # 从 vendor/pi 的 npm workspaces 装依赖（pi 包未发包）
npm start            # http://127.0.0.1:13730（默认 data/session.sqlite，无调试口）
npm run e2e          # 自带起停服务进程的崩溃恢复断言（7 个场景）
```

- `node --experimental-strip-types --conditions=source` 直接跑 TS 源，零构建。
- **只有 durable / chord / schema / telemetry 的 `package.json` 带 `"source"` export 条件**；
  `@earendil-works/pi-ai` 没有，必须走已构建的 `vendor/pi/packages/ai/dist/`（本次由协调者预编译，
  dist 已 gitignore，不入库）。浅克隆缺内置 provider 的 model-data，所以本 spike 不走
  openai/anthropic 内置路由。
- npm workspace symlink（node_modules/@earendil-works/* → vendor/pi/packages/*）经 realpath 解析，
  不在真实 node_modules 路径下，所以 Node 的 type stripping 对 pi 的 TS 源生效（否则会拒绝 strip）。

## 2. 确定性 provider：实测选择与契约

**采用了协调者给的省事路径**：`fauxProvider({ tokensPerSecond: 4, tokenSize: {min:1,max:1} })`
＋ `hook(GenerationTask, { beforeRequest })`——hook 每次请求（含崩溃恢复后的重试）都跑，
按**本次要发的 messages** 重写 faux 队列（`faux.setResponses([...])`，替换剩余队列）：

- 最后一条 user 之后有 `slow_task` 的 toolResult → 文本终答；有 `reckless_task` → 另一种终答；
- 否则按 user 文本分派：含 `crash-stream` → 长文本（10 段 × 30 字 ≈ 370 字）；
  含 `quick` → 即时短答；含 `reckless` → 调 `reckless_task`；其余 → 调 `slow_task({seconds:6})`。
- **不含任何进程内计数器**：重启后同一 messages 推导出同一响应，重试也一致。

这是「hook 重写队列」而非原计划的 `createProvider` 自写 `ProviderStreams`。理由：faux 的流式
事件机（start/text_delta/toolcall_delta/toolcall_start…/done）正是 durable 消费的契约，自写
stream 只会复制它。effective 行为上，provider 仍是无状态的（响应 = 已提交 messages 的纯函数）。

**`createProvider()` 契约（供退路参考，本次未采用）**：

```ts
createProvider({ id, auth, models, api: { stream, streamSimple, fetchDeferred?, cancelDeferred? } })
```

- `api` 是 `ProviderStreams`：`stream(model, context, options)` 返回
  `AssistantMessageEventStream`（`createAssistantMessageEventStream()`），事件序
  `start → (text|thinking|toolcall)_start/_delta/_end × N → done{reason,message}`，
  再 `stream.end(message)`；`toolcall_delta` 的 partial.arguments 由
  `ToolCallArgumentsStream` 增量解析（faux.ts 是可直接照抄的范本）。
- `auth` 可用 `{ apiKey: { name, resolve: async () => ({ auth: {} }) } }` 免密钥；
  `models` 至少一条（`api` 字段对应 `api` 实现 key）。
- durable 侧实际调用的是 `models.streamSimple(model, { messages }, options)`（generation.ts:742）。

faux 的节奏控制：`tokenSize {min:1,max:1}` ⇒ 每块 4 字符；每块延迟
`ceil(len/4)/tokensPerSecond*1000` ms ⇒ `tokensPerSecond: 4` ≈ 250 ms/块。

## 3. 与文档不符 / 文档未写明的实测点

1. **watch 窗口不是「稳定 50 条」**：初始取最新 50；一旦窗口将超过 `max`（默认 2×min=100），
   一次性 splice 回最新 50。因此任意时刻 `view.entries.length ∈ [50,100]`（实测 79、86），
   E2E 断言写 `50..100` 而不是 `==50`（文档只写了规则，没写「任意时刻区间」）。
2. **`/api/state` 早期可能还没有 view**：boot 后 watch 首值尚未投递时 `watch.value` 为
   undefined（server 现在输出 `view: null`）；客户端/测试必须容忍并重试。
3. **entry id 不连续**：一条会话里 entry id 是会话级全局分配，实测相邻条目 id 间隔 2~3（稀疏），
   所以「gap 检测」绝不能靠 id 相邻；本实现用「`view.before` 边界 id 是否已在手中」判定。
4. **崩溃恢复的重试语义与 README 一致（实测）**：模型流中 kill -9 → 重开时进行中的请求判为
   失败尝试（partial 转 **aborted entry**，该 attempt 的 usage 入账 PiUsage），符合
   `retry.baseDelayMs=2000 × 2^(attempt-1)` 退避后 `attempt=2` 重发；`pi.live.generation.retry`
   在退避窗口可见。这与「A model request the host died during is a failed attempt」完全对上。
5. **工具 replay 语义（实测）**：`replay:"safe"` 的工具在 execute 中被 kill -9 → 重开后
   该 tool task `restarts=1`（`/api/tasks` 可见），execute **从头重跑**——所以「恰一次」只能在
   工具内部自证（本实验：开始 marker 追加写＝杀点在执行中的证据；末尾计数写一次＝幂等自证；
   另设开头计数的非幂等对照工具，重启后计数=2，证明该检测方式**有牙齿**）。
6. **progress 提交节奏生效**：`partialIntervalMs=100` 时 partial 每 ~100ms 进 view；
   `persistWithinMs=1000` 决定 ≤1s 的丢失窗口——A 题杀点刻意等了 1.5s，再用
   「aborted entry + 其 usage 已落盘」证明窗口之外不丢。
7. **`restartLimit` 默认 5** 且按「同状态连续被切断」计数：跨场景累计会污染，E2E 每场景全新 DB。
8. **`harness.getTask(id)` / `harness.submission(id)` / `conversation.watch()` 等公开 API** 足以从
   外部构造观察口（本 spike 的 `/api/tasks`、`/api/submission` 即是），无需读私有状态。
9. **`root.entries({order:"descending"})` 的 `maxEntryId` 是「含上界」**，分页取 `id < before`
   需要自行过滤（server 的 `/api/entries` 已处理）。

## 4. 实验证明了什么 / 没证明什么

**证明（E2E 全绿，见 test/e2e-result.json）**：

- A 模型流中 kill -9：重启后 submission `done`、user 恰 1、最终回答（stopReason=stop）恰 1、
  aborted 尝试条目恰 1 且 usage 已落盘、无 runFailure；中断证据 = retry 退避 + attempt 2
  （模型层重试，**不是** task restart）。
- B/B2 工具执行中 kill -9：工具调用/结果恰 1、副作用计数恰 1（幂等工具）/ 恰 2（非幂等对照），
  tool task `restarts≥1`。
- C 客户端断线重连：断线期间灌 125 条（总 130 条）强制窗口滑出 → 重连出现 gap 标记 →
  补洞（`/api/entries` 分页）后条目总数与服务器全量恰等、无重复、保序。
- D 同 requestId 跨进程重投 → 同一 submissionId；换文本仍返回旧 submission；user 条目数不变。
- E/F 进程零状态：pid/bootId 变、conversationId（持久 UUIDv7）不变、短会话条目完整；
  长会话（130 条）重启后 view 窗口保持有界（50..100、带 `before`），全量 130 条仍可从
  `/api/entries` 读回（"完整历史显示"未证明，只登记窗口行为）。
- 浏览器走查（agent-browser，1280×800）：页面连接/发消息/流式 partial/工具卡 RUNNING→DONE/
  终答渲染均正常；kill -9 服务后页面 2s 内显示橙色断开横幅，重启后自动重连、bootId/pid 已换新、
  转写完好；130 条 debug 写入后重开页面 → 顶部出现「缺口（缺失条目 id ≤ 106）」→ 点击补洞后
  137 行、0 gap、首行回到第一条用户消息（截图管线在首张后报 os error 35，走查证据以
  accessibility snapshot 文本为准）。

**没证明（诚实边界，对齐 design.md §5）**：

- 「副作用恰一次」不是框架保证（pi 明说 replay-safe ≠ exactly-once，工具须自带幂等键契约）。
- 只覆盖单进程 + 单 SQLite（pi 明言 one process owns a storage；无跨进程锁）；未覆盖
  celld/DO 多节点、`onWake` 驱逐、网络分区、跨机时钟 skew。
- 真实模型的网络缺陷（超时/截断/429）、deferred 响应路径未覆盖（本 spike 用确定性 provider）。
- 客户端合并是 MVP：**只合并 value 帧、不应用 ops 增量**；补洞单页上限 500 条、不递归
  loadEarlier；无 localStorage（内存变量）；超窗口历史的完整分页只做到「一次补齐」，未证递归。
- SSE 心跳（15s）在 E2E 未等待验证；浏览器侧 EventSource 自动忽略注释帧。

## 5. E2E 设计说明与调试口

- 每场景**全新 DB + 独立端口**（13740+index），杀点必须有正证据（A：partial 提交 ≥1.5s 且仍在流中；
  B/B2：tool slot running 且 start marker/计数首行已在盘），终态一律断言 submission `done`
  ＋无 runFailure；kill 用 `process.kill(-pid, SIGKILL)` 收整个进程组，结束后回收+孤儿检查。
- `POST /api/debug/write` **仅当 `PI_SPIKE_DEBUG=1`** 暴露（E2E 与走查用），用 write 提交灌条目
  强制 watch 窗口滑出；`npm start` 默认不暴露。
- `test/e2e-result.json` 是运行产物（已 gitignore）；本次两组连续运行均 7/7 绿。
- **未提交**（按任务清单）：`scripts/setup-vendor.sh`（协调者预置的 vendor 克隆脚本）、
  `package-lock.json`（172K，随 npm install 再生，已 gitignore）；`data/` 整体 gitignore。
