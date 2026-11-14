# skills-source-subscription：R6 / R7 研究报告

- **日期**：2026-11-14
- **范围**：openspec change `skills-source-subscription`（fde2e-hive-v0）tasks.md 的 R6、R7
- **性质**：只读研究（未修改任何仓库；全部输出落 /tmp）
- **依据**：
  - 设计三件套：`/Users/kzf/Development/GitHub/jixoai/fde2e/fde2e-hive-v0/openspec/changes/skills-source-subscription/{design.md,proposal.md,specs/skills-sources/spec.md,tasks.md}`
  - 服务端现状：`fde2e-skills-v0/apps/server/src/{db/migrations.ts,lib/skills-repo.ts,modules/sync/index.ts}`
  - 消费端现状：`hermes-agent-plugins/plugins/fde2e_skills/{install.py,sync_loop.py,client.py,config.py}`
  - 内核扫描器：`hermes-agent/agent/skill_utils.py`
  - 外部（R7）：详见 §R7.0 证据路径与文末来源清单

---

# R6. 跨源撤回 / 删除 / 改名语义（可执行判定表）

## R6.0 术语、状态与不变量

**三层概念（本报告用词，与 design.md §2/§4 对齐）**

| 词 | 含义 |
|---|---|
| 候选 candidate | 一对 `(source_id, skill_name)` 的摄取产物；带 state ∈ `draft / published / source_gone`（沿用现有 skills.status 的 `draft→scanned→published→deprecated` 并可加 `gone_at / orphaned` 标记）与 `published_version / content_hash` |
| 解析 resolution | 对某 name 在候选集中按 ① group 升序 → ② 组内 semver → ③ published_at → ④ source.id 字典序 选出胜者 winner；产出 `source_resolution` 审计 |
| 供给 serving | 公开供给面（`/.well-known/skills/*`、`/sync/manifest`、portal）**只发 published 内容**；胜者存在→发胜者；胜者为空→发该 name 的 last_published（冻结 orphan，不静默撤下）；无任何 published→该 name 从供给面 404/摘除 |

**现状代码锚点（本次判定表必须与既有语义兼容）**
- 服务端 `skills.name` 唯一（类别树，如 `fde2e/social/x-writer`）；status CHECK 四态 + `revoked_at/revoke_reason` 墓碑（`migrations.ts:18-34,144-145`）；撤回＝账本 `revoke` 事件 + 公开面 404（`skills-repo.ts:540-547,554,613-615`）；sync manifest 形态 `{skills:[{name,version,content_hash}], revoked:[{name,reason_code,ts}]}` 且签名（`modules/sync/index.ts:23-46`）。
- 消费端 `plan_against_local` 六桶：`install / update / same / local_kept / withdraw / invalid`；**撤回（revoked + source=market）只记日志、绝不删**（`sync_loop.py:142-195,241-243`）；安装核原子切换、旧版进 `.<mount>/.archive/`（`install.py:250-303`）；marker 记 `content_hash/version/source(origin)`（`install.py:165-182`）。
- 新事件类型 `source_sync / skill_ingest / source_resolution` 目前不存在，需本 change 新增（S6）。

**全局不变量（每个场景都适用，作为验收断言）**
- **G1 不静默删/不静默下架**：服务端任何"上游消失"只产生标记（`source_gone`/`orphaned`），published 内容与账本保留；消费端任何"上游消失"只产生报告，磁盘分毫不动。
- **G2 draft-only**：摄取产物一律 draft；替换 published 只能人工（发布/下架均走治理流程）。
- **G3 败者保留**：非胜者内容不删，可经 `?source=<id>` 显式读取（admin/排查面）。
- **G4 不扩源**：顺延只在**已注册且 enabled** 的源内发生；**绝不**因顺延自动注册源、自动订阅、自动加配置（否则低优先级源可借"胜者自删"白嫖分发位）。
- **G5 消费端三分处置**：保留（默认、永远）＋告警（必做、可见）＋降级（**只降源与状态展示**：退避/degraded/stale 标记；不卸载、不禁用技能、不换源、不装新名）。
- **G6 名称即身份**：改名 = 旧名 tombstone + 新名新条目；不自动迁移（消费端侧迁移必须 opt-in）。
- **G7 gone 判定前置条件**：只有**一次完整成功的摄取**（索引拉全、无截断/网络失败）才允许判 gone；失败轮次绝不置 gone（防 R5 GitHub tree 截断误删标记）。

---

## R6.1 场景一：A 源删除技能（A 为当前胜者）

**判定条件**：A 的一次成功摄取中，name 缺席；A@name 由非 gone → gone。

