# Design: skills-source-subscription

## 1. 决策记录（Owner 2026-11-14）

| 问题 | 决策 |
|---|---|
| 订阅节奏 | **两种都做**：手动 `sync` 与计划自动同步并存；自动同步只是触发方式，不改变「摄取产物一律 draft」 |
| 跨源同名/优先级 | **分组（group）+ 组内同级 + 组间有序**；组内先比版本号再比发布时间；组间按 group.order 顺序 |
| 存量源验签迁移 | 由实现方决策：新源强制验签；存量源给一个版本的告警期（`verify_mode=warn` → 默认 `enforce`） |
| 自定义域名（endpoint-unify P5） | 不并入本期；继续单列，列入 backlog |
| Skills Agent ③④ 退役 | 不并入本期；单独小 change |

## 2. 源优先级模型（本次核心）

### 2.1 结构

```yaml
sources:
  - id: acme-official
    kind: github-repo
    endpoint: github.com/acme/skills
    path: skills/
    group: 10            # 小者优先；同 group = 同级
    priority: 0          # 同 group 内显式排序（可选，默认 0）
    enabled: true
    sync:
      mode: auto         # auto | manual
      interval: 6h       # auto 时的最小间隔
```

### 2.2 解析规则（决定性顺序）

对某个技能名，若多个源同时提供，按以下**严格顺序**选出胜者：

1. **组间**：`source.group` 升序（小者优先）。不同组之间**只**比 group，不再看版本/时间。
2. **组内同级**：同 group 内，所有源视为**同级**，按以下比较：
   1. **版本号**：semver 语义比较（`1.10.0 > 1.9.0`；缺失版本视为 `0.0.0`；预发布版低于同号正式版）。
   2. **发布时间**：版本相同则比源侧发布时间 `published_at`（新者优先）。
   3. **稳定兜底**：仍相同则按 `source.id` 字典序（保证确定性、不随机抖动），并记录一条 `tie_break` 审计。
3. `enabled=false` 或 `mode=discover-only` 的源**不参与**胜出，只出现在发现面/搜索结果中。
4. `source_gone` 的技能不参与胜出；若胜者被标记 gone，则顺延到下一候选并在收件箱提示。

### 2.3 冲突可见性

- 每次解析出多候选时，写入 `source_resolution` 审计（技能名、候选源+版本、胜者、败者原因）。
- 败者**不被删除**：其内容仍可通过显式 `?source=<id>` 读取（用于排查与回滚）。
- UI：技能详情显示「来自 acme-official（组 10，v1.4.2）」，并列出被压制的同级候选。

### 2.4 分组不是信任等级

`group` 只表达「谁优先」，不表达安全。信任仍由 `trust`（builtin/trusted/community）+ 扫描门
决定；低 group 的源也不能绕过扫描门。

### 2.5 候选存储模型（S1b/S2 前置，2026-11-14 编排补充）

现有 `skills`（name 唯一）是「已发布/在审」的服务副本；多源候选必须独立表，避免改既有唯一键：

- `source_candidates`：id（`<source_id>:<skill_name>`）、skill_name、source_id、version、
  published_at、content_hash(v2)、bundle_hash(m2)、status(`draft|published|gone`)、
  lineage_json、first_seen_at/last_seen_at、created_at/updated_at；UNIQUE(source_id, skill_name)。
- `source_candidate_files`（S2 落内容）：candidate_id、path、content **BLOB**（二进制安全）、
  PRIMARY KEY(candidate_id, path)——候选侧先于服务侧支持二进制。
- 解析（S1b）只读候选元数据 + 源配置：候选须满足「源 enabled、`import_policy=draft-only`、
  候选 status=published」，再按 §2.2 顺序选出胜者。
- 发布（既有治理流程）把胜者候选内容写入 `skills`/`skill_files`（服务副本）；败者候选保留，
  `?source=<id>` 显式读（排查/回滚）。
- 删除传播 = 候选 status→`gone`（G1/G7），绝不触 `skills`。
- 解析结果写 `source_resolution` 账本（候选集、胜者、每个败者的落败原因 code）。

## 3. 订阅节奏

