// 零存储通讯 WebSocket 通道（GET /api/chat/ws，内存 hub，无持久化）。
//
// 连接后客户端首帧 10s 内发送 {"type":"hello","token":"<chat bearer>"}；成功回
// {"type":"hello.ok","account":{...}}；失败 close 4001（握手超时/未发 hello）/
// 4401（认证失败）/ 4429（连接数超限）。此后纯 JSON 文本帧：
//   - relay：定向中继（无离线队列、6MiB、每账号 600 帧/分 burst 60）；
//   - channel.publish / channel.subscribe / channel.unsubscribe：ML-DSA-65 验签 +
//     channel=base64url(sha3_256(signPubRaw)) + ts±5min 订阅 fan-out；
//   - host.register / host.request / host.response：用户子域 HTTP 网关。
//
// 内存预算：每账号 4 条 WS + 4 条 SSE、全局 128 条连接；队列字节每账号 7MiB /
// 全局 14MiB；6MiB relay/channel.publish/host.response 走容量 1 的进程级并发门，
// 信封与帧均以零拷贝切片提取，不产生额外的 6MiB 副本；host 请求每账号 2 / 全局 4
// 在飞门（离线先判、不读 body）。
//
// 服务端不落库、不存任何消息/公钥/事件/离线队列；进程重启即清空。
package httpapi

import (
	"bytes"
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
	commMaxMessageBytes       = 8 << 20
	commMaxFrameBytes         = 6 << 20
	commMaxQueuedBytesPerConn = 8 << 20
	// Per-account and process-wide buffered byte budgets keep slow consumers
	// from stacking many 6MiB frames inside the 48m API container. Shared
	// payload slices are charged once per connection reference; the writer
	// releases bytes only after the frame write has finished. 7MiB per account
	// admits one wrapped 6MiB frame (envelope adds ~90 bytes); 14MiB total
	// leaves headroom for two such frames under GOMEMLIMIT=24MiB without
	// allowing a stack of slow-consumer frames.
	commMaxQueuedBytesPerAccount = 7 << 20
	commMaxQueuedBytesTotal      = 14 << 20
	// Connection caps: per account 4 WebSocket connections (host connections
	// count toward the same cap and are additionally capped at 2 per account)
	// and 4 SSE channel subscriptions; 128 connections process-wide across both.
	commMaxWSConnsPerAccount   = 4
	commMaxSSEConnsPerAccount  = 4
	commMaxConnsTotal          = 128
	commMaxHostConnsPerAccount = 2
	// Host gateway concurrency gates: at most 2 in-flight requests per account
	// and 4 process-wide; pendingHost shares the process-wide ceiling. Each
	// slot can hold a 1MiB body + base64 + JSON (~3.7MiB), so 4 slots keep the
	// worst-case request buffers (~15MiB) inside the 48m container.
	commHostMaxInflightPerAccount = 2
	commHostMaxInflightTotal      = 4
	commHostMaxPending            = 4
	// 6MiB path concurrency gate: one relay/publish at a time process-wide so
	// the decode+verify+wrap peak stays under GOMEMLIMIT=24MiB.
	commGateWait = 150 * time.Millisecond
	// Production defaults for the per-account relay/channel.publish budget.
	commMaxRatePerMinute = 600
	commMaxRateBurst     = 60
	commHelloTimeout     = 10 * time.Second
	commWriteTimeout     = 10 * time.Second
	// Host gateway response cap (request cap lives in chat_comm_host.go).
	commHostResponseMaxBody    = 4 << 20
	commChannelSubQueueSlots   = 16
	commChannelSubQueueBytes   = 8 << 20
	commChannelHeartbeatPeriod = 15 * time.Second
)

// close codes for pre-auth / handshake failures.
const (
	commCloseHandshakeTimeout websocket.StatusCode = 4001
	commCloseUnauthorized     websocket.StatusCode = 4401
	commCloseConnectionLimit  websocket.StatusCode = 4429
)

// commHub is the in-memory connection/channel/host-request registry. It never
// persists anything and never queues offline: frames for absent accounts are
// reported as offline and dropped.
type commHub struct {
	mu          sync.Mutex
	conns       map[string]map[*commConn]struct{}
	sseConns    map[string]map[*commSubscriber]struct{}
	channels    map[string]map[*commSubscriber]struct{}
	pendingHost map[string]commPendingHost
	nextID      atomic.Int64

	// queuedTotal / queuedByAccount track buffered payload bytes reserved by
	// connection and SSE queues (charged before enqueue, released after write).
	queuedTotal     atomic.Int64
	queuedByAccount map[string]int64
	// Host gateway in-flight request accounting (bounded per account/total).
	hostInflightByAccount map[string]int
	hostInflightTotal     int
}

