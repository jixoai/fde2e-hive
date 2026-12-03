// OIDC client management commands (change feat-hive-oidc-provider).
//
// Every command maps to one OpenAPI operation (admin-oauth-client-*). Client
// secrets follow the same discipline as initial passwords and tokens: the
// plaintext appears once, on stderr by default or in a 0600 file via
// --secret-out, and is never persisted by the CLI.
package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

func newOAuthCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "oauth",
		Short: "OIDC Provider 管理",
	}
	command.AddCommand(newOAuthClientsCommand(a), newOAuthConsentsCommand(a))
	return command
}

func newOAuthClientsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "clients",
		Short: "OIDC 客户端注册与管理（管理员）",
	}
	command.AddCommand(
		newOAuthClientsListCommand(a),
		newOAuthClientsGetCommand(a),
		newOAuthClientsCreateCommand(a),
		newOAuthClientsUpdateCommand(a),
		newOAuthClientsDisableCommand(a),
		newOAuthClientsRotateSecretCommand(a),
	)
	return command
}

func newOAuthClientsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出 OIDC 客户端（GET /api/admin/oauth/clients）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/admin/oauth/clients", nil)
			if err != nil {
				return err
			}
			envelope := objectOf(value)
			items, ok := envelope["items"].([]any)
			if !ok {
				return newCLIError("解析 OIDC 客户端列表失败：缺少 items")
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := make([][]string, 0, len(items))
				for _, item := range items {
					client := objectOf(item)
					kind := output.Field(client, "kind")
					if output.Field(client, "disabled") == "true" {
						kind += " · 已停用"
					}
					redirects := strings.Join(stringSliceField(client, "redirectUris"), ", ")
					rows = append(rows, []string{
						output.Field(client, "clientId"),
						output.Field(client, "name"),
						kind,
						strings.Join(stringSliceField(client, "scopes"), " "),
						hasSecretLabel(client),
						redirects,
					})
				}
				if len(rows) == 0 {
					fmt.Fprintln(a.Out, "（没有 OIDC 客户端）")
					return nil
				}
				return output.Table(a.Out, []string{"CLIENT_ID", "NAME", "KIND", "SCOPES", "SECRET", "REDIRECT_URIS"}, rows)
			})
		},
	}
}

func newOAuthClientsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <clientId>",
		Short: "查看 OIDC 客户端（GET /api/admin/oauth/clients/{clientId}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientID := strings.TrimSpace(args[0])
			if clientID == "" {
				return newUsageError("clientId 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, oauthClientPath(clientID), nil)
			if err != nil {
				return err
			}
			client := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, oauthClientRows(client))
			})
		},
	}
}

