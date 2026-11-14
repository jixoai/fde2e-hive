# R2 报告：三套哈希锚对拍与统一 `v2:<64hex>` 口径

> change：`skills-source-subscription`（`/Users/kzf/Development/GitHub/jixoai/fde2e/fde2e-hive-v0/openspec/changes/skills-source-subscription/`）
> 任务：R2「同一 fixture 技能目录分别在 Skills(tarball)、Hermes(installed)、skills.sh(lock) 计算内容锚；输出对照表、选定口径与 CI 常量」。
> 执行：研究子代理，只读研究；所有写入仅限 `/tmp/r2-hash/` 与 `/tmp/r2-fixture/`；未修改任何仓库（三个相关仓 `git status --porcelain` 为空；主仓的既有改动与本报告无关）。未启动任何常驻进程。
> 日期：2026-11-14。

---

## 0. 结论速览（先看这里）

1. **三套系统现在是三种不同算法，互相之间不是「前缀/截断」关系**：
   - **Skills 平台**：`v2:<64hex>` = **manifest 锚**——`[{path, mode, sha256}]` 排序后的紧凑 JSON 再做 SHA-256（`tarball.ts:61-73`）。**现行实现与契约已是 v2**（schema、sync、marker、bundle 文件名均带 `v2:`；node/python 双侧对拍，跨语言常量 `v2:8fa780…37d7`；存量库由 `rehash-content-hash.mjs` 幂等迁移——生产库是否已全量重锚以运维面为准）。
   - **Hermes**：`sha256:<16hex>` = 按相对路径排序的 `path\0content` 流 SHA-256 的**前 16 hex**（`skills_guard.py:763-784`；`skills_hub_install.py:227-245`）。**仅本地缓存/更新比对键**，不是内容地址。
   - **skills.sh**：`computedHash`（`skills-lock.json` v2）= 按路径 UTF-8 字节排序的 `path\0len\0content` 流 SHA-256，文本文件 CRLF→LF，**完整 64 hex**（`src/skill-hash.ts:33-61`；README:87-106）。其全局锁 v3 的 `skillFolderHash` 是 **GitHub tree SHA（SHA-1）**，第三种东西。
2. **设计文档 §7 的写法（`path\0content` 排序整体 SHA-256）有三个缺陷**：缺长度前缀（可构造两棵不同目录树同 hash，已实测）、二进制参与未定义、且与平台**已上线**的 `v2:` 定义冲突（同前缀两种算法）。
3. **R2 选定口径（推荐）**：`v2:` = **skills.sh `computedHash` 的逐字节同构算法**（`path\0len\0content`，UTF-8 字节序，文本 CRLF→LF，二进制原样参与，完整 64 hex）。
   - 直接结果：**skills.sh lock 换算 = `v2:` + `computedHash`（零信息损失、无需下载文件）**；同一 fixture 上实算相等（`7d619904…`）。
   - 代价：必须解决平台现行 `v2:`（manifest 锚）的**同名冲突**（见 §7.4 的两条迁移路线）。
4. **截断 16hex 不可作跨源身份**：64 bit 空间生日碰撞 ~2^32；且它不是推荐 v2 的任何前缀（fixture 上 Hermes 短值 `38725eaefa990fdb`，v2 为 `7d619904…`）。实测 32-bit 截断 136,935 次即碰撞（见 §6）。
5. **二进制必须参与 v2**（否则「只换二进制资产」的技能会与无资产版同锚）。但**平台当前 `skill_files.content TEXT NOT NULL`、导入按 UTF-8 读**（`migrations.ts:140-153`、`import-core.ts:217,256`），**二进制无法无损入库**——这是 S2/S4 的实现前置，不是 R2 可绕过的问题（见 §7.3）。

---

## 1. 方法与可复现产物

- fixture 生成：`/tmp/r2-hash/make_fixture.py`（固定字节）；对拍计算：`/tmp/r2-hash/calc.py`（4 套算法 + 变体 + 官方向量校验）；完整结果：`/tmp/r2-hash/result.json`。
- **三套真实实现交叉验证**（不是只按文档重写）：
  - 平台：`node /tmp/r2-hash/verify-platform.mjs` 直接 import `apps/server/src/lib/tarball.ts` 的 `manifestHashOfDir` / `packDeterministic`，fixture 得到 `v2:90c1f17d…`，与 Python 镜像一致；官方跨语言向量 `v2:8fa780…37d7` 一致。
  - Hermes：`python3 -I` 直接 import `tools/skills_guard.py` 的 `_content_digest` / `content_hash`，fixture 得到 `38725eae…` / `sha256:38725eaefa990fdb`，与镜像一致；运行态副本 `~/Dev/fde2e-omni-deps/hermes-agent` 的 `skills_guard.py`、`skills_hub_install.py`、`skills_hub.py` 与 submodule **逐字节相同**（sha256 相同）。
  - skills.sh：下载 `vercel-labs/skills@b716f9dc` 的 `src/skill-hash.ts` 到 `/tmp/r2-hash/skill-hash.ts`，`node /tmp/r2-hash/verify-skills-sh.mjs` 跑 `computeSkillFolderHash`，fixture 得到 `7d619904…`，与镜像一致；README 三个官方向量全部逐字通过。
