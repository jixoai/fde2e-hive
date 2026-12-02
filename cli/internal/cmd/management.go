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

// Management-surface commands added in phase 2 (2026-11-14). Every command maps
// to exactly one OpenAPI operation that already exists on the server; nothing
// here invents endpoints. One-time plaintext secrets (initial passwords) follow
// the same discipline as tokens: stderr by default, 0600 file via --password-out,
// never persisted by the CLI.

// maxAccountsPageSize mirrors the server's pageSize ceiling for account lists
// (1-1000 per OpenAPI). Other lists cap at 100; keeping the constants separate
// avoids copy-pasting a bound that does not match the contract.
const maxAccountsPageSize = 1000

// maxListPageSize is the ceiling for tokens/audit/invite-registrations/endpoints/apps lists.
const maxListPageSize = 100

func accountsAdminWriteCommands(a *App) []*cobra.Command {
	return []*cobra.Command{
		newAccountsCreateCommand(a),
		newAccountsResetPasswordCommand(a),
	}
}

func newAccountsCreateCommand(a *App) *cobra.Command {
	var (
		username    string
		displayName string
		password    string
		kind        string
		parentID    string
		passwordOut string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "新建账号（管理员；POST /api/admin/accounts）",
		Long: `新建账号并返回一次性初始密码。

缺省由服务端生成强密码；明文只返回这一次：默认打印到 stderr，
CI 建议 --password-out <path> 写入 0600 文件（内容不打印）。

  --kind personal          普通账号（默认）
  --kind sub --parent <id> 子账号（需同时给父账号）`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			username = strings.TrimSpace(username)
			if username == "" {
				return newUsageError("--username 不能为空")
			}
			targetKind := strings.ToLower(strings.TrimSpace(kind))
			if targetKind == "" {
				targetKind = "personal"
			}
			if targetKind != "personal" && targetKind != "sub" {
				return newUsageError("--kind 只能是 personal 或 sub")
			}
			parentID = strings.TrimSpace(parentID)
			if targetKind == "sub" && parentID == "" {
				return newUsageError("--kind sub 需要 --parent <账号id>")
			}
			if targetKind != "sub" && parentID != "" {
				return newUsageError("--parent 只用于 --kind sub")
			}
			if strings.TrimSpace(passwordOut) != "" {
				if err := validateSecretPath(passwordOut); err != nil {
					return err
				}
			}
			body := map[string]any{"username": username, "kind": targetKind}
			if v := strings.TrimSpace(displayName); v != "" {
				body["displayName"] = v
			}
			if v := strings.TrimSpace(password); v != "" {
				body["password"] = v
			}
			if parentID != "" {
				body["parentAccountId"] = parentID
			}
			plan := "新建账号 " + username + "（" + targetKind + "）"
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
	command.Flags().StringVar(&kind, "kind", "personal", "账号类型：personal|sub")
	command.Flags().StringVar(&parentID, "parent", "", "父账号 id（仅 --kind sub）")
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

func newSubAccountsCommand(a *App) *cobra.Command {
	var (
		page     int
		pageSize int
	)
	command := &cobra.Command{
		Use:   "subaccounts",
		Short: "子账号（本人或管理员的子账号）",
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "列出子账号（GET /api/accounts/sub）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			path := apiclient.WithQuery("/api/accounts/sub", query)
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			envelope := objectOf(value)
			items, _ := envelope["items"].([]any)
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				account := objectOf(item)
				rows = append(rows, []string{
					output.Field(account, "id"),
					output.Field(account, "username"),
					output.Field(account, "displayName"),
					firstNonEmpty(output.Field(account, "parentUsername"), output.Field(account, "parentAccountId")),
					firstNonEmpty(output.Field(account, "statusLabel"), output.Field(account, "status")),
					output.Field(account, "createdAt"),
				})
			}
			a.reportTotal(envelope)
			return a.writeList(auth.Resolved, items,
				[]string{"ID", "USERNAME", "DISPLAY", "PARENT", "STATUS", "CREATED"}, rows)
		},
	}
	list.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	list.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxAccountsPageSize))
	command.AddCommand(list)
	command.AddCommand(newSubAccountsCreateCommand(a))
	return command
}

