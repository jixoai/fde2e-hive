# Tasks: skills-source-subscription

> 依据 2026-11-14 审计（Hermes Skills Hub / Skills 服务端 / Hive BFF）与社区标准
> （agentskills.io、skills.sh、well-known）。执行顺序：R1–R7 → S1/S1b/S1c/S4/S5 →
> S2/S3 → C1–C3 → H1/H2 → V1–V5；C4（回滚/退役）可选本期；Z2 已闭合（2026-11-14 边界）。

## R. 研究 / Spike（先做，结论回写 design.md）

- [ ] R1 well-known 适配器真机对拍：本地 fixture 站（文本 + 一个二进制文件）验证 Hermes
      `well-known` 适配器行为；输出 files 约束清单或最小修复方案（审计 G15）
- [ ] R2 三套哈希锚对拍：同一 fixture 目录分别在 Skills(tarball)、Hermes(installed)、
      skills.sh(lock) 计算；输出对照表、选定口径（建议 v2:）与 CI 常量
- [ ] R3 Hermes 原生入口可行性：`hermes skills search <well-known host>` 与
      `hermes skills install <SKILL.md URL>` 真机跑通；记录落盘位置/lock 内容/失败原因
- [ ] R4 多源同步资源模型：N 源 notify 线程/进程级单飞注册表扩展；对照 26 profile 空转事故，
      输出线程/请求率/内存预算
- [ ] R5 GitHub 源摄取限额：匿名 60 req/h、tree 截断、3 层遍历请求数；决定 App 凭据与节流策略
- [ ] R6 跨源撤回/删除/改名语义：同名两源并存、源删内容已分发；输出一页决策
- [ ] R7 Claude Code plugin marketplace 源模型补取证（上轮抓取失败；不覆盖需明确标注）

## S. 服务端根基（fde2e-skills-v0）

- [ ] S1 `sources` 对象：migration（id/kind/endpoint/path/ref/auth_ref/trust/import_policy/
      enabled/**group/priority/sync_mode/sync_interval**/last_sync_at/next_sync_at/failure_count/
      degraded/last_error）+ zod strict schema（noPriceFields）+ admin CRUD
      `GET/POST/PATCH/DELETE /admin/api/sources`（仅 admin Bearer；`grant_change` 入账）
      - 验收：未知 kind 拒绝；老库升级幂等；未知字段/价格字段拒绝；401/403 语义；
        group 唯一性/范围校验；sync_interval ≥15m
- [ ] S1b **优先级解析器**：group 升序 → 组内 semver → published_at → source.id 兜底；
      输出胜者 + 败者原因，写 `source_resolution` 审计；`?source=<id>` 可显式读败者
      - 验收：四条 spec scenario（组间优先/组内版本/组内时间/字典序兜底）全绿；
        共享测试向量供消费端复用
- [ ] S1c **调度器**：manual/auto 双模式共用摄取；同源幂等锁（至多一个 running）；
      指数退避 1m→2m→…→interval；连续 5 次 degraded；进程重启从 DB 恢复
      - 验收：mock 时钟测退避序列；并发触发只有一个执行；重启后 next_sync_at 不丢
- [ ] S2 摄取核（GitHub repo 型）：列 `<path>` 下 SKILL.md（社区 3 层规则）→ v2 锚 →
      name+hash diff → 新内容建 draft（lineage.origin_peer/distilled_from/metadata.source）→
      published 内容变更生成新 draft；删除标记 `source_gone`；扫描门 critical 停留 draft
      - 验收：连续两次运行零变更；改名检测；fixture 仓真跑（网络外逻辑不 mock）
- [ ] S3 摄取核（well-known / fde2e-node 型）：读 `/.well-known/skills/index.json` 或
      `sync/manifest`+`bundle`；Basic 凭据只存 secret 引用；统一换算 v2 锚
      - 验收：本地 fixture 两路径各跑通；响应/日志/DB 无明文凭据
