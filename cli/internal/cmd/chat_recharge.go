package cmd

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Chat points recharge config (admin): which PAY app receives the money and
// which points packs the chat site offers. Chat recharge orders themselves are
// a chat-site (browser session) surface and are not exposed to the CLI.

func chatRechargeRows(cfg map[string]any) [][2]string {
	return [][2]string{
		{"ENABLED", tokenAPIField(cfg, "enabled")},
		{"PAYAPPID", tokenAPIField(cfg, "payAppId")},
		{"PACKS", chatRechargePacksSummary(cfg["packs"])},
		{"UPDATEDBY", tokenAPIField(cfg, "updatedBy")},
	}
}

func chatRechargePacksSummary(value any) string {
	items, _ := value.([]any)
	parts := make([]string, 0, len(items))
	for _, raw := range items {
		item := objectOf(raw)
		id := stringValue(item, "id")
		if id == "" {
			continue
		}
		title := stringValue(item, "title")
		credits := int64(numValue(item, "creditsCents"))
		price := int64(numValue(item, "priceCents"))
		part := id + "(" + title + ":" + strconv.FormatInt(credits, 10) + "积分/" + strconv.FormatInt(price, 10) + "分)"
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func numValue(item map[string]any, key string) float64 {
	if value, ok := item[key].(float64); ok {
		return value
	}
	return 0
}

func newChatRechargeCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "recharge",
		Short: "Chat 积分充值配置（收款交易应用 + 积分包，管理员）",
	}
	command.AddCommand(newChatRechargeGetCommand(a), newChatRechargeSetCommand(a))
	return command
}

func newChatRechargeGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get",
		Short: "读取 Chat 积分充值配置（GET /api/apps/chat/recharge-config）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/apps/chat/recharge-config", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, chatRechargeRows(objectOf(value)))
			})
		},
	}
}

func newChatRechargeSetCommand(a *App) *cobra.Command {
	var (
		enabled  bool
		payAppID string
		packsRaw string
		yes      bool
	)
	command := &cobra.Command{
		Use:   "set",
		Short: "保存 Chat 积分充值配置（PUT /api/apps/chat/recharge-config）",
		Long: `整体保存 Chat 积分充值配置：先读取当前配置，再覆盖本次传入的字段。

--packs-json 为积分包 JSON 数组（元素 {id,title,creditsCents,priceCents}），
字面量、文件路径或 - 从 stdin 读取；启用时至少 1 个积分包，且收款交易应用
必须为 active、已配置通知回调域（与 Hive 同主机）与回跳域、已绑定启用渠道。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			if !flags.Changed("enabled") && !flags.Changed("pay-app-id") && !flags.Changed("packs-json") {
				return newUsageError("至少提供一个要修改的字段（--enabled/--pay-app-id/--packs-json）")
			}
			var packsValue []any
			if flags.Changed("packs-json") {
				raw, readErr := readJSONFlagInput(a, packsRaw)
				if readErr != nil {
					return readErr
				}
				if !strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
					return newUsageError("--packs-json 必须是 JSON 数组")
				}
				if err := json.Unmarshal(raw, &packsValue); err != nil {
					return newUsageError("无法解析 --packs-json：" + err.Error())
				}
			}
			if err := a.confirmDestructive("保存 Chat 积分充值配置", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			currentValue, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/apps/chat/recharge-config", nil)
			if err != nil {
				return err
			}
			current := objectOf(currentValue)
			body := map[string]any{
				"enabled":  boolValue(current, "enabled"),
				"payAppId": stringValue(current, "payAppId"),
			}
			if packs, ok := current["packs"].([]any); ok {
				body["packs"] = packs
			}
			if flags.Changed("enabled") {
				body["enabled"] = enabled
			}
			if flags.Changed("pay-app-id") {
				body["payAppId"] = strings.TrimSpace(payAppID)
			}
			if flags.Changed("packs-json") {
				body["packs"] = packsValue
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, "/api/apps/chat/recharge-config", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, chatRechargeRows(objectOf(value)))
			})
		},
	}
	flags := command.Flags()
	flags.BoolVar(&enabled, "enabled", false, "是否启用积分充值（true/false，默认保持当前值）")
	flags.StringVar(&payAppID, "pay-app-id", "", "收款交易应用行 id（/pay/apps 详情 URL 中的 id；用 `hive pay apps list` 查看）")
	flags.StringVar(&packsRaw, "packs-json", "", "积分包 JSON 数组（{id,title,creditsCents,priceCents}；字面量、文件路径或 - 从 stdin 读取）")
	addYesFlag(command, &yes)
	return command
}
