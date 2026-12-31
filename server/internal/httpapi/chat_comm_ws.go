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
// 内存预算：每账号 4 条 WS + 4 条 SSE、全局 128 条连接（预认证 128 全局 / 32 每 IP，
// hello 读限 64KiB）；入向与出向共享 25MiB 上限：入向大帧预算全进程 2 槽 / 20MiB
// （分配 payload 前先扣减，单 buffer 读无 ReadAll 副本；REST publish 与 host 请求体
// 共用该预算；>256KiB 的 host.response 复用读循环已持有的槽）；出向队列字节每账号
// 13MiB / 全局 13MiB（单帧 6MiB 的 WS+SSE 封装各一份）；>64KiB 的 relay/channel.publish
// 走容量 1 重路径门，大 host.response 走独立门 + 每账号限流；host 请求每账号 2 / 全局 4
// 在飞门（每在飞计 4MiB、离线先判、不读 body）。最坏活跃缓冲：6MiB 广播
// 6.06+6.0+6.0=18.1MiB、6MiB relay 12.1MiB，全部 ≤ 25MiB（GOMEMLIMIT=24MiB 软限、
// 容器 48m）。等待消息头无超时（空闲不断线），体读超时 60s。
//
// 服务端不落库、不存任何消息/公钥/事件/离线队列；进程重启即清空。
package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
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
	// commMaxMessageBytes caps one inbound WebSocket message. A relay/channel
	// frame is at most 6MiB; the envelope plus host.response headers get a
	// 64KiB margin, keeping the worst-case read allocation at 6.06MiB instead
	// of 8MiB.
	commMaxMessageBytes       = commMaxFrameBytes + 64<<10
	commMaxFrameBytes         = 6 << 20
	commMaxQueuedBytesPerConn = 8 << 20
	// Memory budget (shared cap commMaxMemBytes=25MiB across inbound charges
	// and outbound queues): all comm buffers are charged before allocation and
	// released after use. Per-account queue 13MiB / total 13MiB admits one
	// 6MiB frame wrapped for WS (~6MiB) and SSE (~6MiB) concurrently (a
	// 6MiB broadcast produces two ~6MiB envelopes). Live buffer bytes stay
	// ≤25MiB: 6MiB broadcast transient peak = read 6.06 + WS wrap 6.0 + SSE
	// wrap 6.0 + first enqueue 6.0 = 24.06MiB, then read released -> 12MiB
	// queued; 6MiB relay peak = 6.06 + 6.0 (+6.0 transient) = 18.06MiB;
	// host requests charge 4MiB each (1MiB body + ~2.4MiB base64/JSON scratch,
	// ≤4 in-flight) and decoded host responses charge up to 4MiB each until the
	// gateway writes them (≤4 pending), both bounded by the same 25MiB cap.
	// GOMEMLIMIT is 24MiB (soft) inside the 48m container, leaving ~23MiB for
	// runtime/DB/other allocations.
	commMaxQueuedBytesPerAccount = 13 << 20
	commMaxQueuedBytesTotal      = 13 << 20
	commMaxMemBytes              = 25 << 20
	// Connection caps: per account 4 WebSocket connections (host connections
	// count toward the same cap and are additionally capped at 2 per account)
	// and 4 SSE channel subscriptions; 128 connections process-wide across both.
	// Pre-auth (post-Accept, pre-hello) connections have their own caps and a
	// 64KiB hello read limit, so an unauthenticated peer can buffer at most
	// 128*64KiB=8MiB (per-IP cap 32 -> 2MiB).
	commMaxWSConnsPerAccount   = 4
	commMaxSSEConnsPerAccount  = 4
	commMaxConnsTotal          = 128
	commMaxHostConnsPerAccount = 2
	commMaxPreauthTotal        = 128
	commMaxPreauthPerIP        = 32
	commHelloReadLimit         = 64 << 10
	// Inbound large-frame budget (process-wide, shared by WS frames >64KiB,
	// REST channel publish bodies and host gateway request bodies): at most
	// commMaxInboundSlots large reads, each charged commMaxMessageBytes, and at
	// most commMaxInboundBytes total charged inbound bytes (and, together with
	// queued bytes, commMaxMemBytes). Frames <= 64KiB reserve 64KiB transiently.
	// Relay / channel wrap scratch and decoded host.response bodies are charged
	// against the same inbound budget and released after enqueue/write.
	commLargeFrameThreshold = 64 << 10
	commMaxInboundSlots     = 2
	commMaxInboundBytes     = 20 << 20
	commInboundWait         = 1 * time.Second
	// Body read timeout after the message header has arrived (default 60s;
	// a 6MiB body at ~3.4Mbps needs ~15s). The wait for a message HEADER is
	// intentionally unbounded so idle connections are never closed.
	commBodyTimeout = 60 * time.Second
	// Host gateway concurrency gates: at most 2 in-flight requests per account
	// and 4 process-wide; pendingHost shares the process-wide ceiling. Each
	// in-flight host request charges commHostRequestCharge (4MiB: 1MiB body +
	// ~2.4MiB base64/JSON encode scratch) and each decoded host response
	// charges up to 4MiB until the gateway writes it. Both are bounded by the
	// shared 25MiB memory cap.
	commHostMaxInflightPerAccount = 2
	commHostMaxInflightTotal      = 4
	commHostMaxPending            = 4
	commHostRequestCharge         = 4 << 20
	// Host response headers cap (raw JSON bytes), charged against the inbound
	// budget so multi-MiB headers cannot bypass the large-response gate.
	commHostResponseMaxHeadersBytes = 64 << 10
	// Heavy-path concurrency gate: one large (>64KiB) relay / channel.publish /
	// host.response at a time process-wide so decode+verify+wrap peaks stay
	// within the inbound budget; small frames and small host responses bypass it
	// entirely (no false E_BUSY for normal traffic).
	commGateWait = 150 * time.Millisecond
	// Production defaults for the per-account relay/channel.publish budget.
	commMaxRatePerMinute = 600
	commMaxRateBurst     = 60
	// host.response has its own per-account budget so host page resources do
	// not consume the relay/channel.publish allowance.
	commHostRespRatePerMinute = 600
	commHostRespRateBurst     = 120
	commHelloTimeout          = 10 * time.Second
	commWriteTimeout          = 10 * time.Second
	// Host gateway response cap (request cap lives in chat_comm_host.go).
	commHostResponseMaxBody    = 4 << 20
	commHostResponseGateBytes  = 256 << 10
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
	// inboundBytes is the process-wide inbound buffer budget (see
	// commMaxInboundBytes). Guarded by mu.
	inboundBytes int64
	// inboundSlots bounds concurrent >64KiB WS / REST inbound buffers.
	inboundSlots chan struct{}
	// Pre-auth WebSocket connections (post-Accept, pre-hello).
	preauthTotal int
	preauthByIP  map[string]int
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
		inboundSlots:          make(chan struct{}, commMaxInboundSlots),
		preauthByIP:           map[string]int{},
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
	// queueMu serializes enqueue against signalClosed so a frame can never be
	// enqueued after the unregister drain has run (which would leak bytes in
	// queuedByAccount). Lock order: queueMu -> hub.mu.
	queueMu sync.Mutex
	host    atomic.Bool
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
	c.queueMu.Lock()
	c.closeOnce.Do(func() { close(c.closed) })
	c.queueMu.Unlock()
}

