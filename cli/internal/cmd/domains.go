package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Hive 域名管理（AliDNS）：域名通道绑定通用阿里云 RAM 账户，域名与解析记录
// 实时从 AliDNS 读写（不落库）。命令路径对应 /api/domains*。
// 权限由服务端按 domains:read / domains:write 能力与令牌 scope 判定。

func newDomainsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "domains",
		Short: "Hive 域名管理（AliDNS 通道、域名与解析记录）",
	}
	command.AddCommand(
		newDomainsChannelsCommand(a),
		newDomainsRAMAccountsCommand(a),
		newDomainsListCommand(a),
		newDomainsRecordsCommand(a),
	)
	return command
}

func domainsPath(parts ...string) string {
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		escaped = append(escaped, url.PathEscape(part))
	}
	return "/api/domains/" + strings.Join(escaped, "/")
}

// ---------------------------------------------------------------------------
// ram-accounts options
// ---------------------------------------------------------------------------

func newDomainsRAMAccountsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "ram-accounts", Short: "可绑定的阿里云 RAM 账户选项"}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出可绑定的 RAM 账户选项（GET /api/domains/ram-accounts）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/domains/ram-accounts", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					item := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(item, "id"),
						tokenAPIField(item, "name"),
						tokenAPIField(item, "accessKeyIdMask"),
						tokenAPIField(item, "status"),
					})
				}
				return output.Table(a.Out, []string{"ID", "NAME", "ACCESSKEY", "STATUS"}, rows)
			})
		},
	})
	return command
}

// ---------------------------------------------------------------------------
// channels
// ---------------------------------------------------------------------------

func newDomainsChannelsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "channels", Short: "域名上游通道（绑定阿里云 RAM 账户）管理"}
	command.AddCommand(
		newDomainsChannelsListCommand(a),
		newDomainsChannelsGetCommand(a),
		newDomainsChannelsCreateCommand(a),
		newDomainsChannelsUpdateCommand(a),
		newDomainsChannelsDeleteCommand(a),
		newDomainsChannelsTestCommand(a),
	)
	return command
}

func domainChannelHeader() []string {
	return []string{"ID", "NAME", "PROVIDER", "RAM-ACCOUNT", "RAM-ACCOUNT-STATUS", "ENDPOINT", "STATUS", "PRIORITY", "MASK"}
}

func domainChannelRows(item map[string]any) []string {
	return []string{
		tokenAPIField(item, "id"),
		tokenAPIField(item, "name"),
		tokenAPIField(item, "provider"),
		tokenAPIField(item, "ramAccountName"),
		tokenAPIField(item, "ramAccountStatus"),
		tokenAPIField(item, "endpoint"),
		tokenAPIField(item, "status"),
		tokenAPIField(item, "priority"),
		tokenAPIField(item, "accessKeyIdMask"),
	}
}

func newDomainsChannelsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出域名通道（GET /api/domains/channels）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/domains/channels", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					rows = append(rows, domainChannelRows(objectOf(raw)))
				}
				return output.Table(a.Out, domainChannelHeader(), rows)
			})
		},
	}
}

func newDomainsChannelsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取域名通道详情（GET /api/domains/channels/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, domainsPath("channels", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				channel, err := unwrapObject(value, "channel", "读取域名通道")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(channel,
					"id", "name", "provider", "ramAccountId", "ramAccountName", "ramAccountStatus",
					"endpoint", "status", "priority", "secretsConfigured", "accessKeyIdMask",
					"lastCheckedAt", "lastCheckOk", "createdAt", "updatedAt"))
			})
		},
	}
}

