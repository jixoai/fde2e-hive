package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/edge/webrtc"
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type webrtcIceServerDTO struct {
	URLs       []string `json:"urls" doc:"ICE 服务器地址（STUN 与 TURN）"`
	Username   string   `json:"username,omitempty" doc:"TURN 用户名（长有效期 REST 凭据）"`
	Credential string   `json:"credential,omitempty" doc:"TURN 凭证（base64 HMAC-SHA1，只经响应返回）"`
}

type webrtcQuotaDTO struct {
	Used            int64 `json:"used" doc:"今日（UTC）已签发数"`
	Limit           int   `json:"limit" doc:"今日额度上限（0 表示不限）"`
	ConcurrentUsed  int64 `json:"concurrentUsed" doc:"当前有效凭据数"`
	ConcurrentLimit int   `json:"concurrentLimit" doc:"并发额度上限（0 表示不限；分配并发由数据面执行）"`

	BandwidthKbps        int   `json:"bandwidthKbps" doc:"本账号 TURN 预留带宽（kbps）"`
	AccountBandwidthKbps int   `json:"accountBandwidthKbps" doc:"账号带宽总额度（kbps）"`
	AllocatedKbps        int64 `json:"allocatedKbps" doc:"已分配给生效接入点的带宽（kbps）"`
	AvailableKbps        int64 `json:"availableKbps" doc:"剩余可分配带宽（kbps）"`
	ActiveCredentials    int   `json:"activeCredentials" doc:"当前未吊销的有效凭据数"`
}

type webrtcIceResponse struct {
	IceServers []webrtcIceServerDTO `json:"iceServers" doc:"ICE 服务器列表（STUN 在前，TURN 在后）"`
	TTL        int64                `json:"ttl" doc:"凭据剩余有效秒数（默认到 2100 年）"`
	ExpiresAt  time.Time            `json:"expiresAt" doc:"绝对到期时间（客户端倒计时以它为准）"`
	Mode       string               `json:"mode" enum:"long,short" doc:"long＝默认长期有效；short＝旧兼容短 TTL"`
	Quota      webrtcQuotaDTO       `json:"quota" doc:"配额与带宽快照"`
}

type webrtcCredentialSummaryDTO struct {
	Username  string     `json:"username" doc:"当前有效 TURN 用户名（不含密码）"`
	ExpiresAt *time.Time `json:"expiresAt" doc:"凭据到期时间（null＝永不过期）"`
	CreatedAt *time.Time `json:"createdAt" doc:"签发时间"`
}

type webrtcUsageResponse struct {
	Used            int64 `json:"used" doc:"今日（UTC）已签发数"`
	Limit           int   `json:"limit" doc:"今日额度上限（0 表示不限）"`
	ConcurrentUsed  int64 `json:"concurrentUsed" doc:"当前有效凭据数"`
	ConcurrentLimit int   `json:"concurrentLimit" doc:"并发额度上限（0 表示不限）"`

	BandwidthKbps        int   `json:"bandwidthKbps" doc:"本账号 TURN 预留带宽（kbps）"`
	AccountBandwidthKbps int   `json:"accountBandwidthKbps" doc:"账号带宽总额度（kbps）"`
	AllocatedKbps        int64 `json:"allocatedKbps" doc:"已分配给生效接入点的带宽（kbps）"`
	AvailableKbps        int64 `json:"availableKbps" doc:"剩余可分配带宽（kbps）"`
	ActiveCredentials    int   `json:"activeCredentials" doc:"当前未吊销的有效凭据数"`

	ActiveCredential *webrtcCredentialSummaryDTO `json:"activeCredential,omitempty" doc:"当前有效凭据概况（永不含密码）"`
}

type webrtcRevokeResponse struct {
	OK      bool  `json:"ok" doc:"请求已处理"`
	Revoked int64 `json:"revoked" doc:"本次吊销的凭据数（0＝此前已无有效凭据）"`
}

