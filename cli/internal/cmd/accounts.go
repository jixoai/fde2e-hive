package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Accounts module (change hive-account-domains, task 6.3): every account-domain
// command lives under `hive accounts …`, grouped by domain module:
//
//	list|show|create|reset-password|set-status|set-role   employees / customers
//	grants get|grant|revoke|set                            direct capability grants
//	templates list|show|create|update|delete|apply|batch-apply
//	apps list|show|set-status|beta-add|beta-remove         app catalog / publish state
//	customers list|show|convert-lead                       external customer view
//	orgs list|show|create|set-status|members list|create|remove|role|
//	     invitations list|create|revoke|grants grant|revoke|apply-template
//	org-requests list|approve|reject                         admin org creation review
//
// Alpha zero compatibility: the old commands `hive subaccounts …` and
// `hive accounts capabilities|grant|revoke-capability|set-capabilities` are
// deleted with no aliases. Invoking them is an unknown command (exit 2) and
// stderr points at the replacement.

// legacyAccountsHints maps deleted `hive accounts …` subcommands to their new
// command paths. They are NOT registered as commands or aliases: only the
// unknown-command error carries the hint.
var legacyAccountsHints = map[string]string{
	"capabilities":      "旧命令已删除（Alpha 零兼容）：请改用 `hive accounts grants get <id>`。",
	"grant":             "旧命令已删除（Alpha 零兼容）：请改用 `hive accounts grants grant <id> --capability <slug>`。",
	"revoke-capability": "旧命令已删除（Alpha 零兼容）：请改用 `hive accounts grants revoke <id> --capability <slug> --yes`。",
	"set-capabilities":  "旧命令已删除（Alpha 零兼容）：请改用 `hive accounts grants set <id> --capability <slug> ... --yes`。",
}

// legacyTopLevelHints maps deleted top-level commands to their replacement.
var legacyTopLevelHints = map[string]string{
	"subaccounts": "旧命令已删除（Alpha 零兼容）：请改用 `hive accounts orgs members list [--org <id>]` / `hive accounts orgs members create <orgId>`。",
}

// groupRunE makes a non-runnable command group reject unknown subcommands as
// usage errors (exit 2) instead of silently printing help with exit 0. With no
// arguments it still prints help.
func groupRunE(cmd *cobra.Command, hints map[string]string) func(*cobra.Command, []string) error {
	return func(c *cobra.Command, args []string) error {
		if len(args) == 0 {
			return c.Help()
		}
		err := newUsageError(fmt.Sprintf("unknown command %q for %q", args[0], c.CommandPath()))
		if hint, ok := hints[args[0]]; ok {
			err = err.withHint(hint)
		}
		return err
	}
}

func newAccountsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "accounts",
		Short: "账号管理（员工 / 客户 / 组织 / 权限模板 / 应用，管理员）",
		Long: `账号域管理命令（管理员）。

员工与客户：list | show | create | reset-password | set-status | set-role
能力授予：  grants get | grant | revoke | set
权限模板：  templates list | show | create | update | delete | apply | batch-apply
应用目录：  apps list | show | set-status | beta-add | beta-remove
客户管理：  customers list | show | convert-lead
企业管理：  orgs list | show | create | set-status | members list | create | remove | role
            orgs invitations list | create | revoke
            orgs grants grant | revoke | apply-template
组织申请审核： org-requests list | approve | reject

旧命令 ` + "`hive subaccounts`" + ` 与 ` + "`hive accounts capabilities|grant|revoke-capability|set-capabilities`" + `
已按 Alpha 零兼容删除（无别名）：能力授予走 ` + "`hive accounts grants …`" + `，
组织成员走 ` + "`hive accounts orgs members …`" + `。`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newAccountsListCommand(a),
		newAccountsShowCommand(a),
		newAccountsCreateCommand(a),
		newAccountsResetPasswordCommand(a),
		newAccountsSetStatusCommand(a),
		newAccountsSetRoleCommand(a),
		newAccountsGrantsCommand(a),
		newAccountsTemplatesCommand(a),
		newAccountsAppsCommand(a),
		newAccountsCustomersCommand(a),
		newAccountsOrgsCommand(a),
		newAccountsOrgRequestsCommand(a),
		newAccountsAgentAttachmentsCommand(a),
	)
	command.RunE = groupRunE(command, legacyAccountsHints)
	return command
}

