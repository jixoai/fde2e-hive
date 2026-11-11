package webrtc

import (
	"context"
	"io"
	"net"
	"sync"
	"time"

	"github.com/pion/turn/v5"
	"golang.org/x/time/rate"
)

// DefaultTurnBandwidthKbps is the accounts.turn_bandwidth_kbps default. It is
// used when an allocation has no explicit account bucket (static test
// credentials) so a missing lookup never means "unlimited".
const DefaultTurnBandwidthKbps = 2_000

// bytesPerKbps is the bytes/second conversion used by frps and TURN:
// 1 kbps = 125 bytes/s, so 20 Mbps = 2,500,000 B/s.
const bytesPerKbps = 125

const (
	minBurstBytes = 64 * 1024
	maxTCPChunk   = 32 * 1024
)

// AllocationRegistry owns the per-account shared token buckets, the live
// allocation closers (for revocation) and the per-account allocation count.
//
// All allocations of one account share one bucket: the bandwidth is a
// reservation on the account, not a per-connection cap. UDP over-budget
// datagrams are dropped silently (Allow); TCP waits (WaitN) and therefore
// applies backpressure without changing the protocol.
type AllocationRegistry struct {
	mu              sync.Mutex
	buckets         map[string]*rate.Limiter
	closers         map[string]map[io.Closer]struct{}
	usernames       map[string]map[string]struct{}
	quotaPerAccount int
	now             func() time.Time
}

// NewAllocationRegistry builds a registry. quotaPerAccount <= 0 disables the
// per-account concurrent-allocation quota (QuotaHandler always allows).
func NewAllocationRegistry(quotaPerAccount int) *AllocationRegistry {
	return &AllocationRegistry{
		buckets:         make(map[string]*rate.Limiter),
		closers:         make(map[string]map[io.Closer]struct{}),
		usernames:       make(map[string]map[string]struct{}),
		quotaPerAccount: quotaPerAccount,
		now:             time.Now,
	}
}

// SetClock replaces the bucket clock (tests).
func (r *AllocationRegistry) SetClock(now func() time.Time) {
	if now == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
	for _, limiter := range r.buckets {
		limiter.SetLimitAt(now(), limiter.Limit())
		limiter.SetBurstAt(now(), limiter.Burst())
	}
}

// SetBandwidth updates the account bucket to turn_bandwidth_kbps. Existing
// wrapped connections consult the registry per operation, so a rate change
// applies immediately without reconnecting. kbps <= 0 blocks all traffic.
func (r *AllocationRegistry) SetBandwidth(accountID string, kbps int) {
	if accountID == "" {
		return
	}
	if kbps < 0 {
		kbps = 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setBandwidthLocked(accountID, kbps)
}

func (r *AllocationRegistry) setBandwidthLocked(accountID string, kbps int) {
	bytesPerSecond := float64(kbps) * bytesPerKbps
	if bytesPerSecond < 0 {
		bytesPerSecond = 0
	}
	burst := int(bytesPerSecond)
	if burst < minBurstBytes {
		burst = minBurstBytes
	}
	now := r.now()
	if limiter, ok := r.buckets[accountID]; ok {
		limiter.SetLimitAt(now, rate.Limit(bytesPerSecond))
		limiter.SetBurstAt(now, burst)
		return
	}
	r.buckets[accountID] = rate.NewLimiter(rate.Limit(bytesPerSecond), burst)
}

// Bandwidth reports the current bucket rate in kbps (diagnostics/tests).
func (r *AllocationRegistry) Bandwidth(accountID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	limiter, ok := r.buckets[accountID]
	if !ok {
		return DefaultTurnBandwidthKbps
	}
	return int(float64(limiter.Limit()) / bytesPerKbps)
}

func (r *AllocationRegistry) limiterLocked(accountID string) *rate.Limiter {
	if limiter, ok := r.buckets[accountID]; ok {
		return limiter
	}
	// Unknown account (static test credential): apply the default reservation
	// rather than silently allowing unlimited relay traffic.
	r.setBandwidthLocked(accountID, DefaultTurnBandwidthKbps)
	return r.buckets[accountID]
}

// Allow consumes n bytes from the account bucket. UDP uses this to drop
// over-budget datagrams.
func (r *AllocationRegistry) Allow(accountID string, n int) bool {
	if accountID == "" {
		return true
	}
	if n <= 0 {
		return true
	}
	r.mu.Lock()
	limiter := r.limiterLocked(accountID)
	now := r.now()
	r.mu.Unlock()
	return limiter.AllowN(now, n)
}

// WaitN blocks until n bytes fit in the account bucket (TCP backpressure).
func (r *AllocationRegistry) WaitN(ctx context.Context, accountID string, n int) error {
	if accountID == "" || n <= 0 {
		return nil
	}
	r.mu.Lock()
	limiter := r.limiterLocked(accountID)
	r.mu.Unlock()
	for n > 0 {
		chunk := n
		if chunk > maxTCPChunk {
			chunk = maxTCPChunk
		}
		if err := limiter.WaitN(ctx, chunk); err != nil {
			return err
		}
		n -= chunk
	}
	return nil
}

// RegisterUsername records which TURN usernames currently back an account's
// allocations. The revocation watcher uses it to query exactly the rows that
// matter instead of scanning the table.
func (r *AllocationRegistry) RegisterUsername(accountID, username string) {
	if accountID == "" || username == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	set, ok := r.usernames[accountID]
	if !ok {
		set = make(map[string]struct{})
		r.usernames[accountID] = set
	}
	set[username] = struct{}{}
}

// Usernames returns a copy of the usernames currently associated with an
// account.
func (r *AllocationRegistry) Usernames(accountID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	set := r.usernames[accountID]
	out := make([]string, 0, len(set))
	for username := range set {
		out = append(out, username)
	}
	return out
}

// Accounts returns the accounts with at least one live allocation.
func (r *AllocationRegistry) Accounts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.closers))
	for accountID, closers := range r.closers {
		if len(closers) > 0 {
			out = append(out, accountID)
		}
	}
	return out
}

