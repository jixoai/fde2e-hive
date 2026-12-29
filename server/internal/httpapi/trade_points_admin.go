// Admin points API (contract §4):
//
//	GET /api/apps/points/accounts?q=&page=&pageSize=
//	GET /api/apps/points/transactions?type=&status=&q=&page=&pageSize=
//	GET /api/apps/points/stats
//
// 仅管理员会话/管理员 CLI 令牌可调用；普通用户 403。
package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func init() { registerAPISlice("apps-points", registerPointsAdminOperations) }

func registerPointsAdminOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-points-accounts-list",
		Method:      http.MethodGet,
		Path:        "/api/apps/points/accounts",
		Summary:     "列出积分账户（管理员）",
		Description: "分页/搜索账号的积分（magpie_user_keys.balance_cents）、分组、交易公钥指纹、累计转入/转出与交易数。",
		Tags:        []string{"apps", "points"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.listPointsAccounts)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-points-transactions-list",
		Method:      http.MethodGet,
		Path:        "/api/apps/points/transactions",
		Summary:     "列出积分交易记录（管理员）",
		Description: "trade_intents 投影：按类型 transfer|payment、状态与关键词筛选，createdAt 倒序分页。",
		Tags:        []string{"apps", "points"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.listPointsTransactions)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-points-stats",
		Method:      http.MethodGet,
		Path:        "/api/apps/points/stats",
		Summary:     "积分总览统计（管理员）",
		Description: "账户数、已绑定数、积分总量、累计转入/转出、交易总数、pending 意图、已支付/已交付订单数。",
		Tags:        []string{"apps", "points"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.getPointsStats)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type pointsAccountDTO struct {
	AccountID           string    `json:"accountId"`
	Username            string    `json:"username"`
	DisplayName         string    `json:"displayName"`
	Role                string    `json:"role"`
	Status              string    `json:"status"`
	GroupKey            string    `json:"groupKey"`
	GroupName           string    `json:"groupName"`
	BalanceCents        int       `json:"balanceCents"`
	KeyRegistered       bool      `json:"keyRegistered"`
	KeyFingerprint      string    `json:"keyFingerprint"`
	TransferredInCents  int       `json:"transferredInCents"`
	TransferredOutCents int       `json:"transferredOutCents"`
	TransactionCount    int       `json:"transactionCount"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

type pointsAccountsListInput struct {
	Q        string `query:"q,omitempty" doc:"搜索用户名/展示名/账号 id"`
	Page     int    `query:"page,omitempty" doc:"页码（默认 1）"`
	PageSize int    `query:"pageSize,omitempty" doc:"每页数量（默认 20，上限 100）"`
}

type pointsAccountsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items    []pointsAccountDTO `json:"items"`
		Total    int                `json:"total"`
		Page     int                `json:"page"`
		PageSize int                `json:"pageSize"`
	}
}

type pointsTransactionDTO struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"`
	Status          string     `json:"status"`
	FromAccountID   string     `json:"fromAccountId"`
	FromUsername    string     `json:"fromUsername"`
	FromDisplayName string     `json:"fromDisplayName"`
	ToAccountID     string     `json:"toAccountId"`
	ToUsername      string     `json:"toUsername"`
	ToDisplayName   string     `json:"toDisplayName"`
	AmountCents     int        `json:"amountCents"`
	Memo            string     `json:"memo"`
	RefOrderID      string     `json:"refOrderId,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	CompletedAt     *time.Time `json:"completedAt,omitempty"`
	CancelledAt     *time.Time `json:"cancelledAt,omitempty"`
}

type pointsTransactionsListInput struct {
	Type     string `query:"type,omitempty" doc:"transfer | payment"`
	Status   string `query:"status,omitempty" doc:"pending | completed | cancelled | expired"`
	Q        string `query:"q,omitempty" doc:"搜索用户名或备注"`
	Page     int    `query:"page,omitempty" doc:"页码（默认 1）"`
	PageSize int    `query:"pageSize,omitempty" doc:"每页数量（默认 20，上限 100）"`
}

type pointsTransactionsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items    []pointsTransactionDTO `json:"items"`
		Total    int                    `json:"total"`
		Page     int                    `json:"page"`
		PageSize int                    `json:"pageSize"`
	}
}

type pointsStatsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		AccountsTotal       int `json:"accountsTotal"`
		AccountsBound       int `json:"accountsBound"`
		TotalPointsCents    int `json:"totalPointsCents"`
		TransferredInCents  int `json:"transferredInCents"`
		TransferredOutCents int `json:"transferredOutCents"`
		TransactionsTotal   int `json:"transactionsTotal"`
		PendingIntents      int `json:"pendingIntents"`
		OrdersPaid          int `json:"ordersPaid"`
		OrdersDelivered     int `json:"ordersDelivered"`
	}
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (a *api) listPointsAccounts(ctx context.Context, in *pointsAccountsListInput) (*pointsAccountsListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	page, pageSize, offset := normalizePage(in.Page, in.PageSize)
	q := strings.TrimSpace(in.Q)
	params := sqlcgen.ListPointsAccountsAdminParams{
		Q:        stringPtrIf(q),
		Offset:   int32(offset),
		PageSize: int32(pageSize),
	}
	rows, err := a.queries.ListPointsAccountsAdmin(ctx, params)
	if err != nil {
		return nil, internalError(a.logger, "points list accounts", err)
	}
	total, err := a.queries.CountPointsAccountsAdmin(ctx, stringPtrIf(q))
	if err != nil {
		return nil, internalError(a.logger, "points count accounts", err)
	}
	out := &pointsAccountsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]pointsAccountDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, pointsAccountDTO{
			AccountID:           row.AccountID,
			Username:            row.Username,
			DisplayName:         row.DisplayName,
			Role:                row.Role,
			Status:              row.Status,
			GroupKey:            row.GroupKey,
			GroupName:           row.GroupName,
			BalanceCents:        int(row.BalanceCents),
			KeyRegistered:       row.KeyRegistered,
			KeyFingerprint:      row.KeyFingerprint,
			TransferredInCents:  int(row.TransferredInCents),
			TransferredOutCents: int(row.TransferredOutCents),
			TransactionCount:    int(row.TransactionCount),
			UpdatedAt:           row.UpdatedAt.Time,
		})
	}
	out.Body.Total = int(total)
	out.Body.Page = page
	out.Body.PageSize = pageSize
	return out, nil
}

func (a *api) listPointsTransactions(ctx context.Context, in *pointsTransactionsListInput) (*pointsTransactionsListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	kind := strings.ToLower(strings.TrimSpace(in.Type))
	if kind != "" && kind != "transfer" && kind != "payment" {
		return nil, tradeValidationError("type 只能是 transfer 或 payment", "query.type")
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	switch status {
	case "", "pending", "completed", "cancelled", "expired":
	default:
		return nil, tradeValidationError("status 只能是 pending/completed/cancelled/expired", "query.status")
	}
	page, pageSize, offset := normalizePage(in.Page, in.PageSize)
	q := strings.TrimSpace(in.Q)
	params := sqlcgen.ListPointsTransactionsAdminParams{
		Kind:     stringPtrIf(kind),
		Status:   stringPtrIf(status),
		Q:        stringPtrIf(q),
		Offset:   int32(offset),
		PageSize: int32(pageSize),
	}
	rows, err := a.queries.ListPointsTransactionsAdmin(ctx, params)
	if err != nil {
		return nil, internalError(a.logger, "points list transactions", err)
	}
	total, err := a.queries.CountPointsTransactionsAdmin(ctx, sqlcgen.CountPointsTransactionsAdminParams{
		Kind:   stringPtrIf(kind),
		Status: stringPtrIf(status),
		Q:      stringPtrIf(q),
	})
	if err != nil {
		return nil, internalError(a.logger, "points count transactions", err)
	}
	out := &pointsTransactionsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]pointsTransactionDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, pointsTransactionDTO{
			ID:              row.ID,
			Kind:            row.Kind,
			Status:          row.Status,
			FromAccountID:   row.FromAccountID,
			FromUsername:    row.FromUsername,
			FromDisplayName: row.FromDisplayName,
			ToAccountID:     row.ToAccountID,
			ToUsername:      row.ToUsername,
			ToDisplayName:   row.ToDisplayName,
			AmountCents:     int(row.AmountCents),
			Memo:            row.Memo,
			RefOrderID:      row.RefOrderID,
			CreatedAt:       row.CreatedAt.Time,
			CompletedAt:     timePtr(row.CompletedAt),
			CancelledAt:     timePtr(row.CancelledAt),
		})
	}
	out.Body.Total = int(total)
	out.Body.Page = page
	out.Body.PageSize = pageSize
	return out, nil
}

func (a *api) getPointsStats(ctx context.Context, _ *struct{}) (*pointsStatsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	row, err := a.queries.GetPointsStats(ctx)
	if err != nil {
		return nil, internalError(a.logger, "points stats", err)
	}
	out := &pointsStatsOutput{CacheControl: "no-store"}
	out.Body.AccountsTotal = int(row.AccountsTotal)
	out.Body.AccountsBound = int(row.AccountsBound)
	out.Body.TotalPointsCents = int(row.TotalPointsCents)
	out.Body.TransferredInCents = int(row.TransferredInCents)
	out.Body.TransferredOutCents = int(row.TransferredOutCents)
	out.Body.TransactionsTotal = int(row.TransactionsTotal)
	out.Body.PendingIntents = int(row.PendingIntents)
	out.Body.OrdersPaid = int(row.OrdersPaid)
	out.Body.OrdersDelivered = int(row.OrdersDelivered)
	return out, nil
}