- 网络取证 pin：`vercel-labs/skills` main = `b716f9dc2ba36b6aa8f0080615e5a3a6caeac63b`（2026-11-12T23:25:22Z）。上游仍会演进，CI 常量以本报告数值为准，升级上游需重新对拍。

---

## 2. 三系统算法与用途（path:line 证据）

### 2.1 Skills 平台（`/Users/kzf/Development/GitHub/jixoai/fde2e/fde2e-skills-v0`）

| 项 | 事实 |
|---|---|
| 现行锚 | `v2:<64hex>`＝**manifest 锚**（不是 tarball 摘要，也不是 path\0content） |
| 算法 | entries=`[{path,mode,sha256}]`；mode：任一可执行位→`0o755` 否则 `0o644`；sha256＝文件字节 hex；按 `path` 字符串排序；`JSON.stringify` 紧凑（键序 path/mode/sha256）；`"v2:" + sha256(utf8(json))` |
| 证据 | `apps/server/src/lib/tarball.ts:56-58`（mode 归一）、`:61-73`（`contentManifestHash`）、`:84-88`（DB 文件集，恒 0644）、`:95-105`（磁盘目录，真实权限）、`:112-136`（确定性 tar 仅作传输层） |
| 校验/契约 | `packages/schema/src/skill-package.ts:30-36`（`v2:` 或旧 `sha256:`）；`apps/server/test/tarball.test.ts:24`（跨语言常量）；`scripts/rehash-content-hash.mjs:1-19`（旧 tar 锚→v2 的存量迁移脚本） |
| Python 镜像 | `hermes-agent-plugins/plugins/fde2e_skills/client.py:311-340`（`manifest_hash`）、`plugins/fde2e_skills/bundle.py:74-84`（`content_hash_of_dir`，排除 `.fde2e-install.json`） |
| 存储面限制 | `skill_files.content TEXT NOT NULL`（`apps/server/src/db/migrations.ts:140-153`）；导入 `readFileSync(...,'utf8')`（`apps/server/src/lib/import-core.ts:217,256`）→ **平台内容面是 UTF-8 文本，二进制不可无损** |
| 用途 | DB `skills.content_hash`、sync manifest、bundle 文件名 `<hex>.tar.gz`、账本事件、已装 marker、`?source=` 解析 |

**平台在 fixture 上的实算**（真实 TS 实现 + Python 镜像一致）：

- 真实权限（`scripts/run.sh` 0755）：`v2:90c1f17d214af6ff5b8c0a817bac6bbf4b1ad27fbffacc1095f3c660c65dd6a9`
- 全 0644（含二进制，模拟 DB 面但保留二进制）：`v2:db39c521d3878c842b8274f5574b3d0e8963a448a56c5ae68b616389c90e780b`
- 全 0644 且去二进制（= 平台当前真实可表达的上限）：`v2:61b2a58f5cd2003d93ff4d5566df7d3b746d08a779c531d62459ba99a6233e55`
  → 与「无二进制 fixture」的全 0644 值**相同**：**二进制在平台现行锚里完全不可见**。

### 2.2 Hermes（`/Users/kzf/Development/GitHub/jixoai/fde2e/hermes-agent`，运行态 `~/Dev/fde2e-omni-deps/hermes-agent`）

| 项 | 事实 |
|---|---|
| 锚形态 | `sha256:<16hex>`（**截断**） |
| 算法 | 目录：遍历 `rglob("*")` 的文件，按 `(relative.as_posix(), p)` 字符串排序；逐个 `path(utf-8) + \0 + 文件字节` 喂同一个 SHA-256；无 mode、无换行归一、无长度前缀、含二进制 |
| 证据 | `tools/skills_guard.py:763-784`（`_content_digest` / `content_hash`，docstring 明说与 `bundle_content_hash` 必须同步） |
| bundle 侧 | `tools/skills_hub_install.py:227-245`（内存 bundle 的 `bundle_content_hash`，同样截断 16）；安装时 `installed_hash = content_hash(install_dir)`（`:187`） |
| 锁 | `skills/.hub/lock.json`（`$HERMES_HOME/skills/.hub/lock.json`，`skills_hub.py:60-63`）；`installed.<name>.content_hash` 存上述短锚（`skills_hub.py:322-383`，字段写入 `:360`） |
| 更新判定 | `check_for_skill_updates`：`entry.content_hash` vs `bundle_content_hash(bundle)`（`skills_hub_install.py:320`）→ **纯本地缓存键** |
| well-known 适配器 | 逐文件 `_fetch_text`（`tools/skills_hub_sources.py:78-92`）；`_fetch_text` 返回 `resp.text`（`tools/skills_hub_models.py:164-166`）→ **文本 only；遇到二进制即失败**（R1/G15 的根因，R2 只记录不展开） |

