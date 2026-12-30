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
//     relay 请求读取 body（其余 429 + Retry-After），避免多个 6MiB 缓冲叠加。
//   - 读 body 上限 6MiB+64KiB（huma readBody）；SkipValidateBody=true 避免 huma 把整
//     body 解码成 map[string]any（6MB 密集 key frame 会吃 ~58MB 堆）。body 只被
//     json.Unmarshal 成固定 struct，frame 保持原始字节切片（RawBody 延长 huma
//     缓冲生命周期，零拷贝；不做 map 全量解码）。
//   - frame 原始字节上限 6MiB（不压缩空白，避免 json.Compact 生成整份 6MB 副本）；
//     顶层只允许 toAccountId/frame 两个键（byte 级扫描校验，不分配 key 字符串），
//     额外字段 422 且不回显未知 key 原文；frame 行数上限 1024 行（换行空白超出
//     400 E_VALIDATION，避免 SSE 多行 data 前缀放大 wire 体积）。
//   - 封装后的 relay 帧（客户端 frame 原样字节 + ~150B 固定 ASCII 外壳）按实际
//     字节数计入在途/每连接排队/全局排队预算；超出即 DROPPED。SSE 输出按 SSE
//     规范把 data 拆成多行 `data: `（frame 可含换行空白，客户端按规范以 \n 连接）。
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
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
	// dmRelayMaxFrameBytes bounds the client frame object's RAW JSON bytes
	// (no whitespace compaction; pretty JSON is allowed as long as its raw
	// size fits) so a single miniapp message with base64 envelope fits
	// comfortably (4MB HTML -> ~5.5MB base64 envelope).
	dmRelayMaxFrameBytes = 6 * 1024 * 1024
	// dmRelayMaxBodyBytes caps the whole request body at the raw frame cap
	// plus 64KiB slack for the {toAccountId, frame} wrapper and top-level
	// whitespace. Keeping the huma read buffer within ~6.06MiB bounds a single
	// request's read allocation under GOMEMLIMIT=24MiB and mem_limit 48m;
	// larger bodies are rejected 413 before parsing.
	dmRelayMaxBodyBytes = dmRelayMaxFrameBytes + 64*1024
	// dmRelayMaxFrameLines bounds the SSE-framing line amplification of a raw
	// frame: each line break in the frame becomes its own `data: ` SSE line, so
	// a frame made of newline whitespace would otherwise amplify ~7x on the wire
	// and burn CPU. Pretty-printed JSON stays well under 1024 lines (a 4-space
	// pretty 6MiB frame is far fewer); frames exceeding the limit are rejected
	// 400 E_VALIDATION before json.Valid so the scan is O(limit).
	dmRelayMaxFrameLines = 1024
	// dmRelayBusyWait bounds how long a concurrent relay request waits for the
	// single-request relay gate before answering 429.
	dmRelayBusyWait = 150 * time.Millisecond
	// dmRelayRateLimitPerMinute / dmRelayRateLimitBurst are the production
	// per-sender rate-limit defaults (600 frames/min, burst 60). Config may
	// override them (tests use a slow refill for deterministic quota checks).
	dmRelayRateLimitPerMinute = 600
	dmRelayRateLimitBurst     = 60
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
		Description:  "chat Bearer（鉴权/限流/并发门均先于 body 读取：匿名请求即使携带超限 body 也先返回 401；同一时刻仅 1 个 relay 请求读取 body，其余 429 + Retry-After）。请求 {toAccountId, frame}：toAccountId 为目标账号 UUID（存在、active、不得为本人），frame 为必填 JSON 对象（OpenAPI type=object；原始字节 ≤6MiB，不做空白压缩，超限 400 E_VALIDATION；行数上限 1024 行（CR/LF/CRLF 计一行），超出 400 E_VALIDATION；请求体上限 6MiB+64KiB 超限 413；顶层仅允许 toAccountId/frame 两键且不得重复，额外字段 422 E_VALIDATION（错误消息固定，不回显未知字段名）；Content-Type 缺失时按 application/json 处理，非 application/json（或 +json）415 E_VALIDATION；null/非对象 body 422 E_VALIDATION；服务端不解密不解释内层，frame 原始字节透传，含换行空白的 frame 由 SSE 多行 data 承载，客户端按 SSE 规范以 LF 重拼后 JSON 语义不变；U+2028/U+2029 原字节保留）。每账号限流 600 帧/分（burst 60）超限 429 E_RATE_LIMITED + Retry-After，配额在 body 读取/schema 校验前扣除（无效/超限请求同样计数）。服务端不写 event_log/任何表，只向目标账号当前活跃 SSE 连接（/api/chat/events/stream）投递 `event: dm-relay` 帧：**不输出 SSE `id:` 行**，data={seq(进程内临时值，不持久、不跨重连),topic:\"dm\",subid:\"\",from:\"dm:<senderAccountId>\",data:{type:\"dm.relay\",fromAccountId:<sender>,toAccountId:<target>,frame:<客户端帧>},createdAt}；客户端必须按 SSE event 名 `dm-relay` 分发且不得把 data.seq 写入 lastEventId/lastSeq。内存预算：relay 排队/写阻塞字节按**每条成功入队连接**各计一份（每条 SSE 连接在写阻塞期间持有自己的已序列化写入缓冲），每连接排队/写阻塞 2×最大帧、每目标账号排队 2×最大帧、进程全局排队 2×最大帧、每目标/全局在途字节各 2×最大帧（最大帧=6MiB frame 实测 136B 外壳，预算按 6MiB+512B 计）；最大帧同时最多投递给 2 条阻塞连接，其余连接被丢弃；多连接 fan-out 为逐连接尽力投递，delivered=true 表示至少 1 条连接已入队（个别慢/满/字节预算不足连接可被该连接丢弃）；全部连接均超出/队列满/瞬间断开返回 {delivered:false,online:true,reason:\"DROPPED\"}；对方无活跃 SSE 连接时 200 {delivered:false,online:false,reason:\"OFFLINE\"}。返回成功 {delivered:true,online:true,relaySeq}。frame 缺失/非对象/非法 JSON 422 E_VALIDATION；toAccountId 不存在/非 active/非法/发给本人 400 E_VALIDATION。",
		Tags:         []string{"chat", "dm"},
		Middlewares:  huma.Middlewares{a.chatDMRelayAuthMiddleware, noStoreMiddleware},
		MaxBodyBytes: dmRelayMaxBodyBytes,
		// Disable huma's schema validation pass: it decodes the whole body
		// into map[string]any (~58MB heap for a 6MB dense-key frame) before the
		// handler/budgets run. The handler performs its own bounded shape
		// validation (top-level struct parse + frame raw-slice checks).
		SkipValidateBody: true,
		Errors:           []int{400, 401, 403, 413, 415, 422, 429, 500, 503},
	}, a.chatDMRelay)
	// Stamp Retry-After header schema on the rate-limit/busy 429 response
	// (defineErrors overwrites custom Responses entries for listed Errors).
	if op := humaAPI.OpenAPI().Paths["/api/chat/dm/relay"]; op != nil && op.Post != nil {
		if resp := op.Post.Responses["429"]; resp != nil {
			resp.Headers = map[string]*huma.Param{
				"Retry-After": {Schema: &huma.Schema{Type: huma.TypeString}},
			}
		}
	}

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
		Frame       dmRelayFrame `json:"frame" doc:"客户端 DM 帧对象（必填 JSON 对象，原始字节 ≤6MiB，不做空白压缩；服务端不解密不解释内层）"`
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
//     is currently reading/processing its body (bounds concurrent 6MiB buffers)
//
// chatDMRelayAuthMiddleware runs before huma reads/parses the body: it
// authenticates (401), consumes the per-account rate-limit token (429 +
// Retry-After), rejects non-JSON Content-Type (415), then acquires the
// capacity-1 relay gate (429 + Retry-After: 1 after dmRelayBusyWait) and only
// then calls next(ctx) so huma reads the body while the gate is held.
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
	// Missing Content-Type is treated as application/json (huma's default body
	// media type); only an explicit non-JSON Content-Type is rejected 415.
	if ct := strings.TrimSpace(ctx.Header("Content-Type")); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || (mt != "application/json" && !strings.HasSuffix(mt, "+json")) {
			// Do not echo an arbitrary (potentially huge) header value back.
			writeHumaError(ctx, apierr.New(http.StatusUnsupportedMediaType, apierr.CodeValidation,
				"请求参数校验失败：Content-Type 必须是 application/json").
				WithDetails(apierr.Detail{Message: "unsupported content type", Location: "header.Content-Type"}))
			return
		}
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
	// Auth, rate limit, content-type and the single-request gate already ran
	// in the operation middleware (before huma read the body).
	if shapeErr := checkDMRelayTopLevel(in.RawBody); shapeErr != nil {
		return nil, shapeErr
	}
	toID := strings.ToLower(strings.TrimSpace(in.Body.ToAccountID))
	if !tradeIDPattern.MatchString(toID) {
		return nil, tradeValidationError("toAccountId 必须是账号 id（UUID）", "body.toAccountId")
	}
	if toID == fromID {
		return nil, tradeValidationError("不能向自己发送消息", "body.toAccountId")
	}
	// Validate the frame shape without decoding it into a map and without
	// copying it: its RAW bytes must be ≤6MiB (no whitespace compaction branch,
	// so no 6MB compact buffer), a well-formed JSON object, then passed through
	// byte-for-byte.
	trimmed := bytes.TrimSpace(in.Body.Frame.raw)
	if len(trimmed) == 0 {
		return nil, apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败：frame 必填").
			WithDetails(apierr.Detail{Message: "expected required property frame to be present", Location: "body"})
	}
	if len(trimmed) > dmRelayMaxFrameBytes {
		return nil, dmRelayTooLargeError("frame 原始字节超过 6MB 上限（不做空白压缩）", "body.frame")
	}
	if trimmed[0] != '{' {
		return nil, dmRelayShapeError("frame 必须是 JSON 对象")
	}
	if !json.Valid(trimmed) {
		return nil, dmRelayShapeError("frame 必须是合法 JSON 对象")
	}
	if frameExceedsLineLimit(trimmed, dmRelayMaxFrameLines) {
		return nil, dmRelayTooLargeError("frame 行数超过上限（最多 1024 行，含换行空白）", "body.frame")
	}
	frameRaw := trimmed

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

