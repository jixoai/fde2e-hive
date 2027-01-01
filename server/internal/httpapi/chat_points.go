// 积分账本 API（唯一写库；零存储通讯）：
//
//	GET  /api/chat/points/me
//	POST /api/chat/points/refresh
//	GET  /api/chat/users?q=
//	POST /api/chat/points/transfers
//	POST /api/chat/points/transfers/{id}/confirm
//	POST /api/chat/points/transfers/{id}/cancel
//	GET  /api/chat/points/intents
//	GET  /api/chat/points/ledger?limit=&cursor=
//
// pending 意图只存在进程内存（每账号唯一，TTL 10 分钟，进程重启即丢）；
// confirm 在单个事务内原子更新双方 magpie_user_keys.balance_cents（积分余额）
// + 写两条 points_ledger（含 memo）+ Magpie limit/off-key 同步（失败回滚）。
// balanceCents 即积分余额（可花费）；Magpie total cost 上限仅内部派生为
// balance + used 下发，不是用户概念；用量按需由 POST /api/chat/points/refresh 刷新。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	// pointsRefreshThrottle bounds on-demand Magpie usage refreshes per
	// account: a second request inside the window returns the DB cache
	// without calling Magpie.
	pointsRefreshThrottle = 2 * time.Second
	// pointsRefreshTimeout bounds one /v1/magpie/me upstream call.
	pointsRefreshTimeout = 10 * time.Second
)

func init() { registerAPISlice("chat-points", registerChatPointsOperations) }

func registerChatPointsOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-points-me",
		Method:      http.MethodGet,
		Path:        "/api/chat/points/me",
		Summary:     "当前账号积分信息",
		Description: "返回当前 chat 登录账号基础信息与积分（balanceCents=积分余额（可花费），usedCents=已使用，usageSyncedAt=用量同步时间；未绑定：余额 0、已用 0、usageSyncedAt null、normal 组），不含任何 trade key 字段。",
		Tags:        []string{"chat", "points"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.chatPointsMe)

	// hive-cli:ignore: chat.fde2e.com 浏览器站点的积分账本（转账/确认/流水）：交易密码与本地确认口令只在浏览器持有，CLI 不得代持确认
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-points-refresh",
		Method:      http.MethodPost,
		Path:        "/api/chat/points/refresh",
		Summary:     "按需刷新当前账号积分用量",
		Description: "用登录者本人专属 Magpie Key 调 Magpie /v1/magpie/me，取 limits[] 中 period=total（无则首个）的 cost（已用）与 costLeft（余额）换算为分写入 used_cents/usage_synced_at 与 balance_cents 并返回同结构 points DTO；每账号 2 秒内重复请求返回缓存不调上游；Magpie 未配置/无绑定 503、上游失败 502 且不改缓存。",
		Tags:        []string{"chat", "points"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 502, 503},
	}, a.chatPointsRefresh)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-users-search",
		Method:      http.MethodGet,
		Path:        "/api/chat/users",
		Summary:     "查询用户（只读 accounts）",
		Description: "按 username 前缀或 accountId 前缀查询（q 长度 1..64，最多 20 条），返回 {items:[{accountId,username,displayName}],total}。",
		Tags:        []string{"chat", "points"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatUsersSearch)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "chat-points-transfer-create",
		Method:        http.MethodPost,
		Path:          "/api/chat/points/transfers",
		Summary:       "创建积分转账",
		Description:   "请求 {toAccountId, amountCents, memo?, kind?:\"transfer\"|\"payment\", refId?, idempotencyKey}：校验对方存在/active/非本人、金额 1..100000000、memo ≤200 字、refId ≤128；每账号同时仅一笔 pending（进程内存），已有 pending 返回 409 E_TRADE_ACTIVE_PENDING（details.existingIntentId）；同 idempotencyKey 重复请求返回同一 intent。",
		Tags:          []string{"chat", "points"},
		Middlewares:   noStore,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatPointsTransferCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-points-transfer-confirm",
		Method:      http.MethodPost,
		Path:        "/api/chat/points/transfers/{id}/confirm",
		Summary:     "确认积分转账（原子结算）",
		Description: "仅发起方可确认 pending 未过期意图（无签名校验，交易密码由客户端本地校验）；过期 409 E_TRADE_INTENT_EXPIRED；非 pending 409 E_TRADE_INVALID_STATE；余额不足 400 E_INSUFFICIENT_POINTS；成功后按余额原子扣减发起方并增加收款方 balance_cents、写两条 points_ledger（balanceAfterCents=操作后余额，含 memo/refId）并同步 Magpie（内部派生 limit=余额+已用 与 on/off，失败回滚）。重复确认 409 不重复扣款。",
		Tags:        []string{"chat", "points"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 502, 503},
	}, a.chatPointsTransferConfirm)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-points-transfer-cancel",
		Method:      http.MethodPost,
		Path:        "/api/chat/points/transfers/{id}/cancel",
		Summary:     "取消 pending 积分转账",
		Description: "仅发起方可取消 pending 意图；非 pending 409 E_TRADE_INVALID_STATE；非本人/不存在 404。",
		Tags:        []string{"chat", "points"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatPointsTransferCancel)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-points-intents-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/points/intents",
		Summary:     "列出本人 pending 转账",
		Description: "返回当前账号进程内的 pending intent（仅本人，按 createdAt desc）。",
		Tags:        []string{"chat", "points"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.chatPointsIntentsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-points-ledger-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/points/ledger",
		Summary:     "当前账号积分流水",
		Description: "返回当前账号 points_ledger（按 createdAt desc，游标分页，limit 默认 20 上限 100），条目含 memo。",
		Tags:        []string{"chat", "points"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatPointsLedgerList)
}

// ---------------------------------------------------------------------------
// in-memory pending intent store
// ---------------------------------------------------------------------------

