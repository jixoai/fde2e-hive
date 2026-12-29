package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// `hive accounts customers …`: external customer view (PRD customer-management)
// plus lead conversion and customer template application.
//
// Wire contract (provided by the server slice):
//
//	GET  /api/admin/customers?page&pageSize&search&status   list
//	GET  /api/admin/customers/{id}                          show
//	POST /api/admin/customers/convert-lead                  convert a lead
//	POST /api/admin/customers/{id}/template                 apply a template

func newAccountsCustomersCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "customers",
		Short: "客户管理（external 客户与线索转客户）",
		Long: `客户管理（external realm）。

  list             GET  /api/admin/customers
  show <id>        GET  /api/admin/customers/{id}
  convert-lead     POST /api/admin/customers/convert-lead
  apply-template <id>  POST /api/admin/customers/{id}/template`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newCustomersListCommand(a),
		newCustomersShowCommand(a),
		newCustomersConvertLeadCommand(a),
		newCustomersApplyTemplateCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func customerStatusCell(customer map[string]any) string {
	if banned, ok := customer["banned"].(bool); ok {
		if banned {
			return "banned"
		}
		return "active"
	}
	return firstNonEmpty(output.Field(customer, "statusLabel"), output.Field(customer, "status"))
}

func customerKindCell(customer map[string]any) string {
	kind := firstNonEmpty(output.Field(customer, "kind"), output.Field(customer, "kindLabel"))
	switch kind {
	case "personal":
		return "个人"
	case "enterprise":
		return "企业"
	default:
		return kind
	}
}

func newCustomersListCommand(a *App) *cobra.Command {
	var (
		page     int
		pageSize int
		search   string
		status   string
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出客户（GET /api/admin/customers）",
		Long: `列出 external 客户（个人 enterprise 由服务端按组织归属判定）。

--status active|banned；--search 按用户名/显示名搜索；--page --page-size。
响应字段：id/username/displayName/banned/kind/orgCount/createdAt/realm/actorKind。`,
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
			}
			if v := strings.TrimSpace(search); v != "" {
				query["search"] = v
			}
			if statusValue != "" {
				query["status"] = statusValue
			}
			path := "/api/admin/customers?" + encodeQuery(query)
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
				customer := objectOf(item)
				rows = append(rows, []string{
					output.Field(customer, "id"),
					output.Field(customer, "username"),
					output.Field(customer, "displayName"),
					customerKindCell(customer),
					customerStatusCell(customer),
					output.Field(customer, "orgCount"),
					customerAuthorCell(customer),
					output.Field(customer, "createdAt"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "USERNAME", "DISPLAY", "KIND", "STATUS", "ORGS", "ACTOR", "CREATED"}, rows)
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxAccountsPageSize))
	command.Flags().StringVar(&search, "search", "", "按用户名/显示名搜索")
	command.Flags().StringVar(&status, "status", "", "按状态筛选：active|banned")
	return command
}

func customerAuthorCell(customer map[string]any) string {
	return firstNonEmpty(output.Field(customer, "actorKindLabel"), output.Field(customer, "actorKind"))
}

func newCustomersShowCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "查看客户详情（GET /api/admin/customers/{id}）",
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
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/admin/customers/"+url.PathEscape(id), nil)
			if err != nil {
				return err
			}
			detail := objectOf(value)
			customer := objectOf(detail["customer"])
			if len(customer) == 0 {
				customer = unwrapAccount(value)
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, customerDetailRows(detail, customer))
			})
		},
	}
}

func customerDetailRows(detail, customer map[string]any) [][2]string {
	rows := [][2]string{
		{"ID", output.Field(customer, "id")},
		{"USERNAME", output.Field(customer, "username")},
		{"DISPLAY", output.Field(customer, "displayName")},
		{"KIND", customerKindCell(customer)},
		{"STATUS", customerStatusCell(customer)},
		{"REALM", firstNonEmpty(output.Field(customer, "realmLabel"), output.Field(customer, "realm"))},
		{"ACTOR", customerAuthorCell(customer)},
		{"ORG-COUNT", output.Field(customer, "orgCount")},
		{"CONTACT-NAME", output.Field(detail, "contactName")},
		{"CONTACT-EMAIL", output.Field(detail, "contactEmail")},
		{"CONTACT-PHONE", output.Field(detail, "contactPhone")},
		{"CREATED", output.Field(customer, "createdAt")},
	}
	if orgs := objectSlice(detail["orgs"]); len(orgs) > 0 {
		parts := make([]string, 0, len(orgs))
		for _, org := range orgs {
			label := firstNonEmpty(output.Field(org, "name"), output.Field(org, "orgName"), output.Field(org, "id"))
			if role := output.Field(org, "role"); role != "-" {
				label += "（" + role + "）"
			}
			if status := output.Field(org, "status"); status != "-" && status != "active" {
				label += "[" + status + "]"
			}
			parts = append(parts, label)
		}
		rows = append(rows, [2]string{"ORGS", strings.Join(parts, ", ")})
	}
	if slugs := stringSliceField(detail, "directCapabilities"); len(slugs) > 0 {
		rows = append(rows, [2]string{"DIRECT-CAPABILITIES", strings.Join(slugs, ", ")})
	}
	if slugs := stringSliceField(detail, "effectiveCapabilities"); len(slugs) > 0 {
		rows = append(rows, [2]string{"EFFECTIVE-CAPABILITIES", strings.Join(slugs, ", ")})
	}
	if auths := objectSlice(detail["appAuthorizations"]); len(auths) > 0 {
		parts := make([]string, 0, len(auths))
		for _, a := range auths {
			label := output.Field(a, "appKey")
			if status := output.Field(a, "status"); status != "-" {
				label += "（" + status + "）"
			}
			parts = append(parts, label)
		}
		rows = append(rows, [2]string{"APP-AUTHORIZATIONS", strings.Join(parts, ", ")})
	}
	return rows
}