type webrtcRevokeOutput struct {
	CacheControl string `header:"Cache-Control" doc:"凭据状态响应禁止缓存"`
	Body         webrtcRevokeResponse
}

type webrtcIceOutput struct {
	CacheControl string `header:"Cache-Control" doc:"凭证响应禁止缓存"`
	Body         webrtcIceResponse
}

type webrtcUsageOutput struct {
	CacheControl string `header:"Cache-Control" doc:"配额响应禁止缓存"`
	Body         webrtcUsageResponse
}

type webrtcIceInput struct {
	SecFetchSite string `header:"Sec-Fetch-Site" doc:"跨源请求防护"`
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

// webrtcIce issues the account's long-lived TURN credential (default expiry
// 2100-01-01) and consumes one daily issuance unit. The credential is
// persisted in turn_credentials (password hash only); the response is the only
// place the derived password appears.
func (r *resourcesAPI) webrtcIce(ctx context.Context, in *webrtcIceInput) (out *webrtcIceOutput, err error) {
	defer func() {
		if err != nil {
			err = huma.ErrorWithHeaders(err, http.Header{"Cache-Control": {"no-store"}})
		}
	}()
	if err := requireScope(ctx, "turn:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	// This GET has side effects (burns quota), so a cross-site browser request
	// must not be able to trigger it via top-level navigation.
	if strings.EqualFold(strings.TrimSpace(in.SecFetchSite), "cross-site") {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeOriginForbidden, "跨源请求被拒绝")
	}
	if strings.TrimSpace(r.cfg.TurnSecret) == "" {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"TURN 服务未配置（TURN_SECRET），请联系管理员").
			WithAction("请联系管理员配置 TURN_SECRET")
	}

	now := time.Now()
	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin webrtc credential transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	// Serialise issuance per account: the row lock covers daily quota,
	// credential reuse/creation and the bandwidth reservation read.
	account, lockErr := qtx.LockTurnAccount(ctx, snap.AccountID)
	if errors.Is(lockErr, pgx.ErrNoRows) {
		return nil, notFoundError("账号不存在")
	}
	if lockErr != nil {
		return nil, internalError(r.api.logger, "lock turn account", lockErr)
	}
	if account.Status != "active" {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeAccountBanned,
			"该账号已被封禁，无法领取 TURN 凭证").
			WithHint("账号状态为 " + account.Status).
			WithAction("请联系管理员处理账号状态")
	}
	if err := r.ensureTurnBandwidth(ctx, qtx, snap.AccountID, account); err != nil {
		return nil, err
	}

	quotaWindow := utcDayWindow(now)
	usedToday, usedErr := qtx.GetTurnDailyUsed(ctx, sqlcgen.GetTurnDailyUsedParams{
		AccountID:   snap.AccountID,
		QuotaWindow: quotaWindow,
	})
	if usedErr != nil {
		return nil, internalError(r.api.logger, "read turn daily usage", usedErr)
	}
	if r.cfg.TurnDailyLimit > 0 && int(usedToday) >= r.cfg.TurnDailyLimit {
		retryAfter := int(time.Until(nextUTCMidnight(now)).Seconds())
		if retryAfter < 1 {
			retryAfter = 60
		}
		return nil, huma.ErrorWithHeaders(
			apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "今日 TURN 凭证签发额度已用尽").
				WithHint(fmt.Sprintf("今日已签发 %d/%d", usedToday, r.cfg.TurnDailyLimit)).
				WithAction("请等待额度窗口滚动（UTC 零点）后重试"),
			http.Header{"Retry-After": {fmt.Sprintf("%d", retryAfter)}},
		)
	}
	dailyUsed, leaseErr := qtx.UpsertTurnDailyLease(ctx, sqlcgen.UpsertTurnDailyLeaseParams{
		AccountID:   snap.AccountID,
		QuotaWindow: quotaWindow,
		ExpiresAt:   pgtype.Timestamptz{Time: nextUTCMidnight(now), Valid: true},
	})
	if leaseErr != nil {
		return nil, internalError(r.api.logger, "upsert turn daily lease", leaseErr)
	}

	reused := false
	credential, credErr := qtx.GetActiveTurnCredential(ctx, snap.AccountID)
	if credErr != nil && !errors.Is(credErr, pgx.ErrNoRows) {
		return nil, internalError(r.api.logger, "read active turn credential", credErr)
	}
	var username, password string
	var expiresAt time.Time
	if credErr == nil {
		reused = true
		username = credential.Username
		password = webrtc.Password(r.cfg.TurnSecret, username)
		if credential.ExpiresAt.Valid {
			expiresAt = credential.ExpiresAt.Time
		} else {
			expiresAt = webrtc.LongCredentialExpiry
		}
	}
	longMode := r.cfg.TurnTTLSeconds == 0
	// Upgrade an old short-lived row to the product default on first use.
	if reused && longMode && expiresAt.Before(webrtc.LongCredentialExpiry) {
		if _, revokeErr := qtx.RevokeAccountTurnCredentials(ctx, snap.AccountID); revokeErr != nil {
			return nil, internalError(r.api.logger, "revoke legacy turn credential", revokeErr)
		}
		reused = false
		username, password, expiresAt = "", "", time.Time{}
	}
	if !reused {
		minted, mintErr := r.mintTURNCredential(snap.AccountID, now)
		if mintErr != nil {
			return nil, mintErr
		}
		username, password, expiresAt = minted.username, minted.password, minted.expiresAt
		hash := webrtc.PasswordHash(password)
		if _, insertErr := qtx.InsertTurnCredential(ctx, sqlcgen.InsertTurnCredentialParams{
			AccountID:    snap.AccountID,
			Username:     username,
			PasswordHash: &hash,
			ExpiresAt:    pgtype.Timestamptz{Time: expiresAt, Valid: true},
		}); insertErr != nil {
			if constraint, isUnique := uniqueViolation(insertErr); isUnique &&
				constraint == "turn_credentials_active_account_uq" {
				return nil, conflictError("TURN 凭证正在被并发签发，请重试")
			}
			return nil, internalError(r.api.logger, "insert turn credential", insertErr)
		}
	}

	quota, quotaErr := r.turnQuotaSnapshot(ctx, qtx, snap.AccountID, now)
	if quotaErr != nil {
		return nil, internalError(r.api.logger, "read turn quota snapshot", quotaErr)
	}

	mode := "short"
	if expiresAt.Unix() >= webrtc.LongCredentialExpiryUnix {
		mode = "long"
	}
	ttl := expiresAt.Unix() - now.Unix()
	if ttl < 0 {
		ttl = 0
	}
	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "webrtc.credential.issue",
		TargetKind: "account",
		TargetID:   &snap.AccountID,
		Summary:    audit.Summary("webrtc.credential.issue", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"username":      username,
			"expiresAt":     expiresAt.Format(time.RFC3339),
			"ttlSeconds":    ttl,
			"mode":          mode,
			"reused":        reused,
			"dailyUsed":     dailyUsed,
			"dailyLimit":    r.cfg.TurnDailyLimit,
			"bandwidthKbps": quota.BandwidthKbps,
			"activeCount":   quota.ActiveCredentials,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit turn credential issue", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit webrtc credential transaction", err)
	}

	servers := webrtc.BuildIceServers(r.cfg.TurnSTUNURL, r.cfg.TurnHost, r.cfg.TurnPort, username, password)
	iceServers := make([]webrtcIceServerDTO, 0, len(servers))
	for _, server := range servers {
		iceServers = append(iceServers, webrtcIceServerDTO{
			URLs:       server.URLs,
			Username:   server.Username,
			Credential: server.Credential,
		})
	}

	return &webrtcIceOutput{
		CacheControl: "no-store",
		Body: webrtcIceResponse{
			IceServers: iceServers,
			TTL:        ttl,
			ExpiresAt:  expiresAt.UTC(),
			Mode:       mode,
			Quota:      quota,
		},
	}, nil
}

