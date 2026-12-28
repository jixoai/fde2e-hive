package cmd

import (
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Chat application runtime config (admin). chat.fde2e.com reads the runtime
// model/prompt settings from Hive; each logged-in visitor receives their own
// Magpie gateway key from /api/chat/key/ensure, never a shared admin key.

func newChatCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "chat",
		Short: "Chat 应用（chat.fde2e.com 运行时配置，管理员）",
	}
	config := &cobra.Command{
		Use:   "config",
		Short: "Chat 应用运行时配置（网关 / 模型 / 提示词）",
	}
	config.AddCommand(
		newChatConfigGetCommand(a),
		newChatConfigSetCommand(a),
		newChatConfigTestCommand(a),
	)
	command.AddCommand(config)
	return command
}

func chatConfigRows(cfg map[string]any) [][2]string {
	return [][2]string{
		{"ENABLED", tokenAPIField(cfg, "enabled")},
		{"BASEURL", tokenAPIField(cfg, "baseUrl")},
		{"MODEL", tokenAPIField(cfg, "model")},
		{"MODELS", tokenAPIField(cfg, "models")},
		{"SYSTEMPROMPT", tokenAPIField(cfg, "systemPrompt")},
		{"UPDATEDAT", tokenAPIField(cfg, "updatedAt")},
		{"UPDATEDBY", tokenAPIField(cfg, "updatedBy")},
	}
}

func newChatConfigGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get",
		Short: "读取 Chat 应用配置（GET /api/apps/chat/config）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/apps/chat/config", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, chatConfigRows(objectOf(value)))
			})
		},
	}
}

func newChatConfigSetCommand(a *App) *cobra.Command {
	var (
		enabled      bool
		baseURL      string
		model        string
		models       []string
		systemPrompt string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "set",
		Short: "保存 Chat 应用配置（PUT /api/apps/chat/config）",
		Long: `整体保存 Chat 应用运行时配置：先读取当前配置，再覆盖本次传入的字段。

用户登录后由 Hive 下发各自专属的 Magpie Key，这里不再保存或公开共享 API Key。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			if !flags.Changed("enabled") && !flags.Changed("base-url") && !flags.Changed("model") &&
				!flags.Changed("models") && !flags.Changed("system-prompt") {
				return newUsageError("至少提供一个要修改的字段（--enabled/--base-url/--model/--models/--system-prompt）")
			}
			if err := a.confirmDestructive("保存 Chat 应用配置", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			currentValue, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/apps/chat/config", nil)
			if err != nil {
				return err
			}
			current := objectOf(currentValue)
			body := map[string]any{
				"enabled": boolValue(current, "enabled"),
				"baseUrl": stringValue(current, "baseUrl"),
				"model":   stringValue(current, "model"),
			}
			if currentModels, ok := current["models"].([]any); ok {
				body["models"] = currentModels
			}
			if prompt, ok := current["systemPrompt"].(string); ok && prompt != "" {
				body["systemPrompt"] = prompt
			}
			if flags.Changed("enabled") {
				body["enabled"] = enabled
			}
			if flags.Changed("base-url") {
				body["baseUrl"] = strings.TrimSpace(baseURL)
			}
			if flags.Changed("model") {
				body["model"] = strings.TrimSpace(model)
			}
			if flags.Changed("models") {
				list := make([]string, 0, len(models))
				seen := map[string]bool{}
				for _, raw := range models {
					for _, part := range strings.Split(raw, ",") {
						item := strings.TrimSpace(part)
						if item != "" && !seen[item] {
							seen[item] = true
							list = append(list, item)
						}
					}
				}
				body["models"] = list
			}
			if flags.Changed("system-prompt") {
				body["systemPrompt"] = systemPrompt
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, "/api/apps/chat/config", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, chatConfigRows(objectOf(value)))
			})
		},
	}
	flags := command.Flags()
	flags.BoolVar(&enabled, "enabled", false, "是否启用（true/false，默认保持当前值）")
	flags.StringVar(&baseURL, "base-url", "", "默认网关地址（https；仅 localhost/127.0.0.1 允许 http）")
	flags.StringVar(&model, "model", "", "默认模型")
	flags.StringSliceVar(&models, "models", nil, "可选模型列表（逗号分隔或重复指定；传空值清空）")
	flags.StringVar(&systemPrompt, "system-prompt", "", "附加系统提示词")
	addYesFlag(command, &yes)
	return command
}

func newChatConfigTestCommand(a *App) *cobra.Command {
	var baseURL, apiKey string
	command := &cobra.Command{
		Use:   "test",
		Short: "测试 Chat 网关连通性（POST /api/apps/chat/test）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			body := map[string]any{}
			if strings.TrimSpace(baseURL) != "" {
				body["baseUrl"] = strings.TrimSpace(baseURL)
			}
			if strings.TrimSpace(apiKey) != "" {
				body["apiKey"] = strings.TrimSpace(apiKey)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/apps/chat/test", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				object := objectOf(value)
				models, _ := object["models"].([]any)
				rows := make([][]string, 0, len(models))
				for _, raw := range models {
					item := objectOf(raw)
					rows = append(rows, []string{tokenAPIField(item, "id"), tokenAPIField(item, "displayName")})
				}
				a.info("连接成功：%s 个模型（%s ms）", tokenAPIField(object, "count"), tokenAPIField(object, "latencyMs"))
				return output.Table(a.Out, []string{"ID", "DISPLAY-NAME"}, rows)
			})
		},
	}
	command.Flags().StringVar(&baseURL, "base-url", "", "待测试网关地址（留空使用已保存配置）")
	command.Flags().StringVar(&apiKey, "api-key", "", "待测试 API Key（必填；可用任意可用 Key 验证连通性）")
	return command
}

func boolValue(object map[string]any, key string) bool {
	value, ok := object[key].(bool)
	return ok && value
}
