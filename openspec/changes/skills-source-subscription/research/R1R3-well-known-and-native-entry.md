# skills-source-subscription R1+R3 研究报告（well-known 供给面对拍 & Hermes 原生入口可行性）

> 研究子代理产出 · 2026-11-14 · **只读研究**（未修改任何仓库；全部临时物在 /tmp/hermes-r1/ 与 /tmp/hermes-r1-home/）
> 关联 change：`fde2e-hive-v0/openspec/changes/skills-source-subscription/`（design §5 供给面形状；本报告即其 R1/R3 研究任务）

---

## 0. 环境与方法（结论可信性前提）

### 0.1 三处代码一致性（先证明"跑的代码 = 分析的代码"）

| 位置 | 版本 | 用途 |
|---|---|---|
| 主仓 fork 检出 `/Users/kzf/Development/GitHub/jixoai/fde2e/hermes-agent`（branch fde2e/main） | head `c8b6037499`（2026-11-03，F-027 等） | 代码分析（path:line 引用源） |
| 运行态检出 `~/Dev/fde2e-omni-deps/hermes-agent`（launcher 用它） | 同 `c8b6037499` | 校验；其 bootstrap launcher 本机缺 PM runtime，未能直接运行（见 §0.2 注） |
| **实际运行入口** `~/.local/bin/hermes` → `~/.hermes/hermes-agent/.hermes/bin/hermes`（stable v0.22.1+286，head `3b2f971133`） | skills 子系统文件与 fork head **逐字节一致** | 真机对拍（本文所有实测均出自它） |

字节一致性证据（sha256，两处同名文件比对全同）：

```
hermes_cli/skills_hub.py        f60d41230ad4284ab7444640c6c7436c2b45d5b9cc64c07ae2262d68722c450e  (installed == fork)
tools/skills_hub.py             3dbe451a1fe3a52184c661797e7af1a5c0a52fa636be557afad9fbead6ca0562  (installed == fork)
tools/skills_hub_sources.py     cdcdd588e475e43d88b7e2ef16f7cd03adb82d130af1166774be5db0c912fd18  (installed == fork)
tools/skills_hub_models.py      0fcbe84833a19d508c0acf1fd77081a6bf967633e5b6dc25e464b918b14e79fb  (installed == fork)
```
另比对 `tools/skills_hub_install.py / skills_hub_search.py / skills_hub_github.py / skills_hub_official.py / skills_hub_skillssh.py / skills_hub_clawhub.py / tools/url_safety.py / tools/website_policy.py / utils.py / hermes_yaml.py / skills_guard.py / hermes_cli/subcommands/skills.py`：全部 IDENTICAL（仅 `hermes_constants.py` 有非 skills 路径差异）。

### 0.2 运行方式（隔离，不碰用户数据）

- `HERMES_HOME=/tmp/hermes-r1-home`（全新隔离数据根；CLI 自动在其 `installs/<hash>/environments/<hash>/` 下 bootstrap 了独立 pm runtime venv）
- `HERMES_ALLOW_PRIVATE_URLS=true`（本机 fixture 走 127.0.0.1 回环，默认被 SSRF 拦；见 §2.7）
- 注：运行态检出 `~/Dev/fde2e-omni-deps/hermes-agent/.hermes/bin/hermes` 本机直接运行报
  `pm-runtime: packaged PM runtime is missing — reinstall this application`（`pm/runtime.py:84`，源码 checkout 无 packaged payload 且无 install stamp 时如此）；本机可用入口是用户已安装副本（版本报告 Install directory=/Users/kzf/.hermes/hermes-agent）。因 skills 子系统文件逐字节一致，实测结论对 fork head 同样成立。

### 0.3 fixture 站

静态站：`/tmp/hermes-r1/fixture-root/`，`/usr/local/bin/python3 -u -m http.server 18973 --bind 127.0.0.1 --directory /tmp/hermes-r1/fixture-root`，stderr 全量落 `/tmp/hermes-r1/server.log`（副本 `logs/server.log`，97 行）。
站点清单（每站一个独立 `.well-known/skills/`）：

| 站点 | 内容 |
|---|---|
| `ok/` | 设计 §5 形状：`acme/demo`（斜杠名）、`demo-flat`（含 `assets/logo.png` 二进制）、`acme/social/x-writer`（3 段斜杠） |
| `min/` | 缺/空/错型字段、多余字段（version/published_at/tags/unknown） |
| `min2/ min3/` | `skills` 数组内混入非对象条目（junk entry） |
| `min4/` | description 为 null/123；files 含非字符串条目（干净站点） |
| `case/` | 名字 `Demo-Case`（大小写探针） |
| `nofiles/` | files 只列 references/a.md（无 SKILL.md） |
| `unsafe/` | files 含 `../evil.md`（路径穿越） |
| `badjson/ wrongshape/ noindex/` | 坏 JSON / `skills` 非数组 / index.json 404 |
| `frontmatter/` | SKILL.md 无 YAML frontmatter |
| `binary/` | files 只列二进制 |
| `extra/foo/、extra/bar/` | 非 well-known 路径的裸 SKILL.md（UrlSource 对照） |
| `cacheprobe/` | 缓存行为探针 |

Fixture 构建脚本：`/tmp/hermes-r1/setup-fixture.sh`。全部命令的原始输出在 `/tmp/hermes-r1/logs/`（67 个文件，`r1-*` 搜索/inspect 类、`r3-*` 安装类）。

---

## 1. 代码路径证据（path:line）