// validateEnum normalizes a flag value against its allowed enum. An empty value
// is returned as empty when allowEmpty is true.
func validateEnum(flag, raw string, allowEmpty bool, allowed ...string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		if allowEmpty {
			return "", nil
		}
		return "", newUsageError(fmt.Sprintf("--%s 不能为空（可用：%s）", flag, strings.Join(allowed, "、"))).withHint(fmt.Sprintf("示例：--%s %s", flag, allowed[0]))
	}
	for _, candidate := range allowed {
		if value == candidate {
			return value, nil
		}
	}
	return "", newUsageError(fmt.Sprintf("--%s 只能是 %s（收到 %q）", flag, strings.Join(allowed, "、"), raw))
}

func accountPath(id, suffix string) string {
	return "/api/admin/accounts/" + url.PathEscape(id) + suffix
}

func newAccountsListCommand(a *App) *cobra.Command {
	var (
		page      int
		pageSize  int
		search    string
		realm     string
		orgID     string
		actorKind string
		role      string
		status    string
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出账号（GET /api/admin/accounts；支持 --realm/--org 筛选）",
		Long: `列出账号（管理员）。

--realm internal|external 只返回对应 realm 的账号（员工 / 客户不混入）；
--org <id> 只返回该组织的成员账号（服务端列表暂不支持 orgId 参数，CLI 先读
组织详情 members 再在本地过滤当前页）；--actor-kind/--role/--status 可选筛选。
响应含 items/page/pageSize/total 时状态行照常打印到 stderr。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxAccountsPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxAccountsPageSize))
			}
			realmValue, err := validateEnum("realm", realm, true, "internal", "external")
			if err != nil {
				return err
			}
			actorKindValue, err := validateEnum("actor-kind", actorKind, true, "human", "agent")
			if err != nil {
				return err
			}
			roleValue, err := validateEnum("role", role, true, "admin", "user")
			if err != nil {
				return err
			}
			statusValue, err := validateEnum("status", status, true, "active", "banned")
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			if v := strings.TrimSpace(search); v != "" {
				query.Set("search", v)
			}
			if realmValue != "" {
				query.Set("realm", realmValue)
			}
			if actorKindValue != "" {
				query.Set("actorKind", actorKindValue)
			}
			if roleValue != "" {
				query.Set("role", roleValue)
			}
			if statusValue != "" {
				query.Set("status", statusValue)
			}
			path := apiclient.WithQuery("/api/admin/accounts", query)
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "账号列表")
			if err != nil {
				return err
			}
			items := envelope.Items
			if target := strings.TrimSpace(orgID); target != "" {
				orgValue, orgErr := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, orgPath(target, ""), nil)
				if orgErr != nil {
					return orgErr
				}
				memberIDs := map[string]bool{}
				for _, member := range objectSlice(objectOf(orgValue)["members"]) {
					memberIDs[stringValue(member, "accountId")] = true
				}
				filtered := make([]any, 0, len(items))
				for _, item := range items {
					if memberIDs[stringValue(objectOf(item), "id")] {
						filtered = append(filtered, item)
					}
				}
				items = filtered
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				account := objectOf(item)
				rows = append(rows, []string{
					output.Field(account, "id"),
					output.Field(account, "username"),
					output.Field(account, "displayName"),
					accountRealmCell(account),
					accountActorCell(account),
					firstNonEmpty(output.Field(account, "roleLabel"), output.Field(account, "role")),
					firstNonEmpty(output.Field(account, "statusLabel"), output.Field(account, "status")),
					output.Field(account, "createdAt"),
				})
			}
			return a.writeList(auth.Resolved, items,
				[]string{"ID", "USERNAME", "DISPLAY", "REALM", "ACTOR", "ROLE", "STATUS", "CREATED"}, rows)
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxAccountsPageSize))
	command.Flags().StringVar(&search, "search", "", "按用户名/显示名搜索")
	command.Flags().StringVar(&realm, "realm", "", "按 realm 筛选：internal|external")
	command.Flags().StringVar(&orgID, "org", "", "按组织 id 筛选（只返回该组织活跃成员）")
	command.Flags().StringVar(&actorKind, "actor-kind", "", "按主体类型筛选：human|agent")
	command.Flags().StringVar(&role, "role", "", "按角色筛选：admin|user")
	command.Flags().StringVar(&status, "status", "", "按状态筛选：active|banned")
	return command
}

func accountRealmCell(account map[string]any) string {
	return firstNonEmpty(output.Field(account, "realmLabel"), output.Field(account, "realm"))
}

func accountActorCell(account map[string]any) string {
	return firstNonEmpty(output.Field(account, "actorKindLabel"), output.Field(account, "actorKind"))
}

func newAccountsShowCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "查看账号详情（GET /api/admin/accounts/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("账号 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, accountPath(id, ""), nil)
			if err != nil {
				return err
			}
			account := unwrapAccount(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, accountDetailRows(account))
			})
		},
	}
}

// unwrapAccount accepts either a bare account object or the {account: {...}}
// envelope used by create/reset responses.
func unwrapAccount(value any) map[string]any {
	object := objectOf(value)
	if inner, ok := object["account"].(map[string]any); ok && len(inner) > 0 {
		return inner
	}
	return object
}

func accountDetailRows(account map[string]any) [][2]string {
	rows := [][2]string{
		{"ID", output.Field(account, "id")},
		{"USERNAME", output.Field(account, "username")},
		{"DISPLAY", output.Field(account, "displayName")},
		{"REALM", accountRealmCell(account)},
		{"ACTOR", accountActorCell(account)},
		{"ROLE", firstNonEmpty(output.Field(account, "roleLabel"), output.Field(account, "role"))},
		{"STATUS", firstNonEmpty(output.Field(account, "statusLabel"), output.Field(account, "status"))},
		{"MUST-CHANGE", output.Field(account, "mustChangePassword")},
		{"CONTACT-NAME", output.Field(account, "contactName")},
		{"CONTACT-EMAIL", output.Field(account, "contactEmail")},
		{"CONTACT-PHONE", output.Field(account, "contactPhone")},
		{"CREATED", output.Field(account, "createdAt")},
	}
	if orgs := objectSlice(account["orgs"]); len(orgs) > 0 {
		parts := make([]string, 0, len(orgs))
		for _, org := range orgs {
			label := firstNonEmpty(output.Field(org, "name"), output.Field(org, "orgName"), output.Field(org, "orgId"))
			if role := output.Field(org, "role"); role != "-" {
				label += "（" + role + "）"
			}
			parts = append(parts, label)
		}
		rows = append(rows, [2]string{"ORGS", strings.Join(parts, ", ")})
	}
	return rows
}

func newAccountsCreateCommand(a *App) *cobra.Command {
	var (
		username     string
		displayName  string
		password     string
		realm        string
		actorKind    string
		contactName  string
		contactEmail string
		contactPhone string
		passwordOut  string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "新建账号（管理员；POST /api/admin/accounts）",
		Long: `新建账号并返回一次性初始密码（管理员）。

--realm internal|external（默认 internal）与 --actor-kind human|agent（默认 human）
必须显式落入账号主体模型；旧 --kind/--parent 已删除，组织成员开通走
` + "`hive accounts orgs members create <orgId>`" + `。

缺省由服务端生成强密码；明文只返回这一次：默认打印到 stderr，
CI 建议 --password-out <path> 写入 0600 文件（内容不打印）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			username = strings.TrimSpace(username)
			if username == "" {
				return newUsageError("--username 不能为空")
			}
			realmValue, err := validateEnum("realm", realm, false, "internal", "external")
			if err != nil {
				return err
			}
			actorKindValue, err := validateEnum("actor-kind", actorKind, false, "human", "agent")
			if err != nil {
				return err
			}
			if strings.TrimSpace(passwordOut) != "" {
				if err := validateSecretPath(passwordOut); err != nil {
					return err
				}
			}
			body := map[string]any{
				"username":  username,
				"realm":     realmValue,
				"actorKind": actorKindValue,
			}
			if v := strings.TrimSpace(displayName); v != "" {
				body["displayName"] = v
			}
			if v := strings.TrimSpace(password); v != "" {
				body["password"] = v
			}
			if v := strings.TrimSpace(contactName); v != "" {
				body["contactName"] = v
			}
			if v := strings.TrimSpace(contactEmail); v != "" {
				body["contactEmail"] = v
			}
			if v := strings.TrimSpace(contactPhone); v != "" {
				body["contactPhone"] = v
			}
			plan := fmt.Sprintf("新建账号 %s（realm=%s, actor=%s）", username, realmValue, actorKindValue)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/accounts", body)
			if err != nil {
				return err
			}
			account, err := unwrapObject(value, "account", "新建账号")
			if err != nil {
				return err
			}
			initial := stringValue(objectOf(value), "initialPassword")
			if err := a.renderAccountCard(auth.Resolved, account); err != nil {
				return err
			}
			if initial == "" {
				return newCLIError("新建账号响应缺少一次性初始密码").
					withHint("先检查 `hive accounts list --search " + username + "`，避免重复创建。")
			}
			return a.emitOneTimeSecret(initial, passwordOut, "初始密码")
		},
	}
	command.Flags().StringVar(&username, "username", "", "用户名（小写归一，3-30 位字母数字，必填）")
	command.Flags().StringVar(&displayName, "display-name", "", "展示名（缺省＝用户名）")
	command.Flags().StringVar(&password, "password", "", "初始密码（缺省由服务端生成）")
	command.Flags().StringVar(&realm, "realm", "internal", "账号 realm：internal|external")
	command.Flags().StringVar(&actorKind, "actor-kind", "human", "主体类型：human|agent（AI 员工）")
	command.Flags().StringVar(&contactName, "contact-name", "", "联系人姓名（人类员工可选）")
	command.Flags().StringVar(&contactEmail, "contact-email", "", "联系邮箱（人类员工可选）")
	command.Flags().StringVar(&contactPhone, "contact-phone", "", "联系电话（人类员工可选）")
	command.Flags().StringVar(&passwordOut, "password-out", "", "把一次性初始密码写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newAccountsResetPasswordCommand(a *App) *cobra.Command {
	var (
		passwordOut string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "reset-password <id>",
		Short: "重置初始密码（管理员；POST /api/admin/accounts/{id}/reset-initial-password）",
		Long: `为账号生成新的初始密码，并要求下次登录改密。

明文只返回这一次：默认打印到 stderr，CI 建议 --password-out <path>（0600）。
该账号已有的其它会话不受影响（与封禁不同）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("账号 id 不能为空")
			}
			if strings.TrimSpace(passwordOut) != "" {
				if err := validateSecretPath(passwordOut); err != nil {
					return err
				}
			}
			plan := "重置账号 " + id + " 的初始密码\n新密码只显示一次；该账号下次登录必须改密。"
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := accountPath(id, "/reset-initial-password")
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, path, nil)
			if err != nil {
				return err
			}
			initial := stringValue(objectOf(value), "initialPassword")
			if initial == "" {
				return newCLIError("重置密码响应缺少一次性初始密码")
			}
			return a.emitOneTimeSecret(initial, passwordOut, "初始密码")
		},
	}
	command.Flags().StringVar(&passwordOut, "password-out", "", "把一次性初始密码写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newAccountsSetStatusCommand(a *App) *cobra.Command {
	var (
		status string
		reason string
		yes    bool
	)
	command := &cobra.Command{
		Use:   "set-status <id>",
		Short: "启用/停用账号（管理员；unban/ban）",
		Long: `把账号切换为 active（启用）或 suspended（停用）。

底层调用 OpenAPI 的 /api/admin/accounts/{id}/unban 与 /ban：
停用会吊销该账号的全部会话（API 状态值为 banned），启用幂等。
未加 --yes 时只打印计划；非交互环境必须显式 --yes。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("账号 id 不能为空")
			}
			target := strings.ToLower(strings.TrimSpace(status))
			switch target {
			case "active", "suspended":
			default:
				return newUsageError("--status 只能是 active 或 suspended")
			}
			reason = strings.TrimSpace(reason)
			if reason != "" && target != "suspended" {
				return newUsageError("--reason 只用于 suspended（封禁原因）")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			var (
				path   string
				body   any
				plan   string
				action string
			)
			if target == "suspended" {
				path = accountPath(id, "/ban")
				payload := map[string]any{}
				if reason != "" {
					payload["reason"] = reason
				}
				body = payload
				plan = "停用账号 " + id + "（封禁）\n该账号的全部会话将被吊销，状态变为 banned。"
				action = "停用"
			} else {
				path = accountPath(id, "/unban")
				plan = "启用账号 " + id + "\n解除封禁，状态恢复为 active（幂等）。"
				action = "启用"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, path, body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "账号 %s 已%s。\n", id, action)
				return nil
			})
		},
	}
	command.Flags().StringVar(&status, "status", "", "目标状态：active|suspended（必填）")
	command.Flags().StringVar(&reason, "reason", "", "停用原因（≤200 字，只写入审计）")
	addYesFlag(command, &yes)
	return command
}