type commPendingHost struct {
	accountID string
	resp      chan hostResult
}

func newCommHub() *commHub {
	return &commHub{
		conns:                 map[string]map[*commConn]struct{}{},
		sseConns:              map[string]map[*commSubscriber]struct{}{},
		channels:              map[string]map[*commSubscriber]struct{}{},
		pendingHost:           map[string]commPendingHost{},
		queuedByAccount:       map[string]int64{},
		hostInflightByAccount: map[string]int{},
	}
}

type commConn struct {
	id        int64
	accountID string
	hub       *commHub
	send      chan []byte
	queued    atomic.Int64
	closed    chan struct{}
	closeOnce sync.Once
	host      atomic.Bool
	// subs maps channel -> the single subscription for this connection. It is
	// guarded by hub.mu (only hub methods read it).
	subs map[string]*commSubscriber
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

// enqueue queues one serialized message without blocking. It returns false
// when the connection is closed or any budget (per-conn, per-account,
// process-wide) would be exceeded (slow consumer drop; frames are never queued
// offline). Bytes stay charged until dequeue after the write completes.
func (c *commConn) enqueue(payload []byte) bool {
	if c.isClosed() || c.hub == nil {
		return false
	}
	size := int64(len(payload))
	if size <= 0 || size > commMaxQueuedBytesPerConn {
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
	if !c.hub.chargeQueued(c.accountID, size) {
		c.queued.Add(-size)
		return false
	}
	select {
	case c.send <- payload:
		return true
	case <-c.closed:
		c.queued.Add(-size)
		c.hub.releaseQueued(c.accountID, size)
		return false
	default:
		c.queued.Add(-size)
		c.hub.releaseQueued(c.accountID, size)
		return false
	}
}

// dequeue releases the bytes charged for payload after it has been written
// (or dropped) by the connection writer.
func (c *commConn) dequeue(payload []byte) {
	if len(payload) == 0 || c.hub == nil {
		return
	}
	size := int64(len(payload))
	if rem := c.queued.Add(-size); rem < 0 {
		c.queued.Store(0)
	}
	c.hub.releaseQueued(c.accountID, size)
}

func (h *commHub) chargeQueued(accountID string, size int64) bool {
	if size <= 0 {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.queuedTotal.Load()+size > commMaxQueuedBytesTotal {
		return false
	}
	if h.queuedByAccount[accountID]+size > commMaxQueuedBytesPerAccount {
		return false
	}
	h.queuedTotal.Add(size)
	h.queuedByAccount[accountID] += size
	return true
}

func (h *commHub) releaseQueued(accountID string, size int64) {
	if size <= 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if rem := h.queuedTotal.Add(-size); rem < 0 {
		h.queuedTotal.Store(0)
	}
	if rem := h.queuedByAccount[accountID] - size; rem > 0 {
		h.queuedByAccount[accountID] = rem
	} else {
		delete(h.queuedByAccount, accountID)
	}
}

// queuedBytes reports the process-wide and per-account reserved bytes for tests.
func (h *commHub) queuedBytes(accountID string) (total, account int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.queuedTotal.Load(), h.queuedByAccount[accountID]
}

// commSubscriber is one channel subscription: either a WebSocket connection or
// a REST SSE stream. Both share the hub buffer budget accounting.
type commSubscriber struct {
	conn      *commConn
	accountID string
	hub       *commHub
	sse       chan []byte
	sseQueued atomic.Int64
	closed    chan struct{}
	closeOnce sync.Once
}

func newSSESubscriber(hub *commHub, accountID string) *commSubscriber {
	return &commSubscriber{
		accountID: accountID,
		hub:       hub,
		sse:       make(chan []byte, commChannelSubQueueSlots),
		closed:    make(chan struct{}),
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
	if s.isClosed() || s.hub == nil {
		return false
	}
	size := int64(len(payload))
	if size <= 0 || size > commChannelSubQueueBytes {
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
	if !s.hub.chargeQueued(s.accountID, size) {
		s.sseQueued.Add(-size)
		return false
	}
	select {
	case s.sse <- payload:
		return true
	case <-s.closed:
		s.sseQueued.Add(-size)
		s.hub.releaseQueued(s.accountID, size)
		return false
	default:
		s.sseQueued.Add(-size)
		s.hub.releaseQueued(s.accountID, size)
		return false
	}
}

// dequeue releases the bytes charged for an SSE payload after it has been
// written to the stream.
func (s *commSubscriber) dequeue(payload []byte) {
	if s.conn != nil || len(payload) == 0 || s.hub == nil {
		return
	}
	size := int64(len(payload))
	if rem := s.sseQueued.Add(-size); rem < 0 {
		s.sseQueued.Store(0)
	}
	s.hub.releaseQueued(s.accountID, size)
}

func (h *commHub) totalConnsLocked() int {
	total := 0
	for _, set := range h.conns {
		total += len(set)
	}
	for _, set := range h.sseConns {
		total += len(set)
	}
	return total
}

// register adds a WebSocket connection for its account. It returns false when
// the per-account (4) or process-wide (128) connection cap is reached.
func (h *commHub) register(conn *commConn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.conns[conn.accountID]) >= commMaxWSConnsPerAccount {
		return false
	}
	if h.totalConnsLocked() >= commMaxConnsTotal {
		return false
	}
	conn.hub = h
	if h.conns[conn.accountID] == nil {
		h.conns[conn.accountID] = map[*commConn]struct{}{}
	}
	h.conns[conn.accountID][conn] = struct{}{}
	return true
}

func (h *commHub) unregister(conn *commConn) {
	h.mu.Lock()
	if set := h.conns[conn.accountID]; set != nil {
		delete(set, conn)
		if len(set) == 0 {
			delete(h.conns, conn.accountID)
		}
	}
	for channel, sub := range conn.subs {
		if set := h.channels[channel]; set != nil {
			delete(set, sub)
			if len(set) == 0 {
				delete(h.channels, channel)
			}
		}
	}
	conn.subs = nil
	h.mu.Unlock()
	// Release bytes of frames still buffered in the connection queue.
	for {
		select {
		case payload := <-conn.send:
			conn.dequeue(payload)
		default:
			conn.signalClosed()
			return
		}
	}
}

// registerSSE adds an SSE channel subscriber for accountID, enforcing the
// per-account (4) and process-wide (128) connection caps.
func (h *commHub) registerSSE(accountID string, sub *commSubscriber) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.sseConns[accountID]) >= commMaxSSEConnsPerAccount {
		return false
	}
	if h.totalConnsLocked() >= commMaxConnsTotal {
		return false
	}
	if h.sseConns[accountID] == nil {
		h.sseConns[accountID] = map[*commSubscriber]struct{}{}
	}
	h.sseConns[accountID][sub] = struct{}{}
	return true
}

// registerHost marks conn as a host gateway connection, enforcing the
// per-account host connection cap (2). It is idempotent.
func (h *commHub) registerHost(conn *commConn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if conn.host.Load() {
		return true
	}
	hostCount := 0
	for c := range h.conns[conn.accountID] {
		if c.host.Load() {
			hostCount++
		}
	}
	if hostCount >= commMaxHostConnsPerAccount {
		return false
	}
	conn.host.Store(true)
	return true
}

// hostConns returns the account's connections that registered as host gateway
// connections (host.register). A plain chat connection never receives
// host.request frames.
func (h *commHub) hostConns(accountID string) []*commConn {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*commConn, 0, len(h.conns[accountID]))
	for conn := range h.conns[accountID] {
		if conn.host.Load() {
			out = append(out, conn)
		}
	}
	return out
}

// hostOnline reports whether the account has at least one host-registered
// connection.
func (h *commHub) hostOnline(accountID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for conn := range h.conns[accountID] {
		if conn.host.Load() {
			return true
		}
	}
	return false
}

// acquireHostInflight reserves one in-flight host request slot for accountID.
// It returns false when the per-account (2) or process-wide (4) ceiling is hit.
func (h *commHub) acquireHostInflight(accountID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.hostInflightTotal >= commHostMaxInflightTotal {
		return false
	}
	if h.hostInflightByAccount[accountID] >= commHostMaxInflightPerAccount {
		return false
	}
	h.hostInflightTotal++
	h.hostInflightByAccount[accountID]++
	return true
}

func (h *commHub) releaseHostInflight(accountID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.hostInflightTotal > 0 {
		h.hostInflightTotal--
	}
	if rem := h.hostInflightByAccount[accountID] - 1; rem > 0 {
		h.hostInflightByAccount[accountID] = rem
	} else {
		delete(h.hostInflightByAccount, accountID)
	}
}

// accountConns returns a snapshot of one account's active WebSocket connections.
func (h *commHub) accountConns(accountID string) []*commConn {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*commConn, 0, len(h.conns[accountID]))
	for conn := range h.conns[accountID] {
		out = append(out, conn)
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

// subscribeChannel registers an SSE subscriber for channel.
func (h *commHub) subscribeChannel(channel string, sub *commSubscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.channels[channel] == nil {
		h.channels[channel] = map[*commSubscriber]struct{}{}
	}
	h.channels[channel][sub] = struct{}{}
}

// subscribeWSChannel ensures conn has exactly one subscription for channel
// (repeated subscribe is idempotent) and returns it.
func (h *commHub) subscribeWSChannel(conn *commConn, channel string) *commSubscriber {
	h.mu.Lock()
	defer h.mu.Unlock()
	if sub := conn.subs[channel]; sub != nil {
		return sub
	}
	sub := &commSubscriber{conn: conn, accountID: conn.accountID, hub: h}
	if conn.subs == nil {
		conn.subs = map[string]*commSubscriber{}
	}
	conn.subs[channel] = sub
	if h.channels[channel] == nil {
		h.channels[channel] = map[*commSubscriber]struct{}{}
	}
	h.channels[channel][sub] = struct{}{}
	return sub
}

// unsubscribeWSChannel removes conn's single subscription for channel. It is
// idempotent (unsubscribing an absent channel is a no-op).
func (h *commHub) unsubscribeWSChannel(conn *commConn, channel string) {
	h.mu.Lock()
	sub := conn.subs[channel]
	if sub != nil {
		delete(conn.subs, channel)
		if set := h.channels[channel]; set != nil {
			delete(set, sub)
			if len(set) == 0 {
				delete(h.channels, channel)
			}
		}
	}
	h.mu.Unlock()
}

// removeSSE detaches an SSE subscriber from the connection registry and channel
// and signals stream close. Bytes buffered in the SSE queue are released.
func (h *commHub) removeSSE(sub *commSubscriber) {
	h.mu.Lock()
	if set := h.sseConns[sub.accountID]; set != nil {
		delete(set, sub)
		if len(set) == 0 {
			delete(h.sseConns, sub.accountID)
		}
	}
	for channel, subs := range h.channels {
		delete(subs, sub)
		if len(subs) == 0 {
			delete(h.channels, channel)
		}
	}
	h.mu.Unlock()
	sub.signalClosed()
	for {
		select {
		case payload := <-sub.sse:
			sub.dequeue(payload)
		default:
			return
		}
	}
}

func (h *commHub) channelOnline(channel string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.channels[channel]) > 0
}

// publishChannel fans a verified frame out to every subscriber of channel.
// WS subscribers receive {"type":"channel.frame","frame":<frameRaw>}; SSE
// subscribers receive {"frame":<frameRaw>}. Payloads are built only for the
// subscriber kinds actually present. It returns (online, delivered): online
// reports whether any subscriber was registered at publish time; delivered
// reports whether at least one accepted the frame.
func (h *commHub) publishChannel(channel string, frameRaw []byte) (online bool, delivered bool) {
	h.mu.Lock()
	subs := make([]*commSubscriber, 0, len(h.channels[channel]))
	for sub := range h.channels[channel] {
		subs = append(subs, sub)
	}
	h.mu.Unlock()
	if len(subs) == 0 {
		return false, false
	}
	var hasWS, hasSSE bool
	for _, sub := range subs {
		if sub.conn != nil {
			hasWS = true
		} else {
			hasSSE = true
		}
	}
	var wsPayload, ssePayload []byte
	if hasWS {
		wsPayload = wrapChannelFrame(frameRaw)
	}
	if hasSSE {
		ssePayload = wrapSSEChannelFrame(frameRaw)
	}
	for _, sub := range subs {
		if sub.conn != nil {
			if wsPayload != nil && sub.enqueue(wsPayload) {
				delivered = true
			}
		} else if ssePayload != nil && sub.enqueue(ssePayload) {
			delivered = true
		}
	}
	return true, delivered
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
// has no reachable host connection, "BUSY" when pendingHost is full, or
// "TIMEOUT" on timeout. A late response after timeout/cleanup is ignored.
func (h *commHub) dispatchHostRequest(ctx context.Context, accountID, reqID string, requestJSON []byte, timeout time.Duration) (hostResult, string) {
	respCh := make(chan hostResult, 1)
	h.mu.Lock()
	if len(h.pendingHost) >= commHostMaxPending {
		h.mu.Unlock()
		return hostResult{}, "BUSY"
	}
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
// from a connection of a different account (or an unknown/late reqID) is
// ignored.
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

// commHelloTimeoutValue returns the configured hello timeout (test override).
func (a *api) commHelloTimeoutValue() time.Duration {
	if a != nil && a.cfg.CommHelloTimeout > 0 {
		return a.cfg.CommHelloTimeout
	}
	return commHelloTimeout
}

// commGate returns a process-wide concurrency gate (capacity 1) shared by the
// relay, channel.publish (WS + REST) and channel SSE paths. It serializes the
// largest frame decode/verify/wrap peaks so the API container stays within
// GOMEMLIMIT=24MiB even under concurrent 6MiB frames. When the gate cannot be
// acquired within commGateWait the caller returns E_BUSY rather than blocking
// or allocating; envelope buffers are released only after the gate is
// released.
func (a *api) commGate() chan struct{} {
	if a.commGateSlots == nil {
		a.commGateSlots = make(chan struct{}, 1)
	}
	return a.commGateSlots
}

// commRateAllowed consults the unified per-account relay/channel.publish
// limiter. It is checked before frame decoding (the top-level type is sniffed
// from the first few KiB) so rate-limited callers never allocate large frame
// copies or hold the gate.
func (a *api) commRateAllowed(accountID string) bool {
	if a.commRelayLimiter == nil {
		return true
	}
	allowed, _ := a.commRelayLimiter.allow("account:" + accountID)
	return allowed
}

// commFrameType extracts the top-level "type" member before any decoding or
// gate acquisition, using the zero-copy member scanner (no 6MiB copies, no
// allocation). It returns "" when the value is not a JSON string.
func commFrameType(data []byte) string {
	raw, ok := commFindMemberRaw(data, "type")
	if !ok || len(raw) < 2 || raw[0] != '"' {
		return ""
	}
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw[1 : len(raw)-1])
	}
	var out string
	if json.Unmarshal(raw, &out) != nil {
		return ""
	}
	return out
}

// commIncoming decodes the hello frame only (type + token).
type commIncoming struct {
	Type  string `json:"type"`
	Token string `json:"token"`
}

// commLightIncoming decodes only the small scalar fields of an inbound frame;
// large members (frame, headers, bodyBase64, reqId) are read separately.
type commLightIncoming struct {
	Type        string `json:"type"`
	ToAccountID string `json:"toAccountId"`
	Channel     string `json:"channel"`
	Status      int    `json:"status"`
}

func skipJSONSpace(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// commFindMemberRaw returns the raw JSON bytes of the last top-level member
// named member as a slice of data (no copy). It returns (nil, false) when data
// is not a JSON object or the member is absent. Callers that need full syntax
// validation must call json.Valid themselves; this scanner is only used after
// validation or for shapes where invalid input falls back to E_VALIDATION.
func commFindMemberRaw(data []byte, member string) ([]byte, bool) {
	i := skipJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return nil, false
	}
	i++
	memberBytes := []byte(member)
	foundStart, foundEnd := -1, -1
	for {
		i = skipJSONSpace(data, i)
		if i >= len(data) {
			return nil, false
		}
		if data[i] == '}' {
			break
		}
		keyStart := i
		keyEnd, ok := jsonScanString(data, i)
		if !ok {
			return nil, false
		}
		matched := false
		if keyEnd-keyStart == len(member)+2 && bytes.Equal(data[keyStart+1:keyEnd-1], memberBytes) {
			matched = true
		} else if bytes.IndexByte(data[keyStart+1:keyEnd-1], '\\') >= 0 {
			var unescaped string
			if json.Unmarshal(data[keyStart:keyEnd], &unescaped) != nil {
				return nil, false
			}
			matched = unescaped == member
		}
		i = skipJSONSpace(data, keyEnd)
		if i >= len(data) || data[i] != ':' {
			return nil, false
		}
		valStart := skipJSONSpace(data, i+1)
		valEnd, ok := jsonScanValue(data, valStart)
		if !ok {
			return nil, false
		}
		if matched {
			foundStart, foundEnd = valStart, valEnd
		}
		i = skipJSONSpace(data, valEnd)
		if i >= len(data) {
			return nil, false
		}
		if data[i] == ',' {
			i++
			continue
		}
		if data[i] == '}' {
			break
		}
		return nil, false
	}
	if foundStart < 0 {
		return nil, false
	}
	return data[foundStart:foundEnd], true
}

// jsonScanString scans a JSON string starting at i (which must be '"') and
// returns the index just past the closing quote. Escapes are skipped without
// allocating; invalid control characters or unterminated strings fail.
func jsonScanString(b []byte, i int) (int, bool) {
	if i >= len(b) || b[i] != '"' {
		return i, false
	}
	for j := i + 1; j < len(b); j++ {
		c := b[j]
		if c == '\\' {
			j++
			if j >= len(b) {
				return j, false
			}
			continue
		}
		if c == '"' {
			return j + 1, true
		}
		if c < 0x20 {
			return j, false
		}
	}
	return len(b), false
}

// jsonScanValue scans one JSON value starting at i and returns its end index.
// It is iterative (no recursion) so deeply nested input cannot exhaust the
// stack; bracket depth is bounded by input size.
func jsonScanValue(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		return jsonScanString(b, i)
	case '{', '[':
		open := b[i]
		closeCh := byte('}')
		if open == '[' {
			closeCh = ']'
		}
		depth := 0
		for j := i; j < len(b); j++ {
			switch b[j] {
			case '"':
				next, ok := jsonScanString(b, j)
				if !ok {
					return j, false
				}
				j = next - 1
			case open:
				depth++
			case closeCh:
				depth--
				if depth == 0 {
					return j + 1, true
				}
				if depth < 0 {
					return j, false
				}
			}
		}
		return len(b), false
	default:
		j := i
		for j < len(b) {
			switch b[j] {
			case ',', '}', ']', ' ', '\t', '\n', '\r':
				if j == i {
					return j, false
				}
				return j, true
			}
			j++
		}
		return j, j > i
	}
}