// webrtcRevokeCredentials revokes the caller's live TURN credentials. The
// dataplane watcher closes existing allocations and rejects new Allocate
// within its reconciliation interval; the next /ice call mints a fresh
// username (the revoked row stays for audit).
func (r *resourcesAPI) webrtcRevokeCredentials(ctx context.Context, _ *struct{}) (*webrtcRevokeOutput, error) {
	if err := requireScope(ctx, "turn:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin turn credential revoke transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)
	// Serialise against /ice (same account row lock): a revoke can never race
	// with a credential reuse/reissue.
	if _, lockErr := qtx.LockTurnAccount(ctx, snap.AccountID); lockErr != nil {
		if errors.Is(lockErr, pgx.ErrNoRows) {
			return nil, notFoundError("账号不存在")
		}
		return nil, internalError(r.api.logger, "lock turn account for revoke", lockErr)
	}
	revoked, revokeErr := qtx.RevokeAccountTurnCredentials(ctx, snap.AccountID)
	if revokeErr != nil {
		return nil, internalError(r.api.logger, "revoke turn credentials", revokeErr)
	}
	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "webrtc.credential.revoke",
		TargetKind: "account",
		TargetID:   &snap.AccountID,
		Summary:    audit.Summary("webrtc.credential.revoke", ""),
		Severity:   audit.SeverityWarning,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta:       map[string]any{"revoked": revoked},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit turn credential revoke", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit turn credential revoke", err)
	}
	return &webrtcRevokeOutput{
		CacheControl: "no-store",
		Body:         webrtcRevokeResponse{OK: true, Revoked: revoked},
	}, nil
}

