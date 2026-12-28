package cmd

import (
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Chat application runtime config (admin). chat.fde2e.com reads the runtime
// model/prompt settings from Hive; its gateway address is derived from the
// bound Magpie service. Each logged-in visitor receives their own Magpie
// gateway key from /api/chat/key/ensure, never a shared admin key.

func newChatCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "chat",
		Short: "Chat 应用（chat.fde2e.com 运行时配置，管理员）",
	}
	config := &cobra.Command{
		Use:   "config",
		Short: "Chat 应用运行时配置（Magpie 服务 / 模型 / 提示词）",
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
		{"MAGPIESERVICEID", tokenAPIField(cfg, "magpieServiceId")},
		{"MAGPIESERVICENAME", tokenAPIField(cfg, "magpieServiceName")},
		{"BASEURL", tokenAPIField(cfg, "baseUrl")},
		{"SHOWMODELSELECTOR", tokenAPIField(cfg, "showModelSelector")},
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
		enabled           bool
		magpieServiceID   string
		showModelSelector bool
		model             string
		models            []string
		systemPrompt      string
		yes               bool
	)
	command := &cobra.Command{
		Use:   "set",
		Short: "保存 Chat 应用配置（PUT /api/apps/chat/config）",
		Long: `整体保存 Chat 应用运行时配置：先读取当前配置，再覆盖本次传入的字段。

网关地址由绑定的 Magpie 服务派生，不再接受自定义 baseUrl；用户登录后由 Hive 下发各自专属的 Magpie Key，这里不再保存或公开共享 API Key。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			if !flags.Changed("enabled") && !flags.Changed("magpie-service-id") && !flags.Changed("show-model-selector") &&
				!flags.Changed("model") && !flags.Changed("models") && !flags.Changed("system-prompt") {
				return newUsageError("至少提供一个要修改的字段（--enabled/--magpie-service-id/--show-model-selector/--model/--models/--system-prompt）")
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
				"enabled":         boolValue(current, "enabled"),
				"magpieServiceId": stringValue(current, "magpieServiceId"),
				"model":           stringValue(current, "model"),
			}
			if selector, ok := current["showModelSelector"].(bool); ok {
				body["showModelSelector"] = selector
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
			if flags.Changed("magpie-service-id") {
				body["magpieServiceId"] = strings.TrimSpace(magpieServiceID)
			}
			if flags.Changed("show-model-selector") {
				body["showModelSelector"] = showModelSelector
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
	flags.StringVar(&magpieServiceID, "magpie-service-id", "", "默认网关绑定的 Magpie 服务 id（必须存在且启用；用 `hive magpie services list` 查看）")
	flags.BoolVar(&showModelSelector, "show-model-selector", false, "聊天页是否显示模型选择器（true/false，默认保持当前值）")
	flags.StringVar(&model, "model", "", "默认模型")
	flags.StringSliceVar(&models, "models", nil, "可选模型列表（逗号分隔或重复指定；传空值清空）")
	flags.StringVar(&systemPrompt, "system-prompt", "", "附加系统提示词")
	addYesFlag(command, &yes)
	return command
}

func newChatConfigTestCommand(a *App) *cobra.Command {
	var magpieServiceID, apiKey string
	command := &cobra.Command{
		Use:   "test",
		Short: "测试 Chat 网关连通性（POST /api/apps/chat/test）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			body := map[string]any{}
			if strings.TrimSpace(magpieServiceID) != "" {
				body["magpieServiceId"] = strings.TrimSpace(magpieServiceID)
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
	command.Flags().StringVar(&magpieServiceID, "magpie-service-id", "", "待测试的 Magpie 服务 id（留空使用已保存配置/默认服务）")
	command.Flags().StringVar(&apiKey, "api-key", "", "待测试 API Key（必填；可用任意可用 Key 验证连通性）")
	return command
}

func boolValue(object map[string]any, key string) bool {
	value, ok := object[key].(bool)
	return ok && value
}