| 模式 | 触发 | 语义 |
|---|---|---|
| `manual` | `POST /admin/api/sources/{id}/sync` 或 CLI/admin UI 手动点 | 立即执行一次；返回 job id |
| `auto` | 服务端调度器按 `interval`（最小 15m，默认 6h）触发 | 同一源同一时刻最多一个 running job（幂等锁） |

- 两种模式共用同一 `ingest(source)` 实现，产出完全相同（draft-only + 审计）。
- 自动同步失败**不重试风暴**：指数退避 1m → 2m → 4m → … 上限 `interval`；连续 5 次失败置
  `source.degraded=true` 并在收件箱可见，但**不阻塞**其它源。
- 手动同步可强制忽略退避（`?force=true`），用于排障。
- 调度状态持久化在 `sources.last_sync_at/last_error/next_sync_at/failure_count`，进程重启后从 DB 恢复。

## 4. 摄取流水线

```
source → fetch index/list
       → per skill: fetch SKILL.md + files
       → guard(路径穿越/大小/文件数/二进制)
       → 计算 v2:<64hex> 内容锚
       → 查既有 skills(name)
       → diff: new / same / version-bump / content-change / source-gone
       → draft(s) + lineage{origin_peer,distilled_from,chain}
       → 扫描门（critical 停留 draft）
       → 审计 source_sync + skill_ingest
```

- **draft-only**：任何上游变化都不直接改 `published`；发布仍走人工/治理流程。
- **幂等**：同一内容重复摄取不产生新 draft（`name + content_hash` 命中即跳过并记 `same`）。
- **删除传播**：上游消失 → `source_gone` 标记 + 收件箱条目；已发布版本继续可用，直至人工下架。

## 5. 供给面：well-known

`GET /.well-known/skills/index.json`

```json
{ "skills": [ { "name": "acme/social/x-writer", "description": "…", "files": ["SKILL.md", "references/a.md"] } ] }
```

- 仅 `published` 且未撤回；`files` 只列 UTF-8 文本（二进制资产不进 well-known，走 bundle 下载）。
- `Cache-Control: public, max-age=300`；无凭据；限速按 IP。
- 逐文件：`/.well-known/skills/<name>/SKILL.md`、`/.well-known/skills/<name>/<file>`。

### 5.1 实测约束与对策（R1/R3，2026-11-14；报告 `research/R1R3-well-known-and-native-entry.md`）

真机对拍（隔离 `HERMES_HOME` + 13 站 fixture）：扁平名 + UTF-8 文本子集内，
Hermes `search --source well-known` 与 `install`（`<SKILL.md URL>` 或 well-known 引用）全链路可用；
**但生产技能名是类别树（如 `xiaohongshu/xhs-architecture-design`），斜杠名在现行 Hermes
「可发现不可安装」**（index 路径按父目录推导 → 404；`allow_nested=False` 拒斜杠；报错误导为
"stale index entry"）。另：二进制会被静默转码损坏（256B→466B、106×U+FFFD、rc=0）；
index 客户端缓存 1h 且忽略 `Cache-Control`；index 数组混非对象条目会让全站搜索静默归零。

对策（本 change 内落实）：

1. **供给面照发规范形态**：`name` 用规范类别树原样；`files` 显式排除二进制（白名单文本）；
   条目必须是严格对象（不容忍脏条目）；`Cache-Control` 照发（服务标准客户端）。
2. **Hermes 侧对齐走 fork 最小修复**（新任务 R8）：well-known 适配器两缺陷
   （index 推导按 `BASE_PATH`、放开嵌套名）＋二进制 guard（宁可失败不静默损坏），
   F-xxx 标注并遵 rebase 上游纪律。修完 S4 验收「Hermes well-known 能发现并安装 ≥1 个
   测试技能」可在 fork 构建上闭环；上游用户对嵌套名的兼容作为上游 issue 跟踪。
3. **我们自己的消费不依赖内核适配器**：C 组插件自带抓取/安装路径（§6），只看本 §5 契约；
   `v2t:` 投影锚只对文本子集承诺（§7.3）。
4. 安装落点与 lock（R3 实测）：`$HERMES_HOME/skills/<name>/`；lock 为 `sha256:<16hex>`
   （本地）/`sha256:<64hex>`（scan）；升级为全量重下载比对（无 revision 探针）——
   C 组设计按「每次变更全量、以 marker 短路未变更」处理，不假设增量探测。