// Track registers an allocation-owned closer. The returned remove function is
// idempotent; wrappers call it from Close.
func (r *AllocationRegistry) Track(accountID string, closer io.Closer) func() {
	if accountID == "" || closer == nil {
		return func() {}
	}
	r.mu.Lock()
	set, ok := r.closers[accountID]
	if !ok {
		set = make(map[io.Closer]struct{})
		r.closers[accountID] = set
	}
	set[closer] = struct{}{}
	r.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			set := r.closers[accountID]
			delete(set, closer)
			if len(set) == 0 {
				delete(r.closers, accountID)
				delete(r.usernames, accountID)
			}
		})
	}
}

// AllocationCount reports the live allocation count for an account.
func (r *AllocationRegistry) AllocationCount(accountID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.closers[accountID])
}

// AllowAllocation is the pion QuotaHandler: per-account concurrent allocation
// cap. The count is maintained by the relay generator (one closer per
// allocation).
func (r *AllocationRegistry) AllowAllocation(accountID string) bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.quotaPerAccount <= 0 {
		return true
	}
	return len(r.closers[accountID]) < r.quotaPerAccount
}

// CloseAccount closes every live relay closer for an account (revoke/ban) and
// returns how many were closed.
func (r *AllocationRegistry) CloseAccount(accountID string) int {
	if accountID == "" {
		return 0
	}
	r.mu.Lock()
	closers := make([]io.Closer, 0, len(r.closers[accountID]))
	for closer := range r.closers[accountID] {
		closers = append(closers, closer)
	}
	// The account is being revoked: drop its username bindings even if a
	// wrapped closer's Close is slow or a test fake does not unregister.
	delete(r.usernames, accountID)
	r.mu.Unlock()
	for _, closer := range closers {
		_ = closer.Close()
	}
	return len(closers)
}

// ---------------------------------------------------------------------------
// RelayAddressGenerator wrapper
// ---------------------------------------------------------------------------

// limitedRelayGenerator wraps the port-range generator so every relay socket,
// listener and TCP relay connection is (a) charged to the account's shared
// token bucket and (b) tracked for revocation.
type limitedRelayGenerator struct {
	inner    turn.RelayAddressGenerator
	registry *AllocationRegistry
}

func newLimitedRelayGenerator(inner turn.RelayAddressGenerator, registry *AllocationRegistry) turn.RelayAddressGenerator {
	if inner == nil || registry == nil {
		return inner
	}
	return &limitedRelayGenerator{inner: inner, registry: registry}
}

func (g *limitedRelayGenerator) Validate() error {
	return g.inner.Validate()
}

