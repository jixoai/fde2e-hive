# Tasks

- [x] 1.1 后端类型与校验：`chatModelConfig`/`chatGroupOverride`/`chatStoredConfig`（models 对象数组 + groupOverrides）；`chatNormalizeModelConfigs`（id/重复/displayName 空/64 字/控制字符/thinkingEffort 5 档/maxContextTokens 0→null、1..10000000）与 `chatNormalizeGroupOverrides`（仅 vip/svip、mode 合法、append upsert/overwrite 非空、model 归属校验）全部 400 `E_VALIDATION` + 字段定位
- [x] 1.2 后端存储升级：`chatDecodeStoredConfig`/`chatUpgradeLegacyModels` 读取旧 stored `models: []string` 自动升级为对象（displayName=id、null 元数据）；缺失 showModelSelector→true、groupOverrides→{}；无新表/新迁移
- [x] 1.3 后端解析链：`chatResolveGroupModels`（normal←vip←svip；inherit/append upsert/overwrite；未知组键=normal；model 继承/显式覆盖）
- [x] 1.4 管理端 GET/PUT `/api/apps/chat/config`：DTO 加 `models: ChatModelConfig[]`、`groupOverrides`（空对象非 null）；PUT 校验顶层 model 在非空 models 中；审计 meta 加 `groupOverrides` 组键列表与 normal `modelsCount`
- [x] 1.5 运行时：`/api/chat/public-config` 输出 normal 解析结果 + `models` 对象数组 + `groupKey:"normal"`；`GET /api/chat/config` 按登录用户 group_key 解析 `config.model`/`config.models`/`config.groupKey` 并始终输出 `key.groupKey`；`chatRuntimeConfigDTO`/`chatKeyPublicDTO` 字段更新
- [x] 1.6 测试：Go `apps_chat_test.go` 覆盖 normal 解析、vip append 按 id 替换整条+追加、svip 继承 vip 链（vip overwrite 时 svip append 基于 vip 结果）、overwrite、inherit、model 继承/显式覆盖与校验、public-config normal models+groupKey、`/api/chat/config` 按用户 group_key（DB 更新 group_key 模拟 vip/svip）、旧 stored `models: []string` 升级、各字段非法 400、审计脱敏
- [x] 1.7 管理页 `/apps/chat`：`api.ts` 类型（ChatModelConfig/ChatGroupOverride）；基础模型对象编辑表（shadcn Table/Input/Select/Button，增删行）+ VIP/SVIP 覆盖区（mode Select、inherit 隐藏并说明、append/overwrite 显示默认模型与模型表）；脏检测/保存载荷/blocker 含 models 与 groupOverrides；测试覆盖 GET 渲染、修改保存载荷、分组切换保存载荷、校验错误提示、旧空 models 渲染
- [x] 1.8 CLI `hive chat config get|set`：get 表格 MODELS 摘要 `id(displayName)` + GROUPS 摘要 `vip:mode/svip:mode`；set 保留当前 models/groupOverrides 原样回写、`--models` 保留同 id 元数据并补默认元数据、新增 `--models-json`/`--group-overrides-json`（字面量/文件路径/stdin）、互斥与非法 JSON 用法错误；`chat_test.go` 单测更新
- [x] 1.9 契约与生成物：OpenAPI `spec emit`/`spec check`/`spec lint-cli`、CLI `gen`/`gen --check` 与生成表一致；`go build ./...`、web `typecheck` 与全量测试通过

## 审查门禁（三轴独立子代理，P0/P1 清零才可勾完成）

- [ ] A 安全红队：PUT 校验绕过（重复 id、控制字符、越界、未知组键、model 越界）、审计脱敏、旧 stored 升级不丢数据、公开接口不泄露 VIP/SVIP 配置与 Key
- [ ] B 功能与链路红队：normal←vip←svip 继承链（append/overwrite/inherit、model 继承与显式覆盖）、public-config 与 `/api/chat/config` 分组解析、管理页/CLI 投影、旧数据升级
- [ ] C 视觉与设备红队：`/apps/chat` 模型编辑表与分组覆盖区（五态/移动端/表格可滚动/无障碍标签）、E2E 截图报告

> 证据路径：`.agents/reports/` / `evidence/`（由归档前补齐）；审查禁用 Codex，只用独立子代理。
