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
//
// 内存预算（API 容器 GOMEMLIMIT=24MiB / mem_limit 48m）：
//   - 鉴权/限流/单请求并发门都在 huma 读取 body 之前执行；同一时刻最多 1 个
//     relay 请求读取 body（其余 429 + Retry-After），避免 8MB 缓冲叠加。
//   - 读 body 上限 8MB（huma readBody）；SkipValidateBody=true 避免 huma 把整
//     body 解码成 map[string]any（6MB 密集 key frame 会吃 ~58MB 堆）。body 只被
//     json.Unmarshal 成固定 struct，frame 保持原始字节切片（RawBody 延长 huma
//     缓冲生命周期，零拷贝；不做 map 全量解码）。
//   - 封装后的 relay 帧（客户端 frame 原样字节 + ~150B 固定 ASCII 外壳）按实际
//     字节数计入在途/每连接排队/全局排队预算；超出即 DROPPED。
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
	// dmRelayBusyWait bounds how long a concurrent relay request waits for the
	// single-request relay gate before answering 429.
	dmRelayBusyWait = 150 * time.Millisecond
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
		Description:  "chat Bearer（鉴权/限流/并发门均先于 body 读取：匿名请求即使携带 8MB body 也先返回 401；同一时刻仅 1 个 relay 请求读取 body，其余 429 + Retry-After）。请求 {toAccountId, frame}：toAccountId 为目标账号 UUID（存在、active、不得为本人），frame 为必填 JSON 对象（OpenAPI type=object；compact 后 ≤6MB 超限 400 E_VALIDATION；请求体上限 8MB 超限 413；服务端不解密不解释内层，frame 原样字节透传）。每账号限流 600 帧/分（burst 60）超限 429 E_RATE_LIMITED + Retry-After，配额在 body 读取/schema 校验前扣除（无效/超限请求同样计数）。服务端不写 event_log/任何表，只向目标账号当前活跃 SSE 连接（/api/chat/events/stream）投递 `event: dm-relay` 帧：**不输出 SSE `id:` 行**，data={seq(进程内临时值，不持久、不跨重连),topic:\"dm\",subid:\"\",from:\"dm:<senderAccountId>\",data:{type:\"dm.relay\",fromAccountId:<sender>,toAccountId:<target>,frame:<客户端帧>},createdAt}；客户端必须按 SSE event 名 `dm-relay` 分发且不得把 data.seq 写入 lastEventId/lastSeq。内存预算：每连接排队/写阻塞 relay 字节 2×最大帧、进程全局排队 relay 字节 2×最大帧、每目标/全局在途字节各 2×最大帧（最大帧=6MB frame+512B 外壳）；超出/队列满/瞬间断开均 {delivered:false,online:true,reason:\"DROPPED\"}；对方无活跃 SSE 连接时 200 {delivered:false,online:false,reason:\"OFFLINE\"}。返回成功 {delivered:true,online:true,relaySeq}。frame 缺失/非对象/非法 JSON 422 E_VALIDATION；toAccountId 不存在/非 active/非法/发给本人 400 E_VALIDATION。",
		Tags:         []string{"chat", "dm"},
		Middlewares:  huma.Middlewares{a.chatDMRelayAuthMiddleware, noStoreMiddleware},
		MaxBodyBytes: dmRelayMaxBodyBytes,
		// Disable huma's schema validation pass: it decodes the whole body
		// into map[string]any (~58MB heap for a 6MB dense-key frame) before the
		// handler/budgets run. The handler performs its own bounded shape
		// validation (top-level struct parse + frame raw-slice checks).
		SkipValidateBody: true,
		Errors:           []int{400, 401, 403, 413, 422, 429, 500, 503},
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

