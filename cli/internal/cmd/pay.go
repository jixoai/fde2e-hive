package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Hive PAY（交易）控制面：应用/渠道/绑定与分配/订单/对账/通知/系统/审计。
// 与 operations_generated.go 的 hive pay ... 命令路径一一对应；能力与归属
// 由服务端判定（admin 直通；pay:* 或 pay.app:* 分配）。密钥明文查看只在浏览器
// 控制台（hive pay apps rotate-secret 轮换后可打印新值；之后可在控制台详情页按需查看）。

func newPayCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "pay",
		Short: "Hive 交易（应用/渠道/订单/对账/通知/系统）",
	}
	command.AddCommand(
		newPayAppsCommand(a),
		newPayProductsCommand(a),
		newPayChannelsCommand(a),
		newPayOrdersCommand(a),
		newPayStatsCommand(a),
		newPayEntriesCommand(a),
		newPayEventsCommand(a),
		newPayReconciliationCommand(a),
		newPayNotificationsCommand(a),
		newPaySystemCommand(a),
		newPayJobsCommand(a),
		newPayAuditCommand(a),
	)
	return command
}

func payPath(parts ...string) string {
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		escaped = append(escaped, url.PathEscape(part))
	}
	return "/api/pay/" + strings.Join(escaped, "/")
}

func payString(v any) string {
	switch typed := v.(type) {
	case string:
		return typed
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return fmt.Sprintf("%g", typed)
	case bool:
		if typed {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

// ---------------------------------------------------------------------------
// apps
// ---------------------------------------------------------------------------

func newPayAppsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "apps", Short: "交易应用（密钥/渠道绑定/分配）"}
	command.AddCommand(
		newPayAppsListCommand(a),
		newPayAppsCreateCommand(a),
		newPayAppsGetCommand(a),
		newPayAppsUpdateCommand(a),
		newPayAppsDeleteCommand(a),
		newPayAppsRotateSecretCommand(a),
		newPayAppsChannelsCommand(a),
		newPayAppsAssignmentsCommand(a),
	)
	return command
}

func payAppHeader() []string {
	return []string{"ID", "APPID", "NAME", "STATUS", "OWNER", "ROLE", "EPAYPID"}
}

func payAppRow(item map[string]any) []string {
	return []string{
		payString(item["id"]),
		payString(item["appid"]),
		payString(item["name"]),
		payString(item["status"]),
		payString(item["ownerAccountId"]),
		payString(item["myRole"]),
		payString(item["epayPid"]),
	}
}

func newPayAppsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出交易应用（GET /api/pay/apps）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/pay/apps", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					rows = append(rows, payAppRow(objectOf(raw)))
				}
				return output.Table(a.Out, payAppHeader(), rows)
			})
		},
	}
}

func newPayAppsCreateCommand(a *App) *cobra.Command {
	var name, notificationOrigin, returnOrigin string
	var yes bool
	command := &cobra.Command{
		Use:   "create",
		Short: "创建交易应用（POST /api/pay/apps；返回密钥明文）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return newUsageError("--name 必填")
			}
			plan := fmt.Sprintf("创建交易应用「%s」", strings.TrimSpace(name))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{"name": strings.TrimSpace(name)}
			if v := strings.TrimSpace(notificationOrigin); v != "" {
				body["notificationOrigin"] = v
			}
			if v := strings.TrimSpace(returnOrigin); v != "" {
				body["returnOrigin"] = v
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/pay/apps", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				response := objectOf(value)
				app := objectOf(response["app"])
				if err := output.Table(a.Out, payAppHeader(), [][]string{payAppRow(app)}); err != nil {
					return err
				}
				// Secret plaintext is printed to stderr so table/json stdout stays clean.
				a.warn("密钥明文（本次响应返回；之后可在控制台详情页按需查看）：\n  apiSecret: %s\n  webhookSecret: %s",
					payString(response["apiSecret"]), payString(response["webhookSecret"]))
				return nil
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "应用名称（1–80，必填）")
	command.Flags().StringVar(&notificationOrigin, "notification-origin", "", "通知回调域（https，如 https://notify.example.com）")
	command.Flags().StringVar(&returnOrigin, "return-origin", "", "回跳域（https，如 https://shop.example.com）")
	addYesFlag(command, &yes)
	return command
}

func newPayAppsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取交易应用详情（GET /api/pay/apps/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, payPath("apps", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				app, err := unwrapObject(value, "app", "读取交易应用")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(app,
					"id", "appid", "name", "status", "ownerAccountId", "myRole",
					"apiSecretPrefix", "apiSecretFingerprint", "webhookKeyFingerprint",
					"notificationOrigin", "returnOrigin", "epayPid", "revision", "createdAt", "updatedAt"))
			})
		},
	}
}

