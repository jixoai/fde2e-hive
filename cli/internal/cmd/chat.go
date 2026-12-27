package cmd

import (
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Chat application runtime config (admin). The chat.fde2e.com frontend reads
// the anonymous GET /api/chat/public-config endpoint; the CLI manages the
// stored config through the three admin operations. API keys are never printed
// back: GET/PUT only return apiKeyConfigured/apiKeyMask.

func newChatCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "chat",
		Short: "Chat 应用（chat.fde2e.com 运行时配置，管理员）",
	}
	config := &cobra.Command{
		Use:   "config",
		Short: "Chat 应用运行时配置（网关 / API Key / 模型 / 提示词）",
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
		{"APIKEYCONFIGURED", tokenAPIField(cfg, "apiKeyConfigured")},
		{"APIKEYMASK", tokenAPIField(cfg, "apiKeyMask")},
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
		apiKey       string
		apiKeyFile   string
		clearAPIKey  bool
		model        string
		models       []string
		systemPrompt string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "set",
		Short: "保存 Chat 应用配置（PUT /api/apps/chat/config）",
		Long: `整体保存 Chat 应用运行时配置：先读取当前配置，再覆盖本次传入的字段。

API Key 留空表示保持现有 Key 不变；--clear-api-key 清除已保存的 Key；
启用公开配置时必须存在可用 Key。保存后 chat.fde2e.com 刷新即可生效。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			if !flags.Changed("enabled") && !flags.Changed("base-url") && !flags.Changed("api-key") &&
				!flags.Changed("api-key-file") && !flags.Changed("clear-api-key") && !flags.Changed("model") &&
				!flags.Changed("models") && !flags.Changed("system-prompt") {
				return newUsageError("至少提供一个要修改的字段（--enabled/--base-url/--api-key/--clear-api-key/--model/--models/--system-prompt）")
			}
			if flags.Changed("api-key") && flags.Changed("api-key-file") {
				return newUsageError("--api-key 与 --api-key-file 只能二选一")
			}
			if flags.Changed("api-key") && flags.Changed("clear-api-key") {
				return newUsageError("--api-key 与 --clear-api-key 不能同时提供")
			}
			keyValue := strings.TrimSpace(apiKey)
			if flags.Changed("api-key-file") {
				raw, err := os.ReadFile(strings.TrimSpace(apiKeyFile))
				if err != nil {
					return newUsageError("读取 --api-key-file 失败：" + err.Error())
				}
				keyValue = strings.TrimSpace(string(raw))
				if keyValue == "" {
					return newUsageError("--api-key-file 内容为空")
				}
			}

			plan := "保存 Chat 应用配置"
			if keyValue != "" {
				plan += "（替换 API Key，不回显）"
			} else if clearAPIKey {
				plan += "（清除已保存的 API Key）"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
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
			if models, ok := current["models"].([]any); ok {
				body["models"] = models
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
			if keyValue != "" {
				body["apiKey"] = keyValue
			}
			if clearAPIKey {
				body["clearApiKey"] = true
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
	flags.BoolVar(&enabled, "enabled", false, "是否启用公开配置（true/false，默认保持当前值）")
	flags.StringVar(&baseURL, "base-url", "", "网关地址（https；仅 localhost/127.0.0.1 允许 http）")
	flags.StringVar(&apiKey, "api-key", "", "新 API Key（留空保持现有 Key；不落盘不回显）")
	flags.StringVar(&apiKeyFile, "api-key-file", "", "从文件读取新 API Key（避免进入 shell 历史）")
	flags.BoolVar(&clearAPIKey, "clear-api-key", false, "清除已保存的 API Key")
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
	command.Flags().StringVar(&apiKey, "api-key", "", "待测试 API Key（留空使用已保存 Key）")
	return command
}

func boolValue(object map[string]any, key string) bool {
	value, ok := object[key].(bool)
	return ok && value
}
