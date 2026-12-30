// Event subscriptions, publish, and SSE stream (contract §3):
//
//	POST   /api/chat/events/subscriptions
//	GET    /api/chat/events/subscriptions?from=
//	DELETE /api/chat/events/subscriptions/{subid}?from=
//	POST   /api/chat/events/publish
//	GET    /api/chat/events/stream   (SSE, chat Bearer; Last-Event-Id/since replay)
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("trade-events", registerTradeEventOperations) }

func registerTradeEventOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID:   "chat-events-subscription-create",
		Method:        http.MethodPost,
		Path:          "/api/chat/events/subscriptions",
		Summary:       "创建事件订阅",
		Description:   "请求 {subid, from, topic}：subid 1..64 / from 1..128 / topic 1..200（^[A-Za-z0-9._:-]+$）。主题 ACL：product:<productId>:orders 任意登录可订；order:<orderId> 仅该订单买卖双方；account:<accountId> 仅本人；session:* 仅本人。同 account+from+subid 幂等返回既有；同 account+subid 不同 from 409 E_SUBSCRIPTION_EXISTS。",
		Tags:          []string{"chat", "events"},
		Middlewares:   noStore,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatEventSubscriptionCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-events-subscriptions-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/events/subscriptions",
		Summary:     "列出事件订阅",
		Description: "返回当前账号的订阅列表；from 为空返回全部，否则按 from 过滤。",
		Tags:        []string{"chat", "events"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatEventSubscriptionsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-events-subscription-delete",
		Method:      http.MethodDelete,
		Path:        "/api/chat/events/subscriptions/{subid}",
		Summary:     "删除事件订阅",
		Description: "按 subid（可选 from 限定）删除当前账号的订阅；不存在也返回 200 幂等。",
		Tags:        []string{"chat", "events"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatEventSubscriptionDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-events-publish",
		Method:      http.MethodPost,
		Path:        "/api/chat/events/publish",
		Summary:     "发布 session 主题事件",
		Description: "请求 {topic, data}；topic 必须 session: 前缀（否则 403 E_TOPIC_FORBIDDEN）；data 任意 JSON ≤32KB；事件仅本人命名空间可订阅/收到；返回 {event:{seq,topic,data,createdAt}}。",
		Tags:        []string{"chat", "events"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatEventPublish)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-events-stream",
		Method:      http.MethodGet,
		Path:        "/api/chat/events/stream",
		Summary:     "SSE 交易事件流",
		Description: "chat Bearer SSE：连接建立时自动订阅 account:<selfId> 与当前账号全部订阅主题；支持 Last-Event-Id 请求头或 ?since=<seq> 补发（seq 升序；越界游标自动钳制到当前 event_log 最大 seq），随后实时推送 `event: trade-event`（id 为 event_log seq）。临时 DM 中继帧以独立 `event: dm-relay` 推送（不带 `id:`，不参与补发/游标/去重；data 含进程内 seq 与 from=dm:<senderAccountId>）。每 15s `: keep-alive`；鉴权失败 401；同账号最多 4 条/进程最多 128 条 SSE 连接，超限 429 E_RATE_LIMITED。",
		Tags:        []string{"chat", "events"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 429, 500, 503},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "SSE 事件流（event: trade-event，id 为 event_log seq；另含独立事件 event: dm-relay，不带 id）",
				Content: map[string]*huma.MediaType{
					"text/event-stream": {Schema: &huma.Schema{Type: huma.TypeString}},
				},
			},
		},
	}, a.chatEventStream)
	// Stamp the Retry-After header schema on the 429 response: the connection
	// cap 429 carries Retry-After: 1 (same header contract as the relay tells
	// clients to honor). defineErrors overwrites custom Responses entries for
	// codes listed in Errors, so the header is added after registration.
	if op := humaAPI.OpenAPI().Paths["/api/chat/events/stream"]; op != nil && op.Get != nil {
		if resp := op.Get.Responses["429"]; resp != nil {
			resp.Headers = map[string]*huma.Param{
				"Retry-After": {Schema: &huma.Schema{Type: huma.TypeString}},
			}
		}
	}
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type chatEventSubscriptionCreateInput struct {
	Body struct {
		Subid string `json:"subid" doc:"订阅标识（1..64，^[A-Za-z0-9._:-]+$）"`
		From  string `json:"from" doc:"订阅来源（1..128）"`
		Topic string `json:"topic" doc:"主题（1..200，^[A-Za-z0-9._:-]+$）"`
	}
}

type chatEventSubscriptionCreateOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Subscription tradeSubscriptionDTO `json:"subscription"`
	}
}

type chatEventSubscriptionsListInput struct {
	From string `query:"from,omitempty" doc:"按 from 过滤"`
}

type chatEventSubscriptionsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []tradeSubscriptionDTO `json:"items"`
	}
}

type chatEventSubscriptionDeleteInput struct {
	Subid string `path:"subid" doc:"订阅标识"`
	From  string `query:"from,omitempty" doc:"from 限定（可选）"`
}

type chatEventSubscriptionDeleteOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok"`
	}
}

type chatEventPublishInput struct {
	Body struct {
		Topic string          `json:"topic" doc:"必须 session: 前缀"`
		Data  json.RawMessage `json:"data" doc:"任意 JSON（≤32KB）"`
	}
}

type chatEventPublishOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Event struct {
			Seq       int64           `json:"seq"`
			Topic     string          `json:"topic"`
			Data      json.RawMessage `json:"data"`
			CreatedAt time.Time       `json:"createdAt"`
		} `json:"event"`
	}
}

type chatEventStreamInput struct {
	Since  string `query:"since,omitempty" doc:"从该 seq 之后补发（也可用 Last-Event-Id 请求头）；两者都缺省时只推实时事件"`
	LastID string `header:"Last-Event-Id" doc:"上次收到的 seq（优先于 query.since）"`
}

// ---------------------------------------------------------------------------
// topic ACL
// ---------------------------------------------------------------------------

func (a *api) tradeAuthorizeTopic(ctx context.Context, snap session.Snapshot, topic string) *apierr.Error {
	switch {
	case strings.HasPrefix(topic, "product:") && strings.HasSuffix(topic, ":orders"):
		// product:<productId>:orders — any authenticated account.
		productID := strings.TrimSuffix(strings.TrimPrefix(topic, "product:"), ":orders")
		if strings.Contains(productID, ":") || productID == "" {
			return tradeValidationError("topic 非法", "body.topic")
		}
		return nil
	case strings.HasPrefix(topic, "order:"):
		orderID := strings.TrimPrefix(topic, "order:")
		if !tradeIDPattern.MatchString(orderID) {
			return tradeValidationError("topic 非法", "body.topic")
		}
		order, err := a.queries.GetTradeOrderByID(ctx, orderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "订单不存在")
		}
		if err != nil {
			return internalError(a.logger, "events authorize order topic", err)
		}
		if order.BuyerAccountID != snap.AccountID && order.SellerAccountID != snap.AccountID {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "无权订阅该订单主题").
				WithHint("order:<id> 仅该订单买方/卖方可订阅")
		}
		return nil
	case strings.HasPrefix(topic, "account:"):
		accountID := strings.ToLower(strings.TrimPrefix(topic, "account:"))
		if !tradeIDPattern.MatchString(accountID) {
			return tradeValidationError("topic 非法", "body.topic")
		}
		if accountID != strings.ToLower(snap.AccountID) {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能订阅本人的账户主题").
				WithHint("account:<id> 仅本人 accountId 可订阅")
		}
		return nil
	case strings.HasPrefix(topic, "session:"):
		// Session topics live in the caller's own namespace; only the owner
		// can subscribe/receive/publish. Nothing more to check here.
		return nil
	default:
		return apierr.New(http.StatusForbidden, apierr.CodeTopicForbidden, "不允许订阅该主题").
			WithHint("支持的主题：product:<id>:orders、order:<id>、account:<id>、session:*")
	}
}

// ---------------------------------------------------------------------------
// subscription handlers
// ---------------------------------------------------------------------------

