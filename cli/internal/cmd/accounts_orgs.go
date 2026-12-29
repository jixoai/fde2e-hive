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

// `hive accounts orgs …`: organizations, members/seats, roles, invitations,
// organization grants and template application (PRD org-management).
//
// Wire contract (provided by the server slice):
//
//	GET    /api/admin/orgs                                  list
//	POST   /api/admin/orgs                                  create
//	GET    /api/admin/orgs/{orgId}                          show
//	PATCH  /api/admin/orgs/{id}                             set-status（body {status,reason}）
//	GET    /api/admin/orgs/{id}                              members list（读 members 数组）
//	POST   /api/admin/orgs/{orgId}/members                  members create
//	DELETE /api/admin/orgs/{orgId}/members/{accountId}      members remove
//	PATCH  /api/admin/orgs/{orgId}/members/{accountId}/role members role
//	GET    /api/admin/orgs/{orgId}/invitations              invitations list
//	POST   /api/admin/orgs/{orgId}/invitations              invitations create
//	POST   /api/admin/orgs/{orgId}/invitations/{id}/revoke  invitations revoke
//	POST   /api/admin/orgs/{orgId}/grants                   grants grant
//	DELETE /api/admin/orgs/{orgId}/grants/{slug}            grants revoke
//	POST   /api/admin/orgs/{orgId}/grants/apply-template    grants apply-template
//
// Legacy `hive subaccounts list|create` maps to `orgs members list|create`.

const adminOrgsPath = "/api/admin/orgs"

func newAccountsOrgsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "orgs",
		Short: "企业管理（组织 / 成员与席位 / 邀请 / 组织授权）",
		Long: `企业管理（组织、成员与席位、角色、组织邀请、组织授权与模板套用）。

  list                              GET    /api/admin/orgs
  show <orgId>                      GET    /api/admin/orgs/{orgId}
  create                            POST   /api/admin/orgs
  set-status <orgId>                PATCH  /api/admin/orgs/{orgId}
  members list <orgId> [--org <id>] GET    /api/admin/orgs/{orgId}（读取 members 数组）
  members create <orgId>            POST   /api/admin/orgs/{orgId}/members
  members remove <orgId> <accountId> DELETE /api/admin/orgs/{orgId}/members/{accountId}
  members role <orgId> <accountId>  PATCH  /api/admin/orgs/{orgId}/members/{accountId}/role
  invitations list <orgId>          GET    /api/admin/orgs/{orgId}/invitations
  invitations create <orgId>        POST   /api/admin/orgs/{orgId}/invitations
  invitations revoke <orgId> <id>   POST   /api/admin/orgs/{orgId}/invitations/{id}/revoke
  grants list <orgId>               GET    /api/admin/orgs/{orgId}/grants
  grants grant <orgId>              POST   /api/admin/orgs/{orgId}/grants
  grants revoke <orgId>             DELETE /api/admin/orgs/{orgId}/grants/{slug}
  grants apply-template <orgId>     POST   /api/admin/orgs/{orgId}/grants/apply-template`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newOrgsListCommand(a),
		newOrgsShowCommand(a),
		newOrgsCreateCommand(a),
		newOrgsSetStatusCommand(a),
		newOrgsMembersCommand(a),
		newOrgsInvitationsCommand(a),
		newOrgsGrantsCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func orgPath(orgID, suffix string) string {
	return adminOrgsPath + "/" + url.PathEscape(orgID) + suffix
}

func orgMemberPath(orgID, accountID, suffix string) string {
	return orgPath(orgID, "/members/"+url.PathEscape(accountID)+suffix)
}

func unwrapOrg(value any) map[string]any {
	object := objectOf(value)
	if inner, ok := object["org"].(map[string]any); ok && len(inner) > 0 {
		return inner
	}
	return object
}

