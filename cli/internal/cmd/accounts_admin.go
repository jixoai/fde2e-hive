package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Admin account writes. The wire calls are exactly the OpenAPI operations
// (ban/unban, capabilities grant/PUT/revoke); "set-status" is the CLI's
// ergonomic name for the ban/unban pair, not a new endpoint.

func accountsAdminCommands(a *App) []*cobra.Command {
	return []*cobra.Command{
		newAccountsSetStatusCommand(a),
		newAccountsCapabilitiesCommand(a),
		newAccountsGrantCommand(a),
		newAccountsRevokeCapabilityCommand(a),
		newAccountsSetCapabilitiesCommand(a),
	}
}

func accountPath(id, suffix string) string {
	return "/api/admin/accounts/" + url.PathEscape(id) + suffix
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

func newAccountsCapabilitiesCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "capabilities <id>",
		Short: "查看账号能力（GET /api/admin/accounts/{id}/capabilities）",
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
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, accountPath(id, "/capabilities"), nil)
			if err != nil {
				return err
			}
			return a.renderCapabilityAdmin(auth.Resolved, objectOf(value))
		},
	}
}

func newAccountsGrantCommand(a *App) *cobra.Command {
	var (
		capability string
		expiresAt  string
	)
	command := &cobra.Command{
		Use:   "grant <id>",
		Short: "授予单项能力（POST /api/admin/accounts/{id}/capabilities）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("账号 id 不能为空")
			}
			slug := strings.TrimSpace(capability)
			if slug == "" {
				return newUsageError("需要 --capability（能力 slug，例如 tokens:read）")
			}
			body := map[string]any{"capability": slug}
			if trimmed := strings.TrimSpace(expiresAt); trimmed != "" {
				deadline, err := time.Parse(time.RFC3339, trimmed)
				if err != nil {
					return newUsageError("--expires-at 需要 RFC3339 时间（例如 2027-01-01T00:00:00Z）")
				}
				if !deadline.After(a.now()) {
					return newUsageError("--expires-at 必须晚于当前时间")
				}
				body["expiresAt"] = deadline.UTC().Format(time.RFC3339)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, accountPath(id, "/capabilities"), body)
			if err != nil {
				return err
			}
			granted, err := unwrapObject(value, "capability", "授予能力")
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, granted, "table", func() error {
				return writeDetailTable(a.Out, capabilityRows(granted))
			})
		},
	}
	command.Flags().StringVar(&capability, "capability", "", "能力 slug（必填，见 capabilities catalog）")
	command.Flags().StringVar(&expiresAt, "expires-at", "", "授权到期时间（RFC3339；省略＝永久）")
	return command
}

func newAccountsRevokeCapabilityCommand(a *App) *cobra.Command {
	var (
		capability string
		yes        bool
	)
	command := &cobra.Command{
		Use:   "revoke-capability <id>",
		Short: "回收单项能力（DELETE /api/admin/accounts/{id}/capabilities/{capability}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("账号 id 不能为空")
			}
			slug := strings.TrimSpace(capability)
			if slug == "" {
				return newUsageError("需要 --capability（能力 slug）")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := fmt.Sprintf("回收账号 %s 的能力 %s\n若该能力来自父账号继承，回收直接授予后仍可能继续生效。", id, slug)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			path := accountPath(id, "/capabilities/"+url.PathEscape(slug))
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "已回收账号 %s 的能力 %s。\n", id, slug)
				return nil
			})
		},
	}
	command.Flags().StringVar(&capability, "capability", "", "能力 slug（必填）")
	addYesFlag(command, &yes)
	return command
}

