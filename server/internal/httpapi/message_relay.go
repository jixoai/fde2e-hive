// Transient DM relay (change chat-contacts-e2ee-messaging, task 1.2):
//
//	POST /api/chat/dm/relay   {toAccountId, frame}      -> {delivered, online, reason, relaySeq?}
//	GET  /api/chat/dm/online?accountId=<uuid>           -> {accountId, online}
//
// 服务端不存储任何消息：帧只通过内存中的 tradeEventHub 投递给对端当前活跃的
// SSE 连接（/api/chat/events/stream），不写 event_log、不落任何表；对端不在线时
// 返回 delivered=false（reason="OFFLINE"），由发送方本地标记失败。
//
// SSE 帧形状（event: dm-relay，独立于 event: trade-event）：
//
//	id: <relaySeq>             进程内单调值（dmRelaySeqBase+1 起），不持久、不可跨重连比较
//	data: {"seq":<relaySeq>,"topic":"dm","subid":"","from":"dm:<senderAccountId>",
//	       "data":{"type":"dm.message"|"dm.ack"|"dm.read"|"dm.edit"|"dm.delete"|"dm.recall"|...,
//	               "fromAccountId":"<senderAccountId>","toAccountId":"<recipientAccountId>",
//	               "frame":<client frame object>},"createdAt":"<RFC3339>"}
//
// 注意：客户端必须把 `event: dm-relay` 帧与 `event: trade-event` 分开处理，且不得把
// dm-relay 的 id/seq 写回 lastEventId/lastSeq（否则会污染 event_log 补发游标）。
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	// dmRelayMaxFrameBytes bounds the client frame object (compact JSON) so a
	// single miniapp message with base64 envelope fits comfortably (4MB HTML
	// -> ~5.5MB base64 envelope); request body cap is 8MB.
	dmRelayMaxFrameBytes = 6 * 1024 * 1024
	dmRelayMaxBodyBytes  = 8 << 20
	// dmRelayTopic is the frame topic for all transient DM relay frames.
	dmRelayTopic = "dm"
	// dmRelayFromPrefix marks relay frames so clients can route them to DM
	// threads rather than session:inbox / miniapp: handlers.
	dmRelayFromPrefix = "dm:"
)

func init() { registerAPISlice("dm-relay", registerDMRelayOperations) }

func registerDMRelayOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID:  "chat-dm-relay",
		Method:       http.MethodPost,
		Path:         "/api/chat/dm/relay",
		Summary:      "临时 DM 中继（不落库、仅在线直投）",
		Description:  "chat Bearer。请求 {toAccountId, frame}：toAccountId 为目标账号 UUID（存在、active、不得为本人），frame 为客户端 JSON 对象（紧凑后 ≤6MB；请求体上限 8MB；服务端不解密不解释内层，仅校验 JSON 对象与大小）。服务端不写 event_log/任何表，只向目标账号当前活跃 SSE 连接（/api/chat/events/stream）投递 `event: dm-relay` 帧：id=<进程内 relaySeq>，data={seq,topic:\"dm\",subid:\"\",from:\"dm:<senderAccountId>\",data:{type:\"dm.relay\",fromAccountId:<sender>,toAccountId:<target>,frame:<客户端帧>},createdAt}；客户端必须按 SSE event 名 `dm-relay` 分发且不得把该 id/seq 写入 lastEventId/lastSeq（进程内临时值，不持久、不跨重连）。返回 {delivered:true,online:true,relaySeq}；对方无活跃 SSE 连接时返回 200 {delivered:false,online:false,reason:\"OFFLINE\"}，连接缓冲已满/瞬间断开时 {delivered:false,online:true,reason:\"DROPPED\"}（均不排队、不存储）。toAccountId 不存在/非 active/非法或 frame 非 JSON 对象/超限 400 E_VALIDATION；每账号限流 600 帧/分（burst 60）超限 429 E_RATE_LIMITED + Retry-After。",
		Tags:         []string{"chat", "dm"},
		Middlewares:  noStore,
		MaxBodyBytes: dmRelayMaxBodyBytes,
		Errors:       []int{400, 401, 403, 429, 500, 503},
	}, a.chatDMRelay)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-dm-online",
		Method:      http.MethodGet,
		Path:        "/api/chat/dm/online",
		Summary:     "查询账号 SSE 在线状态",
		Description: "chat Bearer。按 accountId（UUID）查询目标账号当前是否有活跃 SSE 连接（/api/chat/events/stream），返回 {accountId, online}；账号不存在 404 E_NOT_FOUND；非法 400 E_VALIDATION。仅用于联系人列表在线点/发送前判断，非持久 presence。",
		Tags:        []string{"chat", "dm"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.chatDMOnline)
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type chatDMRelayInput struct {
	Body struct {
		ToAccountID string          `json:"toAccountId" doc:"目标账号 id（UUID，存在且 active，不得为本人）"`
		Frame       json.RawMessage `json:"frame,omitempty" doc:"客户端 DM 帧对象（JSON 对象，紧凑后 ≤6MB；服务端不解密不解释内层）；缺失或非对象返回 400 E_VALIDATION"`
	}
}

type chatDMRelayOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Delivered bool   `json:"delivered" doc:"是否至少投递到一个对端活跃 SSE 连接"`
		Online    bool   `json:"online" doc:"对端当前是否有活跃 SSE 连接"`
		Reason    string `json:"reason,omitempty" doc:"delivered=false 时的原因（OFFLINE）"`
		RelaySeq  int64  `json:"relaySeq,omitempty" doc:"本次投递的进程内临时 seq（不持久，不保证跨重连）"`
	}
}

