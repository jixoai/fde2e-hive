# Tasks: stateless-agent-loop-mvp

- [x] 啃透 pi packages（durable 全文 / ai providers+faux+browser / chord / schema / env；其余定位）
- [x] 包选型最小集定稿（durable＋ai＋schema＋chord；排除 agent-core/tui/coding-agent/evals/mcp/codemode/images/telemetry 接线）
- [x] 仓内立 change（proposal + design）
- [x] spike 脚手架：workspace + vendor/pi 浅克隆 + README/.gitignore
- [x] 服务端实现（harness/open/model/tools/SSE/静态）
- [x] 静态 WebUI（客户端 transcript 合并、重连、gap）
- [x] E2E 脚本（7 场景断言：A/B/B2/C/D/E/F，两次连续 7/7 绿）
- [x] 本地跑绿 + 浏览器实机走查（截图：流式/断开/重连/最终）
- [x] HTML 报告（index.html + 截图）挂 `local-gaubee-hive-loop.fde2e.com`（生成中）
      - 2026-11-14 收尾核实：报告产物已产出并归档主仓
        `.agents/reports/hive/2026-11-05-stateless-loop-e2e/index.html`（与 `-memory` 同批截图）；
        公网 local 域名按「预交付内容」纪律属临时曝光，随风口回收，不再作为交付依赖
- [x] 结论回写（design.md §7；无状态契约进 Hive T1 立项建议）