func newOAuthClientsCreateCommand(a *App) *cobra.Command {
	var (
		clientID    string
		name        string
		kind        string
		redirects   []string
		postLogouts []string
		backchannel string
		scopes      []string
		requirePKCE bool
		secretOut   string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "注册 OIDC 客户端（POST /api/admin/oauth/clients）",
		Long: `注册 OIDC 客户端。

public 客户端只用 PKCE（强制 requireKce=true），没有 secret；
confidential 客户端响应里带一次性 client secret：默认打印到 stderr，
CI 建议 --secret-out <path> 写入 0600 文件（内容不打印）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(clientID)
			if id == "" {
				return newUsageError("--client-id 不能为空")
			}
			nameValue := strings.TrimSpace(name)
			if nameValue == "" {
				return newUsageError("--name 不能为空")
			}
			kindValue := strings.ToLower(strings.TrimSpace(kind))
			if kindValue == "" {
				kindValue = "public"
			}
			if kindValue != "public" && kindValue != "confidential" {
				return newUsageError("--kind 只能是 public 或 confidential")
			}
			if len(redirects) == 0 {
				return newUsageError("至少需要一个 --redirect-uri")
			}
			if strings.TrimSpace(secretOut) != "" && kindValue != "confidential" {
				return newUsageError("--secret-out 只用于 confidential 客户端")
			}
			if strings.TrimSpace(secretOut) != "" {
				if err := validateSecretPath(secretOut); err != nil {
					return err
				}
			}
			body := map[string]any{
				"clientId":     id,
				"name":         nameValue,
				"kind":         kindValue,
				"redirectUris": trimValues(redirects),
			}
			if len(postLogouts) > 0 {
				body["postLogoutRedirectUris"] = trimValues(postLogouts)
			}
			if strings.TrimSpace(backchannel) != "" {
				body["backchannelLogoutUri"] = strings.TrimSpace(backchannel)
			}
			if len(scopes) > 0 {
				body["scopes"] = trimValues(scopes)
			}
			if cmd.Flags().Changed("require-pkce") {
				body["requirePkce"] = requirePKCE
			}
			if err := a.confirmDestructive("注册 OIDC 客户端 "+id+"（"+kindValue+"）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/oauth/clients", body)
			if err != nil {
				return err
			}
			client := objectOf(objectOf(value)["client"])
			if err := a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, oauthClientRows(client))
			}); err != nil {
				return err
			}
			secret := output.Field(objectOf(value), "secret")
			if secret == "" || secret == "-" {
				return nil
			}
			return a.emitOneTimeSecret(secret, secretOut, "client secret")
		},
	}
	command.Flags().StringVar(&clientID, "client-id", "", "client_id（小写字母数字 . _ -，必填）")
	command.Flags().StringVar(&name, "name", "", "展示名（必填）")
	command.Flags().StringVar(&kind, "kind", "public", "客户端类型：public|confidential")
	command.Flags().StringSliceVar(&redirects, "redirect-uri", nil, "允许的 redirect_uri（精确匹配，可重复）")
	command.Flags().StringSliceVar(&postLogouts, "post-logout-redirect-uri", nil, "RP-initiated logout 回跳地址（可重复）")
	command.Flags().StringVar(&backchannel, "backchannel-logout-uri", "", "OIDC Back-Channel Logout 通知地址（仅 HTTPS）")
	command.Flags().StringSliceVar(&scopes, "scope", nil, "允许的 scope（缺省 openid）")
	command.Flags().BoolVar(&requirePKCE, "require-pkce", true, "强制 PKCE（public 客户端恒为 true）")
	command.Flags().StringVar(&secretOut, "secret-out", "", "把一次性 client secret 写入 0600 文件")
	addYesFlag(command, &yes)
	return command
}

func newOAuthClientsUpdateCommand(a *App) *cobra.Command {
	var (
		name        string
		redirects   []string
		postLogouts []string
		backchannel string
		scopes      []string
		nameSet     bool
		requirePKCE bool
		disable     bool
		enable      bool
		yes         bool
	)
	command := &cobra.Command{
		Use:   "update <clientId>",
		Short: "更新 OIDC 客户端（PATCH /api/admin/oauth/clients/{clientId}）",
		Long: `更新客户端展示名/redirect/scopes/PKCE/启停。

只发送显式给出的字段；client_id 与 kind 创建后不可变。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientID := strings.TrimSpace(args[0])
			if clientID == "" {
				return newUsageError("clientId 不能为空")
			}
			if disable && enable {
				return newUsageError("--disable 与 --enable 不能同时使用")
			}
			nameSet = cmd.Flags().Changed("name")
			body := map[string]any{}
			if nameSet {
				body["name"] = strings.TrimSpace(name)
			}
			if cmd.Flags().Changed("redirect-uri") {
				body["redirectUris"] = trimValues(redirects)
			}
			if cmd.Flags().Changed("post-logout-redirect-uri") {
				body["postLogoutRedirectUris"] = trimValues(postLogouts)
			}
			if cmd.Flags().Changed("backchannel-logout-uri") {
				body["backchannelLogoutUri"] = strings.TrimSpace(backchannel)
			}
			if cmd.Flags().Changed("scope") {
				body["scopes"] = trimValues(scopes)
			}
			if cmd.Flags().Changed("require-pkce") {
				body["requirePkce"] = requirePKCE
			}
			if disable {
				body["disabled"] = true
			}
			if enable {
				body["disabled"] = false
			}
			if len(body) == 0 {
				return newUsageError("没有需要更新的字段")
			}
			if err := a.confirmDestructive("更新 OIDC 客户端 "+clientID, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, oauthClientPath(clientID), body)
			if err != nil {
				return err
			}
			client := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, oauthClientRows(client))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "展示名")
	command.Flags().StringSliceVar(&redirects, "redirect-uri", nil, "允许的 redirect_uri（精确匹配，替换原列表）")
	command.Flags().StringSliceVar(&postLogouts, "post-logout-redirect-uri", nil, "RP-initiated logout 回跳地址")
	command.Flags().StringVar(&backchannel, "backchannel-logout-uri", "", "Back-Channel Logout 通知地址（仅 HTTPS；传空字符串清除）")
	command.Flags().StringSliceVar(&scopes, "scope", nil, "允许的 scope（替换原列表）")
	command.Flags().BoolVar(&requirePKCE, "require-pkce", true, "强制 PKCE")
	command.Flags().BoolVar(&disable, "disable", false, "停用客户端")
	command.Flags().BoolVar(&enable, "enable", false, "启用客户端")
	addYesFlag(command, &yes)
	return command
}

func newOAuthClientsDisableCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "disable <clientId>",
		Short: "停用 OIDC 客户端（POST /api/admin/oauth/clients/{clientId}/disable）",
		Long: `停用后 authorize/token/refresh 立即拒绝。

已签发的 access token 在到期前仍可用；需要立即失效请撤销授权
（hive oauth consents revoke <clientId> 由账号本人执行）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientID := strings.TrimSpace(args[0])
			if clientID == "" {
				return newUsageError("clientId 不能为空")
			}
			if err := a.confirmDestructive("停用 OIDC 客户端 "+clientID+"（该客户端立即无法再发起授权/换票）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, oauthClientPath(clientID)+"/disable", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "OIDC 客户端 %s 已停用。\n", clientID)
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newOAuthClientsRotateSecretCommand(a *App) *cobra.Command {
	var (
		secretOut string
		yes       bool
	)
	command := &cobra.Command{
		Use:   "rotate-secret <clientId>",
		Short: "轮换 client secret（POST /api/admin/oauth/clients/{clientId}/rotate-secret）",
		Long: `仅 confidential 客户端；新 secret 只返回一次，旧 secret 立即失效。

