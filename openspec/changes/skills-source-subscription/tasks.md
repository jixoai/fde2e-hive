# Tasks: skills-source-subscription

> 依据 2026-11-14 审计（Hermes Skills Hub / Skills 服务端 / Hive BFF）与社区标准
> （agentskills.io、skills.sh、well-known）。执行顺序：R1–R8 → S1/S1b/S1c/S4/S5 →
> S2/S3 → C1–C3 → H1/H2 → V1–V5；C4（回滚/退役）可选本期；Z2 已闭合（2026-11-14 边界）。

## R. 研究 / Spike（先做，结论回写 design.md）

- [x] R1 well-known 适配器真机对拍：本地 fixture 站（文本 + 一个二进制文件）验证 Hermes
      `well-known` 适配器行为；输出 files 约束清单或最小修复方案（审计 G15）
      **结论（2026-11-14，报告 research/R1R3-well-known-and-native-entry.md）**：
      扁平名 + UTF-8 文本子集内搜索/安装/check/update 全链路可用；**斜杠类别树名不可装**
      （index 推导 + allow_nested 两缺陷，报错误导）；二进制静默转码损坏；index 客户端缓存 1h；
      脏条目致全站归零。对策见 design §5.1：供给面照发规范形态 + R8 fork 最小修复 +
      自有消费不依赖内核适配器。已回写 design.md §5.1。
- [x] R3 Hermes 原生入口可行性：`hermes skills search <well-known host>` 与
      `hermes skills install <SKILL.md URL>` 真机跑通；记录落盘位置/lock 内容/失败原因
      **结论（同上报告）**：`search --source well-known` 与 `install <SKILL.md URL|well-known:…>`
      均跑通；落盘 `$HERMES_HOME/skills/<name>/`；lock `sha256:<16hex>`（本地）/`<64hex>`（scan）；
      重复安装需 `--force`（仍全量下载）；无 revision 探针。已回写 design.md §5.1 第 4 条。
- [x] **R8（新增，R1 结论）**：Hermes fork 最小修复——well-known 适配器 index 推导按
      `BASE_PATH`、放开嵌套名（目录命名策略随修复定）、二进制 guard（宁可失败不静默损坏）；
      F-xxx 标注 + rebase 上游纪律；修后供 S4 验收闭环（本项属内核修复，非新增 source id，
      与 Non-Goals 不冲突）
      **结果（2026-12-07，hermes-agent `458e9035` + `5bec01f1`，F-028）**：
      - index 恒按 `<origin>/.well-known/skills/index.json` 推导，技能名＝BASE_PATH 之后全部段；
        名称逐段 `quote(segment, safe="")`；well-known 专用嵌套校验（全局 `_validate_skill_name`
        未放宽），拒 `..`/绝对/空段/NUL/`%2F` 绕过；
      - 二进制 guard：取原始字节 + 严格 UTF-8/NUL 解码，非法即整包失败（绝不写替换字符）；
      - 安装目录＝`skills/<category...>/<skill>/`（末段 name、前缀 category，与 official 同语义），
        lock/uninstall/check 往返一致；CLI 失败文案优先真实原因；
      - `FORK-CHANGES.md` 已登记 F-028（14 处行内标记）；rebase 到 `85a1caef03` 后复测
        `tests/tools/test_skills_hub.py + tests/hermes_cli/test_skills_hub.py` **162 passed /
        1 skipped**，ruff 全过；
      - **真机走查（非 mock）**：本地 S4 供给面（skills main `021b8bf`）+ Hermes 嵌套名
        `acme/social/x-writer`：search→inspect→install→check(up_to_date)→uninstall 全通；
        落盘与上游字节 sha256 对表一致；父目录 index 请求 **0 次**（修复前必 404）；
        扁平名回归通过。**未随产品镜像发布**（Hermes 内核部署属后续发布）。
