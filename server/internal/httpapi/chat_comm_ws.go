// 零存储通讯 WebSocket 通道（GET /api/chat/ws，内存 hub，无持久化）。
//
// 连接后客户端首帧 10s 内发送 {"type":"hello","token":"<chat bearer>"}；成功回
// {"type":"hello.ok","account":{...}}；失败 close 4001/4401。此后纯 JSON 文本帧：
//   - relay：定向中继（无离线队列、6MiB、每账号 600 帧/分 burst 60）；
//   - channel.publish / channel.subscribe / channel.unsubscribe：ML-DSA-65 验签 +
//     channel=base64url(sha3_256(signPubRaw)) + ts±5min 订阅 fan-out；
//   - host.register / host.request / host.response：用户子域 HTTP 网关。
//
// 服务端不落库、不存任何消息/公钥/事件/离线队列；进程重启即清空。
package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	commMaxMessageBytes        = 8 << 20
	commMaxFrameBytes          = 6 << 20
	commMaxQueuedBytesPerConn  = 8 << 20
	commMaxRelayRatePerMinute  = 600
	commMaxRelayRateBurst      = 60
	commHelloTimeout           = 10 * time.Second
	commWriteTimeout           = 10 * time.Second
	commHostResponseMaxBody    = 4 << 20
	commChannelSubQueueSlots   = 16
	commChannelSubQueueBytes   = 8 << 20
	commChannelHeartbeatPeriod = 15 * time.Second
)

// close codes for pre-auth / handshake failures.
const (
	commCloseHandshakeTimeout websocket.StatusCode = 4001
	commCloseUnauthorized     websocket.StatusCode = 4401
)

// commHub is the in-memory connection/channel/host-request registry. It never
// persists anything and never queues offline: frames for absent accounts are
// reported as offline and dropped.
type commHub struct {
	mu          sync.Mutex
	conns       map[string]map[*commConn]struct{}
	channels    map[string]map[*commSubscriber]struct{}
	pendingHost map[string]commPendingHost
	nextID      atomic.Int64
}

type commPendingHost struct {
	accountID string
	resp      chan hostResult
}

func newCommHub() *commHub {
	return &commHub{
		conns:       map[string]map[*commConn]struct{}{},
		channels:    map[string]map[*commSubscriber]struct{}{},
		pendingHost: map[string]commPendingHost{},
	}
}

type commConn struct {
	id        int64
	accountID string
	send      chan []byte
	queued    atomic.Int64
	closed    chan struct{}
	closeOnce sync.Once
	host      atomic.Bool
	mu        sync.Mutex
	// subs is the set of channels this connection subscribed to; kept for O(k)
	// cleanup on connection close.
	subs map[string]map[*commSubscriber]struct{}
}

func (c *commConn) isClosed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

func (c *commConn) signalClosed() {
	c.closeOnce.Do(func() { close(c.closed) })
}

// enqueue queues one serialized message for the connection without blocking.
// It returns false when the connection is closed or its byte budget would be
// exceeded (slow consumer drop; the frame is never queued offline).
func (c *commConn) enqueue(payload []byte) bool {
	if c.isClosed() {
		return false
	}
	size := int64(len(payload))
	if size > commMaxQueuedBytesPerConn {
		return false
	}
	for {
		cur := c.queued.Load()
		if cur+size > commMaxQueuedBytesPerConn {
			return false
		}
		if c.queued.CompareAndSwap(cur, cur+size) {
			break
		}
	}
	select {
	case c.send <- payload:
		return true
	case <-c.closed:
		c.queued.Add(-size)
		return false
	default:
		c.queued.Add(-size)
		return false
	}
}

// commSubscriber is one channel subscription: either a WebSocket connection or
// a REST SSE stream. Both share the same in-memory queue budget accounting.
type commSubscriber struct {
	conn      *commConn
	sse       chan []byte
	sseQueued atomic.Int64
	closed    chan struct{}
	closeOnce sync.Once
}

func newSSESubscriber() *commSubscriber {
	return &commSubscriber{
		sse:    make(chan []byte, commChannelSubQueueSlots),
		closed: make(chan struct{}),
	}
}

func (s *commSubscriber) isClosed() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