**Hermes 在 fixture 上的实算**（真实 `tools/skills_guard.py`）：

- 全量：`38725eaefa990fdb190c510603c8e455cd8bad226182e0585c8b1b77801b8e58` → 短锚 `sha256:38725eaefa990fdb`
- 去二进制：`9ed30a33538c21503a4b46564aeb7daf0b50cc6764108750163827c586564aed` → `sha256:9ed30a33538c2150`

### 2.3 skills.sh（`vercel-labs/skills`）

存在**三个容易混淆的哈希**，必须分清：

| 载体 | 字段/算法 | 证据 |
|---|---|---|
| 项目锁 `skills-lock.json` v2 | `computedHash`：按路径 **UTF-8 字节**排序；每文件喂 `path\0` + **十进制字节长度** + `\0` + content；文本（无 NUL 字节）CRLF→LF，二进制不改；SHA-256 **完整 64 hex** | `src/skill-hash.ts:33-61`（`hashSkillFiles`）；`src/local-lock.ts:13`（v2 定义）、`:61`（`computedHash` 字段）；README:87-106（规格 + 官方向量） |
| 全局锁 `~/.agents/.skill-lock.json` v3 | `skillFolderHash`＝**GitHub Trees API 的 folder tree SHA**（git SHA-1，40 hex），不是内容摘要；由 telemetry server 抓取 | `src/skill-lock.ts:8`（v3）、`:32-36`（字段注释）、`:171-181`（`fetchSkillFolderHash`） |
| 排行榜 pack pin | `skills-sh-tree-v2`：`"skills-sh-tree-v2\n<count>\n"` + 每文件 `len(path)\npath len(content)\ncontent`；**按扩展名排除二进制**，只收文本，路径按 code unit 排序 | `src/skills-sh-hash.ts:9-14`（二进制扩展表）、`:42`（跳过二进制）、`:63-76`（`computeSkillsShTreeHash`） |

锁字段（项目锁 v2）：`version`、`skills.<name>.{source, sourceUrl?, ref?, commit?, sourceType, skillPath?, skillName?, version?, via?, computedHash, wellKnownDigest?, installMode?}`（`src/local-lock.ts:22-81`）。注意 `commit` 是还原锚（install 按 commit 取，不按 ref tip），`computedHash` 是内容锚。

**skills.sh 官方测试向量（README:98-106，已用真实实现复验）**：

| files | `computedHash` |
|---|---|
| 空集 | `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` |
| `SKILL.md` = `# hi\n` | `93c36952d8843b33e68ae970ebabcc03e1687c9bb0dd1ecaf357060318952f55` |
| `SKILL.md`=`a\n`, `docs/b.md`=`b\n` | `b22c4d22aa319d2924312fa18fcbfedc88fa89c74dbd8f298c683e1caf7b7f24` |

---

## 3. R2 fixture（固定、可复现）

目录 `/tmp/r2-fixture/demo-skill/`（4 文件，含子目录、可执行脚本、二进制）：

| 相对路径 | 字节数 | 权限 | 二进制? | 内容/说明 | 文件 sha256 |
|---|---:|---|---|---|---|
| `SKILL.md` | 105 | 0644 | 否 | `---\nname: demo\ndescription: R2 fixture for cross-source hash comparison\nversion: 1.0.0\n---\n\n# Demo\nhello\n` | `52ed333b4fa950743b9bc88a601bf27738e284a2431d3333775db7a03e268b3d` |
| `assets/logo.bin` | 33 | 0644 | **是** | hex `89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c489`（PNG 头 + NUL，同时含 CRLF） | `4ffd8bb30991e3a6f28d1d03f1aedcd02ccf8e0cc16bb9e969e7bc2bda1ddf03` |
| `references/a.md` | 4 | 0644 | 否 | `abc\n` | `edeaaff3f1774ad2888673770c6d64097e391bc362d7d6fb34982ddf0efd18cb` |
| `scripts/run.sh` | 21 | **0755** | 否 | `#!/bin/sh\necho hello\n` | `bfdeaeb08cffb6a36438bcd12dda25417e3cdd36f1e7e482a2849d539225288b` |