| 环节 | 位置 |
|---|---|
| well-known 适配器（全部逻辑） | `tools/skills_hub_sources.py:21-151`（`BASE_PATH="/.well-known/skills"` :25） |
| — search（query→index；条目过滤） | `:35-48`（`parsed["skills"][:limit]` :41；`files = entry.get("files", ["SKILL.md"])` :45） |
| — inspect | `:50-59` |
| — fetch（index 条目匹配→逐文件下载） | `:61-96`（`_validate_skill_name` :66-69；`files` 兜底 :73-75；逐文件路径校验 :80-84；`_fetch_text` :85；SKILL.md 必需 :89-90） |
| — query→index URL 推导 | `:98-106` |
| — identifier 解析 | `:108-125`（`index.json#name` 形式 :114-118；其余按父目录推 index :119-124） |
| — index 拉取与校验 | `:127-142`（200+JSON+`skills` 为 list 才有效；`_memo_json` 缓存 :141） |
| — 条目精确匹配（大小写敏感） | `:144-147` |
| — identifier 包装 | `:150-151`（`well-known:{base_url}/{skill_name}`） |
| 文本抓取（解码为 str，二进制被转码） | `tools/skills_hub_models.py:163-166`（`respx.text`） |
| 名字校验（**allow_nested=False → 拒绝斜杠名**） | `tools/skills_hub_models.py:227-228` + `:209-224` |
| 文件相对路径校验（allow_nested=True，拒 `..`/绝对/冒号） | `tools/skills_hub_models.py:235-236` |
| frontmatter 解析（容错，无必填） | `tools/skills_hub_models.py:175-185` |
| 源路由（well-known 在列） | `tools/skills_hub_search.py:99-115`（`WellKnownSkillSource()` :108） |
| 搜索源选择（`--source well-known` 只查 official+well-known；"all" 且 index 可用时跳过 well-known，miss 后 8s 预算回退，`_INDEX_MISS_FALLBACK_IDS` :92） | `tools/skills_hub_search.py:87-96, 132-160, 223-260` |
| index 缓存 TTL=1h（well-known index 也走此缓存；hermes-index 另 6h TTL） | `tools/skills_hub.py:44`；`tools/skills_hub_search.py:27-28` |
| guarded GET（SSRF+网站黑名单+≤5 跳重定向逐跳校验） | `tools/skills_hub.py:129-168`；`tools/url_safety.py:339`（`is_safe_url`），`tools/url_safety.py:144`（`HERMES_ALLOW_PRIVATE_URLS` 开关）；`tools/website_policy.py:151` |
| 解析链（inspect+fetch 按源顺序全量轮询，命中 bundle 才停） | `hermes_cli/skills_hub.py:258-273`；源顺序 `tools/skills_hub_search.py:103-115` |
| install 主流程（fetch→quarantine→scan→confirm→install） | `hermes_cli/skills_hub.py:823-927`；重复检查 :879-885；失败文案 :651-678（stale index :659-665） |
| 拼源 pin（只有 do_update 走 `source_id`） | `hermes_cli/skills_hub.py:627-636, 1081-1082` |
| 隔离目录/落盘 | `tools/skills_hub_install.py:60-81`（quarantine）、`:143-...`（install+lock 写入）；`$HERMES_HOME/skills/<name|category/name>/` |
| lock 字段 | `tools/skills_hub.py:335-370`（`content_hash`=sha256:16hex；metadata；scan_provenance） |
| 更新检查（well-known 无 revision 探针 → 每次全量下载比对） | `tools/skills_hub_install.py:264-331`；`tools/skills_hub_models.py:154-157`（基类 `current_revision` 恒 ""） |
| 本地 hash 公式 | `tools/skills_guard.py:763-785`（sorted `rel_path + b"\0" + bytes` 的 SHA-256；`sha256:<16hex>`；**无 LF 归一**，无 `v2:`） |
| 文档（well-known 用法/示例） | `website/docs/user-guide/features/skills.md:718-725, 740-745, 781-793` |

---

## 2. R1：well-known 适配器真机对拍

### 2.1 实际请求了哪些 URL（服务器日志为证）

统一入口（本文用 `H=/tmp/hermes-r1/h.sh`，内部 `HERMES_HOME=/tmp/hermes-r1-home HERMES_ALLOW_PRIVATE_URLS=true ~/.local/bin/hermes "$@"`）：

| 命令 | 服务器实际收到 | 备注 |
|---|---|---|
| `H skills search "http://127.0.0.1:18973/ok" --source well-known --json` | `GET /ok/.well-known/skills/index.json`（**仅此一个请求**） | 站点根 URL 自动补 `/.well-known/skills/index.json` |
| `... search "http://.../ok/.well-known/skills/index.json"` | 同上（命中 1h 缓存时不再发请求） | `ends with /index.json` 直用 |
| `... search "http://.../ok/.well-known/skills/"` | 归一为同 URL | `/.well-known/skills/` 前缀切分 |
| `... search "http://.../ok/.well-known/skills/demo-flat"`（技能目录 URL） | 归一为站点 index（返回全站 3 条） | 同上切分规则 |
| `... search "acme/demo"` / `"127.0.0.1:18973"`（无 scheme） | **不发任何请求**，结果 `[]` | well-known 只接受 http(s) URL 查询 |
| `... inspect "well-known:http://.../ok/.well-known/skills/demo-flat"` | `GET .../demo-flat/SKILL.md` **×2** + `references/a.md` ×1 + `assets/logo.png` ×1 | ×2 = inspect 一次 + fetch（组装 bundle）一次 |
| `... install "http://.../ok/.well-known/skills/demo-flat/SKILL.md" --yes` | 与 inspect 相同（SKILL.md ×2 + 其余 ×1） | 裸 SKILL.md URL 被 well-known 适配器认领（UrlSource 显式让位，`:178-179`） |
| `... inspect/install ".../skills/acme/demo"`（斜杠名，wrapped 形式） | `GET /ok/.well-known/skills/acme/index.json` → **404 ×2** | index 被按"父目录"推导（`:123-124`）——设计 §5 的单 index 契约被打破 |
| `... inspect "well-known:http://.../index.json#acme/demo"`（fragment 形式） | `GET .../acme/demo/SKILL.md` → 200 | inspect 可见；fetch 被名字校验拒绝（§2.3） |
| `... install ".../nofiles/.../no-skill-md"` | index 200 → `SKILL.md` 404（inspect）→ `references/a.md` 200（fetch），随后整包失败 | 任何 files 里的 404 → 整包 fetch `None`（`:85-88`） |
| `... install ".../unsafe/.../unsafe-paths"` | index 200 → `unsafe-paths/SKILL.md` 200 ×2，**从未请求 `../evil.md`** | 路径校验在发请求前拒绝（`:80-84`） |
| 缓存命中（同 index URL 第二次起） | **不再发请求**（见 §2.7 cacheprobe：GET 计数 1→1→2） | 1h TTL |