func (a *api) chatEventSubscriptionCreate(ctx context.Context, in *chatEventSubscriptionCreateInput) (*chatEventSubscriptionCreateOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	subid := strings.TrimSpace(in.Body.Subid)
	from := strings.TrimSpace(in.Body.From)
	topic := strings.TrimSpace(in.Body.Topic)
	if !tradeSubidPattern.MatchString(subid) {
		return nil, tradeValidationError("subid 必须是 1..64 位 [A-Za-z0-9._:-]", "body.subid")
	}
	if n := utf8.RuneCountInString(from); n < 1 || n > 128 {
		return nil, tradeValidationError("from 长度必须在 1 到 128 之间", "body.from")
	}
	if !tradeTopicPattern.MatchString(topic) {
		return nil, tradeValidationError("topic 必须是 1..200 位 [A-Za-z0-9._:-]", "body.topic")
	}
	if aclErr := a.tradeAuthorizeTopic(ctx, snap, topic); aclErr != nil {
		return nil, aclErr
	}
	// Idempotent lookup by subid for this account.
	existing, err := a.queries.GetEventSubscriptionBySubid(ctx, sqlcgen.GetEventSubscriptionBySubidParams{
		AccountID: snap.AccountID, Subid: subid,
	})
	switch {
	case err == nil:
		if existing.FromRef != from {
			return nil, apierr.New(http.StatusConflict, apierr.CodeSubscriptionExists,
				"该 subid 已被其它 from 占用").
				WithHint("同 account+subid 只能对应一个 from；请更换 subid 或先删除旧订阅").
				WithDetails(apierr.Detail{Message: "existing from=" + existing.FromRef, Location: "body.from"})
		}
		out := &chatEventSubscriptionCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
		out.Body.Subscription = tradeSubscriptionDTO{
			Subid: existing.Subid, From: existing.FromRef, Topic: existing.Topic, CreatedAt: existing.CreatedAt.Time,
		}
		return out, nil
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return nil, internalError(a.logger, "events lookup subscription", err)
	}
	row, err := a.queries.InsertEventSubscription(ctx, sqlcgen.InsertEventSubscriptionParams{
		ID: randomUUIDv4(), AccountID: snap.AccountID, Subid: subid, FromRef: from, Topic: topic,
	})
	if err != nil {
		if isUniqueViolation(err) {
			if existing, lookupErr := a.queries.GetEventSubscriptionBySubid(ctx, sqlcgen.GetEventSubscriptionBySubidParams{
				AccountID: snap.AccountID, Subid: subid,
			}); lookupErr == nil {
				if existing.FromRef != from {
					return nil, apierr.New(http.StatusConflict, apierr.CodeSubscriptionExists, "该 subid 已被其它 from 占用")
				}
				out := &chatEventSubscriptionCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
				out.Body.Subscription = tradeSubscriptionDTO{
					Subid: existing.Subid, From: existing.FromRef, Topic: existing.Topic, CreatedAt: existing.CreatedAt.Time,
				}
				return out, nil
			}
		}
		return nil, internalError(a.logger, "events insert subscription", err)
	}
	out := &chatEventSubscriptionCreateOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Subscription = tradeSubscriptionDTO{
		Subid: row.Subid, From: row.FromRef, Topic: row.Topic, CreatedAt: row.CreatedAt.Time,
	}
	return out, nil
}

func (a *api) chatEventSubscriptionsList(ctx context.Context, in *chatEventSubscriptionsListInput) (*chatEventSubscriptionsListOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListEventSubscriptionsByAccount(ctx, sqlcgen.ListEventSubscriptionsByAccountParams{
		AccountID: snap.AccountID, FromRef: strings.TrimSpace(in.From),
	})
	if err != nil {
		return nil, internalError(a.logger, "events list subscriptions", err)
	}
	out := &chatEventSubscriptionsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]tradeSubscriptionDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, tradeSubscriptionDTO{
			Subid: row.Subid, From: row.FromRef, Topic: row.Topic, CreatedAt: row.CreatedAt.Time,
		})
	}
	return out, nil
}

func (a *api) chatEventSubscriptionDelete(ctx context.Context, in *chatEventSubscriptionDeleteInput) (*chatEventSubscriptionDeleteOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	subid := strings.TrimSpace(in.Subid)
	if !tradeSubidPattern.MatchString(subid) {
		return nil, tradeValidationError("subid 必须是 1..64 位 [A-Za-z0-9._:-]", "path.subid")
	}
	if _, err := a.queries.DeleteEventSubscription(ctx, sqlcgen.DeleteEventSubscriptionParams{
		AccountID: snap.AccountID, Subid: subid, FromRef: strings.TrimSpace(in.From),
	}); err != nil {
		return nil, internalError(a.logger, "events delete subscription", err)
	}
	out := &chatEventSubscriptionDeleteOutput{CacheControl: "no-store"}
	out.Body.OK = true
	return out, nil
}

