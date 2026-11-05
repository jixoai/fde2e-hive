# Design: stateless-agent-loop-mvp

## 1. 选型结论（为什么是 pi-durable）

pi-durable 的语义与无状态第一约束逐条同构（一手阅读 `vendor/pi/packages/durable/README.md`）：

| 约束 | pi-durable 机制 |
|---|---|
| 提交后才可见 | 「All changes go through one line of atomic commits, and nothing is shown before its commit is stored」 |
| 进程即外壳 | 「A Conversation handle holds no state」；Conversation/Entry/Task 全部落存储 |
| 任意时刻可杀 | 「If the process dies mid-turn, reopening the storage picks the work up where it stopped」；`harness.resume()` |
| 每步检查点 | Task＝durable state machine，「saves a checkpoint at every step」 |
| 宿主驱逐 | `onWake` 协议（Cloudflare DO/celld 的 alarm 直接对应：`harness.wake()` → active/at） |
| UI 无状态 | `watch()` 返回「value + ops」；`ConversationTranscript.merge()` 客户端合并/断线补洞 |
| 记忆可重建 | entries 不可变 + compaction 追加 `pi.compaction` 条目，旧条目仍在存储 |
| 无诊断依赖 | telemetry 可选，默认 NOOP |

**不用 pi-agent-core**：其 README 自述「Stateful agent」——消息数组与 loop 状态在进程内存，
与目标反向。durable 的 GenerationTask 是无状态版本。

**不用 pi-codemode/mcp/env**：MVP 不需要文件/沙箱/外部工具；工具用纯函数即可证明工具轮。
（env 仅在后续需要文件工具时再加。）

## 2. 架构

```
┌──────────── 浏览器（静态部署，状态在客户端内存）────────────┐
│  index.html + app.js（无框架，无构建）                       │
│  · SSE 订阅 /api/events，按 entry id 合并（保序、去重、gap）   │
│  · 输入框 → POST /api/input                                 │
│  · 重连：GET /api/state 取快照 → 再开 SSE                    │
└───────────────────────┬─────────────────────────────────────┘
                        │ HTTP/SSE（服务端只发值，不留 UI 状态）
┌───────────────────────┴─────────────────────────────────────┐
│ Node 服务（无状态外壳）                                      │
│  Harness(pi-durable) + SQLite 存储（唯一真值）               │
│  · GenerationTask（模型轮/工具轮/重试/压缩）                  │
│  · Extensions: clock（纯函数）· slow_task（replay safe, 睡 6s）│
│  · watch → SSE（初始 value + 每 commit 的 value）             │
│  · 启动时 resume()：接手上次进程留下的任务                     │
└─────────────────────────────────────────────────────────────┘
```

## 3. 端点契约

- `GET /api/health` → `{ok, pid, bootId}`
- `GET /api/state` → `{conversationId, bootId, pid, storage, model, view}`（view＝watch 的当前值）
- `GET /api/events` → SSE：首帧 `{type:"value", value, ops:null}`；其后每次 commit
  `{type:"value", value, ops}`（MVP 可省略 ops 的语义处理）
- `POST /api/input` `{text, requestId}` → `{submissionId}`（requestId 缺省由服务端生成；
  相同 requestId 必须返回同一 submission）
- `GET /` `/app.js` `/style.css` → 静态字节（no-store）

## 4. 无状态验收（E2E 必测，已按对抗审查收紧）

> 总则：**每条都要有"杀死在窗口内"的正证据**，否则该轮作废；每场景用全新 storage，
> 避免 `restartLimit`（默认 5）跨场景污染；终态必须断言 submission settled `done`，
> 且不存在 `runFailure=restart_limit/interrupted`。

| # | 场景 | 断言 |
|---|---|---|
| A | 模型流中 kill -9（provider 分块放慢） | **杀前**：`pi.live.generation` 在跑且 partial 已提交 ≥1s；**杀后重启**：submission settled `done`、`user` 条目恰 1、最终 assistant 恰 1（**排除 aborted 尝试条目**，partial 以 aborted entry 保留）、存在 retry/第 2 次尝试正证据（`pi.live.generation.retry` 或 task `restarts≥1`）；断言 aborted entry 与中断 attempt 的 usage 已落盘 |
| B | `slow_task` 执行中 kill -9 | **杀前**：`pi.live.tools` 有 running 且 **start-marker 已写**（工具一进 execute 就写 marker，证明杀在执行中）；**重启后**：工具调用恰 1、工具结果恰 1、**副作用计数恰 1**（count 在工具末尾写）；**另跑一次故意非幂等的对照**（写开头计数），断言能检出 2——证明测试有牙齿；断言终态 `done` |
| C | 客户端断线重连（必须强制窗口滑出） | 断线期间灌 **≥120 条**（> watch 窗口上限 100）；重连后客户端出现 **gap 标记**；补洞后条目总数恰等；同一 entry 不重复 |
| D | 同 requestId 重投（**跨进程**） | kill 后重启，再投同一 requestId → 同一 submissionId；user 条目总数不变；同 requestId 不同内容仍返回旧 submission（语义登记） |
| E | 进程零状态 | 重启前后 pid/bootId 不同；conversationId（持久 UUIDv7）不变；entries 全部来自 SQLite |
| F | WebUI 服务端零状态 | **kill -9 → 重启** → `GET /api/state` 返回完整 view（bootId 变、conversationId 不变）；刷新页面同样恢复；长会话超出窗口时只能显示窗口前 50 条（显式登记为"未证明完整历史"，不宣称） |