原始日志摘录（`/tmp/hermes-r1/server.log`）：

```
127.0.0.1 - - [14/Nov/2026 22:57:40] "GET /ok/.well-known/skills/index.json HTTP/1.1" 200 -
127.0.0.1 - - [14/Nov/2026 23:20:24] "GET /ok/.well-known/skills/demo-flat/SKILL.md HTTP/1.1" 200 -
127.0.0.1 - - [14/Nov/2026 23:20:24] "GET /ok/.well-known/skills/demo-flat/SKILL.md HTTP/1.1" 200 -
127.0.0.1 - - [14/Nov/2026 23:20:24] "GET /ok/.well-known/skills/demo-flat/references/a.md HTTP/1.1" 200 -
127.0.0.1 - - [14/Nov/2026 23:20:24] "GET /ok/.well-known/skills/demo-flat/assets/logo.png HTTP/1.1" 200 -
127.0.0.1 - - [14/Nov/2026 23:20:52] "GET /ok/.well-known/skills/acme/index.json HTTP/1.1" 404 -   （斜杠名 wrapped：父目录推 index）
127.0.0.1 - - [14/Nov/2026 23:31:22] "GET /nofiles/.well-known/skills/no-skill-md/SKILL.md HTTP/1.1" 404 -   （files 404 → 整包失败）
127.0.0.1 - - [14/Nov/2026 23:31:50] "GET /unsafe/.well-known/skills/unsafe-paths/SKILL.md HTTP/1.1" 200 -       （unsafe：无 ../evil 请求）
```

### 2.2 index.json schema 容忍度（实测 + 代码）

`_parse_index` 门槛（`:127-142`）：只要求 HTTP 200 + JSON 顶层为 dict + `skills` 为 list；逐条目**零校验**。

| 情形 | 行为 | 证据 |
|---|---|---|
| `skills` 缺失 / 非数组 / 顶层非 dict | 视为无效 → 搜索结果 `[]`（**无任何错误提示**，exit 0） | `r1-05-search-wrongshape.json` `[]`；代码 :136-138 |
| index.json 非法 JSON | 同上，静默 `[]` | `r1-05-search-badjson.json` `[]` |
| index.json 404 | 同上，静默 `[]`（人类输出为 `No skills found matching your query.`） | `r1-05-search-noindex.json`、`r1-17-search-404-human.log` |
| 条目缺 `name` | **跳过该条**（其余正常） | `min` 站搜索结果仅 4 条（7 条中 3 条无有效 name） |
| `name` 为空串 / 非字符串（如 123） | 跳过（`isinstance(name,str) and name` :43-44） | 同上 |
| **条目本身不是 dict**（如字符串） | **整个 well-known 搜索抛异常 → 全量结果丢失为 `[]`**（异常被 `_search_one_source` 的 `except Exception` 吞掉 :126-130） | `min2`/`min3` 均 `[]`；直连 driver 抓到 `RAW EXCEPTION: AttributeError -> 'str' object has no attribute 'get'` |
| `description` 缺失 | `""` | `min` 站 demo-min |
| `description` 为 null / 数字 | `str()` 强转：`"None"` / `"123"` | `r1-19-search-min4.json` |
| 多余字段（version/published_at/tags/unknown…） | **全部忽略**；SkillMeta.extra 只带 `index_url/base_url/files`（inspect 另带 `endpoint`） | `min` 站 demo-extra 搜索正常；检索结果/install 输出均无 version 信息 |
| `files` 缺失 / `[]` / 非数组（字符串） | 回退为 `["SKILL.md"]`（search :45-47；fetch :73-75） | `r3-27/28/29` 三个安装全成功，`Files: SKILL.md` |
| `files` 内有非字符串/空串条目 | 逐条跳过（:78-79），其余照常 | `r3-41` 安装成功：`Files: SKILL.md, references/a.md` |
| `files` 内有 `../evil.md` | 校验失败 → **整包 fetch 返回 None**（日志警告 `advertised unsafe file path`） | `r3-26` rc=1；`logs/errors.log` 警告行 |
| `name` 含斜杠（设计 §5 `acme/demo`、`acme/social/x-writer`） | **search 正常列出**（原样保留）；**install/inspect-bundle 一律失败**（见 §2.3） | `r1-01` 搜索含 3 条；`r3-23/24` 安装 rc=1 |
| 大小写（`Demo-Case`） | search 原样保留；fetch 要求**逐字符精确等值**匹配（`e.get("name") == skill_name` :147） | `r3-31`（`Demo-Case` 精确）成功；`r3-32`（全小写 `demo-case`）rc=1 |
| 条目数 > limit | `parsed["skills"][:limit]` 先截断后过滤（无效条目也占名额） | `r1-16` limit=2 得前 2 条 |
| trust | well-known 一律 `community`（硬编码） | 所有输出 |

### 2.3 name 含斜杠：**当前 Hermes 无法安装设计 §5 的斜杠名**（关键阻塞）