func newPayAppsUpdateCommand(a *App) *cobra.Command {
	var name, status, notificationOrigin, returnOrigin, epayPid string
	var clearEpayPid, yes bool
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新交易应用（PUT /api/pay/apps/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			flags := cmd.Flags()
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("status") {
				body["status"] = strings.TrimSpace(status)
			}
			if flags.Changed("notification-origin") {
				body["notificationOrigin"] = strings.TrimSpace(notificationOrigin)
			}
			if flags.Changed("return-origin") {
				body["returnOrigin"] = strings.TrimSpace(returnOrigin)
			}
			if flags.Changed("epay-pid") {
				body["epayPid"] = strings.TrimSpace(epayPid)
			}
			if clearEpayPid {
				body["epayPid"] = ""
			}
			if len(body) == 0 {
				return newUsageError("至少指定一个要修改的字段（--name/--status/--notification-origin/--return-origin/--epay-pid/--clear-epay-pid）")
			}
			plan := fmt.Sprintf("更新交易应用 %s：%v", args[0], body)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, payPath("apps", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				app, err := unwrapObject(value, "app", "更新交易应用")
				if err != nil {
					return err
				}
				return output.Table(a.Out, payAppHeader(), [][]string{payAppRow(app)})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&status, "status", "", "新状态：active|paused|disabled")
	command.Flags().StringVar(&notificationOrigin, "notification-origin", "", "新通知回调域（空串清除）")
	command.Flags().StringVar(&returnOrigin, "return-origin", "", "新回跳域（空串清除）")
	command.Flags().StringVar(&epayPid, "epay-pid", "", "易支付商户号（pid）")
	command.Flags().BoolVar(&clearEpayPid, "clear-epay-pid", false, "清除已绑定的易支付商户号")
	addYesFlag(command, &yes)
	return command
}

func newPayAppsDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "停用交易应用（DELETE /api/pay/apps/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("停用交易应用 "+args[0]+"（软停用，停止接单）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, payPath("apps", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error { return output.JSON(a.Out, value) })
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newPayAppsRotateSecretCommand(a *App) *cobra.Command {
	var yes bool
	var secretOut string
	command := &cobra.Command{
		Use:   "rotate-secret <id> <api|webhook>",
		Short: "轮换交易应用密钥（POST /api/pay/apps/{id}/secrets/{kind}/rotate；响应返回新明文）",
		Long: "轮换应用 API 密钥（旧值立即失效）或通知签名密钥（旧 key 宽限 24h）。" +
			"新明文在本次响应返回，之后可在控制台详情页按需查看；建议用 --secret-out <path> 落盘（0600）。",
		Args: exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := strings.ToLower(strings.TrimSpace(args[1]))
			if kind != "api" && kind != "webhook" {
				return newUsageError("kind 只能是 api 或 webhook")
			}
			if err := a.confirmDestructive(fmt.Sprintf("轮换交易应用 %s 的 %s 密钥（旧密钥将失效/宽限）", args[0], kind), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				payPath("apps", args[0], "secrets", kind, "rotate"), nil)
			if err != nil {
				return err
			}
			secret := payString(objectOf(value)["secret"])
			if out := strings.TrimSpace(secretOut); out != "" {
				if err := validateSecretPath(out); err != nil {
					return err
				}
				if err := writeSecretFile(out, secret+"\n"); err != nil {
					return err
				}
				a.info("新密钥已写入 %s（0600，内容不打印）。", out)
				return a.renderValue(auth.Resolved, map[string]any{"kind": kind, "secretOut": out}, "table", func() error {
					return writeDetailTable(a.Out, [][2]string{{"KIND", kind}, {"SECRET_OUT", out}})
				})
			}
			// Printing a fresh secret is explicit: warn on stderr, never in table/json stdout.
			a.warn("新密钥（之后可在控制台详情页按需查看）：%s", secret)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, tokenAPIRows(objectOf(value), "kind", "secret", "keyId", "expiresInSeconds"))
			})
		},
	}
	command.Flags().StringVar(&secretOut, "secret-out", "", "把新密钥写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newPayAppsChannelsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "channels", Short: "应用↔渠道绑定"}
	command.AddCommand(newPayAppsChannelsListCommand(a), newPayAppsChannelsSetCommand(a))
	return command
}

func newPayAppsChannelsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list <appId>",
		Short: "列出应用渠道绑定（GET /api/pay/apps/{id}/channels）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, payPath("apps", args[0], "channels"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{
						payString(m["appId"]), payString(m["channelId"]),
						payString(m["mode"]), payString(m["weight"]), payString(m["enabled"]),
					})
				}
				return output.Table(a.Out, []string{"APP", "CHANNEL", "MODE", "WEIGHT", "ENABLED"}, rows)
			})
		},
	}
}