| 子情形 | 服务端行为 | 消费端行为 | 审计事件 | 用户可见提示 |
|---|---|---|---|---|
| **1a. B 有该 name 且已 published（常规顺延）** | ① A@name 标 `source_gone`（内容/published 版保留，**不删**）；② 重算解析：胜者=B（B 的 published 版）；③ 供给面该 name 的 `content_hash` 切到 B；④ 收件箱建条目（去重键 `(name,kind,source,hash)`） | 单节点订阅者：下轮 manifest 见同 name hash 变化 → `update` 桶：下载→验签/验 hash→原子安装，A 旧目录进 `.archive`，marker 写 B 的 hash/version；本地非 market 来源（patch/bundled）→ `local_kept`（保留+告警，不覆盖）。多节点订阅者：A 节点索引不再含该 name → 从 A 候选集移除（不删盘）；若本地已有 B 副本（`.conflicts` 或旧激活位）且 hash 相符 → **提升激活不重下**，A 副本归档；hash 不符 → 下载安装 B 后归档 A；**未订阅 B 节点 → 不自动加配置**，保留 A 副本转 orphan 告警 | 服务端：`skill_ingest{kind:"source-gone",source_id,skill_id,last_hash}`、`source_resolution{skill_id,candidates[],winner:B,reason:"A gone"}`；消费端：report `updated:[name]` 或 `local_kept` / `source_switch:{name,from:A,to:B,action:promoted\|downloaded}` | admin 收件箱：「A 删除 X；胜者顺延 B（v…）；可标记已处理」。消费者：`X 更新为 B 源 v…（旧 A 副本已备份）`；local_kept 时 `X 上游已变更但本地为自有修改，保留未覆盖` |
| **1b. 无替补（B 不存在/被禁用/也 gone）** | ① A@name 标 gone；② 解析 winner=null；③ **供给冻结**：仍发 last_published（orphan 标记 `orphaned=true`），well-known/sync 照旧可拉；④ 收件箱条目（warning 级） | 单节点订阅者：manifest 无变化 → **零动作**；若之后人工下架→revoke 进 `revoked[]` → `withdraw` 桶（保留+log+告警）。多节点订阅者：该 name 无任何候选 → 保留已装副本，状态标 `orphan_kept` + 告警。**两种订阅者都不降级技能** | 服务端：`skill_ingest{kind:"source-gone"}`、收件箱条目；消费端：report `orphan_kept:[name]` | admin：`X 的源已消失，服务版本冻结待人工处置（保留/下架）`。消费者：`X 来源不可用（本地保留）` |
| **1c. B 只有 draft（未发布）** | ① A@name 标 gone；② 解析 preview：pending winner=B（未发布不可供）；③ 供给**继续冻结发 A 的 last_published**（不给 B 开路，draft-only 不破）；④ 收件箱条目给「发布 B」快捷动作 | 无感知（manifest 不变）；B 发布后自动落入 1a 消费路径 | 服务端：`skill_ingest`（gone + B draft 已在）；`source_resolution{winner:null, pending:B}`（或 advisory 条目）；消费端：无 | admin：`A 删除 X；B 有草案 v…，发布后顺延（当前冻结 A 版）` |

**「B 已分发到消费端」的统一处置裁决（本报告的答案）**：**保留 + 告警 +（可无损时）提升，不降级**——
1) 保留：消费端先保 A 副本（G1）；
2) 若 B 副本已在本地且与 B 当前 published hash 一致 → 直接提升为激活（零下载），A 归档；
3) 若不一致/不在本地 → 走常规下载安装（原子替换），失败则保 A、告警、下轮重试（源隔离不扩散）；
4) 未订阅 B → 不加源，转 orphan 告警；
5) 全程不做技能级降级（skills 是静态文件，无运行时开关；"降级"语义只落在**源**退避与**状态**展示上）。

---

## R6.2 场景二：A 源改名（旧名 → 新名）

**判定条件**：A 的一次成功摄取中，旧 name 消失且新 name 出现；若新旧内容 `v2` 锚相同 → 标注疑似改名。

| 环节 | 服务端行为 | 消费端行为 | 审计事件 | 用户可见提示 |
|---|---|---|---|---|
| 改名判定 | ① 旧名：与场景 1 完全同路径（gone + 顺延/冻结）；② 新名：按"新条目"摄取，内容落 **draft**（draft-only）；③ 启发式改名提示仅当同源新旧候选 `content_hash` 相同/极高相似，标 `rename_suspected{from,to,evidence}`（**仅提示，不自动合并**）；④ **绝不**改既有 published `skills.name`（name 是账本身份 + 消费端 marker/目录键，改名行=对消费者的删+增） | ① 旧名：已装副本保留（G1）；若顺延 B → 走 1a 更新路径；② 新名：单节点订阅者要等人工发布后才可见（draft 不下发）；多节点订阅者视作全新技能，仅在 `mode=subscribe` 且过 include/exclude 时安装；③ **不自动迁移**：提供 opt-in 迁移命令（装新名 → 验 hash → 旧名归档 `.archive` 并写迁移标记 → 报告）；不执行则只告警 | 服务端：`skill_ingest{kind:"source-gone"}`（旧）、`{kind:"new-draft"}`（新）、可选 `rename_suspected`；旧名有胜者变化时 `source_resolution`。消费端：report `rename_hint:{from,to,source}`；opt-in 迁移另记 actions | admin 收件箱：`A 疑似将 X 改名为 Y（hash 相同）；X 待处置，Y 已入草稿`；消费者：`已装 X 的上游改名 Y（源 A）——本地保留；运行 <迁移命令> 可迁移` |

**裁决**：改名**不做自动跟随**。理由：跨端 name 是身份（marker、账本、订阅 include/exclude、Ambiguous 扫描），自动迁移会把"改名"变成消费端不可审计的删+装；opt-in 迁移保留人类裁决权，与 G1/G6 一致。

---

## R6.3 场景三：同源内容变更（新 draft；published 与 draft 并存）