func (s *commSubscriber) signalClosed() {
	s.closeOnce.Do(func() { close(s.closed) })
}

func (s *commSubscriber) enqueue(payload []byte) bool {
	if s.conn != nil {
		return s.conn.enqueue(payload)
	}
	if s.isClosed() {
		return false
	}
	size := int64(len(payload))
	if size > commChannelSubQueueBytes {
		return false
	}
	for {
		cur := s.sseQueued.Load()
		if cur+size > commChannelSubQueueBytes {
			return false
		}
		if s.sseQueued.CompareAndSwap(cur, cur+size) {
			break
		}
	}
	select {
	case s.sse <- payload:
		return true
	case <-s.closed:
		s.sseQueued.Add(-size)
		return false
	default:
		s.sseQueued.Add(-size)
		return false
	}
}

func (h *commHub) register(conn *commConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.conns[conn.accountID]
	if set == nil {
		set = map[*commConn]struct{}{}
		h.conns[conn.accountID] = set
	}
	set[conn] = struct{}{}
}

func (h *commHub) unregister(conn *commConn) {
	h.mu.Lock()
	if set := h.conns[conn.accountID]; set != nil {
		delete(set, conn)
		if len(set) == 0 {
			delete(h.conns, conn.accountID)
		}
	}
	conn.mu.Lock()
	for channel, subs := range conn.subs {
		if set := h.channels[channel]; set != nil {
			for sub := range subs {
				delete(set, sub)
			}
			if len(set) == 0 {
				delete(h.channels, channel)
			}
		}
	}
	conn.subs = nil
	conn.mu.Unlock()
	h.mu.Unlock()
	conn.signalClosed()
}

// accountConns returns a snapshot of one account's active connections.
func (h *commHub) accountConns(accountID string) []*commConn {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*commConn, 0, len(h.conns[accountID]))
	for conn := range h.conns[accountID] {
		out = append(out, conn)
	}
	return out
}

// hostConns returns the account's connections that registered as host gateway
// connections (host.register). A plain chat connection never receives
// host.request frames.
func (h *commHub) hostConns(accountID string) []*commConn {
	conns := h.accountConns(accountID)
	out := make([]*commConn, 0, len(conns))
	for _, conn := range conns {
		if conn.host.Load() {
			out = append(out, conn)
		}
	}
	return out
}

// deliverRelay queues payload to every live connection of accountID. It returns
// (online, delivered): online is whether any connection existed, delivered is
// whether at least one accepted the frame (slow/full queues are dropped).
func (h *commHub) deliverRelay(accountID string, payload []byte) (online bool, delivered bool) {
	conns := h.accountConns(accountID)
	online = len(conns) > 0
	for _, conn := range conns {
		if conn.enqueue(payload) {
			delivered = true
		}
	}
	return online, delivered
}

// subscribeChannel registers sub for channel (WS connection or SSE stream).
func (h *commHub) subscribeChannel(channel string, sub *commSubscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.channels[channel]
	if set == nil {
		set = map[*commSubscriber]struct{}{}
		h.channels[channel] = set
	}
	set[sub] = struct{}{}
	if sub.conn != nil {
		sub.conn.mu.Lock()
		if sub.conn.subs == nil {
			sub.conn.subs = map[string]map[*commSubscriber]struct{}{}
		}
		if sub.conn.subs[channel] == nil {
			sub.conn.subs[channel] = map[*commSubscriber]struct{}{}
		}
		sub.conn.subs[channel][sub] = struct{}{}
		sub.conn.mu.Unlock()
	}
}

// unsubscribeChannel removes sub from channel.
func (h *commHub) unsubscribeChannel(channel string, sub *commSubscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if set := h.channels[channel]; set != nil {
		delete(set, sub)
		if len(set) == 0 {
			delete(h.channels, channel)
		}
	}
	if sub.conn != nil {
		sub.conn.mu.Lock()
		if connSubs := sub.conn.subs[channel]; connSubs != nil {
			delete(connSubs, sub)
			if len(connSubs) == 0 {
				delete(sub.conn.subs, channel)
			}
		}
		sub.conn.mu.Unlock()
	}
}