两条独立代码路径都拦：

1. **wrapped identifier（search 打印的形状，用户实际会复制安装的那个）**：`_parse_identifier` 对非 `index.json#` /非 `SKILL.md` 的 URL 一律 `base_url, skill_name = skill_url.rsplit("/", 1)`（`:119-124`）→ index 被推导为**父目录**的 index.json。
   - 实测：`install "well-known:.../ok/.well-known/skills/acme/demo"` → `GET .../skills/acme/index.json` 404 → `Error: Could not download '...'`，**rc=1**（`r3-24`）。
2. **fragment identifier（`.../index.json#acme/demo`，能正确解析到顶层 index 的唯一形式）**：index 命中、SKILL.md 也 200，但 `fetch` 第一步 `_validate_skill_name(parsed["skill_name"])` 以 `allow_nested=False` 校验 → `"acme/demo"` 含 `/` → `ValueError` → `fetch` 返回 None（`:66-69`）。
   - 实测 rc=1，且报错**误导**（见 §2.6），日志证据：
     `WARNING tools.skills_hub: Well-known skill identifier contained unsafe skill name: well-known:.../index.json#acme/demo`（`/tmp/hermes-r1-home/logs/errors.log`）
3. `inspect` 对 fragment 形式能显示 meta，但**没有 SKILL.md 预览**（bundle 为 None）——`r1-12-inspect-fragment.log`。

结论：**斜杠名 = 可发现不可安装**。设计 §5 的 `name: "acme/social/x-writer"` 形态与当前 Hermes well-known 适配器不兼容。

### 2.4 files 列表：信任但有校验

- `files` **被完全信任**作为"下载清单"：无上限、无数量/大小配额、不看 Content-Type、不校验 frontmatter。
- 逐条路径校验（`_validate_bundle_rel_path`，`tools/skills_hub_models.py:235-236`）：允许嵌套；拒绝绝对路径、`..`、空、Windows 冒号（`:` 防 ADS）。任一非法 → **整包失败**。
- 任一文件 HTTP 非 200 → **整包失败**（`:85-88`）。实测：files 列了 `assets/logo.png` 但服务器 404 的那一轮，inspect 面板显示 meta 但无预览、install 报 "stale index"（初始 fixture 缺文件时复现）。
- `files` 必须包含 `SKILL.md`（缺失则 `if "SKILL.md" not in downloaded: return None`，`:89-90`）。实测 `r3-25` rc=1。
- **二进制文件被静默转码破坏**：`_fetch_text` 用 `resp.text`（按 charset 解码，errors=replace），之后 bundle 作为**文本**写盘。实测 256 字节 PNG → 安装后 466 字节，含 106 个 U+FFFD（`ef bf bd`），无任何警告、安装 rc=0：

```
original : 256 bytes, sha256 4d85d1a8ab5f78fb3c154cd880527f6c8c5a68eb138f299708ca5dfe848a5167, first32 923c216fe0611757a94a46889adbee26...
installed: 466 bytes, sha256 1d1547fd7b96b9af58dfafb7641c14e70d07de9c54c8be50b812321b37d18210, first32 efbfbd3c216fefbfbd611757efbfbd4a46efbfbdefbfbdefbfbdefbfbd26efbf...
```

### 2.5 SKILL.md frontmatter 必填字段：**没有**（well-known 路径）

- install 的名字**不来自 frontmatter**：来自 index/identifier（`_validate_skill_name(parsed["skill_name"])` :66）。无 frontmatter 的 SKILL.md 照装不误（`r3-30` rc=0，目录 `fm-less/`，lock description 为空）。
- `inspect` 的 description 优先 frontmatter（`fm.get("description") or entry.get("description")` :57-58）；name 优先 frontmatter（:57）。
- frontmatter 只影响回显元数据，**不影响落盘/命名/校验**；对比 `UrlSource`（裸 URL）才依赖 frontmatter `name:`（缺则 URL slug 兜底，如 `r3-34` 的 `bar`）。
- 因此对 fde2e 服务端：frontmatter 是"体验字段"不是协议字段；但社区标准（agentskills.io/SKILL.md）建议至少 `name`+`description`，且 Hermes 的 UrlSource/其他 registry 依赖它。

### 2.6 失败时的错误信息（实测原文）

| 场景 | CLI 文案 | rc |
|---|---|---|
| 斜杠名（wrapped，index 404） | `Error: Could not download 'well-known:.../skills/acme/demo'.` + `Check the name with hermes skills search demo ...` | 1 |
| 斜杠名（fragment，名字校验拒） | `Error: '...index.json#acme/demo' is listed in the well-known index, but its files no longer exist upstream.` + `Stale index entry: the skill was likely renamed or removed by its author.` ← **误导** | 1 |
| files 里含 `../` | 同上"stale index"文案（同样误导） | 1 |
| files 无 SKILL.md | `Error: Could not download '...'` | 1 |
| files 里任一文件 404 | "stale index"（若 inspect 成功）或 "Could not download" | 1 |
| 大小写不匹配 | `Error: Could not download '...'` | 1 |
| index 404 / 坏 JSON / 形状错 / 非法查询 | search 静默 `No skills found matching your query.` | 0 |
| `inspect` 找不到 | `Error: Could not find '<id>' in any source.` | **0**（inspect 失败不返回非零） |

代码依据：stale-index 文案 `hermes_cli/skills_hub.py:659-665`；inspect 出口 `:491-512`。

### 2.7 缓存 / SSRF / 性能（对订阅语义有影响的旁路事实）