func orgDetailRows(org map[string]any) [][2]string {
	return [][2]string{
		{"ID", output.Field(org, "id")},
		{"NAME", output.Field(org, "name")},
		{"SLUG", output.Field(org, "slug")},
		{"STATUS", firstNonEmpty(output.Field(org, "statusLabel"), output.Field(org, "status"))},
		{"OWNER", firstNonEmpty(output.Field(org, "ownerUsername"), output.Field(org, "ownerDisplayName"), output.Field(org, "ownerAccountId"))},
		{"SEAT-LIMIT", output.Field(org, "seatLimit")},
		{"SEATS-USED", firstNonEmpty(output.Field(org, "seatsUsed"), output.Field(org, "activeSeats"))},
		{"MEMBERS", output.Field(org, "memberCount")},
		{"APPS", output.Field(org, "appCount")},
		{"CREATED-AT", output.Field(org, "createdAt")},
	}
}

func orgRow(org map[string]any) []string {
	return []string{
		output.Field(org, "id"),
		output.Field(org, "name"),
		firstNonEmpty(output.Field(org, "statusLabel"), output.Field(org, "status")),
		firstNonEmpty(output.Field(org, "ownerUsername"), output.Field(org, "ownerDisplayName"), output.Field(org, "ownerAccountId")),
		fmt.Sprintf("%s/%s", firstNonEmpty(output.Field(org, "seatsUsed"), output.Field(org, "activeSeats")), output.Field(org, "seatLimit")),
		output.Field(org, "createdAt"),
	}
}

func newOrgsListCommand(a *App) *cobra.Command {
	var (
		page     int
		pageSize int
		status   string
		search   string
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出组织（GET /api/admin/orgs）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxListPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxListPageSize))
			}
			statusValue, err := validateEnum("status", status, true, "active", "suspended")
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := map[string]string{
				"page":     strconv.Itoa(page),
				"pageSize": strconv.Itoa(pageSize),
				"status":   statusValue,
				"search":   strings.TrimSpace(search),
			}
			path := adminOrgsPath
			if encoded := encodeQuery(query); encoded != "" {
				path += "?" + encoded
			}
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "组织列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				rows = append(rows, orgRow(objectOf(item)))
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "NAME", "STATUS", "OWNER", "SEATS", "CREATED"}, rows)
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxListPageSize))
	command.Flags().StringVar(&status, "status", "", "按状态筛选：active|suspended")
	command.Flags().StringVar(&search, "search", "", "按名称搜索")
	return command
}

func newOrgsShowCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "show <orgId>",
		Short: "查看组织（GET /api/admin/orgs/{orgId}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, orgPath(orgID, ""), nil)
			if err != nil {
				return err
			}
			org := unwrapOrg(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, orgDetailRows(org))
			})
		},
	}
}