type pointsIntent struct {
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
	RefID           string     `json:"refId,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	CompletedAt     *time.Time `json:"completedAt,omitempty"`
	CancelledAt     *time.Time `json:"cancelledAt,omitempty"`
	ExpiresAt       time.Time  `json:"expiresAt"`
	idempotencyKey  string
}

const (
	// pointsIntentRetainPerAccount bounds completed/cancelled/expired records
	// kept per sender for idempotent replay and GET /intents visibility.
	pointsIntentRetainPerAccount = 64
	// Note: idemBy is bounded indirectly: each sender's idempotency keys are
	// removed together with their intent when the retention pass evicts it, so
	// idemBy never exceeds retained/pending intents per sender
	// (pointsIntentRetainPerAccount + 1).
	// pointsCleanupInterval throttles opportunistic global cleanup passes.
	pointsCleanupInterval = 30 * time.Second
)

type pointsIntentStore struct {
	mu          sync.Mutex
	byID        map[string]*pointsIntent
	pendingBy   map[string]string   // fromAccountID -> intent id
	idemBy      map[string]string   // fromAccountID + "\x00" + idempotencyKey -> intent id
	byAccount   map[string][]string // fromAccountID -> intent ids in creation order
	idemOrder   map[string][]string // fromAccountID -> idempotency keys in creation order
	lastCleanup time.Time
}

func (s *pointsIntentStore) sizes() (byID, idemBy int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.byID), len(s.idemBy)
}

func newPointsIntentStore() *pointsIntentStore {
	return &pointsIntentStore{
		byID:      map[string]*pointsIntent{},
		pendingBy: map[string]string{},
		idemBy:    map[string]string{},
		byAccount: map[string][]string{},
		idemOrder: map[string][]string{},
	}
}

func (s *pointsIntentStore) get(id string) (*pointsIntent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.byID[id]
	if !ok {
		return nil, false
	}
	cp := *it
	return &cp, true
}

func (s *pointsIntentStore) byIdempotency(fromID, key string) (*pointsIntent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.idemBy[fromID+"\x00"+key]
	if !ok {
		return nil, false
	}
	it, ok := s.byID[id]
	if !ok {
		return nil, false
	}
	cp := *it
	return &cp, true
}

func (s *pointsIntentStore) pruneExpiredLocked(now time.Time) {
	changed := false
	for id, it := range s.byID {
		if it.Status == "pending" && !it.ExpiresAt.After(now) {
			it.Status = "expired"
			changed = true
			if s.pendingBy[it.FromAccountID] == id {
				delete(s.pendingBy, it.FromAccountID)
			}
		}
	}
	if changed || len(s.byID) >= pointsPendingMaxSize || now.Sub(s.lastCleanup) >= pointsCleanupInterval {
		s.cleanupGlobalLocked(now)
	}
}

// deleteIntentLocked removes one record and its indexes (pendingBy/idemBy/
// account order lists).
func (s *pointsIntentStore) deleteIntentLocked(id string) {
	it, ok := s.byID[id]
	if !ok {
		return
	}
	delete(s.byID, id)
	if s.pendingBy[it.FromAccountID] == id {
		delete(s.pendingBy, it.FromAccountID)
	}
	key := it.FromAccountID + "\x00" + it.idempotencyKey
	if s.idemBy[key] == id {
		delete(s.idemBy, key)
	}
	s.removeOrderLocked(s.byAccount, it.FromAccountID, id)
	s.removeOrderLocked(s.idemOrder, it.FromAccountID, it.idempotencyKey)
}

func (s *pointsIntentStore) removeOrderLocked(order map[string][]string, owner, value string) {
	list := order[owner]
	for i, v := range list {
		if v == value {
			order[owner] = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(order[owner]) == 0 {
		delete(order, owner)
	}
}

// cleanupGlobalLocked is the process-wide sweep: non-pending records older
// than the recall window are dropped, every account is trimmed to
// pointsIntentRetainPerAccount non-pending records (oldest first), and any
// orphaned idempotency keys / order entries are removed. Deleting an intent
// also removes its idempotency key, so idemBy stays bounded by
// (retained + pending) intents per sender.
func (s *pointsIntentStore) cleanupGlobalLocked(now time.Time) {
	s.lastCleanup = now
	for id, it := range s.byID {
		if it.Status != "pending" && now.Sub(it.CreatedAt) > pointsIntentRecallTTL {
			s.deleteIntentLocked(id)
		}
	}
	s.trimAccountsLocked()
	// Defensive pass: if a record was removed by any other path, drop orphaned
	// idempotency keys and order entries.
	for key, id := range s.idemBy {
		if _, ok := s.byID[id]; !ok {
			delete(s.idemBy, key)
		}
	}
	for accountID, keys := range s.idemOrder {
		kept := keys[:0]
		for _, key := range keys {
			if id, ok := s.idemBy[key]; ok {
				if _, exists := s.byID[id]; exists {
					kept = append(kept, key)
				}
			}
		}
		if len(kept) == 0 {
			delete(s.idemOrder, accountID)
		} else {
			s.idemOrder[accountID] = kept
		}
	}
}

// cleanupAccountLocked enforces the per-sender retention limit for one account
// on every create, so a tight create/cancel loop cannot grow memory even
// between global sweeps.
func (s *pointsIntentStore) cleanupAccountLocked(accountID string) {
	ids := s.byAccount[accountID]
	if len(ids) <= pointsIntentRetainPerAccount {
		return
	}
	nonPending := make([]string, 0, len(ids))
	for _, id := range ids {
		if it, ok := s.byID[id]; ok && it.Status != "pending" {
			nonPending = append(nonPending, id)
		}
	}
	excess := len(nonPending) - pointsIntentRetainPerAccount
	for i := 0; i < excess; i++ {
		s.deleteIntentLocked(nonPending[i])
	}
}

func (s *pointsIntentStore) trimAccountsLocked() {
	for accountID, ids := range s.byAccount {
		nonPending := make([]string, 0, len(ids))
		for _, id := range ids {
			if it, ok := s.byID[id]; ok && it.Status != "pending" {
				nonPending = append(nonPending, id)
			}
		}
		excess := len(nonPending) - pointsIntentRetainPerAccount
		for i := 0; i < excess; i++ {
			s.deleteIntentLocked(nonPending[i])
		}
		if len(s.byAccount[accountID]) == 0 {
			delete(s.byAccount, accountID)
		}
	}
}

// create registers a pending intent. It returns the existing intent when the
// same idempotency key was already used, and E_TRADE_ACTIVE_PENDING when the
// sender still has another pending intent.
func (s *pointsIntentStore) create(it *pointsIntent) (*pointsIntent, *pointsIntent, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.pruneExpiredLocked(now)
	itKey := it.FromAccountID + "\x00" + it.idempotencyKey
	if id, ok := s.idemBy[itKey]; ok {
		if existing, ok := s.byID[id]; ok {
			cp := *existing
			return &cp, nil, "existing"
		}
		delete(s.idemBy, itKey)
	}
	if pendingID, ok := s.pendingBy[it.FromAccountID]; ok {
		if pending, ok := s.byID[pendingID]; ok && pending.Status == "pending" {
			cp := *pending
			return nil, &cp, "pending"
		}
		delete(s.pendingBy, it.FromAccountID)
	}
	cp := *it
	s.byID[it.ID] = &cp
	s.pendingBy[it.FromAccountID] = it.ID
	s.idemBy[itKey] = it.ID
	s.byAccount[it.FromAccountID] = append(s.byAccount[it.FromAccountID], it.ID)
	s.idemOrder[it.FromAccountID] = append(s.idemOrder[it.FromAccountID], it.idempotencyKey)
	s.cleanupAccountLocked(it.FromAccountID)
	out := *it
	return &out, nil, ""
}

func (s *pointsIntentStore) listPending(fromID string) []*pointsIntent {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneExpiredLocked(time.Now())
	out := make([]*pointsIntent, 0, 1)
	// Only the intent registered in pendingBy is exposed: after a failed
	// confirm restore the old record may still be pending in byID while a new
	// pending was created, and exposing both would allow two concurrent
	// confirmations.
	id, ok := s.pendingBy[fromID]
	if !ok {
		return out
	}
	it, ok := s.byID[id]
	if !ok || it.FromAccountID != fromID || it.Status != "pending" {
		return out
	}
	cp := *it
	out = append(out, &cp)
	return out
}

// isPendingOwner reports whether id is the sender's registered pending intent.
func (s *pointsIntentStore) isPendingOwner(fromID, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingBy[fromID] == id
}

// transitionPending applies a status change for a pending intent of fromID.
// Returns (intent, code): code "" ok, "notfound", "invalid".
func (s *pointsIntentStore) transitionPending(id, fromID, newStatus string, at time.Time) (*pointsIntent, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.byID[id]
	if !ok || it.FromAccountID != fromID {
		return nil, "notfound"
	}
	if it.Status != "pending" {
		return nil, "invalid"
	}
	it.Status = newStatus
	switch newStatus {
	case "completed":
		it.CompletedAt = &at
	case "cancelled":
		it.CancelledAt = &at
	}
	if s.pendingBy[fromID] == id {
		delete(s.pendingBy, fromID)
	}
	s.cleanupAccountLocked(fromID)
	cp := *it
	return &cp, ""
}

// rollbackTransition reverts a status change (used when the accompanying audit
// write fails and the API returns 500 so the caller can retry cleanly). The
// intent is restored to pending ONLY when no other intent owns pendingBy for
// this sender: otherwise restoring it would create a rogue pending that
// listPending hides but confirm could still settle (two confirmable intents).
func (s *pointsIntentStore) rollbackTransition(id, fromID, previousStatus string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.byID[id]
	if !ok || it.FromAccountID != fromID {
		return false
	}
	if _, busy := s.pendingBy[fromID]; busy && s.pendingBy[fromID] != id {
		return false
	}
	it.Status = previousStatus
	it.CompletedAt = nil
	it.CancelledAt = nil
	s.pendingBy[fromID] = it.ID
	return true
}

// rollbackCreate removes an intent whose create audit failed so no ghost
// pending remains after the 500 response.
func (s *pointsIntentStore) rollbackCreate(id, fromID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.byID[id]
	if !ok || it.FromAccountID != fromID || it.Status != "pending" {
		return
	}
	s.deleteIntentLocked(id)
}

// transitionCompletedBackToPending restores the in-memory pending state after
// a DB commit/audit failure so the client can retry. When a concurrent create
// already owns pendingBy for this sender, the old intent is NOT restored to
// pending (leaving it completed) and false is returned: two pending intents
// must never coexist.
func (s *pointsIntentStore) transitionCompletedBackToPending(before *pointsIntent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.byID[before.ID]
	if !ok || it.Status != "completed" {
		return false
	}
	if _, hasPending := s.pendingBy[it.FromAccountID]; hasPending {
		return false
	}
	it.Status = "pending"
	it.CompletedAt = nil
	s.pendingBy[it.FromAccountID] = it.ID
	return true
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type chatPointsMeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Account pointsAccountRefDTO `json:"account"`
		Points  pointsBalanceDTO    `json:"points"`
	}
}

type chatPointsRefreshInput struct {
	Body struct {
	} `json:"body,omitempty"`
}

// chatPointsRefreshOutput returns the same points DTO as GET /api/chat/points/me.
type chatPointsRefreshOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Account pointsAccountRefDTO `json:"account"`
		Points  pointsBalanceDTO    `json:"points"`
	}
}

type chatUsersSearchInput struct {
	Q string `query:"q" doc:"username 或 accountId 前缀（长度 1..64）"`
}

type chatUsersSearchOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []chatUserItemDTO `json:"items"`
		Total int               `json:"total"`
	}
}

type chatUserItemDTO struct {
	AccountID   string `json:"accountId"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type chatPointsTransferCreateInput struct {
	Body struct {
		ToAccountID    string `json:"toAccountId" doc:"收款方账号 id"`
		AmountCents    int    `json:"amountCents" doc:"金额（分），1..100000000"`
		Memo           string `json:"memo,omitempty" doc:"备注（≤200 字）"`
		Kind           string `json:"kind,omitempty" doc:"transfer（默认）| payment"`
		RefID          string `json:"refId,omitempty" doc:"外部引用（≤128 字）"`
		IdempotencyKey string `json:"idempotencyKey" doc:"幂等键（1..128）"`
	}
}

type chatPointsTransferCreateOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Intent pointsIntent `json:"intent"`
	}
}