// commExtractFrameMember returns the exact bytes of the top-level "frame"
// member of data as a zero-copy subslice (the frame object must start with
// '{'). It returns (nil, false) when the member is absent or not an object.
func commExtractFrameMember(data []byte) ([]byte, bool) {
	raw, ok := commFindMemberRaw(data, "frame")
	if !ok || len(raw) == 0 || raw[0] != '{' {
		return nil, false
	}
	return raw, true
}

// commExtractMemberBytes returns the raw JSON bytes of a top-level member
// (zero-copy subslice) without re-encoding; nil when absent.
func commExtractMemberBytes(data []byte, member string) []byte {
	raw, ok := commFindMemberRaw(data, member)
	if !ok {
		return nil
	}
	return raw
}

// chatWebSocket is mounted directly on the chi router// chatWebSocket is mounted directly on the chi router at /api/chat/ws.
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

	// First frame: hello within the configured timeout (default 10s). The
	// timeout is enforced with a timer that closes the connection with status
	// 4001 so the client observes the handshake failure code even though the
	// blocking read itself is on a background context.
	helloTimeout := a.commHelloTimeoutValue()
	var helloExpired atomic.Bool
	helloTimer := time.AfterFunc(helloTimeout, func() {
		helloExpired.Store(true)
		_ = conn.Close(commCloseHandshakeTimeout, "hello required")
	})
	msgType, payload, readErr := conn.Read(context.Background())
	stopped := helloTimer.Stop()
	if readErr != nil || msgType != websocket.MessageText || !stopped {
		if !stopped && helloExpired.Load() {
			_ = conn.Close(commCloseHandshakeTimeout, "hello required")
			return
		}
		_ = conn.Close(commCloseHandshakeTimeout, "hello required")
		return
	}
	var hello commIncoming
	if json.Unmarshal(payload, &hello) != nil || hello.Type != "hello" {
		_ = conn.Close(commCloseHandshakeTimeout, "hello required")
		return
	}
	helloCtx := a.requestMetaWithContext(r.Context(), r)
	snap, authErr := a.commResolveHelloToken(helloCtx, hello.Token)
	if authErr != nil {
		code, reason := commHelloCloseForError(authErr)
		if code != commCloseUnauthorized {
			a.logger.Error("chat ws hello internal error", "status", authErr.Status(), "code", string(authErr.Code))
		}
		_ = conn.Close(code, reason)
		return
	}

	commConnObj := &commConn{
		id:        a.commHub.nextID.Add(1),
		accountID: snap.AccountID,
		hub:       a.commHub,
		send:      make(chan []byte, 16),
		closed:    make(chan struct{}),
	}
	if !a.commHub.register(commConnObj) {
		limitMsg, _ := json.Marshal(struct {
			Type string `json:"type"`
			Code string `json:"code"`
		}{Type: "error", Code: "E_CONNECTION_LIMIT"})
		wctx, wcancel := context.WithTimeout(context.Background(), commWriteTimeout)
		_ = conn.Write(wctx, websocket.MessageText, limitMsg)
		wcancel()
		_ = conn.Close(commCloseConnectionLimit, "connection limit")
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
		a.commHub.unregister(commConnObj)
		return
	}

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
				wctx, wcancel := context.WithTimeout(ctx, commWriteTimeout)
				werr := conn.Write(wctx, websocket.MessageText, out)
				wcancel()
				commConnObj.dequeue(out)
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