## 6. 消费端（Hermes 插件）

- `sources[]` 配置，每源 `id/base_url/cred_env/mode/group/include/exclude/verify_mode`。
- 同一套 group/version/time 解析规则在客户端**复刻**（共享测试向量），保证「服务端选谁」与
  「客户端装谁」一致。
- marker 命名空间按 `source.id`，互不覆盖；同名跨源冲突按 §2.2 选胜者，败者保留在
  `<mount>/.archive/conflicts/<source-id>/` 供人工取用（**不得**用 `.conflicts/`：
  Hermes 扫描器的 `EXCLUDED_SKILL_DIRS` 不含它，rglob 会把副本当同名技能 →
  `Ambiguous skill name` 拒载，2026-11-05 事故同根；`.archive` 任一层的目录整棵剪枝）。
- 验签：`/api/node-info` 公钥 TOFU；`verify_mode=enforce` 失败即拒绝落盘。

## 7. 哈希锚（R2 对拍修订，2026-11-14）

### 7.1 统一内容锚 `v2:`（skills.sh 同构，逐字节）

```
v2 = "v2:" + lowercase_hex( SHA-256( stream ) )

fileset：
  - 技能根目录下所有普通文件（相对 POSIX 路径，UTF-8/NFC；无 "./"、无 ".."、无 NUL）
  - 排除文件名：metadata.json、.fde2e-install.json
  - 排除目录（任一层）：.git、__pycache__、__pypackages__
  - 符号链接解析为根内目标；broken/循环/逃出根 → 摄取拒绝

sort：按 path 的 UTF-8 字节升序（非 locale、非 UTF-16 code unit）

stream：for each file in sorted order
  content = raw bytes
  if 0x00 ∉ content and b"\r\n" ∈ content: content = content.replace(b"\r\n", b"\n")  # 仅文本
  feed  path_utf8 || 0x00 || ascii_decimal(len(content)) || 0x00 || content

- mode 不参与（跨传输稳定；mode 属 bundle 身份，见 §7.2）；
- 二进制原样参与（不按扩展名过滤）；
- 空集 = v2:e3b0c442…b855；非法技能由摄取门另行断言（必须含根级 SKILL.md）。
```

**为什么是这套**（R2 实测）：设计原稿的裸 `path\0content` 可构造两棵不同文件树同 hash
（fixture T1/T2 = `61387398…`），必须加**十进制长度前缀**；长度前缀版本与 skills.sh
项目锁 `computedHash` **逐字节同构**，于是 `skills.sh lock → v2` 是唯一「纯哈希面」可换算
路径（无需下载文件）。上游 pin：`vercel-labs/skills@b716f9dc`（2026-11-12）。

**截断 16hex 不可作跨源身份**：Hermes 的 `sha256:<16hex>` 是本地缓存键；它既不是 v2 的
前缀（CRLF 场景前缀关系断裂），64 bit 生日界 ~2^32。任何用它做跨源判等的路径必须报错。

### 7.2 前缀冲突与迁移（阻断项已裁决：方案 A）

R2 发现：平台**现行生产**的 `v2:` 是另一套算法（manifest 锚：`[{path,mode,sha256}]` 排序
JSON 的 SHA-256，用于 DB/sync manifest/bundle 文件名/marker）。同前缀两算法必须先拆开：

- `content_hash = v2:`（§7.1，跨源内容身份）；
- `bundle_hash = m2:`（现行 manifest 锚；值＝今天的 content_hash，跨语言向量原样保留）；
- DB 迁移：新增 `bundle_hash` 列回填旧值 → 全量重算 `content_hash` 为新 v2（沿用
  `rehash-content-hash.mjs` 模式）→ `manifest_version` +1；sync manifest 同时暴露两者；
- 账本 append-only：历史事件不回写（加 `hash_kind` 字段标注时代边界）；
- 消费端：marker 双值 dual-read，过渡期会触发一次预期内的「更新」（release note 说明）。

### 7.3 二进制现实约束（S2 前置）