type chatDMOnlineInput struct {
	AccountID string `query:"accountId" doc:"账号 id（UUID）"`
}

type chatDMOnlineOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		AccountID string `json:"accountId"`
		Online    bool   `json:"online"`
	}
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

// dmRelayRateLimit bounds relay publishes per sender account (per-minute,
// burst). nil limiter (directly constructed api in unit tests) allows all.
func (a *api) enforceDMRelayRateLimit(ctx context.Context, snap session.Snapshot) error {
	if a.dmRelayLimiter == nil {
		return nil
	}
	allowed, wait := a.dmRelayLimiter.allow("account:" + snap.AccountID)
	if allowed {
		return nil
	}
	seconds := int(wait / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	if a.logger != nil {
		a.logger.Warn("dm relay rate limited", "account_id", snap.AccountID, "retry_after_seconds", seconds)
	}
	apiErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "消息发送过于频繁，请稍后再试").
		WithHint("同一账号的临时中继发送有速率限制，请等待 " + strconv.Itoa(seconds) + " 秒").
		WithAction("请稍后重试")
	return huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
}

func (a *api) chatDMRelay(ctx context.Context, in *chatDMRelayInput) (*chatDMRelayOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	fromID := snap.AccountID
	toID := strings.ToLower(strings.TrimSpace(in.Body.ToAccountID))
	if !tradeIDPattern.MatchString(toID) {
		return nil, tradeValidationError("toAccountId 必须是账号 id（UUID）", "body.toAccountId")
	}
	if toID == fromID {
		return nil, tradeValidationError("不能向自己发送消息", "body.toAccountId")
	}
	if in.Body.Frame == nil {
		return nil, tradeValidationError("frame 必填", "body.frame")
	}
	// Normalize/compact the frame without interpreting it: it must be a JSON
	// object and within the relay frame budget. Inner fields are opaque.
	trimmed := bytes.TrimSpace(in.Body.Frame)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, tradeValidationError("frame 必须是 JSON 对象", "body.frame")
	}
	var compactBuf bytes.Buffer
	if err := json.Compact(&compactBuf, trimmed); err != nil {
		return nil, tradeValidationError("frame 必须是合法 JSON 对象", "body.frame")
	}
	if compactBuf.Len() > dmRelayMaxFrameBytes {
		return nil, tradeValidationError("frame 超过 6MB 上限", "body.frame")
	}
	frameRaw := compactBuf.Bytes()

	// Target must exist and be active; a missing target is a validation error
	// (never a silent offline delivery).
	target, err := a.queries.GetAccountByID(ctx, toID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeValidationError("toAccountId 账号不存在", "body.toAccountId")
	}
	if err != nil {
		return nil, internalError(a.logger, "dm relay load target", err)
	}
	if target.Status != "active" {
		return nil, tradeValidationError("toAccountId 账号不可用", "body.toAccountId")
	}

	if limitErr := a.enforceDMRelayRateLimit(ctx, snap); limitErr != nil {
		return nil, limitErr
	}

	out := &chatDMRelayOutput{CacheControl: "no-store"}
	out.Body.Online = a.tradeEvents != nil && a.tradeEvents.online(toID)
	if a.tradeEvents == nil || !out.Body.Online {
		out.Body.Delivered = false
		out.Body.Reason = "OFFLINE"
		return out, nil
	}

	// Wrap the client frame in the relay envelope. `fromAccountId` is stamped
	// by the server (never trusted from the client frame).
	relaySeq := a.tradeEvents.nextRelaySeq()
	relayData, err := json.Marshal(struct {
		Type          string          `json:"type"`
		FromAccountID string          `json:"fromAccountId"`
		ToAccountID   string          `json:"toAccountId"`
		Frame         json.RawMessage `json:"frame"`
	}{
		Type:          "dm.relay",
		FromAccountID: fromID,
		ToAccountID:   toID,
		Frame:         json.RawMessage(frameRaw),
	})
	if err != nil {
		return nil, internalError(a.logger, "dm relay marshal data", err)
	}
	frame := tradeEventFrame{
		EventName: dmRelayEventName,
		Seq:       relaySeq,
		Topic:     dmRelayTopic,
		From:      dmRelayFromPrefix + fromID,
		Data:      relayData,
		CreatedAt: time.Now().UTC(),
	}
	if a.tradeEvents.deliverRelay(toID, frame) {
		out.Body.Delivered = true
		out.Body.RelaySeq = relaySeq
		return out, nil
	}
	// All target connections disconnected between online() and deliverRelay(),
	// or their buffers were full: report failure rather than claiming delivery.
	out.Body.Delivered = false
	out.Body.Reason = "DROPPED"
	return out, nil
}

func (a *api) chatDMOnline(ctx context.Context, in *chatDMOnlineInput) (*chatDMOnlineOutput, error) {
	if _, apiErr := a.chatRequireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	accountID := strings.ToLower(strings.TrimSpace(in.AccountID))
	if !tradeIDPattern.MatchString(accountID) {
		return nil, tradeValidationError("accountId 必须是账号 id（UUID）", "query.accountId")
	}
	if _, err := a.queries.GetAccountByID(ctx, accountID); errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
	} else if err != nil {
		return nil, internalError(a.logger, "dm online load account", err)
	}
	out := &chatDMOnlineOutput{CacheControl: "no-store"}
	out.Body.AccountID = accountID
	out.Body.Online = a.tradeEvents != nil && a.tradeEvents.online(accountID)
	return out, nil
}