type chatPointsTransferIDInput struct {
	ID string `path:"id" doc:"意图 id"`
}

type chatPointsTransferConfirmInput struct {
	ID   string `path:"id" doc:"意图 id"`
	Body struct {
	} `json:"body,omitempty"`
}

type chatPointsLedgerEntryDTO struct {
	ID                    string    `json:"id"`
	DeltaCents            int       `json:"deltaCents"`
	BalanceAfterCents     int       `json:"balanceAfterCents"`
	CounterpartyAccountID *string   `json:"counterpartyAccountId"`
	CounterpartyUsername  *string   `json:"counterpartyUsername"`
	Reason                string    `json:"reason"`
	RefID                 string    `json:"refId"`
	Memo                  string    `json:"memo"`
	CreatedAt             time.Time `json:"createdAt"`
}

type chatPointsTransferConfirmOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Intent pointsIntent `json:"intent"`
		Points struct {
			BalanceCents int `json:"balanceCents" doc:"确认后的积分余额（分；可花费）"`
			UsedCents    int `json:"usedCents" doc:"已使用积分（分）"`
		} `json:"points"`
		Ledger []chatPointsLedgerEntryDTO `json:"ledger"`
	}
}

type chatPointsTransferCancelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Intent pointsIntent `json:"intent"`
	}
}

type chatPointsIntentsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []pointsIntent `json:"items"`
	}
}

type chatPointsLedgerListInput struct {
	Limit  int    `query:"limit,omitempty" doc:"每页数量（默认 20，上限 100）"`
	Cursor string `query:"cursor,omitempty" doc:"游标（上一页 nextCursor）"`
}

type chatPointsLedgerListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items      []chatPointsLedgerEntryDTO `json:"items"`
		Total      int                        `json:"total"`
		NextCursor string                     `json:"nextCursor,omitempty"`
	}
}

func (a *api) pointsIntentTTL() time.Duration {
	if a != nil && a.cfg.CommIntentTTL > 0 {
		return a.cfg.CommIntentTTL
	}
	return pointsIntentTTL
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (a *api) chatPointsMe(ctx context.Context, _ *struct{}) (*chatPointsMeOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	points, _, loadErr := a.pointsBalanceForAccount(ctx, snap.AccountID)
	if loadErr != nil {
		return nil, loadErr
	}
	out := &chatPointsMeOutput{CacheControl: "no-store"}
	out.Body.Account = pointsSessionAccountDTO(snap)
	out.Body.Points = points
	return out, nil
}

// pointsBalanceForAccount builds the chat points DTO for one account from the
// cached magpie_user_keys row. Without a binding it returns the unbound
// default (unbound: balance=0, used=0, usageSyncedAt=null, group=normal).
func (a *api) pointsBalanceForAccount(ctx context.Context, accountID string) (pointsBalanceDTO, bool, *apierr.Error) {
	points := defaultPointsBalanceDTO()
	detail, err := a.queries.GetMagpieUserKeyDetailByAccount(ctx, accountID)
	switch {
	case err == nil:
		points.BalanceCents = int(detail.BalanceCents)
		points.UsedCents = int(detail.UsedCents)
		if detail.UsageSyncedAt.Valid {
			t := detail.UsageSyncedAt.Time
			points.UsageSyncedAt = &t
		}
		if key := strings.TrimSpace(detail.GroupKey); key != "" {
			points.GroupKey = key
		}
		if name := strings.TrimSpace(detail.GroupName); name != "" {
			points.GroupName = name
		}
		if detail.Concurrency > 0 {
			points.Concurrency = int(detail.Concurrency)
		}
		return points, true, nil
	case errors.Is(err, pgx.ErrNoRows):
		return points, false, nil
	default:
		return pointsBalanceDTO{}, false, internalError(a.logger, "points load magpie binding", err)
	}
}

// chatPointsRefresh implements POST /api/chat/points/refresh: it reads the
// caller's own Magpie key, calls Magpie /v1/magpie/me, parses the total
// limit's cost/costLeft into cents, persists the cache (fresh=true with the
// DB clock snapshot) and returns the same points DTO as /api/chat/points/me.
// Requests inside the per-account 2s throttle return the cached DB row
// without calling Magpie. Unconfigured/no binding -> 503; upstream failure ->
// 502 without touching the cache.
func (a *api) chatPointsRefresh(ctx context.Context, _ *chatPointsRefreshInput) (*chatPointsRefreshOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	accountID := snap.AccountID
	// Serialise the throttle check + upstream call + cache write per account so
	// two concurrent requests inside one 2s window cannot both hit Magpie.
	unlock := a.pointsRefreshLock.lock(accountID)
	defer unlock()

	detail, err := a.queries.GetMagpieUserKeyDetailByAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"尚未绑定积分账户").WithAction("请先打开 Chat 获取专属 Key 后再刷新积分")
	}
	if err != nil {
		return nil, internalError(a.logger, "points refresh load binding", err)
	}
	baseURL := strings.TrimSpace(detail.BaseUrl)
	if baseURL == "" || !detail.ServiceEnabled {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 服务尚未配置或已停用")
	}

	// Throttle: within 2s of the last successful refresh return the cache.
	now := a.pointsRefreshNowTime()
	a.pointsRefreshMu.Lock()
	if last, ok := a.pointsRefreshAt[accountID]; ok && now.Sub(last) < pointsRefreshThrottle {
		a.pointsRefreshMu.Unlock()
		return a.chatPointsRefreshOutputFromCache(ctx, snap)
	}
	a.pointsRefreshMu.Unlock()

	apiKey, openErr := a.magpieOpen(detail.MagpieKeySecretSealed, magpieUserKeyAAD(detail.AccountID, detail.ServiceID))
	if openErr != nil || strings.TrimSpace(apiKey) == "" {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal,
			"已绑定的 Magpie Key 无法解密").WithAction("请联系管理员重新绑定或轮换 Key")
	}
	// Capture the DB clock snapshot BEFORE calling Magpie: a write path that
	// commits while the upstream call is in flight stamps a newer updated_at and
	// must win the guarded cache update (rows=0 leaves the fresher row intact).
	snapshotAt, clockErr := a.queries.GetMagpieClockTime(ctx)
	if clockErr != nil {
		return nil, internalError(a.logger, "points refresh read db clock", clockErr)
	}
	client := magpie.NewGatewayOnlyWithTransport(baseURL, chatProbeTransport(baseURL))
	callCtx, cancel := context.WithTimeout(ctx, pointsRefreshTimeout)
	body, callErr := client.Me(callCtx, apiKey)
	cancel()
	if callErr != nil {
		return nil, magpieRefreshError(a, callErr)
	}
	usage, ok := magpieUsageFromMe(body)
	if !ok {
		// No usable total limit: keep the cache untouched; the upstream call
		// still counts against the 2s throttle so Magpie is never hammered.
		a.markPointsRefreshed(accountID, now)
		return a.chatPointsRefreshOutputFromCache(ctx, snap)
	}
	// Persist the fresh cache (used + costLeft-derived balance). Snapshot time
	// is captured from the DB clock BEFORE the upstream call so a concurrent
	// write path that bumped updated_at during the call wins the guard (rows=0
	// is fine; the DTO below re-reads the authoritative row).
	tx, txErr := a.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(a.logger, "points refresh begin tx", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	if persistErr := a.persistMagpieUsageCache(ctx, qtx, accountID, detail.MagpieKeyID, usage.usedCents, &usage.balanceCents, true, snapshotAt.Time); persistErr != nil {
		return nil, internalError(a.logger, "points refresh persist cache", persistErr)
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "points refresh commit", commitErr)
	}
	// Consume the throttle window only after the cache commit succeeds.
	a.markPointsRefreshed(accountID, now)

	points, _, loadErr := a.pointsBalanceForAccount(ctx, accountID)
	if loadErr != nil {
		return nil, loadErr
	}
	out := &chatPointsRefreshOutput{CacheControl: "no-store"}
	out.Body.Account = pointsSessionAccountDTO(snap)
	out.Body.Points = points
	return out, nil
}