// requestMetaWithContext attaches the client IP/UA request metadata from the
// HTTP handshake request to the WebSocket context so audits produced during
// hello resolution carry the real client identity.
func (a *api) requestMetaWithContext(ctx context.Context, r *http.Request) context.Context {
	meta := requestMeta{IP: clientIP(r, a.cfg.TrustProxy), UserAgent: userAgent(r)}
	if existing := requestMetaFrom(ctx); existing.RequestID != "" {
		meta.RequestID = existing.RequestID
	}
	return withRequestMeta(ctx, meta)
}

// commHelloCloseForError maps a hello resolution error to the close code: auth
// failures (401/403) close 4401 so clients re-authenticate, while internal
// errors (DB / app-gate 500) close 4500 so clients retry instead of logging
// the user out.
func commHelloCloseForError(authErr *apierr.Error) (websocket.StatusCode, string) {
	status := authErr.Status()
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return commCloseUnauthorized, "unauthorized"
	}
	return websocket.StatusCode(4500), "internal error"
}

// commResolveHelloToken validates the hello token exactly like chatAuthMiddleware
// + chatRequireSession (chat_sessions Bearer, active account, external app gate).
func (a *api) commResolveHelloToken(ctx context.Context, token string) (session.Snapshot, *apierr.Error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return session.Snapshot{}, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录 FDE2E 账号")
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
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
	reqCtx := withChatGateSurface(withSession(lookupCtx, snap), "chat_ws", "chat-ws")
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
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return json.RawMessage("null")
	}
	out := make([]byte, len(trimmed))
	copy(out, trimmed)
	return out
}

