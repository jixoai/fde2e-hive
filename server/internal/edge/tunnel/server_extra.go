package tunnel

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

// workConnCacheEntry is an immutable Login/NewProxy auth snapshot. Tunnel
// values are never mutated after Lookup, so sharing the pointer is safe.
type workConnCacheEntry struct {
	snapshot *Tunnel
	expires  time.Time
}

// workConnCache bounds NewWorkConn authorisation DB reads. frps calls the
// NewWorkConn plugin hook for every data connection, so a short positive cache
// (default 1s) keeps the hook cheap while keeping revoke convergence in the
// same order as the site gateway's 1s route cache.
type workConnCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]workConnCacheEntry
	now     func() time.Time
}

func newWorkConnCache(ttl time.Duration, max int) *workConnCache {
	if ttl <= 0 {
		ttl = DefaultWorkConnCacheTTL
	}
	if max <= 0 {
		max = 4096
	}
	return &workConnCache{
		ttl:     ttl,
		max:     max,
		entries: make(map[string]workConnCacheEntry),
		now:     time.Now,
	}
}

func (c *workConnCache) Get(id string) *Tunnel {
	if c == nil || id == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[id]
	if !ok {
		return nil
	}
	if !c.now().Before(entry.expires) {
		delete(c.entries, id)
		return nil
	}
	return entry.snapshot
}

func (c *workConnCache) Put(snapshot *Tunnel) {
	if c == nil || snapshot == nil || snapshot.ID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for id, entry := range c.entries {
		if !now.Before(entry.expires) {
			delete(c.entries, id)
		}
	}
	if len(c.entries) >= c.max {
		// Bounded memory: evict one arbitrary entry; expired entries were
		// already dropped above.
		for id := range c.entries {
			delete(c.entries, id)
			break
		}
	}
	c.entries[snapshot.ID] = workConnCacheEntry{snapshot: snapshot, expires: now.Add(c.ttl)}
}

func (c *workConnCache) Delete(id string) {
	if c == nil || id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, id)
}

func (c *workConnCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// handleNewWorkConn is the frps NewWorkConn plugin hook: every frp data
// connection passes through here before frps accepts it. Rejecting an inactive
// endpoint therefore stops new HTTP/TCP data connections even while the frpc
// control connection remains established (frp v0.62.1 has no server-side
// proxy-close API; established connections end on their next protocol event).
func (s *Server) handleNewWorkConn(ctx context.Context, w http.ResponseWriter, r *http.Request, raw json.RawMessage) {
	var content newWorkConnContent
	if err := json.Unmarshal(raw, &content); err != nil {
		s.recordReject(ctx, "NewWorkConn", "", nil, "invalid_request", "请求格式无效", ipFromAddress(r.RemoteAddr), nil)
		writeJSON(w, http.StatusOK, rejectResponse("请求格式无效"))
		return
	}
	channelID, token := credentialsFromMetas(content.User.Metas)
	clientIP := ipFromAddress(r.RemoteAddr)
	if channelID == "" || token == "" {
		s.recordReject(ctx, "NewWorkConn", channelID, nil, "missing_credentials", "缺少通道凭据", clientIP, map[string]any{
			"runID": content.User.RunID,
		})
		writeJSON(w, http.StatusOK, rejectResponse("缺少通道凭据"))
		return
	}
	channel, code, reason := s.authorizeCached(ctx, channelID, token)
	if code != "" {
		s.recordReject(ctx, "NewWorkConn", channelID, channel, code, reason, clientIP, map[string]any{
			"runID": content.User.RunID,
		})
		writeJSON(w, http.StatusOK, rejectResponse(reason))
		return
	}
	writeJSON(w, http.StatusOK, allowResponse())
}

// handlePing is the frps Ping plugin hook. Rejecting a heartbeat makes frps
// answer with a Pong error, and frpc closes its control session and retries
// Login (which is then rejected). This is the mechanism that actively drops an
// already-connected frpc on revoke/expire/ban: the next heartbeat (<=10s by
// default) tears the control connection down. frp v0.62.1 itself exposes no
// server-side proxy-close API, so this is the protocol-supported equivalent.
func (s *Server) handlePing(ctx context.Context, w http.ResponseWriter, r *http.Request, raw json.RawMessage) {
	var content pingContent
	if err := json.Unmarshal(raw, &content); err != nil {
		writeJSON(w, http.StatusOK, allowResponse())
		return
	}
	channelID, token := credentialsFromMetas(content.User.Metas)
	if channelID == "" || token == "" {
		// Do not kill a client whose login did not carry channel metas: the
		// plugin only governs channel-authenticated tunnels.
		writeJSON(w, http.StatusOK, allowResponse())
		return
	}
	channel, code, reason := s.authorizeCached(ctx, channelID, token)
	if code != "" {
		s.recordReject(ctx, "Ping", channelID, channel, code, reason, ipFromAddress(r.RemoteAddr), map[string]any{
			"runID": content.User.RunID,
		})
		writeJSON(w, http.StatusOK, rejectResponse(reason))
		return
	}
	writeJSON(w, http.StatusOK, allowResponse())
}

// handleCloseProxy is the passive frps CloseProxy notification (frpc closed a
// proxy). It drops the cached snapshot so a rotate/revoke takes effect at once
// and writes one informational audit row. It never rejects: the proxy is
// already closed on the frps side.
func (s *Server) handleCloseProxy(ctx context.Context, w http.ResponseWriter, r *http.Request, raw json.RawMessage) {
	var content closeProxyContent
	if err := json.Unmarshal(raw, &content); err != nil {
		writeJSON(w, http.StatusOK, allowResponse())
		return
	}
	channelID, _ := credentialsFromMetas(content.User.Metas)
	s.workConnCache.Delete(channelID)
	if validTunnelID(channelID) {
		rec := AuditRecord{
			EventType: EventProxyClose,
			Summary:   "通道代理已关闭：" + strings.TrimSpace(content.ProxyName),
			Severity:  audit.SeverityInfo,
			TunnelID:  channelID,
			ActorName: "tunnel-plugin",
			IP:        ipFromAddress(r.RemoteAddr),
			Meta: map[string]any{
				"op":        "CloseProxy",
				"proxyName": strings.TrimSpace(content.ProxyName),
				"runID":     content.User.RunID,
			},
		}
		if err := s.store.Record(ctx, rec); err != nil {
			s.logger.Warn("tunnel close audit failed", "channel_id", channelID, "error", err)
		}
	}
	writeJSON(w, http.StatusOK, allowResponse())
}