对照组：`/tmp/r2-fixture/demo-skill-nobin/`（去掉 `assets/logo.bin`，其余相同）；`/tmp/r2-fixture/{lf,crlf}-skill/`（`SKILL.md` = `# hi\nhello\n` 与 `# hi\r\nhello\r\n`）。

---

## 4. 对拍结果（同一 fixture，全部实算）

### 4.1 主 fixture（含二进制 + 0755 脚本）

| 系统/口径 | 实算值 | 备注 |
|---|---|---|
| Skills 平台 manifest（真实权限） | `v2:90c1f17d214af6ff5b8c0a817bac6bbf4b1ad27fbffacc1095f3c660c65dd6a9` | 真实 TS + Python 镜像同值 |
| Skills 平台 manifest（全 0644） | `v2:db39c521d3878c842b8274f5574b3d0e8963a448a56c5ae68b616389c90e780b` | 仅 mode 轴不同 |
| Skills 平台 manifest（全 0644、去二进制） | `v2:61b2a58f5cd2003d93ff4d5566df7d3b746d08a779c531d62459ba99a6233e55` | 与 nobin 组同值 → 二进制不可见 |
| Hermes 全量（64 hex） | `38725eaefa990fdb190c510603c8e455cd8bad226182e0585c8b1b77801b8e58` | 真实 `_content_digest` |
| Hermes 短锚（16 hex） | `sha256:38725eaefa990fdb` | 锁内实际值 |
| skills.sh `computedHash` | `7d619904b2f41804afb47e2d1268c972cb3e846d7d8f567e079b15f051b5de93` | 真实 `computeSkillFolderHash` |
| 设计 §7 裸 `path\0content`（LF 归一、含二进制） | `v2:38725eaefa990fdb190c510603c8e455cd8bad226182e0585c8b1b77801b8e58` | **恰等于 Hermes 全量**（本 fixture 无 CRLF 文本，LF 归一为空操作） |
| 设计 §7 裸（去二进制） | `v2:9ed30a33538c21503a4b46564aeb7daf0b50cc6764108750163827c586564aed` | 等于 Hermes 全量（nobin） |
| 设计 §7 裸（原始字节，不归一） | 同上 `v2:38725eae…` | 本 fixture 无 CRLF 文本，无法区分 |
| **推荐 v2**（长度前缀 + LF 归一 + 含二进制） | **`v2:7d619904b2f41804afb47e2d1268c972cb3e846d7d8f567e079b15f051b5de93`** | **与 skills.sh `computedHash` 逐字节相等** |
| 推荐 v2（去二进制变体） | `v2:9c7e01968fe343cb4fb4696c8d8ac126b06ab275d0f66a2f6235e404903d06d9` | 与含二进制值不同 → 二进制参与 |

### 4.2 无二进制 fixture（`demo-skill-nobin`）

| 口径 | 值 |
|---|---|
| 平台 manifest（真实权限含 0755） | `v2:42c83aa923c6af96e174af939ad6cf3980cc4d51f20c31cba120c90f3d094ef2` |
| 平台 manifest（全 0644） | `v2:61b2a58f5cd2003d93ff4d5566df7d3b746d08a779c531d62459ba99a6233e55` |
| Hermes 全量 / 短锚 | `9ed30a33538c21503a4b46564aeb7daf0b50cc6764108750163827c586564aed` / `sha256:9ed30a33538c2150` |
| skills.sh `computedHash` | `9c7e01968fe343cb4fb4696c8d8ac126b06ab275d0f66a2f6235e404903d06d9` |
| 推荐 v2 | `v2:9c7e01968fe343cb4fb4696c8d8ac126b06ab275d0f66a2f6235e404903d06d9` |

### 4.3 CRLF 分歧（同一逻辑文本）

| 口径 | CRLF 文件 | LF 文件 | 归一? |
|---|---|---|---|
| 平台 manifest 0644 | `v2:c29926dc72ed99b71cbe7edd7769dcc833a496a16a58a687bd03afa30fe4ae6a` | `v2:23bd2f5cbe64a0ae212c31aa3f49e3692080904d0b85fab46ff15649b287b5ca` | 否 |
| Hermes 全量 | `3184b29440887646b870022152bdcdfc91ab8fe19071f3db98013ca9122e8427` | `719f9ec64bf15ca72684858438fbac566a36b0448dd5e04ede3050e2eb5d3d28` | 否 |
| skills.sh `computedHash` | `db99791f9984f9185067642c60ac816a0b7643647e2fa27d727b643309140de6` | 同左 | **是** |
| 设计 §7（LF 归一） | `719f9ec64bf15ca72684858438fbac566a36b0448dd5e04ede3050e2eb5d3d28` | `719f9ec6…` | 是 |
| **推荐 v2** | **`v2:db99791f9984f9185067642c60ac816a0b7643647e2fa27d727b643309140de6`** | 同左 | **是** |

