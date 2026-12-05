package cmd

// Admin mailbox control plane. These commands require an admin account plus
// mail:read (reads) or mail:admin (writes) on a machine credential; a browser
// admin session only needs the role. Nothing here talks to Webmail: it is the
// Stalwart control plane (mailboxes, aliases, reconciliation, health).

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

const maxMailAdminPageSize = 100

func newMailAdminCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "admin",
		Short: "邮箱管理面（管理员；需 mail:read / mail:admin）",
		Long: `管理邮箱控制面：邮箱开通/更新/删除/重置密码、别名、健康检查与补偿任务。

机器凭据需要管理员账号 + 对应 scope：
  mail:read   列表 / 详情 / 别名列表 / 健康
  mail:admin  创建 / 更新 / 删除 / 重置密码 / 别名增删 / 补偿

自助 PAT（非 CLI 授权签发）访问管理面一律 403。`,
	}
	command.AddCommand(
		newMailAdminMailboxesCommand(a),
		newMailAdminAliasesCommand(a),
		newMailAdminHealthCommand(a),
		newMailAdminReconcileCommand(a),
		newMailAdminRetryJobsCommand(a),
	)
	return command
}

func newMailAdminMailboxesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "mailboxes",
		Short: "邮箱开学管理",
	}
	var (
		status    string
		ownerType string
		query     string
		page      int
		pageSize  int
	)
	list := &cobra.Command{
		Use:   "list",
		Short: "列出邮箱（GET /api/admin/mailboxes）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxMailAdminPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxMailAdminPageSize))
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			values := url.Values{}
			values.Set("page", strconv.Itoa(page))
			values.Set("pageSize", strconv.Itoa(pageSize))
			if strings.TrimSpace(status) != "" {
				values.Set("status", strings.TrimSpace(status))
			}
			if strings.TrimSpace(ownerType) != "" {
				values.Set("ownerType", strings.TrimSpace(ownerType))
			}
			if strings.TrimSpace(query) != "" {
				values.Set("q", strings.TrimSpace(query))
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet,
				"/api/admin/mailboxes?"+values.Encode(), nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "邮箱列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				box := objectOf(item)
				owner := firstNonEmpty(output.Field(box, "ownerUsername"), output.Field(box, "ownerRef"), "-")
				rows = append(rows, []string{
					output.Field(box, "id"),
					output.Field(box, "address"),
					output.Field(box, "status"),
					output.Field(box, "ownerType"),
					owner,
					output.Field(box, "usedBytes") + "/" + output.Field(box, "quotaBytes"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "ADDRESS", "STATUS", "OWNER", "OWNER NAME", "USED/QUOTA"}, rows)
		},
	}
	list.Flags().StringVar(&status, "status", "", "状态筛选：pending|active|suspended")
	list.Flags().StringVar(&ownerType, "owner-type", "", "归属筛选：account|agent")
	list.Flags().StringVar(&query, "search", "", "地址/名称搜索")
	list.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	list.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxMailAdminPageSize))
	command.AddCommand(list)

	get := &cobra.Command{
		Use:   "get <id>",
		Short: "邮箱详情（GET /api/admin/mailboxes/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邮箱 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/admin/mailboxes/"+url.PathEscape(id), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, mailboxDetailRows(objectOf(value)))
			})
		},
	}
	command.AddCommand(get)

	var (
		ownerAccountID string
		ownerRef       string
		localPart      string
		displayName    string
		quotaBytes     int64
		createYes      bool
	)
	create := &cobra.Command{
		Use:   "create",
		Short: "开通邮箱（POST /api/admin/mailboxes；需 mail:admin）",
		Long: `为账号（--owner-account-id）或 AI 员工（--owner-ref）创建待开通邮箱。
引擎调用由 reconciler 异步完成；新邮箱不返回密码，用 reset-password 获取一次性明文。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			kind := strings.TrimSpace(ownerType)
			if kind != "account" && kind != "agent" {
				return newUsageError("--owner-type 只能是 account 或 agent")
			}
			body := map[string]any{"ownerType": kind}
			switch kind {
			case "account":
				if strings.TrimSpace(ownerAccountID) == "" {
					return newUsageError("--owner-account-id 必填（account 型邮箱）")
				}
				body["ownerAccountId"] = strings.TrimSpace(ownerAccountID)
			case "agent":
				if strings.TrimSpace(ownerRef) == "" {
					return newUsageError("--owner-ref 必填（agent 型邮箱）")
				}
				body["ownerRef"] = strings.TrimSpace(ownerRef)
			}
			if strings.TrimSpace(localPart) != "" {
				body["localPart"] = strings.TrimSpace(localPart)
			}
			if strings.TrimSpace(displayName) != "" {
				body["displayName"] = strings.TrimSpace(displayName)
			}
			if quotaBytes > 0 {
				body["quotaBytes"] = quotaBytes
			}
			plan := "开通 " + kind + " 型邮箱"
			if strings.TrimSpace(displayName) != "" {
				plan += "：" + displayName
			}
			if err := a.confirmDestructive(plan, createYes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/mailboxes", body)
			if err != nil {
				return err
			}
			mailbox, err := unwrapObject(value, "mailbox", "开通邮箱")
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, mailboxDetailRows(mailbox))
			})
		},
	}
	create.Flags().StringVar(&ownerType, "owner-type", "account", "归属类型：account|agent")
	create.Flags().StringVar(&ownerAccountID, "owner-account-id", "", "账号 id（owner-type=account）")
	create.Flags().StringVar(&ownerRef, "owner-ref", "", "员工稳定标识（owner-type=agent）")
	create.Flags().StringVar(&localPart, "local-part", "", "地址 local part（缺省用用户名/ownerRef）")
	create.Flags().StringVar(&displayName, "display-name", "", "展示名")
	create.Flags().Int64Var(&quotaBytes, "quota-bytes", 0, "配额字节（缺省用服务默认值）")
	addYesFlag(create, &createYes)
	command.AddCommand(create)

	var (
		updateDisplay string
		updateStatus  string
		updateQuota   int64
		updateYes     bool
	)
	update := &cobra.Command{
		Use:   "update <id>",
		Short: "更新邮箱（PATCH /api/admin/mailboxes/{id}；需 mail:admin）",
		Long:  `只改 --display-name / --status / --quota-bytes 中给出的项；未给出的保持原值。`,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邮箱 id 不能为空")
			}
			changed := false
			body := map[string]any{}
			if cmd.Flags().Changed("display-name") {
				body["displayName"] = updateDisplay
				changed = true
			}
			if cmd.Flags().Changed("status") {
				target := strings.ToLower(strings.TrimSpace(updateStatus))
				if target != "active" && target != "suspended" {
					return newUsageError("--status 只能是 active 或 suspended")
				}
				body["status"] = target
				changed = true
			}
			if cmd.Flags().Changed("quota-bytes") {
				if updateQuota <= 0 {
					return newUsageError("--quota-bytes 必须为正数")
				}
				body["quotaBytes"] = updateQuota
				changed = true
			}
			if !changed {
				return newUsageError("至少给出 --display-name / --status / --quota-bytes 之一")
			}
			if err := a.confirmDestructive("更新邮箱 "+id, updateYes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, "/api/admin/mailboxes/"+url.PathEscape(id), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, mailboxDetailRows(objectOf(value)))
			})
		},
	}
	update.Flags().StringVar(&updateDisplay, "display-name", "", "展示名")
	update.Flags().StringVar(&updateStatus, "status", "", "状态：active|suspended")
	update.Flags().Int64Var(&updateQuota, "quota-bytes", 0, "配额字节")
	addYesFlag(update, &updateYes)
	command.AddCommand(update)

	var (
		confirmAddress string
		deleteYes      bool
	)
	remove := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除邮箱（DELETE /api/admin/mailboxes/{id}；需 mail:admin）",
		Long:  `必须用 --confirm-address 原样键入邮箱地址（服务端二次校验，防误删）。`,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邮箱 id 不能为空")
			}
			if strings.TrimSpace(confirmAddress) == "" {
				return newUsageError("--confirm-address 必填（原样键入要删除的邮箱地址）")
			}
			plan := "删除邮箱 " + id + "\n确认地址：" + confirmAddress + "\n该操作不可撤销，邮件数据将被移除。"
			if err := a.confirmDestructive(plan, deleteYes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete,
				"/api/admin/mailboxes/"+url.PathEscape(id),
				map[string]any{"confirmAddress": strings.TrimSpace(confirmAddress)}); err != nil {
				return err
			}
			a.info("已删除邮箱 %s\n", id)
			return nil
		},
	}
	remove.Flags().StringVar(&confirmAddress, "confirm-address", "", "原样键入邮箱地址（必填）")
	addYesFlag(remove, &deleteYes)
	command.AddCommand(remove)

	var (
		mode        string
		newPassword string
		confirmPass string
		passwordOut string
		resetYes    bool
	)
	reset := &cobra.Command{
		Use:   "reset-password <id>",
		Short: "重置邮箱密码（POST /api/admin/mailboxes/{id}/reset-password；需 mail:admin）",
		Long: `随机模式（默认）返回一次性明文：stderr 打印，或用 --password-out 写入 0600 文件。
manual 模式提交 --new-password（10-128 位）；管理员不能用 follow_hive。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邮箱 id 不能为空")
			}
			targetMode := strings.ToLower(strings.TrimSpace(mode))
			if targetMode == "" {
				targetMode = "random"
			}
			body := map[string]any{"mode": targetMode}
			switch targetMode {
			case "random":
			case "manual":
				if len([]rune(newPassword)) < 10 || len([]rune(newPassword)) > 128 {
					return newUsageError("--new-password 长度 10-128")
				}
				if newPassword != confirmPass {
					return newUsageError("--new-password 与 --confirm-password 不一致")
				}
				body["newPassword"] = newPassword
				body["confirmPassword"] = confirmPass
			default:
				return newUsageError("--mode 只能是 random 或 manual")
			}
			if strings.TrimSpace(passwordOut) != "" {
				if err := validateSecretPath(passwordOut); err != nil {
					return err
				}
			}
			if err := a.confirmDestructive("重置邮箱 "+id+" 密码（mode="+targetMode+"）", resetYes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				"/api/admin/mailboxes/"+url.PathEscape(id)+"/reset-password", body)
			if err != nil {
				return err
			}
			result := objectOf(value)
			if err := a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"模式", output.Field(result, "mode")},
					{"跟随 Hive 密码", output.Field(result, "passwordFollowsHive")},
				})
			}); err != nil {
				return err
			}
			plaintext := stringValue(result, "password")
			if plaintext == "" {
				return nil
			}
			return a.emitOneTimeSecret(plaintext, passwordOut, "邮箱密码")
		},
	}
	reset.Flags().StringVar(&mode, "mode", "random", "random|manual")
	reset.Flags().StringVar(&newPassword, "new-password", "", "manual 模式的新密码（10-128 位）")
	reset.Flags().StringVar(&confirmPass, "confirm-password", "", "manual 模式的确认密码")
	reset.Flags().StringVar(&passwordOut, "password-out", "", "把一次性明文写入该文件（0600）")
	addYesFlag(reset, &resetYes)
	command.AddCommand(reset)
	return command
}

func newMailAdminAliasesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "aliases",
		Short: "邮箱别名",
	}
	var mailboxID string
	list := &cobra.Command{
		Use:   "list",
		Short: "列出邮箱别名（GET /api/admin/mail-aliases）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			values := url.Values{}
			if strings.TrimSpace(mailboxID) != "" {
				values.Set("mailboxId", strings.TrimSpace(mailboxID))
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := "/api/admin/mail-aliases"
			if encoded := values.Encode(); encoded != "" {
				path += "?" + encoded
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "别名列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				alias := objectOf(item)
				rows = append(rows, []string{
					output.Field(alias, "id"),
					output.Field(alias, "address"),
					output.Field(alias, "status"),
					output.Field(alias, "createdAt"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items, []string{"ID", "ADDRESS", "STATUS", "CREATED"}, rows)
		},
	}
	list.Flags().StringVar(&mailboxID, "mailbox", "", "只列该邮箱的别名")
	command.AddCommand(list)

	var (
		createMailbox string
		address       string
	)
	create := &cobra.Command{
		Use:   "create",
		Short: "新增别名（POST /api/admin/mail-aliases；需 mail:admin）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(createMailbox) == "" {
				return newUsageError("--mailbox 必填（目标邮箱 id）")
			}
			if strings.TrimSpace(address) == "" {
				return newUsageError("--address 必填（完整地址或 local part）")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/mail-aliases",
				map[string]any{"mailboxId": strings.TrimSpace(createMailbox), "address": strings.TrimSpace(address)})
			if err != nil {
				return err
			}
			alias, err := unwrapObject(value, "alias", "新增别名")
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"别名 id", output.Field(alias, "id")},
					{"地址", output.Field(alias, "address")},
					{"状态", output.Field(alias, "status")},
				})
			})
		},
	}
	create.Flags().StringVar(&createMailbox, "mailbox", "", "目标邮箱 id（必填）")
	create.Flags().StringVar(&address, "address", "", "别名地址（完整地址或 local part，必填）")
	command.AddCommand(create)

	var deleteYes bool
	remove := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除别名（DELETE /api/admin/mail-aliases/{id}；需 mail:admin）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("别名 id 不能为空")
			}
			if err := a.confirmDestructive("删除别名 "+id, deleteYes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, "/api/admin/mail-aliases/"+url.PathEscape(id), nil); err != nil {
				return err
			}
			a.info("已删除别名 %s\n", id)
			return nil
		},
	}
	addYesFlag(remove, &deleteYes)
	command.AddCommand(remove)
	return command
}

func newMailAdminHealthCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "health",
		Short: "邮件引擎健康（GET /api/admin/mail/health）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/admin/mail/health", nil)
			if err != nil {
				return err
			}
			health := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := [][2]string{}
				for _, key := range []string{"enabled", "reachable", "queuedJobs", "failedJobs", "lastReconcileAt"} {
					if _, ok := health[key]; ok {
						rows = append(rows, [2]string{key, output.Field(health, key)})
					}
				}
				if len(rows) == 0 {
					return writeDetailTable(a.Out, [][2]string{{"健康状态", "见 -o json"}})
				}
				return writeDetailTable(a.Out, rows)
			})
		},
	}
}

func newMailAdminReconcileCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "reconcile",
		Short: "手动触发邮件补偿（POST /api/admin/mail/reconcile）",
		Long:  `让 reconciler 立即跑一轮 outbox（开通/停用/删号补偿）。日常无需手动触发。`,
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/mail/reconcile", nil); err != nil {
				return err
			}
			a.info("已触发邮件补偿。\n")
			return nil
		},
	}
	return command
}

func newMailAdminRetryJobsCommand(a *App) *cobra.Command {
	var mailboxID string
	command := &cobra.Command{
		Use:   "retry-jobs",
		Short: "重试失败的邮件任务（POST /api/admin/mail/jobs/retry）",
		Long:  `把失败的 outbox 任务重新入队；--mailbox 只重试该邮箱。`,
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			body := map[string]any{}
			if strings.TrimSpace(mailboxID) != "" {
				body["mailboxId"] = strings.TrimSpace(mailboxID)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/mail/jobs/retry", body)
			if err != nil {
				return err
			}
			retried := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"重试任务数", output.Field(retried, "retried")}})
			})
		},
	}
	command.Flags().StringVar(&mailboxID, "mailbox", "", "只重试该邮箱 id")
	return command
}

// mailboxDetailRows renders the admin mailbox DTO as a key/value table.
func mailboxDetailRows(mailbox map[string]any) [][2]string {
	rows := [][2]string{
		{"ID", output.Field(mailbox, "id")},
		{"地址", output.Field(mailbox, "address")},
		{"展示名", output.Field(mailbox, "displayName")},
		{"状态", output.Field(mailbox, "status")},
		{"归属类型", output.Field(mailbox, "ownerType")},
		{"归属账号", firstNonEmpty(output.Field(mailbox, "ownerUsername"), output.Field(mailbox, "ownerAccountId"), output.Field(mailbox, "ownerRef"))},
		{"配额", output.Field(mailbox, "quotaBytes")},
		{"已用", output.Field(mailbox, "usedBytes")},
		{"密码跟随 Hive", output.Field(mailbox, "passwordFollowsHive")},
		{"创建时间", output.Field(mailbox, "createdAt")},
	}
	if aliases, ok := mailbox["aliases"].([]any); ok && len(aliases) > 0 {
		rows = append(rows, [2]string{"别名", addressList(aliases)})
	}
	return rows
}
