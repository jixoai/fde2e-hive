package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Token API application service commands (templates / codes / devices / usage).
//
// The command paths mirror the server's x-hive-* projection in
// operations_generated.go; the server enforces account scoping and the
// tokenapi:read / tokenapi:write / tokenapi:reveal scopes (reveal requires
// tokenapi:reveal).

func newTokenAPICommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "token-api",
		Short: "Token API 应用服务（配置模板、授权码、设备、Magpie 用量与服务信息）",
	}
	command.AddCommand(
		newTokenAPITemplatesCommand(a),
		newTokenAPICodesCommand(a),
		newTokenAPIMembersCommand(a),
		newTokenAPIDevicesCommand(a),
		newTokenAPIUsageCommand(a),
		newTokenAPIMeCommand(a),
	)
	return command
}

func tokenAPIPath(parts ...string) string {
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		escaped = append(escaped, url.PathEscape(part))
	}
	return "/api/token-api/" + strings.Join(escaped, "/")
}

func tokenAPIField(object map[string]any, key string) string {
	value, ok := object[key]
	if !ok || value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return fmt.Sprintf("%g", typed)
	case bool:
		if typed {
			return "true"
		}
		return "false"
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(encoded)
	}
}

func tokenAPIRows(object map[string]any, keys ...string) [][2]string {
	rows := make([][2]string, 0, len(keys))
	for _, key := range keys {
		rows = append(rows, [2]string{strings.ToUpper(key), tokenAPIField(object, key)})
	}
	return rows
}

func tokenAPIListItems(value any) []any {
	items, _ := objectOf(value)["items"].([]any)
	return items
}

func tokenAPIInner(value any, key string) map[string]any {
	inner, _ := objectOf(value)[key].(map[string]any)
	return inner
}

// ---------------------------------------------------------------------------
// templates
// ---------------------------------------------------------------------------

func newTokenAPITemplatesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "templates",
		Short: "Token API 配置模板",
	}
	command.AddCommand(
		newTokenAPITemplatesListCommand(a),
		newTokenAPITemplatesGetCommand(a),
		newTokenAPITemplatesCreateCommand(a),
		newTokenAPITemplatesUpdateCommand(a),
		newTokenAPITemplatesDeleteCommand(a),
		newTokenAPITemplatesApplyCommand(a),
	)
	return command
}

func newTokenAPITemplatesListCommand(a *App) *cobra.Command {
	var all bool
	command := &cobra.Command{
		Use:   "list",
		Short: "列出 Token API 配置模板（GET /api/token-api/templates）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := "/api/token-api/templates"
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
					rows = append(rows, []string{
						tokenAPIField(item, "id"),
						tokenAPIField(item, "name"),
						tokenAPIField(item, "version"),
						tokenAPIField(item, "usedBy"),
						tokenAPIField(item, "updatedAt"),
					})
				}
				return output.Table(a.Out, []string{"ID", "NAME", "VERSION", "USED-BY", "UPDATED"}, rows)
			})
		},
	}
	command.Flags().BoolVar(&all, "all", false, "管理员：跨账号列出全部模板")
	return command
}

func newTokenAPITemplatesGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "查看 Token API 配置模板详情（GET /api/token-api/templates/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, tokenAPIPath("templates", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				template := tokenAPIInner(value, "template")
				return writeDetailTable(a.Out, tokenAPIRows(template,
					"id", "name", "description", "version", "usedBy", "body", "params", "createdAt", "updatedAt"))
			})
		},
	}
}

