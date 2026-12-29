package cmd

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// `hive accounts customers …`: external customer view (PRD customer-management)
// plus lead conversion. Customers are external-realm accounts; the list reuses
// the accounts list operation with realm=external, show reuses the account
// detail operation, and convert-lead creates/links an external customer from a
// contact-hub lead.
//
// Wire contract (provided by the server slice):
//
//	GET  /api/admin/accounts?realm=external&...          list
//	GET  /api/admin/accounts/{id}                        show
//	POST /api/admin/customers/convert-lead               convert a lead

func newAccountsCustomersCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "customers",
		Short: "客户管理（external 客户与线索转客户）",
		Long: `客户管理（external realm）。

  list           GET  /api/admin/accounts?realm=external（按客户列表筛选）
  show <id>      GET  /api/admin/accounts/{id}
  convert-lead   POST /api/admin/customers/convert-lead`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newCustomersListCommand(a),
		newCustomersShowCommand(a),
		newCustomersConvertLeadCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func newCustomersListCommand(a *App) *cobra.Command {
	var (
		page     int
		pageSize int
		search   string
		status   string
		orgID    string
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出客户（GET /api/admin/accounts?realm=external）",
		Long: `列出 external 客户（个人散户与企业客户）。

--org <id> 筛选所属组织；--status active|banned；--search 按用户名/显示名搜索。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxAccountsPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxAccountsPageSize))
			}
			statusValue, err := validateEnum("status", status, true, "active", "banned")
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := map[string]string{
				"page":     fmt.Sprint(page),
				"pageSize": fmt.Sprint(pageSize),
				"realm":    "external",
			}
			if v := strings.TrimSpace(search); v != "" {
				query["search"] = v
			}
			if statusValue != "" {
				query["status"] = statusValue
			}
			if v := strings.TrimSpace(orgID); v != "" {
				query["orgId"] = v
			}
			path := "/api/admin/accounts?" + encodeQuery(query)
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "客户列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				account := objectOf(item)
				rows = append(rows, []string{
					output.Field(account, "id"),
					output.Field(account, "username"),
					output.Field(account, "displayName"),
					accountActorCell(account),
					firstNonEmpty(output.Field(account, "statusLabel"), output.Field(account, "status")),
					customerOrgCell(account),
					output.Field(account, "createdAt"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "USERNAME", "DISPLAY", "ACTOR", "STATUS", "ORGS", "CREATED"}, rows)
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxAccountsPageSize))
	command.Flags().StringVar(&search, "search", "", "按用户名/显示名搜索")
	command.Flags().StringVar(&status, "status", "", "按状态筛选：active|banned")
	command.Flags().StringVar(&orgID, "org", "", "按组织 id 筛选")
	return command
}

func customerOrgCell(account map[string]any) string {
	orgs := objectSlice(account["orgs"])
	parts := make([]string, 0, len(orgs))
	for _, org := range orgs {
		label := firstNonEmpty(output.Field(org, "name"), output.Field(org, "orgName"), output.Field(org, "orgId"))
		parts = append(parts, label)
	}
	return strings.Join(parts, ", ")
}

func newCustomersShowCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "查看客户详情（GET /api/admin/accounts/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("客户 id 不能为空")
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

func newCustomersConvertLeadCommand(a *App) *cobra.Command {
	var (
		leadID      string
		username    string
		displayName string
		email       string
		password    string
		path        string
		templateID  string
		passwordOut string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "convert-lead",
		Short: "线索转客户（POST /api/admin/customers/convert-lead）",
		Long: `把联系线索转为 external 客户并保留来源线索 id（幂等：已关联则返回原客户）。

--lead <id> 线索 id（必填）；--username/--email/--display-name 开户信息；
--path invite|password 开户路径（invite 发注册邀请，password 生成一次性初始密码）；
--template <id> 初始权限模板（缺省＝客户默认）。
一次性初始密码只返回一次（stderr 或 --password-out 0600 文件）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			lead := strings.TrimSpace(leadID)
			if lead == "" {
				return newUsageError("--lead <线索id> 必填")
			}
			user := strings.TrimSpace(username)
			if user == "" {
				return newUsageError("--username 不能为空")
			}
			pathValue, err := validateEnum("path", path, true, "invite", "password")
			if err != nil {
				return err
			}
			if pathValue == "" {
				pathValue = "invite"
			}
			if pathValue == "password" && strings.TrimSpace(passwordOut) != "" {
				if err := validateSecretPath(passwordOut); err != nil {
					return err
				}
			}
			body := map[string]any{
				"leadId":   lead,
				"username": user,
				"path":     pathValue,
			}
			if v := strings.TrimSpace(displayName); v != "" {
				body["displayName"] = v
			}
			if v := strings.TrimSpace(email); v != "" {
				body["email"] = v
			}
			if v := strings.TrimSpace(password); v != "" {
				body["password"] = v
			}
			if v := strings.TrimSpace(templateID); v != "" {
				body["templateId"] = v
			}
			plan := fmt.Sprintf("把线索 %s 转为客户 %s（路径 %s）", lead, user, pathValue)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/customers/convert-lead", body)
			if err != nil {
				return err
			}
			object := objectOf(value)
			account := unwrapAccount(value)
			if len(account) > 0 {
				if err := a.renderAccountCard(auth.Resolved, account); err != nil {
					return err
				}
			}
			if err := a.renderValue(auth.Resolved, value, "table", func() error {
				rows := [][2]string{
					{"LEAD", output.Field(object, "leadId")},
					{"ACCOUNT", firstNonEmpty(output.Field(account, "id"), output.Field(object, "accountId"))},
					{"USERNAME", output.Field(account, "username")},
					{"PATH", firstNonEmpty(output.Field(object, "path"), pathValue)},
					{"INVITATION", output.Field(object, "invitationCode")},
				}
				return writeDetailTable(a.Out, rows)
			}); err != nil {
				return err
			}
			if initial := stringValue(object, "initialPassword"); initial != "" {
				return a.emitOneTimeSecret(initial, passwordOut, "初始密码")
			}
			if code := stringValue(object, "invitationCode"); code != "" {
				a.warn("邀请码明文只在本次输出中出现一次，请立即分发并妥善保存。")
			}
			return nil
		},
	}
	command.Flags().StringVar(&leadID, "lead", "", "联系线索 id（必填）")
	command.Flags().StringVar(&username, "username", "", "客户用户名（3-30 位字母数字，必填）")
	command.Flags().StringVar(&displayName, "display-name", "", "展示名")
	command.Flags().StringVar(&email, "email", "", "联系邮箱")
	command.Flags().StringVar(&password, "password", "", "初始密码（路径 password 时可选，缺省服务端生成）")
	command.Flags().StringVar(&path, "path", "invite", "开户路径：invite（发注册邀请）|password（一次性初始密码）")
	command.Flags().StringVar(&templateID, "template", "", "初始权限模板 id（缺省＝客户默认）")
	command.Flags().StringVar(&passwordOut, "password-out", "", "把一次性初始密码写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}