func newDomainsChannelsCreateCommand(a *App) *cobra.Command {
	var name, provider, ramAccountID, endpoint, status string
	var priority int
	var yes bool
	command := &cobra.Command{
		Use:   "create",
		Short: "创建域名通道（POST /api/domains/channels；绑定阿里云 RAM 账户）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" || strings.TrimSpace(ramAccountID) == "" {
				return newUsageError("--name 与 --ram-account-id 必填")
			}
			targetStatus := strings.TrimSpace(status)
			if targetStatus != "" && targetStatus != "active" && targetStatus != "disabled" {
				return newUsageError("--status 只能是 active 或 disabled")
			}
			if cmd.Flags().Changed("priority") && (priority < 0 || priority > 10000) {
				return newUsageError("--priority 必须在 0-10000 之间")
			}
			body := map[string]any{
				"name":         strings.TrimSpace(name),
				"provider":     orDefault(strings.TrimSpace(provider), "aliyun"),
				"ramAccountId": strings.TrimSpace(ramAccountID),
			}
			if strings.TrimSpace(endpoint) != "" {
				body["endpoint"] = strings.TrimSpace(endpoint)
			}
			if targetStatus != "" {
				body["status"] = targetStatus
			}
			if cmd.Flags().Changed("priority") {
				body["priority"] = priority
			}
			plan := fmt.Sprintf("创建域名通道 %s（%s，绑定 RAM 账户 %s）",
				strings.TrimSpace(name), orDefault(strings.TrimSpace(provider), "aliyun"), strings.TrimSpace(ramAccountID))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/domains/channels", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				channel, err := unwrapObject(value, "channel", "创建域名通道")
				if err != nil {
					return err
				}
				return output.Table(a.Out, domainChannelHeader(), [][]string{domainChannelRows(channel)})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "通道名称（1–64，必填）")
	command.Flags().StringVar(&provider, "provider", "aliyun", "上游适配器（默认 aliyun）")
	command.Flags().StringVar(&ramAccountID, "ram-account-id", "", "绑定的阿里云 RAM 账户 id（必填，须为 active）")
	command.Flags().StringVar(&endpoint, "endpoint", "", "自定义上游地址（可选，默认 https://alidns.aliyuncs.com/）")
	command.Flags().StringVar(&status, "status", "", "状态：active|disabled（默认 active）")
	command.Flags().IntVar(&priority, "priority", 100, "优先级（0–10000，默认 100）")
	addYesFlag(command, &yes)
	return command
}

func newDomainsChannelsUpdateCommand(a *App) *cobra.Command {
	var name, ramAccountID, endpoint, status string
	var priority int
	var yes bool
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新域名通道（PUT /api/domains/channels/{id}；部分更新，只传改动字段）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			body := map[string]any{}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("ram-account-id") {
				body["ramAccountId"] = strings.TrimSpace(ramAccountID)
			}
			if flags.Changed("endpoint") {
				body["endpoint"] = strings.TrimSpace(endpoint)
			}
			if flags.Changed("status") {
				value := strings.TrimSpace(status)
				if value != "active" && value != "disabled" {
					return newUsageError("--status 只能是 active 或 disabled")
				}
				body["status"] = value
			}
			if flags.Changed("priority") {
				if priority < 0 || priority > 10000 {
					return newUsageError("--priority 必须在 0-10000 之间")
				}
				body["priority"] = priority
			}
			if len(body) == 0 {
				return newUsageError("至少提供一个要修改的字段（--name/--ram-account-id/--endpoint/--status/--priority）")
			}
			plan := "更新域名通道 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, domainsPath("channels", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				channel, err := unwrapObject(value, "channel", "更新域名通道")
				if err != nil {
					return err
				}
				return output.Table(a.Out, domainChannelHeader(), [][]string{domainChannelRows(channel)})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&ramAccountID, "ram-account-id", "", "新绑定的阿里云 RAM 账户 id（须为 active）")
	command.Flags().StringVar(&endpoint, "endpoint", "", "新上游地址（空串保持原值）")
	command.Flags().StringVar(&status, "status", "", "新状态：active|disabled")
	command.Flags().IntVar(&priority, "priority", 100, "新优先级")
	addYesFlag(command, &yes)
	return command
}

func newDomainsChannelsDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除域名通道（DELETE /api/domains/channels/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := "删除域名通道 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, domainsPath("channels", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.JSON(a.Out, value)
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newDomainsChannelsTestCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "test <id>",
		Short: "测试域名通道连通性（POST /api/domains/channels/{id}/test）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, domainsPath("channels", args[0], "test"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				obj := objectOf(value)
				return writeDetailTable(a.Out, [][2]string{
					{"OK", tokenAPIField(obj, "ok")},
					{"PROVIDER", tokenAPIField(obj, "provider")},
					{"LATENCYMS", tokenAPIField(obj, "latencyMs")},
				})
			})
		},
	}
}

// ---------------------------------------------------------------------------
// domains
// ---------------------------------------------------------------------------