// enqueue queues one serialized message without blocking. It returns false
// when the connection is closed or any budget (per-conn, per-account,
// process-wide) would be exceeded (slow consumer drop; frames are never queued
// offline). Bytes stay charged until dequeue after the write completes.
func (c *commConn) enqueue(payload []byte) bool {
	if c.hub == nil {
		return false
	}
	size := int64(len(payload))
	if size <= 0 || size > commMaxQueuedBytesPerConn {
		return false
	}
	c.queueMu.Lock()
	defer c.queueMu.Unlock()
	if c.isClosed() {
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
	if h.inboundBytes+h.queuedTotal.Load()+size > commMaxMemBytes {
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
	queueMu   sync.Mutex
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
	s.queueMu.Lock()
	s.closeOnce.Do(func() { close(s.closed) })
	s.queueMu.Unlock()
}

func (s *commSubscriber) enqueue(payload []byte) bool {
	if s.conn != nil {
		return s.conn.enqueue(payload)
	}
	if s.hub == nil {
		return false
	}
	size := int64(len(payload))
	if size <= 0 || size > commChannelSubQueueBytes {
		return false
	}
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	if s.isClosed() {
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
	// Reject further enqueues first, then drain: enqueue holds queueMu across
	// charge + send, so no frame can slip in after the drain.
	conn.signalClosed()
	for {
		select {
		case payload := <-conn.send:
			conn.dequeue(payload)
		default:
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

// acquirePreauth reserves a pre-auth (post-Accept, pre-hello) connection slot
// for the client IP and process-wide. It returns false when either cap is hit;
// the caller then closes the socket without reading any frame.
func (h *commHub) acquirePreauth(ip string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.preauthTotal >= commMaxPreauthTotal {
		return false
	}
	if ip != "" && h.preauthByIP[ip] >= commMaxPreauthPerIP {
		return false
	}
	h.preauthTotal++
	if ip != "" {
		h.preauthByIP[ip]++
	}
	return true
}

func (h *commHub) releasePreauth(ip string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.preauthTotal > 0 {
		h.preauthTotal--
	}
	if ip != "" {
		if rem := h.preauthByIP[ip] - 1; rem > 0 {
			h.preauthByIP[ip] = rem
		} else {
			delete(h.preauthByIP, ip)
		}
	}
}

// acquireInboundLarge reserves one of the process-wide large inbound read slots
// (for a WS message, REST channel publish body, or host response body bigger
// than 64KiB). It is a no-op for small sizes.
func (h *commHub) acquireInboundLarge(size int64) bool {
	if size <= commLargeFrameThreshold {
		return true
	}
	select {
	case h.inboundSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (h *commHub) releaseInboundLarge(size int64) {
	if size <= commLargeFrameThreshold {
		return
	}
	select {
	case <-h.inboundSlots:
	default:
	}
}

// chargeInbound reserves size bytes of the process-wide inbound buffer budget.
// It blocks up to wait for the budget to drain (other connections' frames are
// released as they are processed) and returns false when the wait expires or
// the request would never fit. The returned release must be called after the
// inbound buffer has been released (frame processed / body written).
func (h *commHub) chargeInbound(size, wait int64) (bool, func()) {
	if size <= 0 {
		return true, func() {}
	}
	if size > commMaxInboundBytes || size > commMaxMemBytes {
		return false, func() {}
	}
	if wait < 0 {
		wait = 0
	}
	deadline := time.Now().Add(time.Duration(wait))
	for {
		h.mu.Lock()
		if h.inboundBytes+size <= commMaxInboundBytes &&
			h.inboundBytes+h.queuedTotal.Load()+size <= commMaxMemBytes {
			h.inboundBytes += size
			h.mu.Unlock()
			var once sync.Once
			return true, func() { once.Do(func() { h.releaseInbound(size) }) }
		}
		h.mu.Unlock()
		if time.Now().After(deadline) {
			return false, func() {}
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *commHub) releaseInbound(size int64) {
	if size <= 0 {
		return
	}
	h.mu.Lock()
	if rem := h.inboundBytes - size; rem > 0 {
		h.inboundBytes = rem
	} else {
		h.inboundBytes = 0
	}
	h.mu.Unlock()
}

// inboundUsed reports the currently charged inbound bytes (tests).
func (h *commHub) inboundUsed() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inboundBytes
}

// preauthCounts reports pre-auth totals (tests).
func (h *commHub) preauthCounts(ip string) (total, byIP int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.preauthTotal, h.preauthByIP[ip]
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

// publishChannelBuilder reports whether the channel has subscribers, which
// subscriber kinds are present (hasWS / hasSSE), and returns a build-and-deliver
// closure. The caller charges the memory budget for exactly the wrapped
// outbound payloads that will be allocated (WS wrap adds 40 bytes, SSE wrap
// adds 16) right before allocation and releases right after enqueue. All
// production callers go through publishWithBudget (P2-N29).
//
// charge (optional) is called once per payload kind immediately BEFORE that
// payload is allocated and returns a release that must be called right after
// the payload has been enqueued (the outbound queue budget owns the bytes from
// then on, so the transient wrap charge is not double-counted against them).
func (h *commHub) publishChannelBuilder(channel string, frameRaw []byte) (online, hasWS, hasSSE bool, deliver func(charge func(int64) (func(), bool)) bool) {
	h.mu.Lock()
	subs := make([]*commSubscriber, 0, len(h.channels[channel]))
	for sub := range h.channels[channel] {
		subs = append(subs, sub)
	}
	h.mu.Unlock()
	if len(subs) == 0 {
		return false, false, false, nil
	}
	for _, sub := range subs {
		if sub.conn != nil {
			hasWS = true
		} else {
			hasSSE = true
		}
	}
	return true, hasWS, hasSSE, func(charge func(int64) (func(), bool)) bool {
		delivered := false
		if hasWS {
			release := func() {}
			if charge != nil {
				rel, ok := charge(int64(len(frameRaw) + 40))
				if !ok {
					goto sse
				}
				release = rel
			}
			wsPayload := wrapChannelFrame(frameRaw)
			for _, sub := range subs {
				if sub.conn != nil && sub.enqueue(wsPayload) {
					delivered = true
				}
			}
			release()
		}
	sse:
		if hasSSE {
			release := func() {}
			if charge != nil {
				rel, ok := charge(int64(len(frameRaw) + 16))
				if !ok {
					return delivered
				}
				release = rel
			}
			ssePayload := wrapSSEChannelFrame(frameRaw)
			for _, sub := range subs {
				if sub.conn == nil && sub.enqueue(ssePayload) {
					delivered = true
				}
			}
			release()
		}
		return delivered
	}
}

// publishWrapCharge returns the byte charge for the wrapped payloads that
// publishChannelBuilder will allocate for the subscriber kinds present.
func publishWrapCharge(frameLen int, hasWS, hasSSE bool) int64 {
	var charge int64
	if hasWS {
		charge += int64(frameLen + 40)
	}
	if hasSSE {
		charge += int64(frameLen + 16)
	}
	return charge
}

// ---------------------------------------------------------------------------
// host request/response correlation
// ---------------------------------------------------------------------------

type hostResult struct {
	status  int
	headers map[string][]string
	body    []byte
	bad     bool
	// release returns the inbound budget charged for body to the hub. It is
	// owned by whoever consumes the result: the gateway releases it after
	// writing the response; a late/unmatched response releases it immediately.
	release func()
}

// dispatchHostRequest registers correlation, enqueues the host.request to all
// host-registered connections of accountID, and waits for the first
// host.response. Returned errCode is "" on success, "OFFLINE" when the account
// has no reachable host connection, "BUSY" when pendingHost is full, or
// "TIMEOUT" on timeout. A late response after timeout/cleanup is ignored.
func (h *commHub) dispatchHostRequest(ctx context.Context, accountID, reqID string, requestJSON []byte, timeout time.Duration, requestRelease func()) (hostResult, string) {
	// Buffer 2: the first response is delivered and the second (a duplicate or
	// concurrent race) can also be drained/released without blocking.
	respCh := make(chan hostResult, 2)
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
	// The request frame is now owned by the outbound queue budget (queue
	// charge accounts for the shared slice until the writers dequeue it), so
	// the gateway's construction charge (body + base64/JSON scratch) can be
	// returned before the 10s wait: holding 4MiB per in-flight request for the
	// whole wait would starve concurrent large inbound frames (P1-N6).
	if requestRelease != nil {
		requestRelease()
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
		commDrainHostResult(respCh)
		return hostResult{}, "TIMEOUT"
	case <-ctx.Done():
		commDrainHostResult(respCh)
		return hostResult{}, "TIMEOUT"
	}
}

// commDrainHostResult releases a response that arrived concurrently with the
// gateway timeout (it would otherwise hold its inbound charge forever).
func commDrainHostResult(ch chan hostResult) {
	select {
	case res := <-ch:
		if res.release != nil {
			res.release()
		}
	default:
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
		if res.release != nil {
			res.release()
		}
		return
	}
	select {
	case pending.resp <- res:
	default:
		if res.release != nil {
			res.release()
		}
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

// commGate returns the process-wide capacity-1 gate for heavy (large-frame
// or large-body) relay/channel.publish work. The gates are created eagerly in
// newHandler; a direct test api with nil slots falls back to a safe
// one-element channel (only used when the caller did not construct via
// newHandler).
func (a *api) commGate() chan struct{} {
	if a.commGateSlots == nil {
		a.commGateSlots = make(chan struct{}, 1)
	}
	return a.commGateSlots
}

// commGateLarge returns the separate capacity-1 gate for large host.response
// frames so they cannot starve relay/channel.publish.
func (a *api) commGateLarge() chan struct{} {
	if a.commGateSlotsLarge == nil {
		a.commGateSlotsLarge = make(chan struct{}, 1)
	}
	return a.commGateSlotsLarge
}

// commAcquireGate waits up to commGateWait for a capacity-1 gate. It returns
// the release function, or nil when the gate stayed busy.
func commAcquireGate(gate chan struct{}) func() {
	select {
	case gate <- struct{}{}:
		return func() { <-gate }
	case <-time.After(commGateWait):
		return nil
	}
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

// commHostRespAllowed bounds host.response frames per host account separately
// from relay/channel.publish so a host page loading many resources cannot
// consume the channel publish allowance or starve other paths.
func (a *api) commHostRespAllowed(accountID string) bool {
	if a.commHostRespLimiter == nil {
		return true
	}
	allowed, _ := a.commHostRespLimiter.allow("hostresp:" + accountID)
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

// commDrainMessage reads and discards the rest of a message so the next
// conn.Reader call sees a completed message. It allocates no payload buffer.
func commDrainMessage(reader io.Reader) {
	_, _ = io.Copy(io.Discard, reader)
}

// commReadInboundMessage reads one inbound WebSocket text message under the
// process-wide inbound budget. The budget is acquired BEFORE the payload
// buffer is allocated: every message first reserves the small-frame allowance
// (64KiB) and reads into a small growable buffer; messages that continue past
// the 64KiB threshold release the small reservation, take one of the two
// process-wide large-read slots and charge commMaxMessageBytes before growing
// the buffer to the full cap. The remainder is read directly into the same
// buffer (no io.ReadAll double allocation), so the charged bytes match the
// live buffer. When the budget is busy the message is drained to discard (no
// payload allocation) and "E_BUSY" is returned so the caller can reply with an
// error frame without holding any buffer. The returned release is idempotent
// (sync.Once) and must be called after the frame has been fully processed.
//
// largeSlot reports whether this message took one of the process-wide
// large-read slots (owned until release runs). Handlers that must allocate an
// additional large buffer for the same frame (host.response heavy path) reuse
// this slot instead of acquiring a second one (P1-N6).
func (a *api) commReadInboundMessage(reader io.Reader) (data []byte, release func(), largeSlot bool, code string) {
	hub := a.commHub
	waitMs := int64(commInboundWait / time.Millisecond)
	ok, smallRelease := hub.chargeInbound(commLargeFrameThreshold, waitMs)
	if !ok {
		commDrainMessage(reader)
		return nil, nil, false, "E_BUSY"
	}
	// Small messages (the common case: control frames, subscribe, tiny relay)
	// start in a 2KiB buffer that grows only as bytes arrive; the budget still
	// reserves the full 64KiB threshold until the message completes.
	small := make([]byte, 0, 2048)
	readChunk := make([]byte, 2048)
	n, err := io.ReadAtLeast(reader, readChunk, 1)
	if err != nil {
		smallRelease()
		return nil, nil, false, "READ_ERROR"
	}
	small = append(small, readChunk[:n]...)
	for {
		if len(small) > commLargeFrameThreshold {
			break
		}
		if len(small) == commMaxMessageBytes {
			smallRelease()
			commDrainMessage(reader)
			return nil, nil, false, "E_VALIDATION"
		}
		// Read more, up to the 64KiB threshold + 1 probe byte.
		want := commLargeFrameThreshold + 1 - len(small)
		if len(small)+want > commMaxMessageBytes {
			want = commMaxMessageBytes - len(small)
		}
		n, err = reader.Read(readChunk[:minInt(len(readChunk), want)])
		if n > 0 {
			small = append(small, readChunk[:n]...)
		}
		if err == io.EOF {
			return small, smallRelease, false, ""
		}
		if err != nil {
			smallRelease()
			return nil, nil, false, "READ_ERROR"
		}
	}
	// Message exceeds the small threshold: release the small reservation,
	// take a large-read slot and charge the full message budget before
	// growing the buffer.
	smallRelease()
	if !hub.acquireInboundLarge(commMaxMessageBytes) {
		commDrainMessage(io.MultiReader(bytes.NewReader(small), reader))
		return nil, nil, false, "E_BUSY"
	}
	ok, largeRelease := hub.chargeInbound(commMaxMessageBytes, waitMs)
	if !ok {
		hub.releaseInboundLarge(commMaxMessageBytes)
		commDrainMessage(io.MultiReader(bytes.NewReader(small), reader))
		return nil, nil, false, "E_BUSY"
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			largeRelease()
			hub.releaseInboundLarge(commMaxMessageBytes)
		})
	}
	full := make([]byte, len(small), commMaxMessageBytes)
	copy(full, small)
	small = nil
	readChunk = nil
	for len(full) < commMaxMessageBytes {
		// Read directly into the remaining capacity of the single buffer.
		want := commMaxMessageBytes - len(full)
		if want > 1<<20 {
			want = 1 << 20
		}
		probe := full[len(full):minInt(len(full)+want, cap(full))]
		n, rerr := reader.Read(probe)
		if n > 0 {
			full = full[:len(full)+n]
		}
		if rerr == io.EOF {
			return full, release, true, ""
		}
		if rerr != nil {
			release()
			return nil, nil, false, "READ_ERROR"
		}
	}
	// The cap was reached; one more byte means the message exceeds the cap.
	var probe [1]byte
	pn, perr := reader.Read(probe[:])
	if perr == io.EOF || (perr == nil && pn == 0) {
		return full, release, true, ""
	}
	release()
	commDrainMessage(reader)
	return nil, nil, false, "E_VALIDATION"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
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
	// Pre-auth connection caps BEFORE Accept: an unauthenticated peer must not
	// be able to open hundreds of sockets that each get a hello read buffer.
	clientIPStr := ""
	if ip := clientIP(r, a.cfg.TrustProxy); ip != nil {
		clientIPStr = *ip
	}
	if !a.commHub.acquirePreauth(clientIPStr) {
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	defer a.commHub.releasePreauth(clientIPStr)
	conn, err := websocket.Accept(w, r, acceptOpts)
	if err != nil {
		return
	}
	// During the hello phase the peer is unauthenticated: cap the first frame
	// at 64KiB (a hello is a few hundred bytes) so an anonymous socket cannot
	// buffer 6-8MiB. The full message limit is set after authentication.
	conn.SetReadLimit(commHelloReadLimit)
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
	// Authenticated: raise the message limit (6MiB frame + 64KiB envelope).
	conn.SetReadLimit(commMaxMessageBytes)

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
	// ignored (handlers re-validate JSON shape per frame type). The inbound
	// buffer is allocated only AFTER the process-wide inbound budget has been
	// reserved (see commReadInboundMessage), so concurrent large frames cannot
	// stack beyond the memory cap.
	//
	// Timeout policy (P0-N1): waiting for a message HEADER uses a cancelable
	// context with NO deadline, so an idle connection is never closed (coder/
	// websocket closes the socket when the Reader ctx expires). Once the header
	// is in and the message body is being read, a timer fires commBodyTimeout
	// (default 60s) after which the Reader ctx is canceled to cut a stalled
	// body (a peer that announced 6MiB and stopped sending) — this also guards
	// the inbound-budget slot. The timer is stopped once the body is complete.
	for {
		msgCtx, msgCancel := context.WithCancel(ctx)
		typ, reader, err := conn.Reader(msgCtx)
		if err != nil {
			msgCancel()
			commConnObj.signalClosed()
			_ = conn.CloseNow()
			<-writeDone
			return
		}
		if typ != websocket.MessageText {
			// Drain the message without allocating and keep the connection;
			// bound the drain with the same body timeout so a half-sent binary
			// frame cannot pin the read loop forever (P2-N22).
			drainTimer := time.AfterFunc(a.commBodyTimeoutValue(), msgCancel)
			commDrainMessage(reader)
			drainTimer.Stop()
			msgCancel()
			continue
		}
		bodyTimer := time.AfterFunc(a.commBodyTimeoutValue(), msgCancel)
		data, release, largeSlot, readCode := a.commReadInboundMessage(reader)
		bodyTimer.Stop()
		switch readCode {
		case "":
		case "READ_ERROR":
			if release != nil {
				release()
			}
			msgCancel()
			commConnObj.signalClosed()
			_ = conn.CloseNow()
			<-writeDone
			return
		case "E_BUSY":
			msgCancel()
			a.commSendError(commConnObj, "E_BUSY")
			continue
		case "E_VALIDATION":
			msgCancel()
			a.commSendError(commConnObj, "E_VALIDATION")
			continue
		}
		// The message is fully read; its buffer is independent of the reader
		// context. Release the body timeout context and keep only the
		// inbound-budget release around processing (deferred so a panic in a
		// handler cannot leak the slot/charge).
		msgCancel()
		func() {
			defer func() {
				if release != nil {
					release()
				}
			}()
			a.commHandleFrame(ctx, snap, commConnObj, data, largeSlot)
		}()
	}
}

// commBodyTimeoutValue returns the configured body read timeout (test override).
func (a *api) commBodyTimeoutValue() time.Duration {
	if a != nil && a.cfg.CommBodyTimeout > 0 {
		return a.cfg.CommBodyTimeout
	}
	return commBodyTimeout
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
// cannot hold the process-wide frame gate or allocate large copies. host.response
// has its own per-account limiter so host page resources cannot starve the
// other paths.
func (a *api) commHandleFrame(ctx context.Context, snap session.Snapshot, conn *commConn, data []byte, largeSlot bool) {
	msgType := commFrameType(data)
	rateCheckedRelay := false
	rateCheckedHostResp := false
	switch msgType {
	case "relay", "channel.publish":
		if !a.commRateAllowed(snap.AccountID) {
			a.commSendError(conn, "E_RATE_LIMITED")
			return
		}
		rateCheckedRelay = true
	case "host.response":
		if !a.commHostRespAllowed(snap.AccountID) {
			a.commSendError(conn, "E_RATE_LIMITED")
			return
		}
		rateCheckedHostResp = true
	}
	var light commLightIncoming
	if err := json.Unmarshal(data, &light); err != nil {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	// json.Unmarshal matches struct fields case-insensitively, so a frame with
	// {"Type": ...} bypasses the lowercase scan: re-check the decoded type for
	// every rate-limited path (P1-N4). Unknown types are also rate-limited per
	// account (P2-N14) so unknown large frames cannot consume the inbound slots
	// and JSON scan CPU indefinitely.
	switch light.Type {
	case "relay", "channel.publish":
		if !rateCheckedRelay && !a.commRateAllowed(snap.AccountID) {
			a.commSendError(conn, "E_RATE_LIMITED")
			return
		}
	case "host.response":
		if !rateCheckedHostResp && !a.commHostRespAllowed(snap.AccountID) {
			a.commSendError(conn, "E_RATE_LIMITED")
			return
		}
	case "channel.subscribe", "channel.unsubscribe", "host.register":
	default:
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
		a.commHandleHostResponse(snap.AccountID, data, largeSlot)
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
	frameRaw, ok := commExtractFrameMember(data)
	if !ok || len(frameRaw) == 0 || len(frameRaw) > commMaxFrameBytes || !json.Valid(frameRaw) {
		reply(false, false, "E_VALIDATION")
		return
	}
	releaseGate := a.acquireRelayGate(len(frameRaw))
	if releaseGate == nil {
		a.commSendError(conn, "E_BUSY")
		return
	}
	defer releaseGate()
	// Recipient frame: wrap the client's original frame bytes verbatim
	// (no re-encoding so payload bytes stay untouched). The wrapped payload is
	// charged against the inbound budget until the destination queue accepts
	// it (outbound queue budgets own it afterwards), so relaying to several
	// connections cannot stack unaccounted 6MiB copies.
	outSize := int64(len(frameRaw) + 96)
	ok, releaseOut := a.commHub.chargeInbound(outSize, int64(commInboundWait/time.Millisecond))
	if !ok {
		a.commSendError(conn, "E_BUSY")
		return
	}
	defer releaseOut()
	out := make([]byte, 0, outSize)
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

// acquireRelayGate serializes large relay/channel.publish work (frame > 64KiB)
// behind the capacity-1 heavy gate and returns its release; small frames do
// not take the gate so normal traffic never sees a false E_BUSY. The caller
// returns nil only when a large frame could not get the gate in time.
func (a *api) acquireRelayGate(frameOrBodyLen int) func() {
	if frameOrBodyLen <= commLargeFrameThreshold {
		return func() {}
	}
	return commAcquireGate(a.commGate())
}

func (a *api) commHandleChannelPublish(conn *commConn, data []byte, light commLightIncoming) {
	frameRaw, ok := commExtractFrameMember(data)
	if !ok || len(frameRaw) == 0 || len(frameRaw) > commMaxFrameBytes {
		a.commSendError(conn, "E_VALIDATION")
		return
	}
	releaseGate := a.acquireRelayGate(len(frameRaw))
	if releaseGate == nil {
		a.commSendError(conn, "E_BUSY")
		return
	}
	defer releaseGate()
	frame, code := validateChannelFrame(frameRaw, time.Now(), "")
	if code != "" {
		a.commSendError(conn, code)
		return
	}
	online, delivered := a.publishWithBudget(frame.Channel, frameRaw)
	reqID := commExtractMemberBytes(data, "reqId")
	a.commSendJSON(conn, struct {
		Type      string          `json:"type"`
		ReqID     json.RawMessage `json:"reqId"`
		Delivered bool            `json:"delivered"`
		Online    bool            `json:"online"`
	}{Type: "channel.publish.result", ReqID: rawReqIDOrNull(reqID), Delivered: delivered, Online: online})
}

// publishWithBudget wraps and delivers frameRaw to the channel's subscribers.
// The wrapped payloads (built lazily by publishChannelBuilder) are charged
// against the inbound budget by the ACTUAL subscriber kinds present (WS+SSE
// when both exist, only the present kind otherwise) before allocation; the
// outbound queue budgets own them after enqueue. The charge is attempted
// immediately (no blocking wait): the caller usually holds the inbound read
// charge and/or the heavy gate, and waiting 1s there would amplify E_BUSY for
// unrelated traffic. When the budget is momentarily unavailable the publish
// reports delivered=false with online=true (same semantics as queue-full
// drops).
func (a *api) publishWithBudget(channel string, frameRaw []byte) (online, delivered bool) {
	online, _, _, deliver := a.commHub.publishChannelBuilder(channel, frameRaw)
	if !online {
		return false, false
	}
	// Each payload kind reserves its wrap charge right before allocation and
	// releases it right after enqueue (queue budget owns the slice), so the
	// transient wrap buffer is never double-counted against the queued copy.
	// The charge does not block (no 1s wait while callers hold read charge /
	// heavy gate).
	return true, deliver(func(size int64) (func(), bool) {
		ok, rel := a.commHub.chargeInbound(size, 0)
		return rel, ok
	})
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

// commHandleHostResponse resolves one host.response frame into the pending host
// request. largeSlot reports whether the read loop already owns one of the
// process-wide large-read slots for this frame (true for any message >64KiB,
// which includes every heavy response >256KiB): the heavy path then reuses
// that slot instead of acquiring a second one, so concurrent heavy responses
// (two accounts / two host connections) and a heavy response interleaved with
// a large relay frame do not run out of slots (P1-N6).
func (a *api) commHandleHostResponse(accountID string, data []byte, largeSlot bool) {
	// Cheap pre-checks inside the gate: the type was already confirmed by
	// commHandleFrame; here we validate reqId/status and the bodyBase64 size
	// from raw slices before deciding whether the full JSON decode needs a
	// heavy slot. Small responses (<= 256KiB) do not take the large gate and
	// only charge their actual size; large ones take the separate large
	// host.response gate + a WS-class large slot and charge their decoded size
	// against the inbound budget so they cannot stack.
	reqIDRaw, hasReqID := commFindMemberRaw(data, "reqId")
	if !hasReqID {
		return
	}
	reqID := strings.TrimSpace(strings.Trim(strings.TrimSpace(string(reqIDRaw)), `"`))
	if reqID == "" || len(reqID) > 128 {
		return
	}
	var bodyEnc []byte
	if bodyRaw, ok := commFindMemberRaw(data, "bodyBase64"); ok {
		if len(bodyRaw) >= 2 && bodyRaw[0] == '"' && bodyRaw[len(bodyRaw)-1] == '"' && bytes.IndexByte(bodyRaw, '\\') < 0 {
			bodyEnc = bodyRaw[1 : len(bodyRaw)-1]
		} else {
			// Escaped/odd base64 member: malformed for our wire contract.
			a.commHub.completeHostResponse(accountID, reqID, hostResult{bad: true})
			return
		}
	}
	if int64(len(bodyEnc)) > int64(base64.StdEncoding.EncodedLen(commHostResponseMaxBody)) {
		a.commHub.completeHostResponse(accountID, reqID, hostResult{bad: true})
		return
	}
	headersRaw, _ := commFindMemberRaw(data, "headers")
	headersBound := int64(len(headersRaw))
	if headersBound > commHostResponseMaxHeadersBytes {
		a.commHub.completeHostResponse(accountID, reqID, hostResult{bad: true})
		return
	}
	// Decoded size upper bound; the charge covers both the decoded body
	// allocation (base64 expands 4/3) and the raw headers JSON decoded into
	// maps/strings (P2-N13).
	decodedBound := int64(base64.StdEncoding.DecodedLen(len(bodyEnc))) + headersBound
	heavy := decodedBound > commHostResponseGateBytes
	var releaseGate func()
	if heavy {
		releaseGate = commAcquireGate(a.commGateLarge())
		if releaseGate == nil {
			a.commHub.completeHostResponse(accountID, reqID, hostResult{bad: true})
			return
		}
		defer releaseGate()
		// A heavy response is >256KiB, so it always arrived through the
		// large-read path and the read loop already holds a large-read slot
		// for this frame: reuse it. Only a direct (non-read-loop) caller must
		// acquire its own slot.
		if !largeSlot {
			if !a.commHub.acquireInboundLarge(commMaxMessageBytes) {
				a.commHub.completeHostResponse(accountID, reqID, hostResult{bad: true})
				return
			}
			defer a.commHub.releaseInboundLarge(commMaxMessageBytes)
		}
	}
	ok, bodyRelease := a.commHub.chargeInbound(decodedBound, int64(commInboundWait/time.Millisecond))
	if !ok {
		a.commHub.completeHostResponse(accountID, reqID, hostResult{bad: true})
		return
	}
	res := hostResult{headers: map[string][]string{}, release: bodyRelease}
	var msg commHostResponseIncoming
	if err := json.Unmarshal(data, &msg); err != nil {
		bodyRelease()
		return
	}
	res.status = msg.Status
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
	if len(bodyEnc) > 0 {
		// Decode directly into a decoded-size buffer (base64.StdEncoding.Decode
		// takes []byte src) so the 5.3MiB base64 text is not copied into a
		// string first (P2-N5).
		decoded := make([]byte, base64.StdEncoding.DecodedLen(len(bodyEnc)))
		n, derr := base64.StdEncoding.Decode(decoded, bodyEnc)
		if derr != nil || n > commHostResponseMaxBody {
			res.bad = true
		} else {
			res.body = decoded[:n]
		}
	}
	if res.status < 100 || res.status > 599 {
		res.bad = true
	}
	if res.bad || len(res.body) == 0 {
		if res.release != nil {
			res.release()
			res.release = nil
		}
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