func newTokenAPITemplatesCreateCommand(a *App) *cobra.Command {
	var name, description, body string
	command := &cobra.Command{
		Use:   "create",
		Short: "创建 Token API 配置模板（POST /api/token-api/templates）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/token-api/templates", map[string]any{
				"name": name, "description": description, "body": body,
			})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				template := tokenAPIInner(value, "template")
				return writeDetailTable(a.Out, tokenAPIRows(template, "id", "name", "version", "params"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "模板名称")
	command.Flags().StringVar(&description, "description", "", "模板描述")
	command.Flags().StringVar(&body, "body", "", "模板 JSON 文本（含 {{param}} 占位符）")
	_ = command.MarkFlagRequired("name")
	_ = command.MarkFlagRequired("body")
	return command
}

func newTokenAPITemplatesUpdateCommand(a *App) *cobra.Command {
	var yes bool
	var name, description, body string
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新 Token API 配置模板（PUT /api/token-api/templates/{id}）",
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
			if cmd.Flags().Changed("description") {
				payload["description"] = description
			}
			if cmd.Flags().Changed("body") {
				payload["body"] = body
			}
			if err := a.confirmDestructive("更新 Token API 配置模板 "+args[0]+"（已绑定它的在线设备会收到新配置）", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, tokenAPIPath("templates", args[0]), payload)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				template := tokenAPIInner(value, "template")
				return writeDetailTable(a.Out, tokenAPIRows(template, "id", "name", "version", "params"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&description, "description", "", "新描述")
	command.Flags().StringVar(&body, "body", "", "新模板 JSON 文本")
	addYesFlag(command, &yes)
	return command
}

func newTokenAPITemplatesDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除 Token API 配置模板（DELETE /api/token-api/templates/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("删除 Token API 配置模板 "+args[0], yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, tokenAPIPath("templates", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintln(a.Out, "已删除模板。")
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newTokenAPITemplatesApplyCommand(a *App) *cobra.Command {
	var yes bool
	var items string
	command := &cobra.Command{
		Use:   "apply <template-id> --items <json>",
		Short: "批量应用 Token API 配置模板（POST /api/token-api/templates/{id}/apply）",
		Long:  "为每个授权码分别填写参数并应用模板。--items 为 JSON 数组：[{\"codeId\":\"...\",\"params\":{\"apiKey\":\"...\"}}]。",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			var parsed any
			if err := json.Unmarshal([]byte(strings.TrimSpace(items)), &parsed); err != nil {
				return newUsageError(fmt.Sprintf("--items 不是合法 JSON：%v", err))
			}
			if err := a.confirmDestructive("批量应用模板 "+args[0]+" 到授权码", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, tokenAPIPath("templates", args[0], "apply"), map[string]any{"items": parsed})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "已应用 %s 个授权码。\n", tokenAPIField(objectOf(value), "count"))
				return nil
			})
		},
	}
	command.Flags().StringVar(&items, "items", "", "JSON 数组：每项 {codeId, params}")
	_ = command.MarkFlagRequired("items")
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// codes
// ---------------------------------------------------------------------------

func newTokenAPICodesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "codes",
		Short: "Token API 授权码",
	}
	command.AddCommand(
		newTokenAPICodesListCommand(a),
		newTokenAPICodesGetCommand(a),
		newTokenAPICodesCreateCommand(a),
		newTokenAPICodesUpdateCommand(a),
		newTokenAPICodesRevokeCommand(a),
		newTokenAPICodesRestoreCommand(a),
		newTokenAPICodesRevealCommand(a),
		newTokenAPICodesDeleteCommand(a),
		newTokenAPICodesDetachTemplateCommand(a),
	)
	return command
}

func newTokenAPICodesListCommand(a *App) *cobra.Command {
	var all bool
	command := &cobra.Command{
		Use:   "list",
		Short: "列出 Token API 授权码（GET /api/token-api/codes）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := "/api/token-api/codes"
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
					rows = append(rows, []string{
						tokenAPIField(item, "id"),
						tokenAPIField(item, "name"),
						tokenAPIField(item, "codeMasked"),
						tokenAPIField(item, "status"),
						tokenAPIField(item, "deviceCount") + "/" + tokenAPIField(item, "maxDevices"),
						tokenAPIField(item, "onlineCount"),
					})
				}
				return output.Table(a.Out, []string{"ID", "NAME", "CODE", "STATUS", "SEATS", "ONLINE"}, rows)
			})
		},
	}
	command.Flags().BoolVar(&all, "all", false, "管理员：跨账号列出全部授权码")
	return command
}

func newTokenAPICodesGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "查看 Token API 授权码详情（GET /api/token-api/codes/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, tokenAPIPath("codes", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				code := tokenAPIInner(value, "code")
				return writeDetailTable(a.Out, tokenAPIRows(code,
					"id", "name", "codeMasked", "status", "maxDevices", "deviceCount", "onlineCount", "template", "params", "devices"))
			})
		},
	}
}

func newTokenAPICodesCreateCommand(a *App) *cobra.Command {
	var name string
	var maxDevices int
	command := &cobra.Command{
		Use:   "create",
		Short: "生成 Token API 授权码（POST /api/token-api/codes）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			payload := map[string]any{"name": name}
			if cmd.Flags().Changed("max-devices") {
				if maxDevices < 1 || maxDevices > 100 {
					return newUsageError("--max-devices 须为 1–100")
				}
				payload["maxDevices"] = maxDevices
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/token-api/codes", payload)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				code := tokenAPIInner(value, "code")
				rows := tokenAPIRows(code, "id", "name", "codeMasked", "status", "maxDevices")
				rows = append(rows, [2]string{"PLAINTEXT", tokenAPIField(objectOf(value), "plaintext")})
				return writeDetailTable(a.Out, rows)
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "授权码名称")
	command.Flags().IntVar(&maxDevices, "max-devices", 3, "最大设备席位（1–100）")
	_ = command.MarkFlagRequired("name")
	return command
}

func newTokenAPICodesUpdateCommand(a *App) *cobra.Command {
	var yes bool
	var name string
	var maxDevices int
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "修改 Token API 授权码（PATCH /api/token-api/codes/{id}）",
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
			if err := a.confirmDestructive("修改 Token API 授权码 "+args[0], yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, tokenAPIPath("codes", args[0]), payload)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				code := tokenAPIInner(value, "code")
				return writeDetailTable(a.Out, tokenAPIRows(code, "id", "name", "status", "maxDevices"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().IntVar(&maxDevices, "max-devices", 0, "新设备席位上限（1–100）")
	addYesFlag(command, &yes)
	return command
}

func tokenAPICodeActionCommand(a *App, use, short, method, suffix string, destructive bool) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if destructive {
				if err := a.confirmDestructive(short+" "+args[0], yes); err != nil {
					return err
				}
			}
			path := tokenAPIPath("codes", args[0])
			if suffix != "" {
				path += "/" + suffix
			}
			var body any
			if method == http.MethodPost {
				body = map[string]any{}
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, method, path, body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				payload := objectOf(value)
				if code, ok := payload["code"].(map[string]any); ok {
					return writeDetailTable(a.Out, tokenAPIRows(code, "id", "name", "status", "maxDevices", "revokedAt"))
				}
				if plaintext, ok := payload["plaintext"].(string); ok {
					return writeDetailTable(a.Out, [][2]string{{"PLAINTEXT", plaintext}})
				}
				return writeDetailTable(a.Out, tokenAPIRows(payload, "ok"))
			})
		},
	}
	if destructive {
		addYesFlag(command, &yes)
	}
	return command
}

func newTokenAPICodesRevokeCommand(a *App) *cobra.Command {
	return tokenAPICodeActionCommand(a, "revoke <id>", "注销 Token API 授权码（POST /api/token-api/codes/{id}/revoke）", http.MethodPost, "revoke", true)
}

func newTokenAPICodesRestoreCommand(a *App) *cobra.Command {
	return tokenAPICodeActionCommand(a, "restore <id>", "恢复 Token API 授权码（POST /api/token-api/codes/{id}/restore）", http.MethodPost, "restore", false)
}

