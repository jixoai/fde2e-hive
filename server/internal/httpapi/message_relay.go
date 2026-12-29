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
//	data: {"seq":<relaySeq>,"topic":"dm","subid":"","from":"dm:<senderAccountId>",
//	       "data":{"type":"dm.relay",
//	               "fromAccountId":"<senderAccountId>","toAccountId":"<recipientAccountId>",
//	               "frame":<client frame object>},"createdAt":"<RFC3339>"}
//
// 注意：dm-relay 帧不输出 SSE `id:` 行（浏览器 EventSource 会把任何 id 记为
// lastEventId，进程内 relaySeq 会污染 event_log 补发游标）；seq 只在 data 内。
// 客户端必须把 `event: dm-relay` 帧与 `event: trade-event` 分开处理，且不得把
// data.seq 写回 lastEventId/lastSeq（否则会污染 event_log 补发游标）。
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
		Description:  "chat Bearer（鉴权先于 body 读取：匿名请求即使携带 8MB body 也先返回 401）。请求 {toAccountId, frame}：toAccountId 为目标账号 UUID（存在、active、不得为本人），frame 为必填 JSON 对象（OpenAPI type=object；紧凑后 ≤6MB；请求体上限 8MB 超限 413；服务端不解密不解释内层）。每账号限流 600 帧/分（burst 60）超限 429 E_RATE_LIMITED + Retry-After，配额在请求校验前扣除（无效请求同样计数）。服务端不写 event_log/任何表，只向目标账号当前活跃 SSE 连接（/api/chat/events/stream）投递 `event: dm-relay` 帧：**不输出 SSE `id:` 行**，data={seq(进程内临时值，不持久、不跨重连),topic:\"dm\",subid:\"\",from:\"dm:<senderAccountId>\",data:{type:\"dm.relay\",fromAccountId:<sender>,toAccountId:<target>,frame:<客户端帧>},createdAt}；客户端必须按 SSE event 名 `dm-relay` 分发且不得把 data.seq 写入 lastEventId/lastSeq。返回 {delivered:true,online:true,relaySeq}；对方无活跃 SSE 连接时返回 200 {delivered:false,online:false,reason:\"OFFLINE\"}，连接队列满/字节预算耗尽/瞬间断开时 {delivered:false,online:true,reason:\"DROPPED\"}（均不排队、不存储）。frame 缺失/非对象 422 E_VALIDATION；toAccountId 不存在/非 active/非法/写给本人 400 E_VALIDATION。",
		Tags:         []string{"chat", "dm"},
		Middlewares:  huma.Middlewares{a.chatDMRelayAuthMiddleware, noStoreMiddleware},
		MaxBodyBytes: dmRelayMaxBodyBytes,
		Errors:       []int{400, 401, 403, 413, 422, 429, 500, 503},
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

// dmRelayFrame carries an opaque client JSON object: it keeps the raw bytes
// (never interpreting inner fields) while telling huma/OpenAPI the value is a
// required JSON object.
type dmRelayFrame struct {
	raw json.RawMessage
}

func (f *dmRelayFrame) UnmarshalJSON(data []byte) error {
	f.raw = append(f.raw[:0], data...)
	return nil
}

func (f dmRelayFrame) MarshalJSON() ([]byte, error) {
	if len(f.raw) == 0 {
		return []byte("null"), nil
	}
	return f.raw, nil
}

// Schema implements huma.SchemaProvider: frame is an arbitrary JSON object.
func (f dmRelayFrame) Schema(_ huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeObject, AdditionalProperties: true}
}

type chatDMRelayInput struct {
	Body struct {
		ToAccountID string       `json:"toAccountId" doc:"目标账号 id（UUID，存在且 active，不得为本人）"`
		Frame       dmRelayFrame `json:"frame" doc:"客户端 DM 帧对象（必填 JSON 对象，紧凑后 ≤6MB；服务端不解密不解释内层）"`
	}
}

type chatDMRelayOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Delivered bool   `json:"delivered" doc:"是否至少投递到一个对端活跃 SSE 连接"`
		Online    bool   `json:"online" doc:"对端当前是否有活跃 SSE 连接"`
		Reason    string `json:"reason,omitempty" doc:"delivered=false 时的原因：OFFLINE（对端无活跃 SSE 连接）或 DROPPED（连接队列满/字节预算耗尽/瞬间断开，均不排队不存储）"`
		RelaySeq  int64  `json:"relaySeq,omitempty" doc:"本次投递的进程内临时 seq（不持久，不保证跨重连；也出现在 dm-relay data.seq）"`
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

// chatDMRelayAuthMiddleware enforces the chat Bearer session BEFORE huma reads
// or decodes the request body (the relay body limit is 8MB; an anonymous
// caller must get 401 without any body parsing / allocation).
func (a *api) chatDMRelayAuthMiddleware(ctx huma.Context, next func(huma.Context)) {
	if _, apiErr := a.chatRequireSession(ctx.Context()); apiErr != nil {
		writeHumaError(ctx, apiErr)
		return
	}
	next(ctx)
}

// writeHumaError writes an apierr.Error through a huma.Context (used by
// middlewares that must short-circuit before the handler runs).
func writeHumaError(ctx huma.Context, apiErr *apierr.Error) {
	ctx.SetHeader("Content-Type", "application/json; charset=utf-8")
	ctx.SetHeader("Cache-Control", "no-store")
	ctx.SetStatus(apiErr.Status())
	_ = json.NewEncoder(ctx.BodyWriter()).Encode(apiErr)
}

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
	// Rate limit is consumed before any validation/DB work so malformed
	// requests cannot bypass the per-account budget.
	if limitErr := a.enforceDMRelayRateLimit(ctx, snap); limitErr != nil {
		return nil, limitErr
	}
	toID := strings.ToLower(strings.TrimSpace(in.Body.ToAccountID))
	if !tradeIDPattern.MatchString(toID) {
		return nil, tradeValidationError("toAccountId 必须是账号 id（UUID）", "body.toAccountId")
	}
	if toID == fromID {
		return nil, tradeValidationError("不能向自己发送消息", "body.toAccountId")
	}
	// Normalize/compact the frame without interpreting it: it must be a JSON
	// object and within the relay frame budget. Inner fields are opaque.
	trimmed := bytes.TrimSpace(in.Body.Frame.raw)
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

	out := &chatDMRelayOutput{CacheControl: "no-store"}
	out.Body.Online = a.tradeEvents != nil && a.tradeEvents.online(toID)
	if a.tradeEvents == nil || !out.Body.Online {
		out.Body.Delivered = false
		out.Body.Reason = "OFFLINE"
		return out, nil
	}

	// Reserve in-flight relay bytes for this target before allocating the
	// wrapped envelope; reject (DROPPED) when per-account or global budgets are
	// exhausted. 512B headroom covers the dm.relay wrapper fields.
	payloadSize := int64(len(frameRaw)) + 512
	if !a.tradeEvents.reserveRelay(toID, payloadSize) {
		out.Body.Delivered = false
		out.Body.Reason = "DROPPED"
		return out, nil
	}
	defer a.tradeEvents.releaseRelay(toID, payloadSize)

	// Wrap the client frame in the relay envelope without HTML escaping
	// (`<`/`>`/`&` must not inflate a large miniapp HTML payload ~6x).
	// fromAccountId is stamped by the server.
	relaySeq := a.tradeEvents.nextRelaySeq()
	relayData, err := marshalRelayData(struct {
		Type          string       `json:"type"`
		FromAccountID string       `json:"fromAccountId"`
		ToAccountID   string       `json:"toAccountId"`
		Frame         dmRelayFrame `json:"frame"`
	}{
		Type:          "dm.relay",
		FromAccountID: fromID,
		ToAccountID:   toID,
		Frame:         dmRelayFrame{raw: frameRaw},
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
	// their buffers are full, or the per-connection relay byte budget is
	// exhausted: report failure rather than claiming delivery.
	out.Body.Delivered = false
	out.Body.Reason = "DROPPED"
	return out, nil
}

// marshalRelayData encodes v as compact JSON without HTML escaping.
func marshalRelayData(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n")), nil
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