func (g *limitedRelayGenerator) AllocatePacketConn(conf turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	conn, addr, err := g.inner.AllocatePacketConn(conf)
	if err != nil {
		return nil, nil, err
	}
	wrapped := &trackedPacketConn{
		PacketConn: conn,
		registry:   g.registry,
		accountID:  conf.UserID,
	}
	wrapped.remove = g.registry.Track(conf.UserID, wrapped)
	return wrapped, addr, nil
}

func (g *limitedRelayGenerator) AllocateListener(conf turn.AllocateListenerConfig) (net.Listener, net.Addr, error) {
	listener, addr, err := g.inner.AllocateListener(conf)
	if err != nil {
		return nil, nil, err
	}
	wrapped := &trackedListener{
		Listener:  listener,
		registry:  g.registry,
		accountID: conf.UserID,
		conns:     make(map[*trackedConn]struct{}),
	}
	wrapped.remove = g.registry.Track(conf.UserID, wrapped)
	return wrapped, addr, nil
}

func (g *limitedRelayGenerator) AllocateConn(conf turn.AllocateConnConfig) (net.Conn, error) {
	conn, err := g.inner.AllocateConn(conf)
	if err != nil {
		return nil, err
	}
	wrapped := &trackedConn{
		Conn:      conn,
		registry:  g.registry,
		accountID: conf.UserID,
	}
	wrapped.remove = g.registry.Track(conf.UserID, wrapped)
	return wrapped, nil
}

// ---------------------------------------------------------------------------
// net wrappers
// ---------------------------------------------------------------------------

type trackedPacketConn struct {
	net.PacketConn
	registry  *AllocationRegistry
	accountID string
	remove    func()
	closeOnce sync.Once
	closeErr  error
}

func (c *trackedPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, addr, err := c.PacketConn.ReadFrom(b)
		if err != nil {
			return n, addr, err
		}
		if c.registry.Allow(c.accountID, n) {
			return n, addr, nil
		}
		// Over-budget UDP datagram: drop it and keep the relay alive.
	}
}

func (c *trackedPacketConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	if !c.registry.Allow(c.accountID, len(b)) {
		// Silently drop: UDP has no backpressure and the peer will retry.
		return len(b), nil
	}
	return c.PacketConn.WriteTo(b, addr)
}

func (c *trackedPacketConn) Close() error {
	c.closeOnce.Do(func() {
		if c.remove != nil {
			c.remove()
		}
		c.closeErr = c.PacketConn.Close()
	})
	return c.closeErr
}

type trackedListener struct {
	net.Listener
	registry  *AllocationRegistry
	accountID string
	remove    func()

	mu        sync.Mutex
	conns     map[*trackedConn]struct{}
	closed    bool
	closeOnce sync.Once
	closeErr  error
}

func (l *trackedListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tracked := &trackedConn{
		Conn:      conn,
		registry:  l.registry,
		accountID: l.accountID,
		onClose:   l.removeConn,
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		_ = conn.Close()
		return nil, net.ErrClosed
	}
	l.conns[tracked] = struct{}{}
	l.mu.Unlock()
	return tracked, nil
}

func (l *trackedListener) removeConn(conn *trackedConn) {
	l.mu.Lock()
	delete(l.conns, conn)
	l.mu.Unlock()
}

func (l *trackedListener) Close() error {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		l.closed = true
		conns := make([]*trackedConn, 0, len(l.conns))
		for conn := range l.conns {
			conns = append(conns, conn)
		}
		l.conns = make(map[*trackedConn]struct{})
		l.mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
		if l.remove != nil {
			l.remove()
		}
		l.closeErr = l.Listener.Close()
	})
	return l.closeErr
}

type trackedConn struct {
	net.Conn
	registry  *AllocationRegistry
	accountID string
	remove    func()
	onClose   func(*trackedConn)
	closeOnce sync.Once
	closeErr  error
}

func (c *trackedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 && c.registry != nil {
		_ = c.registry.WaitN(context.Background(), c.accountID, n)
	}
	return n, err
}

func (c *trackedConn) Write(b []byte) (int, error) {
	if c.registry != nil {
		if err := c.registry.WaitN(context.Background(), c.accountID, len(b)); err != nil {
			return 0, err
		}
	}
	return c.Conn.Write(b)
}

func (c *trackedConn) Close() error {
	c.closeOnce.Do(func() {
		if c.onClose != nil {
			c.onClose(c)
		}
		if c.remove != nil {
			c.remove()
		}
		c.closeErr = c.Conn.Close()
	})
	return c.closeErr
}