// unsubscribeConnChannel removes all subscriptions of conn for channel.
func (h *commHub) unsubscribeConnChannel(conn *commConn, channel string) {
	h.mu.Lock()
	if set := h.channels[channel]; set != nil {
		for sub := range set {
			if sub.conn == conn {
				delete(set, sub)
			}
		}
		if len(set) == 0 {
			delete(h.channels, channel)
		}
	}
	conn.mu.Lock()
	delete(conn.subs, channel)
	conn.mu.Unlock()
	h.mu.Unlock()
}

// removeSubscriber detaches an SSE subscriber from every channel and signals close.
func (h *commHub) removeSubscriber(sub *commSubscriber) {
	h.mu.Lock()
	for channel, subs := range h.channels {
		delete(subs, sub)
		if len(subs) == 0 {
			delete(h.channels, channel)
		}
	}
	h.mu.Unlock()
	sub.signalClosed()
}

func (h *commHub) channelOnline(channel string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.channels[channel]) > 0
}

// publishChannel fans a verified frame out to every subscriber of channel.
// WS subscribers receive {"type":"channel.frame","frame":<frameRaw>}; SSE
// subscribers receive {"frame":<frameRaw>}. It returns (online, delivered):
// online reports whether any subscriber was registered at publish time;
// delivered reports whether at least one accepted the frame.
func (h *commHub) publishChannel(channel string, frameRaw []byte) (online bool, delivered bool) {
	h.mu.Lock()
	subs := make([]*commSubscriber, 0, len(h.channels[channel]))
	for sub := range h.channels[channel] {
		subs = append(subs, sub)
	}
	h.mu.Unlock()
	online = len(subs) > 0
	if !online {
		return false, false
	}
	wsPayload, ssePayload := wrapChannelFrame(frameRaw), wrapSSEChannelFrame(frameRaw)
	for _, sub := range subs {
		switch {
		case sub.conn != nil:
			if sub.enqueue(wsPayload) {
				delivered = true
			}
		default:
			if sub.enqueue(ssePayload) {
				delivered = true
			}
		}
	}
	return online, delivered
}

// ---------------------------------------------------------------------------
// host request/response correlation
// ---------------------------------------------------------------------------

type hostResult struct {
	status  int
	headers map[string][]string
	body    []byte
	bad     bool
}

// dispatchHostRequest registers correlation, enqueues the host.request to all
// host-registered connections of accountID, and waits for the first
// host.response. Returned errCode is "" on success, "OFFLINE" when the account
// has no reachable host connection, or "TIMEOUT" on timeout.
func (h *commHub) dispatchHostRequest(ctx context.Context, accountID, reqID string, requestJSON []byte, timeout time.Duration) (hostResult, string) {
	respCh := make(chan hostResult, 1)
	h.mu.Lock()
	h.pendingHost[reqID] = commPendingHost{accountID: accountID, resp: respCh}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.pendingHost, reqID)
		h.mu.Unlock()
	}()

	delivered := 0
	for _, conn := range h.hostConns(accountID) {
		if conn.enqueue(requestJSON) {
			delivered++
		}
	}
	if delivered == 0 {
		return hostResult{}, "OFFLINE"
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-respCh:
		return res, ""
	case <-timer.C:
		return hostResult{}, "TIMEOUT"
	case <-ctx.Done():
		return hostResult{}, "TIMEOUT"
	}
}

// completeHostResponse resolves the first host.response for reqID. A response
// from a connection of a different account is ignored.
func (h *commHub) completeHostResponse(accountID, reqID string, res hostResult) {
	h.mu.Lock()
	pending, ok := h.pendingHost[reqID]
	if ok && pending.accountID == accountID {
		delete(h.pendingHost, reqID)
	} else {
		ok = false
	}
	h.mu.Unlock()
	if !ok {
		return
	}
	select {
	case pending.resp <- res:
	default:
	}
}

// ---------------------------------------------------------------------------
// WebSocket handler
// ---------------------------------------------------------------------------