// UnmarshalJSON keeps data as a slice without copying: huma's request buffer
// stays alive until the handler returns because chatDMRelayInput also exposes
// RawBody (huma defers buffer cleanup in that case). This avoids both the
// map[string]any decode and a second 6MB copy.
func (f *dmRelayFrame) UnmarshalJSON(data []byte) error {
	f.raw = data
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
		Frame       dmRelayFrame `json:"frame" doc:"客户端 DM 帧对象（必填 JSON 对象，compact 后 ≤6MB；服务端不解密不解释内层）"`
	}
	// RawBody is not part of the documented contract; it exists so huma keeps
	// the request buffer owned by Body.Frame.raw alive until the handler
	// returns (no copy of the frame). No contentType tag: the OpenAPI request
	// body remains the Body schema.
	RawBody []byte `hidden:"true"`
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

// chatDMRelayAuthMiddleware runs BEFORE huma reads/parses the request body:
//  1. chat Bearer auth -> 401 (anonymous never consumes quota/body)
//  2. per-account rate limit -> 429 + Retry-After (invalid/oversized requests
//     still consume tokens; quota is charged before schema validation/body read)
//  3. single-request relay gate -> 429 + Retry-After when another relay request
//     is currently reading/processing its body (bounds concurrent 8MB buffers)
func (a *api) chatDMRelayAuthMiddleware(ctx huma.Context, next func(huma.Context)) {
	snap, apiErr := a.chatRequireSession(ctx.Context())
	if apiErr != nil {
		writeHumaError(ctx, apiErr)
		return
	}
	if limitErr := a.enforceDMRelayRateLimit(ctx.Context(), snap); limitErr != nil {
		writeHumaWrappedError(ctx, limitErr)
		return
	}
	if !a.acquireDMRelayGate(ctx.Context()) {
		ctx.AppendHeader("Retry-After", "1")
		writeHumaError(ctx, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "消息发送通道繁忙，请稍后重试").
			WithHint("同一时刻仅处理一个临时中继请求，请稍后重试").
			WithAction("请稍后重试"))
		return
	}
	defer a.releaseDMRelayGate()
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

// writeHumaWrappedError extracts optional headers (e.g. Retry-After) from a
// huma.HeadersError and writes the wrapped Hive error through ctx.
func writeHumaWrappedError(ctx huma.Context, err error) {
	var he huma.HeadersError
	if errors.As(err, &he) {
		for k, values := range he.GetHeaders() {
			for _, v := range values {
				ctx.AppendHeader(k, v)
			}
		}
	}
	var ae *apierr.Error
	if errors.As(err, &ae) {
		writeHumaError(ctx, ae)
		return
	}
	writeHumaError(ctx, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "服务暂时不可用，请稍后重试"))
}