| 子情形 | 服务端行为 | 消费端行为 | 审计事件 | 用户可见提示 |
|---|---|---|---|---|
| **3a. 变更落 draft** | ① diff `content-change` → 该 `(source,name)` 候选建新 draft（同 `(source,name)` 只保留一个 active draft，新的 supersede 旧的未审 draft，旧 draft 进审计历史，幂等键 `name+content_hash`）；② **published 版一个字不动**；③ 扫描门 critical 停留 draft；④ 若该候选是败者，其 draft 标 `shadowed`（收件箱折叠分组，不强推） | **零动作**（draft 不参与任何分发通道：well-known/sync manifest 只发 published） | 服务端：`skill_ingest{kind:"draft",source_id,skill_id,content_hash,superseded_hash?}`、扫描门 `scan` 事件 | admin 收件箱：`X（源 A）有新内容待发布：v… → 新 hash…；扫描结论…`＋diff 预览 |
| **3b. published 与 draft 并存时的解析** | ① 解析（胜出）**只认 published 版**；draft 永不参与胜出、永不被 `?source=` 默认返回（`?source=<id>` 默认读 published；draft 只在 admin 摄取详情读）；② 若该候选是胜者：供给面继续发旧 published（hash 不变→消费者零感知）；③ 人工发布后：候选 published 版更新，若仍为胜者 → 供给面 hash 变化；若已非胜者 → 照常入库但不供给（shadowed published）；④ **发布不重排 group/priority**，只更新该候选的版本/时间参与解析 | 发布前零感知；发布后：单节点订阅者走 `update`（hash 变化）；本地非 market 副本走 `local_kept`+告警；多节点订阅者同 | 服务端：发布走既有 publish 链（更新 manifest version → notify 唤醒）+ `skill_ingest` 关联；消费端：`updated` | admin：草稿详情页「发布 / 驳回」双按钮＋发布后「已发布，供给面已生效」；消费者：常规 `X 更新到 v…` |

**关键判定**：`published` 是供给真值，`draft` 只是收件箱预告；二者并存**不改变任何解析/供给行为**（唯一例外：admin UI 显示"有草案"徽标与差异预览）。

---

## R6.4 场景四：整源禁用 / 删除

| 子情形 | 服务端行为 | 消费端行为 | 审计事件 | 用户可见提示 |
|---|---|---|---|---|
| **4a. `enabled=false`（禁用）** | ① 停止调度该源自动同步；② 候选**退出解析与发现面**（spec 2.2.3）；③ 供给连续性：**独占技能**（该 name 仅此源）→ 冻结 last_published + `source_disabled` orphan 标记，**不从索引摘除**（禁用≠下架）；**共享技能** → 顺延下一候选（规则同 1a）；无 published 替补时同样冻结；④ 收件箱按源聚合条目 | 单节点订阅者：无 hash 变化则零动作；冻结项 manifest 不变；若管理员随后 revoke → `withdraw`（保留+log）。多节点订阅者：A 节点仍可订阅（节点只是不再更新）；若 A 节点把条目移除/revoke → 按 1b/withdraw 处理；**消费端不因上游禁用做任何本地变更** | 服务端：`grant_change{op:"source-disable"}`（源 CRUD 入账）；每个受影响 name 若有胜者变化写 `source_resolution`；消费端：`source_degraded`/无 | admin：源列表徽标"已禁用"；收件箱汇总：`源 A 禁用：N 个独占技能待处置（保留/下架）、M 个共享技能顺延 B`。消费者：若该节点被本地标 `degraded` 则同步报告提示 |
| **4b. `DELETE /admin/api/sources/{id}`（删除）** | ① 删除源配置；**已摄取内容一律保留为孤儿墓碑**（`source_gone`+`orphaned`，禁止级联删内容/账本）；② 需显式策略 `?policy=keep\|retire`：**keep（默认）**＝同 4a 的供给连续性逻辑（独占冻结/共享顺延）；**retire**＝对该源独占的已发布技能执行**显式批量 revoke**（走既有 revoke 机制：账本 `revoke` 事件 + 移入 manifest `revoked[]` + well-known 摘除）；③ 共享技能在 retire 下也只在"无替补"时才 revoke，有替补则顺延 | 单节点订阅者：retire → `revoked[]` 出现 → `withdraw` 桶（**保留+log+告警**，与现行完全一致）；keep → 无动作。多节点订阅者：本地 `sources[]` 删除是本地动作——**已装副本一律保留**（各自 marker 仍在）；该源从此不再参与本地解析，同名如有其他源候选由本地解析接管（提升/更新路径同 1a）；无候选 → orphan 告警 | 服务端：`grant_change{op:"source-delete",policy}`；retire 时每技能一条 `revoke`；顺延写 `source_resolution`。消费端：report `source_removed`、`withdraw_logged`、`source_switch` | admin：删除确认框（默认 keep，显式勾选"同时下架独占技能"，显示将影响 N 项清单）；收件箱汇总同上。消费者：`源 A 已从订阅移除；已装技能保留；X 已由 B 源接管` |

**独占 vs 共享处置差异（一句话）**：**共享技能=顺延（有替补天然解决）；独占技能=冻结待人工（keep）或显式 revoke（retire），任何路径都不静默消失。**

---

## R6.5 审计事件总表（服务端账本 + 消费端报告）

| 事件 | 侧 | 触发 | 关键字段（建议） |
|---|---|---|---|
| `source_sync` | 服务端 | 每轮摄取结束 | `source_id, counts{new,same,changed,gone}, error?, duration` |
| `skill_ingest` | 服务端 | 单技能 diff 落点 | `source_id, skill_id, kind ∈ new-draft/draft/draft-superseded/source-gone/published-shadowed, content_hash, prev_hash?` |
| `source_resolution` | 服务端 | 多候选解析且结果变化（或 pending） | `skill_id, candidates[{source_id,version,published_at}], winner, losers[{source_id,reason}], serving ∈ winner/frozen/none` |
| `rename_suspected`（可并入 skill_ingest） | 服务端 | 同源删+增且 hash 相同 | `source_id, from, to, evidence` |
| `grant_change` | 服务端 | 源 CRUD（create/patch/disable/delete） | `op, source_id, policy?` |
| `revoke` | 服务端 | 显式下架/retire 批量 | 既有形态（`skill_id, reason_code, content_hash`） |
| 消费端 sync report | 消费端 | 每轮同步 | `updated/local_kept/source_switch/orphan_kept/withdraw_logged/invalid/errors`（在现六桶上增 3 桶） |

