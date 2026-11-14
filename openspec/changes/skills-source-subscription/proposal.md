# Proposal: skills-source-subscription

## Why

Skills 产品目前是「单节点供方」：它能通过签名 manifest / bundle / notify 对外供给技能，
但**没有消费第三方源的能力**——技能只能由 admin 手工创建或从本地目录 seed 导入。
HermesAgent 内核已具备社区标准的消费入口（well-known / 直接 URL / GitHub tap），
但 `skills.fde2e.com/.well-known/skills/index.json` 实测 404，任何遵循 Agent Skills
规范的客户端都发现不了本站；消费插件 `fde2e_skills` 也只绑定单一 `base_url` 与单份凭据。

Owner 2026-11-14 立项：下一期打磨 Skills，**必须按社区标准实现「订阅源」能力**——
第三方技能源可被发现、被登记、被摄取、被锁版本、被信任校验，而不是只做站内手工上架。

## What Changes

1. **源注册表（Skills 服务端）**：新增 `sources` 对象（kind/endpoint/path/ref/auth_ref/
   trust/import_policy/enabled/last_sync/last_error），admin API 管理，变更入账本。
2. **摄取引擎**：GitHub repo / well-known / fde2e-node 三类源 → 列 SKILL.md（社区 3 层规则）
   → 算统一内容锚 → 与现有技能按 name+hash 比对 → 新内容一律落 **draft**（人放行），
   记录 `lineage{origin_peer, distilled_from, chain}`；删除传播标记 `source_gone`，不静默删。
3. **供给面补社区发现端点**：`GET /.well-known/skills/index.json` + 逐技能 `SKILL.md`/files
   （仅 published、未撤回；files 限 UTF-8 文本且必含 SKILL.md，规避 Hermes 适配器按文本抓取
   二进制的缺陷），使任何 Agent Skills 客户端零内核改动即可发现/安装本站技能。
4. **哈希锚单一信源**：跨端统一采用产品 `v2:<64hex>` 内容锚；提供 Hermes 已装目录、
   skills.sh lock、产品 bundle 三种来源的换算脚本与 CI 对拍向量；截断的 `sha256:<16hex>`
   不得作为跨源身份。
5. **消费端多源订阅（Hermes 插件）**：`sources[]` 配置（subscribe/discover-only、include/
   exclude、trust_label、凭据 env 引用），每源独立 marker 命名空间与退避；单源故障隔离；
   跨源同名默认保留已有 + 显式告警，不静默覆盖。
6. **manifest 验签与身份 pin**：拉 `/api/node-info` 公钥，首次 TOFU 指纹落本地 per-source；
   验签失败 fail-closed；换钥需显式重 pin。
7. **治理面**：Skills admin 源清单/摄取收件箱/健康卡；Hive 通过只读 BFF 投影
   （`skills:manage`），**不代存源凭据、不落第二套技能真值**。

## Impact

- **Skills 服务端**（fde2e-skills-v0）：migration、schema、admin API、ingest job、well-known 路由、
  scanner 复用、账本事件（新增 `source_sync`/`skill_ingest`）、契约测试。
- **Hermes 插件**（hermes-agent-plugins `fde2e_skills`）：多源配置、独立 state、验签、冲突策略；
  Hermes 内核零改动（第三方入口只用 well-known/URL/tap 或插件）。
- **Hive**：只读 BFF `/api/apps/skills/sources` + 源管理投影 UI；能力门 `skills:manage`。
- **文档/规范**：`agentskills.io` 发现约定、skills.sh lockfile 对拍、哈希锚映射表。
- **兼容性**：既有单源消费配置视为 `sources[0]`；旧 manifest 保持可用，验签可从告警模式
  过渡到强制模式（默认新源强制、存量源给迁移期）。

## Non-Goals

- 不把摄取放进 Hive（Hive 是控制面，不是第二技能真值源）。
- 不 fork Hermes 内核新增 source id；富同步协议继续留在插件。
- 不实现自动「无审发布」：摄取产物一律 draft，发布仍走既有扫描门 + 人工/治理流程。
- 不在本期做价格/结算逻辑（价格永远在合同侧，schema 继续拒绝价格字段）。
- 不做第三方源的商业评级/信用平台（终局方向，另立 change）。

## Open Questions（需 Owner/评审拍板）

1. **订阅节奏**：默认手动 `sync` 还是定时自动同步？（社区无自动同步标准；建议默认手动 +
   可选 cron/notify，失败不阻塞。）
2. **同名策略**：跨源同名默认「保留已有 + 告警」是否可接受？是否需要源优先级？
3. **存量源验签迁移**：直接强制 fail-closed，还是给 1 个版本告警期？
4. **自定义域名**（来自 hive-endpoint-unify P5）：是否并入本期，还是继续单独立项？
