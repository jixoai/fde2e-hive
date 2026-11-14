# Proposal: stateless-agent-loop-mvp（无状态 AgentLoop 实验）

## Why

Owner 裁定「无状态是第一设计约束」（2026-11-05）：员工大脑的进程必须可被任意时刻杀掉、
重启后行为不变，状态全部外置。pi / dsh / cordis 等 harness 的 loop 写法「大家差不多」，
真正的分野是**每个实现内置了多少进程内状态**。本 change 用最小包集做一个**能完整工作**的
AgentLoop（含工具轮、流式、崩溃恢复），以实证检验无状态契约，并为 Hive 立项提供技术底稿。

## What Changes

- 新增 `spike/stateless-loop/`：Node 服务 + 静态 WebUI + E2E 断言脚本。
- **包选型（最小集）**：`pi-durable`（无状态 harness）＋ `pi-ai`（模型/`fauxProvider`）＋
  `pi-schema`（工具 schema）＋ `chord`（传递依赖）。**不接线 telemetry**；明确不用
  `pi-agent-core`（有状态 loop）、`tui`/`coding-agent`/`evals`/`mcp`/`codemode`/`images`。
- 无状态验收六条（见 design.md §4）：模型流中杀、工具执行中杀、客户端重连、requestId 幂等、
  进程零状态、WebUI 状态在客户端。
- 结论回写：实验报告（HTML，公网 local 域名）＋ Hive 立项建议。

## Impact

- 无产品代码变更；`fde2e-hive` 仓首次落地代码（spike 目录，明确非生产）。
- 产出：可复跑的 E2E 脚本 + 图文报告 + 无状态契约清单，供 Hive T1（影子脑）直接复用。