1. **index.json 客户端缓存 1h**（`INDEX_CACHE_TTL=3600`，`tools/skills_hub.py:44`；键 `well_known_index_<md5(url)>`，落 `$HERMES_HOME/skills/.hub/index-cache/`）。cacheprobe 实测：v1 搜索 1 次 GET → 改服务器内容为 v1+v2 → 再搜**仍 v1 且 0 新 GET** → 删除缓存文件后 → v1+v2 且 1 新 GET（计数 1→1→2）。**服务端 `Cache-Control: max-age=300`（design §5）对 Hermes 无效**——它自己管 1h；订阅新鲜度受此约束。
2. **SSRF/策略**：所有抓取过 `is_safe_url`（回环/私网默认拒，metadata IP 永远拒）+ 网站黑名单（默认关）；≤5 跳重定向逐跳复检。**真机验收 fixture 必须 `security.allow_private_urls: true` 或 `HERMES_ALLOW_PRIVATE_URLS=true`**（公网 fde2e.com 无此问题）。
3. **首启大索引成本**：不加 `--source` 的 `inspect/install` 走全源解析链（`:88-92, 258-273`），其中 `HermesIndexSource` 首次会下载 `hermes-index.json`——本机实测该文件 **53,877,812 字节**、从进程启动到 well-known 请求间隔约 8 分钟（`sample` 栈停在 TLS handshake/poll；缓存 6h，`skills_hub_search.py:27-28`）。`search --source well-known` 避开；裸 `install well-known:...` 在全新数据根上会付一次这笔成本。
4. **`search` 不带 `--source` 也能发现**：index miss 后 8s 预算内回退查询 well-known（`_INDEX_MISS_FALLBACK_IDS` :92、`_INDEX_MISS_FALLBACK_BUDGET` :96），实测 `r1-18` 无 `--source` 仍拿到 3 条 well-known 结果；但这是兜底通道，订阅集成应显式 `--source well-known`。
5. **`hermes skills tap` 只支持 GitHub 源**（`TapsManager`，`tools/skills_hub.py:386-420`）——**well-known 没有任何持久化源配置**（无 env/config 项，见 §0/§3.1）。

### 2.8 files 约束清单（给 fde2e well-known 服务端的硬约束）

> 依据 = 上述实测 + 代码；满足即被当前 Hermes（v0.22.1+/fork head）正确消费。

**index.json**
- [ ] 必须 200 + 合法 JSON，顶层 `{ "skills": [ ... ] }`，元素必须全为对象（**混入字符串会让 Hermes 端全量搜索静默为 0 结果**）。
- [ ] 每元素 `name`：非空字符串；**当前禁含 `/`**（要兼容现版 Hermes 必须用扁平名）；逐字符精确（大小写敏感）匹配；单路径段安全（无 `..`、`:`、绝对路径）；建议限 `^[a-z0-9][a-z0-9._-]*$` 并避开空格（校验器放行空格但 URL/目录名上不安全）。
- [ ] `description` 可选（缺失/非字符串会被强转，null→`"None"`，建议始终给字符串）。
- [ ] `files` 可选；**若给，必须是字符串数组且必须包含 `"SKILL.md"`**；条目为非空相对路径、无 `..`/绝对/冒号；**只列 UTF-8 文本文件**（二进制会被 Hermes 静默转码损坏——这是 Hermes 侧缺陷，服务端必须自己过滤，见 design §5 的"只列 UTF-8 文本"）。
- [ ] 不要给 `files` 里放未发布的文件：任一 404 → 整包安装失败。
- [ ] 额外字段（version/published_at/tags）当前被 Hermes 忽略：不影响兼容，但**设计 §6 的"客户端复刻 group/version/time 解析"拿不到这些字段**（适配器不透传）——需要在实现 change 里另订通道（如约定 `metadata`/专用插件）。
- [ ] 响应头：Content-Type 无所谓；`Cache-Control` 被 Hermes 忽略（客户端 1h 缓存）；无鉴权要求。
- [ ] 路径：站点任意前缀 + `/.well-known/skills/index.json`；查询 URL 去掉 `/index.json` 后必须以 `/.well-known/skills` 结尾（含尾 `/.well-known/skills/` 可）才有索引地址；`search` 从站点任意 URL 追加推导。
- [ ] 重定向可用（≤5 跳，逐跳 SSRF 复检）；强烈建议直出 200。

**逐文件 URL**
- [ ] `GET /.well-known/skills/<name>/SKILL.md` 与 `/.well-known/skills/<name>/<file>` 均 200；`<name>` 与 index 条目逐字符一致。
- [ ] **斜杠名现状不可安装在 Hermes 侧**：若坚持 design §5 的 `acme/social/x-writer` 命名，仅"发现面"可用，安装需等 Hermes 侧修复或走 fde2e 自有客户端（§2.9）。

### 2.9 Hermes 侧最小修复方案（按最小改动排序）

1. **修 index 推导（1 处，~3 行）**：`_parse_identifier`（`tools/skills_hub_sources.py:119-124`）改为按 `BASE_PATH` 切分推导 index：
   `prefix = skill_url.split(self.BASE_PATH + "/", 1)[0]; index_url = f"{prefix}{self.BASE_PATH}/index.json"`。
   效果：wrapped 形式 `well-known:.../skills/acme/demo` 能正确定位到顶层 index（修掉 404；也就支持了 design §5 的单一 index 契约）。实测当前该形式必然 404。
2. **放开嵌套名（2~3 处）**：`fetch` 里 `_validate_skill_name`（`:66-69`）对 well-known 改为逐段校验（或 allow_nested=True 的变体）；随之需要决定落盘目录名（`quarantine_bundle`/`record_install`/`_normalize_lock_install_path` 都假设单段名，`tools/skills_hub_models.py:227-250`）——两种策略：
   - a) 目录名扁平化（如 `acme--demo` 或末段 `demo`），identifier 保留全名；
   - b) 全链路支持 `skills/acme/demo/` 嵌套落盘（改 3+ 处，含 uninstall 的 rmtree 保护）。