// checkDMRelayTopLevel enforces the request body's top-level shape without
// allocating or decoding the frame: the body must be a JSON object whose only
// keys are toAccountId and frame (required), no duplicates, and no trailing
// data. It byte-scans the already-validated JSON (huma's struct unmarshal
// rejects syntax errors before the handler) and returns 422 E_VALIDATION on
// violation (matching the OpenAPI schema additionalProperties:false + required).
var (
	dmRelayKeyToAccountID = []byte(`"toAccountId"`)
	dmRelayKeyFrame       = []byte(`"frame"`)
)

func checkDMRelayTopLevel(raw []byte) *apierr.Error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil // huma reports the required-body error before the handler
	}
	if trimmed[0] != '{' {
		return apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败：请求体必须是 JSON 对象").
			WithDetails(apierr.Detail{Message: "expected object", Location: "body"})
	}
	i := 1
	skipWS := func() {
		for i < len(trimmed) && (trimmed[i] == ' ' || trimmed[i] == '\t' || trimmed[i] == '\n' || trimmed[i] == '\r') {
			i++
		}
	}
	var seenTo, seenFrame bool
	for {
		skipWS()
		if i >= len(trimmed) {
			return dmRelayShapeError("请求体必须是合法 JSON 对象")
		}
		if trimmed[i] == '}' {
			i++
			break
		}
		if trimmed[i] != '"' {
			return dmRelayShapeError("请求体必须是合法 JSON 对象")
		}
		keyEnd, ok := skipJSONString(trimmed, i)
		if !ok {
			return dmRelayShapeError("请求体必须是合法 JSON 对象")
		}
		// Compare the raw JSON string token against the two allowed keys without
		// decoding it into a Go string: an attacker-supplied multi-MB key must
		// neither allocate a copy nor be echoed into the error response.
		key := trimmed[i:keyEnd]
		i = keyEnd
		// Reject an unknown top-level key BEFORE scanning its value: the body
		// was already syntax-validated by huma's struct unmarshal, so a huge
		// unknown key (or value) costs nothing more than the key scan. Never
		// echo the attacker-controlled key into the error response (a 6MB key
		// would otherwise be reflected twice and spike the heap).
		if !bytes.Equal(key, dmRelayKeyToAccountID) && !bytes.Equal(key, dmRelayKeyFrame) {
			return apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败：请求包含不支持的顶层字段").
				WithDetails(apierr.Detail{Message: "unexpected top-level property", Location: "body"})
		}
		skipWS()
		if i >= len(trimmed) || trimmed[i] != ':' {
			return dmRelayShapeError("请求体必须是合法 JSON 对象")
		}
		i++
		skipWS()
		valEnd, ok := skipJSONValue(trimmed, i)
		if !ok {
			return dmRelayShapeError("请求体必须是合法 JSON 对象")
		}
		i = valEnd
		if bytes.Equal(key, dmRelayKeyToAccountID) {
			if seenTo {
				return apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败：重复字段 toAccountId").
					WithDetails(apierr.Detail{Message: "duplicate property toAccountId", Location: "body"})
			}
			seenTo = true
		} else {
			if seenFrame {
				return apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败：重复字段 frame").
					WithDetails(apierr.Detail{Message: "duplicate property frame", Location: "body"})
			}
			seenFrame = true
		}
		skipWS()
		if i < len(trimmed) && trimmed[i] == ',' {
			i++
			continue
		}
		if i < len(trimmed) && trimmed[i] == '}' {
			i++
			break
		}
		return dmRelayShapeError("请求体必须是合法 JSON 对象")
	}
	skipWS()
	if i != len(trimmed) {
		return dmRelayShapeError("请求体必须是合法 JSON 对象")
	}
	if !seenTo {
		return apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败：缺少必填字段 toAccountId").
			WithDetails(apierr.Detail{Message: "expected required property toAccountId to be present", Location: "body"})
	}
	if !seenFrame {
		return apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败：缺少必填字段 frame").
			WithDetails(apierr.Detail{Message: "expected required property frame to be present", Location: "body"})
	}
	return nil
}