func newAccountsSetRoleCommand(a *App) *cobra.Command {
	var (
		role string
		yes  bool
	)
	command := &cobra.Command{
		Use:   "set-role <id>",
		Short: "变更账号角色（管理员；PATCH /api/admin/accounts/{id}/role）",
		Long: `把账号角色切换为 admin 或 user（仅 internal human 可设为 admin）。

external 账号或 AI 员工设为 admin 会被服务端拒绝（403/400）并写审计。
未加 --yes 时只打印计划。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("账号 id 不能为空")
			}
			target, err := validateEnum("role", role, false, "admin", "user")
			if err != nil {
				return err
			}
			plan := fmt.Sprintf("变更账号 %s 的角色为 %s\n仅 internal human 可设为 admin；external 与 AI 员工会被服务端拒绝。", id, target)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, accountPath(id, "/role"), map[string]any{"role": target})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				if inner, ok := objectOf(value)["account"].(map[string]any); ok && len(inner) > 0 {
					return writeDetailTable(a.Out, accountDetailRows(inner))
				}
				fmt.Fprintf(a.Out, "账号 %s 角色已改为 %s。\n", id, target)
				return nil
			})
		},
	}
	command.Flags().StringVar(&role, "role", "", "目标角色：admin|user（必填）")
	addYesFlag(command, &yes)
	return command
}

func (a *App) renderAccountCard(r *resolved, account map[string]any) error {
	return a.renderValue(r, account, "table", func() error {
		return writeDetailTable(a.Out, [][2]string{
			{"ID", output.Field(account, "id")},
			{"USERNAME", output.Field(account, "username")},
			{"DISPLAY", output.Field(account, "displayName")},
			{"REALM", accountRealmCell(account)},
			{"ACTOR", accountActorCell(account)},
			{"ROLE", firstNonEmpty(output.Field(account, "roleLabel"), output.Field(account, "role"))},
			{"STATUS", firstNonEmpty(output.Field(account, "statusLabel"), output.Field(account, "status"))},
			{"MUST-CHANGE", output.Field(account, "mustChangePassword")},
			{"CREATED", output.Field(account, "createdAt")},
		})
	})
}