- [x] R2 三套哈希锚对拍：同一 fixture 目录分别在 Skills(tarball)、Hermes(installed)、
      skills.sh(lock) 计算；输出对照表、选定口径（建议 v2:）与 CI 常量
      **结论（2026-11-14，报告 research/R2-hash-anchors.md）**：
      ① 裸 `path\0content` 可构造碰撞（实测 T1=T2=`61387398…`），必须加十进制长度前缀；
      ② 选定 v2＝skills.sh `computedHash` 逐字节同构（`path\0len\0content`、UTF-8 字节序、
      文本 CRLF→LF、二进制原样参与、无 mode、完整 64hex），skills.sh 项目锁是唯一纯哈希面可换算；
      ③ **阻断项已裁决（方案 A）**：平台现行 `v2:` 是 manifest 锚——拆 `content_hash=v2` /
      `bundle_hash=m2:` + 一次性重锚迁移；④ 16hex 短锚（Hermes）不可作跨源身份；
      ⑤ 平台 `skill_files TEXT` 装不下二进制 → S2 前置补二进制安全存储；well-known 只给
      文本投影锚 `v2t:`。已回写 design.md §7。
- [x] R4 多源同步资源模型：N 源 notify 线程/进程级单飞注册表扩展；对照 26 profile 空转事故，
      输出线程/请求率/内存预算
      **结论（2026-11-14，报告 research/R4R5-resource-and-github-limits.md）**：
      唯一后台同步面＝插件 `sync_loop.py`；注册表按 `source.id` 分槽，线程数 = N×K、
      上限 2N+2/进程（N≤8 建议、16 硬顶）；天真 26 profile×8 源 ≈416 线程 ≈5.8 核；
      `plugins.isolation=host` 时注册表跨进程失效需守卫；回归锁扩展 `TestMultiProfileSingleton`。
      已回写 design.md §8。
- [x] R5 GitHub 源摄取限额：匿名 60 req/h、tree 截断、3 层遍历请求数；决定 App 凭据与节流策略
      **结论（同上报告）**：本期不上 GitHub App；Tree API `recursive=1` 一拉 + raw 按 SHA 钉住；
      服务级 fine-grained PAT + per-source `auth_ref`；令牌桶 200/1token·s⁻¹；每源 ≤120 REST/轮、
      ≤2000 文件/轮；REST 并发≤2、raw≤4；429/403 按响应头等待，401 不静默转匿名、404 不重试；
      5 连败 degraded + 退避，配额耗尽全局暂停 auto。已回写 design.md §8。
- [x] R6 跨源撤回/删除/改名语义：同名两源并存、源删内容已分发；输出一页决策
      **结论（2026-11-14，报告 research/R6R7-revocation-and-marketplace.md）**：
      判定表四场景×四列 + 全局不变量 G1–G7（不静默删/不静默下架、draft-only、败者保留、
      顺延不扩源、消费端只降源不降技能、名称即身份、完整成功摄取才判 gone）；
      高优地雷：`.conflicts/` 会触发 Ambiguous 拒载 → 改用 `<mount>/.archive/conflicts/`。
      已回写 design.md §10（含 spec 增量草案要点）。
- [x] R7 Claude Code plugin marketplace 源模型补取证（上轮抓取失败；不覆盖需明确标注）
      **结论（同上报告）**：一手页面被网络封锁，基于镜像快照（2026-10-19/20）+ Anthropic catalog
      + SchemaStore 三方交叉（覆盖度声明见报告 §R7.8）；借鉴 renames 形状/「默认保留 + 显式
      opt-in 清理」先例/commit revision/ref 钉扎/校验与 SSRF 清单；不采纳手写清单作源声明主体、
      自动迁移、自动卸载、command/archive/npm 源、版本化缓存目录；well-known 零强制变更（可选
      加 version/tags/license）；backlog 记 `claude-marketplace` kind。已回写 design.md §11。