// ---------------------------------------------------------------------------
// publish
// ---------------------------------------------------------------------------

func (a *api) chatEventPublish(ctx context.Context, in *chatEventPublishInput) (*chatEventPublishOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	topic := strings.TrimSpace(in.Body.Topic)
	if !strings.HasPrefix(topic, "session:") || !tradeTopicPattern.MatchString(topic) || len(topic) > 200 {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeTopicForbidden, "只能发布本人 session: 命名空间的主题").
			WithHint("publish 仅允许 session: 前缀（账户间传递请走 product/order/account 事件）")
	}
	rawData := strings.TrimSpace(string(in.Body.Data))
	if rawData == "" {
		return nil, tradeValidationError("data 必填", "body.data")
	}
	if len(rawData) > tradeMaxPublishBytes {
		return nil, tradeValidationError("data 超过 32KB 上限", "body.data")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, in.Body.Data); err != nil {
		return nil, tradeValidationError("data 必须是合法 JSON", "body.data")
	}
	if compact.Len() > tradeMaxPublishBytes {
		return nil, tradeValidationError("data 超过 32KB 上限", "body.data")
	}
	payload := json.RawMessage(compact.Bytes())
	ev, err := tradeInsertEvent(ctx, a.queries, topic, snap.AccountID, payload)
	if err != nil {
		return nil, internalError(a.logger, "events publish insert", err)
	}
	a.tradeBroadcastEvent(ctx, ev)
	out := &chatEventPublishOutput{CacheControl: "no-store"}
	out.Body.Event.Seq = ev.Seq
	out.Body.Event.Topic = ev.Topic
	out.Body.Event.Data = ev.Data
	out.Body.Event.CreatedAt = ev.CreatedAt
	return out, nil
}

// ---------------------------------------------------------------------------
// SSE stream
// ---------------------------------------------------------------------------

