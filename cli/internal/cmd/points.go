package cmd

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Hive 积分管理（管理员）：账户积分、交易记录与统计。
// 对应操作：apps-points-accounts-list / apps-points-transactions-list / apps-points-stats。

func newPointsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "points",
		Short: "积分管理（账户积分 / 交易记录 / 统计，管理员）",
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
						tokenAPIField(item, "keyRegistered"),
						tokenAPIField(item, "keyFingerprint"),
						tokenAPIField(item, "transferredInCents"),
						tokenAPIField(item, "transferredOutCents"),
						tokenAPIField(item, "transactionCount"),
					})
				}
				return output.Table(a.Out,
					[]string{"ACCOUNT-ID", "USERNAME", "DISPLAY", "GROUP", "BALANCE-CENTS", "KEY", "FINGERPRINT", "IN-CENTS", "OUT-CENTS", "TXNS"},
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
	command := &cobra.Command{Use: "transactions", Short: "积分交易记录"}
	var kind, status, q string
	var page, pageSize int
	list := &cobra.Command{
		Use:   "list",
		Short: "列出积分交易记录（GET /api/apps/points/transactions）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(kind) != "" {
				query.Set("type", strings.TrimSpace(kind))
			}
			if strings.TrimSpace(status) != "" {
				query.Set("status", strings.TrimSpace(status))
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
						tokenAPIField(item, "kind"),
						tokenAPIField(item, "status"),
						tokenAPIField(item, "fromUsername"),
						tokenAPIField(item, "toUsername"),
						tokenAPIField(item, "amountCents"),
						tokenAPIField(item, "memo"),
						tokenAPIField(item, "createdAt"),
					})
				}
				return output.Table(a.Out,
					[]string{"ID", "KIND", "STATUS", "FROM", "TO", "AMOUNT-CENTS", "MEMO", "CREATED-AT"},
					rows)
			})
		},
	}
	list.Flags().StringVar(&kind, "type", "", "类型过滤：transfer | payment")
	list.Flags().StringVar(&status, "status", "", "状态过滤：pending | completed | cancelled | expired")
	list.Flags().StringVar(&q, "q", "", "搜索用户名或备注")
	list.Flags().IntVar(&page, "page", 0, "页码（默认 1）")
	list.Flags().IntVar(&pageSize, "page-size", 0, "每页数量（默认 20）")
	command.AddCommand(list)
	return command
}

func newPointsStatsCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "stats",
		Short: "积分统计（GET /api/apps/points/stats）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/apps/points/stats", nil)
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
					{"PENDING-INTENTS", tokenAPIField(item, "pendingIntents")},
					{"ORDERS-PAID", tokenAPIField(item, "ordersPaid")},
					{"ORDERS-DELIVERED", tokenAPIField(item, "ordersDelivered")},
				}
				return output.Table(a.Out, []string{"METRIC", "VALUE"}, rows)
			})
		},
	}
}