## S. 服务端根基（fde2e-skills-v0）

- [x] S1 `sources` 对象：migration（id/kind/endpoint/path/ref/auth_ref/trust/import_policy/
      enabled/**group/priority/sync_mode/sync_interval**/last_sync_at/next_sync_at/failure_count/
      degraded/last_error）+ zod strict schema（noPriceFields）+ admin CRUD
      `GET/POST/PATCH/DELETE /admin/api/sources`（仅 admin Bearer；`grant_change` 入账）
      - 验收：未知 kind 拒绝；老库升级幂等；未知字段/价格字段拒绝；401/403 语义；
        group 唯一性/范围校验；sync_interval ≥15m
      **结果（2026-11-14，skills 仓 `b340934`；2026-11-28 经 `b11113a` 并入 `origin/main`）**：迁移 id=9
      `sources-registry`；schema `packages/schema/src/sources.ts`（strict+noPriceFields，
      kind 五类：github-repo/well-known/fde2e-node/skills-sh/url）；admin CRUD +
      `sources-repo.ts`（响应显式构造经 strict 复核，auth_ref 绝不回显，只给 `auth_ref_set`）。
      门：`pnpm -r run check` 3/3、`pnpm -r run test` schema 65/65 + server 314/314 + web 7/7。
      口径裁定：group 允许共享（同级），唯一性＝source.id；`sync_interval` 单位分钟（≥15）；
      私网 endpoint 拦截落 S3 抓取路径 + V3（S1 只拦 userinfo/空白）。
      **复核（2026-12-06）**：代码/测试完成，但生产 skills 镜像仍 `20261113-003646`、
      DB `user_version=8`，`sources` 表未上线；私网 endpoint 待 S3/V3。
- [x] S1b **优先级解析器**：group 升序 → 组内 semver → published_at → source.id 兜底；
      输出胜者 + 败者原因，写 `source_resolution` 审计；`?source=<id>` 可显式读败者
      - 验收：四条 spec scenario（组间优先/组内版本/组内时间/字典序兜底）全绿；
        共享测试向量供消费端复用
      - 前置（design §2.5）：迁移 id=10 `source_candidates`（候选元数据）+
        events CHECK 扩三类（source_sync/skill_ingest/source_resolution，重建表保触发器）
      **结果（2026-12-06 复核，skills 仓 `1addce7`，已在 `origin/main` `b11113a`）**：
      migration id=10 `source_candidates` + events 11 类 CHECK；`source-resolution.ts` /
      `source-candidates-repo.ts`；`source_resolution` 审计；`sources-vectors.ts` 16 条
      共享向量；定向测试 53/53、schema 向量 83/83、全量 server 367/367 + schema 148/148 +
      web 7/7 通过。生产未部署（DB v8）；`?source=<id>` 目前只返回候选元数据/原因，
      败者内容读取依赖 S2 的 `source_candidate_files`。