// markPointsRefreshed records the successful refresh timestamp for accountID
// (consumes the 2s throttle window) and prunes entries older than the window
// so the map stays bounded by the accounts refreshed inside the last 2s.
func (a *api) markPointsRefreshed(accountID string, at time.Time) {
	a.pointsRefreshMu.Lock()
	if a.pointsRefreshAt == nil {
		a.pointsRefreshAt = map[string]time.Time{}
	}
	for id, ts := range a.pointsRefreshAt {
		if at.Sub(ts) >= pointsRefreshThrottle {
			delete(a.pointsRefreshAt, id)
		}
	}
	a.pointsRefreshAt[accountID] = at
	a.pointsRefreshMu.Unlock()
}

func (a *api) pointsRefreshNowTime() time.Time {
	if a.pointsRefreshNow != nil {
		return a.pointsRefreshNow()
	}
	return time.Now()
}

func (a *api) chatPointsRefreshOutputFromCache(ctx context.Context, snap session.Snapshot) (*chatPointsRefreshOutput, error) {
	points, _, loadErr := a.pointsBalanceForAccount(ctx, snap.AccountID)
	if loadErr != nil {
		return nil, loadErr
	}
	out := &chatPointsRefreshOutput{CacheControl: "no-store"}
	out.Body.Account = pointsSessionAccountDTO(snap)
	out.Body.Points = points
	return out, nil
}

// magpieRefreshError maps a Magpie /v1/magpie/me failure to the Hive error
// contract: upstream failures are 502, unconfigured/invalid is mapped to 503
// where appropriate; raw upstream bodies are never echoed.
func magpieRefreshError(a *api, err error) *apierr.Error {
	if errors.Is(err, magpie.ErrNotConfigured) {
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 服务尚未配置")
	}
	if a != nil {
		a.logger.Warn("points refresh magpie me failed", "error", err)
	}
	return apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
		"Magpie 用量刷新暂时不可用").
		WithHint("Magpie 上游返回异常或网络不可达").
		WithAction("请稍后重试；持续失败请检查 Magpie 服务配置")
}

// magpieUsageRound is the parsed wallet usage snapshot from Magpie /v1/magpie/me:
// usedCents = total-period cost, balanceCents = total-period costLeft (the
// spendable wallet balance, Hive's points semantics; falls back to
// costLimit - cost when the body omits costLeft).
type magpieUsageRound struct {
	usedCents    int
	balanceCents int
}

// magpieUsageFromMe parses a /v1/magpie/me JSON body and returns used cents
// (cost) and the spendable balance (costLeft) from the total-period limit
// (first limit when no period is "total"). ok=false when the body carries no
// limit with a positive costLimit, i.e. the key has no total-period limit to
// measure usage against (cache kept as-is).
func magpieUsageFromMe(body map[string]json.RawMessage) (out magpieUsageRound, ok bool) {
	raw, has := body["limits"]
	if !has {
		return magpieUsageRound{}, false
	}
	var limits []struct {
		Period    string   `json:"period"`
		Cost      float64  `json:"cost"`
		CostLimit float64  `json:"costLimit"`
		CostLeft  *float64 `json:"costLeft"`
	}
	if err := json.Unmarshal(raw, &limits); err != nil || len(limits) == 0 {
		return magpieUsageRound{}, false
	}
	picked := limits[0]
	for _, lim := range limits {
		if strings.EqualFold(strings.TrimSpace(lim.Period), "total") {
			picked = lim
			break
		}
	}
	// A positive costLimit means the total-period limit exists (same rule as
	// magpieUsedCacheFromKey); without one there is no total limit to read.
	if picked.CostLimit <= 0 {
		return magpieUsageRound{}, false
	}
	balance := picked.CostLimit - picked.Cost
	if picked.CostLeft != nil {
		balance = *picked.CostLeft
	}
	return magpieUsageRound{
		usedCents:    magpieRoundCents(picked.Cost),
		balanceCents: magpieRoundCents(balance),
	}, true
}

func (a *api) chatUsersSearch(ctx context.Context, in *chatUsersSearchInput) (*chatUsersSearchOutput, error) {
	if _, apiErr := a.chatRequireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	q := strings.TrimSpace(in.Q)
	if q == "" || utf8.RuneCountInString(q) > 64 {
		return nil, pointsValidationError("q 长度必须在 1 到 64 之间", "query.q")
	}
	rows, err := a.queries.SearchChatUsers(ctx, q)
	if err != nil {
		return nil, internalError(a.logger, "chat users search", err)
	}
	out := &chatUsersSearchOutput{CacheControl: "no-store"}
	out.Body.Items = make([]chatUserItemDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, chatUserItemDTO{
			AccountID: row.AccountID, Username: row.Username, DisplayName: row.DisplayName,
		})
	}
	out.Body.Total = len(out.Body.Items)
	return out, nil
}

func existingIntentError(intent *pointsIntent) *apierr.Error {
	return apierr.New(http.StatusConflict, apierr.CodeTradeActivePending,
		"已有未完成的交易，请先确认或取消后再发起新交易").
		WithHint("同一发起方同时只能存在一笔 pending 交易").
		WithDetails(apierr.Detail{Message: "existingIntentId=" + intent.ID, Location: "existingIntentId"}).
		WithDetailsObject(map[string]any{
			"existingIntentId": intent.ID,
			"existingIntent":   intent,
		})
}