func (r *resourcesAPI) webrtcUsage(ctx context.Context, _ *struct{}) (*webrtcUsageOutput, error) {
	if err := requireScope(ctx, "turn:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	now := time.Now()
	quota, snapshotErr := r.turnQuotaSnapshot(ctx, r.api.queries, snap.AccountID, now)
	if snapshotErr != nil {
		return nil, internalError(r.api.logger, "read turn usage", snapshotErr)
	}

	body := webrtcUsageResponse{
		Used:                 quota.Used,
		Limit:                quota.Limit,
		ConcurrentUsed:       quota.ConcurrentUsed,
		ConcurrentLimit:      quota.ConcurrentLimit,
		BandwidthKbps:        quota.BandwidthKbps,
		AccountBandwidthKbps: quota.AccountBandwidthKbps,
		AllocatedKbps:        quota.AllocatedKbps,
		AvailableKbps:        quota.AvailableKbps,
		ActiveCredentials:    quota.ActiveCredentials,
	}
	credential, credErr := r.api.queries.GetActiveTurnCredential(ctx, snap.AccountID)
	if credErr == nil {
		summary := &webrtcCredentialSummaryDTO{Username: credential.Username}
		if credential.ExpiresAt.Valid {
			value := credential.ExpiresAt.Time
			summary.ExpiresAt = &value
		}
		if credential.CreatedAt.Valid {
			value := credential.CreatedAt.Time
			summary.CreatedAt = &value
		}
		body.ActiveCredential = summary
	} else if !errors.Is(credErr, pgx.ErrNoRows) {
		return nil, internalError(r.api.logger, "read active turn credential", credErr)
	}

	return &webrtcUsageOutput{CacheControl: "no-store", Body: body}, nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

type mintedTURNCredential struct {
	username  string
	password  string
	expiresAt time.Time
}

// mintTURNCredential creates the product-default long-lived username
// (expiry 2100-01-01) with a random nonce so revoke-and-reissue never collides.
// The legacy TURN_TTL_SECONDS override keeps the old short-lived shape.
func (r *resourcesAPI) mintTURNCredential(accountID string, now time.Time) (mintedTURNCredential, error) {
	nonce, err := randomToken(6)
	if err != nil {
		return mintedTURNCredential{}, internalError(r.api.logger, "mint turn credential nonce", err)
	}
	expiresAt := webrtc.LongCredentialExpiry
	if r.cfg.TurnTTLSeconds > 0 {
		expiresAt = time.Unix(now.Unix()+int64(r.cfg.TurnTTLSeconds), 0).UTC()
	}
	credential, mintErr := webrtc.MintAt(r.cfg.TurnSecret, accountID, nonce, expiresAt, now)
	if mintErr != nil {
		return mintedTURNCredential{}, internalError(r.api.logger, "mint turn credential", mintErr)
	}
	return mintedTURNCredential{
		username:  credential.Username,
		password:  credential.Password,
		expiresAt: credential.ExpiresAt,
	}, nil
}

// ensureTurnBandwidth enforces the account bandwidth reservation: TURN is a
// reservation inside the 20 Mbps pool, not an extra allowance.
func (r *resourcesAPI) ensureTurnBandwidth(ctx context.Context, q *sqlcgen.Queries, accountID string, account sqlcgen.LockTurnAccountRow) *apierr.Error {
	if account.TurnBandwidthKbps <= 0 {
		return apierr.New(http.StatusConflict, apierr.CodeBandwidthExhausted,
			"TURN 预留带宽为 0，无法领取凭证").
			WithHint("TURN 与服务接入点共享账号带宽额度").
			WithAction("先把 TURN 预留带宽调到大于 0").
			WithDetails(apierr.Detail{Message: "TURN 预留带宽不足", Location: "quota.bandwidthKbps"})
	}
	allocated, err := q.SumActiveEndpointBandwidth(ctx, accountID)
	if err != nil {
		return internalError(r.api.logger, "sum endpoint bandwidth", err)
	}
	if allocated+int64(account.TurnBandwidthKbps) > int64(account.BandwidthKbps) {
		return apierr.New(http.StatusConflict, apierr.CodeBandwidthExhausted,
			"账号带宽额度不足，TURN 预留无法生效").
			WithHint(fmt.Sprintf("额度 %d kbps；已分配接入点 %d kbps；TURN 预留 %d kbps",
				account.BandwidthKbps, allocated, account.TurnBandwidthKbps)).
			WithAction("调小接入点或 TURN 预留带宽后重试")
	}
	return nil
}

// turnQuotaSnapshot reads the account bandwidth split and the current valid
// credential count. Daily usage comes from turn_leases (24h abuse counter).
func (r *resourcesAPI) turnQuotaSnapshot(ctx context.Context, q *sqlcgen.Queries, accountID string, now time.Time) (webrtcQuotaDTO, error) {
	row, err := q.GetTurnUsageSnapshot(ctx, sqlcgen.GetTurnUsageSnapshotParams{
		AccountID:   accountID,
		QuotaWindow: utcDayWindow(now),
	})
	if err != nil {
		return webrtcQuotaDTO{}, err
	}
	available := int64(row.BandwidthKbps) - row.AllocatedKbps - int64(row.TurnBandwidthKbps)
	if available < 0 {
		available = 0
	}
	return webrtcQuotaDTO{
		Used:                 int64(row.DailyUsed),
		Limit:                r.cfg.TurnDailyLimit,
		ConcurrentUsed:       int64(row.ActiveCredentials),
		ConcurrentLimit:      r.cfg.TurnConcurrentLimit,
		BandwidthKbps:        int(row.TurnBandwidthKbps),
		AccountBandwidthKbps: int(row.BandwidthKbps),
		AllocatedKbps:        row.AllocatedKbps,
		AvailableKbps:        available,
		ActiveCredentials:    int(row.ActiveCredentials),
	}, nil
}