- [x] S1c **调度器**：manual/auto 双模式共用摄取；同源幂等锁（至多一个 running）；
      指数退避 1m→2m→…→interval；连续 5 次 degraded；进程重启从 DB 恢复
      - 验收：mock 时钟测退避序列；并发触发只有一个执行；重启后 next_sync_at 不丢
      - 前置（R5）：全局令牌桶（200 容量/1 token·s⁻¹，余量以响应头为准）+ 每源预算
        （≤120 REST/轮、≤6 轮/h、≤2000 文件/轮）；429/403 按响应头等待封顶 5–15min；
        401 标 `credential_invalid` 不转匿名；404 不重试
      **前置进展（2026-12-06，skills 仓 `723a878` + `94ead66`）**：R5 可复用模块已交付
      `apps/server/src/lib/source-ingest-budget.ts`（全局令牌桶/每源预算/响应分类），
      39 用例 + server 406/406 + tsc 通过；主配额 reset 优先于 Retry-After 已按 design §5.5
      修正。
      **调度器外壳进展（2026-12-06，skills 仓 `b40686c`）**：`SourceSyncScheduler` +
      store 接口/内存/SQLite 适配 + R5 budget gate 已交付；manual/auto 共用、租约单飞、
      1m→2m→…→interval 退避、连续 5 次 degraded、重启从 DB 恢复、错误脱敏；
      新增 49 例，server 455/455 + tsc 通过。
      **接线结果（2026-12-07，skills 仓 `cc8a70f` + `021b8bf`）**：
      `source-ingest-dispatch.ts` 三 kind 分派（github-repo/well-known/fde2e-node；
      skills-sh/url 显式失败不假装成功），disabled/部分失败按失败退避；`auth_ref`
      解析 `env:`/`file:`/`secret:`（GitHub PAT；fde2e-node 与私有 well-known 为 Basic，
      `vault:` 明确未实现），服务级 `SKILLS_GITHUB_TOKEN` 兜底且 per-source 优先；
      `POST /admin/api/sources/:id/sync`（admin Bearer；`force` 在租约内原子清零
      退避/降级，不绕过单飞）；`index.ts` listen 后启动 auto 循环
      （`SKILLS_SYNC_AUTO=0` 只关 auto），SIGINT/SIGTERM 幂等 stop。
      新增 34 例，server 601/601 + `pnpm -r run check` 3/3。三条验收：退避
      1m/2m/4m/8m/16m 封顶；并发 POST 只调用一次 ingest（恰一个 coalesced）；重启后
      next_sync_at/failure_count 从 DB 续跑。
- [x] S2 摄取核（GitHub repo 型）：列 `<path>` 下 SKILL.md（社区 3 层规则）→ v2 锚 →
      name+hash diff → 新内容建 draft（lineage.origin_peer/distilled_from/metadata.source）→
      published 内容变更生成新 draft；删除标记 `source_gone`；扫描门 critical 停留 draft
      - 验收：连续两次运行零变更；改名检测；fixture 仓真跑（网络外逻辑不 mock）
      - 前置（R2 §7.3）：**二进制安全存储**（`skill_files.content` 现为 TEXT/UTF-8 → 改
        BLOB 或编码列），否则含二进制源丢字节、跨端锚不一致；G7：仅完整成功摄取才判 gone
      - 形态（R7）：`<path>/<name>/SKILL.md` 与「根 SKILL.md 即单技能」两种都要认
      **结果（2026-12-06，skills 仓 `f96ec7f`；前置 `4592b50`）**：migration id=11 字节安全存储 +
      id=12 `source_candidate_files` + `metadata_json`；`github-client.ts`（ref 解析→commit 钉扎→
      Tree/raw/Contents 回退，401 不转匿名、token 不入错误）；`source-github-ingest.ts`
      （3 层规则/根单技能、v2 字节锚、name+hash diff、draft-only、完整成功才 gone、
      rename_suspected、scanner critical 停留 draft、discover-only）；
      `source-candidate-files-repo.ts` 字节读写。28 例，server 513/513 + tsc 通过。
      **边界**：local HTTP fixture 验证，未连真实 GitHub；未接 S1c 调度/HTTP 触发；
      生产未部署（DB v8）。
- [x] S3 摄取核（well-known / fde2e-node 型）：读 `/.well-known/skills/index.json` 或
      `sync/manifest`+`bundle`；Basic 凭据只存 secret 引用；统一换算 v2 锚
      - 验收：本地 fixture 两路径各跑通；响应/日志/DB 无明文凭据
      **结果（2026-12-06，skills 仓 `fb7bc07`）**：`source-well-known-ingest.ts` /
      `source-fde2e-node-ingest.ts` / 共享 `source-http.ts`（SSRF 字面量守卫、Basic 唯一
      编码点、URL/secret 脱敏）/ `tarball-extract.ts`（路径/大小/文件数/炸弹守卫）/
      `source-candidate-ingest.ts`；well-known 首建/二次/变更/gone/非法 UTF-8 拒绝；
      fde2e-node manifest 验签三态、bundle 锚 fail-closed、撤回优先；Basic 凭据全库
      逐表零泄漏断言。新增 39 例，server 552/552 + tsc。**未接线**：S4 供给面、
      S1c 调度/HTTP 触发；生产未部署。