func newSubAccountsCreateCommand(a *App) *cobra.Command {
	var (
		username    string
		displayName string
		password    string
		parentID    string
		passwordOut string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "新建子账号（POST /api/accounts/sub）",
		Long: `新建子账号；主账号缺省挂在本人名下，管理员可用 --parent 指定父账号。

缺省由服务端生成强密码；明文只返回这一次（stderr 或 --password-out 0600 文件）。
每账号子号数量受服务端配额限制，超限会返回明确错误码。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			username = strings.TrimSpace(username)
			if username == "" {
				return newUsageError("--username 不能为空")
			}
			if strings.TrimSpace(passwordOut) != "" {
				if err := validateSecretPath(passwordOut); err != nil {
					return err
				}
			}
			body := map[string]any{"username": username}
			if v := strings.TrimSpace(displayName); v != "" {
				body["displayName"] = v
			}
			if v := strings.TrimSpace(password); v != "" {
				body["password"] = v
			}
			if v := strings.TrimSpace(parentID); v != "" {
				body["parentAccountId"] = v
			}
			plan := "新建子账号 " + username
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/accounts/sub", body)
			if err != nil {
				return err
			}
			account, err := unwrapObject(value, "account", "新建子账号")
			if err != nil {
				return err
			}
			initial := stringValue(objectOf(value), "initialPassword")
			if err := a.renderAccountCard(auth.Resolved, account); err != nil {
				return err
			}
			if initial == "" {
				return newCLIError("新建子账号响应缺少一次性初始密码")
			}
			return a.emitOneTimeSecret(initial, passwordOut, "初始密码")
		},
	}
	command.Flags().StringVar(&username, "username", "", "用户名（3-30 位字母数字，必填）")
	command.Flags().StringVar(&displayName, "display-name", "", "展示名（缺省＝用户名）")
	command.Flags().StringVar(&password, "password", "", "初始密码（缺省由服务端生成）")
	command.Flags().StringVar(&parentID, "parent", "", "父账号 id（管理员可指定；缺省＝自己）")
	command.Flags().StringVar(&passwordOut, "password-out", "", "把一次性初始密码写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newCapabilitiesCommand(a *App) *cobra.Command {
	var group string
	command := &cobra.Command{
		Use:   "capabilities",
		Short: "能力目录与账号能力",
	}
	catalog := &cobra.Command{
		Use:   "catalog",
		Short: "列出能力目录（GET /api/capabilities/catalog）",
		Long:  "按分组列出全部能力（slug/中文名/说明/风险级），用于分配与自查。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/capabilities/catalog", nil)
			if err != nil {
				return err
			}
			envelope := objectOf(value)
			groups, _ := envelope["groups"].([]any)
			names := map[string]string{}
			for _, g := range groups {
				item := objectOf(g)
				names[stringValue(item, "id")] = stringValue(item, "name")
			}
			items, _ := envelope["items"].([]any)
			filter := strings.TrimSpace(group)
			rows := make([][]string, 0, len(items))
			for _, raw := range items {
				item := objectOf(raw)
				key := stringValue(item, "group")
				if filter != "" && key != filter {
					continue
				}
				rows = append(rows, []string{
					stringValue(item, "slug"),
					stringValue(item, "name"),
					firstNonEmpty(names[key], key),
					stringValue(item, "risk"),
					stringValue(item, "description"),
				})
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.Table(a.Out, []string{"SLUG", "NAME", "GROUP", "RISK", "DESCRIPTION"}, rows)
			})
		},
	}
	catalog.Flags().StringVar(&group, "group", "", "只显示指定分组 id")
	command.AddCommand(catalog)
	return command
}

func newOverviewCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "overview",
		Short: "控制台总览（GET /api/overview）",
		Long:  "一次取回账号、指标、最近活动与计数摘要；表格模式显示指标带与最近活动。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/overview", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				payload := objectOf(value)
				account := objectOf(payload["account"])
				fmt.Fprintf(a.Out, "账号：%s（%s）\n\n",
					firstNonEmpty(stringValue(account, "username"), "-"),
					firstNonEmpty(stringValue(account, "roleLabel"), stringValue(account, "role"), "-"))
				metrics, _ := payload["metrics"].([]any)
				rows := make([][]string, 0, len(metrics))
				for _, raw := range metrics {
					metric := objectOf(raw)
					rows = append(rows, []string{
						stringValue(metric, "label"),
						output.Field(metric, "value") + firstNonEmpty(stringValue(metric, "unit")),
						stringValue(metric, "description"),
					})
				}
				if err := output.Table(a.Out, []string{"METRIC", "VALUE", "NOTE"}, rows); err != nil {
					return err
				}
				activity, _ := payload["recentActivity"].([]any)
				if len(activity) == 0 {
					return nil
				}
				fmt.Fprintln(a.Out)
				recent := make([][]string, 0, len(activity))
				for _, raw := range activity {
					entry := objectOf(raw)
					recent = append(recent, []string{
						firstNonEmpty(stringValue(entry, "relativeTime"), stringValue(entry, "occurredAt")),
						firstNonEmpty(stringValue(entry, "typeLabel"), stringValue(entry, "type")),
						stringValue(entry, "summary"),
					})
				}
				return output.Table(a.Out, []string{"WHEN", "TYPE", "SUMMARY"}, recent)
			})
		},
	}
}

func (a *App) renderAccountCard(r *resolved, account map[string]any) error {
	return a.renderValue(r, account, "table", func() error {
		return writeDetailTable(a.Out, [][2]string{
			{"ID", output.Field(account, "id")},
			{"USERNAME", output.Field(account, "username")},
			{"DISPLAY", output.Field(account, "displayName")},
			{"ROLE", firstNonEmpty(output.Field(account, "roleLabel"), output.Field(account, "role"))},
			{"KIND", firstNonEmpty(output.Field(account, "kindLabel"), output.Field(account, "kind"))},
			{"STATUS", firstNonEmpty(output.Field(account, "statusLabel"), output.Field(account, "status"))},
			{"MUST-CHANGE", output.Field(account, "mustChangePassword")},
			{"CREATED", output.Field(account, "createdAt")},
		})
	})
}

// emitOneTimeSecret prints a one-time plaintext either to a 0600 file or to
// stderr. stdout stays machine-readable metadata only.
func (a *App) emitOneTimeSecret(secret, outPath, label string) error {
	a.warn("一次性" + label + "只显示这一次，离开本屏后无法再取回，请立即保存。")
	if strings.TrimSpace(outPath) != "" {
		if err := writeSecretFile(outPath, ensureTrailingNewline(secret)); err != nil {
			return err
		}
		fmt.Fprintf(a.Err, "%s已写入 %s（权限 0600；内容不打印）。\n", label, outPath)
		return nil
	}
	fmt.Fprintf(a.Err, "%s：%s\n", label, secret)
	return nil
}

// reportTotal prints paging metadata to stderr so table output stays clean but
// scripts and humans still see "how many are left".
func (a *App) reportTotal(envelope map[string]any) {
	total, totalOK := envelope["total"]
	page, pageOK := envelope["page"]
	pageSize, pageSizeOK := envelope["pageSize"]
	if !totalOK && !pageOK {
		return
	}
	parts := make([]string, 0, 3)
	if totalOK {
		parts = append(parts, fmt.Sprintf("total=%v", total))
	}
	if pageOK {
		parts = append(parts, fmt.Sprintf("page=%v", page))
	}
	if pageSizeOK {
		parts = append(parts, fmt.Sprintf("pageSize=%v", pageSize))
	}
	fmt.Fprintf(a.Err, "（%s）\n", strings.Join(parts, " "))
}