平台 `skill_files.content` 当前是 `TEXT` 且导入按 UTF-8 读——**装不下二进制**。
若 v2 含二进制（本设计选择），S2 MUST 先改二进制安全存储（BLOB/编码列或 bundle sidecar），
否则 GitHub 源含二进制时摄取会丢字节、且与 Hermes/skills.sh 对同一技能算不出同锚。
well-known 面（Hermes 适配器只 `_fetch_text`，二进制必失败）只承载**文本投影**：
well-known 索引给独立投影锚 `v2t:`（文本子集算法），**绝不冒充完整 `v2:`**；完整 v2 只在
bundle/sync 面承诺。

### 7.4 对拍与 CI 向量

- 三系统对拍表、消歧向量、CRLF 向量、skills.sh 官方三向量：见任务 R2 报告
  （`research/R2-hash-anchors.md` §4/§8；落地时把 fixture 与期望值固化进
  `fde2e-skills-v0` 测试与 CI 常量）。
- S5 的「三来源换算脚本」输入必须是**目录或 bundle**（不能是哈希字符串）：只有
  skills.sh 项目锁可直接 `v2:` + computedHash，其余都要重算。

## 8. 资源与限额（R4/R5 修订，2026-11-14）

- **消费端多源单飞（R4）**：唯一后台同步面＝插件 `fde2e_skills/sync_loop.py`；现有注册表
  挂 `threading` 模块属性但只有单源槽。多源必须按 `source.id` 分槽：
  线程数 = N×K（realtime 2、duration 1），上限 **2N+2/进程**；建议 N≤8 默认、硬上限 16。
  天真实现（26 profile × 8 源）≈416 线程 ≈5.8 核（对照 26-profile 事故实测外推），
  必须避免；回归锁扩展现有 `TestMultiProfileSingleton` 到「N 源 × reload 副本」。
  注意 `plugins.isolation=host` 时注册表跨进程失效，需守卫。
- **GitHub 摄取（R5）**：本期不上 GitHub App。服务级 fine-grained PAT（只读公开仓）＋
  per-source `auth_ref`（私有源），匿名仅兜底；算法＝Tree API `recursive=1` 一拉＋
  `raw.githubusercontent.com` 按 tree SHA 钉住逐文件，稳态 1–2 REST/源/轮。
  令牌桶容量 200、1 token/s（余量以响应头为准）；每源预算 ≤120 REST/轮、≤6 轮/h、
  ≤200 文件/技能、≤2000 文件/轮；REST 并发 ≤2、raw 并发 ≤4、≤10 req/s。
  降级：429/403-limit 按 `retry-after`/`x-ratelimit-reset` 等待（封顶 5–15min）；
  401 不静默转匿名（标 `credential_invalid`）；404 不轮询重试；5 连败 → degraded + 退避；
  配额耗尽全局暂停 auto，恢复后续跑，绝不碰 published（draft-only）。
- 对照实现：Hermes 内核 `tools/skills_hub_github.py` 的 auth 链/tree 缓存/raw 回退可镜像。

## 9. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 自动同步打爆 GitHub 限额（匿名 60 req/h） | 全局令牌桶 + 每源请求预算 + 索引缓存 TTL；超限退避并标记 degraded（§8 参数） |
| 源被冒充 | manifest 验签 + TOFU pin；新源默认 enforce |
| 摄取把脏内容带进 published | draft-only + 扫描门 + 人工发布 |
| 同名多源互相覆盖 | group/version/time 确定性规则 + 冲突审计 + 败者保留 |
| 二进制文件破坏 well-known | well-known 只投影文本 + `v2t:` 投影锚；二进制走 bundle |
| v2 同前缀两算法（存量数据语义漂移） | §7.2 方案 A：content_hash/bundle_hash 拆分 + 一次性重锚迁移 |
| 多源同步线程放大（26-profile 事故复发） | §8：按 source.id 分槽的进程级单飞注册表 + 回归锁 |

## 10. 跨源消失 / 更名 / 删除语义（R6 判定表，2026-11-14）

**全局不变量**（每条都是验收断言）：

- **G1 不静默删/不静默下架**：服务端「上游消失」只产生标记（`source_gone`/`orphaned`），
  published 内容与账本保留；消费端只产生报告，磁盘分毫不动。
- **G2 draft-only**：摄取产物一律 draft；替换 published 只能人工。
- **G3 败者保留**：非胜者内容不删，可经 `?source=<id>` 显式读取。
- **G4 顺延不扩源**：顺延只在**已注册且 enabled** 的源内发生；绝不自动注册/订阅新源。
- **G5 消费端三分处置**：保留（默认）+ 告警（必做）+ 降级（**只降源与状态展示**：
  退避/degraded/stale；不卸载、不禁用技能、不换源、不装新名）。
