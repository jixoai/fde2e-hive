# Spike: Stateless AgentLoop MVP

> **实验目的**：证明「员工大脑可以完全无状态」——进程可被任意时刻杀掉，重启后会话继续、
> 不丢不重；WebUI 静态部署、状态在客户端内存里，服务进程只做 loop。
> 本目录是 **spike**，不是产品代码；结论回写 `openspec/changes/stateless-agent-loop-mvp/`。

## 包选型（最小集）

| 包 | 用途 | 用不用 |
|---|---|---|
| `@earendil-works/pi-durable` | 无状态 harness：commit-before-show、任务检查点、崩溃恢复、watch | **用** |
| `@earendil-works/pi-ai` | 模型访问；`fauxProvider` 供确定性 E2E | **用** |
| `@earendil-works/pi-schema` | 工具参数 JSON Schema（durable 依赖） | **用** |
| `@earendil-works/chord` | durable 底层（Context / Delta / Watch） | 传递依赖 |
| `@earendil-works/pi-telemetry` | 遥测契约 | **不接线**（仅传递依赖，NOOP） |
| `@earendil-works/pi-agent-core` | **有状态** loop（消息数组在内存） | **不用**——与无状态目标反向 |
| `pi-tui` / `pi-coding-agent` / `evals` / `pi-mcp` / `pi-codemode` / `pi-images` | CLI/工具生态 | 不用（MVP 范围外） |

pi 包未发布到 npm，从 `vendor/pi`（浅克隆，gitignored）以 npm workspace 源直连，
用 `node --conditions=source --experimental-strip-types` 直接跑 TS 源，无构建步骤。

## 无状态契约（验收）

1. **模型流中 kill -9** → 重启 → 运行继续、答案最终落盘；会话里恰一条用户消息、恰一条最终回答；被杀的尝试有记录。
2. **工具执行中 kill -9** → 重启 → 工具重跑完成；恰一次工具调用、恰一条工具结果；外部副作用只发生一次（工具用文件计数器证明）。
3. **客户端断线重连** → 会话无重复、无丢失（窗口外显示 gap 标记）。
4. **同一 requestId 重投** → 返回同一 submission，不产生重复消息。
5. **进程零状态**：重启前后 pid/bootId 不同；唯一真值是 SQLite。
6. **WebUI 状态在客户端**：服务端只发静态字节与 watch 值，不持有 UI 状态。

## 运行

```bash
npm install          # 安装 vendor/pi workspace（较重，含 provider SDK）
npm start            # http://127.0.0.1:13730
npm run e2e          # 崩溃恢复断言（会自己起停服务）
```