func (a *api) chatEventStream(ctx context.Context, in *chatEventStreamInput) (*huma.StreamResponse, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	accountID := snap.AccountID
	// Determine replay cursor: Last-Event-Id header wins over ?since=. A stream
	// with neither carries real-time events only (no historical replay).
	since := int64(0)
	hasSince := false
	if raw := strings.TrimSpace(in.Since); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			return nil, tradeValidationError("since 必须是非负整数 seq", "query.since")
		}
		since = parsed
		hasSince = true
	}
	if raw := strings.TrimSpace(in.LastID); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			return nil, tradeValidationError("Last-Event-Id 必须是非负整数 seq", "header.Last-Event-Id")
		}
		since = parsed
		hasSince = true
	}
	if since < 0 {
		since = 0
	}
	if hasSince {
		// Clamp an out-of-range cursor to the current event_log head. A cursor
		// beyond the newest persisted seq (e.g. one polluted by a stale client
		// that stored a transient dm-relay seq) would otherwise skip every live
		// trade-event forever (`frame.Seq <= since` in sent()).
		maxSeq, maxErr := a.queries.GetMaxEventLogSeq(ctx)
		if maxErr != nil {
			return nil, internalError(a.logger, "events stream load max seq", maxErr)
		}
		if since > maxSeq {
			since = maxSeq
		}
	}

	// Register the live connection BEFORE snapshotting subscriptions and
	// querying the backlog. Any event broadcast during the snapshot/replay
	// query therefore lands in conn.frames and is drained after replay (with
	// seq-based de-duplication) instead of being lost in the gap.
	conn, ok := a.tradeEvents.register(accountID)
	if !ok {
		limitErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited,
			"事件流连接数已达上限，请关闭其它页面或稍后重试").
			WithHint("同一账号最多 4 条 SSE 连接，进程最多 128 条").
			WithAction("请关闭多余的事件流连接后重试")
		return nil, huma.ErrorWithHeaders(limitErr, http.Header{"Retry-After": {"1"}})
	}
	fail := func(err *apierr.Error) (*huma.StreamResponse, error) {
		a.tradeEvents.unregister(conn)
		return nil, err
	}

	subs, err := a.queries.ListEventSubscriptionsByAccount(ctx, sqlcgen.ListEventSubscriptionsByAccountParams{
		AccountID: accountID, FromRef: "",
	})
	if err != nil {
		return fail(internalError(a.logger, "events stream load subscriptions", err))
	}
	topics := make([]string, 0, len(subs))
	for _, sub := range subs {
		topics = append(topics, sub.Topic)
	}
	accountTopic := "account:" + accountID

	// Paginate the backlog (LIMIT 500 per batch, up to 20 batches) so a large
	// gap is not silently truncated.
	var replay []sqlcgen.ListEventLogSinceRow
	if hasSince {
		cursor := since
		for batch := 0; batch < 20; batch++ {
			rows, listErr := a.queries.ListEventLogSince(ctx, sqlcgen.ListEventLogSinceParams{
				Since:        cursor,
				Topics:       topics,
				AccountTopic: accountTopic,
				AccountID:    accountID,
			})
			if listErr != nil {
				return fail(internalError(a.logger, "events stream load backlog", listErr))
			}
			replay = append(replay, rows...)
			if len(rows) < 500 {
				break
			}
			cursor = rows[len(rows)-1].Seq
		}
	}

	// Build the replay frames (matching each event to every subscription that
	// covers its topic; account:<self> events are always delivered).
	type topicSub struct{ subid, from string }
	subsByTopic := map[string][]topicSub{}
	for _, sub := range subs {
		subsByTopic[sub.Topic] = append(subsByTopic[sub.Topic], topicSub{subid: sub.Subid, from: sub.FromRef})
	}
	replayFrames := make([]tradeEventFrame, 0, len(replay))
	for _, ev := range replay {
		if ev.Topic == accountTopic {
			replayFrames = append(replayFrames, tradeEventFrame{
				Seq: ev.Seq, Topic: ev.Topic, Data: ev.Data, CreatedAt: ev.CreatedAt.Time,
			})
			continue
		}
		for _, sub := range subsByTopic[ev.Topic] {
			replayFrames = append(replayFrames, tradeEventFrame{
				Seq: ev.Seq, Topic: ev.Topic, Subid: sub.subid, From: sub.from, Data: ev.Data, CreatedAt: ev.CreatedAt.Time,
			})
		}
	}

	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer a.tradeEvents.unregister(conn)
		hctx.SetHeader("Content-Type", "text/event-stream; charset=utf-8")
		hctx.SetHeader("Cache-Control", "no-cache")
		hctx.SetHeader("X-Accel-Buffering", "no")
		hctx.SetHeader("Referrer-Policy", "no-referrer")
		writer := hctx.BodyWriter()
		if _, err := io.WriteString(writer, "retry: 3000\n\n"); err != nil {
			return
		}
		writeFrame := func(frame tradeEventFrame) error {
			eventName := frame.EventName
			if eventName == "" {
				eventName = "trade-event"
			}
			if frame.isRelay() {
				// Relay frames carry pre-built raw JSON data (built from client
				// frame bytes verbatim in the relay handler). The wire envelope
				// and multi-line SSE data framing are written straight to the
				// response writer (streaming, no full-frame bytes.Buffer copy):
				// a blocked socket does not pin a ~6MiB per-connection copy on
				// the Go heap. Only the ~200B envelope header is built.
				// Transient DM relay frames deliberately omit the `id:` line:
				// browser EventSource records any `id:` as lastEventId and would
				// resend a process-local relay seq as Last-Event-Id, poisoning
				// the event_log replay cursor. Their seq lives in data.seq only.
				//
				// The client frame may contain raw JSON whitespace newlines
				// (pretty-printed frames). Per the SSE spec every line of a
				// multi-line data field MUST be prefixed with `data: `, and
				// clients join the lines with LF; emit one data: line per
				// payload line so the reassembled JSON stays byte-exact at LF /
				// CRLF boundaries (a line ends at CR, LF or CRLF).
				if err := writeRelaySSEEvent(writer, eventName, frame); err != nil {
					return err
				}
			} else {
				// Persisted trade-event frames keep the baseline json.Marshal
				// (HTML-escaping) behavior.
				payload, err := json.Marshal(frame)
				if err != nil {
					return err
				}
				if _, err := fmt.Fprintf(writer, "event: %s\nid: %d\ndata: %s\n\n", eventName, frame.Seq, payload); err != nil {
					return err
				}
			}
			flushWriter(writer)
			return nil
		}
		// frameKey de-duplicates the same event delivered to multiple
		// subscriptions, and replay-vs-live overlap. Keyed on (seq, topic,
		// subid, from) because one event_log row fans out to several
		// subscription frames sharing the same seq.
		type frameKey struct {
			seq   int64
			topic string
			subid string
			from  string
		}
		seen := make(map[frameKey]bool, len(replayFrames)+32)
		sent := func(frame tradeEventFrame) bool {
			// Relay frames are transient and never deduped/replayed: their
			// seq lives outside the event_log cursor space.
			if frame.isRelay() {
				return false
			}
			key := frameKey{seq: frame.Seq, topic: frame.Topic, subid: frame.Subid, from: frame.From}
			if frame.Seq <= since || seen[key] {
				return true
			}
			seen[key] = true
			return false
		}
		maxSentSeq := since
		for _, frame := range replayFrames {
			if sent(frame) {
				continue
			}
			if err := writeFrame(frame); err != nil {
				return
			}
			if !frame.isRelay() && frame.Seq > maxSentSeq {
				maxSentSeq = frame.Seq
			}
		}
		// Drain live events buffered while the backlog query ran; the same
		// `sent` key set drops anything already written from the replay.
		drainBuffered := func() error {
			for {
				select {
				case frame, ok := <-conn.frames:
					if !ok {
						return io.EOF
					}
					if sent(frame) {
						a.tradeEvents.releaseQueuedBytes(conn, frame)
						continue
					}
					writeErr := writeFrame(frame)
					// Bytes stay charged until the frame has actually been
					// written (or writing failed and the stream is closing).
					a.tradeEvents.releaseQueuedBytes(conn, frame)
					if writeErr != nil {
						return writeErr
					}
					if !frame.isRelay() && frame.Seq > maxSentSeq {
						maxSentSeq = frame.Seq
					}
				case frame, ok := <-conn.relayFrames:
					if !ok {
						return io.EOF
					}
					writeErr := writeFrame(frame)
					a.tradeEvents.releaseRelayQueuedBytes(conn, frame)
					if writeErr != nil {
						return writeErr
					}
				default:
					return nil
				}
			}
		}
		if err := drainBuffered(); err != nil {
			if !errors.Is(err, io.EOF) {
				return
			}
			return
		}
		flushWriter(writer)
		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()
		for {
			select {
			case <-hctx.Context().Done():
				return
			case frame, ok := <-conn.frames:
				if !ok {
					return
				}
				if sent(frame) {
					a.tradeEvents.releaseQueuedBytes(conn, frame)
					continue
				}
				writeErr := writeFrame(frame)
				a.tradeEvents.releaseQueuedBytes(conn, frame)
				if writeErr != nil {
					return
				}
				if !frame.isRelay() && frame.Seq > maxSentSeq {
					maxSentSeq = frame.Seq
				}
				// Bounded memory: drop seen keys far behind the newest seq.
				if len(seen) > 8192 {
					for key := range seen {
						if key.seq <= maxSentSeq-4096 {
							delete(seen, key)
						}
					}
				}
			case frame, ok := <-conn.relayFrames:
				if !ok {
					return
				}
				writeErr := writeFrame(frame)
				a.tradeEvents.releaseRelayQueuedBytes(conn, frame)
				if writeErr != nil {
					return
				}
			case <-heartbeat.C:
				if _, err := io.WriteString(writer, ": keep-alive\n\n"); err != nil {
					return
				}
				flushWriter(writer)
			}
		}
	}}, nil
}

