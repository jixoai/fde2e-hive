package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// List endpoints share one pagination contract with the console:
// {total, page, pageSize, items}. Keeping the normalization here means every
// slice clamps the same way instead of inventing its own limits.
const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// normalizePage clamps page/pageSize and returns the SQL offset.
func normalizePage(page, pageSize int) (p, size, offset int) {
	p = page
	if p < 1 {
		p = 1
	}
	size = pageSize
	if size < 1 {
		size = defaultPageSize
	}
	if size > maxPageSize {
		size = maxPageSize
	}
	return p, size, (p - 1) * size
}

// pageEnvelope is embedded by every list response.
type pageEnvelope struct {
	Total    int64 `json:"total" doc:"符合条件的总条数"`
	Page     int   `json:"page" doc:"当前页码（从 1 开始）"`
	PageSize int   `json:"pageSize" doc:"每页条数（默认 20，上限 100）"`
}

func newPageEnvelope(page, pageSize int, total int64) pageEnvelope {
	return pageEnvelope{Total: total, Page: page, PageSize: pageSize}
}

// requireSession returns the snapshot attached by sessionMiddleware. A missing
// snapshot means the middleware policy and the registration drifted; treat it
// as unauthenticated rather than panicking in a handler.
func requireSession(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, ok := SessionFromContext(ctx)
	if !ok {
		return session.Snapshot{}, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录").
			WithAction("请重新登录")
	}
	return snap, nil
}

// isAdmin is the single place that maps the stored role to the console's
// admin capability.
func isAdmin(snap session.Snapshot) bool { return snap.Account.Role == "admin" }

// requireAdmin resolves the caller and rejects non-admins.
func requireAdmin(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, err := requireSession(ctx)
	if err != nil {
		return snap, err
	}
	if !isAdmin(snap) {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要管理员权限").
			WithHint("当前账号是普通账号").WithAction("如需开通请联系管理员")
	}
	return snap, nil
}

// requireScope enforces an API-token scope on machine credentials. Browser
// sessions always pass: their authority comes from the capability model, not
// from a scope snapshot. Machine credentials that were issued a narrower
// whitelist are rejected before the handler touches data.
func requireScope(ctx context.Context, scope string) *apierr.Error {
	snap, err := requireSession(ctx)
	if err != nil {
		return err
	}
	if !snap.HasScope(scope) {
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此令牌没有该操作的权限").
			WithHint("令牌作用域为 " + strings.Join(snap.TokenScopes, ", ")).
			WithAction("请新建包含 " + scope + " 的令牌")
	}
	return nil
}

// resolveScope turns the console's all=1 flag into the effective account
// filter: admins may widen to every account, everyone else is pinned to their
// own account (and asking for all is a 403 rather than a silent downgrade).
func resolveScope(ctx context.Context, all bool) (accountID string, admin bool, err *apierr.Error) {
	snap, e := requireSession(ctx)
	if e != nil {
		return "", false, e
	}
	if all && !isAdmin(snap) {
		return "", false, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "不能查看其它账号的数据").
			WithHint("all=1 仅管理员可用").WithAction("请去掉 all 参数或联系管理员")
	}
	return snap.AccountID, isAdmin(snap), nil
}
