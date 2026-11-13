package cmd

// Intent: 接入点隧道凭据的受控回显（GET /api/endpoints/{id}/credentials）。
// 产品裁决（2026-11-13）：凭据不再是一次性的，随时可读，但每次成功读取都由
// 服务端写审计（endpoint.credentials.reveal）。因此默认输出只给摘要，令牌必须
// 由 --show-token 显式打印，或由 --config-out 落盘 0600；JSON/YAML 默认也不含
// 令牌，保证脚本/日志不会顺手把密钥收集走。

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// revealTokenPlaceholder is the summary cell used whenever the token stays
// hidden. It names both escape hatches so the next step needs no help command.
const revealTokenPlaceholder = "已隐藏（--show-token 打印到 stdout，或 --config-out <path> 落盘 0600）"

func newEndpointsCredentialsCommand(a *App) *cobra.Command {
	var (
		showToken bool
		configOut string
	)
	command := &cobra.Command{
		Use:   "credentials <id>",
		Short: "查看隧道凭据（GET /api/endpoints/{id}/credentials；默认隐藏令牌）",
		Long: `读取隧道接入点的令牌与 frpc 配置（属主或管理员；仅 tunnel 模式）。

默认只打印摘要（fqdn/mode/带宽），令牌不出现：
  --show-token          把令牌打印到 stdout（终端只出现这一次）
  --config-out <path>   把 frpc 配置写入该路径（0600，内容不打印）

每次成功读取都由服务端写审计（endpoint.credentials.reveal）。
代理模式没有令牌；早期未保存密文的接入点返回 409，轮换一次令牌即可回显。
读命令不需要 --yes。`,
		Example: `  hive endpoints credentials <id>
  hive endpoints credentials <id> --config-out ~/.frpc/my-app.toml
  hive endpoints credentials <id> --show-token`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := endpointID(args[0])
			if err != nil {
				return err
			}
			configOut = strings.TrimSpace(configOut)
			if configOut != "" {
				// Fail before the reveal: a bad path must not consume an audited
				// read whose payload then cannot be stored.
				if err := validateSecretPath(configOut); err != nil {
					return err
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			// The credentials payload carries no endpoint fields, so the summary
			// comes from the detail read. It also lets proxy endpoints fail fast:
			// there is nothing to reveal and no audit entry to write.
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, endpointPath(id, ""), nil)
			if err != nil {
				return err
			}
			endpoint, err := unwrapObject(value, "endpoint", "接入点详情")
			if err != nil {
				return err
			}
			if output.Field(endpoint, "mode") == "proxy" {
				return newCLIError("代理模式接入点没有隧道令牌（--show-token/--config-out 仅适用于 tunnel 模式）").
					withHint("代理模式的上游地址与自定义头用 `hive endpoints get <id>` 查看；只有 tunnel 接入点有 frpc 配置。")
			}

			value, err = a.callAPI(cmd.Context(), auth.Client, http.MethodGet, endpointPath(id, "/credentials"), nil)
			if err != nil {
				return endpointCredentialError(err, id)
			}
			credentials := objectOf(value)
			token := strings.TrimSpace(stringValue(credentials, "token"))
			frpc := stringValue(credentials, "frpcToml")
			if token == "" && strings.TrimSpace(frpc) == "" {
				return newCLIError("凭据响应缺少令牌与 frpc 配置").
					withHint("确认服务端版本支持凭据回显，或改用 `hive api GET /api/endpoints/<id>/credentials` 排查。")
			}

			summary := map[string]any{
				"id":        output.Field(endpoint, "id"),
				"label":     output.Field(endpoint, "label"),
				"fqdn":      output.Field(endpoint, "fqdn"),
				"mode":      output.Field(endpoint, "mode"),
				"bandwidth": bandwidthCell(endpoint),
			}
			tokenCell := revealTokenPlaceholder
			if configOut != "" {
				if strings.TrimSpace(frpc) == "" {
					return newCLIError("凭据响应缺少 frpc 配置，无法落盘").
						withHint("改用 --show-token 仅取令牌，或联系管理员确认服务端凭据存储。")
				}
				if err := writeSecretFile(configOut, ensureTrailingNewline(frpc)); err != nil {
					return err
				}
				summary["configOut"] = configOut
				a.info("frpc 配置已写入 %s（权限 0600；内容与令牌都不打印）。", configOut)
			}
			if showToken {
				if token == "" {
					return newCLIError("凭据响应缺少令牌，无法用 --show-token 打印").
						withHint("改用 `hive endpoints credentials <id> --config-out <path>` 保存完整配置。")
				}
				summary["token"] = token
				tokenCell = token
				a.warn("令牌已打印到 stdout；本次回显已写入服务端审计（endpoint.credentials.reveal），请勿粘进工单、聊天或公开日志。")
			}
			if configOut == "" && !showToken {
				a.info("令牌已隐藏：--show-token 打印到 stdout，或 --config-out <path> 落盘（0600）。")
			}

			return a.renderValue(auth.Resolved, summary, "table", func() error {
				rows := [][2]string{
					{"ID", output.Field(endpoint, "id")},
					{"LABEL", output.Field(endpoint, "label")},
					{"FQDN", output.Field(endpoint, "fqdn")},
					{"MODE", output.Field(endpoint, "mode")},
					{"BANDWIDTH", bandwidthCell(endpoint)},
				}
				if configOut != "" {
					rows = append(rows, [2]string{"CONFIG OUT", configOut + "（0600，内容不打印）"})
				}
				rows = append(rows, [2]string{"TOKEN", tokenCell})
				return writeDetailTable(a.Out, rows)
			})
		},
	}
	command.Flags().BoolVar(&showToken, "show-token", false, "把令牌显式打印到 stdout（默认隐藏；服务端会记录审计）")
	command.Flags().StringVar(&configOut, "config-out", "", "把 frpc 配置写入该路径（0600，内容不打印）")
	return command
}

// endpointCredentialError sharpens the two contract errors that are specific to
// the reveal endpoint. 404 keeps the generic "check the list command" action so
// "not yours" and "not found" stay indistinguishable.
func endpointCredentialError(err error, id string) error {
	var apiErr *apiclient.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.Code {
	case "E_CREDENTIAL_NOT_REVEALABLE":
		apiErr.OverrideAction(fmt.Sprintf(
			"该接入点创建于追加回显能力之前：先运行 `hive endpoints rotate-token %s --config-out <path> --yes` 轮换令牌，再重试本命令。", id))
	case "E_VALIDATION":
		apiErr.OverrideAction(fmt.Sprintf(
			"只有 tunnel 接入点有凭据；用 `hive endpoints get %s` 确认 mode，或用 `hive endpoints list` 换个 id。", id))
	}
	return err
}