func newTokenAPICodesRevealCommand(a *App) *cobra.Command {
	return tokenAPICodeActionCommand(a, "reveal <id>", "查看 Token API 授权码明文（POST /api/token-api/codes/{id}/reveal）", http.MethodPost, "reveal", false)
}

func newTokenAPICodesDeleteCommand(a *App) *cobra.Command {
	return tokenAPICodeActionCommand(a, "delete <id>", "删除 Token API 授权码（DELETE /api/token-api/codes/{id}）", http.MethodDelete, "", true)
}

func newTokenAPICodesDetachTemplateCommand(a *App) *cobra.Command {
	return tokenAPICodeActionCommand(a, "detach-template <id>", "解除授权码模板绑定（DELETE /api/token-api/codes/{id}/template）", http.MethodDelete, "template", true)
}

// ---------------------------------------------------------------------------
// devices
// ---------------------------------------------------------------------------

func newTokenAPIDevicesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "devices",
		Short: "Token API 设备席位",
	}
	command.AddCommand(newTokenAPIDevicesDeleteCommand(a))
	return command
}

func newTokenAPIDevicesDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <code-id> <device-id>",
		Short: "解绑 Token API 设备（DELETE /api/token-api/codes/{id}/devices/{deviceId}）",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("解绑设备 "+args[1]+"（授权码 "+args[0]+"）", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, tokenAPIPath("codes", args[0], "devices", args[1]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintln(a.Out, "已解绑设备。")
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// usage
// ---------------------------------------------------------------------------

func newTokenAPIUsageCommand(a *App) *cobra.Command {
	var apiKey, period string
	var limit, offset int
	command := &cobra.Command{
		Use:   "usage --api-key <key>",
		Short: "按 API-KEY 查询 Magpie 用量（POST /api/token-api/magpie/usage）",
		Long:  "返回结构与 Magpie /api/usage/requests 一致；服务端只返回该 API-KEY 的用量摘要。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			payload := map[string]any{"apiKey": apiKey, "period": period}
			if cmd.Flags().Changed("limit") {
				payload["limit"] = limit
			}
			if cmd.Flags().Changed("offset") {
				payload["offset"] = offset
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/token-api/magpie/usage", payload)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				payload := objectOf(value)
				return writeDetailTable(a.Out, tokenAPIRows(payload, "period", "total", "calls", "errors", "input", "output", "cache_read", "cost"))
			})
		},
	}
	command.Flags().StringVar(&apiKey, "api-key", "", "Magpie 网关 API Key")
	command.Flags().StringVar(&period, "period", "30d", "统计周期：24h/7d/30d/all")
	command.Flags().IntVar(&limit, "limit", 100, "每页条数（1–200）")
	command.Flags().IntVar(&offset, "offset", 0, "分页偏移")
	_ = command.MarkFlagRequired("api-key")
	return command
}

// ---------------------------------------------------------------------------
// me（Magpie 网关服务信息）
// ---------------------------------------------------------------------------

func newTokenAPIMeCommand(a *App) *cobra.Command {
	var apiKey string
	command := &cobra.Command{
		Use:   "me --api-key <key>",
		Short: "按 API-KEY 查询 Magpie 网关服务信息（POST /api/token-api/magpie/me）",
		Long:  "返回结构与官方 Magpie /v1/magpie/me 一致（name/readOnly/version/tiers/models/limits/usage/topModels）；服务端只返回该 API-KEY 的服务信息。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/token-api/magpie/me", map[string]any{"apiKey": apiKey})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				payload := objectOf(value)
				return writeDetailTable(a.Out, tokenAPIRows(payload,
					"name", "readOnly", "version", "tiers", "models", "limits", "usage", "topModels"))
			})
		},
	}
	command.Flags().StringVar(&apiKey, "api-key", "", "Magpie 网关 API Key")
	_ = command.MarkFlagRequired("api-key")
	return command
}
