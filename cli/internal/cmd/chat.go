package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Chat application runtime config (admin). chat.fde2e.com reads the runtime
// model/prompt settings from Hive; its gateway address is derived from the
// bound Magpie service. Each logged-in visitor receives their own Magpie
// gateway key from /api/chat/key/ensure, never a shared admin key.
//
// Models are model config objects {id, displayName, thinkingEffort,
// maxContextTokens, temperature, thinkingBudgetTokens}; groups vip/svip carry
// overrides {mode, model, models} resolved along the chain normal <- vip <- svip.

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
	command.AddCommand(newChatRechargeCommand(a))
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
		{"MODELS", chatModelsSummary(cfg["models"])},
		{"GROUPS", chatGroupsSummary(cfg["groupOverrides"])},
		{"SYSTEMPROMPT", tokenAPIField(cfg, "systemPrompt")},
		{"UPDATEDAT", tokenAPIField(cfg, "updatedAt")},
		{"UPDATEDBY", tokenAPIField(cfg, "updatedBy")},
	}
}

// chatModelsSummary renders models as a compact "id(displayName)" list (plain
// id when the display name equals the id).
func chatModelsSummary(value any) string {
	items, _ := value.([]any)
	parts := make([]string, 0, len(items))
	for _, raw := range items {
		item := objectOf(raw)
		id := stringValue(item, "id")
		if id == "" {
			continue
		}
		if name := stringValue(item, "displayName"); name != "" && name != id {
			parts = append(parts, id+"("+name+")")
		} else {
			parts = append(parts, id)
		}
	}
	return strings.Join(parts, ", ")
}

// chatGroupsSummary renders group overrides as "vip:append, svip:inherit".
func chatGroupsSummary(value any) string {
	overrides, _ := value.(map[string]any)
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		mode := stringValue(objectOf(overrides[key]), "mode")
		if mode == "" {
			mode = "inherit"
		}
		parts = append(parts, key+":"+mode)
	}
	return strings.Join(parts, ", ")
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
		enabled            bool
		magpieServiceID    string
		showModelSelector  bool
		model              string
		models             []string
		modelsJSON         string
		groupOverridesJSON string
		systemPrompt       string
		yes                bool
	)
	command := &cobra.Command{
		Use:   "set",
		Short: "保存 Chat 应用配置（PUT /api/apps/chat/config）",
		Long: `整体保存 Chat 应用运行时配置：先读取当前配置，再覆盖本次传入的字段。

网关地址由绑定的 Magpie 服务派生，不再接受自定义 baseUrl；用户登录后由 Hive 下发各自专属的 Magpie Key，这里不再保存或公开共享 API Key。

模型列表为对象数组（id/displayName/thinkingEffort/maxContextTokens/temperature/thinkingBudgetTokens）：
  --models                  仅调整 id 列表（保留当前同 id 已有的元数据，新 id 用默认元数据）
  --models-json             JSON 数组（字面量、文件路径或 - 读 stdin）完整编辑模型对象
  --group-overrides-json     JSON 对象（字面量、文件路径或 - 读 stdin）编辑 vip/svip 分组覆盖`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			if !flags.Changed("enabled") && !flags.Changed("magpie-service-id") && !flags.Changed("show-model-selector") &&
				!flags.Changed("model") && !flags.Changed("models") && !flags.Changed("models-json") &&
				!flags.Changed("group-overrides-json") && !flags.Changed("system-prompt") {
				return newUsageError("至少提供一个要修改的字段（--enabled/--magpie-service-id/--show-model-selector/--model/--models/--models-json/--group-overrides-json/--system-prompt）")
			}
			if flags.Changed("models") && flags.Changed("models-json") {
				return newUsageError("--models 与 --models-json 不能同时使用")
			}
			// Parse/read JSON flag inputs before any network call or
			// confirmation so usage errors never hit the API.
			var modelsJSONValue any
			if flags.Changed("models-json") {
				raw, readErr := readJSONFlagInput(a, modelsJSON)
				if readErr != nil {
					return readErr
				}
				if !strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
					return newUsageError("--models-json 必须是 JSON 数组")
				}
				if err := json.Unmarshal(raw, &modelsJSONValue); err != nil {
					return newUsageError("无法解析 --models-json：" + err.Error())
				}
			}
			var groupOverridesValue any
			if flags.Changed("group-overrides-json") {
				raw, readErr := readJSONFlagInput(a, groupOverridesJSON)
				if readErr != nil {
					return readErr
				}
				if !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
					return newUsageError("--group-overrides-json 必须是 JSON 对象")
				}
				if err := json.Unmarshal(raw, &groupOverridesValue); err != nil {
					return newUsageError("无法解析 --group-overrides-json：" + err.Error())
				}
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
			// Preserve existing model objects (with their metadata) and group
			// overrides verbatim unless explicitly replaced below.
			if currentModels, ok := current["models"].([]any); ok {
				body["models"] = currentModels
			}
			if currentOverrides, ok := current["groupOverrides"].(map[string]any); ok {
				body["groupOverrides"] = currentOverrides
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
				body["models"] = chatModelsFromIDs(list, current["models"])
			}
			if flags.Changed("models-json") {
				body["models"] = modelsJSONValue
			}
			if flags.Changed("group-overrides-json") {
				body["groupOverrides"] = groupOverridesValue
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
	flags.StringVar(&model, "model", "", "默认模型（normal 组）")
	flags.StringSliceVar(&models, "models", nil, "可选模型 id 列表（逗号分隔或重复指定；保留当前同 id 已有元数据；传空值清空）")
	flags.StringVar(&modelsJSON, "models-json", "", "完整的模型配置 JSON 数组（字面量、文件路径或 - 从 stdin 读取）")
	flags.StringVar(&groupOverridesJSON, "group-overrides-json", "", "分组覆盖 JSON 对象（vip/svip：{mode,model,models}；字面量、文件路径或 - 从 stdin 读取）")
	flags.StringVar(&systemPrompt, "system-prompt", "", "附加系统提示词")
	addYesFlag(command, &yes)
	return command
}

// chatModelsFromIDs converts an id list into model config objects, preserving
// the metadata of existing entries with the same id and using default metadata
// for new ids.
func chatModelsFromIDs(ids []string, current any) []any {
	existing := map[string]map[string]any{}
	if items, ok := current.([]any); ok {
		for _, raw := range items {
			item := objectOf(raw)
			if id := stringValue(item, "id"); id != "" {
				existing[id] = item
			}
		}
	}
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		if item, ok := existing[id]; ok {
			out = append(out, item)
			continue
		}
		out = append(out, map[string]any{
			"id":                   id,
			"displayName":          id,
			"thinkingEffort":       nil,
			"maxContextTokens":     nil,
			"temperature":          nil,
			"thinkingBudgetTokens": nil,
		})
	}
	return out
}

// readJSONFlagInput reads a JSON flag value: "-" reads stdin, an existing
// file path reads that file, anything else is treated as an inline literal.
func readJSONFlagInput(a *App, raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "-" {
		data, err := io.ReadAll(a.In)
		if err != nil {
			return nil, newCLIError("读取 stdin 失败：" + err.Error())
		}
		return data, nil
	}
	if info, err := os.Stat(trimmed); err == nil && !info.IsDir() {
		data, readErr := os.ReadFile(trimmed)
		if readErr != nil {
			return nil, newCLIError("读取文件失败：" + readErr.Error())
		}
		return data, nil
	}
	return []byte(trimmed), nil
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