func newOrgsCreateCommand(a *App) *cobra.Command {
	var (
		name      string
		slug      string
		owner     string
		seatLimit int
		yes       bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "新建组织（POST /api/admin/orgs）",
		Long: `新建组织并指定 owner（外部账号）。

--owner <accountId> 必须是 external human；seat-limit 1-100（省略＝服务端默认）。
写入 org 与 owner 角色成员行并占用 1 个席位。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			nameValue := strings.TrimSpace(name)
			if nameValue == "" {
				return newUsageError("--name 不能为空")
			}
			ownerID := strings.TrimSpace(owner)
			if ownerID == "" {
				return newUsageError("--owner <accountId> 必填（外部账号作为组织所有者）")
			}
			if cmd.Flags().Changed("seat-limit") {
				if seatLimit < 1 || seatLimit > 100 {
					return newUsageError("--seat-limit 必须在 1-100 之间")
				}
			}
			body := map[string]any{"name": nameValue, "ownerAccountId": ownerID}
			if v := strings.TrimSpace(slug); v != "" {
				body["slug"] = v
			}
			if cmd.Flags().Changed("seat-limit") {
				body["seatLimit"] = seatLimit
			}
			if err := a.confirmDestructive("新建组织 "+nameValue+"（owner "+ownerID+"）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, adminOrgsPath, body)
			if err != nil {
				return err
			}
			org := unwrapOrg(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, orgDetailRows(org))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "组织名称（必填）")
	command.Flags().StringVar(&slug, "slug", "", "组织 slug（可选）")
	command.Flags().StringVar(&owner, "owner", "", "所有者账号 id（external human，必填）")
	command.Flags().IntVar(&seatLimit, "seat-limit", 0, "席位上限（1-100，省略＝服务端默认/SUB_ACCOUNT_LIMIT）")
	addYesFlag(command, &yes)
	return command
}

func newOrgsSetStatusCommand(a *App) *cobra.Command {
	var (
		status string
		reason string
		yes    bool
	)
	command := &cobra.Command{
		Use:   "set-status <orgId>",
		Short: "启用/停用组织（PATCH /api/admin/orgs/{orgId}，body {status, reason}）",
		Long: `把组织状态切换为 active（启用）或 suspended（停用）。

停用组织后其成员的组织继承能力与应用访问被拒（成员释放席位）；启用幂等。
未加 --yes 只打印计划。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			statusValue, err := validateEnum("status", status, false, "active", "suspended")
			if err != nil {
				return err
			}
			reasonValue := strings.TrimSpace(reason)
			if reasonValue != "" && statusValue != "suspended" {
				return newUsageError("--reason 只用于 suspended")
			}
			body := map[string]any{"status": statusValue}
			if reasonValue != "" {
				body["reason"] = reasonValue
			}
			plan := fmt.Sprintf("切换组织 %s 状态为 %s", orgID, statusValue)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, orgPath(orgID, ""), body)
			if err != nil {
				return err
			}
			if summary := unwrapOrg(value); len(summary) > 1 {
				return a.renderValue(auth.Resolved, value, "table", func() error {
					return writeDetailTable(a.Out, orgDetailRows(summary))
				})
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "组织 %s 状态已切换为 %s。\n", orgID, statusValue)
				return nil
			})
		},
	}
	command.Flags().StringVar(&status, "status", "", "目标状态：active|suspended（必填）")
	command.Flags().StringVar(&reason, "reason", "", "停用原因（只写入审计）")
	addYesFlag(command, &yes)
	return command
}

func newOrgsMembersCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "members",
		Short: "组织成员与席位",
		Long: `组织成员与席位（管理员或组织 owner/admin）。

  list [orgId] [--org <id>]       GET    /api/admin/orgs/{orgId}/members
  create <orgId>                  POST   /api/admin/orgs/{orgId}/members
  remove <orgId> <accountId>      DELETE /api/admin/orgs/{orgId}/members/{accountId}
  role <orgId> <accountId>        PATCH  /api/admin/orgs/{orgId}/members/{accountId}/role`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newOrgsMembersListCommand(a),
		newOrgsMembersCreateCommand(a),
		newOrgsMembersRemoveCommand(a),
		newOrgsMembersRoleCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func newOrgsMembersListCommand(a *App) *cobra.Command {
	var (
		orgID    string
		page     int
		pageSize int
	)
	command := &cobra.Command{
		Use:   "list [orgId]",
		Short: "列出组织成员（GET /api/admin/orgs/{orgId} 的 members 数组）",
		Long: `列出组织成员与席位占用。

组织 id 可作为位置参数或 --org <id> 给出（必填：服务端目前没有跨组织
成员列表端点，组织详情一次返回全部成员）。--page/--page-size 用于本地分页。`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return newUsageError(fmt.Sprintf("命令 %s 最多接受 1 个参数（收到 %d 个）", cmd.CommandPath(), len(args)))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
				if strings.TrimSpace(orgID) != "" && strings.TrimSpace(orgID) != strings.TrimSpace(args[0]) {
					return newUsageError("位置参数 orgId 与 --org 不一致")
				}
				orgID = args[0]
			}
			target := strings.TrimSpace(orgID)
			if target == "" {
				return newUsageError("需要组织 id（位置参数或 --org <id>）").
					withHint("服务端暂未提供跨组织成员列表；请指定组织查看成员")
			}
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxAccountsPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxAccountsPageSize))
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, orgPath(target, ""), nil)
			if err != nil {
				return err
			}
			members := objectSlice(objectOf(value)["members"])
			total := len(members)
			start := (page - 1) * pageSize
			if start > total {
				start = total
			}
			end := start + pageSize
			if end > total {
				end = total
			}
			pageItems := members[start:end]
			items := make([]any, 0, len(pageItems))
			rows := make([][]string, 0, len(pageItems))
			for _, member := range pageItems {
				items = append(items, member)
				rows = append(rows, []string{
					firstNonEmpty(output.Field(member, "accountId"), output.Field(member, "id")),
					firstNonEmpty(output.Field(member, "username"), output.Field(member, "accountUsername")),
					firstNonEmpty(output.Field(member, "displayName"), output.Field(member, "accountDisplayName")),
					output.Field(member, "role"),
					firstNonEmpty(output.Field(member, "statusLabel"), output.Field(member, "status")),
					firstNonEmpty(output.Field(member, "orgId"), target),
				})
			}
			a.reportTotal(map[string]any{"total": total, "page": page, "pageSize": pageSize})
			return a.writeList(auth.Resolved, items,
				[]string{"ACCOUNT", "USERNAME", "DISPLAY", "ROLE", "STATUS", "ORG"}, rows)
		},
	}
	command.Flags().StringVar(&orgID, "org", "", "组织 id")
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始，本地分页）")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxAccountsPageSize))
	return command
}