**消费端 report 建议新增桶（对 C1/C2 的验收补充）**：`source_switch:{name,from,to,action}`、`orphan_kept:[name]`、`rename_hint:{from,to}`；`withdraw` 语义保持"只记不删"。

## R6.6 消费端处置矩阵（保留 / 告警 / 降级 的边界裁决）

| 上游事件 | 保留（磁盘） | 告警（可见面） | 降级（仅此范围） |
|---|---|---|---|
| 技能被上游删除（有替补） | 旧版先保留→更新为替补后归档 | 源切换提示（info） | 无 |
| 技能被上游删除（无替补） | 保留 | orphan 告警（warning） | 技能状态标 stale（展示层），功能不动 |
| 上游改名 | 保留旧名 | 改名提示 + 迁移命令（info） | 无 |
| 源整源禁用/删除 | 保留全部已装 | 源不可用/已移除（warning） | 该源退避/degraded；技能不降级 |
| 源验签失败/凭据失效 | 保留 | 验签失败（error，fail-closed 本轮拒绝落盘） | 该源暂停；其它源不受影响 |
| 节点 revoke（显式下架） | 保留 | `withdraw_logged` + 告警 | 无 |

**明令禁止的自动动作**（写入 spec 验收更好）：自动卸载/删除技能目录；自动禁用/隐藏技能；自动改订阅源列表；自动迁移改名；自动把 loser 提升为唯一真相而不留归档。

## R6.7 实施地雷与必须裁决的点（交给 S/C 任务）

1. **`.conflicts` 扫描命名空间地雷（高优先级）**：design §6 让败者副本落 `<mount>/.conflicts/<source-id>/`，但 Hermes 扫描器只剪枝 `EXCLUDED_SKILL_DIRS`（`hermes-agent/agent/skill_utils.py:24-28,859-868`：`.git/.github/.hub/.archive/.curator_backups/.locks/...`，**无 `.conflicts`**），rglob 会把它当同名技能副本 → `Ambiguous skill name` 拒载（2026-11-05 事故同根：2967 个 `.bak` 备份目录令技能全体不可加载，见 `install.py:21-27` 注记）。两条出路：
   - **A（零内核改动，推荐）**：败者/冲突副本挂到已被剪枝的名字下，如 `<mount>/.archive/conflicts/<source-id>/<name>/`（任一路径段命中 `.archive` 即整棵剪枝）；
   - **B（需 Owner 批准的内核一处小改）**：hermes fork 的 `EXCLUDED_SKILL_DIRS` 加 `.conflicts`（本 change 的"内核零改动"目标需豁免记录 F-xxx）。
   若两都不做，该设计与 2026-11-05 生产事故直接撞车。
2. **manifest 扩展（向后兼容）**：建议 skill 条目增可选 `source`（胜者 source.id）与 `orphaned:true`；旧消费端忽略未知字段，新消费端用于 source_switch/orphan 告警。`revoked[]` 保持现形。
3. **"enabled=false 不参与胜出"与"已发布继续可用"的措辞调和**：解析（identity）与供给（serving）分离（R6.0 三层概念），spec 建议补一句"解析 winner 可为空，供给回退 last_published（冻结）"。
4. **收件箱防风暴**：去重键 `(name, kind, source_id, hash)`；同 key 只留一条 active；"已处理"后同 key 不再重现（除非 hash 再变）；按源聚合 cap（如单轮 ≤50 条，超出折叠计数）。
5. **published_at 缺失时的兜底**：GitHub 源用 commit 时间；well-known 源无时间 → 用首次摄取时间并只在审计显示（不参与跨源判等，避免抖动）；与 semver 缺失 `0.0.0` 的口径一起写进 S1b 测试向量。
6. **source_gone 与 revoke/deprecated 的边界**：`source_gone` = 上游消失（自动、可逆——上游可能回来，重新出现即清 gone 并重走 draft）；`revoke` = 人工下架（不可逆墓碑，消费端收到 withdraw 信号）；`deprecated` 维持现状。三者互不隐式转化。
7. **顺延不扩源**（G4）作为红线写进 C 任务验收：测试用例——胜者 gone 后，消费端**不得**新增任何 `sources[]` 条目、不得向未配置的节点发起请求。

## R6.8 建议回写文本（spec 增量草案，供主导方落笔）

> **Requirement: 跨源消失与更名语义**
> - WHEN 某源一次**完整成功**的摄取中某 name 消失，THEN 该候选标 `source_gone` 且 MUST NOT 删除其内容/已发布版本；若其为胜者，解析 MUST 顺延下一候选；无候选时供给面 MUST 继续提供 last_published（标记 orphan）直至人工处置。
> - 消费端对任何上游消失/更名/源禁用 MUST 保留本地已装内容；MUST 在同步报告中产生可见告警；MUST NOT 自动删除、自动迁移、自动新增订阅源。
> - 同源内容变更 MUST 只生成 draft；draft MUST NOT 参与胜出与任何公开分发面；published 与 draft 并存时解析 MUST 只基于 published。
> - 更名 MUST 表示为旧名 `source_gone` + 新名新条目（draft），上游清单若显式给出 renames 映射则作为提示（见 R7），MUST NOT 自动改既有 published name。
> - 源删除 MUST 默认 keep（孤儿墓碑+冻结/顺延）；`retire` MUST 走显式 revoke 批量（账本+manifest revoked 信号）。

---

# R7. Claude Code plugin marketplace 源模型补取证

## R7.0 证据路径与可信度声明（先读）