> 注意：Hermes 的 `sha256:<16hex>` 在 CRLF 场景下连「设计裸 v2 的前缀」都不是（Hermes 不归一、v2 归一）。

### 4.4 消歧实验（为什么必须长度前缀）

两棵**不同**的文件树，裸 `path\0content` 流入参完全相同：

- T1：`SKILL.md` = bytes `41 70 32 00 42 00 63 32`（`A p 2 NUL B NUL c 2`）
- T2：`SKILL.md` = bytes `41`（`A`）；`p2` = bytes `42 00 63 32`（`B NUL c 2`）
- 拼接流（两者相同）：`534b494c4c2e6d64 00 4170320042006332`（`SKILL.md\0Ap2\0B\0c2`）
- 裸 `path\0content`：T1 = T2 = `61387398ffc61b6fe534a8f5611bf5d6393cd66dc61ee8883e2b0b0032857c6b`（**碰撞**）
- 长度前缀：T1 = `d903f74e9f2b427eb937207a4705a2132ced23304cda8934486c21e47dd4d07c`，T2 = `c2ee40137febabb15d9eb7b5d2eeabb550c322be478072e287f8e7a2a5c87583`（**区分**）

结论：设计文本的「path\0content」只在「内容不含 NUL」的常规技能上安全；一旦允许二进制（NUL 必然出现），就是一个可构造的承诺碰撞。**统一 v2 必须带长度前缀**（或每文件 sha256，如平台 manifest 锚）。

---

## 5. 换算矩阵（哪些可换算、哪些不可）

前提：任何「哈希→另一个哈希」的换算都**不可能**（单向）。可做的是「从文件集/安装目录重算」。下表区分「直接可用」与「需文件集重算」。

| 来源 | 原生值 | → 推荐 v2（`path\0len\0content`） | 说明 |
|---|---|---|---|
| **skills.sh 项目锁 `computedHash`** | 64 hex（完整） | **直接可换算：`v2:` + computedHash** | 算法逐字节同构（本报告实测相等）；无需文件 |
| skills.sh 全局锁 `skillFolderHash` | git tree SHA-1（40 hex） | **不可直接换算**；需按 commit 取文件后重算 | 是 git 树对象 identity，不是内容摘要 |
| skills.sh pack pin `skills-sh-tree-v2` | 64 hex，但 text-only、按扩展名排二进制、framing 不同 | 不可换算；需文件集 + 二进制扩展名重算 | 与锁算法不同一套 |
| **Hermes 已装目录** | `sha256:<16hex>` | **不可从短值换算**；**可从目录重算**（按 v2 规则） | 短值连全量 Hermes digest 都不可逆；目录重算时需排除 `.fde2e-install.json`/`metadata.json` 并做 LF 归一 |
| Hermes 全量 digest（本报告算出，非落盘值） | 64 hex | 仅在「裸 path\0content」口径下等于 v2 payload；推荐 v2 下需加长度前缀重算 | 不能从短锚扩展 |
| **Skills 平台 `v2:`（现行 manifest 锚）** | 64 hex | **不可换算**（含 mode 与 JSON framing）；可从 DB 文件集/目录重算推荐 v2 | 同名冲突见 §7.4 |
| Skills 平台旧 `sha256:`（tar 字节锚） | 64 hex | 不可换算；只能从内容重算 | 已由 `rehash-content-hash.mjs` 迁移 |
| 任意 bundle `.tar.gz` 字节 | tar 摘要 | 不可换算；解包后按 v2 规则重算 | tar 头/mtime/uid 等字节噪声必须排除 |

**一句话**：`skills.sh lock → v2` 是唯一「纯哈希面」可换算的路径；其余都必须拿到**文件集合**（+我们的排除/归一规则）重算。这正好支撑 S5 的「三来源换算脚本」：脚本输入应是目录或 bundle，不是哈希字符串。

---

## 6. 「截断 16hex 不可作跨源身份」的证据

