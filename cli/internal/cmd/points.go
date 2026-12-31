package cmd

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Hive 积分管理（管理员）：账户积分、积分流水与统计。
// 对应操作：apps-points-accounts-list / apps-points-transactions-list / apps-points-stats。

func newPointsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "points",
		Short: "积分管理（账户积分 / 积分流水 / 统计，管理员）",
	}
	command.AddCommand(
		newPointsAccountsCommand(a),
		newPointsTransactionsCommand(a),
		newPointsStatsCommand(a),
	)
	return command
}

func newPointsAccountsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "accounts", Short: "积分账户"}
	var q string
	var page, pageSize int
	list := &cobra.Command{
		Use:   "list",
		Short: "列出积分账户（GET /api/apps/points/accounts）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(q) != "" {
				query.Set("q", strings.TrimSpace(q))
			}
			if page > 0 {
				query.Set("page", strconv.Itoa(page))
			}
			if pageSize > 0 {
				query.Set("pageSize", strconv.Itoa(pageSize))
			}
			path := "/api/apps/points/accounts"
			if encoded := query.Encode(); encoded != "" {
				path += "?" + encoded
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					item := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(item, "accountId"),
						tokenAPIField(item, "username"),
						tokenAPIField(item, "displayName"),
						tokenAPIField(item, "groupKey"),
						tokenAPIField(item, "balanceCents"),
						tokenAPIField(item, "transferredInCents"),
						tokenAPIField(item, "transferredOutCents"),
						tokenAPIField(item, "transactionCount"),
					})
				}
				return output.Table(a.Out,
					[]string{"ACCOUNT-ID", "USERNAME", "DISPLAY", "GROUP", "BALANCE-CENTS", "IN-CENTS", "OUT-CENTS", "TXNS"},
					rows)
			})
		},
	}
	list.Flags().StringVar(&q, "q", "", "搜索用户名/展示名/账号 id")
	list.Flags().IntVar(&page, "page", 0, "页码（默认 1）")
	list.Flags().IntVar(&pageSize, "page-size", 0, "每页数量（默认 20）")
	command.AddCommand(list)
	return command
}

func newPointsTransactionsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "transactions", Short: "积分流水"}
	var reason, accountID, q string
	var page, pageSize int
	list := &cobra.Command{
		Use:   "list",
		Short: "列出积分流水（GET /api/apps/points/transactions）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(reason) != "" {
				query.Set("reason", strings.TrimSpace(reason))
			}
			if strings.TrimSpace(accountID) != "" {
				query.Set("accountId", strings.TrimSpace(accountID))
			}
			if strings.TrimSpace(q) != "" {
				query.Set("q", strings.TrimSpace(q))
			}
			if page > 0 {
				query.Set("page", strconv.Itoa(page))
			}
			if pageSize > 0 {
				query.Set("pageSize", strconv.Itoa(pageSize))
			}
			path := "/api/apps/points/transactions"
			if encoded := query.Encode(); encoded != "" {
				path += "?" + encoded
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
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
						tokenAPIField(item, "accountUsername"),
						tokenAPIField(item, "counterpartyUsername"),
						tokenAPIField(item, "deltaCents"),
						tokenAPIField(item, "balanceAfterCents"),
						tokenAPIField(item, "reason"),
						tokenAPIField(item, "refId"),
						tokenAPIField(item, "memo"),
						tokenAPIField(item, "createdAt"),
					})
				}
				return output.Table(a.Out,
					[]string{"ID", "ACCOUNT", "COUNTERPARTY", "DELTA-CENTS", "BALANCE-AFTER", "REASON", "REF-ID", "MEMO", "CREATED-AT"},
					rows)
			})
		},
	}
	list.Flags().StringVar(&reason, "reason", "", "类型过滤：transfer | payment | recharge")
	list.Flags().StringVar(&accountID, "account-id", "", "账号 id 过滤")
	list.Flags().StringVar(&q, "q", "", "搜索用户名、对方或备注")
	list.Flags().IntVar(&page, "page", 0, "页码（默认 1）")
	list.Flags().IntVar(&pageSize, "page-size", 0, "每页数量（默认 20）")
	command.AddCommand(list)
	return command
}

func newPointsStatsCommand(a *App) *cobra.Command {
	var bucket, from, to string
	command := &cobra.Command{
		Use:   "stats",
		Short: "积分统计（GET /api/apps/points/stats；--bucket day 附按天序列）",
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
			path := "/api/apps/points/stats"
			if encoded := query.Encode(); encoded != "" {
				path += "?" + encoded
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				item := objectOf(value)
				rows := [][]string{
					{"ACCOUNTS-TOTAL", tokenAPIField(item, "accountsTotal")},
					{"ACCOUNTS-BOUND", tokenAPIField(item, "accountsBound")},
					{"TOTAL-POINTS-CENTS", tokenAPIField(item, "totalPointsCents")},
					{"TRANSFERRED-IN-CENTS", tokenAPIField(item, "transferredInCents")},
					{"TRANSFERRED-OUT-CENTS", tokenAPIField(item, "transferredOutCents")},
					{"TRANSACTIONS-TOTAL", tokenAPIField(item, "transactionsTotal")},
				}
				if err := output.Table(a.Out, []string{"METRIC", "VALUE"}, rows); err != nil {
					return err
				}
				series, _ := item["series"].([]any)
				if len(series) == 0 {
					return nil
				}
				seriesRows := make([][]string, 0, len(series))
				for _, raw := range series {
					day := objectOf(raw)
					seriesRows = append(seriesRows, []string{
						tokenAPIField(day, "day"),
						tokenAPIField(day, "count"),
						tokenAPIField(day, "inflowCents"),
						tokenAPIField(day, "outflowCents"),
					})
				}
				return output.Table(a.Out, []string{"DAY", "COUNT", "INFLOW-CENTS", "OUTFLOW-CENTS"}, seriesRows)
			})
		},
	}
	command.Flags().StringVar(&bucket, "bucket", "", "时间桶粒度（仅 day）：返回按 UTC 日分桶序列")
	command.Flags().StringVar(&from, "from", "", "开始时间（RFC3339，含）")
	command.Flags().StringVar(&to, "to", "", "结束时间（RFC3339，不含）")
	return command
}