默认打印到 stderr；CI 建议 --secret-out <path> 写入 0600 文件。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientID := strings.TrimSpace(args[0])
			if clientID == "" {
				return newUsageError("clientId 不能为空")
			}
			if strings.TrimSpace(secretOut) != "" {
				if err := validateSecretPath(secretOut); err != nil {
					return err
				}
			}
			if err := a.confirmDestructive("轮换 OIDC 客户端 "+clientID+" 的 secret（旧 secret 立即失效）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, oauthClientPath(clientID)+"/rotate-secret", nil)
			if err != nil {
				return err
			}
			client := objectOf(objectOf(value)["client"])
			if err := a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, oauthClientRows(client))
			}); err != nil {
				return err
			}
			secret := output.Field(objectOf(value), "secret")
			if secret == "" || secret == "-" {
				return newCLIError("轮换响应缺少 client secret")
			}
			return a.emitOneTimeSecret(secret, secretOut, "client secret")
		},
	}
	command.Flags().StringVar(&secretOut, "secret-out", "", "把一次性 client secret 写入 0600 文件")
	addYesFlag(command, &yes)
	return command
}

func newOAuthConsentsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "consents",
		Short: "查看/撤销当前账号授予第三方客户端的 OIDC 授权",
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "列出已授权应用（GET /api/oauth/consents）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/oauth/consents", nil)
			if err != nil {
				return err
			}
			items, _ := objectOf(value)["items"].([]any)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := make([][]string, 0, len(items))
				for _, item := range items {
					consent := objectOf(item)
					rows = append(rows, []string{
						output.Field(consent, "clientId"),
						output.Field(consent, "clientName"),
						strings.Join(stringSliceField(consent, "scopes"), " "),
						output.Field(consent, "grantedAt"),
					})
				}
				if len(rows) == 0 {
					fmt.Fprintln(a.Out, "（当前账号还没有授权任何 OIDC 应用）")
					return nil
				}
				return output.Table(a.Out, []string{"CLIENT_ID", "NAME", "SCOPES", "GRANTED_AT"}, rows)
			})
		},
	}
	var yes bool
	revoke := &cobra.Command{
		Use:   "revoke <clientId>",
		Short: "撤销授权（DELETE /api/oauth/consents/{clientId}）",
		Long:  "删除当前账号对该客户端的授权记忆，并撤销该组合下的全部 access/refresh token。",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientID := strings.TrimSpace(args[0])
			if clientID == "" {
				return newUsageError("clientId 不能为空")
			}
			if err := a.confirmDestructive("撤销对客户端 "+clientID+" 的授权（其令牌立即失效）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, "/api/oauth/consents/"+clientID, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "已撤销对 %s 的 OIDC 授权。\n", clientID)
				return nil
			})
		},
	}
	addYesFlag(revoke, &yes)
	command.AddCommand(list, revoke)
	return command
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func oauthClientPath(clientID string) string {
	return "/api/admin/oauth/clients/" + clientID
}

func oauthClientRows(client map[string]any) [][2]string {
	kind := output.Field(client, "kind")
	if output.Field(client, "disabled") == "true" {
		kind += "（已停用）"
	}
	pkce := "是"
	if output.Field(client, "requirePkce") == "false" {
		pkce = "否"
	}
	rotated := output.Field(client, "secretRotatedAt")
	if rotated == "-" {
		rotated = "从未轮换"
	}
	created := output.Field(client, "createdAt")
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		created = t.Local().Format("2006-01-02 15:04:05")
	}
	return [][2]string{
		{"CLIENT_ID", output.Field(client, "clientId")},
		{"NAME", output.Field(client, "name")},
		{"KIND", kind},
		{"SCOPES", strings.Join(stringSliceField(client, "scopes"), " ")},
		{"REDIRECT_URIS", strings.Join(stringSliceField(client, "redirectUris"), "\n")},
		{"POST_LOGOUT_URIS", strings.Join(stringSliceField(client, "postLogoutRedirectUris"), "\n")},
		{"BACKCHANNEL_LOGOUT_URI", output.Field(client, "backchannelLogoutUri")},
		{"REQUIRE_PKCE", pkce},
		{"SECRET", hasSecretLabel(client)},
		{"SECRET_ROTATED", rotated},
		{"CREATED_BY", output.Field(client, "createdBy")},
		{"CREATED_AT", created},
	}
}

func hasSecretLabel(client map[string]any) string {
	if output.Field(client, "hasSecret") == "true" {
		return "已设置"
	}
	return "无（public）"
}

// stringSliceField reads a JSON array of strings as a []string.
func stringSliceField(object map[string]any, key string) []string {
	raw, ok := object[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func trimValues(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