1. **代码事实**：Hermes 在 `tools/skills_guard.py:784` 与 `tools/skills_hub_install.py:245` 明确 `[:16]`；两处 docstring 都定位为**本地完整性/更新比对**，不是内容地址。锁里存的就是它（`skills_hub.py:360`）。
2. **信息量**：16 hex = 64 bit。生日碰撞期望 ~2^32（≈4.3×10^9）次哈希；对一个能离线跑哈希的对手是**可承受**的（现代硬件 SHA-256 吞吐下是分钟~小时级，而不是 2^128 或 2^256 级）。跨源身份若用于「这份内容是否就是已发布的那份」这类信任决策，64 bit 不构成承诺。
3. **实测（降维演示）**：把 SHA-256 截断到 32 bit（8 hex）后，在**136,935 次**迭代（≈2^17）内即找到两条不同内容同前缀：
   - A `SKILL.md\n# demo\nnonce=22087\n` → `093d79775ddb7129…`
   - B `SKILL.md\n# demo\nnonce=136934\n` → `093d7977e24971ab…`
   - 同为 `093d7977`，完整摘要不同。16 hex 只是把工作量从 ~2^16 抬到 ~2^32（约 65,536 倍），量级上仍是可搜索空间。
4. **与推荐 v2 无代数关系**：fixture 上 Hermes 短值 `38725eaefa990fdb`，推荐 v2 `7d619904b2f418…`；短值不是 v2 的前缀。即使退回「设计裸 v2」，CRLF 文本场景下 v2 做了 LF 归一而 Hermes 没有，前缀关系也断裂（§4.3）。**因此短值既不能当 v2 用，也不能用来校验 v2。**
5. **系统语义**：Hermes 的短值用于 `check_for_skill_updates` 的 up_to_date 判定（`skills_hub_install.py:320`），是**单一安装点的本地缓存**；一旦把同一技能从 skills.sh/Skills 平台再装一次，值必然不同（算法不同），拿它做跨源判等会持续误报。

---

## 7. 选定口径 `v2:<64hex>` 的精确定义

### 7.1 规范（推荐，skills.sh 同构）

```
v2 = "v2:" + lowercase_hex( SHA-256( stream ) )

fileset:
  - skill 根目录下所有普通文件（相对 POSIX 路径，UTF-8/NFC，无 "./"、无 ".."、无 NUL）
  - 排除文件名：metadata.json、.fde2e-install.json
  - 排除目录名（任一层）：.git、__pycache__、__pypackages__
  - 符号链接：解析为根内目标内容参与；broken/循环/逃出根 → 摄取拒绝（或校验时忽略，与 skills.sh 一致）

sort:
  - 按 path 的 UTF-8 字节升序（字节比较；不是 locale、不是 UTF-16 code unit）

stream:
  for each file in sorted order:
    content = raw bytes
    if 0x00 not in content and b"\r\n" in content:
        content = content.replace(b"\r\n", b"\n")   # 仅文本；二进制绝不改
    feed  path_utf8  ||  0x00  ||  ascii_decimal(len(content))  ||  0x00  ||  content
```

- **前缀**：输出恒带 `v2:`；输入比较时剥前缀、转小写；长度必须 64 hex，否则拒绝。
- **LF 归一**：只对「文本」＝无 NUL 字节；二进制原样。长度按归一后的字节数计。
- **二进制**：**参与**，原样字节；不按扩展名过滤（`logo.bin` 无扩展名也照样参与）。
- **mode**：**不参与**（跨传输稳定）。mode 是 bundle 级身份，交给平台的 manifest 锚（建议改名为 `bundle_hash`/`m2:`，见 §7.4）。
- **空集**：`v2:e3b0c442…b855`（算法完整性；合法技能必须含根级 `SKILL.md`，由摄取门另行断言）。
- **路径大小写**：区分大小写；禁止两个路径仅大小写不同（摄取门拒绝，避免 Windows/macOS 落盘冲突）。
- **排除项的代价（必须知晓）**：`metadata.json` 的排除是 **skills.sh 安装器契约**（"the installer does not copy them"，README:91），不是通用内容规则。若某第三方技能**真的**把 `metadata.json` 当内容文件交付，它不会进 v2——这是为了与 skills.sh lock 直接换算而接受的确定性折衷，需在摄取门与文档中显式声明。

### 7.2 为什么是这套（与设计文本的差异）

| 设计 §7 原文 | 本报告修订 | 理由 |
|---|---|---|
| `path\0content` 排序整体 SHA-256 | `path\0len\0content`（十进制长度） | 裸拼接可构造碰撞（§4.4 实测）；长度前缀是 skills.sh 官方算法，直接兼容 |
| 路径 UTF-8 | 同左，并补充 NFC/POSIX/相对路径校验 | 跨 macOS/Windows/Unicode 归一稳定 |
| LF 归一 | 同左，且**只对无 NUL 的文本** | 与 skills.sh 一致；二进制不能被 `\r\n` 替换破坏 |
| 未提二进制 | **参与，原样字节** | 否则「仅换二进制资产」不可检测；平台需补二进制存储（§7.3） |
| 未提 mode | 不参与 | Hermes/well-known/skills.sh 均不传 mode；带入会让同一内容因安装路径不同而不同锚 |

### 7.3 二进制与 well-known 的现实约束（必须写进 S2/S4）