// writeRelaySSEEvent writes a transient dm-relay SSE event without building
// the full serialized payload in memory. The fixed envelope (seq/topic/subid/
// from/data/createdAt) and the raw client frame are streamed through an SSE
// multi-line data writer, so a slow/blocked connection holds only the frame's
// shared Data slice (already budgeted once per delivered connection in the
// hub), not a second ~6MiB per-connection bytes.Buffer copy.
func writeRelaySSEEvent(w io.Writer, eventName string, frame tradeEventFrame) error {
	head, err := json.Marshal(struct {
		Seq   int64  `json:"seq"`
		Topic string `json:"topic"`
		Subid string `json:"subid"`
		From  string `json:"from"`
	}{Seq: frame.Seq, Topic: frame.Topic, Subid: frame.Subid, From: frame.From})
	if err != nil {
		return err
	}
	created, err := json.Marshal(frame.CreatedAt)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\n", eventName); err != nil {
		return err
	}
	sw := &sseDataWriter{w: w}
	sw.write(head[:len(head)-1]) // drop closing '}'
	sw.writeString(`,"data":`)
	sw.write(frame.Data)
	sw.writeString(`,"createdAt":`)
	sw.write(created)
	sw.writeString("}")
	return sw.finish()
}

// sseDataWriter streams a multi-line SSE `data:` payload: it emits `data: `
// once per line, treating CR, LF and CRLF as one line break and normalizing
// the payload's line endings to LF on the wire (SSE clients rejoin data lines
// with LF). It never allocates a copy of the payload.
type sseDataWriter struct {
	w         io.Writer
	lineOpen  bool // `data: ` already emitted for the current line
	pendingCR bool // previous chunk ended with CR: swallow a leading LF next
}

