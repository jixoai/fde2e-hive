# Tasks: hive-app-integrations

## R. 调查与设计

- [x] R1 接口/认证调查（app-integration-research）＋ Skills 产品能力报告（skills-product）
- [x] R1b Bugsink 自家实例产品能力拆解（bugsink-product：30 视图 / 94 能力 / 61 截图）
- [x] R2 回填 `design.md`：最小权限 token、BFF 超时/限流/熔断、Agent 四步移除、双 URL
- [ ] R3 产品能力报告两份（Bugsink 自家实例拆解 / Skills JTBD 与功能矩阵）+ 视觉契约；三者齐备后再跑
      OpenDesign（第一版仅保留 IA，视觉作废）→ Owner 评审
      - 交付：可浏览原型 + IA 说明 + 旧→新映射；评审人：Owner
      - 2026-11-11：v2 原型已生成并发布 `https://alpha-hive-design-v2.fde2e.com/`（index/light/ia 三件）；
        视觉验收进行中，待问题清单修订后交 Owner

## N. 导航重排

- [x] N1 导航重排已上线（hive main `9f6cad9`）：总览/接入/账户/管理；`/tokens`、`/audit` 归管理并加 admin 门；
      生产 bundle `index-iywssxC9.js`；before/after 14/14 断言 PASS
- [x] N2 管理组 admin-only；普通账号总览隐藏令牌/审计入口与引导（两步接入）；
      应用入口待 Bugsink/Skills 页面落地
- [x] N3 回归：现有 9 页导航可达性 + 移动 Sheet（生产 E2E 覆盖 12 页）

## B. Bugsink 集成

- [x] B1 服务端配置（BUGSINK_URL + 只读 token，env/Docker secret）+ 探针；不复用 full-access token
      - 已创建最小权限 service token（issues/events/projects/releases read + issues triage/comment），
        生产 env 注入并 recreate api；`/api/apps/bugsink/projects` 真实 200（2 项目）
- [x] B2 BFF 只读面（projects/issues/issue-history/events/stacktrace/friendly-id 解析）+ resolve/mute/unmute/comment + 批量；release/event-counts 未实现（上游无 UI 端点）
- [x] B3 权限与审计：`bugtracker:read|triage|manage`（0011 迁移），写操作同事务进审计（评论只记长度+hash）
- [x] B4 Web：项目列表 / issue 列表（tabs+批量）/ issue 详情（堆栈优先 + 事件/标签/历史）/ 接入向导 + 五态
      - sparkline/event-counts 因 BFF/上游无端点未画假图，登记 API gap
- [x] B5 降级：3s connect/10s header/读重试 1 次/写不重试/8MB 上限/拒绝重定向；401|403|429|5xx 映射三态，不影响 Hive 其它页面

## S. Skills 集成

- [x] S1 服务端配置（SKILLS_PUBLIC_URL/SKILLS_ADMIN_URL + hive-bff 钥匙 + admin 凭据）+ 探针
      - 公开面匿名探针 74 技能；admin 凭据注入后治理收件箱真实 200；
        2026-11-14 hive-bff 最小权限钥匙已用 Skills admin 自动签发（`peer-*`，channels=[web] →
        canBrowseFiles/canDownload，无 operate/agent 旗标），生产 `/api/apps/skills/skills/{name}/files`
        与 `/download` 实测 200（真实技能文件树 + 14.9KB tar.gz）
- [x] S2 BFF：目录/详情/统计/文件树/下载（读）已实现并在生产 200；上架/同步/下架（治理写）未实现（真相缺口未闭合，先只读）
- [ ] S3 Agent 能力四步移除：①拆 operate 旗标（agent 保留 legacy）→ ②Hive IA 移除入口 → ③/mcp 与 /api/agent/* 只读兼容期（deprecated）→ ④410/删除 + 迁移指引；mind 部署与 session_pins 同步下线
      - ① ② 已完成并上线（skills main `cef5bbb`，镜像 20261113-003646）：operate 独立派生、18 个会话 UI 文件物理删除、
        SPA bundle 无 conversation；③ ④ 待办：API Deprecation 标注、迁移表、mind/session_pins 下线
      - 2026-11-14 下一期安排：③④ 单独立项收尾（Skills Agent 退役），不与
        `skills-source-subscription`（第三方源订阅）混做；R3 设计签收可随 Owner 验收关闭
      - ③④ 落位：**fde2e-skills-v0** 仓 `openspec/changes/agent-removal-capability-removal/` §5
        （5.1 Deprecation 标注 + 迁移表；5.2 API/表/mind 下线；5.3 canChat/agent 旗标收窄；5.4 风险）
- [x] S4 Web：目录 / 详情 / 治理收件箱 / 使用记录 / 网络同步 五屏 + 五态；不显示版本历史/评分；
      下载量标注「基于账本聚合」；revoked 不显示为已发布（生产真实数据验收通过）

## V. 验证

- [x] V1 Go 契约测试：BFF 权限、超时、错误映射、凭据不泄露（`internal/apps` + `TestAppsBFFContract` 全绿）
- [x] V2 浏览器 E2E：导航全页可达；Bugsink 打开真实 OMNI-WEB-8 堆栈；Skills 浏览真实 74 技能 + 治理收件箱
- [x] V3 截图审计：Bugsink 47 张 / Skills 23 张 mock 实拍 + 6 张生产实拍；1440/1024/390 + 五态；报告 UNCOVERED=0
- [x] V4 HTML 报告 + 公网链接：alpha-hive-bugsink-ui / alpha-hive-skills-ui / alpha-hive-prod-apps
