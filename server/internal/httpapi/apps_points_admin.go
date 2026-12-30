// Admin points API (zero-storage comm, contract §2):
//
//	GET /api/apps/points/accounts?q=&page=&pageSize=
//	GET /api/apps/points/transactions?q=&accountId=&reason=&page=&pageSize=
//	GET /api/apps/points/stats
//
// 仅管理员会话/管理员 CLI 令牌可调用；普通用户 403。
// 数据源：accounts + magpie_user_keys + points_ledger（唯一写库；无 trade 表）。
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
		Description: "分页/搜索账号的积分（magpie_user_keys.balance_cents）、分组、累计转入/转出与交易数；不含任何 trade key 字段。",
		Tags:        []string{"apps", "points"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.listPointsAccounts)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-points-transactions-list",
		Method:      http.MethodGet,
		Path:        "/api/apps/points/transactions",
		Summary:     "列出积分流水（管理员）",
		Description: "points_ledger 投影 join accounts：字段含 accountId/accountUsername/accountDisplayName/deltaCents/balanceAfterCents/counterpartyAccountId/counterpartyUsername/reason/refId/memo/createdAt；可按 q（用户名/对方/备注）、accountId、reason 筛选，createdAt 倒序分页。",
		Tags:        []string{"apps", "points"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.listPointsTransactions)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-points-stats",
		Method:      http.MethodGet,
		Path:        "/api/apps/points/stats",
		Summary:     "积分总览统计（管理员）",
		Description: "账户数、已绑定数、积分总量、累计转入/转出、流水总数。",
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
	ID                    string    `json:"id"`
	AccountID             string    `json:"accountId"`
	AccountUsername       string    `json:"accountUsername"`
	AccountDisplayName    string    `json:"accountDisplayName"`
	DeltaCents            int       `json:"deltaCents"`
	BalanceAfterCents     int       `json:"balanceAfterCents"`
	CounterpartyAccountID string    `json:"counterpartyAccountId"`
	CounterpartyUsername  string    `json:"counterpartyUsername"`
	Reason                string    `json:"reason"`
	RefID                 string    `json:"refId"`
	Memo                  string    `json:"memo"`
	CreatedAt             time.Time `json:"createdAt"`
}

type pointsTransactionsListInput struct {
	Q         string `query:"q,omitempty" doc:"搜索用户名/展示名/对方用户名/备注"`
	AccountID string `query:"accountId,omitempty" doc:"按账号 id 过滤"`
	Reason    string `query:"reason,omitempty" doc:"按流水类型过滤：transfer | payment | recharge"`
	Page      int    `query:"page,omitempty" doc:"页码（默认 1）"`
	PageSize  int    `query:"pageSize,omitempty" doc:"每页数量（默认 20，上限 100）"`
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
	reason := strings.ToLower(strings.TrimSpace(in.Reason))
	switch reason {
	case "", "transfer", "payment", "recharge":
	default:
		return nil, pointsValidationError("reason 只能是 transfer/payment/recharge", "query.reason")
	}
	accountID := strings.ToLower(strings.TrimSpace(in.AccountID))
	if accountID != "" && !pointsIDPattern.MatchString(accountID) {
		return nil, pointsValidationError("accountId 必须是账号 id", "query.accountId")
	}
	page, pageSize, offset := normalizePage(in.Page, in.PageSize)
	q := strings.TrimSpace(in.Q)
	params := sqlcgen.ListPointsTransactionsAdminParams{
		AccountID: stringPtrIf(accountID),
		Reason:    stringPtrIf(reason),
		Q:         stringPtrIf(q),
		Offset:    int32(offset),
		PageSize:  int32(pageSize),
	}
	rows, err := a.queries.ListPointsTransactionsAdmin(ctx, params)
	if err != nil {
		return nil, internalError(a.logger, "points list transactions", err)
	}
	total, err := a.queries.CountPointsTransactionsAdmin(ctx, sqlcgen.CountPointsTransactionsAdminParams{
		AccountID: stringPtrIf(accountID),
		Reason:    stringPtrIf(reason),
		Q:         stringPtrIf(q),
	})
	if err != nil {
		return nil, internalError(a.logger, "points count transactions", err)
	}
	out := &pointsTransactionsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]pointsTransactionDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, pointsTransactionDTO{
			ID:                    row.ID,
			AccountID:             row.AccountID,
			AccountUsername:       row.AccountUsername,
			AccountDisplayName:    row.AccountDisplayName,
			DeltaCents:            int(row.DeltaCents),
			BalanceAfterCents:     int(row.BalanceAfterCents),
			CounterpartyAccountID: row.CounterpartyAccountID,
			CounterpartyUsername:  row.CounterpartyUsername,
			Reason:                row.Reason,
			RefID:                 row.RefID,
			Memo:                  row.Memo,
			CreatedAt:             row.CreatedAt.Time,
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
	return out, nil
}