func newPayAppsChannelsSetCommand(a *App) *cobra.Command {
	var bindings string
	var yes bool
	command := &cobra.Command{
		Use:   "set <appId>",
		Short: "替换应用渠道绑定（PUT /api/pay/apps/{id}/channels）",
		Long: "提交完整绑定数组（--bindings JSON 数组，例如 " +
			`'[{"channelId":"<uuid>","mode":"fixed","weight":1,"enabled":true}]'` + "）；未列出的绑定会被移除。",
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var list []map[string]any
			if strings.TrimSpace(bindings) != "" {
				if err := json.Unmarshal([]byte(bindings), &list); err != nil {
					return newUsageError("--bindings 必须是 JSON 数组：" + err.Error())
				}
			}
			body := map[string]any{"bindings": list}
			if err := a.confirmDestructive(fmt.Sprintf("替换应用 %s 的渠道绑定（%d 条）", args[0], len(list)), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, payPath("apps", args[0], "channels"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{payString(m["channelId"]), payString(m["mode"]), payString(m["weight"]), payString(m["enabled"])})
				}
				return output.Table(a.Out, []string{"CHANNEL", "MODE", "WEIGHT", "ENABLED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&bindings, "bindings", "[]", "完整绑定数组 JSON（缺省为空数组=全部移除）")
	addYesFlag(command, &yes)
	return command
}

func newPayAppsAssignmentsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "assignments", Short: "应用分配（账号角色）"}
	command.AddCommand(newPayAppsAssignmentsListCommand(a), newPayAppsAssignmentsSetCommand(a))
	return command
}

func newPayAppsAssignmentsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list <appId>",
		Short: "列出应用分配（GET /api/pay/apps/{id}/assignments）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, payPath("apps", args[0], "assignments"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{payString(m["appId"]), payString(m["accountId"]), payString(m["role"]), payString(m["createdAt"])})
				}
				return output.Table(a.Out, []string{"APP", "ACCOUNT", "ROLE", "CREATED"}, rows)
			})
		},
	}
}

func newPayAppsAssignmentsSetCommand(a *App) *cobra.Command {
	var assignments string
	var yes bool
	command := &cobra.Command{
		Use:   "set <appId>",
		Short: "替换应用分配（PUT /api/pay/apps/{id}/assignments）",
		Long: "提交完整分配数组（--assignments JSON，例如 " +
			`'[{"accountId":"<uuid>","role":"read"}]'` + "）；未列出的分配会被撤销。",
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var list []map[string]any
			if strings.TrimSpace(assignments) != "" {
				if err := json.Unmarshal([]byte(assignments), &list); err != nil {
					return newUsageError("--assignments 必须是 JSON 数组：" + err.Error())
				}
			}
			body := map[string]any{"assignments": list}
			if err := a.confirmDestructive(fmt.Sprintf("替换应用 %s 的账号分配（%d 条）", args[0], len(list)), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, payPath("apps", args[0], "assignments"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{payString(m["accountId"]), payString(m["role"])})
				}
				return output.Table(a.Out, []string{"ACCOUNT", "ROLE"}, rows)
			})
		},
	}
	command.Flags().StringVar(&assignments, "assignments", "[]", "完整分配数组 JSON（缺省为空数组=全部撤销）")
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// channels
// ---------------------------------------------------------------------------

func newPayChannelsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "channels", Short: "交易渠道（静态收款码）"}
	command.AddCommand(
		newPayChannelsListCommand(a),
		newPayChannelsCreateCommand(a),
		newPayChannelsGetCommand(a),
		newPayChannelsUpdateCommand(a),
		newPayChannelsDeleteCommand(a),
		newPayChannelsCheckCommand(a),
	)
	return command
}

func payChannelHeader() []string {
	return []string{"ID", "KIND", "LABEL", "STATUS", "OWNER", "SCAN_OK", "REVISION"}
}

func payChannelRow(item map[string]any) []string {
	return []string{
		payString(item["id"]), payString(item["kind"]), payString(item["label"]),
		payString(item["status"]), payString(item["ownerAccountId"]),
		payString(item["lastScanOk"]), payString(item["revision"]),
	}
}

func newPayChannelsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出交易渠道（GET /api/pay/channels）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/pay/channels", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					rows = append(rows, payChannelRow(objectOf(raw)))
				}
				return output.Table(a.Out, payChannelHeader(), rows)
			})
		},
	}
}