func (a *api) chatPointsTransferCreate(ctx context.Context, in *chatPointsTransferCreateInput) (*chatPointsTransferCreateOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	fromID := snap.AccountID
	toID := strings.ToLower(strings.TrimSpace(in.Body.ToAccountID))
	amount := in.Body.AmountCents
	memo := strings.TrimSpace(in.Body.Memo)
	kind := strings.ToLower(strings.TrimSpace(in.Body.Kind))
	if kind == "" {
		kind = "transfer"
	}
	refID := strings.TrimSpace(in.Body.RefID)
	idemKey := strings.TrimSpace(in.Body.IdempotencyKey)

	if !pointsIDPattern.MatchString(toID) {
		return nil, pointsValidationError("toAccountId 必须是账号 id", "body.toAccountId")
	}
	if toID == fromID {
		return nil, pointsValidationError("不能向自己转账", "body.toAccountId")
	}
	if amount < 1 || amount > pointsMaxAmountCents {
		return nil, pointsValidationError("amountCents 必须在 1 到 100000000 之间", "body.amountCents")
	}
	if utf8.RuneCountInString(memo) > pointsMaxMemoRunes {
		return nil, pointsValidationError("memo 最长 200 字", "body.memo")
	}
	if utf8.RuneCountInString(refID) > pointsMaxRefIDRunes {
		return nil, pointsValidationError("refId 最长 128 字", "body.refId")
	}
	if kind != "transfer" && kind != "payment" {
		return nil, pointsValidationError("kind 只能是 transfer 或 payment", "body.kind")
	}
	if idemKey == "" || utf8.RuneCountInString(idemKey) > 128 {
		return nil, pointsValidationError("idempotencyKey 必填且最长 128 字符", "body.idempotencyKey")
	}

	// Idempotency first: the same key returns the same intent.
	if existing, ok := a.pointsIntents.byIdempotency(fromID, idemKey); ok {
		out := &chatPointsTransferCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
		out.Body.Intent = *existing
		return out, nil
	}

	toAccount, toErr := a.queries.GetAccountByID(ctx, toID)
	if errors.Is(toErr, pgx.ErrNoRows) {
		return nil, pointsValidationError("收款方账号不存在", "body.toAccountId")
	}
	if toErr != nil {
		return nil, internalError(a.logger, "points transfer load recipient", toErr)
	}
	if toAccount.Status != "active" {
		return nil, pointsValidationError("收款方账号不可用", "body.toAccountId")
	}

	now := time.Now().UTC()
	intent := &pointsIntent{
		ID:              randomUUIDv4(),
		Kind:            kind,
		Status:          "pending",
		FromAccountID:   fromID,
		FromUsername:    snap.Account.Username,
		FromDisplayName: snap.Account.DisplayName,
		ToAccountID:     toID,
		ToUsername:      toAccount.Username,
		ToDisplayName:   toAccount.DisplayName,
		AmountCents:     amount,
		Memo:            memo,
		RefID:           refID,
		CreatedAt:       now,
		ExpiresAt:       now.Add(a.pointsIntentTTL()),
		idempotencyKey:  idemKey,
	}
	created, pending, code := a.pointsIntents.create(intent)
	switch code {
	case "existing":
		out := &chatPointsTransferCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
		out.Body.Intent = *created
		return out, nil
	case "pending":
		return nil, existingIntentError(pending)
	}
	if err := a.pointsAudit(ctx, snap, "points.transfer.create", created.ID, map[string]any{
		"intentId":    created.ID,
		"kind":        created.Kind,
		"toAccountId": created.ToAccountID,
		"amountCents": created.AmountCents,
		"memoLen":     utf8.RuneCountInString(created.Memo),
	}); err != nil {
		a.pointsIntents.rollbackCreate(created.ID, fromID)
		return nil, internalError(a.logger, "points transfer audit", err)
	}
	out := &chatPointsTransferCreateOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Intent = *created
	return out, nil
}