func newOrgsMembersCreateCommand(a *App) *cobra.Command {
	var (
		username    string
		displayName string
		password    string
		role        string
		existingID  string
		passwordOut string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "create <orgId>",
		Short: "新增组织成员（POST /api/admin/orgs/{orgId}/members）",
		Long: `向组织添加成员（管理员或组织 owner/admin）。

两种方式：
  --username <name>       新建 external human 账号并加入组织（返回一次性初始密码）
  --account <accountId>   把已有 external 账号直接加入组织（不建号）

--role admin|member（默认 member；owner 由组织创建/角色转让维护）；席位受 org.seat_limit 约束，满返回 409。
旧 ` + "`hive subaccounts create`" + ` 收敛到本命令。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			roleValue, err := validateEnum("role", role, true, "admin", "member")
			if err != nil {
				return err
			}
			if roleValue == "" {
				roleValue = "member"
			}
			user := strings.TrimSpace(username)
			accountID := strings.TrimSpace(existingID)
			if user == "" && accountID == "" {
				return newUsageError("需要 --username <name>（新建账号）或 --account <accountId>（已有账号）")
			}
			if user != "" && accountID != "" {
				return newUsageError("--username 与 --account 不能同时使用")
			}
			if strings.TrimSpace(passwordOut) != "" && user != "" {
				if err := validateSecretPath(passwordOut); err != nil {
					return err
				}
			}
			body := map[string]any{"role": roleValue}
			plan := ""
			if user != "" {
				body["username"] = user
				if v := strings.TrimSpace(displayName); v != "" {
					body["displayName"] = v
				}
				if v := strings.TrimSpace(password); v != "" {
					body["password"] = v
				}
				plan = fmt.Sprintf("在组织 %s 新建成员账号 %s（role=%s）", orgID, user, roleValue)
			} else {
				body["accountId"] = accountID
				plan = fmt.Sprintf("把账号 %s 加入组织 %s（role=%s）", accountID, orgID, roleValue)
			}
			if err := a.confirmDestructive(plan+"\n席位已满时服务端返回 409。", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, orgPath(orgID, "/members"), body)
			if err != nil {
				return err
			}
			object := objectOf(value)
			if inner, ok := object["account"].(map[string]any); ok && len(inner) > 0 {
				if err := a.renderAccountCard(auth.Resolved, inner); err != nil {
					return err
				}
			}
			member := objectOf(object["member"])
			if len(member) > 0 {
				if err := a.renderValue(auth.Resolved, value, "table", func() error {
					return writeDetailTable(a.Out, [][2]string{
						{"ORG", orgID},
						{"ACCOUNT", firstNonEmpty(output.Field(member, "accountId"), output.Field(member, "id"))},
						{"ROLE", output.Field(member, "role")},
						{"STATUS", firstNonEmpty(output.Field(member, "statusLabel"), output.Field(member, "status"))},
						{"GENERATED", output.Field(object, "generated")},
					})
				}); err != nil {
					return err
				}
			}
			if initial := stringValue(object, "initialPassword"); initial != "" {
				return a.emitOneTimeSecret(initial, passwordOut, "初始密码")
			}
			return nil
		},
	}
	command.Flags().StringVar(&username, "username", "", "新成员用户名（新建 external human 账号，3-30 位字母数字）")
	command.Flags().StringVar(&displayName, "display-name", "", "展示名（--username 时可选）")
	command.Flags().StringVar(&password, "password", "", "初始密码（缺省服务端生成）")
	command.Flags().StringVar(&role, "role", "member", "组织角色：admin|member")
	command.Flags().StringVar(&existingID, "account", "", "已有 external 账号 id（直接加入组织，不建号）")
	command.Flags().StringVar(&passwordOut, "password-out", "", "把一次性初始密码写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newOrgsMembersRemoveCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "remove <orgId> <accountId>",
		Short: "移出组织成员（DELETE /api/admin/orgs/{orgId}/members/{accountId}）",
		Long:  `把成员移出组织（释放席位）。owner 需先转移所有者，否则服务端拒绝。`,
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			accountID := strings.TrimSpace(args[1])
			if orgID == "" || accountID == "" {
				return newUsageError("orgId 与 accountId 不能为空")
			}
			if err := a.confirmDestructive(fmt.Sprintf("把账号 %s 移出组织 %s\n移出后释放 1 个席位并失去组织继承能力。", accountID, orgID), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, orgMemberPath(orgID, accountID, ""), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "已把账号 %s 移出组织 %s。\n", accountID, orgID)
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newOrgsMembersRoleCommand(a *App) *cobra.Command {
	var (
		role string
		yes  bool
	)
	command := &cobra.Command{
		Use:   "role <orgId> <accountId>",
		Short: "变更组织成员角色（PATCH /api/admin/orgs/{orgId}/members/{accountId}/role）",
		Long: `变更组织成员角色：owner|admin|member。

组织角色只影响组织内管理动作（成员/邀请/组织授权），不授予 Hive 管理端权限。
owner 转移由服务端同事务维护 owner 真源。`,
		Args: exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			accountID := strings.TrimSpace(args[1])
			if orgID == "" || accountID == "" {
				return newUsageError("orgId 与 accountId 不能为空")
			}
			roleValue, err := validateEnum("role", role, false, "owner", "admin", "member")
			if err != nil {
				return err
			}
			if err := a.confirmDestructive(fmt.Sprintf("变更组织 %s 成员 %s 的角色为 %s", orgID, accountID, roleValue), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, orgMemberPath(orgID, accountID, "/role"), map[string]any{"role": roleValue})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "组织 %s 成员 %s 的角色已改为 %s。\n", orgID, accountID, roleValue)
				return nil
			})
		},
	}
	command.Flags().StringVar(&role, "role", "", "目标组织角色：owner|admin|member（必填）")
	addYesFlag(command, &yes)
	return command
}

func newOrgsInvitationsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "invitations",
		Short: "组织邀请",
		Long: `组织邀请（pending 不预占席位；核销时席位已满返回 409）。

  list <orgId>                 GET  /api/admin/orgs/{orgId}/invitations
  create <orgId>               POST /api/admin/orgs/{orgId}/invitations
  revoke <orgId> <id>          POST /api/admin/orgs/{orgId}/invitations/{id}/revoke`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newOrgsInvitationsListCommand(a),
		newOrgsInvitationsCreateCommand(a),
		newOrgsInvitationsRevokeCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func newOrgsInvitationsListCommand(a *App) *cobra.Command {
	var (
		status string
	)
	command := &cobra.Command{
		Use:   "list <orgId>",
		Short: "列出组织邀请（GET /api/admin/orgs/{orgId}/invitations）",
		Long: `列出组织的邀请（服务端返回全部 items：id/target/role/status/expiresAt/createdAt）。

--status active|revoked|used|expired 在本地过滤。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			statusValue, err := validateEnum("status", status, true, "active", "revoked", "used", "expired")
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: orgPath(orgID, "/invitations")})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "组织邀请列表")
			if err != nil {
				return err
			}
			filtered := make([]any, 0, len(envelope.Items))
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				invitation := objectOf(item)
				if statusValue != "" && stringValue(invitation, "status") != statusValue {
					continue
				}
				filtered = append(filtered, item)
				rows = append(rows, []string{
					output.Field(invitation, "id"),
					output.Field(invitation, "target"),
					output.Field(invitation, "role"),
					firstNonEmpty(output.Field(invitation, "statusLabel"), output.Field(invitation, "status")),
					output.Field(invitation, "expiresAt"),
					output.Field(invitation, "createdAt"),
				})
			}
			return a.writeList(auth.Resolved, filtered,
				[]string{"ID", "TARGET", "ROLE", "STATUS", "EXPIRES", "CREATED"}, rows)
		},
	}
	command.Flags().StringVar(&status, "status", "", "按状态筛选：active|revoked|used|expired")
	return command
}