func newPayChannelsCreateCommand(a *App) *cobra.Command {
	var label, kind, configJSON string
	var yes bool
	command := &cobra.Command{
		Use:   "create",
		Short: "创建交易渠道（POST /api/pay/channels；首期仅 static_qr_alipay）",
		Long: "渠道配置从 --config 文件或内联 JSON 读取（敏感字段只写，密封存储）：" +
			`{"alipayAppId":"…","privateKeyPem":"…","alipayPublicKeyPem":"…","qrCodePayload":"https://qr.alipay.com/…","amountQrCodes":{"1003":"https://qr.alipay.com/…"}}`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(label) == "" || strings.TrimSpace(configJSON) == "" {
				return newUsageError("--label 与 --config 必填")
			}
			var config map[string]any
			if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
				return newUsageError("--config 必须是 JSON 对象：" + err.Error())
			}
			body := map[string]any{
				"kind":   orDefault(strings.TrimSpace(kind), "static_qr_alipay"),
				"label":  strings.TrimSpace(label),
				"config": config,
			}
			if err := a.confirmDestructive(fmt.Sprintf("创建交易渠道「%s」（%s）", strings.TrimSpace(label), orDefault(strings.TrimSpace(kind), "static_qr_alipay")), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/pay/channels", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				ch, err := unwrapObject(value, "channel", "创建交易渠道")
				if err != nil {
					return err
				}
				return output.Table(a.Out, payChannelHeader(), [][]string{payChannelRow(ch)})
			})
		},
	}
	command.Flags().StringVar(&kind, "kind", "static_qr_alipay", "渠道类型：static_qr_alipay（首期仅此）")
	command.Flags().StringVar(&label, "label", "", "渠道名称（1–80，必填）")
	command.Flags().StringVar(&configJSON, "config", "", "渠道配置 JSON（必填；含 alipayAppId/privateKeyPem/alipayPublicKeyPem/qrCodePayload；可选 amountQrCodes：金额分→收款码链接）")
	addYesFlag(command, &yes)
	return command
}

func newPayChannelsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取交易渠道详情（GET /api/pay/channels/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, payPath("channels", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				ch, err := unwrapObject(value, "channel", "读取交易渠道")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(ch,
					"id", "kind", "label", "status", "ownerAccountId", "configMeta",
					"scanIntervalSeconds", "cooldownMs", "payWindowSeconds", "revision",
					"lastScanAt", "lastScanOk", "lastScanError", "createdAt", "updatedAt"))
			})
		},
	}
}

func newPayChannelsUpdateCommand(a *App) *cobra.Command {
	var label, status, configJSON string
	var yes bool
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新交易渠道（PUT /api/pay/channels/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			flags := cmd.Flags()
			if flags.Changed("label") {
				body["label"] = strings.TrimSpace(label)
			}
			if flags.Changed("status") {
				body["status"] = strings.TrimSpace(status)
			}
			if flags.Changed("config") {
				var config map[string]any
				if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
					return newUsageError("--config 必须是 JSON 对象：" + err.Error())
				}
				body["config"] = config
			}
			if len(body) == 0 {
				return newUsageError("至少指定一个字段（--label/--status/--config）")
			}
			if err := a.confirmDestructive(fmt.Sprintf("更新交易渠道 %s", args[0]), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, payPath("channels", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				ch, err := unwrapObject(value, "channel", "更新交易渠道")
				if err != nil {
					return err
				}
				return output.Table(a.Out, payChannelHeader(), [][]string{payChannelRow(ch)})
			})
		},
	}
	command.Flags().StringVar(&label, "label", "", "新名称")
	command.Flags().StringVar(&status, "status", "", "新状态：active|paused|disabled")
	command.Flags().StringVar(&configJSON, "config", "", "新渠道配置 JSON（整体替换；省略 amountQrCodes 保持既有按金额码库，显式 \"amountQrCodes\":{} 清空）")
	addYesFlag(command, &yes)
	return command
}

func newPayChannelsDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "停用交易渠道（DELETE /api/pay/channels/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("停用交易渠道 "+args[0], yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, payPath("channels", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error { return output.JSON(a.Out, value) })
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newPayChannelsCheckCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "check <id>",
		Short: "测试交易渠道连通性（POST /api/pay/channels/{id}/check）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, payPath("channels", args[0], "check"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				result := objectOf(objectOf(value)["result"])
				return writeDetailTable(a.Out, tokenAPIRows(result,
					"ok", "errorKind", "error", "latencyMs", "sampleRows", "traceId"))
			})
		},
	}
}

// ---------------------------------------------------------------------------
// orders
// ---------------------------------------------------------------------------

func newPayOrdersCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "orders", Short: "交易订单"}
	command.AddCommand(
		newPayOrdersListCommand(a),
		newPayOrdersExportCommand(a),
		newPayOrdersGetCommand(a),
		newPayOrdersCloseCommand(a),
		newPayOrdersReconcileCommand(a),
		newPayOrdersReverseCommand(a),
	)
	return command
}

func payOrderHeader() []string {
	return []string{"ID", "MERCHANT_NO", "PAYMENT", "CHECKOUT", "BASIS", "REQUESTED", "PAYABLE", "RECEIVED", "CREATED"}
}