func newAccountsSetCapabilitiesCommand(a *App) *cobra.Command {
	var (
		capabilities []string
		clear        bool
		yes          bool
	)
	command := &cobra.Command{
		Use:   "set-capabilities <id>",
		Short: "整套替换直接授予能力（PUT /api/admin/accounts/{id}/capabilities）",
		Long: `整套替换账号的直接授予能力（幂等）。

不在列表中的直接授予会被回收；父账号继承不受影响。
--clear 发送空数组，清空全部直接授予。未加 --yes 时只打印计划。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("账号 id 不能为空")
			}
			if clear && len(capabilities) > 0 {
				return newUsageError("--clear 与 --capability 不能同时使用")
			}
			if !clear && len(capabilities) == 0 {
				return newUsageError("需要至少一个 --capability，或用 --clear 清空").
					withHint("示例：hive accounts set-capabilities <id> --capability tokens:read --capability audit:read --yes")
			}
			unique := make([]string, 0, len(capabilities))
			seen := map[string]bool{}
			for _, raw := range capabilities {
				slug := strings.TrimSpace(raw)
				if slug == "" {
					return newUsageError("--capability 不能为空")
				}
				if seen[slug] {
					continue
				}
				seen[slug] = true
				unique = append(unique, slug)
			}
			grants := make([]map[string]string, 0, len(unique))
			for _, slug := range unique {
				grants = append(grants, map[string]string{"capability": slug})
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := fmt.Sprintf("替换账号 %s 的直接授予能力（共 %d 项）", id, len(unique))
			if clear {
				plan = "清空账号 " + id + " 的直接授予能力（父账号继承不受影响）"
			} else {
				plan += "\n目标：" + strings.Join(unique, ", ") + "\n不在列表中的直接授予会被回收。"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, accountPath(id, "/capabilities"),
				map[string]any{"grants": grants})
			if err != nil {
				return err
			}
			return a.renderCapabilityAdmin(auth.Resolved, objectOf(value))
		},
	}
	command.Flags().StringArrayVar(&capabilities, "capability", nil, "能力 slug（可重复）")
	command.Flags().BoolVar(&clear, "clear", false, "清空全部直接授予（发送空数组）")
	addYesFlag(command, &yes)
	return command
}

func (a *App) renderCapabilityAdmin(r *resolved, value map[string]any) error {
	return a.renderValue(r, value, "table", func() error {
		items := objectSlice(value["items"])
		rows := make([][]string, 0, len(items))
		for _, item := range items {
			rows = append(rows, []string{
				output.Field(item, "capability"),
				output.Field(item, "name"),
				firstNonEmpty(output.Field(item, "sourceLabel"), output.Field(item, "source")),
				output.Field(item, "expiresAt"),
				capabilityInherited(item),
			})
		}
		if err := output.Table(a.Out, []string{"CAPABILITY", "NAME", "SOURCE", "EXPIRES", "INHERITED"}, rows); err != nil {
			return err
		}
		if len(items) == 0 {
			fmt.Fprintln(a.Out, "（该账号没有直接授予的能力）")
		}
		effective := objectSlice(value["effective"])
		parent := output.Field(value, "parentAccountId")
		inherited := capabilityBool(value, "inheritedFromParent")
		a.info("直接授予 %d 项；有效 %d 项；父账号继承：%s（父账号 %s）",
			len(items), len(effective), yesNo(inherited), parent)
		return nil
	})
}

func capabilityRows(capability map[string]any) [][2]string {
	return [][2]string{
		{"CAPABILITY", output.Field(capability, "capability")},
		{"NAME", output.Field(capability, "name")},
		{"DESCRIPTION", output.Field(capability, "description")},
		{"GROUP", output.Field(capability, "group")},
		{"SOURCE", firstNonEmpty(output.Field(capability, "sourceLabel"), output.Field(capability, "source"))},
		{"EXPIRES", output.Field(capability, "expiresAt")},
		{"INHERITED", capabilityInherited(capability)},
	}
}

func capabilityInherited(capability map[string]any) string {
	if capabilityBool(capability, "inheritedFromParent") {
		if parent := output.Field(capability, "inheritedFromUserId"); parent != "-" {
			return "父账号 " + parent
		}
		return "是"
	}
	return "否"
}

func capabilityBool(object map[string]any, key string) bool {
	value, _ := object[key].(bool)
	return value
}

func yesNo(value bool) string {
	if value {
		return "是"
	}
	return "否"
}