func (d *sseDataWriter) write(p []byte) error {
	for len(p) > 0 {
		if d.pendingCR {
			d.pendingCR = false
			if p[0] == '\n' {
				p = p[1:]
				continue
			}
		}
		i := bytes.IndexAny(p, "\r\n")
		if i < 0 {
			if err := d.writeChunk(p); err != nil {
				return err
			}
			return nil
		}
		if i > 0 {
			if err := d.writeChunk(p[:i]); err != nil {
				return err
			}
		}
		if err := d.endLine(); err != nil {
			return err
		}
		if p[i] == '\r' {
			if i+1 < len(p) {
				if p[i+1] == '\n' {
					p = p[i+2:]
				} else {
					p = p[i+1:]
				}
			} else {
				d.pendingCR = true
				return nil
			}
		} else {
			p = p[i+1:]
		}
	}
	return nil
}

// writeChunk writes bytes with no line breaks, prefixing `data: ` when a new
// logical line starts.
func (d *sseDataWriter) writeChunk(p []byte) error {
	if !d.lineOpen {
		if _, err := io.WriteString(d.w, "data: "); err != nil {
			return err
		}
		d.lineOpen = true
	}
	_, err := d.w.Write(p)
	return err
}

// endLine terminates the current logical line with LF (emitting an empty
// `data: ` line if the current line has no content).
func (d *sseDataWriter) endLine() error {
	if !d.lineOpen {
		if _, err := io.WriteString(d.w, "data: "); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(d.w, "\n"); err != nil {
		return err
	}
	d.lineOpen = false
	return nil
}

func (d *sseDataWriter) writeString(s string) error { return d.write([]byte(s)) }

func (d *sseDataWriter) finish() error {
	// Terminate the final (possibly empty) line and the event block.
	if err := d.endLine(); err != nil {
		return err
	}
	_, err := io.WriteString(d.w, "\n")
	return err
}

// writeSSEEventData writes an SSE event whose data payload may span multiple
// lines (SSE spec §9.2.6: each line of a multi-line data field is a separate
// `data:` field; clients concatenate them with LF after stripping one optional
// leading space). It does not emit an `id:` line.
//
// Payload bytes (including raw U+2028/U+2029 and any JSON whitespace) are
// copied verbatim; only CR / LF / CRLF are used as SSE line boundaries, so a
// line ending inside the payload is preserved as LF on the reassembled data.
func writeSSEEventData(w io.Writer, eventName string, data []byte) error {
	if _, err := fmt.Fprintf(w, "event: %s\n", eventName); err != nil {
		return err
	}
	sw := &sseDataWriter{w: w}
	if err := sw.write(data); err != nil {
		return err
	}
	return sw.finish()
}
