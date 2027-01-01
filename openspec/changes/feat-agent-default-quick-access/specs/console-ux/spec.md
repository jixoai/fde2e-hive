# console-ux Specification (delta: feat-agent-default-quick-access)

## ADDED Requirements

### Requirement: 管理端 AI 员工直达入口与页面

hive 管理端「员工管理」组 SHALL 提供「AI 员工直达」（`/agent-quick-access`）条目，可见性由挂靠关系决定：当前账号有有效挂靠时出现（无论是否 admin），无挂靠、加载中或请求失败时隐藏；该条目 MUST NOT 仅凭 admin 身份显示。四个既有管理条目保持 admin-only。页面 MUST 以新标签页打开 FDE2E 账号 / Hive 管理端 / 工作邮箱三条链接并提供复制，遵守五态与移动端 44px 触控。

#### Scenario: 侧栏按挂靠关系显示直达条目

- **WHEN** hive 入口下，管理员或非管理员 internal 账号的 `GET /api/agent-quick-access` 返回非空 `items`
- **THEN** 侧栏出现「员工管理」组且仅包含「AI 员工直达」之外的 admin 条目对该账号仍为 admin-only；新条目「AI 员工直达」对该账号可见；无挂靠或查询失败时该条目隐藏且不崩溃

#### Scenario: 非 admin 有挂靠时可见员工管理组

- **WHEN** 非 admin internal 账号有有效挂靠
- **THEN** 侧栏显示「员工管理」组，其中只有「AI 员工直达」一项（员工列表/能力分配/邮箱管理/邀请注册仍隐藏）；无挂靠时该组整体不显示

#### Scenario: 直达页面五态与三条链接

- **WHEN** 用户打开 `/agent-quick-access`
- **THEN** 加载中显示骨架；失败显示可重试错误态；403/非内部显示权限不足态且不渲染列表；空挂靠显示「还没有挂靠的 AI 员工」并引导 `/agent-attachments`；成功时每行提供「FDE2E 账号」「Hive 管理端」「工作邮箱」三个 `target="_blank" rel="noopener noreferrer"` 链接（分别为 `account.fde2e.com/?token=…`、`hive.fde2e.com/?token=…`、`hive.fde2e.com/mail?token=…`）与复制按钮，并提示链接含访问令牌、请勿公开分享

#### Scenario: 直达页面移动端无溢出与触控尺寸

- **WHEN** 视口为 390px 宽
- **THEN** 列表切卡片形态，链接与复制按钮触控高度 ≥44px（`max-md:h-11 pointer-coarse:h-11`），页面无横向溢出
