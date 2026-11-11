package site

import (
	"context"
	"sync"
	"time"
)

// Endpoint modes. `tunnel` routes to the account's frp channel (the Host header
// is preserved so frps can pick the proxy); `proxy` routes to a direct http(s)
// URL (Host is rewritten to the target).
const (
	ModeProxy  = "proxy"
	ModeTunnel = "tunnel"
)

// Upstream path modes (proxy mode only).
const (
	// PathModePrefix appends the request path to the target's base path:
	// target https://up/api + /users -> https://up/api/users.
	PathModePrefix = "prefix"
	// PathModeStrip removes the target's base path from the request path when
	// the request lives under it: target https://up/api + /api/users ->
	// https://up/users. Requests outside the prefix pass through unchanged.
	PathModeStrip = "strip"
)

// Route is the resolved data-plane route for one site host.
type Route struct {
	// Host is the normalised FQDN the request arrived on.
	Host string
	// AccountID is the owning account (uuid as text).
	AccountID string
	// Mode is ModeProxy or ModeTunnel.
	Mode string
	// Target is the absolute http(s) URL the proxy connects to. An empty
	// target means the route cannot be served (branded 502 upstream config).
	Target string
	// PathMode is PathModePrefix or PathModeStrip (proxy mode; tunnel routes
	// ignore it because frps owns the path).
	PathMode string
	// Headers are the decrypted custom request headers injected on every
	// proxy request. They are never logged and never returned by the API.
	Headers map[string]string
	// TrustedUpstream marks operator-controlled targets. Tunnel routes point
	// at the configured frps vhost (SITE_CHANNEL_TARGET) and may legitimately
	// use private/compose-internal addresses, so they bypass the SSRF guard.
	// User-supplied proxy targets MUST leave this false.
	TrustedUpstream bool
	// Version is a monotonically increasing change marker when the backing
	// store has one. 0 means "not tracked" (the endpoints table has no version
	// column); the gateway still echoes it for diagnostics.
	Version int64
}

// Resolver resolves a normalised site FQDN to an active route.
//
// A nil route with a nil error means "not registered / not served": the
// gateway answers with the branded 404 and never contacts an upstream.
type Resolver interface {
	Resolve(ctx context.Context, host string) (*Route, error)
}

// Cache wraps a Resolver with the 1s hot-update cache required by the
// site-gateway spec. Both positive and negative results are cached (a
// negative entry stops unregistered hosts from hitting the database on every
// request); errors are never cached.
//
// A TTL of zero disables caching entirely (every request queries the
// resolver). Invalidate is the hook management writes use to make their own
// instance see the change immediately; other instances converge within one
// TTL.
type Cache struct {
	resolver Resolver
	ttl      time.Duration
	now      func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	route     *Route
	expiresAt time.Time
}

// NewCache builds a caching resolver. ttl <= 0 disables caching.
func NewCache(resolver Resolver, ttl time.Duration) *Cache {
	return &Cache{
		resolver: resolver,
		ttl:      ttl,
		now:      time.Now,
		entries:  make(map[string]cacheEntry),
	}
}

// SetClock replaces the clock (tests).
func (c *Cache) SetClock(now func() time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// Resolve returns the cached route when fresh, otherwise asks the wrapped
// resolver and caches the result.
func (c *Cache) Resolve(ctx context.Context, host string) (*Route, error) {
	if c.ttl <= 0 {
		return c.resolver.Resolve(ctx, host)
	}

	c.mu.Lock()
	entry, ok := c.entries[host]
	now := c.now()
	if ok && entry.expiresAt.After(now) {
		c.mu.Unlock()
		return entry.route, nil
	}
	if ok {
		delete(c.entries, host)
	}
	c.mu.Unlock()

	route, err := c.resolver.Resolve(ctx, host)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.entries[host] = cacheEntry{route: route, expiresAt: c.now().Add(c.ttl)}
	c.mu.Unlock()
	return route, nil
}

// Invalidate drops the entry for one host.
func (c *Cache) Invalidate(host string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, NormalizeHost(host))
}

// InvalidateAll drops every cached host (management bulk writes).
func (c *Cache) InvalidateAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]cacheEntry)
}

// Len reports the number of cached hosts (tests/diagnostics).
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for host, entry := range c.entries {
		if !entry.expiresAt.After(now) {
			delete(c.entries, host)
		}
	}
	return len(c.entries)
}