## 5. 实验边界（诚实声明，对抗审查补强）

- 只证明「单进程 + SQLite」：**不证明** celld/DO 多节点 fleet、`onWake` 驱逐恢复、
  网络分区、跨区域复制。
- **存储单主**：pi-durable 明言「One process owns a storage at a time; there is no
  cross-process locking」——双副本/并发 submit 未定义，不在本实验范围。
- **时钟**：sleep/backoff 存在 `now` 上，要求同一存储的所有进程同钟；跨机 skew 未测。
- **副作用恰一次是工具责任**：pi 明言 replay-safe「is not exactly-once execution…still
  needs its own idempotency」。B 用「marker＋counter＋非幂等对照」证明测试有效，
  不等于产品级 exactly-once（需工具级幂等键契约，留 T1）。
- **deferred commit 窗口**：`persistWithinMs` 默认 1s，杀在该窗口内会丢 ≤1s 的
  partial/tool output 与 attempt usage；A 已显式测温并断言 aborted entry/usage 落盘。
- **真实模型网络窗**（超时/截断/429）未覆盖（留 T1 影子脑）；本 MVP 用确定性 provider。
- **长会话**：watch 窗口 50–100 条；超出窗口的"完整历史"需 `ConversationTranscript`
  分页（loadEarlier/fillGap），本次只登记不宣称。
- WebUI 合并是 MVP 简化版（entry id 去重＋保序＋gap 标记）。

## 6. 结论去向

- 通过 → 无状态契约进 Hive 立项 change 的 T1；pi-durable 作为 Agent 技术底座的候选实现。
- 不通过 → 记录失败模式（哪个窗口丢/重），作为 celld 选型的反证。


## 7. 实验结果（2026-11-05，两次连续运行 7/7 PASS）

证据：`spike/stateless-loop/test/e2e-result.json`（运行产物，gitignored；截图与报告见
`.agents/reports/hive/2026-11-05-stateless-loop-e2e/`）。

| # | 结果 | 关键数字 |
|---|---|---|
| A 模型流中 kill -9 | PASS | submission `done`；user 恰 1；最终 assistant 恰 1（排除 aborted）；aborted 尝试 1 条且 usage 落盘；中断证据＝attempt 2 + 退避重试 |
| B 工具执行中 kill -9 | PASS | tool 调用/结果各 1；start marker 2 行（证明杀在执行中）；side-effect 计数 1 行；tool task restarts≥1 |
| B2 非幂等对照 | PASS | 开头计数的对照工具在重跑后计数 2 行——证明「恰 1」断言有牙齿 |
| C 客户端断线重连 | PASS | 断线期间灌 125 条（总 130）强制窗口滑出；gap 标记出现；补洞后 130/130、无重复、保序 |
| D requestId 幂等（跨进程） | PASS | 同 requestId 跨重启返回同一 submissionId；换文本仍返回旧 submission；user 条目不变 |
| E 进程零状态 | PASS | pid/bootId 变；conversationId 不变；条目完整 |
| F kill 后长会话恢复 | PASS | 130 条仍在存储；view 窗口 50..100 且有 `before`；`/api/state` 可重建 |

### 实施口径修正（实测）
- 确定性 provider 采用「`fauxProvider` + `GenerationTask.beforeRequest` 按 messages 重写响应队列」，
  不依赖进程内脚本；响应＝已提交 messages 的纯函数，重启后可复现。
- watch 窗口实测为 **50..100**（不是恒定 50）；`/api/state` 早期可能 `view: null`，客户端须重试；
  entry id 稀疏，gap 判定只能用 `view.before` 边界而不能用 id 相邻。
- `replay:"safe"` 工具在 kill 后从头重跑（`restarts≥1`）——「恰一次」只能由工具自身幂等 +
  有牙齿的对照测试共同证明，这不是框架保证。