func payOrderRow(item map[string]any) []string {
	return []string{
		payString(item["id"]), payString(item["merchantOrderNo"]),
		payString(item["paymentStatus"]), payString(item["checkoutStatus"]), payString(item["basis"]),
		payString(item["requestedCents"]), payString(item["payableCents"]), payString(item["receivedCents"]),
		payString(item["createdAt"]),
	}
}

func newPayOrdersListCommand(a *App) *cobra.Command {
	var appID, channelID, status, checkoutStatus string
	var limit, offset int
	command := &cobra.Command{
		Use:   "list",
		Short: "列出交易订单（GET /api/pay/orders）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			params := url.Values{}
			if v := strings.TrimSpace(appID); v != "" {
				params.Set("appId", v)
			}
			if v := strings.TrimSpace(channelID); v != "" {
				params.Set("channelId", v)
			}
			if v := strings.TrimSpace(status); v != "" {
				params.Set("status", v)
			}
			if v := strings.TrimSpace(checkoutStatus); v != "" {
				params.Set("checkoutStatus", v)
			}
			if limit > 0 {
				params.Set("limit", strconv.Itoa(limit))
			}
			if offset > 0 {
				params.Set("offset", strconv.Itoa(offset))
			}
			path := "/api/pay/orders"
			if encoded := params.Encode(); encoded != "" {
				path += "?" + encoded
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					rows = append(rows, payOrderRow(objectOf(raw)))
				}
				return output.Table(a.Out, payOrderHeader(), rows)
			})
		},
	}
	command.Flags().StringVar(&appID, "app-id", "", "应用 id 过滤")
	command.Flags().StringVar(&channelID, "channel-id", "", "渠道 id 过滤")
	command.Flags().StringVar(&status, "status", "", "支付状态：UNPAID|CONFIRMED|DISPUTED")
	command.Flags().StringVar(&checkoutStatus, "checkout-status", "", "结算状态：OPEN|EXPIRED|CLOSED")
	command.Flags().IntVar(&limit, "limit", 50, "每页条数（≤200）")
	command.Flags().IntVar(&offset, "offset", 0, "偏移量")
	return command
}

func newPayOrdersExportCommand(a *App) *cobra.Command {
	var appID, channelID, status, checkoutStatus, out string
	command := &cobra.Command{
		Use:   "export --out <path>",
		Short: "导出交易订单 CSV（GET /api/pay/orders/export）",
		Long:  "--out 必填：流式写盘（0600），完成后打印字节数与 sha256。CSV 含来源与金额三栏。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			destination := strings.TrimSpace(out)
			if destination == "" {
				return newUsageError("需要 --out <path>：CLI 不会把导出文件打印到终端")
			}
			if err := validateSecretPath(destination); err != nil {
				return err
			}
			params := url.Values{}
			if v := strings.TrimSpace(appID); v != "" {
				params.Set("appId", v)
			}
			if v := strings.TrimSpace(channelID); v != "" {
				params.Set("channelId", v)
			}
			if v := strings.TrimSpace(status); v != "" {
				params.Set("status", v)
			}
			if v := strings.TrimSpace(checkoutStatus); v != "" {
				params.Set("checkoutStatus", v)
			}
			path := "/api/pay/orders/export"
			if encoded := params.Encode(); encoded != "" {
				path += "?" + encoded
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			size, sum, err := a.streamDownloadToFile(cmd, auth, path, destination, downloadTarget{
				Capability: "交易订单读取权限（pay:read 或应用分配）",
				NotFound:   "检查过滤条件与应用 id",
				Label:      "交易订单导出",
			})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, map[string]any{"path": destination, "size": size, "sha256": sum}, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"PATH", destination}, {"BYTES", strconv.FormatInt(size, 10)}, {"SHA256", sum},
				})
			})
		},
	}
	command.Flags().StringVar(&appID, "app-id", "", "应用 id 过滤")
	command.Flags().StringVar(&channelID, "channel-id", "", "渠道 id 过滤")
	command.Flags().StringVar(&status, "status", "", "支付状态过滤")
	command.Flags().StringVar(&checkoutStatus, "checkout-status", "", "结算状态过滤")
	command.Flags().StringVar(&out, "out", "", "导出目标路径（必填；0600）")
	return command
}

func newPayOrdersGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取交易订单详情（GET /api/pay/orders/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, payPath("orders", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				order, err := unwrapObject(value, "order", "读取交易订单")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(order,
					"id", "appId", "channelId", "channelKind", "merchantOrderNo", "idempotencyKey",
					"requestedCents", "payableCents", "receivedCents", "paymentStatus", "checkoutStatus",
					"basis", "version", "productName", "note", "createdAt", "expiresAt", "paidAt", "confirmedAt", "closedAt"))
			})
		},
	}
}

func newPayOrdersCloseCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "close <id>",
		Short: "关闭交易订单（POST /api/pay/orders/{id}/close）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("关闭交易订单 "+args[0], yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, payPath("orders", args[0], "close"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				order, err := unwrapObject(value, "order", "关闭交易订单")
				if err != nil {
					return err
				}
				return output.Table(a.Out, payOrderHeader(), [][]string{payOrderRow(order)})
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newPayOrdersReconcileCommand(a *App) *cobra.Command {
	var entryID, operationID string
	var expectedVersion int
	var receivedCents int64
	var hasReceived bool
	var yes bool
	command := &cobra.Command{
		Use:   "reconcile <id>",
		Short: "人工认款（POST /api/pay/orders/{id}/reconcile；需 pay:reconcile）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(entryID) == "" || strings.TrimSpace(operationID) == "" {
				return newUsageError("--entry-id 与 --operation-id 必填")
			}
			body := map[string]any{
				"entryId":         strings.TrimSpace(entryID),
				"operationId":     strings.TrimSpace(operationID),
				"expectedVersion": expectedVersion,
			}
			if hasReceived {
				body["receivedCents"] = receivedCents
			}
			if err := a.confirmDestructive(fmt.Sprintf("对订单 %s 人工认款（流水 %s）", args[0], entryID), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, payPath("orders", args[0], "reconcile"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				result := objectOf(objectOf(value)["result"])
				return writeDetailTable(a.Out, tokenAPIRows(result, "eventId", "replayed"))
			})
		},
	}
	command.Flags().StringVar(&entryID, "entry-id", "", "确认关联的渠道流水 id（必填）")
	command.Flags().StringVar(&operationID, "operation-id", "", "幂等操作号（必填，≤128）")
	command.Flags().IntVar(&expectedVersion, "expected-version", 0, "期望订单版本（乐观锁）")
	command.Flags().Int64Var(&receivedCents, "received-cents", 0, "实收金额（分；缺省取流水金额）")
	command.Flags().BoolVar(&hasReceived, "received-cents-set", false, "是否显式使用 --received-cents")
	addYesFlag(command, &yes)
	return command
}

func newPayOrdersReverseCommand(a *App) *cobra.Command {
	var reason, operationID string
	var yes bool
	command := &cobra.Command{
		Use:   "reverse <id>",
		Short: "撤销收款确认（POST /api/pay/orders/{id}/reverse；需 pay:reconcile）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(reason) == "" {
				return newUsageError("--reason 必填")
			}
			body := map[string]any{"reason": strings.TrimSpace(reason)}
			if v := strings.TrimSpace(operationID); v != "" {
				body["operationId"] = v
			}
			if err := a.confirmDestructive(fmt.Sprintf("撤销订单 %s 的收款确认（原因：%s）", args[0], reason), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, payPath("orders", args[0], "reverse"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				result := objectOf(objectOf(value)["result"])
				return writeDetailTable(a.Out, tokenAPIRows(result, "eventId", "replayed"))
			})
		},
	}
	command.Flags().StringVar(&reason, "reason", "", "撤销原因（必填）")
	command.Flags().StringVar(&operationID, "operation-id", "", "幂等操作号")
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// entries / events / reconciliation
// ---------------------------------------------------------------------------

func newPayEntriesCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "entries", Short: "渠道流水"}
	command.AddCommand(newPayEntriesListCommand(a))
	return command
}

func newPayEntriesListCommand(a *App) *cobra.Command {
	var channelID, state string
	var limit int
	command := &cobra.Command{
		Use:   "list",
		Short: "列出渠道流水（GET /api/pay/entries）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			params := url.Values{}
			if v := strings.TrimSpace(channelID); v != "" {
				params.Set("channelId", v)
			}
			if v := strings.TrimSpace(state); v != "" {
				params.Set("state", v)
			}
			if limit > 0 {
				params.Set("limit", strconv.Itoa(limit))
			}
			path := "/api/pay/entries"
			if encoded := params.Encode(); encoded != "" {
				path += "?" + encoded
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{
						payString(m["id"]), payString(m["channelId"]), payString(m["externalTxnId"]),
						payString(m["amountCents"]), payString(m["state"]), payString(m["occurredAt"]),
					})
				}
				return output.Table(a.Out, []string{"ID", "CHANNEL", "TXN", "CENTS", "STATE", "OCCURRED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&channelID, "channel-id", "", "渠道 id 过滤")
	command.Flags().StringVar(&state, "state", "", "状态过滤：unassigned|candidate|allocated|conflict|ignored")
	command.Flags().IntVar(&limit, "limit", 100, "每页条数（≤500）")
	return command
}

func newPayEventsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "events", Short: "交易事件"}
	command.AddCommand(newPayEventsListCommand(a))
	return command
}

