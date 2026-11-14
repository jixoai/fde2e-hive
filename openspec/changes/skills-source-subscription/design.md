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

## 6. 消费端（Hermes 插件）

- `sources[]` 配置，每源 `id/base_url/cred_env/mode/group/include/exclude/verify_mode`。
- 同一套 group/version/time 解析规则在客户端**复刻**（共享测试向量），保证「服务端选谁」与
  「客户端装谁」一致。
- marker 命名空间按 `source.id`，互不覆盖；同名跨源冲突按 §2.2 选胜者，败者保留在
  `<mount>/.conflicts/<source-id>/` 供人工取用。
- 验签：`/api/node-info` 公钥 TOFU；`verify_mode=enforce` 失败即拒绝落盘。

## 7. 哈希锚

- 跨端统一 `v2:<64hex>`（对 `path\0content` 排序后整体 SHA-256，路径 UTF-8、LF 归一）。
- Hermes 的 `sha256:<16hex>` 仅作本地缓存键，**不得**用于跨源判等。
- CI 对拍：同一 fixture 在 Skills(tarball)、Hermes(installed)、skills.sh(lock) 三处换算后逐字相等。

## 8. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 自动同步打爆 GitHub 限额（匿名 60 req/h） | 全局令牌桶 + 每源请求预算 + 索引缓存 TTL；超限退避并标记 degraded |
| 源被冒充 | manifest 验签 + TOFU pin；新源默认 enforce |
| 摄取把脏内容带进 published | draft-only + 扫描门 + 人工发布 |
| 同名多源互相覆盖 | group/version/time 确定性规则 + 冲突审计 + 败者保留 |
| 二进制文件破坏 well-known | files 白名单只列文本；二进制走 bundle |