func newOrgsInvitationsCreateCommand(a *App) *cobra.Command {
	var (
		role       string
		templateID string
		ttl        string
		target     string
		maxUses    int
		codeOut    string
		yes        bool
	)
	command := &cobra.Command{
		Use:   "create <orgId>",
		Short: "创建组织邀请（POST /api/admin/orgs/{orgId}/invitations）",
		Long: `创建组织邀请；邀请码明文只在创建响应中出现一次（stderr 或 --code-out 0600）。

--role owner|admin|member（默认 member）；--template <id> 携带权限模板（核销时写入组织 grants）；
--ttl 有效期（7d、168h 或 RFC3339，省略＝服务端默认）；--max-uses 最大核销次数。
pending 邀请不预占席位（核销时满员 409）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			roleValue, err := validateEnum("role", role, true, "admin", "member")
			if err != nil {
				return err
			}
			if roleValue == "" {
				roleValue = "member"
			}
			if maxUses < 0 || maxUses > 100 {
				return newUsageError("--max-uses 必须在 1-100 之间（省略＝服务端默认）")
			}
			expiresAt, expiresSet, err := parseExpiryFlag(ttl, a.now())
			if err != nil {
				return err
			}
			if strings.TrimSpace(codeOut) != "" {
				if err := validateSecretPath(codeOut); err != nil {
					return err
				}
			}
			body := map[string]any{"role": roleValue}
			if v := strings.TrimSpace(templateID); v != "" {
				body["templateId"] = v
			}
			if v := strings.TrimSpace(target); v != "" {
				body["target"] = v
			}
			if expiresSet && expiresAt != nil {
				body["expiresAt"] = *expiresAt
			}
			if maxUses > 0 {
				body["maxUses"] = maxUses
			}
			if err := a.confirmDestructive(fmt.Sprintf("为组织 %s 创建邀请（role=%s）\n邀请码明文只显示一次；pending 邀请不预占席位。", orgID, roleValue), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, orgPath(orgID, "/invitations"), body)
			if err != nil {
				return err
			}
			object := objectOf(value)
			invitation := object
			if inner, ok := object["invitation"].(map[string]any); ok && len(inner) > 0 {
				invitation = inner
			}
			if err := a.renderValue(auth.Resolved, invitation, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", output.Field(invitation, "id")},
					{"TARGET", output.Field(invitation, "target")},
					{"ROLE", output.Field(invitation, "role")},
					{"STATUS", output.Field(invitation, "status")},
					{"EXPIRES", output.Field(invitation, "expiresAt")},
					{"CREATED", output.Field(invitation, "createdAt")},
				})
			}); err != nil {
				return err
			}
			code := stringValue(object, "code")
			if code == "" {
				code = stringValue(invitation, "code")
			}
			if code == "" {
				return newCLIError("创建组织邀请响应缺少一次性邀请码")
			}
			return a.emitOneTimeSecret(code, codeOut, "邀请码")
		},
	}
	command.Flags().StringVar(&role, "role", "member", "邀请组织角色：admin|member")
	command.Flags().StringVar(&templateID, "template", "", "携带权限模板 id")
	command.Flags().StringVar(&ttl, "ttl", "", "有效期：7d、168h 或 RFC3339（省略＝服务端默认）")
	command.Flags().StringVar(&target, "target", "", "目标用户名或邮箱（可空）")
	command.Flags().IntVar(&maxUses, "max-uses", 0, "最大核销次数（1-100）")
	command.Flags().StringVar(&codeOut, "code-out", "", "把一次性邀请码写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newOrgsInvitationsRevokeCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "revoke <orgId> <id>",
		Short: "吊销组织邀请（POST /api/admin/orgs/{orgId}/invitations/{id}/revoke）",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			invitationID := strings.TrimSpace(args[1])
			if orgID == "" || invitationID == "" {
				return newUsageError("orgId 与邀请 id 不能为空")
			}
			if err := a.confirmDestructive(fmt.Sprintf("吊销组织 %s 的邀请 %s\n吊销后该邀请码不可再兑换。", orgID, invitationID), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				orgPath(orgID, "/invitations/"+url.PathEscape(invitationID)+"/revoke"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "组织 %s 的邀请 %s 已吊销。\n", orgID, invitationID)
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newOrgsGrantsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "grants",
		Short: "组织能力授权与模板套用",
		Long: `组织能力授权（只允许 external 可授予能力；organization grants 由成员继承）。

  list <orgId>                         GET    /api/admin/orgs/{orgId}/grants
  grant <orgId> --capability <slug>    POST   /api/admin/orgs/{orgId}/grants
  revoke <orgId> --capability <slug>   DELETE /api/admin/orgs/{orgId}/grants/{slug}
  apply-template <orgId>               POST   /api/admin/orgs/{orgId}/grants/apply-template`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newOrgsGrantsListCommand(a),
		newOrgsGrantsGrantCommand(a),
		newOrgsGrantsRevokeCommand(a),
		newOrgsGrantsApplyTemplateCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func newOrgsGrantsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list <orgId>",
		Short: "查看组织能力授权（GET /api/admin/orgs/{orgId}/grants）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, orgPath(orgID, "/grants"), nil)
			if err != nil {
				return err
			}
			envelope := objectOf(value)
			items := objectSlice(envelope["items"])
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{
					firstNonEmpty(output.Field(item, "slug"), output.Field(item, "capability")),
					firstNonEmpty(output.Field(item, "name"), output.Field(item, "sourceLabel"), output.Field(item, "source")),
					firstNonEmpty(output.Field(item, "sourceLabel"), output.Field(item, "source")),
					output.Field(item, "templateId"),
					output.Field(item, "appKey"),
					output.Field(item, "grantedAt"),
				})
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				if err := output.Table(a.Out, []string{"CAPABILITY", "NAME", "SOURCE", "TEMPLATE", "APP", "GRANTED-AT"}, rows); err != nil {
					return err
				}
				if len(items) == 0 {
					fmt.Fprintln(a.Out, "（该组织没有能力授权）")
				}
				return nil
			})
		},
	}
}

func newOrgsGrantsGrantCommand(a *App) *cobra.Command {
	var (
		capability string
		expiresAt  string
		yes        bool
	)
	command := &cobra.Command{
		Use:   "grant <orgId>",
		Short: "向组织授予能力（POST /api/admin/orgs/{orgId}/grants）",
		Long: `向组织授予单项能力（只允许 external 可授予能力；internal-only 会被拒绝）。

成员通过所属 active 组织继承该能力。--expires-at RFC3339 可选。未加 --yes 只打印计划。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			slug := strings.TrimSpace(capability)
			if slug == "" {
				return newUsageError("需要 --capability（能力 slug，例如 chat.basic）")
			}
			// Server adminOrgGrantsInput expects {slug, expiresAt} (not capability).
			body := map[string]any{"slug": slug}
			if trimmed := strings.TrimSpace(expiresAt); trimmed != "" {
				deadline, _, err := parseExpiryFlag(trimmed, a.now())
				if err != nil {
					return err
				}
				if deadline != nil {
					body["expiresAt"] = *deadline
				}
			}
			if err := a.confirmDestructive(fmt.Sprintf("向组织 %s 授予能力 %s\n成员将继承该能力；internal-only 能力会被服务端拒绝。", orgID, slug), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, orgPath(orgID, "/grants"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "已向组织 %s 授予能力 %s。\n", orgID, slug)
				return nil
			})
		},
	}
	command.Flags().StringVar(&capability, "capability", "", "能力 slug（必填）")
	command.Flags().StringVar(&expiresAt, "expires-at", "", "到期时间（RFC3339 或 30d；省略＝永久）")
	addYesFlag(command, &yes)
	return command
}