3. **修文案**：斜杠名/非法 files 现在报 "listed in the index, but its files no longer exist upstream"（stale index），应改为 "invalid skill name / invalid file path"。
4. **可选**：给 `skills install` 加 `--source well-known` pin（现在 `source_id` 只有 do_update 用），避免全源轮询的 53MB 索引成本与慢源回退。
5. 若以上上游改动短期不做：**fde2e 订阅客户端不要复用 `hermes skills install` 语义**，按 design §6 自研摄取（自己解析 index、自己决定 name→目录映射与 marker 命名空间），只在兼容子集（扁平名+文本 files）上复用 Hermes CLI。可把 §2.8 清单当双方兼容契约。

---

## 3. R3：Hermes 原生入口可行性

### 3.1 原生入口与结果（全部真机跑通/复现）

原生入口 = `hermes skills search <url> --source well-known` 发现 + `hermes skills install <identifier|SKILL.md URL> --yes` 安装（文档同：`website/docs/user-guide/features/skills.md:718-725`）。**没有** well-known 的 env/config 源配置；`hermes skills tap` 只管 GitHub。

| # | 命令（日志名） | 结果 |
|---|---|---|
| 1 | `skills search "<site>/ok" --source well-known` | 3 条（含 2 个斜杠名）· rc=0 · `r1-01/r1-14` |
| 2 | `skills install "<site>/ok/.well-known/skills/demo-flat/SKILL.md" --yes`（**裸 SKILL.md URL**） | 成功，3 文件落盘 · rc=0 · `r3-20` |
| 3 | `skills install "well-known:.../demo-flat" --yes`（search 输出的 identifier） | `already installed ... Use --force` · rc=0 · `r3-21`（但**仍全量下载后才判重**） |
| 4 | 同上 `--force` | 重装成功 · rc=0 · `r3-22` |
| 5 | `skills install "well-known:.../index.json#acme/demo" --yes`（斜杠名） | 失败 · rc=1 · 误导文案（§2.6）· `r3-23` |
| 6 | `skills install "well-known:.../acme/demo" --yes`（wrapped 斜杠名） | 失败 · rc=1 · `r3-24` |
| 7 | `skills install "well-known:.../min4/.../demo-files-mixed" --yes` | 成功（files 混入 123/"" 被跳过）· rc=0 · `r3-41` |
| 8 | 裸 URL 源：`skills install "<site>/extra/foo/SKILL.md" --yes` | 成功，frontmatter 取名 `foo-skill`，连带 `references/ref.md` · `r3-33` |
| 9 | 裸 URL 源无 frontmatter：`.../extra/bar/SKILL.md` | 成功，URL slug 兜底 `bar` · `r3-34` |
| 10 | `skills list` | 8 个 hub-installed（well-known×6、url×2）· `r3-35`（后加 category 装第 9 个） |

"**能不能对 fixture 站跑通**"——**能**（扁平名 + 文本 files 子集；search/inspect/install/check/update 全链路）。

### 3.2 落盘位置与目录结构

根：`$HERMES_HOME/skills/`（本机 `/tmp/hermes-r1-home/skills/`）：

```
skills/
├── Demo-Case/SKILL.md                 # 大小写原样保留
├── bar/SKILL.md                        # url 源，slug 兜底名
├── demo-empty-files/SKILL.md
├── demo-files-mixed/{SKILL.md, references/a.md}
├── demo-files-str/SKILL.md
├── demo-flat/{SKILL.md, references/a.md, assets/logo.png}   # 二进制已被转码破坏（§2.4）
├── demo-min/SKILL.md
├── fm-less/SKILL.md                    # 无 frontmatter 照装
├── foo-skill/{SKILL.md, references/ref.md}
├── probes/cache-v2/SKILL.md            # --category probes → 嵌套一级
├── .usage.json (+.lock)
└── .hub/
    ├── lock.json                       # 安装台账（见 §3.3）
    ├── audit.log                       # "2026-11-14T15:29:08Z INSTALL demo-flat well-known:community safe sha256:6167245f07e0dd58"
    ├── quarantine/                     # 安装暂存（scan 后 move 走）
    ├── index-cache/                    # hermes-index.json(53MB)/well_known_index_<md5>.json/...
    └── scan-cache/
```

### 3.3 lock 形态（字段与 hash）

`$HERMES_HOME/skills/.hub/lock.json`（写入逻辑 `tools/skills_hub.py:335-370`；实测条目节选）：

```json
"demo-flat": {
  "source": "well-known",
  "identifier": "well-known:http://127.0.0.1:18973/ok/.well-known/skills/demo-flat",
  "trust_level": "community",
  "scan_verdict": "safe",
  "content_hash": "sha256:2cb0416888d94500",          // 16hex（本地内容锚）
  "install_path": "demo-flat",
  "files": ["SKILL.md", "references/a.md", "assets/logo.png"],
  "metadata": { "index_url": "...", "base_url": "...", "endpoint": "...", "files": [...] },
  "scan_provenance": { "bundle_hash": "sha256:2cb0416888d94500e9640b5ceaece2d93519276b27e9c915b787819d3d12c4a1",  // 64hex
                       "scanner_version": "skills-guard-v10", "source": "well-known:...", "source_url": "well-known:...",
                       "verdict": "safe", "findings": [], "rules": [], "scanned_at": "...", "summary": "...", "fresh": true },
  "installed_at": "...", "updated_at": "..."
}
```

