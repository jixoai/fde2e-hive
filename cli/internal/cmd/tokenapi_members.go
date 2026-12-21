package cmd

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Token API member access commands. Members share the authorization-code
// substrate (seats, templates, WebSocket, usage/service proxy); management is
// owner/admin only and member login itself is browser/desktop-only (the CLI
// must not hold member passwords).

func newTokenAPIMembersCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "members",
		Short: "Token API 成员账号（直接登录的成员 access）",
	}
	command.AddCommand(
		newTokenAPIMembersListCommand(a),
		newTokenAPIMembersGetCommand(a),
		newTokenAPIMembersCreateCommand(a),
		newTokenAPIMembersUpdateCommand(a),
		newTokenAPIMembersRevokeCommand(a),
		newTokenAPIMembersRestoreCommand(a),
		newTokenAPIMembersDeleteCommand(a),
		newTokenAPIMembersDevicesDeleteCommand(a),
	)
	return command
}

func tokenAPIMemberRows(member map[string]any) [][2]string {
	rows := tokenAPIRows(member, "id", "name", "kind", "status", "maxDevices", "deviceCount", "onlineCount")
	if ref, ok := member["member"].(map[string]any); ok {
		rows = append(rows,
			[2]string{"MEMBER-ACCOUNT-ID", tokenAPIField(ref, "accountId")},
			[2]string{"MEMBER-USERNAME", tokenAPIField(ref, "username")},
			[2]string{"MEMBER-DISPLAY-NAME", tokenAPIField(ref, "displayName")},
		)
	}
	return rows
}

func newTokenAPIMembersListCommand(a *App) *cobra.Command {
	var all bool
	command := &cobra.Command{
		Use:   "list",
		Short: "列出 Token API 成员账号（GET /api/token-api/members）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := "/api/token-api/members"
			if all {
				path += "?all=1"
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := make([][]string, 0)
				for _, raw := range tokenAPIListItems(value) {
					item := objectOf(raw)
					username := ""
					if ref, ok := item["member"].(map[string]any); ok {
						username = tokenAPIField(ref, "username")
					}
					rows = append(rows, []string{
						tokenAPIField(item, "id"),
						tokenAPIField(item, "name"),
						username,
						tokenAPIField(item, "status"),
						tokenAPIField(item, "deviceCount") + "/" + tokenAPIField(item, "maxDevices"),
						tokenAPIField(item, "onlineCount"),
					})
				}
				return output.Table(a.Out, []string{"ID", "NAME", "USERNAME", "STATUS", "SEATS", "ONLINE"}, rows)
			})
		},
	}
	command.Flags().BoolVar(&all, "all", false, "管理员：跨账号列出全部成员")
	return command
}

func newTokenAPIMembersGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "查看 Token API 成员详情（GET /api/token-api/members/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, tokenAPIPath("members", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				member := tokenAPIInner(value, "member")
				rows := tokenAPIMemberRows(member)
				rows = append(rows,
					[2]string{"TEMPLATE", tokenAPIField(member, "template")},
					[2]string{"PARAMS", tokenAPIField(member, "params")},
					[2]string{"DEVICES", tokenAPIField(member, "devices")},
				)
				return writeDetailTable(a.Out, rows)
			})
		},
	}
}

func newTokenAPIMembersCreateCommand(a *App) *cobra.Command {
	var username, name string
	var maxDevices int
	command := &cobra.Command{
		Use:   "create --username <username>",
		Short: "启用 Token API 成员账号（POST /api/token-api/members）",
		Long:  "把企业成员账号启用为 Token API 成员。一个成员账号全局只能在一个工作区启用；成员用 Hive 账号密码在桌面客户端登录换取设备令牌。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			payload := map[string]any{"username": username}
			if cmd.Flags().Changed("name") {
				payload["name"] = name
			}
			if cmd.Flags().Changed("max-devices") {
				if maxDevices < 1 || maxDevices > 100 {
					return newUsageError("--max-devices 须为 1–100")
				}
				payload["maxDevices"] = maxDevices
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/token-api/members", payload)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				member := tokenAPIInner(value, "member")
				return writeDetailTable(a.Out, tokenAPIMemberRows(member))
			})
		},
	}
	command.Flags().StringVar(&username, "username", "", "成员账号用户名（大小写不敏感）")
	command.Flags().StringVar(&name, "name", "", "成员显示名称（缺省＝账号显示名/用户名）")
	command.Flags().IntVar(&maxDevices, "max-devices", 3, "最大设备席位（1–100）")
	_ = command.MarkFlagRequired("username")
	return command
}

func newTokenAPIMembersUpdateCommand(a *App) *cobra.Command {
	var yes bool
	var name string
	var maxDevices int
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "修改 Token API 成员账号（PATCH /api/token-api/members/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			payload := map[string]any{}
			if cmd.Flags().Changed("name") {
				payload["name"] = name
			}
			if cmd.Flags().Changed("max-devices") {
				payload["maxDevices"] = maxDevices
			}
			if err := a.confirmDestructive("修改 Token API 成员账号 "+args[0]+"（席位变更会广播给在线设备）", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, tokenAPIPath("members", args[0]), payload)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				member := tokenAPIInner(value, "member")
				return writeDetailTable(a.Out, tokenAPIRows(member, "id", "name", "kind", "status", "maxDevices"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新成员显示名称")
	command.Flags().IntVar(&maxDevices, "max-devices", 0, "新设备席位上限（1–100）")
	addYesFlag(command, &yes)
	return command
}

func newTokenAPIMembersRevokeCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "revoke <id>",
		Short: "注销 Token API 成员访问（POST /api/token-api/members/{id}/revoke）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("注销 Token API 成员访问 "+args[0]+"（在线设备会收到 revoked 并断开）", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, tokenAPIPath("members", args[0], "revoke"), map[string]any{})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				member := tokenAPIInner(value, "member")
				return writeDetailTable(a.Out, tokenAPIRows(member, "id", "name", "status", "revokedAt"))
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newTokenAPIMembersRestoreCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "restore <id>",
		Short: "恢复 Token API 成员访问（POST /api/token-api/members/{id}/restore）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, tokenAPIPath("members", args[0], "restore"), map[string]any{})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				member := tokenAPIInner(value, "member")
				return writeDetailTable(a.Out, tokenAPIRows(member, "id", "name", "status", "revokedAt"))
			})
		},
	}
}

func newTokenAPIMembersDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除 Token API 成员访问（DELETE /api/token-api/members/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("删除 Token API 成员访问 "+args[0]+"（级联设备与成员令牌，在线会话断开）", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, tokenAPIPath("members", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintln(a.Out, "已删除成员访问。")
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newTokenAPIMembersDevicesDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "devices-delete <id> <device-id>",
		Short: "解绑 Token API 成员设备（DELETE /api/token-api/members/{id}/devices/{deviceId}）",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("解绑成员设备 "+args[1]+"（成员访问 "+args[0]+"）", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, tokenAPIPath("members", args[0], "devices", args[1]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintln(a.Out, "已解绑成员设备。")
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}