- [ ] S4 供给面 well-known：`GET /.well-known/skills/index.json` + `/<name>/SKILL.md` +
      `/<name>/<file>`；仅 published 未撤回；files 限 UTF-8 文本且必含 SKILL.md；限速；
      Cache-Control 明确
      - 验收：schema 合规；Hermes well-known 能发现并安装 ≥1 个测试技能；draft/revoked 不可见
- [ ] S5 锚单源：文档化三套算法映射；提供三来源 → v2 换算脚本；CI 对拍向量
      - 验收：同一 fixture 三路径同 hash；截断 16hex 明确不可作跨源身份
- [ ] S6 账本/审计：新增 `source_sync`、`skill_ingest`（含 source_id、counts、error），
      append-only 触发器沿用；Hive 可投影
      - 验收：事件不可改删；失败同步有 error 记录且不阻塞下次

## C. 消费端（hermes-agent-plugins）

- [ ] C1 多源配置：`sources[]`（id/base_url/cred_env/mode/include/exclude/trust_label）；
      旧单源配置兼容为 `sources[0]`
      - 验收：两 fake 节点并行；单源 401/500 不影响另一源；既有单源回归
- [ ] C2 独立状态：每源 marker 命名空间、版本/失败退避、realtime notify 每源一线程上限
      （进程级单飞）；同名跨源默认保留已有 + 显式告警
      - 验收：冲突可见；源故障隔离；26 profile 类空转不复发
- [ ] C3 manifest 验签：`/api/node-info` 公钥 TOFU + per-source 指纹 pin；验签失败
      fail-closed；换钥显式重 pin；marker/sync 报告记录结果
      - 验收：篡改 manifest 拒绝且不落盘；恢复后正常；签名对但 content hash 不符拒绝
- [ ] C4 回滚/退役（可选本期）：`.archive` 回滚命令；源移除处置（保留/下架）显式策略
      - 验收：回滚后目录/hash/marker 三者一致；无扫描命名空间残留

## H. Hive 治理投影

- [ ] H1 BFF 只读：`GET /api/apps/skills/sources`（`skills:manage`），响应绝无凭据；
      标注「数据来自节点，Hive 不代存源凭据」
      - 验收：能力门 401/403；无凭据断言；节点不可达降级
- [ ] H2 UI：源清单（kind/endpoint/enabled/最后同步/错误）+ 摄取收件箱（按源分组、
      批量发布）+ 健康卡；五态齐、无假数据、空态给下一步
      - 验收：五态截图；UNCOVERED=0；审计 `skills.source.view`

## V. 验证与交付

- [ ] V1 契约/单测：schema、migration、admin CRUD、摄取幂等、锚对拍、验签、多源隔离
- [ ] V2 E2E：fixture 源 → 摄取 draft → 发布 → well-known 发现 → Hermes 安装 → 更新 →
      撤回 → 消费者处置；Hive 源清单/收件箱可见
- [ ] V3 安全：SSRF（源 endpoint 私网拒绝）、路径穿越、zip/tar 炸弹、凭据不回显、验签
- [ ] V4 报告：HTML 图文（主仓 `.agents/reports/hive/skills-source-subscription/`）+ 公网链接
- [ ] V5 交叉复核：reviewer（协议/安全）+ vision（治理面）0 阻塞后交付

## 归档前置

- [x] Z1 决策已记录（design.md §1，Owner 2026-11-14）：订阅节奏 manual+auto 双模式；
      同名按 group 升序 → 组内 semver → 发布时间 → source.id；自定义域名不并入；Agent ③④ 单列
- [x] Z2 边界已闭合（2026-11-14）：Agent ③④ 落位 `fde2e-skills-v0` 仓
      `openspec/changes/agent-removal-capability-removal/` §5；本 change 只做第三方源订阅与
      摄取（不碰 Agent 会话面/兼容期退役），hive-app-integrations S3 已加交叉引用