- **官方域名直连失败**：`code.claude.com`（含 `docs.claude.com` 301 目标）在本机网络 TLS 层被拒（ECONNRESET，WebFetch 与 curl 双路径复现），故**未能直接抓取官方页面**（这就是"上轮抓取失败"的根因形态）。
- **本轮解法**：经 **spybara.com** 的官方文档镜像存档抓取（快照窗口 `2026-10-19 23:58 ~ 2026-10-20 06:59`，页面自标 "Unofficial archive"；距今约 3.5 周）。关键机制用**三个独立物证交叉验证**：
  1. **Anthropic 自家 catalog 文件**（一手物证）：`github.com/anthropics/claude-code/.claude-plugin/marketplace.json`——真实含 `renames` 映射实例与 `git-subdir` 源；
  2. **SchemaStore JSON Schema**（机械校验物证，`www.schemastore.org/claude-code-marketplace.json`，fetch 于 2026-11-14）——注意其**滞后**：无 `renames`、无 archive/command 源变体（`$comment` 生成于 2026-04-23）；
  3. **claudelint.com** 第三方 schema 文档——独立印证 `renames`（"Map former plugin names to new names, or null for removed plugins"）与 `forceRemoveDeletedPlugins`。
- 镜像文本与物证一致处视为高可信；**仅镜像来源、未获物证交叉的条目**在下文单独标注。未覆盖面见 §R7.8。

## R7.1 源模型全景

### （1）清单文件与根约定
- 一个 marketplace = 一个目录/仓库，根含 `.claude-plugin/marketplace.json`（**唯一清单文件**）；"marketplace root" 定义为其父目录（含 `.claude-plugin/` 的那层）。
- 相对路径插件源**从 root 解析，不是从 `.claude-plugin/`**；`metadata.pluginRoot` 可让裸名（无 `./`、无 `/`）解析到指定子目录。
- 清单里的**未知键忽略**（typo 静默加载，`claude plugin validate` 报 warning）；`$schema` 仅编辑器用，加载时忽略。
- marketplace 名字保留表（官方/社区/疑似仿冒名、`skills-dir`/`inline`/`builtin`/`synced` 等）；名字即注册键，一个名字同时只能注册一个 marketplace。

### （2）`marketplace.json` 顶层字段（物证：SchemaStore + 镜像文档 + 官方 catalog）
| 字段 | 类型 | 说明 |
|---|---|---|
| `name` | string | 必填；标识符（字母数字开头，`._-`）；用户在 `plugin@marketplace` 后缀处输入 |
| `owner` | object | 必填；`name` 必填，`email/url` 可选 |
| `plugins` | array | 必填；插件条目数组，逐条独立校验（一条坏不影响别的） |
| `$schema` | string | JSON Schema URL，加载时忽略 |
| `description` / `version` | string | 市场描述 / 清单版本；`metadata.description/metadata.version` 为替代位置 |
| `metadata.pluginRoot` | string | 裸源名解析根目录（v2.1.239+） |
| `forceRemoveDeletedPlugins` | boolean | true＝从 `plugins` 移除的插件在用户机**自动卸载**并列入 `/plugin` "Flagged / Removed from marketplace"；缺省不动、留着（装载时报 `Plugin "<name>" not found in marketplace`） |
| `allowCrossMarketplaceDependenciesOn` | string[] | 允许作为依赖自动安装的其它 marketplace 白名单（只取插件自身 marketplace 的清单） |
| `renames` | object | **旧名 → 新名 或 null（已移除）**；见 §R7.3 |

### （3）插件条目（`plugins[i]`）与插件源变体
- 必填：`name`、`source`；接受 `version/description/category/tags/strict/dependencies/defaultEnabled/displayName/metadata/headers/headersHelper`，以及组件字段 `commands/agents/skills/hooks/outputStyles/themes`（+ `mcpServers/lspServers/userConfig/channels`）。
- **`skills` 字段**：一个 `./` 相对路径或路径数组，"每个 `<name>/SKILL.md` 或直接含 SKILL.md 的目录"；默认加扫插件根 `skills/`（不覆盖）。
- **插件源（source）变体**（物证：SchemaStore `anyOf` + 镜像文档）：
  - `"./relative/path"`（字符串，须 `./` 开头；`..` 拒绝；含反斜杠在 mac/linux 拒绝）
  - `{source:"github", repo:"owner/repo", ref?, sha?(40hex)}`
  - `{source:"url", url, ref?, sha?}`（完整 git URL）
  - `{source:"git-subdir", url, path, ref?, sha?}`（稀疏/partial clone 单子目录）
  - `{source:"npm", package, version?, registry?}`（装包不跑 install scripts）
  - `{source:"archive", url(https), sha256?}`（v2.1.224+；拒 loopback/link-local/云元数据）
  - `{source:"command", command, timeout?, mode?(copy|link)}`（v2.1.229+；本地命令打印插件目录，一次/会话重跑）

### （4）marketplace 源（settings 侧；与插件源是**两个不同对象**）
`claude plugin marketplace add <输入>` 生成，或写在 `extraKnownMarketplaces` / `strictKnownMarketplaces` / `blockedMarketplaces`：
- 类型：`url`（直链 marketplace.json，字段 url/headers/headersHelper）、`github`（repo/ref/path/sparsePaths）、`git`（url/ref/path/sparsePaths）、`file`（path 到 .json）、`directory`（path 到目录）、`settings`（内联 catalog）、策略型 `skills-dir`/`hostPattern`/`pathPattern`、`npm`（**官方明言 "NPM marketplace sources not yet implemented"**）。
- add 输入形态：`owner/repo`、`owner/repo@ref`、`owner/repo#ref`、`user@host:path` 或含 `.git`/`/_git/` 的 URL、`http(s)` 直链 json、本地 .json 路径、目录路径。
- `extraKnownMarketplaces` 是 `{市场名: {source: {...}, autoUpdate?, ...}}`；**autoUpdate 默认关**（官方自营市场除外）。
- 治理：admin 用 `strictKnownMarketplaces`（allowlist，支持 `owner/*`、`hostPattern`、`pathPattern`）与 `blockedMarketplaces`（blocklist）；`skills-dir` 是策略值（不设它时若开启 allowlist，skills 目录插件停载）。

