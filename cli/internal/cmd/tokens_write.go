package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Personal API token writes. The plaintext token is returned by the server
// exactly once; stdout keeps metadata only, the secret goes to stderr (or a
// 0600 file via --token-out) and is never persisted by the CLI otherwise.

func newTokensCreateCommand(a *App) *cobra.Command {
	var (
		name          string
		scopes        []string
		expiresInDays int
		tokenOut      string
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "创建 API 令牌（POST /api/tokens）",
		Long: `创建本人 API 令牌。明文令牌只显示一次：默认打印到 stderr；
CI 建议用 --token-out <path> 写入 0600 文件（内容不打印）。

选项：
  --name             令牌名称（1-64 字符，必填）
  --scopes           作用域，可重复（缺省＝白名单全集）
  --expires-in-days  有效天数（1-90，缺省 30）`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			trimmedName := strings.TrimSpace(name)
			if trimmedName == "" {
				return newUsageError("--name 不能为空")
			}
			if len([]rune(trimmedName)) > 64 {
				return newUsageError("--name 不能超过 64 字符")
			}
			cleaned := make([]string, 0, len(scopes))
			for _, raw := range scopes {
				scope := strings.TrimSpace(raw)
				if scope == "" {
					return newUsageError("--scopes 不能包含空值")
				}
				cleaned = append(cleaned, scope)
			}
			if cmd.Flags().Changed("expires-in-days") && (expiresInDays < 1 || expiresInDays > 90) {
				return newUsageError("--expires-in-days 必须在 1-90 之间")
			}
			body := map[string]any{"name": trimmedName}
			if len(cleaned) > 0 {
				body["scopes"] = cleaned
			}
			if cmd.Flags().Changed("expires-in-days") {
				body["expiresInDays"] = expiresInDays
			}
			if strings.TrimSpace(tokenOut) != "" {
				// Fail before creating: the plaintext appears only once, so a
				// bad path would leave an unusable token behind.
				if err := validateSecretPath(tokenOut); err != nil {
					return err
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/tokens", body)
			if err != nil {
				return err
			}
			response := objectOf(value)
			token := stringValue(response, "token")
			if strings.TrimSpace(token) == "" {
				return newCLIError("创建令牌响应缺少一次性明文").
					withHint("确认服务端版本支持令牌创建；不要重复执行，先检查 `hive tokens list`。")
			}
			apiKey, err := unwrapObject(value, "apiKey", "创建令牌")
			if err != nil {
				return err
			}
			if err := a.renderValue(auth.Resolved, apiKey, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", output.Field(apiKey, "id")},
					{"NAME", output.Field(apiKey, "name")},
					{"PREFIX", output.Field(apiKey, "start")},
					{"SCOPES", output.JoinScopes(apiKey["scopes"])},
					{"CREATED", output.Field(apiKey, "createdAt")},
					{"EXPIRES", output.Field(apiKey, "expiresAt")},
				})
			}); err != nil {
				return err
			}
			a.warn("一次性令牌只显示这一次，离开本屏后无法再取回，请立即保存。")
			if strings.TrimSpace(tokenOut) != "" {
				if err := writeSecretFile(tokenOut, ensureTrailingNewline(token)); err != nil {
					return err
				}
				fmt.Fprintf(a.Err, "令牌已写入 %s（权限 0600；内容不打印）。\n", tokenOut)
				return nil
			}
			fmt.Fprintf(a.Err, "令牌：%s\n", token)
			return nil
		},
	}
	command.Flags().StringVar(&name, "name", "", "令牌名称（1-64 字符，必填）")
	command.Flags().StringSliceVar(&scopes, "scopes", nil, "作用域（可重复或逗号分隔；缺省＝白名单全集）")
	command.Flags().IntVar(&expiresInDays, "expires-in-days", 0, "有效天数（1-90，缺省 30）")
	command.Flags().StringVar(&tokenOut, "token-out", "", "把明文令牌写入该路径（0600，不打印内容）")
	return command
}

func newTokensRevokeCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "revoke <id>",
		Short: "吊销本人 API 令牌（DELETE /api/tokens/{id}）",
		Long: `吊销令牌。已吊销时幂等返回 revoked=false，CLI 会说明「此前已吊销」。
非属主与不存在统一 404。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("令牌 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := "吊销令牌 " + id + "\n使用该令牌的脚本/服务将立即失去访问权限；操作幂等。"
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, "/api/tokens/"+url.PathEscape(id), nil)
			if err != nil {
				return err
			}
			response := objectOf(value)
			revoked, _ := response["revoked"].(bool)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				if revoked {
					fmt.Fprintf(a.Out, "令牌 %s 已吊销。\n", id)
				} else {
					fmt.Fprintf(a.Out, "令牌 %s 此前已吊销（幂等，无额外变更）。\n", id)
				}
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}
