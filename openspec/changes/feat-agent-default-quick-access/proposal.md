# Proposal: feat-agent-default-quick-access —— AI 员工默认挂靠 HiveOwner + 可推导挂靠令牌与「AI 员工直达」入口

## Why

Owner 需求（原文）：

> 「1. HiveOwner作为超级管理员，默认权限上是挂靠了所有的AI员工。这就意味着，AI员工在生成的的时候，已经默认挂靠在它名下。它可以直接在员工管理的菜单那边，可以直接进行 account、hive、mail的访问（这个行为和超级管理员没关系，有挂靠关系，菜单中就会有这个东西）」

现状问题：

1. 新建 AI 员工（内部开号或 contact-hub 自动建号）不会默认挂靠给 HiveOwner，管理员需要手工在
   `/agent-attachments` 逐条创建挂靠关系；历史 AI 员工也存在无挂靠残留。
2. 挂靠令牌是一次性随机明文，只在签发/轮换响应里回显一次；受托方刷新页面后无法再取得可用的
   快速登录链接，只能轮换令牌（旧链接与旧令牌会话立即失效）。HiveOwner 名下挂靠了很多 AI 员工，
   每次都要轮换才能拿到链接，体验割裂。
3. hive 侧栏「员工管理」组整组 admin-only，非 admin 的受托方没有任何直达入口；管理员本人也只有
   「AI 员工挂靠」列表（无直达链接），没有「打开账号 / 打开 Hive / 打开邮箱」的一键入口。

## What Changes

- **默认挂靠**：
  - 新增配置 `HIVE_ADMIN_USERNAME`（`config.AdminUsername` → `httpapi.Config.AdminUsername`），
    默认管理员解析：按用户名查 `internal human admin active`，找不到则回退到最早创建的 active
    internal human admin；都不存在时跳过不失败。
  - `POST /api/admin/accounts` 创建 `actorKind=agent`（internal）时，在同一事务内插入默认挂靠
    （`mentor = 默认管理员`，`expires_at NULL`，`created_by = 操作人`），写
    `agent.attachment.create` 审计（`auto: true`、`reason: "default_owner"`）；响应形状不变。
  - contact-hub `ensureAgentAccount` 创建/找到 contact AI 员工后，幂等确保挂靠到最早 active
    internal human admin 并写审计（无管理员时静默跳过）。
  - 迁移 `0061_agent_default_owner.sql`：为所有 `internal` + `actor_kind=agent` 账号回填默认挂靠
    （已有 active 对不重复）；Up 以 `INSERT ... RETURNING` 临时表仅记录本次插入的行并只给这批行
    写 `migration:0061` 审计；Down 按迁移审计的 `attachmentId` 精确删行、先吊销其挂靠令牌并清理
    审计（任何手工行，含 `created_by IS NULL` 的历史行，均保留），可逆。
- **可推导挂靠令牌**：
  - 挂靠令牌明文改为由 `token row id + AUTH_SECRET`（HKDF-SHA256 隔离标签）确定性推导：
    `hive_` + base64url(HMAC-SHA256(key, "attachment-token\x00" + tokenID))，仍 43 字符后缀；
    DB 仍只存 `token_hash`，不存明文。
  - `CreateAttachmentToken` 接受应用侧生成的 `id`（UUIDv4）。
  - 新端点 `GET /api/agent-quick-access`（浏览器会话、internal）：列出当前账号作为 mentor 的
    有效挂靠，并在同一事务内为每个挂靠确保一枚「可推导」有效令牌：无有效令牌则签发；遇到旧式随机
    令牌（哈希不等于推导值）则升级轮换；重复调用幂等返回同一明文；不落任何明文/完整 URL 审计或日志。
  - 响应带 `quickLoginToken` / `quickLoginTokenPrefix` / `quickLoginTokenExpiresAt`，`no-store`。
- **前端**：
  - `nav-items.ts`：`requiresAgentAttachments?: boolean` 条目仅在「有有效挂靠」时显示（与是否
    admin 无关）；「员工管理」组取消组级 admin 限制，四个既有条目改为 `admin: true`，新增条目
    「AI 员工直达」(`/agent-quick-access`，`requiresInternal` + `requiresAgentAttachments`)。
  - `app-sidebar.tsx` / `hive-index-redirect.tsx`：hive internal 账号调用
    `useAgentQuickAccess` 取 `hasAgentAttachments` 传入 `visibleNavGroups`；失败/加载中为 false。
  - 新页面 `/agent-quick-access`：列表（桌面表格 / 移动卡片）展示挂靠的 AI 员工与三条直达链接
    （FDE2E 账号 / Hive 管理端 / 工作邮箱），新标签页打开 + 复制链接；五态（加载/空/错/权限不足/
    成功）；移动端 44px 触控、无横向溢出。

## Non-goals

- 不改动平行 lane 正在改的令牌登录会话兑换语义（`auth_token_login.go` / `session.go` 保持最小改动）。
- 不改 `agent-attachments-shared.tsx` 的既有文案（由平行 lane 负责）。
- 不引入新表：默认挂靠复用 `agent_attachments`，旧式随机令牌通过升级轮换收敛。
