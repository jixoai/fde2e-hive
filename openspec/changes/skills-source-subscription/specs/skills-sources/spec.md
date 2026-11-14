# skills-sources Specification (delta: skills-source-subscription)

## ADDED Requirements

### Requirement: 第三方源注册表

Skills 节点 SHALL 以 `sources` 对象登记第三方技能源，字段至少包含
`kind ∈ github-repo|well-known|fde2e-node|skills-sh|url`、`endpoint`、`path/ref`、
`auth_ref`（只存 secret 引用，不存明文）、`trust`、`import_policy`、`enabled`、
`last_sync_at`、`last_error`。源管理 SHALL 只对 admin 会话开放，且每次变更写账本。
`price/amount/currency` 等价格字段 MUST NOT 进入源 schema（价格只在合同侧）。

#### Scenario: 登记一个源

- **WHEN** admin 创建 `{kind:"github-repo", endpoint:"github.com/acme/skills", path:"skills/"}` 的源
- **THEN** 返回源对象（不含凭据），账本出现 `grant_change`；列表可见 `enabled=true`

#### Scenario: 非法源被拒

- **WHEN** 提交未知 `kind`、私网 endpoint、缺失 auth 引用或价格字段
- **THEN** 400/422 拒绝并点名字段；不产生源记录

### Requirement: 源摄取幂等且只产生草稿

摄取 SHALL 从源读取 SKILL.md（遵循社区目录约定），计算统一内容锚，与既有技能按
`name + content_hash` 比对；新内容 MUST 落为 `draft`，MUST NOT 直接修改 `published`；
已发布内容变化 SHALL 生成新 draft；源内删除 SHALL 标记 `source_gone`，MUST NOT 静默删除
已发布技能。每次摄取 SHALL 记录 `source_sync`/`skill_ingest` 审计事件。

#### Scenario: 连续两次摄取零变更

- **WHEN** 同一源无变化地运行两次摄取
- **THEN** 第二次不新增 draft、不改 published，审计记录 0 新增/0 变更

#### Scenario: 上游内容变化

- **WHEN** 已发布技能的上游内容 hash 改变
- **THEN** 生成一条新 draft（lineage 保留 source 与旧链），published 内容保持到人工发布

#### Scenario: 源删除不静默下架

- **WHEN** 上游删除某技能目录
- **THEN** 该技能被标记 `source_gone` 并进入收件箱；已发布版本不自动删除

### Requirement: 社区发现端点

节点 SHALL 对外提供 `GET /.well-known/skills/index.json`，仅列 `published` 且未撤回的技能，
每项含 `name`、`description`、`files[]`；`files` MUST 全部为 UTF-8 文本且 MUST 含
`SKILL.md`；并 SHALL 提供 `/<name>/SKILL.md` 与 `/<name>/<file>` 直出。响应 SHALL 可缓存
（明确 Cache-Control）但不含任何凭据。

#### Scenario: 标准客户端可发现

- **WHEN** 遵循 Agent Skills 的客户端请求 `/.well-known/skills/index.json`
- **THEN** 200，schema 合规，至少一个 published 技能，files 含 SKILL.md

#### Scenario: 草稿/撤回不可见

- **WHEN** 技能为 draft 或 revoked
- **THEN** index 与逐文件路径都不出现该技能（404）

### Requirement: 跨端内容锚单一信源

跨源/跨端内容身份 SHALL 统一使用 `v2:<64 hex>` 锚；截断哈希（如 Hermes
`sha256:<16 hex>`）MUST NOT 作为跨源身份。系统 SHALL 提供从 Hermes 已装目录、
skills.sh lockfile、Skills bundle 三种来源换算到 v2 的参考实现与 CI 对拍向量。

#### Scenario: 三来源同锚

- **WHEN** 同一 fixture 技能分别经三种来源计算
- **THEN** 三个 v2 锚逐字相等；CI 对拍向量失败即红

### Requirement: 多源订阅与故障隔离

消费端 SHALL 支持多个源订阅（subscribe / discover-only），每源独立凭据引用、marker
命名空间与失败退避；单源不可达/401/500 MUST NOT 阻塞其它源。

#### Scenario: 单源故障隔离