func newPayEventsListCommand(a *App) *cobra.Command {
	var appID, orderID string
	var limit int
	command := &cobra.Command{
		Use:   "list",
		Short: "列出交易事件（GET /api/pay/events）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			params := url.Values{}
			if v := strings.TrimSpace(appID); v != "" {
				params.Set("appId", v)
			}
			if v := strings.TrimSpace(orderID); v != "" {
				params.Set("orderId", v)
			}
			if limit > 0 {
				params.Set("limit", strconv.Itoa(limit))
			}
			path := "/api/pay/events"
			if encoded := params.Encode(); encoded != "" {
				path += "?" + encoded
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{
						payString(m["id"]), payString(m["appId"]), payString(m["orderId"]),
						payString(m["eventType"]), payString(m["orderVersion"]),
						payString(m["revoked"]), payString(m["occurredAt"]),
					})
				}
				return output.Table(a.Out, []string{"ID", "APP", "ORDER", "TYPE", "VERSION", "REVOKED", "OCCURRED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&appID, "app-id", "", "应用 id 过滤")
	command.Flags().StringVar(&orderID, "order-id", "", "订单 id 过滤")
	command.Flags().IntVar(&limit, "limit", 50, "每页条数（≤200）")
	return command
}

func newPayReconciliationCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "reconciliation", Short: "人工对账队列"}
	command.AddCommand(
		payReconciliationListCommand(a, "candidates", "待人工认款候选/冲突流水（GET /api/pay/reconciliation/candidates）"),
		payReconciliationListCommand(a, "exceptions", "对账异常流水（GET /api/pay/reconciliation/exceptions）"),
	)
	return command
}

func payReconciliationListCommand(a *App, use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, payPath("reconciliation", use), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{
						payString(m["id"]), payString(m["channelId"]), payString(m["externalTxnId"]),
						payString(m["amountCents"]), payString(m["state"]), payString(m["occurredAt"]),
					})
				}
				return output.Table(a.Out, []string{"ENTRY", "CHANNEL", "TXN", "CENTS", "STATE", "OCCURRED"}, rows)
			})
		},
	}
}

// ---------------------------------------------------------------------------
// notifications
// ---------------------------------------------------------------------------

func newPayNotificationsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "notifications", Short: "通知投递"}
	command.AddCommand(
		newPayNotificationsListCommand(a),
		newPayNotificationsRetryCommand(a),
		newPayNotificationsResendCommand(a),
	)
	return command
}

func newPayNotificationsListCommand(a *App) *cobra.Command {
	var appID, eventID, status string
	var limit int
	command := &cobra.Command{
		Use:   "list",
		Short: "列出通知投递（GET /api/pay/notifications）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			params := url.Values{}
			if v := strings.TrimSpace(appID); v != "" {
				params.Set("appId", v)
			}
			if v := strings.TrimSpace(eventID); v != "" {
				params.Set("eventId", v)
			}
			if v := strings.TrimSpace(status); v != "" {
				params.Set("status", v)
			}
			if limit > 0 {
				params.Set("limit", strconv.Itoa(limit))
			}
			path := "/api/pay/notifications"
			if encoded := params.Encode(); encoded != "" {
				path += "?" + encoded
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{
						payString(m["id"]), payString(m["eventId"]), payString(m["appId"]),
						payString(m["status"]), payString(m["attempt"]), payString(m["deliveryNo"]),
						payString(m["lastStatus"]), payString(m["createdAt"]),
					})
				}
				return output.Table(a.Out, []string{"ID", "EVENT", "APP", "STATUS", "ATTEMPT", "NO", "HTTP", "CREATED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&appID, "app-id", "", "应用 id 过滤")
	command.Flags().StringVar(&eventID, "event-id", "", "事件 id 过滤")
	command.Flags().StringVar(&status, "status", "", "状态过滤：queued|leased|succeeded|dead")
	command.Flags().IntVar(&limit, "limit", 50, "每页条数（≤200）")
	return command
}

func newPayNotificationsRetryCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "retry <deliveryId>",
		Short: "重试通知投递（POST /api/pay/notifications/{id}/retry）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("重试通知投递 "+args[0], yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, payPath("notifications", args[0], "retry"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				d, err := unwrapObject(value, "delivery", "重试通知")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(d, "id", "eventId", "status", "attempt", "deliveryNo", "nextAttemptAt"))
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newPayNotificationsResendCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "resend <deliveryId>",
		Short: "补发通知（POST /api/pay/notifications/{id}/resend；每事件每小时 ≤3 次）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("补发通知投递 "+args[0]+"（创建新的投递记录）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, payPath("notifications", args[0], "resend"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				d, err := unwrapObject(value, "delivery", "补发通知")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(d, "id", "eventId", "status", "attempt", "deliveryNo", "createdAt"))
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// system / jobs / audit
// ---------------------------------------------------------------------------

func newPaySystemCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "system", Short: "交易系统状态"}
	command.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "读取交易系统状态（GET /api/pay/system/status）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/pay/system/status", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				body := objectOf(value)
				return writeDetailTable(a.Out, [][2]string{
					{"STATUS", payString(body["status"])},
					{"DB", payString(body["db"])},
					{"SUMMARY", payString(body["summary"])},
					{"TIME", payString(body["time"])},
				})
			})
		},
	})
	return command
}

func newPayJobsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "jobs", Short: "手动查账任务（需 pay:admin）"}
	command.AddCommand(newPayJobsCreateCommand(a), newPayJobsGetCommand(a))
	return command
}

func newPayJobsCreateCommand(a *App) *cobra.Command {
	var channelID, kind string
	var yes bool
	command := &cobra.Command{
		Use:   "create",
		Short: "请求手动查账任务（POST /api/pay/jobs；kind=scan_channel）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(channelID) == "" {
				return newUsageError("--channel-id 必填")
			}
			body := map[string]any{
				"kind":      orDefault(strings.TrimSpace(kind), "scan_channel"),
				"channelId": strings.TrimSpace(channelID),
			}
			if err := a.confirmDestructive("对渠道 "+channelID+" 请求手动查账任务", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/pay/jobs", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				job, err := unwrapObject(value, "job", "请求手动查账")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(job, "id", "kind", "channelId", "status", "createdAt"))
			})
		},
	}
	command.Flags().StringVar(&kind, "kind", "scan_channel", "任务类型（仅 scan_channel）")
	command.Flags().StringVar(&channelID, "channel-id", "", "渠道 id（必填）")
	addYesFlag(command, &yes)
	return command
}

func newPayJobsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取手动任务（GET /api/pay/jobs/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, payPath("jobs", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				job, err := unwrapObject(value, "job", "读取手动任务")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(job, "id", "kind", "channelId", "status", "createdAt", "startedAt", "finishedAt", "error"))
			})
		},
	}
}

func newPayAuditCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "audit", Short: "交易审计事件（需 pay:admin）"}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出交易审计事件（GET /api/pay/audit）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/pay/audit", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{
						payString(m["id"]), payString(m["type"]), payString(objectOf(m["actor"])["username"]),
						payString(m["ip"]), payString(m["createdAt"]),
					})
				}
				return output.Table(a.Out, []string{"ID", "TYPE", "ACTOR", "IP", "CREATED"}, rows)
			})
		},
	})
	return command
}

// ---------------------------------------------------------------------------
// stats
// ---------------------------------------------------------------------------

func newPayStatsCommand(a *App) *cobra.Command {
	var bucket, from, to string
	command := &cobra.Command{
		Use:   "stats",
		Short: "交易订单统计（GET /api/pay/stats/orders；--bucket day 附按天序列）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(bucket) != "" {
				query.Set("bucket", strings.TrimSpace(bucket))
			}
			if strings.TrimSpace(from) != "" {
				query.Set("from", strings.TrimSpace(from))
			}
			if strings.TrimSpace(to) != "" {
				query.Set("to", strings.TrimSpace(to))
			}
			path := "/api/pay/stats/orders"
			if encoded := query.Encode(); encoded != "" {
				path += "?" + encoded
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				body := objectOf(value)
				summary := objectOf(body["summary"])
				if err := writeDetailTable(a.Out, [][2]string{
					{"CREATED", tokenAPIField(summary, "created")},
					{"CONFIRMED", tokenAPIField(summary, "confirmed")},
					{"UNPAID", tokenAPIField(summary, "unpaid")},
					{"DISPUTED", tokenAPIField(summary, "disputed")},
				}); err != nil {
					return err
				}
				series, _ := body["series"].([]any)
				if len(series) == 0 {
					return nil
				}
				rows := make([][]string, 0, len(series))
				for _, raw := range series {
					day := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(day, "day"),
						tokenAPIField(day, "created"),
						tokenAPIField(day, "confirmed"),
						tokenAPIField(day, "unpaid"),
						tokenAPIField(day, "disputed"),
					})
				}
				return output.Table(a.Out, []string{"DAY", "CREATED", "CONFIRMED", "UNPAID", "DISPUTED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&bucket, "bucket", "", "时间桶粒度（仅 day）：返回按 UTC 日分桶序列")
	command.Flags().StringVar(&from, "from", "", "开始时间（RFC3339，含）")
	command.Flags().StringVar(&to, "to", "", "结束时间（RFC3339，不含）")
	return command
}
