package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

// ---------------------------------------------------------------------------
// DTOs (apps/web/src/lib/api.ts: WebrtcIceServer / WebrtcIceResponse)
// ---------------------------------------------------------------------------

type webrtcIceServerDTO struct {
	URLs       []string `json:"urls" doc:"ICE 服务器地址"`
	Username   string   `json:"username,omitempty" doc:"TURN 用户名（coturn REST）"`
	Credential string   `json:"credential,omitempty" doc:"TURN 凭证（base64 HMAC-SHA1，只经响应返回）"`
}

type webrtcQuotaDTO struct {
	Used            int64 `json:"used" doc:"今日（UTC）已签发数"`
	Limit           int   `json:"limit" doc:"今日额度上限（0 表示不限）"`
	ConcurrentUsed  int64 `json:"concurrentUsed" doc:"当前未过期的并发凭证数"`
	ConcurrentLimit int   `json:"concurrentLimit" doc:"并发凭证上限（0 表示不限）"`
}

type webrtcIceResponse struct {
	IceServers []webrtcIceServerDTO `json:"iceServers" doc:"ICE 服务器列表"`
	TTL        int                  `json:"ttl" doc:"凭证剩余有效秒数"`
	ExpiresAt  time.Time            `json:"expiresAt" doc:"绝对到期时间（客户端倒计时以它为准）"`
	Quota      webrtcQuotaDTO       `json:"quota" doc:"配额快照"`
}

type webrtcIceOutput struct {
	CacheControl string `header:"Cache-Control" doc:"凭证响应禁止缓存"`
	Body         webrtcIceResponse
}

type webrtcUsageOutput struct {
	CacheControl string `header:"Cache-Control" doc:"配额响应禁止缓存"`
	Body         webrtcQuotaDTO
}

type webrtcIceInput struct {
	SecFetchSite string `header:"Sec-Fetch-Site" doc:"跨源请求防护"`
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

// webrtcIce issues a coturn REST credential for the signed-in account and
// consumes one daily + one concurrent lease. The credential is derived
// locally (TURN_SECRET is shared with coturn) and never persisted or audited.
func (r *resourcesAPI) webrtcIce(ctx context.Context, in *webrtcIceInput) (out *webrtcIceOutput, err error) {
	// Credential responses must never be cached, including every error path
	// (the Node route registered the same header before its guards).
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
	username, credential, expiresAt := mintTurnCredential(r.cfg.TurnSecret, snap.AccountID, now, r.cfg.TurnTTLSeconds)

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin webrtc credential transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialise quota checks per account. TODO(sqlc): LockAccountForTurnQuota.
	if _, lockErr := tx.Exec(ctx, `SELECT 1 FROM accounts WHERE id = $1::text::uuid FOR UPDATE`, snap.AccountID); lockErr != nil {
		return nil, internalError(r.api.logger, "lock turn quota", lockErr)
	}
	used, concurrent, usageErr := turnQuotaUsage(ctx, tx, snap.AccountID, now)
	if usageErr != nil {
		return nil, internalError(r.api.logger, "read turn quota", usageErr)
	}
	if r.cfg.TurnDailyLimit > 0 && used >= int64(r.cfg.TurnDailyLimit) {
		retryAfter := int(time.Until(nextUTCMidnight(now)).Seconds())
		if retryAfter < 1 {
			retryAfter = 60
		}
		return nil, huma.ErrorWithHeaders(
			apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "今日 TURN 凭证签发额度已用尽").
				WithHint(fmt.Sprintf("今日已签发 %d/%d", used, r.cfg.TurnDailyLimit)).
				WithAction("请等待额度窗口滚动（UTC 零点）后重试"),
			http.Header{"Retry-After": {fmt.Sprintf("%d", retryAfter)}},
		)
	}
	if r.cfg.TurnConcurrentLimit > 0 && concurrent >= int64(r.cfg.TurnConcurrentLimit) {
		return nil, huma.ErrorWithHeaders(
			apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "并发 TURN 凭证数已达上限").
				WithHint(fmt.Sprintf("当前并发 %d/%d", concurrent, r.cfg.TurnConcurrentLimit)).
				WithAction("请等待现有凭证过期后重试"),
			http.Header{"Retry-After": {"60"}},
		)
	}

	// Daily bucket (UTC date) upsert. TODO(sqlc): UpsertTurnDailyLease.
	var dailyUsed int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO turn_leases (account_id, kind, quota_window, used, expires_at)
		VALUES ($1::text::uuid, 'daily', $2, 1, $3)
		ON CONFLICT (account_id, kind, quota_window)
		DO UPDATE SET used = turn_leases.used + 1, expires_at = EXCLUDED.expires_at, updated_at = now()
		RETURNING used`,
		snap.AccountID, utcDayWindow(now), nextUTCMidnight(now),
	).Scan(&dailyUsed); err != nil {
		return nil, internalError(r.api.logger, "upsert turn daily lease", err)
	}

	// Concurrent lease: quota_window is the credential jti (expiry + random).
	jti, jtiErr := randomToken(8)
	if jtiErr != nil {
		return nil, internalError(r.api.logger, "mint turn lease id", jtiErr)
	}
	// TODO(sqlc): InsertTurnConcurrentLease.
	if _, err := tx.Exec(ctx, `
		INSERT INTO turn_leases (account_id, kind, quota_window, used, expires_at)
		VALUES ($1::text::uuid, 'concurrent', $2, 1, $3)`,
		snap.AccountID,
		fmt.Sprintf("%d:%s:%s", expiresAt.Unix(), snap.AccountID, jti),
		expiresAt,
	); err != nil {
		return nil, internalError(r.api.logger, "insert turn concurrent lease", err)
	}

	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, r.api.queries.WithTx(tx), audit.Event{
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
			"expiresAt":       expiresAt.Format(time.RFC3339),
			"ttlSeconds":      r.cfg.TurnTTLSeconds,
			"dailyUsed":       dailyUsed,
			"dailyLimit":      r.cfg.TurnDailyLimit,
			"concurrentUsed":  concurrent + 1,
			"concurrentLimit": r.cfg.TurnConcurrentLimit,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit turn credential issue", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit webrtc credential transaction", err)
	}

	return &webrtcIceOutput{
		CacheControl: "no-store",
		Body: webrtcIceResponse{
			IceServers: []webrtcIceServerDTO{{
				URLs: []string{
					fmt.Sprintf("turn:%s:%d?transport=udp", r.cfg.TurnHost, r.cfg.TurnPort),
					fmt.Sprintf("turn:%s:%d?transport=tcp", r.cfg.TurnHost, r.cfg.TurnPort),
				},
				Username:   username,
				Credential: credential,
			}},
			TTL:       r.cfg.TurnTTLSeconds,
			ExpiresAt: expiresAt,
			Quota: webrtcQuotaDTO{
				Used:            dailyUsed,
				Limit:           r.cfg.TurnDailyLimit,
				ConcurrentUsed:  concurrent + 1,
				ConcurrentLimit: r.cfg.TurnConcurrentLimit,
			},
		},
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
	used, concurrent, usageErr := turnQuotaUsage(ctx, r.api.pool, snap.AccountID, time.Now())
	if usageErr != nil {
		return nil, internalError(r.api.logger, "read turn usage", usageErr)
	}
	return &webrtcUsageOutput{
		CacheControl: "no-store",
		Body: webrtcQuotaDTO{
			Used:            used,
			Limit:           r.cfg.TurnDailyLimit,
			ConcurrentUsed:  concurrent,
			ConcurrentLimit: r.cfg.TurnConcurrentLimit,
		},
	}, nil
}