### （5）插件与技能的目录约定（物证：manifest-reference 镜像）
```
<plugin-root>/
├── .claude-plugin/plugin.json      # 插件清单（可选）；其余文件一律放根，不放 .claude-plugin 内
├── skills/<name>/SKILL.md          # 约定位置；"插件根 SKILL.md 且无 skills/ 与 skills 键"＝单技能插件
├── commands/ agents/ hooks/ ...    # 其它组件目录（commands 平铺 md；hooks/hooks.json）
```
- 组件路径必须相对插件根且 `./` 开头；`skills` 亦接受 `"."`（插件根即技能）。
- 插件缓存布局：`cache/<marketplace>/<plugin>/<version>/`；本地 add 的 marketplace 相对路径插件**原地加载**（改文件下个会话即生效、与版本无关）。

## R7.2 版本与更新语义

- **computed version 次序**：插件 `plugin.json.version` → 市场条目 `version` → 源派生（`github/url/git-subdir`＝commit SHA 前 12 字符；`archive`＝sha256 前 12；git 托管 marketplace 内的相对路径＝安装目录 commit SHA；本地非 git 目录/npm＝`unknown`；`command`＝输出哈希）。
- **检测更新的唯一判据＝computed version 变化**（`installed_plugins.json` 比对）；版本相同即使有新 commit 也不换盘。不设 version 时＝跟随 commit。
- 更新触发：① 后台 auto-update（市场开关；交互会话发出首条消息后随机延迟 ≤10 分钟执行；`DISABLE_UPDATES/DISABLE_AUTOUPDATER` 等可关；`headersHelper` 条目跳过）；② 显式 `/plugin marketplace update` / `claude plugin update <plugin>`。更新后当前会话保持旧版，`/reload-plugins`（或下次启动）生效，并提示 `Plugin updated: <name> · Run /reload-plugins to apply`。
- 安装时的清单刷新：`name@marketplace` 安装会先刷该市场（本地 file/directory/settings 源、30 秒内已刷、`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` 等除外）；**刷新失败退缓存目录继续装**（报 `marketplace not refreshed`）。
- ref/sha 固定：`ref` 默认默认分支；`ref`+`sha` 同设取 `sha`，分支/tag 上游删了也能装（commit 可达即可）；`#<ref>` 可直接钉 marketplaces 频道；"一个市场同一时刻只服务每个插件的一个版本"（发布频道＝两个 marketplace 指向不同 ref）。
- 同名冲突（本地装载层，非供给层）：优先级 managed settings > `--plugin-dir` 类会话插件 > 已装 marketplace 插件 > skills 目录插件 > claude.ai 同步插件；同名 hooks 只登记一个（另一份在 `/plugin` Errors 页给"谁占名"的说明）。

## R7.3 撤回 / 改名 / 删除语义（与 R6 直接对照）

| 机制 | Claude Code 行为 | 出处 |
|---|---|---|
| 改名迁移 `renames` | 顶层 `renames: {旧名: 新名 或 null}`；用户端把 `enabledPlugins/pluginConfigs` 里的旧键**改写为新键**（user/project/local 三作用域），显示一次性 `Renamed to "x"`；`null`＝旧键删除 + `Removed from "…" marketplace`；managed settings 改不了 → 提示循环 | 镜像 host-marketplace；官方 catalog 实例 `{"ralph-wiggum":"ralph-loop","claude-opus-4-5-migration":null}` |
| renames 链规则 | **append-only 历史**：改名链条从最旧名追起，链条必须终结于 `null` 或存在于 `plugins[]` 的名字；`claude plugin validate` 拒绝环/断链（`renames.<name>: chain does not resolve`） | 同上 + marketplace-reference 校验消息表 |
| 删除条目（无 forceRemove） | 保留在用户机已装状态；装载时报 `Plugin "<name>" not found in marketplace`；**官方明确"无弃用状态"**：想标记弃用＝移除条目 + `renames:null`（+可选 forceRemove） | host-marketplace |
| 删除条目（`forceRemoveDeletedPlugins:true`） | 每次会话启动比对"已装 vs 条目+renames"，未列且未改名者视为已删除：从 user/project/local 作用域卸载；`/plugin` Flagged 页显示；**managed settings 装的副本保持不动** | host-marketplace |
| git/URL 市场的改名边角 | 改名插件在用户端报 `Plugin "<name>" not cached at <path>`，需用户手动 `/plugin install 新名@市场` 一次 | host-marketplace |
| 命名原则 | `name` 是标识（`enabledPlugins`/缓存目录/安装命令键）；只想改显示名→用 `displayName` 不动 `name` | host-marketplace |

## R7.4 与 `skills-source-subscription` 设计的异同对照

