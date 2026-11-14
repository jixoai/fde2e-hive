package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// The read-only resource surface of slice 1. Remaining operations are listed in
// commands_todo.go; the command projection is generated from
// server/api/openapi.json (see operations_generated.go and `hive gen`).

func newAccountsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "accounts",
		Short: "账号管理（管理员）",
	}
	var (
		page     int
		pageSize int
		search   string
	)
	list := &cobra.Command{
		Use:   "list",
		Short: "列出账号（GET /api/admin/accounts）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxAccountsPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxAccountsPageSize))
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			if strings.TrimSpace(search) != "" {
				query.Set("search", strings.TrimSpace(search))
			}
			path := apiclient.WithQuery("/api/admin/accounts", query)
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "账号列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				account := objectOf(item)
				rows = append(rows, []string{
					output.Field(account, "id"),
					output.Field(account, "username"),
					output.Field(account, "displayName"),
					firstNonEmpty(output.Field(account, "roleLabel"), output.Field(account, "role")),
					firstNonEmpty(output.Field(account, "kindLabel"), output.Field(account, "kind")),
					firstNonEmpty(output.Field(account, "statusLabel"), output.Field(account, "status")),
					output.Field(account, "createdAt"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "USERNAME", "DISPLAY", "ROLE", "KIND", "STATUS", "CREATED"}, rows)
		},
	}
	list.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	list.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxAccountsPageSize))
	list.Flags().StringVar(&search, "search", "", "按用户名/显示名搜索")
	command.AddCommand(list)
	command.AddCommand(accountsAdminCommands(a)...)
	command.AddCommand(accountsAdminWriteCommands(a)...)
	return command
}

func newTokensCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "tokens",
		Short: "API 令牌",
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "列出本人令牌（GET /api/tokens）",
		Long: `列出本人令牌。列表永不包含明文或哈希，只回显非敏感前缀。

-o json 输出稳定 JSON 数组，可直接用 jq：hive tokens list -o json | jq '.[].id'`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{
				Method: http.MethodGet,
				Path:   "/api/tokens",
			})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "令牌列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				token := objectOf(item)
				rows = append(rows, []string{
					output.Field(token, "id"),
					output.Field(token, "name"),
					output.Field(token, "start"),
					output.JoinScopes(token["scopes"]),
					output.Field(token, "createdAt"),
					output.Field(token, "expiresAt"),
					output.Field(token, "lastRequest"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "NAME", "PREFIX", "SCOPES", "CREATED", "EXPIRES", "LAST USED"}, rows)
		},
	}
	command.AddCommand(list, newTokensCreateCommand(a), newTokensRevokeCommand(a))
	return command
}

func newAuditCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "audit",
		Short: "安全审计",
	}
	var (
		page      int
		pageSize  int
		eventType string
		since     string
		until     string
		all       string
	)
	list := &cobra.Command{
		Use:   "list",
		Short: "列出审计事件（GET /api/audit）",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return nil
			}
			// `--all 1` is the TS CLI spelling: pflag leaves "1" as a
			// positional because --all carries a NoOptDefVal. Accept that one
			// compatibility argument instead of failing the command.
			if len(args) == 1 && cmd.Flags().Changed("all") {
				switch strings.ToLower(strings.TrimSpace(args[0])) {
				case "0", "false", "1", "true":
					all = args[0]
					return nil
				}
			}
			return newUsageError(fmt.Sprintf("命令 %s 不接受位置参数", cmd.CommandPath()))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxListPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxListPageSize))
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			if strings.TrimSpace(eventType) != "" {
				query.Set("type", strings.TrimSpace(eventType))
			}
			if strings.TrimSpace(since) != "" {
				query.Set("since", strings.TrimSpace(since))
			}
			if strings.TrimSpace(until) != "" {
				query.Set("until", strings.TrimSpace(until))
			}
			switch strings.ToLower(strings.TrimSpace(all)) {
			case "":
			case "0", "false":
			case "1", "true":
				query.Set("all", "1")
			default:
				return newUsageError("--all 取值须为 1/0（或 true/false）")
			}
			path := apiclient.WithQuery("/api/audit", query)
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "审计列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				event := objectOf(item)
				rows = append(rows, []string{
					output.Field(event, "createdAt"),
					output.Field(event, "type"),
					actorName(event["actor"]),
					output.Field(event, "ip"),
					output.Field(event, "id"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"TIME", "TYPE", "ACTOR", "IP", "ID"}, rows)
		},
	}
	list.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	list.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxListPageSize))
	list.Flags().StringVar(&eventType, "type", "", "事件类型前缀（例如 cli、auth）")
	list.Flags().StringVar(&since, "since", "", "起始时间（ISO 8601，含）")
	list.Flags().StringVar(&until, "until", "", "结束时间（ISO 8601，含）")
	list.Flags().StringVar(&all, "all", "", "读取全站事件（仅管理员；--all 等价于 --all=1）")
	if flag := list.Flags().Lookup("all"); flag != nil {
		// NoOptDefVal keeps the bare `--all` form working while `--all 1`
		// stays compatible with the TS CLI.
		flag.NoOptDefVal = "1"
	}
	command.AddCommand(list)
	return command
}

func newSettingsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "settings",
		Short: "系统设置（管理员）",
	}
	get := &cobra.Command{
		Use:   "get",
		Short: "读取认证设置（GET /api/admin/settings/auth）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{
				Method: http.MethodGet,
				Path:   "/api/admin/settings/auth",
			})
			if err != nil {
				return err
			}
			value, decodeErr := output.DecodeAny(response.Body)
			if decodeErr != nil {
				return newCLIError("解析设置响应失败：" + decodeErr.Error())
			}
			return a.renderAuthSettingsValue(auth.Resolved, objectOf(value))
		},
	}
	command.AddCommand(get, newSettingsSetCommand(a))
	return command
}

// itemsEnvelope covers both paged and unpaged list responses.
type itemsEnvelope struct {
	Total    int64 `json:"total"`
	Page     int64 `json:"page"`
	PageSize int64 `json:"pageSize"`
	Items    []any `json:"items"`
}

// decodeItems parses a list response and reports only the paging fields the
// contract actually returned. Paged lists carry {items,total,page,pageSize};
// unpaged lists (e.g. tokens: {items,total}) must not be padded with zero-value
// page/pageSize noise. The metadata goes to stderr so table output stays clean
// while scripts and humans can still see "how many rows exist".
func (a *App) decodeItems(payload []byte, label string) (*itemsEnvelope, error) {
	var fields map[string]json.RawMessage
	if err := output.Decode(payload, &fields); err != nil {
		return nil, newCLIError("解析" + label + "响应失败：" + err.Error())
	}
	var envelope itemsEnvelope
	if err := output.Decode(payload, &envelope); err != nil {
		return nil, newCLIError("解析" + label + "响应失败：" + err.Error())
	}
	if envelope.Items == nil {
		envelope.Items = []any{}
	}
	report := make(map[string]any, 3)
	if _, ok := fields["total"]; ok {
		report["total"] = envelope.Total
	}
	if _, ok := fields["page"]; ok {
		report["page"] = envelope.Page
	}
	if _, ok := fields["pageSize"]; ok {
		report["pageSize"] = envelope.PageSize
	}
	if len(report) > 0 {
		a.reportTotal(report)
	}
	return &envelope, nil
}

func (a *App) writeList(r *resolved, items []any, headers []string, rows [][]string) error {
	if items == nil {
		items = []any{}
	}
	format, err := a.resolveOutput(r, "table")
	if err != nil {
		return err
	}
	switch format {
	case "json":
		return output.JSON(a.Out, items)
	case "yaml":
		return output.YAML(a.Out, items)
	case "table":
		return output.Table(a.Out, headers, rows)
	default:
		return newUsageError("输出格式只能是 table、json 或 yaml")
	}
}

func objectOf(value any) map[string]any {
	object, _ := value.(map[string]any)
	if object == nil {
		return map[string]any{}
	}
	return object
}

func actorName(value any) string {
	actor := objectOf(value)
	if len(actor) == 0 {
		return "系统"
	}
	if username := output.Field(actor, "username"); username != "-" {
		return username
	}
	return output.Field(actor, "id")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" && value != "-" {
			return value
		}
	}
	return "-"
}