- 平台 `skill_files.content` 是 `TEXT`，导入按 UTF-8 读（`migrations.ts:147-152`、`import-core.ts:217,256`）：**当前平台根本装不下二进制**。若 v2 含二进制，S2 必须先把内容存储改为二进制安全（BLOB 或 bundle sidecar），否则：
  - GitHub 源含二进制 → 摄取要么失败，要么丢字节；
  - 平台算出的 v2 与 Hermes/skills.sh 对同一技能不一致。
- Hermes well-known 适配器只 `_fetch_text`（`skills_hub_sources.py:78-92`）：well-known 路径**不可能**传输二进制。建议：
  - well-known 索引只声明文本子集，并显式给一个**投影锚**（如 `v2t:`），绝不冒充完整 `v2:`；
  - 完整 `v2:` 只在 bundle/sync 面承诺；
  - 若 Owner 要求 well-known 也能完整校验，则必须扩展 well-known 文件面到二进制（R1 范围）。
- 若本期不做二进制存储，唯一诚实的退路是：`v2:` 明确声明为**文本内容锚**（二进制不计入），并用 `v2t:` 前缀；二进制资产变更不触发版本 diff——这会在设计里留下已知空洞，必须显式登记为限制而非默认。

### 7.4 阻断冲突：平台现行 `v2:` 是另一套算法

**事实**：平台已在生产使用 `v2:` 表示 manifest 锚（DB、sync manifest、bundle 文件名、账本、已装 marker、node/python 对拍常量）。本报告推荐的 v2（content 锚）与它**同前缀不同算法**，同一个 `v2:<hex>` 将有两种含义。这是 S5 落地前必须由 Owner/编排者拍板的**阻断项**。

**方案 A（推荐，语义最干净）——拆分两种身份**：

- `content_hash = v2:`（本报告 §7.1，跨源内容身份）；
- `bundle_hash = m2:`（现行 manifest 锚算法；值＝今天的 `content_hash`，bundle 缓存/跨语言向量原样保留）；
- DB 迁移：新增 `bundle_hash` 列并用旧 `content_hash` 回填；全量重算 `content_hash` 为新 v2（沿用 `rehash-content-hash.mjs` 的模式；文本技能文件集来自 `skill_files`，mode 恒 0644）；`manifest_version` +1；
- sync manifest 同时暴露 `content_hash`（v2）与 `bundle_hash`（m2）；bundle 端点两者都接受（解析到同一 bundle）；
- 账本 append-only：历史 `content_hash` 保持旧值（记录的是当时 manifest 锚），新事件加 `hash_kind`/`algo` 字段并文档化时代边界；不要回写历史事件；
- 消费端（`fde2e_skills` 插件）：marker 同时存两值，过渡期 dual-read；老 marker 会触发一次「更新」（预期内，release note 说明）。
- 优点：`v2:` 全项目只有一种含义；**存量文本技能**的 bundle 缓存零丢失（`bundle_hash` 就是旧值）；跨语言 manifest 向量继续有效（改名不改算法）。
- 成本：一次 DB/契约迁移 + 消费端发版；需要 schema 接受 `m2:`。

**方案 B（零迁移兜底，但不满足字面「统一 v2」）**：保留现行 manifest 锚为 `v2:`，把本报告的 content 锚命名为 `c2:`/`v2c:`；设计 §7 改写为「v2=manifest 锚；跨源内容锚=c2」。这样 skills.sh lock 不能直接 `v2:`+computedHash，只能重算。**不建议**，除非迁移被明确排除。

> 不建议「直接把设计文本的算法也叫 v2 而不迁移」：同一前缀两种算法会让历史 DB/账本/marker 的判等随机出错，属于架构残留，违反项目「单一可信」原则。

---

## 8. 必须进 CI 的测试向量

以下 fixture 字节与权限必须固定（建议直接以本报告 §3 为规范）。**V1、V2、V3 为最小必进集**；V4/V5 建议一起进。

### V1 — 跨语言 manifest 锚（保留现有常量，改名后仍断言同一算法）

```
files: SKILL.md = "# t\nhello\n" (0644)
       references/a.txt = "abc\n" (0644)
bundle_hash (m2, manifest 锚) = m2:8fa780d0390028b7170078cc0c11dce99715868660eb281b95b9da97d7a137d7
content v2（推荐算法）        = v2:4cec198ab030c812b1f6bff0285e29d752f95bc13b0d579f75a8a92b3c30695b
```

（node `test/tarball.test.ts:24` 与 Python `test_bundle.py:31` 已断言 manifest 常量；若采用方案 A，只改前缀/字段名，不改值。）

### V2 — R2 主 fixture（二进制参与 + 长度前缀 + LF 规则）

