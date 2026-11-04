# fde2e-hive 项目指令

> 原始需求（Owner 2026-11-04）：「所有没有开的项目，现在都可以开起来，把它们的 README 和
> AGENTS.MD 都写好，按照我们的组织管理规范把这些子仓库引进主仓库一起对齐管理。」
> 本文件是项目级指令，补充（不覆盖）`~/.agents/AGENTS.md` 与 `~/.zcode/AGENTS.md` 的全局规则。
> 本仓＝FDE2E Hive（企业 SaaS 中枢），产品宇宙「公司」层，agent_kind=`hive`（平台，非 agent）。

## 原则：一切任务用 OpenSpec 履行

Owner 发的任何任务/需求，都必须以 openspec change 履行：先建 change（proposal + tasks +
specs 增量），再实现，再按 change 验收。不允许「直接改代码不留规格轨迹」。
change 全部任务完成且验证通过后立即归档；停滞超 3 天主动确认去向。

## 原则：产品宇宙唯一信源（Owner 裁决 2026-11-04）

- 产品名、层级、`agent_kind`、收费口径一律对表主仓 `.agents/docs/PRODUCT-UNIVERSE.md` 与
  `BUSINESS-MODEL.md`（入口 skill：`product-universe`）；本仓文档/代码/文案出现产品名前
  先对表，**禁止凭记忆另起名词**。
- 免费分界＝能力能否在本机完成；价格永远在合同/套餐配置层——**schema 级拒绝价格字段**
  （skills 先例），工程只做计量点（token 用量、工具调用、存储、转发次数）。

## 原则：Hive 是公司层，不是又一个工具

- Hive 的价值主张＝**把多 Agent 之间的信息沟通与组织成本产品化**：没有 Hive，企业要人肉
  维护智能体间的信息流，或自建并长期维护同类设施。
- 任何功能设计先回答：「这让企业运转更高效，还是只是又一个孤立面板？」——孤立面板类
  功能默认不做。
- 转发枢纽是本仓的承重墙：B 端云服务请求经 Hive 转发，**计量事件内建于转发路径**，
  不允许绕过计量的直连通道（详见 BUSINESS-MODEL §5）。

## 原则：mgmt 是迁移来源，不是代码基座（Owner 裁决 2026-11-04）

- `fde2e-mgmt` 从未验收；本仓**重起骨架、重做组织架构**，再从 mgmt 迁移。
- 迁移对象是**语义**（工单/提案/知识/台账/审批、四眼原则、append-only 宪法、行业包），
  不是代码；mgmt 的 ADR-001~004（协议押注 MCP+A2A / 开源二开边界 / SQLite append-only /
  双部署同构）作为设计参考研读。
- 在迁移完成前，本仓不做「mgmt 有我也要有」的清单式对齐——按本产品主线重新推导。

## 原则：HermesAgent＝脚手架纪律（Owner 裁决 2026-11-04）

- hermes 是商业化验证期底座，开源前将分割解除依赖：**产品代码禁深耦合 hermes 内部实现**，
  一律走扩展点阶梯（配置→技能→插件→hook→装配→展示层），让"换底座"始终是适配器工程。
- 本机既有 `~/.hermes` 安装禁动禁升级；运行统一走隔离 HERMES_HOME；对内核的改动落 fork
  （`jixoai/hermes-agent`，branch fde2e/main）。

## 原则：主仓指针纪律

- 子仓内容变更先在本仓提交推送（branch main），再回主仓更新指针（`chore(submodule):`）。
- 工作流 = COMPACT-WORKFLOW + RemixCode（详见主仓 AGENTS.md）；测试模型 deepseek-v4.1-flash
  （配置信源见主仓 AGENTS.md「测试期模型策略」）。
