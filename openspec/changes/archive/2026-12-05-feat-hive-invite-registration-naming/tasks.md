# Tasks: feat-hive-invite-registration-naming

## 1. 规格与映射

- [x] 1.1 建立 change 三件套（proposal/tasks/specs），明确「邀请注册」/「Invite registration」命名与「邀请码」凭证边界
- [x] 1.2 输出改名映射：`invites` → `invite-registrations`、导航/路由/API/CLI/类型/查询键/DB
- [x] 1.3 记录保留项：注册模式 `invite`、能力 slug `invites:*`、审计事件 ID（附理由）

## 2. Web 用户面

- [x] 2.1 `nav-items`：标题「邀请注册」、URL `/invite-registrations`、面包屑元信息、搜索关键词
- [x] 2.2 `router`：canonical 路由改 `/invite-registrations`，删除旧 `/admin/invites` 与 `/invites` 兼容跳转
- [x] 2.3 页面改名 `invite-registrations-page.tsx`：标题/描述/按钮/空态/筛选摘要/错误/tooltip 统一「邀请注册」；凭证列/复制仍用「邀请码」
- [x] 2.4 创建/吊销对话框与一次性凭证提示：功能名用「邀请注册」，凭证字段用「邀请码」
- [x] 2.5 注册页/注册表单：邀请模式文案体现「邀请注册」，字段与校验仍用「邀请码」
- [x] 2.6 命令面板：导航项与关键词覆盖中文「邀请注册」与英文「Invite registration」
- [x] 2.7 能力目录组名/描述、审计分类/摘要、labels、状态 kind、错误文案与注释统一
- [x] 2.8 `hooks/api`：DTO/类型/hook/query key/API 方法改名；`invite-grants` 适配层改名
- [x] 2.9 更新 web 单测与 390 断点测试；全仓无 `邀请码` 作为功能名（凭证字段除外）

## 3. Server / API / DB

- [x] 3.1 API 路由与 operationId：`/api/admin/invite-registrations`、`security-admin-invite-registrations-*`；响应 `inviteRegistration`
- [x] 3.2 DTO/处理器/helpers 改名；注册 leg 的公开文案与审计显示统一「邀请注册」
- [x] 3.3 CLI parity 元数据：`hive invite-registrations list|create|revoke`
- [x] 3.4 DB 迁移：表/列/索引/约束改名；能力组显示名与描述更新；Down 可回滚
- [x] 3.5 sqlc 查询文件与生成物重命名/重生成；原始 SQL 与测试 fixture 同步
- [x] 3.6 `go run ./cmd/hive spec emit` 更新 `server/api/openapi.json`；`spec check` 通过
- [x] 3.7 更新 Go server 测试（auth flows / security / DB ledger / migration）

## 4. CLI

- [x] 4.1 Go CLI 命令族 `hive invite-registrations list|create|revoke`；请求路径与响应解包改名
- [x] 4.2 `hive gen` 重生成 `operations_generated.go`；`TestGeneratedTableFresh`/`TestOpenAPICoverage` 通过
- [x] 4.3 更新 Go CLI 测试、`cli/README.md`、e2e 脚本与 README
- [x] 4.4 更新 legacy `openapi/hive.openapi.json` 与 `apps/cli` 生成物，`generate --check` 通过

## 5. 文档与当前规格

- [x] 5.1 根 README / server README / deploy 文档用户面术语同步（凭证语境保留「邀请码」）
- [x] 5.2 更新 `openspec/specs/{console-ux,accounts,api-tokens,hive-cli}` 中旧路径/旧命令/旧术语
- [x] 5.3 不修改 `openspec/changes/archive/**` 与 `attic/**`

## 6. 验证门禁

- [x] 6.1 `pnpm --filter @fde2e-hive/web typecheck`
- [x] 6.2 `pnpm --filter @fde2e-hive/web test`
- [x] 6.3 `cd server && go test ./... -count=1`
- [x] 6.4 `cd cli && go test ./... -count=1`
- [x] 6.5 `pnpm lint:cli`（spec lint-cli + 生成表/覆盖）
- [x] 6.6 `pnpm --filter @fde2e-hive/cli test` + `generate:check`
- [x] 6.7 `cd server && go run ./cmd/hive spec check`
- [x] 6.8 `openspec validate feat-hive-invite-registration-naming --strict`
- [x] 6.9 关键词审计：功能名无遗留 `邀请码`/`invites`（凭证字段、内部枚举、权限/审计 ID 例外）

## 7. 审查门禁（三轴，独立子代理）

- [x] 7.1 A 安全红队：旧 API/旧 CLI/旧路由无残留入口；权限与审计无回退（以 grep + server/httpapi 安全测试覆盖）
- [x] 7.2 B 功能与链路红队：列表/创建/吊销/注册核销/CLI 全链路命名与行为一致（server + CLI 测试覆盖）
- [x] 7.3 C 视觉与设备红队：导航、页面、空态、错误态、390 断点截图证据
  - 2026-12-05 补生产截图：`/invite-registrations` 列表/创建弹窗 + `/register` 在 390/1440；
    无横向溢出，功能名统一“邀请注册”，凭证字段“邀请码”保留；错误态复用既有 ErrorState，
    本 change 无布局变更，未单独造错。证据 `.worktrees/hive-program/evidence/invite-naming-20261205/`。
  - 备注：控制台移动端触控尺寸为既有样式，本 change 未改布局，不扩大处理。
- [x] 7.4 P0/P1 清零；P2 记录 backlog（本批未发现 P0/P1）