| 维度 | Claude Code marketplace | 本设计（skills-source-subscription） | 判断 |
|---|---|---|---|
| 供给单位 | 插件（含技能/命令/hooks/MCP 等组件） | 技能（SKILL.md 文本包，agentskills 标准） | 不同层，不冲突 |
| 源声明 | 单一清单文件 `.claude-plugin/marketplace.json`（属主手写） | 三类源 kind（github-repo 目录约定 / well-known / fde2e-node）+ admin 注册 | 不同；CC 要求源属主改仓，本设计要求**零改动发现**（well-known） |
| 发现协议 | 私有（CLI/产品内） | 开放（`/.well-known/skills/index.json`） | 互补 |
| 同名仲裁 | **无跨源仲裁**；只有本地装载优先级（managed>session>installed>skills-dir>synced），两份可同时"enabled"但 hooks 只归一 | 显式 group→semver→published_at→source.id + 审计 + 败者保留 | 本设计更强 |
| 改名 | `renames` 声明式映射 + 自动改写用户配置（append-only 链、校验器） | 旧名 gone + 新名新条目（draft）+ **不自动迁移** | 借鉴形状、拒自动迁移 |
| 删除 | 默认留装（装载报错）；`forceRemoveDeletedPlugins` 显式 opt-in 自动卸载 | 默认冻结/顺延（不静默删）；显式 revoke 才传播 withdraw 信号 | 同向；本设计以 revoke 作为唯一"下架"信号 |
| 版本 | computed version（manifest>entry>源派生）；版本不变不更新 | semver + published_at + `v2` 内容锚；draft-only 人工发布 | 借鉴"无 version 时源派生版本"用于审计/展示 |
| 更新节奏 | 后台 auto-update（默认关）+ 手动 update | 摄取端 manual/auto 双模式（产出恒定 draft）；消费端 realtime notify+轮询 | 本设计把"自动"限定在摄取，分发仍人审（更严） |
| 治理 | extraKnownMarketplaces/strict/blocked（hostPattern/pathPattern） | Hive 只读投影 + admin 源注册 + 分享策略 | 可借鉴策略型 allow/deny（backlog） |
| 供应链安全 | sha 钉提交、archive sha256、拒 loopback、npm 拒 git/路径形式 | 验签 TOFU + 私网拒绝 + guard + 扫描门 | 各有侧重，互为参照 |

## R7.5 可借鉴项（明确落位建议）

1. **【强烈借鉴】`renames` 映射的"形状 + 校验规则"，落 R6 改名语义**：上游源清单（well-known 扩展或 GitHub 源仓内可选文件）可声明 `renames:{old:new|null}`；服务端摄取时采用为**提示**（收件箱 `rename_suspected` 升级为"上游声明改名"高置信），校验规则照搬（append-only、链必须终结于 `null` 或存在的 name、拒环）。**例外**：不作自动迁移、不改 published name（G6）。
2. **【强烈借鉴】`forceRemoveDeletedPlugins` 的"默认保留 + 显式 opt-in 清理"先例**：把"上游消失默认冻结、绝不自动删"写死为默认；若将来加自洁能力，必须是 per-consumer/per-source 显式开关（如 `prune_gone: true`），默认 off。为 G1 提供业界先例背书。
3. **【借鉴】computed version 的源派生兜底**：`github-repo` 源无 version 时，用 commit SHA（或 `v2` 内容锚短式）登记为 `source_revision`（审计/展示/变更检测），**不改** spec 的"缺失版本视为 0.0.0"比较口径——两者并存（比较用 0.0.0，审计用 revision）。
4. **【借鉴】校验器与错误消息纪律**（`claude plugin validate` 风格）：S1 的 zod strict schema 给每个拒绝命名"字段+原因"；照搬其 SSRF 拒绝清单（loopback/link-local/云元数据、http 拒、tarball 域名黑名单）并入 V3。
5. **【借鉴】ref/sha 钉扎用于可复现**：`github-repo` 源支持可选 `ref + pinned_sha`；摄取审计记录解析到的 commit，**已发布版本继续可用**因此有据可查（与"上游删分支不塌供给"的 CC 行为同思路）。
6. **【借鉴】发现/管理面的"被压制候选可见性"UX**：CC 在同名 hooks 冲突时给"哪个副本占名"的错误页说明；对应我们的"败者列表 + 落败原因 + 胜者来源徽标"（design §2.3 已含，以此为体验基准强化 H2 收件箱）。
7. **【可选借鉴】策略型治理（host/pattern allow-deny）**：`strictKnownMarketplaces` 的 `hostPattern/pathPattern` 形态→消费端 `include/exclude` 与将来多机 fleet 的源白名单设计；本期不做，记 backlog。

## R7.6 明确不采纳项（及理由）

| 不采纳 | 理由 |
|---|---|
| 单一手写清单文件（`.claude-plugin/marketplace.json`）作为我们源声明主体 | 与"零改动发现"（well-known）及三类 kind 冲突；要求第三方仓改文件＝逆向 Adoption 阻力；我们已有 source registry + 目录约定 |
| `renames` 的**自动迁移**（改写用户配置/自动装新名） | 违背 G1/G6（消费端永不自动改盘）；跨端 name 还是账本/扫描身份；只采纳形状作提示 |
| `forceRemoveDeletedPlugins` 自动卸载语义 | 同上；且我们已有显式 revoke→withdraw 通道，重复机制有害 |
| plugin 源变体 `command` / `archive` / npm | `command`＝本地执行面（安全）、`archive`/npm＝供应链面对本 change 非必需（我们有 fde2e-node bundle + guard）；npm 官方自己都未实现 marketplace 侧 |
| "无弃用状态"（删条目+renames null） | 与我们审计/lineage/墓碑体系冲突；保留 `deprecated`/`source_gone`/`revoke` 三态 |
| cache/<marketplace>/<plugin>/<version>/ 版本化缓存目录 | 消费端是 Hermes 扫描命名空间（name 键 + 单活目录 + `.archive`）；版本目录会让同名 SKILL.md 成倍出现→Ambiguous 事故面（2026-11-05 实据） |
| `strict`/plugin.json 合并语义、组件字段（hooks/MCP/LSP…） | 概念不适用（技能≠插件） |
| marketplace 内 `settings` 内联 catalog | 属 CC 产品内形态；我们的等价物是 admin 直建草稿（已有路径） |

