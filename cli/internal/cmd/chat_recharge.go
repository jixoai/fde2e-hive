package cmd

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/spf13/cobra"
)

// Chat points recharge config (admin): whether recharge is enabled and which
// PAY app receives the money. The products themselves (name/category/price/
// credits) live in the PAY product shelf (/pay/products, `hive pay products`).
// Chat recharge orders are a chat-site (browser session) surface and are not
// exposed to the CLI.

func chatRechargeRows(cfg map[string]any) [][2]string {
	return [][2]string{
		{"ENABLED", tokenAPIField(cfg, "enabled")},
		{"PAYAPPID", tokenAPIField(cfg, "payAppId")},
		{"UPDATEDBY", tokenAPIField(cfg, "updatedBy")},
	}
}

func newChatRechargeCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "recharge",
		Short: "Chat 积分充值配置（收款交易应用，管理员；商品在 hive pay products）",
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
		yes      bool
	)
	command := &cobra.Command{
		Use:   "set",
		Short: "保存 Chat 积分充值配置（PUT /api/apps/chat/recharge-config）",
		Long: `整体保存 Chat 积分充值配置：先读取当前配置，再覆盖本次传入的字段。

启用时收款交易应用必须为 active、已配置通知回调域（与 Hive 同主机）与回跳域、
已绑定启用渠道。画站点展示的充值商品来自商品货架（category=chat-points），
用 ` + "`hive pay products list|create|update`" + ` 维护。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			if !flags.Changed("enabled") && !flags.Changed("pay-app-id") {
				return newUsageError("至少提供一个要修改的字段（--enabled/--pay-app-id）")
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
			if flags.Changed("enabled") {
				body["enabled"] = enabled
			}
			if flags.Changed("pay-app-id") {
				body["payAppId"] = strings.TrimSpace(payAppID)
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
	addYesFlag(command, &yes)
	return command
}

var _ = json.Valid