func (a *api) chatPointsTransferConfirm(ctx context.Context, in *chatPointsTransferConfirmInput) (*chatPointsTransferConfirmOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	intentID := strings.ToLower(strings.TrimSpace(in.ID))
	if !pointsIDPattern.MatchString(intentID) {
		return nil, pointsNotFound("转账意图不存在")
	}
	intent, ok := a.pointsIntents.get(intentID)
	if !ok || intent.FromAccountID != snap.AccountID {
		return nil, pointsNotFound("转账意图不存在")
	}
	// Serialize settlement per involved accounts with the same advisory lock
	// keys used by Magpie binding/grant/rebind (sorted to avoid deadlocks).
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "points confirm begin tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	lockAccounts := []string{intent.FromAccountID, intent.ToAccountID}
	sort.Strings(lockAccounts)
	for _, accountID := range lockAccounts {
		if err := qtx.AcquireMagpieBindingLock(ctx, "magpie-binding:"+strings.ToLower(accountID)); err != nil {
			return nil, internalError(a.logger, "points confirm acquire lock", err)
		}
	}

	// Re-read the authoritative in-memory state under the locks.
	intent, ok = a.pointsIntents.get(intentID)
	if !ok || intent.FromAccountID != snap.AccountID {
		return nil, pointsNotFound("转账意图不存在")
	}
	// Expired is checked before invalid-state and before the pending-owner
	// guard: pruneExpiredLocked may already have flipped an expired pending
	// intent to status "expired" (via a prior list/create), and the contract
	// maps that case to E_TRADE_INTENT_EXPIRED regardless of call ordering or
	// whether a newer pending replaced it (P2-N15).
	expired := intent.Status == "expired" ||
		(intent.Status == "pending" && !intent.ExpiresAt.After(time.Now()))
	if expired {
		if intent.Status == "pending" {
			_, _ = a.pointsIntents.transitionPending(intent.ID, snap.AccountID, "expired", time.Now())
		}
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeIntentExpired, "转账已过期，请重新发起").
			WithAction("请发起一笔新的转账")
	}
	// Defense in depth: only the intent registered as the sender's single
	// pending may be confirmed (a rolled-back cancel can leave a record that
	// is pending in byID but not in pendingBy — it must not be settle-able
	// alongside the real pending).
	if intent.Status == "pending" && !a.pointsIntents.isPendingOwner(snap.AccountID, intentID) {
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "转账当前状态不可确认").
			WithHint("该转账已被新的 pending 转账取代")
	}
	if intent.Status != "pending" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "转账当前状态不可确认").
			WithHint("状态为 " + intent.Status + " 的转账不能再次确认").
			WithAction("如需新转账请发起一笔新的转账")
	}

	amount := int64(intent.AmountCents)
	fromDetail, fromErr := qtx.GetMagpieUserKeyDetailByAccount(ctx, intent.FromAccountID)
	if errors.Is(fromErr, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeInsufficientPoints, "积分不足，无法完成转账").
			WithDetails(apierr.Detail{Message: "发起方尚未绑定积分账户", Location: "intent"})
	}
	if fromErr != nil {
		return nil, internalError(a.logger, "points confirm load sender binding", fromErr)
	}
	toDetail, toErr := qtx.GetMagpieUserKeyDetailByAccount(ctx, intent.ToAccountID)
	if errors.Is(toErr, pgx.ErrNoRows) {
		return nil, pointsValidationError("收款方尚未绑定积分账户，无法完成结算", "intent")
	}
	if toErr != nil {
		return nil, internalError(a.logger, "points confirm load recipient binding", toErr)
	}
	gateway := &settlementGateway{clients: map[string]*magpie.Client{}}
	// Read the fresh gateway state (costLeft-derived balance + used) for both
	// sides before computing the new balances, so spend since the last sync is
	// reflected. Settlement is against the wallet balance (spendable points);
	// Magpie total cost limits are Hive-internal derived as balance + used.
	fromState, _, probeErr := a.settlementGatewayProbe(ctx, qtx, fromDetail, gateway)
	if probeErr != nil {
		_ = tx.Rollback(ctx)
		return nil, probeErr
	}
	toState, _, probeErr := a.settlementGatewayProbe(ctx, qtx, toDetail, gateway)
	if probeErr != nil {
		_ = tx.Rollback(ctx)
		return nil, probeErr
	}
	fromAvail := int64(fromState.balance)
	if fromAvail < amount {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeInsufficientPoints, "积分不足，无法完成转账").
			WithHint("发起方余额小于转账金额").
			WithDetails(apierr.Detail{
				Message:  "balanceCents=" + itoa64(fromAvail) + " < amountCents=" + itoa64(amount),
				Location: "intent.amountCents",
			})
	}
	newFrom := fromAvail - amount
	newTo := int64(toState.balance) + amount
	if newTo > pointsMaxAmountCents {
		return nil, pointsConflict("收款方余额超出单账号最大记账值", apierr.CodePointsBalanceTooLarge).
			WithHint("单账号积分余额最大为 100000000 分（$1,000,000.00）")
	}

	// Apply the derived Magpie limits first while holding the locks: failure
	// rolls back gateway to prior state and the DB transaction, leaving the
	// intent pending.
	if syncErr := a.settlementGatewaySync(ctx, qtx, fromDetail, fromState, int(newFrom), gateway); syncErr != nil {
		_ = tx.Rollback(ctx)
		a.settlementGatewayRollback(ctx, gateway)
		return nil, syncErr
	}
	if syncErr := a.settlementGatewaySync(ctx, qtx, toDetail, toState, int(newTo), gateway); syncErr != nil {
		_ = tx.Rollback(ctx)
		a.settlementGatewayRollback(ctx, gateway)
		return nil, syncErr
	}
	failAfterGateway := func(msg string, failure error) (*chatPointsTransferConfirmOutput, error) {
		_ = tx.Rollback(ctx)
		a.settlementGatewayRollback(ctx, gateway)
		return nil, internalError(a.logger, msg, failure)
	}

	if _, err := qtx.UpdateMagpieUserBalance(ctx, sqlcgen.UpdateMagpieUserBalanceParams{
		BalanceCents: int32(newFrom), AccountID: intent.FromAccountID,
	}); err != nil {
		return failAfterGateway("points confirm update sender balance", err)
	}
	if _, err := qtx.UpdateMagpieUserBalance(ctx, sqlcgen.UpdateMagpieUserBalanceParams{
		BalanceCents: int32(newTo), AccountID: intent.ToAccountID,
	}); err != nil {
		return failAfterGateway("points confirm update recipient balance", err)
	}
	fromBalanceAfter := int(newFrom)
	toBalanceAfter := int(newTo)
	reason := intent.Kind
	toCounter := intent.ToAccountID
	fromCounter := intent.FromAccountID
	refID := intent.ID
	if intent.RefID != "" {
		refID = intent.RefID
	}
	fromLedger, err := qtx.InsertPointsLedger(ctx, sqlcgen.InsertPointsLedgerParams{
		ID:                    randomUUIDv4(),
		AccountID:             intent.FromAccountID,
		DeltaCents:            int32(-amount),
		BalanceAfterCents:     int32(fromBalanceAfter),
		CounterpartyAccountID: &toCounter,
		CounterpartyUsername:  intent.ToUsername,
		Reason:                reason,
		RefID:                 refID,
		Memo:                  intent.Memo,
	})
	if err != nil {
		return failAfterGateway("points confirm insert sender ledger", err)
	}
	_, err = qtx.InsertPointsLedger(ctx, sqlcgen.InsertPointsLedgerParams{
		ID:                    randomUUIDv4(),
		AccountID:             intent.ToAccountID,
		DeltaCents:            int32(amount),
		BalanceAfterCents:     int32(toBalanceAfter),
		CounterpartyAccountID: &fromCounter,
		CounterpartyUsername:  intent.FromUsername,
		Reason:                reason,
		RefID:                 refID,
		Memo:                  intent.Memo,
	})
	if err != nil {
		return failAfterGateway("points confirm insert recipient ledger", err)
	}

	// Mark completed in memory BEFORE committing the DB: a concurrent confirm
	// sees a non-pending intent and cannot double-debit.
	completed, code := a.pointsIntents.transitionPending(intent.ID, snap.AccountID, "completed", time.Now().UTC())
	if code != "" {
		// The in-memory state changed between checks (concurrent confirm or
		// cancel): roll back the DB transaction and gateway.
		_ = tx.Rollback(ctx)
		a.settlementGatewayRollback(ctx, gateway)
		if code == "notfound" {
			return nil, pointsNotFound("转账意图不存在")
		}
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "转账当前状态不可确认")
	}

	auditMeta := map[string]any{
		"intentId":              intent.ID,
		"kind":                  intent.Kind,
		"fromAccountId":         intent.FromAccountID,
		"toAccountId":           intent.ToAccountID,
		"amountCents":           int(amount),
		"fromBalanceAfterCents": fromBalanceAfter,
		"toBalanceAfterCents":   toBalanceAfter,
		"memoLen":               utf8.RuneCountInString(intent.Memo),
	}
	meta := requestMetaFrom(ctx)
	accountID := snap.AccountID
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &accountID,
		ActorName:  snap.Account.Username,
		EventType:  "points.transfer.confirm",
		TargetKind: "account",
		TargetID:   &intent.ID,
		Summary:    audit.Summary("points.transfer.confirm", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta:       auditMeta,
	}); err != nil {
		// Restore the in-memory intent to pending on audit failure. If a
		// concurrent create already claimed pendingBy, the intent stays
		// completed and the caller gets the error (never two pending intents).
		restored := a.pointsIntents.transitionCompletedBackToPending(intent)
		if !restored {
			a.logger.Error("points confirm rollback: another pending intent already exists", "intentId", intent.ID)
		}
		return failAfterGateway("points confirm audit", err)
	}
	if err := tx.Commit(ctx); err != nil {
		if !a.pointsIntents.transitionCompletedBackToPending(intent) {
			a.logger.Error("points confirm commit rollback: another pending intent already exists", "intentId", intent.ID)
		}
		a.settlementGatewayRollback(ctx, gateway)
		return nil, internalError(a.logger, "points confirm commit", err)
	}

	out := &chatPointsTransferConfirmOutput{CacheControl: "no-store"}
	out.Body.Intent = *completed
	out.Body.Points.BalanceCents = fromBalanceAfter
	out.Body.Points.UsedCents = int(fromState.used)
	out.Body.Ledger = []chatPointsLedgerEntryDTO{chatLedgerEntryFromInsert(fromLedger)}
	return out, nil
}