## R7.7 对 well-known 供给面的影响

- **结论：零强制变更。** well-known（`/.well-known/skills/index.json` + 逐文件）是**开放发现标准**面，CC marketplace 是**产品私有打包**面；本 change 的 §5 设计无需因 CC 改动。
- 三点边缘提示：
  1. **可选增强（非必须）**：index.json 每项除 `name/description/files` 外可加**可选** `version`、`tags`、`license` 字段，对齐 CC 条目的发现字段丰富度（未知字段容忍原则同 CC：客户端应忽略未知键）；
  2. **目录约定已相容**：CC 的 `skills/<name>/SKILL.md` 与"根 SKILL.md 即单技能"两形态，正好覆盖我们的 3 层规则输入形状（摄取时两种都要认，写进 S2 验收）；
  3. **未来桥（backlog 建议，不在本期）**：新增 source kind `claude-marketplace`——`{kind:"claude-marketplace", repo, path?}`：拉 `.claude-plugin/marketplace.json`，对每个条目按插件源（github/git-subdir/relative）取 `skills/**` 作为技能输入集（版本取 computed version 规则）。这样 Anthropic 官方 `claude-plugins-official` 及社区市场（生态已有真实体量：官方 catalog 12+ 插件、社区市场众多）可直接作为技能源被摄取——注意我们摄取的是其中的 **skills 组件**，不是插件本体（安全：不执行其 hooks/命令）。
- 反向（我们**导出**一个 CC marketplace 清单）不建议本期做：我们的 name 是类别树 + 服务端直出，与 CC 的仓库相对路径模型不对齐，硬导出会引入第二份真值。

## R7.8 覆盖度声明（未取得一手证据 / 未覆盖面）

- **未直接取得**：`code.claude.com` 官方页面原文（网络封锁，见 R7.0）；本文档正文引用的是官方文档**镜像存档**（2026-10-19/20 快照）。
- **该快照晚于**：无（距今约 3.5 周），期间官方增量未覆盖；SchemaStore schema 亦滞后（无 `renames`）。
- **本轮未取证页面**（不涉及 R6/R7 结论）："Manage plugins for your organization"、"Plugin dependencies"、"Troubleshoot plugins"、"Install from your shell" 细节。
- **二手参考（仅作旁证，未采信为结论）**：GitHub issues（anthropics/claude-code #13097 `extraKnownMarketplaces` 交互确认/CI 限制；#16870 managed-settings 忽略 bug）——如后续要用"settings 共享市场"模式需复查这两个 issue 的最新状态。

## 来源清单

**R6（仓内）**
1. `/Users/kzf/Development/GitHub/jixoai/fde2e/fde2e-hive-v0/openspec/changes/skills-source-subscription/design.md`（§2/§4/§6）
2. `/Users/kzf/Development/GitHub/jixoai/fde2e/fde2e-hive-v0/openspec/changes/skills-source-subscription/tasks.md`（R6/R7、S1b、S2、C2）
3. `/Users/kzf/Development/GitHub/jixoai/fde2e/fde2e-skills-v0/apps/server/src/db/migrations.ts`
4. `/Users/kzf/Development/GitHub/jixoai/fde2e/fde2e-skills-v0/apps/server/src/lib/skills-repo.ts`
5. `/Users/kzf/Development/GitHub/jixoai/fde2e/fde2e-skills-v0/apps/server/src/modules/sync/index.ts`
6. `/Users/kzf/Development/GitHub/jixoai/fde2e/hermes-agent-plugins/plugins/fde2e_skills/{sync_loop.py,install.py,client.py,config.py}`
7. `/Users/kzf/Development/GitHub/jixoai/fde2e/hermes-agent/agent/skill_utils.py`

**R7（外部；快照/归档均于 2026-11-14 抓取）**
- 官方文档镜像（spybara，快照 2026-10-19/20；"Unofficial archive"）：
  - https://spybara.com/anthropic/claude-code/history/docs/en/2026-10-19-2358..2026-10-20-0659/plugins/marketplace-reference/
  - https://spybara.com/anthropic/claude-code/history/docs/en/2026-10-19-2358..2026-10-20-0659/plugins/create-marketplace/
  - https://spybara.com/anthropic/claude-code/history/docs/en/2026-10-19-2358..2026-10-20-0659/plugins/host-marketplace/
  - https://spybara.com/anthropic/claude-code/history/docs/en/2026-10-19-2358..2026-10-20-0659/plugins/loading/
  - https://spybara.com/anthropic/claude-code/history/docs/en/2026-10-19-2358..2026-10-20-0659/plugins/manifest-reference/
- 一手物证：
  - https://github.com/anthropics/claude-code/blob/main/.claude-plugin/marketplace.json（含 `renames` 实例与 `git-subdir` 源）
  - https://www.schemastore.org/claude-code-marketplace.json（本地副本 `/tmp/r7-research/downloads/schemastore-marketplace.json`）
- 第三方 schema 文档（旁证）：https://claudelint.com/api/schemas/marketplace
- 未能直连（记录）：https://code.claude.com/docs/en/plugins/marketplace-reference（ECONNRESET）；https://raw.githubusercontent.com/...（ECONNRESET）
- 二手（旁证，未采信）：https://github.com/anthropics/claude-code/issues/13097 ；https://github.com/anthropics/claude-code/issues/16870

**本地留档（本次研究中间物，供复核）**
- `/tmp/r7-research/downloads/`（5 个镜像页 HTML + schemastore 与 claudelint 副本）
- `/tmp/r7-research/*.txt`（marketplace-reference / create-marketplace / host-marketplace / loading / manifest-reference / claudelint 六个文本抽取）