func newDomainsListCommand(a *App) *cobra.Command {
	var channelID, keyword string
	var page, pageSize int
	command := &cobra.Command{
		Use:   "list",
		Short: "列出域名（GET /api/domains；channelId 缺省选最高优先级 active 通道）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxListPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxListPageSize))
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			if strings.TrimSpace(channelID) != "" {
				query.Set("channelId", strings.TrimSpace(channelID))
			}
			if strings.TrimSpace(keyword) != "" {
				query.Set("keyword", strings.TrimSpace(keyword))
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet,
				apiclient.WithQuery("/api/domains", query), nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "域名列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, raw := range envelope.Items {
				item := objectOf(raw)
				rows = append(rows, []string{
					tokenAPIField(item, "domainName"),
					tokenAPIField(item, "domainId"),
					tokenAPIField(item, "channelName"),
					tokenAPIField(item, "channelId"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"DOMAIN", "DOMAIN-ID", "CHANNEL", "CHANNEL-ID"}, rows)
		},
	}
	command.Flags().StringVar(&channelID, "channel-id", "", "域名通道 id（缺省选最高优先级 active 通道）")
	command.Flags().StringVar(&keyword, "keyword", "", "按域名关键字过滤")
	command.Flags().IntVar(&page, "page", 1, "页码")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页数量（1-%d）", maxListPageSize))
	return command
}

// ---------------------------------------------------------------------------
// records
// ---------------------------------------------------------------------------

func newDomainsRecordsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "records", Short: "域名解析记录（AliDNS 实时读写）"}
	command.AddCommand(
		newDomainsRecordsListCommand(a),
		newDomainsRecordsCreateCommand(a),
		newDomainsRecordsUpdateCommand(a),
		newDomainsRecordsDeleteCommand(a),
	)
	return command
}

func dnsRecordHeader() []string {
	return []string{"RECORD-ID", "RR", "TYPE", "VALUE", "TTL", "PRIORITY", "LINE", "STATUS"}
}

func dnsRecordRows(item map[string]any) []string {
	return []string{
		tokenAPIField(item, "recordId"),
		tokenAPIField(item, "rr"),
		tokenAPIField(item, "type"),
		tokenAPIField(item, "value"),
		tokenAPIField(item, "ttl"),
		tokenAPIField(item, "priority"),
		tokenAPIField(item, "line"),
		tokenAPIField(item, "status"),
	}
}

func newDomainsRecordsListCommand(a *App) *cobra.Command {
	var channelID, rrKeyword, typeKeyword, valueKeyword string
	var page, pageSize int
	command := &cobra.Command{
		Use:   "list <domainName>",
		Short: "列出域名解析记录（GET /api/domains/{domainName}/records）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxListPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxListPageSize))
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			if strings.TrimSpace(channelID) != "" {
				query.Set("channelId", strings.TrimSpace(channelID))
			}
			if strings.TrimSpace(rrKeyword) != "" {
				query.Set("rrKeyword", strings.TrimSpace(rrKeyword))
			}
			if strings.TrimSpace(typeKeyword) != "" {
				query.Set("typeKeyword", strings.TrimSpace(typeKeyword))
			}
			if strings.TrimSpace(valueKeyword) != "" {
				query.Set("valueKeyword", strings.TrimSpace(valueKeyword))
			}
			path := apiclient.WithQuery(domainsPath(args[0], "records"), query)
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "解析记录列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, raw := range envelope.Items {
				rows = append(rows, dnsRecordRows(objectOf(raw)))
			}
			return a.writeList(auth.Resolved, envelope.Items, dnsRecordHeader(), rows)
		},
	}
	command.Flags().StringVar(&channelID, "channel-id", "", "域名通道 id")
	command.Flags().StringVar(&rrKeyword, "rr-keyword", "", "按 RR 关键字过滤")
	command.Flags().StringVar(&typeKeyword, "type-keyword", "", "按记录类型过滤")
	command.Flags().StringVar(&valueKeyword, "value-keyword", "", "按记录值关键字过滤")
	command.Flags().IntVar(&page, "page", 1, "页码")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页数量（1-%d）", maxListPageSize))
	return command
}