// acquireDMRelayGate takes one slot of the single-request relay concurrency
// gate, waiting at most dmRelayBusyWait. nil gate (directly constructed api in
// unit tests) allows all requests.
func (a *api) acquireDMRelayGate(ctx context.Context) bool {
	if a.dmRelayGate == nil {
		return true
	}
	select {
	case a.dmRelayGate <- struct{}{}:
		return true
	default:
	}
	timer := time.NewTimer(dmRelayBusyWait)
	defer timer.Stop()
	select {
	case a.dmRelayGate <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}

func (a *api) releaseDMRelayGate() {
	if a.dmRelayGate == nil {
		return
	}
	select {
	case <-a.dmRelayGate:
	default:
	}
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
	// Auth, rate limit and the single-request gate already ran in the
	// operation middleware (before huma read the body).
	toID := strings.ToLower(strings.TrimSpace(in.Body.ToAccountID))
	if !tradeIDPattern.MatchString(toID) {
		return nil, tradeValidationError("toAccountId 必须是账号 id（UUID）", "body.toAccountId")
	}
	if toID == fromID {
		return nil, tradeValidationError("不能向自己发送消息", "body.toAccountId")
	}
	// Validate the frame shape without decoding it into a map: it must be a
	// well-formed JSON object, ≤6MiB (raw bytes; whitespace-heavy input is
	// compacted once), and is then passed through byte-for-byte.
	trimmed := bytes.TrimSpace(in.Body.Frame.raw)
	if len(trimmed) == 0 {
		return nil, apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败：frame 必填").
			WithDetails(apierr.Detail{Message: "expected required property frame to be present", Location: "body"})
	}
	if trimmed[0] != '{' {
		return nil, dmRelayShapeError("frame 必须是 JSON 对象")
	}
	if !json.Valid(trimmed) {
		return nil, dmRelayShapeError("frame 必须是合法 JSON 对象")
	}
	frameRaw := trimmed
	if len(trimmed) > dmRelayMaxFrameBytes {
		// Only whitespace-heavy frames reach this branch: try compacting once
		// to see whether the compacted size fits; otherwise 413.
		var compactBuf bytes.Buffer
		if err := json.Compact(&compactBuf, trimmed); err != nil {
			return nil, dmRelayShapeError("frame 必须是合法 JSON 对象")
		}
		if compactBuf.Len() > dmRelayMaxFrameBytes {
			return nil, dmRelayTooLargeError("frame 超过 6MB 上限", "body.frame")
		}
		frameRaw = compactBuf.Bytes()
	}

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

	// Build the wrapped envelope from the raw frame bytes (exactly one copy of
	// the frame; no HTML/JSON re-encoding so `<`/`>`/`&`/U+2028/U+2029 stay
	// byte-for-byte) and account against the actual wrapped length.
	relaySeq := a.tradeEvents.nextRelaySeq()
	relayData, err := buildDMRelayData(fromID, toID, frameRaw)
	if err != nil {
		return nil, internalError(a.logger, "dm relay build data", err)
	}
	payloadSize := int64(len(relayData))
	if payloadSize > dmRelayMaxRelayEnvelopeBytes {
		out.Body.Delivered = false
		out.Body.Reason = "DROPPED"
		return out, nil
	}
	// Reserve in-flight relay bytes for this target (actual wrapped size);
	// reject (DROPPED) when per-account or global budgets are exhausted.
	if !a.tradeEvents.reserveRelay(toID, payloadSize) {
		out.Body.Delivered = false
		out.Body.Reason = "DROPPED"
		return out, nil
	}
	defer a.tradeEvents.releaseRelay(toID, payloadSize)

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
	// their queues are full, or the relay byte budgets are exhausted.
	out.Body.Delivered = false
	out.Body.Reason = "DROPPED"
	return out, nil
}

// dmRelayShapeError returns the contract's 422 E_VALIDATION for schema-shaped
// frame errors (missing frame / frame not an object / malformed JSON object).
func dmRelayShapeError(message string) *apierr.Error {
	return apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: "body.frame"})
}

// dmRelayTooLargeError returns 400 E_VALIDATION for an oversized frame
// (the 8MB request body cap is enforced by huma and returns 413).
func dmRelayTooLargeError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请求参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

// buildDMRelayData builds the wrapped relay data JSON:
//
//	{"type":"dm.relay","fromAccountId":...,"toAccountId":...,"frame":<compact frame>}
//
// It copies the frame bytes verbatim between fixed server-built ASCII wrapper
// fields: no HTML escaping, no JSON re-encoding of the client frame (so
// `<`/`>`/`&` and U+2028/U+2029 inside the frame are preserved byte-for-byte),
// and no intermediate map.
func buildDMRelayData(fromAccountID, toAccountID string, frameRaw []byte) (json.RawMessage, error) {
	if len(frameRaw) == 0 || frameRaw[0] != '{' {
		return nil, errors.New("frame must be a JSON object")
	}
	head, err := json.Marshal(struct {
		Type          string `json:"type"`
		FromAccountID string `json:"fromAccountId"`
		ToAccountID   string `json:"toAccountId"`
	}{Type: "dm.relay", FromAccountID: fromAccountID, ToAccountID: toAccountID})
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(head)+len(frameRaw)+10)
	out = append(out, head[:len(head)-1]...) // drop closing '}'
	out = append(out, `,"frame":`...)
	out = append(out, frameRaw...)
	out = append(out, '}')
	return json.RawMessage(out), nil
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