func newCustomersConvertLeadCommand(a *App) *cobra.Command {
	var (
		submissionID  string
		username      string
		displayName   string
		password      string
		linkedAccount string
		passwordOut   string
		yes           bool
	)
	command := &cobra.Command{
		Use:   "convert-lead",
		Short: "线索转客户（POST /api/admin/customers/convert-lead）",
		Long: `把联系线索转为 external 客户并保留来源线索 id（幂等：已关联则返回原客户）。

--lead <submissionId> 来源联系线索 id（必填）；开户用 --username（可带
--display-name/--password）；或 --linked-account <accountId> 关联已有 external 客户；
二者至少给一个。一次性初始密码只返回一次（stderr 或 --password-out 0600 文件）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			lead := strings.TrimSpace(submissionID)
			if lead == "" {
				return newUsageError("--lead <线索id>（submissionId）必填")
			}
			user := strings.TrimSpace(username)
			linked := strings.TrimSpace(linkedAccount)
			if user == "" && linked == "" {
				return newUsageError("需要 --username <name>（开户）或 --linked-account <accountId>（关联已有客户）")
			}
			if user != "" && linked != "" {
				return newUsageError("--username 与 --linked-account 不能同时使用")
			}
			if strings.TrimSpace(passwordOut) != "" {
				if err := validateSecretPath(passwordOut); err != nil {
					return err
				}
			}
			body := map[string]any{"submissionId": lead}
			if user != "" {
				body["username"] = user
			}
			if v := strings.TrimSpace(displayName); v != "" {
				body["displayName"] = v
			}
			if v := strings.TrimSpace(password); v != "" {
				body["password"] = v
			}
			if linked != "" {
				body["linkedAccountId"] = linked
			}
			plan := fmt.Sprintf("把线索 %s 转为客户（%s）", lead, firstNonEmpty(user, linked))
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
			result := objectOf(value)
			if err := a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"SUBMISSION", output.Field(result, "submissionId")},
					{"ACCOUNT", output.Field(result, "accountId")},
					{"CREATED", output.Field(result, "created")},
					{"ALREADY-LINKED", output.Field(result, "alreadyLinked")},
					{"CREATED-VIA", output.Field(result, "createdVia")},
				})
			}); err != nil {
				return err
			}
			if initial := stringValue(result, "initialPassword"); initial != "" {
				return a.emitOneTimeSecret(initial, passwordOut, "初始密码")
			}
			return nil
		},
	}
	command.Flags().StringVar(&submissionID, "lead", "", "来源联系线索 id（submissionId，必填）")
	command.Flags().StringVar(&username, "username", "", "客户用户名（开户；与 --linked-account 二选一）")
	command.Flags().StringVar(&displayName, "display-name", "", "展示名（开户可选）")
	command.Flags().StringVar(&password, "password", "", "初始密码（开户可选，缺省服务端生成）")
	command.Flags().StringVar(&linkedAccount, "linked-account", "", "关联已有 external 客户 id（与 --username 二选一）")
	command.Flags().StringVar(&passwordOut, "password-out", "", "把一次性初始密码写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newCustomersApplyTemplateCommand(a *App) *cobra.Command {
	var (
		templateID  string
		mode        string
		dryRun      bool
		previewHash string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "apply-template <id>",
		Short: "为客户套用权限模板（POST /api/admin/customers/{id}/template）",
		Long: `把权限模板套用到单个 external 客户账号。

--template <id> 必填；--mode replace|append（默认 replace）；--preview 只预览差异，
不写库。实际写入先预览再以 confirmed:true 提交。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("客户 id 不能为空")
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
			path := "/api/admin/customers/" + url.PathEscape(id) + "/template"
			if dryRun {
				body := cloneMap(base)
				body["dryRun"] = true
				value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, path, body)
				if err != nil {
					return err
				}
				return a.renderApplyResult(auth.Resolved, value)
			}
			plan := fmt.Sprintf("把权限模板 %s 套用到客户 %s（%s）", tpl, id, modeValue)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			previewBody := cloneMap(base)
			previewBody["dryRun"] = true
			preview, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, path, previewBody)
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
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, path, applyBody)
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