func newDomainsRecordsCreateCommand(a *App) *cobra.Command {
	var channelID, rr, recordType, value, line string
	var ttl, priority int
	var yes bool
	command := &cobra.Command{
		Use:   "create <domainName>",
		Short: "新增解析记录（POST /api/domains/{domainName}/records）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(rr) == "" || strings.TrimSpace(recordType) == "" || strings.TrimSpace(value) == "" {
				return newUsageError("--rr、--type 与 --value 必填")
			}
			body := map[string]any{
				"rr":    strings.TrimSpace(rr),
				"type":  strings.TrimSpace(recordType),
				"value": strings.TrimSpace(value),
			}
			if strings.TrimSpace(channelID) != "" {
				body["channelId"] = strings.TrimSpace(channelID)
			}
			if ttl < 600 || ttl > 86400 {
				return newUsageError("--ttl 须在 600–86400 之间")
			}
			if priority < 0 {
				return newUsageError("--priority 不能为负数")
			}
			body["ttl"] = ttl
			body["priority"] = priority
			body["line"] = orDefault(strings.TrimSpace(line), "default")
			plan := fmt.Sprintf("为域名 %s 新增解析记录 %s %s → %s", args[0],
				strings.TrimSpace(recordType), strings.TrimSpace(rr), strings.TrimSpace(value))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			valueResp, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				domainsPath(args[0], "records"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, valueResp, "table", func() error {
				record, err := unwrapObject(valueResp, "record", "新增解析记录")
				if err != nil {
					return err
				}
				return output.Table(a.Out, dnsRecordHeader(), [][]string{dnsRecordRows(record)})
			})
		},
	}
	command.Flags().StringVar(&channelID, "channel-id", "", "域名通道 id（缺省选最高优先级 active 通道）")
	command.Flags().StringVar(&rr, "rr", "", "主机记录（必填，如 www / @）")
	command.Flags().StringVar(&recordType, "type", "", "记录类型（必填，如 A/AAAA/CNAME/TXT/MX）")
	command.Flags().StringVar(&value, "value", "", "记录值（必填）")
	command.Flags().IntVar(&ttl, "ttl", 600, "TTL 秒（600–86400，默认 600）")
	command.Flags().IntVar(&priority, "priority", 0, "MX 优先级（默认 0）")
	command.Flags().StringVar(&line, "line", "default", "解析线路（默认 default）")
	addYesFlag(command, &yes)
	return command
}

func newDomainsRecordsUpdateCommand(a *App) *cobra.Command {
	var channelID, rr, recordType, value, line string
	var ttl, priority int
	var yes bool
	command := &cobra.Command{
		Use:   "update <recordId>",
		Short: "更新解析记录（PUT /api/domains/records/{recordId}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			if strings.TrimSpace(rr) == "" || strings.TrimSpace(recordType) == "" || strings.TrimSpace(value) == "" {
				return newUsageError("--rr、--type 与 --value 必填")
			}
			body := map[string]any{
				"rr":    strings.TrimSpace(rr),
				"type":  strings.TrimSpace(recordType),
				"value": strings.TrimSpace(value),
			}
			if strings.TrimSpace(channelID) != "" {
				body["channelId"] = strings.TrimSpace(channelID)
			}
			if flags.Changed("ttl") {
				if ttl < 600 || ttl > 86400 {
					return newUsageError("--ttl 须在 600–86400 之间")
				}
				body["ttl"] = ttl
			}
			if flags.Changed("priority") {
				if priority < 0 {
					return newUsageError("--priority 不能为负数")
				}
				body["priority"] = priority
			}
			if flags.Changed("line") {
				body["line"] = strings.TrimSpace(line)
			}
			plan := fmt.Sprintf("更新解析记录 %s → %s %s → %s", args[0],
				strings.TrimSpace(recordType), strings.TrimSpace(rr), strings.TrimSpace(value))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			valueResp, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut,
				domainsPath("records", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, valueResp, "table", func() error {
				record, err := unwrapObject(valueResp, "record", "更新解析记录")
				if err != nil {
					return err
				}
				return output.Table(a.Out, dnsRecordHeader(), [][]string{dnsRecordRows(record)})
			})
		},
	}
	command.Flags().StringVar(&channelID, "channel-id", "", "域名通道 id")
	command.Flags().StringVar(&rr, "rr", "", "主机记录（必填）")
	command.Flags().StringVar(&recordType, "type", "", "记录类型（必填）")
	command.Flags().StringVar(&value, "value", "", "记录值（必填）")
	command.Flags().IntVar(&ttl, "ttl", 600, "TTL 秒（显式提供须 600–86400；省略保持原记录值）")
	command.Flags().IntVar(&priority, "priority", 0, "MX 优先级")
	command.Flags().StringVar(&line, "line", "default", "解析线路")
	addYesFlag(command, &yes)
	return command
}

func newDomainsRecordsDeleteCommand(a *App) *cobra.Command {
	var channelID string
	var yes bool
	command := &cobra.Command{
		Use:   "delete <recordId>",
		Short: "删除解析记录（DELETE /api/domains/records/{recordId}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := "删除解析记录 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(channelID) != "" {
				query.Set("channelId", strings.TrimSpace(channelID))
			}
			path := apiclient.WithQuery(domainsPath("records", args[0]), query)
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.JSON(a.Out, value)
			})
		},
	}
	command.Flags().StringVar(&channelID, "channel-id", "", "域名通道 id")
	addYesFlag(command, &yes)
	return command
}