- [x] S4 供给面 well-known：`GET /.well-known/skills/index.json` + `/<name>/SKILL.md` +
      `/<name>/<file>`；仅 published 未撤回；files 限 UTF-8 文本且必含 SKILL.md；限速；
      Cache-Control 明确
      - 验收：schema 合规；Hermes well-known 能发现并安装 ≥1 个测试技能（嵌套名依赖 R8 的 fork
        修复）；draft/revoked 不可见
      - 投影锚（R2 §7.3）：well-known 只承载文本子集，索引给独立投影锚 `v2t:`（绝不冒充完整
        `v2:`）；可选加 `version/tags/license` 字段（客户端忽略未知键）
      **结果（2026-12-07，skills 仓 `c3c7b42`）**：`well-known-supply.ts`（纯数据面：仅
      `status='published' AND revoked_at IS NULL`、文本子集严格 UTF-8/无 NUL/≤2MB/URL 可寻址、
      必含 SKILL.md、`v2t:` 投影锚）+ `modules/well-known/index.ts`（索引 30/min/IP、文件
      300/min/IP，429 带 Retry-After；`Cache-Control: public, max-age=300` + `Vary: Host` +
      nosniff + ETag/304；路径穿越与 `%2e/%2f/%5c/%00` 双重编码拒绝；最长已发布名前缀消歧）。
      测试 15 例，server 567/567 + `pnpm -r run check` 3/3。Hermes 真机（本地 fixture +
      隔离 HERMES_HOME）：search/install/check/update **扁平名全链路可用**；嵌套名 install 仍
      被 Hermes `allow_nested` 拒绝（R8 fork 未修，报错误导为 stale index——已知缺陷，不阻塞本项
      验收）；draft/revoked 索引与文件面均 404 已断言。**R8 修复后（2026-12-07，
      hermes main `5bec01f1`）嵌套名真机已通过**（search/inspect/install/check/uninstall）。
      **未接线**：S1c 调度/HTTP 触发、生产部署（DB v8）仍待（S1c 已于同日接线，见下）。