func newOrgsGrantsRevokeCommand(a *App) *cobra.Command {
	var (
		capability string
		yes        bool
	)
	command := &cobra.Command{
		Use:   "revoke <orgId>",
		Short: "回收组织能力（DELETE /api/admin/orgs/{orgId}/grants/{capability}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			slug := strings.TrimSpace(capability)
			if slug == "" {
				return newUsageError("需要 --capability（能力 slug）")
			}
			if err := a.confirmDestructive(fmt.Sprintf("回收组织 %s 的能力 %s\n成员自身直接 grants 不受影响。", orgID, slug), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := orgPath(orgID, "/grants/"+url.PathEscape(slug))
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "已回收组织 %s 的能力 %s。\n", orgID, slug)
				return nil
			})
		},
	}
	command.Flags().StringVar(&capability, "capability", "", "能力 slug（必填）")
	addYesFlag(command, &yes)
	return command
}

func newOrgsGrantsApplyTemplateCommand(a *App) *cobra.Command {
	var (
		templateID  string
		mode        string
		dryRun      bool
		previewHash string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "apply-template <orgId>",
		Short: "把权限模板套用到组织（POST /api/admin/orgs/{orgId}/grants/apply-template）",
		Long: `把权限模板套用到组织（写入 org_capability_grants，不覆盖成员自身 grants）。

--template <id> 必填；--mode replace|append（默认 replace）；--preview 只预览差异
（跳过 external 不可授予项并记 skipped）。实际写入先预览再 confirmed:true 提交。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			orgID := strings.TrimSpace(args[0])
			if orgID == "" {
				return newUsageError("组织 id 不能为空")
			}
			tpl := strings.TrimSpace(templateID)
			if tpl == "" {
				return newUsageError("--template <模板id> 必填")
			}
			modeValue, err := validateEnum("mode", mode, false, "replace", "append")
			if err != nil {
				return err
			}
			base := map[string]any{"templateId": tpl, "mode": modeValue}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if dryRun {
				body := cloneMap(base)
				body["dryRun"] = true
				if strings.TrimSpace(previewHash) != "" {
					body["previewHash"] = strings.TrimSpace(previewHash)
				}
				value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, orgPath(orgID, "/grants/apply-template"), body)
				if err != nil {
					return err
				}
				return a.renderApplyResult(auth.Resolved, value)
			}
			plan := fmt.Sprintf("把权限模板 %s 套用到组织 %s（%s）\n写入 org_capability_grants，不覆盖成员自身 grants。", tpl, orgID, modeValue)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			previewBody := cloneMap(base)
			previewBody["dryRun"] = true
			preview, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, orgPath(orgID, "/grants/apply-template"), previewBody)
			if err != nil {
				return err
			}
			if err := a.renderApplyResult(auth.Resolved, preview); err != nil {
				return err
			}
			applyBody := cloneMap(base)
			applyBody["confirmed"] = true
			if hash := applyPreviewHash(preview); hash != "" {
				applyBody["previewHash"] = hash
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, orgPath(orgID, "/grants/apply-template"), applyBody)
			if err != nil {
				return err
			}
			return a.renderApplyResult(auth.Resolved, value)
		},
	}
	command.Flags().StringVar(&templateID, "template", "", "权限模板 id（必填）")
	command.Flags().StringVar(&mode, "mode", "replace", "套用方式：replace|append")
	command.Flags().BoolVar(&dryRun, "preview", false, "只预览差异（dryRun=true，不写库、不需要 --yes）")
	command.Flags().StringVar(&previewHash, "preview-hash", "", "预览返回的 previewHash（服务端校验 409）")
	addYesFlag(command, &yes)
	return command
}