- **G6 名称即身份**：改名 = 旧名 tombstone + 新名新条目；不自动迁移（消费端迁移 opt-in）。
- **G7 gone 判定前置**：只有**一次完整成功的摄取**才允许判 gone；失败轮次（截断/网络失败）
  绝不置 gone。

**场景裁决**（细节见 R6 报告 `research/R6R7-revocation-and-marketplace.md` §R6.1–R6.4）：

| 场景 | 服务端 | 消费端 |
|---|---|---|
| 胜者源删技能、有替补 B | 标 gone → 顺延 B（published）→ 供给面 hash 切换 | 走 `update`：下载/验签/原子装；本地自有修改 `local_kept`（保留+告警）；未订阅 B → 不加源（orphan 告警） |
| 胜者源删技能、无替补 | 供给**冻结** last_published（`orphaned` 标记），不从索引摘除 | 零动作；若日后人工 revoke → `withdraw` 桶（保留+log） |
| 替补只有 draft | 继续冻结 A 版，收件箱给「发布 B」动作 | 无感知（draft 不下发） |
| 源改名 | 旧名同 gone 路径；新名 new draft；`content_hash` 相同→`rename_suspected` 提示（仅提示） | 旧名保留 + rename 提示；opt-in 迁移命令（装新→验 hash→旧名归档） |
| 同源内容变更 | 新 draft（同源同名只留一个 active，旧 draft supersede）；published 不动；扫描门 critical 停留 draft | 发布前零感知；发布后走 `update` |
| 源禁用 / 删除 | 禁用＝退解析/发现面，独占冻结、共享顺延；删除＝`?policy=keep`（默认，同禁用供给连续性）或 `retire`（显式批量 revoke 走账本+manifest revoked[]) | 只保留+告警；本地 `sources[]` 删除是本地动作，已装副本一律保留 |

**实现要点**：

- `source_gone`（自动、可逆：上游回来重走 draft）≠ `revoke`（人工、不可逆墓碑）≠
  `deprecated`；三者互不隐式转化。
- manifest 兼容扩展：条目可选 `source`（胜者 source.id）与 `orphaned:true`；旧消费端忽略。
- 收件箱防风暴：去重键 `(name,kind,source_id,hash)`；同 key 保留一条 active；「已处理」后
  同 key 不复现（除非 hash 再变）；单轮 cap ≤50 条，超出折叠计数。
- `published_at` 缺失兜底：GitHub 源用 commit 时间；well-known 用首次摄取时间
  （只在审计显示，不参与跨源判等——避免抖动）；版本缺失仍比较用 `0.0.0`。
- 上游清单可选 `renames:{old:new|null}`（R7 形状借鉴）：采用为高置信提示；校验 append-only、
  链必须终结于 null 或存在的 name、拒环；**不自动迁移**。

## 11. Claude Code marketplace 取证结论（R7，2026-11-14）

一手页面被网络封锁，报告基于官方网站镜像快照（2026-10-19/20）＋ Anthropic catalog ＋
SchemaStore 三方交叉；覆盖度声明见报告 §R7.8。

- **借鉴**：`renames` 的形状与校验规则（仅作提示，见 §10）；「默认保留 + 显式 opt-in 清理」
  先例（为 G1 背书）；无版本时 commit SHA 作 `source_revision`（审计用，不改 `0.0.0` 比较口径）；
  ref/sha 钉扎；校验错误消息纪律与 SSRF 拒绝清单并入 V3。
- **不采纳**：手写清单文件作为源声明主体；renames 自动迁移；自动卸载；
  `command`/`archive`/npm 插件源；版本化缓存目录（同名 SKILL.md 成倍 → Ambiguous 事故面）；
  settings 内联 catalog。
- **well-known 供给面零强制变更**；可选增强：index.json 条目可加可选 `version/tags/license`
  （客户端忽略未知键）。
- **Backlog（不在本期）**：新增 source kind `claude-marketplace`（拉
  `.claude-plugin/marketplace.json`，只摄取其中 skills 组件，不执行 hooks/命令）。