- [x] S5 锚单源：文档化三套算法映射；提供三来源 → v2 换算脚本；CI 对拍向量
      - 验收：同一 fixture 三路径同 hash；截断 16hex 明确不可作跨源身份
      - 前置（R2 §7.2 方案 A）：`content_hash=v2` / `bundle_hash=m2:` 拆分 + 一次性重锚迁移
        （`manifest_version`+1、账本加 `hash_kind` 时代标注、消费端 dual-read）；
        换算脚本输入＝目录或 bundle（哈希字符串不可逆）
      - CI 向量（R2 §8）：V1 跨语言 manifest 常量（改前缀不改值）、V2 主 fixture（含二进制）、
        V3 CRLF 归一、V4 消歧（防裸拼接回退）、V5 skills.sh 官方三向量、V6 短锚不可扩展
      **结果（2026-12-07，skills 仓 `6f0fd7c`；主体 `8576b84` + 补洞 `30080b2`，rebase 到
      `021b8bf`）**：
      - `tarball.ts` 双算法单源：`bundle_hash=m2:`（原 manifest 锚值不变只换前缀）/
        `content_hash=v2:`（skills.sh 逐字节同构：UTF-8 字节序、`path\0len\0content`、
        无 NUL 文本 CRLF→LF、二进制原样、mode 不参与）；fileset 排除面（`metadata.json`/
        `.fde2e-install.json`/`.git`/`__pycache__`/`__pypackages__`）只属 v2，收敛在
        `contentHashOfBytes` 算法入口（DB/摄取/目录/脚本同一口径），m2 照收；
      - migration 13（`bundle_hash` 回填旧值、`events.hash_kind` legacy/v2、版本键 pending）
        + migration 14（排除面修正后强制重锚一次）；启动 `makeCtx` → `ensureHashAnchors`
        全量重算/幂等修复/形态终检，fail-closed（字节不可读、缺 SKILL.md、混合时代拒启）；
        `manifest_version` 仅在实际变化时 +1；历史事件不回写；
      - `scripts/hash-anchors.mjs`：dir / tar.gz bundle / skills.sh 项目锁三输入实算；
        拒绝哈希串换算与 16hex 短锚；bundle 缺根级 SKILL.md 退出码 3；
      - 服务面：sync manifest 两锚同出，bundle 寻址 `m2:`/裸 hex→bundle_hash、`v2:`→
        content_hash（缓存按 bundle_hash 命名，旧缓存文件免改名）；公开卡/管理卡/MCP
        同时暴露两锚；fde2e-node 供方协议新增可选 `bundle_hash`（双锚声明须两轴自洽）。
      - 测试：合并后 server **689/689**（47 文件；S5 净增 88 例）+ schema 148/148 +
        `pnpm -r run check` 3/3；V1–V6 常量全绿，新增 V7 排除面（v2 同 / m2 异）与
        「字节入口 == 目录入口」、迁移 14 纠正存量旧口径、活体脚本证据。
      - **v2t 裁决**：well-known 投影锚改为 v2 同族算法（文本子集输入，前缀 `v2t:`），
        不再借用 m2 聚合；S4 已交付的 `projection_hash` 值会变——S4 未部署、无存量
        消费端缓存，属预期内一次性变化。
      - **部署前置（重要）**：`fde2e_skills` 旧消费端按 manifest 锚校验、裸 hex 拉 bundle，
        新 manifest 下会全量失败；C 组 dual-read（插件）完成并发布前**不得上线 skills 生产**。
        迁移 14 会让部署后首启做一次全量重锚，含排除文件的技能 `content_hash` 变一次
        （消费端重拉一次），无排除文件零写入。

- [ ] S6 账本/审计：新增 `source_sync`、`skill_ingest`（含 source_id、counts、error），
      append-only 触发器沿用；Hive 可投影
      - 验收：事件不可改删；失败同步有 error 记录且不阻塞下次
      - 注意：events 表 `event_type` 是 CHECK 封闭集 → 迁移需重建表或单列新表；
        另需 `source_resolution`（解析胜负）与 `hash_kind` 时代字段

## C. 消费端（hermes-agent-plugins）

- [ ] C1 多源配置：`sources[]`（id/base_url/cred_env/mode/include/exclude/trust_label）；
      旧单源配置兼容为 `sources[0]`
      - 验收：两 fake 节点并行；单源 401/500 不影响另一源；既有单源回归
- [ ] C2 独立状态：每源 marker 命名空间、版本/失败退避、realtime notify 每源一线程上限
      （进程级单飞）；同名跨源默认保留已有 + 显式告警
      - 验收：冲突可见；源故障隔离；26 profile 类空转不复发
      - 前置（R4）：注册表**按 source.id 分槽**（仍挂 `threading` 模块属性），线程数 = N×K、
        上限 2N+2/进程（N≤8 默认、16 硬顶）；扩展 `TestMultiProfileSingleton` 为
        「N 源 × reload 副本」回归锁；`plugins.isolation=host` 时跨进程失效需守卫
      - 冲突落位（R6）：败者/冲突副本放 `<mount>/.archive/conflicts/<source-id>/`
        （不得用 `.conflicts/`，会触发 Ambiguous 拒载）；顺延不扩源（G4）写进验收用例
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