- **hash 形态**：`content_hash = sha256:<16hex>`；scan `bundle_hash = sha256:<64hex>`；公式 = 对 `sorted(rel_path + "\0" + file_bytes)` 的 SHA-256（`tools/skills_guard.py:763-785`）。**无 `v2:` 前缀、无 LF 归一** → 与 design §7 的跨端 `v2:<64hex>` 锚**不能逐字等价**（同构但需换算/归一；CRLF 会分叉）。
- **无 `source_revision` 字段**（metadata 里也没有）→ 更新检查无廉价探针可用。
- 另落审计行到 `.hub/audit.log`（格式 `TS INSTALL <name> <source>:<trust> <verdict> sha256:<16hex>`），以及 `.usage.json` 生命周期记录。

### 3.4 name 映射

| 上游 name | 落盘目录 | lock 键 | 说明 |
|---|---|---|---|
| `demo-flat` | `skills/demo-flat/` | `demo-flat` | 直映射 |
| `cache-v2` + `--category probes` | `skills/probes/cache-v2/` | `cache-v2`（install_path=`probes/cache-v2`） | 分类=一层目录（`r3-40` 实测 `Installed: probes/cache-v2`） |
| `Demo-Case` | `skills/Demo-Case/` | `Demo-Case` | **大小写原样保留** |
| 裸 SKILL.md URL 无 frontmatter | `skills/bar/` | `bar` | URL slug 兜底 |
| **`acme/demo`** | **无法落盘**（fetch 拒绝） | — | 现版 Hermes 上不存在此映射 |
| `acme/social/x-writer` | 无法安装 | — | 同上 |

### 3.5 重复安装 / 升级行为

- **重复安装**（不带 `--force`）：先完成完整解析+下载（服务器收到全部文件 GET），再查 lock → `Warning: 'demo-flat' is already installed at demo-flat` + `Use --force to reinstall.`，rc=0、无状态变化（`r3-21`）。
- **`--force`**：同文案警告但继续重装；scan 命中缓存（`Scan provenance: cached`，hash 不变）；lock `updated_at` 刷新（`r3-22`）。
- **`skills check <name>`**：**每次都全量下载 bundle 再比 hash**（well-known 无 revision 探针、lock 无 `source_revision`；实测每次 check 触发该技能全部 3 个文件 GET；`skills_hub_install.py:264-331`）。
  - 改上游前：`up_to_date`（`r3-36`，本地 SKILL.md sha256 `b6e039e2…`）
  - 改上游后：`update_available`（`r3-37`）
- **`skills update demo-flat`**：走 `do_install(source_id="well-known")` 重装 → `Updated 1 skill(s).`（`r3-38`）；本地文件更新（sha256 `b6e039e2…` → `93dc6aaa…`，`r3-39`）；再 check 回 `up_to_date`。
- 本地改动保护：`update` 默认跳过有本地编辑的技能（`_has_local_edits`），需 `--force` 覆盖（未实测，代码 `hermes_cli/skills_hub.py:1029-1095`）。

### 3.6 失败复现（可直接重放；fixture 需按 §0.3 重建 + 服务器 + env）

```bash
# 公共前置：/tmp/hermes-r1/setup-fixture.sh 建站；下面 H 为隔离包装脚本
# H='HERMES_HOME=/tmp/hermes-r1-home HERMES_ALLOW_PRIVATE_URLS=true ~/.local/bin/hermes'
# /usr/local/bin/python3 -u -m http.server 18973 --bind 127.0.0.1 --directory /tmp/hermes-r1/fixture-root 2>/tmp/hermes-r1/server.log &

# 复现 1：斜杠名（fragment 形式）——应 rc=1，报 "stale index"（误导）
H skills install "well-known:http://127.0.0.1:18973/ok/.well-known/skills/index.json#acme/demo" --yes
# 原始输出：
#   Fetching: well-known:.../index.json#acme/demo
#   Error: '...index.json#acme/demo' is listed in the well-known index, but its files no longer exist upstream.
#   Stale index entry: the skill was likely renamed or removed by its author. ...
#   rc=1（errors.log 对应行：WARNING ... Well-known skill identifier contained unsafe skill name: ...）

# 复现 2：斜杠名（wrapped 形式）——index 被按父目录推导 → 404
H skills install "well-known:http://127.0.0.1:18973/ok/.well-known/skills/acme/demo" --yes
#   Error: Could not download 'well-known:.../acme/demo'.   rc=1

# 复现 3：files 缺 SKILL.md
H skills install "well-known:http://127.0.0.1:18973/nofiles/.well-known/skills/no-skill-md" --yes
#   Error: Could not download '...'   rc=1

# 复现 4：files 含路径穿越（客户端拒绝，服务器不会收到 ../evil 请求）
H skills install "well-known:http://127.0.0.1:18973/unsafe/.well-known/skills/unsafe-paths" --yes
#   Error: '...' is listed in the well-known index, but its files no longer exist upstream.  rc=1

# 复现 5：大小写不匹配（index 名为 Demo-Case）
H skills install "well-known:http://127.0.0.1:18973/case/.well-known/skills/demo-case" --yes   # rc=1
```

---

## 4. 阻塞点清单（按严重度）

