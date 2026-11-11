# Tasks: hive-app-integrations

## R. 调查与设计

- [ ] R1 Bugsink/Skills 接口与认证调查（`.agents/reports/hive/app-integration-research/REPORT.md`）
- [ ] R2 回填 `design.md`：认证方案、v1 页面范围、Agent 能力移除边界、多部署配置
- [ ] R3 OpenDesign 设计稿评审通过（导航 IA + Bugsink + Skills；含五态与 390）
      - 交付：可浏览原型 + IA 说明 + 旧→新映射；评审人：Owner

## N. 导航重排

- [ ] N1 `nav-items.ts` 重排为 总览/接入/应用/账户/管理；旧路径 308；面包屑/命令面板同步
- [ ] N2 权限：管理组 admin-only；应用入口按能力可见；子账号隐藏子账号入口
- [ ] N3 回归：现有 9 页导航可达性 + 移动 Sheet

## B. Bugsink 集成

- [ ] B1 服务端配置（URL/token，最小 capability）+ 连通性探针
- [ ] B2 BFF：项目列表/issue 列表/issue 详情/事件/堆栈/release（只读）+ issue 处置/评论（写）
- [ ] B3 权限与审计：`bugtracker:read|triage`，写操作进审计
- [ ] B4 Web：总览/issue 列表/issue 详情/接入指引（DSN）+ 五态
- [ ] B5 降级：超时/不可达/无权限三态；不影响 Hive 其它页面

## S. Skills 集成

- [ ] S1 服务端配置（公开 API base + admin 凭据）+ 探针
- [ ] S2 BFF：目录/详情/版本/统计（读）+ 上架/同步/下架（治理写）
- [ ] S3 移除 Agent 入口：Hive 内无对话/任务/MCP；调查确认是否需保留 API 兼容
- [ ] S4 Web：目录/详情/治理 + 五态

## V. 验证

- [ ] V1 Go 契约测试：BFF 权限、超时、错误映射、凭据不泄露
- [ ] V2 浏览器 E2E：导航重排全页可达；Bugsink 排查一个真实 issue；Skills 浏览/治理一次
- [ ] V3 before/after 截图审计 UNCOVERED=0；暗/亮、1440/1024/390
- [ ] V4 HTML 报告 + 公网链接；归档本 change