func (a *api) commSendJSON(conn *commConn, v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		return
	}
	conn.enqueue(payload)
}

// commHandleFrame dispatches one inbound WebSocket frame. Rate limits for the
// two heavy paths (relay and channel.publish) are applied on the sniffed type
// and account BEFORE the full decode/validation/gate, so a rate-limited sender
// cannot hold the process-wide frame gate or allocate large copies.
func (a *api) commHandleFrame(ctx context.Context, snap session.Snapshot, conn *commConn, data []byte) {
	msgType := commFrameType(data)
	rateChecked := false
	if msgType == "relay" || msgType == "channel.publish" {
		if !a.commRateAllowed(snap.AccountID) {
			a.commSendError(conn, "E_RATE_LIMITED")
			return
		}
		rateChecked = true
	}
	var light commLightIncoming
	if err := json.Unmarshal(data, &light); err != nil {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	if !rateChecked && (light.Type == "relay" || light.Type == "channel.publish") {
		if !a.commRateAllowed(snap.AccountID) {
			a.commSendError(conn, "E_RATE_LIMITED")
			return
		}
	}
	switch light.Type {
	case "relay":
		a.commHandleRelay(ctx, snap, conn, data, light)
	case "channel.publish":
		a.commHandleChannelPublish(conn, data, light)
	case "channel.subscribe":
		a.commHandleChannelSubscribe(conn, data, light)
	case "channel.unsubscribe":
		a.commHandleChannelUnsubscribe(conn, data, light)
	case "host.register":
		if !a.commHub.registerHost(conn) {
			a.commSendError(conn, "E_CONNECTION_LIMIT")
			return
		}
		a.commSendJSON(conn, struct {
			Type string `json:"type"`
			OK   bool   `json:"ok"`
		}{Type: "host.register.result", OK: true})
	case "host.response":
		a.commHandleHostResponse(snap.AccountID, data)
	default:
		a.commSendError(conn, "E_VALIDATION")
	}
}

func (a *api) commHandleRelay(ctx context.Context, snap session.Snapshot, conn *commConn, data []byte, light commLightIncoming) {
	reqID := commExtractMemberBytes(data, "reqId")
	reply := func(delivered, online bool, reason string) {
		a.commSendJSON(conn, struct {
			Type      string          `json:"type"`
			ReqID     json.RawMessage `json:"reqId"`
			Delivered bool            `json:"delivered"`
			Online    bool            `json:"online"`
			Reason    string          `json:"reason,omitempty"`
		}{Type: "relay.result", ReqID: rawReqIDOrNull(reqID), Delivered: delivered, Online: online, Reason: reason})
	}
	fromID := snap.AccountID
	toID := strings.ToLower(strings.TrimSpace(light.ToAccountID))
	if !pointsIDPattern.MatchString(toID) || toID == fromID {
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
	gate := a.commGate()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-time.After(commGateWait):
		a.commSendError(conn, "E_BUSY")
		return
	}
	frameRaw, ok := commExtractFrameMember(data)
	if !ok || len(frameRaw) == 0 || len(frameRaw) > commMaxFrameBytes || !json.Valid(frameRaw) {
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

func (a *api) commHandleChannelPublish(conn *commConn, data []byte, light commLightIncoming) {
	gate := a.commGate()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-time.After(commGateWait):
		a.commSendError(conn, "E_BUSY")
		return
	}
	frameRaw, ok := commExtractFrameMember(data)
	if !ok || len(frameRaw) == 0 || len(frameRaw) > commMaxFrameBytes {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	frame, code := validateChannelFrame(frameRaw, time.Now(), "")
	if code != "" {
		a.commSendError(conn, code)
		return
	}
	online, delivered := a.commHub.publishChannel(frame.Channel, frameRaw)
	reqID := commExtractMemberBytes(data, "reqId")
	a.commSendJSON(conn, struct {
		Type      string          `json:"type"`
		ReqID     json.RawMessage `json:"reqId"`
		Delivered bool            `json:"delivered"`
		Online    bool            `json:"online"`
	}{Type: "channel.publish.result", ReqID: rawReqIDOrNull(reqID), Delivered: delivered, Online: online})
}

func (a *api) commHandleChannelSubscribe(conn *commConn, data []byte, light commLightIncoming) {
	reqID := commExtractMemberBytes(data, "reqId")
	channel := strings.TrimSpace(light.Channel)
	if !channelKeyPattern.MatchString(channel) {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	// Idempotent per (connection, channel): repeated subscribe returns the
	// existing single subscription without duplicating delivery.
	a.commHub.subscribeWSChannel(conn, channel)
	a.commSendJSON(conn, struct {
		Type   string          `json:"type"`
		ReqID  json.RawMessage `json:"reqId"`
		OK     bool            `json:"ok"`
		Online bool            `json:"online"`
	}{Type: "channel.subscribe.result", ReqID: rawReqIDOrNull(reqID), OK: true, Online: a.commHub.channelOnline(channel)})
}

func (a *api) commHandleChannelUnsubscribe(conn *commConn, data []byte, light commLightIncoming) {
	reqID := commExtractMemberBytes(data, "reqId")
	channel := strings.TrimSpace(light.Channel)
	if !channelKeyPattern.MatchString(channel) {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	a.commHub.unsubscribeWSChannel(conn, channel)
	a.commSendJSON(conn, struct {
		Type  string          `json:"type"`
		ReqID json.RawMessage `json:"reqId"`
		OK    bool            `json:"ok"`
	}{Type: "channel.unsubscribe.result", ReqID: rawReqIDOrNull(reqID), OK: true})
}

// commHostResponseIncoming decodes the small fields of a host.response; the
// 4MiB bodyBase64 member is decoded straight from the raw frame slice by
// commHandleHostResponse without a full-string copy.
type commHostResponseIncoming struct {
	ReqID   json.RawMessage            `json:"reqId"`
	Status  int                        `json:"status"`
	Headers map[string]json.RawMessage `json:"headers"`
}

func (a *api) commHandleHostResponse(accountID string, data []byte) {
	gate := a.commGate()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-time.After(commGateWait):
		// Decode gate busy: fail this response so the gateway gets a bounded
		// 502 instead of holding an unbounded base64/JSON copy.
		a.completeBadHostResponse(accountID, data)
		return
	}
	var msg commHostResponseIncoming
	if err := json.Unmarshal(data, &msg); err != nil {
		return
	}
	reqID := strings.TrimSpace(strings.Trim(strings.TrimSpace(string(msg.ReqID)), `"`))
	if reqID == "" {
		return
	}
	res := hostResult{status: msg.Status, headers: map[string][]string{}}
	for key, raw := range msg.Headers {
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
	if bodyRaw, ok := commFindMemberRaw(data, "bodyBase64"); ok {
		if len(bodyRaw) >= 2 && bodyRaw[0] == '"' && bodyRaw[len(bodyRaw)-1] == '"' && bytes.IndexByte(bodyRaw, '\\') < 0 {
			enc := bodyRaw[1 : len(bodyRaw)-1]
			if len(enc) > (commHostResponseMaxBody*4)/3+8 {
				res.bad = true
			} else if decoded, err := base64.StdEncoding.DecodeString(string(enc)); err != nil || len(decoded) > commHostResponseMaxBody {
				res.bad = true
			} else {
				res.body = decoded
			}
		} else if len(bodyRaw) > 2 {
			res.bad = true
		}
	}
	if res.status < 100 || res.status > 599 {
		res.bad = true
	}
	a.commHub.completeHostResponse(accountID, reqID, res)
}

// completeBadHostResponse resolves reqId with bad=true without decoding the
// response body (used when the decode gate is saturated).
func (a *api) completeBadHostResponse(accountID string, data []byte) {
	reqIDRaw, ok := commFindMemberRaw(data, "reqId")
	if !ok {
		return
	}
	reqID := strings.TrimSpace(strings.Trim(strings.TrimSpace(string(reqIDRaw)), `"`))
	if reqID == "" {
		return
	}
	a.commHub.completeHostResponse(accountID, reqID, hostResult{bad: true})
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
