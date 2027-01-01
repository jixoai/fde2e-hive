# console-ux Specification (delta: feat-hive-bugsink-setup-steps)

## ADDED Requirements

### Requirement: 错误监控接入向导的 Steps 三步语义

`/apps/bugsink/setup` 接入向导 SHALL 以页面级共享 `Steps`（`variant="default"`）组织三步：
`project`（选择项目）→ `dsn`（复制 DSN）→ `sdk`（写进 SDK 初始化配置）；`ariaLabel` MUST 为「接入向导步骤」，
步骤条 MUST 以 `ol`/`li` 呈现并带 `aria-current="step"`、`data-status`（`done`/`current`/`upcoming`）与内容区
`aria-labelledby`。页面 MUST NOT 再用手写编号圆圈（`1`/`2`/`3`）或平铺 3 张 `Card` 同屏展示三步，步骤标题 MUST
由 `Steps` 承担。步骤状态机由页面持有，`project`/`dsn`/`sdk` 为稳定步骤 id；每步只聚焦一个动作，页脚走
`Steps.footer`（`project` 步「下一步」；`dsn` 步「上一步 / 下一步」；`sdk` 步「上一步 / 去问题列表看看」）。

#### Scenario: 三步步骤语义与无手写编号

- **WHEN** 管理员打开 `/apps/bugsink/setup?project=7`
- **THEN** 呈现 `navigation` 名「接入向导步骤」的 3 个 `data-slot="step"`（`project`/`dsn`/`sdk`），当前步带
  `aria-current="step"` 且内容区以其标题命名；页面无手写编号圆圈、无平铺 `Card` 结构

#### Scenario: 前进、后退与已完成步回跳保留状态

- **WHEN** 用户选择项目后依次点「下一步」到 `dsn`、再到 `sdk`，在 `sdk` 步切换语言后点击已完成步 `project` 回跳，
  或点「上一步」返回
- **THEN** 步骤切换写 `aria-current="step"` 只落在当前步；回跳/返回后已选项目与已选语言保留，不重置、不重发已缓存请求

### Requirement: 接入向导的约束与五态

`project` 步 MUST 覆盖项目列表加载（`role="status"` 骨架）、加载失败（`ErrorBlock` + 重试）、空列表（`EmptyState` +
刷新/查看项目列表动作）与正常（`Select`，`aria-label="选择要接入的项目"` + slug 文本）；无有效项目时 MUST NOT
可进入 `dsn` 步（「下一步」禁用且步内拦截）。`dsn` 步 MUST 覆盖 `useBugsinkSetup` 加载（`role="status"
aria-label="DSN 加载中"`）、失败（`ErrorBlock` + 重试）与成功（DSN + `CopyButton` + slug 说明，保留「DSN 会出现在
客户端代码里…」）；DSN 未成功加载时 MUST NOT 可进入 `sdk` 步（「下一步」禁用且步内拦截）。两层能力门
（`bugtracker:read` / `bugtracker:manage`）与 fallback 文案 MUST 保留；无 manage 能力 MUST NOT 请求 setup 接口。

#### Scenario: 项目约束拦截与重试

- **WHEN** 项目列表为空、加载失败或 `?project=` 指向不存在的项目
- **THEN** 「下一步」禁用且点击不切换步骤；加载失败/空态可按「重试/刷新项目」恢复后前进

#### Scenario: DSN 约束拦截与重试

- **WHEN** DSN 请求加载中或失败（如上游 503 `E_APP_UNAVAILABLE`）
- **THEN** `dsn` 步显示骨架或可重试 `ErrorBlock`（不吐上游原文），「下一步」禁用；重试成功后恢复并可进入 `sdk` 步

#### Scenario: 权限门与无 manage 不请求 DSN

- **WHEN** 具备 `bugtracker:read` 但无 `bugtracker:manage`
- **THEN** 呈现「接入信息仅管理员可见」+「返回项目列表」，且不发出 `/api/apps/bugsink/setup/` 请求

### Requirement: 接入向导 SDK 步与 URL 同步

`sdk` 步 MUST 保留四语言 `Tabs`（`aria-label="SDK 语言"`、`SDK_LANGUAGES`/`snippetFor`、`PlainTextBlock`、
`CopyButton` label「复制初始化片段」）、「如何确认接入成功」`Alert` 与页脚「去问题列表看看」Link（保留 `?project=`
透传）；MUST NOT 编造安装命令或新增「发送测试事件」。`?project=` URL 同步 MUST 保留（默认选第一项写 URL、切换项目写
URL）；直接打开带 `?project=` 的链接 MUST 落在可达的 `project` 步且不崩溃。窄屏 MUST 无横向溢出，页脚按钮与步骤触发器
触控高度 ≥44px（`max-md:h-11 pointer-coarse:h-11` / `max-md:min-h-11 pointer-coarse:min-h-11`）。

#### Scenario: SDK 步语言切换与问题列表链接

- **WHEN** 用户在 `sdk` 步在「浏览器 / Node.js / Python / Go」间切换
- **THEN** 对应语言片段与「复制初始化片段」按钮保留，页脚「去问题列表看看」指向 `/apps/bugsink/issues?project=<id>`

#### Scenario: 直接打开 ?project= 与窄屏触控

- **WHEN** 直接访问 `/apps/bugsink/setup?project=9`，或在 390 宽度下操作向导
- **THEN** 落 `project` 步并显示该项目（不存在时不可前进），步骤列表纵向排列、页脚按钮与步骤触发器带 44px 触控类、
  页面无横向溢出