type commIncoming struct {
	Type        string          `json:"type"`
	ReqID       json.RawMessage `json:"reqId"`
	Token       string          `json:"token"`
	ToAccountID string          `json:"toAccountId"`
	Frame       json.RawMessage `json:"frame"`
	Channel     string          `json:"channel"`
	Status      int             `json:"status"`
	Headers     json.RawMessage `json:"headers"`
	BodyBase64  string          `json:"bodyBase64"`
}

// chatWebSocket is mounted directly on the chi router at /api/chat/ws.
func (a *api) chatWebSocket(w http.ResponseWriter, r *http.Request) {
	acceptOpts := &websocket.AcceptOptions{}
	for _, origin := range a.chatOrigins() {
		trimmed := strings.TrimRight(strings.TrimSpace(origin), "/")
		if trimmed == "" {
			continue
		}
		acceptOpts.OriginPatterns = append(acceptOpts.OriginPatterns, trimmed)
	}
	conn, err := websocket.Accept(w, r, acceptOpts)
	if err != nil {
		return
	}
	conn.SetReadLimit(commMaxMessageBytes)
	defer conn.CloseNow()

	// First frame: hello within 10s.
	helloCtx, helloCancel := context.WithTimeout(context.Background(), commHelloTimeout)
	msgType, payload, readErr := conn.Read(helloCtx)
	helloCancel()
	if readErr != nil || msgType != websocket.MessageText {
		_ = conn.Close(commCloseHandshakeTimeout, "hello required")
		return
	}
	var hello commIncoming
	if json.Unmarshal(payload, &hello) != nil || hello.Type != "hello" {
		_ = conn.Close(commCloseHandshakeTimeout, "hello required")
		return
	}
	snap, authErr := a.commResolveHelloToken(hello.Token)
	if authErr != nil {
		_ = conn.Close(commCloseUnauthorized, "unauthorized")
		return
	}
	helloOK, _ := json.Marshal(struct {
		Type    string              `json:"type"`
		Account pointsAccountRefDTO `json:"account"`
	}{Type: "hello.ok", Account: pointsAccountDTOFromSnapshot(snap)})
	writeCtx, writeCancel := context.WithTimeout(context.Background(), commWriteTimeout)
	writeErr := conn.Write(writeCtx, websocket.MessageText, helloOK)
	writeCancel()
	if writeErr != nil {
		return
	}

	commConnObj := &commConn{
		id:        a.commHub.nextID.Add(1),
		accountID: snap.AccountID,
		send:      make(chan []byte, 16),
		closed:    make(chan struct{}),
	}
	a.commHub.register(commConnObj)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		a.commHub.unregister(commConnObj)
		_ = conn.CloseNow()
	}()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		for {
			select {
			case <-commConnObj.closed:
				return
			case out := <-commConnObj.send:
				commConnObj.queued.Add(-int64(len(out)))
				wctx, wcancel := context.WithTimeout(ctx, commWriteTimeout)
				werr := conn.Write(wctx, websocket.MessageText, out)
				wcancel()
				if werr != nil {
					commConnObj.signalClosed()
					_ = conn.CloseNow()
					return
				}
			}
		}
	}()

	// Read loop (coder/websocket handles ping/pong/close control frames).
	// Every inbound frame must be text JSON per contract; binary frames are
	// ignored (handlers re-validate JSON shape per frame type).
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			commConnObj.signalClosed()
			_ = conn.CloseNow()
			<-writeDone
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		a.commHandleFrame(ctx, snap, commConnObj, data)
	}
}

// commResolveHelloToken validates the hello token exactly like chatAuthMiddleware
// + chatRequireSession (chat_sessions Bearer, active account, external app gate).
func (a *api) commResolveHelloToken(token string) (session.Snapshot, *apierr.Error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return session.Snapshot{}, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录 FDE2E 账号")
	}
	lookupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	row, err := a.queries.GetChatSessionByTokenHash(lookupCtx, session.HashToken(token))
	if err != nil {
		if errorsIsNoRows(err) {
			return session.Snapshot{}, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录 FDE2E 账号")
		}
		return session.Snapshot{}, internalError(a.logger, "chat ws resolve session", err)
	}
	snap := session.Snapshot{
		SessionID:  row.ID,
		AccountID:  row.AccountID,
		TokenHash:  row.TokenHash,
		ExpiresAt:  row.ExpiresAt.Time,
		CreatedAt:  row.CreatedAt.Time,
		Account:    chatSessionAccount(row),
		AuthSource: session.AuthSourceToken,
	}
	reqCtx := withSession(lookupCtx, snap)
	return a.chatRequireSession(reqCtx)
}