func chatLedgerEntryFromInsert(row sqlcgen.InsertPointsLedgerRow) chatPointsLedgerEntryDTO {
	entry := chatPointsLedgerEntryDTO{
		ID:                row.ID,
		DeltaCents:        int(row.DeltaCents),
		BalanceAfterCents: int(row.BalanceAfterCents),
		Reason:            row.Reason,
		RefID:             row.RefID,
		Memo:              row.Memo,
		CreatedAt:         row.CreatedAt.Time,
	}
	if row.CounterpartyAccountID != "" {
		cp := row.CounterpartyAccountID
		entry.CounterpartyAccountID = &cp
	}
	if row.CounterpartyUsername != "" {
		cp := row.CounterpartyUsername
		entry.CounterpartyUsername = &cp
	}
	return entry
}

func chatLedgerEntryFromRow(row sqlcgen.ListPointsLedgerForAccountRow) chatPointsLedgerEntryDTO {
	entry := chatPointsLedgerEntryDTO{
		ID:                row.ID,
		DeltaCents:        int(row.DeltaCents),
		BalanceAfterCents: int(row.BalanceAfterCents),
		Reason:            row.Reason,
		RefID:             row.RefID,
		Memo:              row.Memo,
		CreatedAt:         row.CreatedAt.Time,
	}
	if row.CounterpartyAccountID != "" {
		cp := row.CounterpartyAccountID
		entry.CounterpartyAccountID = &cp
	}
	if row.CounterpartyUsername != "" {
		cp := row.CounterpartyUsername
		entry.CounterpartyUsername = &cp
	}
	return entry
}

func (a *api) chatPointsTransferCancel(ctx context.Context, in *chatPointsTransferIDInput) (*chatPointsTransferCancelOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	intentID := strings.ToLower(strings.TrimSpace(in.ID))
	if !pointsIDPattern.MatchString(intentID) {
		return nil, pointsNotFound("转账意图不存在")
	}
	// Expired pending intents are reported as expired (not invalid-state), and
	// only a pending intent can be cancelled.
	prev, ok := a.pointsIntents.get(intentID)
	if !ok || prev.FromAccountID != snap.AccountID {
		return nil, pointsNotFound("转账意图不存在")
	}
	if prev.Status == "expired" || (prev.Status == "pending" && !prev.ExpiresAt.After(time.Now())) {
		if prev.Status == "pending" {
			_, _ = a.pointsIntents.transitionPending(intentID, snap.AccountID, "expired", time.Now().UTC())
		}
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeIntentExpired, "转账已过期，请重新发起").
			WithAction("请发起一笔新的转账")
	}
	cancelled, code := a.pointsIntents.transitionPending(intentID, snap.AccountID, "cancelled", time.Now().UTC())
	switch code {
	case "notfound":
		return nil, pointsNotFound("转账意图不存在")
	case "invalid":
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "转账当前状态不可取消").
			WithHint("仅 pending 状态可以取消")
	}
	if err := a.pointsAudit(ctx, snap, "points.transfer.cancel", intentID, map[string]any{
		"intentId": intentID,
		"kind":     cancelled.Kind,
	}); err != nil {
		// The audit write failed and the caller sees 500: put the intent back
		// to pending so a retry of cancel succeeds instead of returning 409.
		// If a concurrent create already claimed pendingBy, the intent stays
		// cancelled (two pending intents must never coexist).
		if !a.pointsIntents.rollbackTransition(intentID, snap.AccountID, "pending") {
			a.logger.Error("points cancel rollback refused: another pending intent owns pendingBy", "intentId", intentID)
		}
		return nil, internalError(a.logger, "points cancel audit", err)
	}
	out := &chatPointsTransferCancelOutput{CacheControl: "no-store"}
	out.Body.Intent = *cancelled
	return out, nil
}

func (a *api) chatPointsIntentsList(ctx context.Context, _ *struct{}) (*chatPointsIntentsListOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	items := a.pointsIntents.listPending(snap.AccountID)
	out := &chatPointsIntentsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]pointsIntent, 0, len(items))
	for _, item := range items {
		out.Body.Items = append(out.Body.Items, *item)
	}
	return out, nil
}

func (a *api) chatPointsLedgerList(ctx context.Context, in *chatPointsLedgerListInput) (*chatPointsLedgerListOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	limit := pointsClampLimit(in.Limit)
	cursorAt, cursorID, cursorErr := pointsDecodeCursor(in.Cursor)
	if cursorErr != nil {
		return nil, cursorErr
	}
	rows, err := a.queries.ListPointsLedgerForAccount(ctx, sqlcgen.ListPointsLedgerForAccountParams{
		AccountID:       snap.AccountID,
		CursorCreatedAt: cursorAt,
		CursorID:        cursorID,
		Limit:           int32(limit),
	})
	if err != nil {
		return nil, internalError(a.logger, "points list ledger", err)
	}
	total, err := a.queries.CountPointsLedgerForAccount(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "points count ledger", err)
	}
	out := &chatPointsLedgerListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]chatPointsLedgerEntryDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, chatLedgerEntryFromRow(row))
	}
	out.Body.Total = int(total)
	if len(rows) == limit {
		last := rows[len(rows)-1]
		out.Body.NextCursor = pointsEncodeCursor(last.CreatedAt.Time, last.ID)
	}
	return out, nil
}

func (a *api) pointsAudit(ctx context.Context, snap session.Snapshot, eventType, targetID string, meta map[string]any) error {
	if a.pointsAuditHook != nil {
		return a.pointsAuditHook(ctx, eventType, targetID)
	}
	rm := requestMetaFrom(ctx)
	accountID := snap.AccountID
	return audit.Insert(ctx, a.queries, audit.Event{
		AccountID:  &accountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		TargetKind: "account",
		TargetID:   stringPtrIf(targetID),
		Summary:    audit.Summary(eventType, ""),
		Severity:   audit.SeverityInfo,
		IP:         rm.IP,
		UserAgent:  rm.UserAgent,
		Meta:       meta,
	})
}