```
demo-skill/
  SKILL.md           105B 0644  sha256 52ed333b4fa950743b9bc88a601bf27738e284a2431d3333775db7a03e268b3d
  assets/logo.bin     33B 0644  sha256 4ffd8bb30991e3a6f28d1d03f1aedcd02ccf8e0cc16bb9e969e7bc2bda1ddf03
  references/a.md      4B 0644  sha256 edeaaff3f1774ad2888673770c6d64097e391bc362d7d6fb34982ddf0efd18cb
  scripts/run.sh      21B 0755  sha256 bfdeaeb08cffb6a36438bcd12dda25417e3cdd36f1e7e482a2849d539225288b

v2 = v2:7d619904b2f41804afb47e2d1268c972cb3e846d7d8f567e079b15f051b5de93
断言：== "v2:" + skills.sh computedHash（同一目录）；且 != 去掉 assets/logo.bin 的 v2:9c7e0196…
```

### V3 — CRLF 归一（文本归一、二进制不归一）

```
crlf-skill/SKILL.md = "# hi\r\nhello\r\n"
v2 = v2:db99791f9984f9185067642c60ac816a0b7643647e2fa27d727b643309140de6
断言：与 lf-skill/SKILL.md = "# hi\nhello\n" 的 v2 相等；
      同时伪断言 platform/Hermes raw 算法在此不相等（防回退）。
```

### V4 — 消歧向量（防裸拼接回退）

```
T1: SKILL.md = 41 70 32 00 42 00 63 32
T2: SKILL.md = 41 ; p2 = 42 00 63 32
v2(T1) = v2:d903f74e9f2b427eb937207a4705a2132ced23304cda8934486c21e47dd4d07c
v2(T2) = v2:c2ee40137febabb15d9eb7b5d2eeabb550c322be478072e287f8e7a2a5c87583
断言：两者不等（裸 path\0content 会相等 = 61387398…，必须失败）。
```

### V5 — skills.sh 官方三向量（实现自检）

```
空集              → v2:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
SKILL.md="# hi\n"  → v2:93c36952d8843b33e68ae970ebabcc03e1687c9bb0dd1ecaf357060318952f55
SKILL.md="a\n"; docs/b.md="b\n"
                   → v2:b22c4d22aa319d2924312fa18fcbfedc88fa89c74dbd8f298c683e1caf7b7f24
```

### V6 — 负向：短锚不可扩展

```
Hermes fixture 短锚 = sha256:38725eaefa990fdb
断言：它 ≠ v2 的前缀；任何「用 16hex 当跨源身份」的代码路径必须在测试中失败/报错。
```

---

## 9. 不确定性与未决（明确标注）

1. **skills.sh 上游是活跃仓库**：本报告基于 `main@b716f9dc`（2026-11-12）。README 与 `skill-hash.ts` 的算法若变更会破坏直接换算；CI 向量以本报告数值锁定，升级需重跑对拍。
2. **skills.sh 的 `skills-lock.json` vs `.skill-lock.json`**：前者（项目锁 v2）才是 `computedHash`；后者（全局锁 v3）是 `skillFolderHash`=GitHub tree SHA。检索时不要混用。
3. **Hermes well-known 的二进制行为**：适配器逐文件 `_fetch_text`，二进制（非 UTF-8/含 NUL）会失败；这是 R1/G15 的核心，本报告只给出证据，不在此修。
4. **平台二进制存储**：`skill_files.content TEXT` + UTF-8 读取是硬约束；推荐 v2 含二进制 → S2 必须先补二进制安全存储（BLOB/bundle sidecar）。若 Owner 不扩范围，须采用 §7.3 的文本投影方案并显式登记限制。
5. **mode 轴**：推荐 v2 不含 mode；若未来需要「可执行位也是身份」，应作为 bundle 级 `bundle_hash` 的职责，不要混进内容锚。
6. **平台现行 v2 的迁移决策**（§7.4 方案 A/B）未在 R2 内拍板；这是 S5 的前置阻断项。

---

## 10. 产物与资源

- 报告：本文件 `/tmp/skills-source-subscription-r2-report.md`
- fixture：`/tmp/r2-fixture/`（`demo-skill`、`demo-skill-nobin`、`lf-skill`、`crlf-skill`）
- 脚本：`/tmp/r2-hash/{make_fixture.py,calc.py,verify-platform.mjs,verify-skills-sh.mjs,skill-hash.ts}`
- 结果：`/tmp/r2-hash/result.json`
- 常驻进程：**未启动**（全部为一次性 node/python 进程，已退出）；未修改任何仓库（skills/hermes/plugins 三仓 `git status --porcelain` 为空；主仓差异为本任务开始前既有状态，与本报告无关）。