// frameExceedsLineLimit reports whether raw contains at least maxLines line
// breaks (CR, LF, or CRLF counting as one) — i.e. more than maxLines SSE data
// lines. It stops scanning as soon as the limit is reached, so a 6MiB
// newline-padded frame costs O(maxLines) and allocates nothing.
func frameExceedsLineLimit(raw []byte, maxLines int) bool {
	breaks := 0
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '\n':
			breaks++
		case '\r':
			breaks++
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
			}
		default:
			continue
		}
		if breaks >= maxLines {
			return true
		}
	}
	return false
}

// skipJSONString returns the index just past the JSON string starting at i
// (which must be '"'). Backslash escapes are skipped pairwise.
func skipJSONString(data []byte, i int) (int, bool) {
	if i >= len(data) || data[i] != '"' {
		return 0, false
	}
	for j := i + 1; j < len(data); j++ {
		switch data[j] {
		case '\\':
			j++
		case '"':
			return j + 1, true
		}
	}
	return 0, false
}

// skipJSONValue returns the index just past the JSON value starting at i by
// tracking string/nesting depth (the body has already been syntax-validated by
// the struct unmarshal, so this is a pure byte scan with zero allocations).
func skipJSONValue(data []byte, i int) (int, bool) {
	if i >= len(data) {
		return 0, false
	}
	if data[i] == '"' {
		return skipJSONString(data, i)
	}
	depth := 0
	for j := i; j < len(data); j++ {
		switch data[j] {
		case '"':
			end, ok := skipJSONString(data, j)
			if !ok {
				return 0, false
			}
			j = end - 1
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return j, true
			}
			depth--
			if depth == 0 {
				return j + 1, true
			}
		case ',', ' ', '\t', '\n', '\r':
			if depth == 0 {
				return j, true
			}
		}
	}
	if depth == 0 {
		return len(data), true
	}
	return 0, false
}

// dmRelayShapeError returns the contract's 422 E_VALIDATION for schema-shaped
// frame errors (missing frame / frame not an object / malformed JSON object).
func dmRelayShapeError(message string) *apierr.Error {
	return apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "请求参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: "body.frame"})
}

// dmRelayTooLargeError returns 400 E_VALIDATION for an oversized frame or one
// exceeding the line limit (the 6MiB+64KiB request body cap is enforced by huma
// and returns 413).
func dmRelayTooLargeError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请求参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

// buildDMRelayData builds the wrapped relay data JSON:
//
//	{"type":"dm.relay","fromAccountId":...,"toAccountId":...,"frame":<raw client frame>}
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