- **WHEN** 两个源中一个返回 500
- **THEN** 另一源照常同步；故障源进入退避并在状态/告警中可见

### Requirement: 源优先级（分组 + 组内同级 + 版本/时间）

同名技能由多个源提供时，胜者 SHALL 按以下**严格顺序**决定（Owner 2026-11-14 决策）：

1. **组间**：`source.group` 升序；不同组之间 MUST 只比较 group，MUST NOT 再用版本/时间跨越组比较。
2. **组内同级**：同 group 的源视为同级，先比 **semver 版本号**（缺失视为 `0.0.0`，预发布低于同号正式版）；
   版本相同再比 **发布时间** `published_at`（新者优先）。
3. 仍相同则以 `source.id` 字典序兜底并写 `tie_break` 审计（保证确定性，禁止随机）。

`enabled=false`、`mode=discover-only`、`source_gone` 的技能 MUST NOT 参与胜出；
败者 MUST NOT 被删除，MUST 可经 `?source=<id>` 显式读取；每次多候选解析 SHALL 写
`source_resolution` 审计（候选源+版本、胜者、落败原因）。

#### Scenario: 组间优先于版本

- **WHEN** 组 10 的源提供 v1.0.0，组 20 的源提供 v9.9.9
- **THEN** 组 10 的 v1.0.0 胜出；不因版本更高而跨组取胜

#### Scenario: 组内先版本后时间

- **WHEN** 同组两源分别提供 v1.9.0 与 v1.10.0
- **THEN** v1.10.0 胜出（语义版本比较，不是字符串比较）

#### Scenario: 组内版本相同比时间

- **WHEN** 同组两源都提供 v2.0.0，发布时间分别为 11-10 与 11-14
- **THEN** 11-14 的胜出；若时间也相同则按 source.id 字典序并写 tie_break 审计

#### Scenario: 败者仍可取

- **WHEN** 同名技能被两个源提供且有胜者
- **THEN** 带 `?source=<loser-id>` 的读取仍返回败者内容；详情页列出被压制候选

### Requirement: 订阅节奏双模式

每个源 SHALL 支持 `mode ∈ manual|auto`：manual 仅由显式触发（API/CLI/UI）执行；
auto 由服务端调度器按 `interval`（≥15m）触发。两种模式 MUST 共用同一摄取实现、产出相同
（draft-only + 审计）。同一源同一时刻 MUST 至多一个 running 同步（幂等锁）。

#### Scenario: 自动同步失败退避不风暴

- **WHEN** auto 源连续失败
- **THEN** 按 1m/2m/4m… 上限 interval 退避；连续 5 次置 degraded 并在收件箱可见；
  其它源不受影响；手动 `force=true` 可立即重试

#### Scenario: 调度状态可恢复

- **WHEN** 服务进程重启
- **THEN** 从 DB 的 last_sync_at/next_sync_at/failure_count 恢复调度，不丢已排队任务、不重复并发

### Requirement: 源身份与 manifest 验签

消费端 SHALL 从节点 `/api/node-info` 获取公钥并对签名 manifest 验签；首次使用 SHALL
以 TOFU 记录 per-source 公钥指纹；验签失败 MUST fail-closed（本轮拒绝落盘）；公钥变化
MUST 要求显式重新 pin。

#### Scenario: 篡改 manifest 被拒

- **WHEN** manifest 内容被篡改或签名不匹配
- **THEN** 客户端拒绝本轮同步，已安装技能不变，报告验签失败

#### Scenario: 换钥需重 pin

- **WHEN** 节点公钥变化而本地仍是旧指纹
- **THEN** 同步暂停并提示显式重 pin；不自动信任新钥

### Requirement: Hive 只读治理投影

Hive SHALL 通过只读 BFF 投影源清单/摄取状态（`skills:manage` 门），MUST NOT 存储源凭据
或成为第二技能真值源；响应与页面 MUST NOT 出现凭据明文。

#### Scenario: 无凭据投影

- **WHEN** admin 打开 Hive 的 Skills 源管理页
- **THEN** 可见源 kind/endpoint/enabled/最后同步/错误；响应体不含 auth_ref 明文或 secret
