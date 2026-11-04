# fde2e-hive — FDE2E Hive（企业 SaaS 中枢）

> FDE2E Hive＝产品宇宙「公司」层：企业 SaaS 平台设施，将所有产品、智能体、人类串联起来的
> 中枢平台；内置智能体，负责沉淀企业知识、对 AI 员工持续升级。**商业化主战场。**
> 名册唯一信源：主仓 `jixoai/fde2e` → `.agents/docs/PRODUCT-UNIVERSE.md`。
> 状态：**骨架仓**（Owner 2026-11-04 指令 bootstrap；功能开发等正式立项 change）。
> 一切任务走 openspec change；工作流 = COMPACT-WORKFLOW + RemixCode（详见本仓 AGENTS.md）。

## 产品定位（Owner 口述 2026-11-04）

- **串联中枢**：把六个职能 Agent（Omni/Echo/Lens/Meta/Void/Moon）、四件手（CU/BU/AU/VU）、
  工位（Browser）与人类组织成一家能运转的企业。
- **知识沉淀与持续升级**：内置智能体负责沉淀企业知识，对 AI 员工持续升级。
- **B 端采购与转发枢纽**：帮企业做各种云服务的购买，服务请求经 Hive 转发、针对性配置——
  **计量点必须内建于转发路径**（每次转发即一条计量事件）。
- **终局底座**：AI 员工评估定级、信用平台、有组织的群体员工服务的组织与数据底座（远期）。

## 与 fde2e-mgmt 的关系（Owner 裁决 2026-11-04）

mgmt 从未经过正式验收 → **重起本仓新骨架**，重做组织架构；新骨架立住后再从 mgmt 迁移。
mgmt 是**迁移来源与参考实现**（其工单/提案/知识/台账/审批语义、双部署理念、ADR-001~004
值得研读），**不是本仓代码基座**——禁止直接继承 mgmt 代码。

## 域名

未分配。立项时按主仓 `.agents/docs/PORT.md` 认领（HTTP 服务域名免登记，走
`pnpm tunnel:expose`；对外候选 `hive.fde2e.com`，未定稿前不上）。