func errorsIsNoRows(err error) bool { return err == pgx.ErrNoRows }

func pointsAccountDTOFromSnapshot(snap session.Snapshot) pointsAccountRefDTO {
	return pointsAccountRefDTO{
		ID:          snap.AccountID,
		Username:    snap.Account.Username,
		DisplayName: snap.Account.DisplayName,
	}
}

func (a *api) commSendError(conn *commConn, code string) {
	msg, _ := json.Marshal(struct {
		Type string `json:"type"`
		Code string `json:"code"`
	}{Type: "error", Code: code})
	conn.enqueue(msg)
}

func rawReqIDOrNull(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage("null")
	}
	return json.RawMessage(trimmed)
}

func (a *api) commSendJSON(conn *commConn, v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		return
	}
	conn.enqueue(payload)
}

func (a *api) commRelayAllowed(accountID string) bool {
	if a.commRelayLimiter == nil {
		return true
	}
	allowed, _ := a.commRelayLimiter.allow("account:" + accountID)
	return allowed
}

func (a *api) commHandleFrame(ctx context.Context, snap session.Snapshot, conn *commConn, data []byte) {
	var msg commIncoming
	if err := json.Unmarshal(data, &msg); err != nil {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	switch msg.Type {
	case "relay":
		a.commHandleRelay(ctx, snap, conn, msg)
	case "channel.publish":
		a.commHandleChannelPublish(conn, msg)
	case "channel.subscribe":
		a.commHandleChannelSubscribe(conn, msg)
	case "channel.unsubscribe":
		a.commHandleChannelUnsubscribe(conn, msg)
	case "host.register":
		conn.host.Store(true)
		a.commSendJSON(conn, struct {
			Type string `json:"type"`
			OK   bool   `json:"ok"`
		}{Type: "host.register.result", OK: true})
	case "host.response":
		a.commHandleHostResponse(snap.AccountID, msg)
	default:
		a.commSendError(conn, "E_VALIDATION")
	}
}

func (a *api) commHandleRelay(ctx context.Context, snap session.Snapshot, conn *commConn, msg commIncoming) {
	reply := func(delivered, online bool, reason string) {
		a.commSendJSON(conn, struct {
			Type      string          `json:"type"`
			ReqID     json.RawMessage `json:"reqId"`
			Delivered bool            `json:"delivered"`
			Online    bool            `json:"online"`
			Reason    string          `json:"reason,omitempty"`
		}{Type: "relay.result", ReqID: rawReqIDOrNull(msg.ReqID), Delivered: delivered, Online: online, Reason: reason})
	}
	if !a.commRelayAllowed(snap.AccountID) {
		a.commSendError(conn, "E_RATE_LIMITED")
		return
	}
	fromID := snap.AccountID
	toID := strings.ToLower(strings.TrimSpace(msg.ToAccountID))
	if !pointsIDPattern.MatchString(toID) || toID == fromID {
		reply(false, false, "E_VALIDATION")
		return
	}
	frameRaw := []byte(strings.TrimSpace(string(msg.Frame)))
	if len(frameRaw) == 0 || len(frameRaw) > commMaxFrameBytes || !json.Valid(frameRaw) {
		reply(false, false, "E_VALIDATION")
		return
	}
	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
	target, err := a.queries.GetAccountByID(dbCtx, toID)
	dbCancel()
	if err != nil {
		if errorsIsNoRows(err) {
			reply(false, false, "E_VALIDATION")
			return
		}
		a.logger.Error("chat ws relay load target failed", "error", err)
		a.commSendError(conn, "E_INTERNAL")
		return
	}
	if target.Status != "active" {
		reply(false, false, "E_VALIDATION")
		return
	}
	// Recipient frame: wrap the client's original frame bytes verbatim
	// (no re-encoding so payload bytes stay untouched).
	out := make([]byte, 0, len(frameRaw)+96)
	out = append(out, `{"type":"relay","fromAccountId":"`...)
	out = append(out, fromID...)
	out = append(out, `","frame":`...)
	out = append(out, frameRaw...)
	out = append(out, '}')
	online, delivered := a.commHub.deliverRelay(toID, out)
	if !online {
		reply(false, false, "OFFLINE")
		return
	}
	if !delivered {
		reply(false, true, "DROPPED")
		return
	}
	reply(true, true, "")
}

func (a *api) commHandleChannelPublish(conn *commConn, msg commIncoming) {
	frameRaw := []byte(strings.TrimSpace(string(msg.Frame)))
	if len(frameRaw) == 0 || len(frameRaw) > commMaxFrameBytes {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	frame, code := validateChannelFrame(frameRaw, time.Now(), "")
	if code != "" {
		a.commSendError(conn, code)
		return
	}
	online, delivered := a.commHub.publishChannel(frame.Channel, frameRaw)
	a.commSendJSON(conn, struct {
		Type      string          `json:"type"`
		ReqID     json.RawMessage `json:"reqId"`
		Delivered bool            `json:"delivered"`
		Online    bool            `json:"online"`
	}{Type: "channel.publish.result", ReqID: rawReqIDOrNull(msg.ReqID), Delivered: delivered, Online: online})
}

func (a *api) commHandleChannelSubscribe(conn *commConn, msg commIncoming) {
	channel := strings.TrimSpace(msg.Channel)
	if !channelKeyPattern.MatchString(channel) {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	sub := &commSubscriber{conn: conn}
	a.commHub.subscribeChannel(channel, sub)
	a.commSendJSON(conn, struct {
		Type   string          `json:"type"`
		ReqID  json.RawMessage `json:"reqId"`
		OK     bool            `json:"ok"`
		Online bool            `json:"online"`
	}{Type: "channel.subscribe.result", ReqID: rawReqIDOrNull(msg.ReqID), OK: true, Online: a.commHub.channelOnline(channel)})
}

func (a *api) commHandleChannelUnsubscribe(conn *commConn, msg commIncoming) {
	channel := strings.TrimSpace(msg.Channel)
	if !channelKeyPattern.MatchString(channel) {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	a.commHub.unsubscribeConnChannel(conn, channel)
	a.commSendJSON(conn, struct {
		Type  string          `json:"type"`
		ReqID json.RawMessage `json:"reqId"`
		OK    bool            `json:"ok"`
	}{Type: "channel.unsubscribe.result", ReqID: rawReqIDOrNull(msg.ReqID), OK: true})
}

func (a *api) commHandleHostResponse(accountID string, msg commIncoming) {
	reqID := strings.TrimSpace(strings.Trim(strings.TrimSpace(string(msg.ReqID)), `"`))
	if reqID == "" {
		return
	}
	res := hostResult{status: msg.Status, headers: map[string][]string{}}
	if len(msg.Headers) > 0 {
		var rawHeaders map[string]json.RawMessage
		if err := json.Unmarshal(msg.Headers, &rawHeaders); err == nil {
			for key, raw := range rawHeaders {
				var single string
				if err := json.Unmarshal(raw, &single); err == nil {
					res.headers[key] = []string{single}
					continue
				}
				var many []string
				if err := json.Unmarshal(raw, &many); err == nil {
					res.headers[key] = many
				}
			}
		}
	}
	if msg.BodyBase64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(msg.BodyBase64)
		if err != nil || len(decoded) > commHostResponseMaxBody {
			res.bad = true
		} else {
			res.body = decoded
		}
	}
	if res.status < 100 || res.status > 599 {
		res.bad = true
	}
	a.commHub.completeHostResponse(accountID, reqID, res)
}

func wrapChannelFrame(frameRaw []byte) []byte {
	out := make([]byte, 0, len(frameRaw)+40)
	out = append(out, `{"type":"channel.frame","frame":`...)
	out = append(out, frameRaw...)
	out = append(out, '}')
	return out
}

func wrapSSEChannelFrame(frameRaw []byte) []byte {
	out := make([]byte, 0, len(frameRaw)+16)
	out = append(out, `{"frame":`...)
	out = append(out, frameRaw...)
	out = append(out, '}')
	return out
}