| # | 阻塞点 | 影响 | 处置建议 |
|---|---|---|---|
| B1 | **斜杠名不可安装**（name 校验 allow_nested=False + wrapped 形式 index 推导错误，两条独立缺陷） | design §5 的 `acme/social/x-writer` 供给面安装不可用；仅发现面可用 | 短期：服务端先出扁平名兼容；中期：按 §2.9-1/2 修 Hermes；或 design §6 自研客户端 |
| B2 | **二进制文件被静默转码破坏**（256B→466B/106×U+FFFD，rc=0 无警告） | files 若误列二进制 → 安装了损坏文件且心智上"成功" | 服务端严格执行"只列 UTF-8 文本"（design §5 已写，需实现端把守）；Hermes 侧可加 Content-Type/解码校验 |
| B3 | **index 条目非对象 → 整个 well-known 搜索静默归零**（AttributeError 被吞） | 上游一个坏条目 = 该站全站不可发现，且无任何提示 | 服务端 schema 校验（禁止非对象条目）；Hermes 侧 entry 级容错（`isinstance(e, dict)`） |
| B4 | **错误文案误导**（斜杠名/非法 files 报 "stale index entry / files no longer exist upstream"） | 排障方向被带偏 | 改文案（§2.9-3）；或在 R1 报告/change 中登记为已知缺陷 |
| B5 | **客户端 index 缓存 1h**，忽略 `Cache-Control` | 发布后最坏 1h 才可见；"秒级实时"原则的产品面上需说明（订阅同步节奏可接受） | 服务端无法缩短；若需即时性，走 fde2e 自有客户端的订阅/推送通道 |
| B6 | **version/published_at 等字段不透传**（SkillMeta.extra 只有 index_url/base_url/files） | design §6"客户端复刻 group/version/time 解析"在 Hermes 原生适配器上无数据可依 | 兼容子集内放弃跨源版本解析；或自研客户端；或提议上游扩展 extra 透传 |
| B7 | **install 全源轮询 + 首启 53MB hermes-index 下载**（本机网络约 8 分钟） | 全新 Hermes 环境首次 well-known 安装的体验/超时风险 | 给 install 加源 pin（§2.9-4）；文档注明首启成本 |
| B8 | hash 锚不一致：Hermes `sha256:<16hex>`(本地)/`sha256:<64hex>`(scan)，无 `v2:`、无 LF 归一 | design §7 跨端 `v2:<64hex>` 对拍需换算层（CI 对拍不能直接逐字） | 契约层明确换算规则（path\0content sorted 同构；LF 归一需双方一致） |
| B9 | 本地 fixture 验收需 `allow_private_urls`（回环 SSRF 默认拦） | E2E 脚本要带 env，否则全部为空/失败 | 验收脚本固化 `HERMES_ALLOW_PRIVATE_URLS=true`（或用公网 alpha 域） |

**非阻塞（已确认可用）**：扁平名 search/inspect/install/check/update 全链路、裸 SKILL.md URL 安装、missing files 回退、大小写保留、category 落位、重复安装/--force/升级。

---

## 5. 进程回收记录与防污染声明

**起过并已回收的常驻进程**：

| 进程 | PID | 起 | 回收 | 验证 |
|---|---|---|---|---|
| `python3 -m http.server 18973`（fixture 站 ①） | 70682 | 22:56 | `kill -TERM 70682`（23:37） | `lsof -ti :18973` 空；`pgrep -fl "http.server 18973"` 空 |
| 同款（重启一次做 min4 探针 ②） | 90547 | 23:39 | `kill -TERM 90547` | 同上，`port 18973 free` |
| inspect 探针卡住的 hermes CLI | 75064 | 23:07 | `kill -TERM`（一度 `-9`） | `pgrep -fl "skills inspect"` 空 |
| 后台 Bash 任务 4 个（fixture server、inspect 探针[killed]、四连 inspect、install 套件） | — | — | 全部 exit/killed（含 task-notification 确认） | `pgrep -fl "skills install\|search\|inspect"` 空 |

**防污染**：所有写操作限定在 `/tmp/hermes-r1/`、`/tmp/hermes-r1-home/`、`/tmp` 报告文件；用户真实 HERMES_HOME（`~/Dev/fde2e-omni-deps/hermes-data`、`~/.hermes`）未被读写为数据根；主仓/fork/runtime 检出未修改（runtime 检出里 `web/index.html` 的 `M` 修改时间为 2026-10-31 21:17，早于本会话，非本次产物；安装副本 `git status` 干净）。仅有的只读操作：读取以上仓库代码、用隔离 HOME 运行 `~/.local/bin/hermes` CLI、一次性 `hermes --version` 查询。

**证据索引**：命令原始输出 `/tmp/hermes-r1/logs/r1-*.log|json`、`r3-*.log`（67 文件）；服务器访问日志 `/tmp/hermes-r1/logs/server.log`（及 `/tmp/hermes-r1/server.log`，97 行）；fixture 构建脚本 `/tmp/hermes-r1/setup-fixture.sh`；探针脚本 `/tmp/hermes-r1/run-inspects.sh`、`run-installs.sh`、`h.sh`、`driver-search-exc.py`；隔离数据根 `/tmp/hermes-r1-home/`（含 lock.json、audit.log、index-cache、logs/errors.log）。

---

## 6. 一页速览（供 change/任务收口直接引用）

- **发现面**：`hermes skills search <site URL> --source well-known` → 唯一 GET `/.well-known/skills/index.json`；名字/描述原样给出；**不做任何前置 schema 校验**（坏数据表现为静默空结果）。**无持久化源配置**（tap 只支持 GitHub）——"订阅"必须由 fde2e 侧实现。
- **安装面**：`hermes skills install <SKILL.md URL | well-known:...>` 在"扁平名 + UTF-8 文本 files（含 SKILL.md）"子集内完全可用；落盘 `$HERMES_HOME/skills/<name>`（或 `<category>/<name>`）；lock `sha256:<16hex>`（本地）/`sha256:<64hex>`（scan）；重复安装需 `--force`；升级 = 全量重下载比对（无 revision 探针）。
- **硬阻塞**：斜杠名（design §5 主形状）**安装不可用**（两条独立缺陷：父目录 index 推导 + allow_nested=False），且报错误导；二进制被静默破坏（服务端必须自己过滤）；非对象 index 条目使该站搜索全量归零。
- **最小修复**（Hermes 侧，若获授权）：按 `BASE_PATH` 切分推导 index（3 行）+ well-known fetch 放开嵌套名（需先定目录命名策略）；否则走 design §6 自研客户端并按 §2.8 契约对表。
