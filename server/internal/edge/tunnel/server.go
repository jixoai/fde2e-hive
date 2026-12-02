package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

// Audit event types written by the plugin. Rejections are split by operation so
// the console can distinguish a failed login from a failed proxy registration;
// protocol-level failures use the Node-era generic reject type.
const (
	EventLoginOK        = "tunnel.login.ok"
	EventLoginFail      = "tunnel.login.fail"
	EventProxyOpen      = "tunnel.proxy.open"
	EventProxyReject    = "tunnel.proxy.reject"
	EventWorkConnReject = "tunnel.workconn.reject"
	EventPingReject     = "tunnel.ping.reject"
	EventProxyClose     = "tunnel.proxy.close"
	EventPluginReject   = "tunnel.plugin.reject"
)

// Server is the frps server-plugin HTTP surface.
type Server struct {
	cfg    Config
	store  Store
	logger *slog.Logger
	mux    *http.ServeMux

	// workConnCache short-circuits the NewWorkConn authorisation hook with a
	// Login/NewProxy snapshot. It bounds revocation convergence for new data
	// connections to the cache TTL (default 1s).
	workConnCache *workConnCache
}

// NewServer validates the configuration and builds the plugin routes.
func NewServer(cfg Config, store Store, logger *slog.Logger) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("tunnel config: %w", err)
	}
	if store == nil {
		return nil, errors.New("tunnel: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}

	server := &Server{
		cfg:           cfg,
		store:         store,
		logger:        logger,
		workConnCache: newWorkConnCache(cfg.workConnCacheTTL(), 4096),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", server.handleHealthz)
	mux.HandleFunc("GET /readyz", server.handleReadyz)
	// frps posts to [[httpPlugins]].path, e.g. /frps/plugin/<secret>.
	mux.HandleFunc("POST /frps/plugin/{secret...}", server.handlePlugin)
	mux.HandleFunc("POST /frps/plugin", server.handleUnauthorizedPluginPath)
	mux.HandleFunc("/", server.handleNotFound)
	server.mux = mux
	return server, nil
}

// Handler exposes the route table for tests and for http.Server use.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// Serve runs the plugin server until ctx is cancelled, then stops accepting new
// connections, drains in-flight requests within ShutdownTimeout, and confirms
// the listener is closed before returning.
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	if listener == nil {
		return errors.New("tunnel: nil listener")
	}
	server := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(listener) }()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
		defer cancel()
		shutdownErr := server.Shutdown(shutdownCtx)
		serveErr := <-errCh
		if shutdownErr != nil {
			return fmt.Errorf("tunnel shutdown: %w", shutdownErr)
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return nil
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.ReadyTimeout)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		s.logger.Error("tunnel readiness probe failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]bool{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]string{
		"code":    "E_NOT_FOUND",
		"message": "接口不存在",
	})
}

func (s *Server) handleUnauthorizedPluginPath(w http.ResponseWriter, r *http.Request) {
	s.logger.Warn("frps plugin path rejected", "remote", r.RemoteAddr)
	writeJSON(w, http.StatusUnauthorized, rejectResponse("插件路径未授权"))
}

func (s *Server) handlePlugin(w http.ResponseWriter, r *http.Request) {
	if !SecretMatches(r.PathValue("secret"), s.cfg.PluginSecret) {
		s.handleUnauthorizedPluginPath(w, r)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPluginBodyBytes))
	if err != nil {
		s.recordReject(r.Context(), "", "", nil, "invalid_request", "请求格式无效", ipFromAddress(r.RemoteAddr), nil)
		writeJSON(w, http.StatusOK, rejectResponse("请求格式无效"))
		return
	}

	var request pluginRequest
	if err := json.Unmarshal(body, &request); err != nil {
		s.recordReject(r.Context(), "", "", nil, "invalid_request", "请求格式无效", ipFromAddress(r.RemoteAddr), nil)
		writeJSON(w, http.StatusOK, rejectResponse("请求格式无效"))
		return
	}
	op := strings.TrimSpace(request.Op)
	s.logger.Debug("frps plugin request", "op", op, "remote", r.RemoteAddr)
	if op == "" || len(request.Content) == 0 || string(request.Content) == "null" {
		s.recordReject(r.Context(), op, "", nil, "invalid_request", "请求格式无效", ipFromAddress(r.RemoteAddr), nil)
		writeJSON(w, http.StatusOK, rejectResponse("请求格式无效"))
		return
	}

	switch op {
	case "Login":
		s.handleLogin(r.Context(), w, r, request.Content)
	case "NewProxy":
		s.handleNewProxy(r.Context(), w, r, request.Content)
	case "NewWorkConn":
		s.handleNewWorkConn(r.Context(), w, r, request.Content)
	case "Ping":
		s.handlePing(r.Context(), w, r, request.Content)
	case "CloseProxy":
		s.handleCloseProxy(r.Context(), w, r, request.Content)
	default:
		s.recordReject(r.Context(), op, "", nil, "unsupported_op", "不支持的插件操作", ipFromAddress(r.RemoteAddr), nil)
		writeJSON(w, http.StatusOK, rejectResponse("不支持的插件操作"))
	}
}

func (s *Server) handleLogin(ctx context.Context, w http.ResponseWriter, r *http.Request, raw json.RawMessage) {
	var content loginContent
	if err := json.Unmarshal(raw, &content); err != nil {
		s.recordReject(ctx, "Login", "", nil, "invalid_request", "请求格式无效", ipFromAddress(r.RemoteAddr), nil)
		writeJSON(w, http.StatusOK, rejectResponse("请求格式无效"))
		return
	}

	channelID, token := credentialsFromMetas(content.Metas)
	clientIP := firstNonEmpty(ipFromAddress(content.ClientAddress), ipFromAddress(r.RemoteAddr))
	if channelID == "" || token == "" {
		s.recordReject(ctx, "Login", channelID, nil, "missing_credentials", "缺少隧道凭据", clientIP, map[string]any{
			"runID": content.RunID,
		})
		writeJSON(w, http.StatusOK, rejectResponse("缺少隧道凭据"))
		return
	}

	channel, code, reason := s.authorize(ctx, channelID, token)
	if code != "" {
		s.recordReject(ctx, "Login", channelID, channel, code, reason, clientIP, map[string]any{
			"runID": content.RunID,
		})
		writeJSON(w, http.StatusOK, rejectResponse(reason))
		return
	}
	if content.User != "" && content.User != TunnelProxyName(channel.ID) {
		s.recordReject(ctx, "Login", channelID, channel, "user_mismatch", "登录用户与隧道不匹配", clientIP, map[string]any{
			"runID":         content.RunID,
			"requestedUser": content.User,
		})
		writeJSON(w, http.StatusOK, rejectResponse("登录用户与隧道不匹配"))
		return
	}

	record := AuditRecord{
		EventType: EventLoginOK,
		Summary:   "隧道登录成功：" + channel.Username + " / " + channel.Name,
		Severity:  audit.SeverityInfo,
		TunnelID:  channel.ID,
		AccountID: &channel.AccountID,
		ActorName: channel.Username,
		IP:        clientIP,
		Meta:      channelMeta(channel, s.cfg, "Login", content.RunID, TunnelProxyName(channel.ID), clientIP),
		Touch:     true,
	}
	if err := s.store.Record(ctx, record); err != nil {
		// Fail closed: no audited last_seen update means no login.
		s.rejectAfterStoreError(w, "Login", channel, err)
		return
	}
	s.workConnCache.Put(channel)
	writeJSON(w, http.StatusOK, allowResponse())
}

func (s *Server) handleNewProxy(ctx context.Context, w http.ResponseWriter, r *http.Request, raw json.RawMessage) {
	var content newProxyContent
	if err := json.Unmarshal(raw, &content); err != nil {
		s.recordReject(ctx, "NewProxy", "", nil, "invalid_request", "请求格式无效", ipFromAddress(r.RemoteAddr), nil)
		writeJSON(w, http.StatusOK, rejectResponse("请求格式无效"))
		return
	}

	channelID, token := credentialsFromMetas(content.User.Metas)
	fallbackID, fallbackToken := credentialsFromMetas(content.Metas)
	if channelID == "" {
		channelID = fallbackID
	}
	if token == "" {
		token = fallbackToken
	}
	clientIP := ipFromAddress(r.RemoteAddr)
	if channelID == "" || token == "" {
		s.recordReject(ctx, "NewProxy", channelID, nil, "missing_credentials", "缺少隧道凭据", clientIP, map[string]any{
			"runID":              content.User.RunID,
			"requestedProxyName": content.ProxyName,
		})
		writeJSON(w, http.StatusOK, rejectResponse("缺少隧道凭据"))
		return
	}

	channel, code, reason := s.authorize(ctx, channelID, token)
	if code != "" {
		s.recordReject(ctx, "NewProxy", channelID, channel, code, reason, clientIP, map[string]any{
			"runID":              content.User.RunID,
			"requestedProxyName": content.ProxyName,
			"requestedSubdomain": content.SubDomain,
		})
		writeJSON(w, http.StatusOK, rejectResponse(reason))
		return
	}
	if code, reason := validateNewProxy(content, channel, s.cfg); code != "" {
		s.recordReject(ctx, "NewProxy", channelID, channel, code, reason, clientIP, map[string]any{
			"runID":               content.User.RunID,
			"requestedProxyName":  content.ProxyName,
			"requestedSubdomain":  content.SubDomain,
			"requestedType":       content.ProxyType,
			"requestedRemotePort": content.RemotePort,
		})
		writeJSON(w, http.StatusOK, rejectResponse(reason))
		return
	}

	canonical, err := canonicalProxyContent(raw, channel, s.cfg)
	if err != nil {
		s.logger.Error("build canonical NewProxy content failed", "channel_id", channel.ID, "error", err)
		s.recordReject(ctx, "NewProxy", channelID, channel, "internal_error", "服务暂时不可用，请稍后重试", clientIP, nil)
		writeJSON(w, http.StatusOK, rejectResponse("服务暂时不可用，请稍后重试"))
		return
	}

	record := AuditRecord{
		EventType: EventProxyOpen,
		Summary:   "隧道代理已建立：" + channel.Username + " / " + TunnelProxyName(channel.ID),
		Severity:  audit.SeverityInfo,
		TunnelID:  channel.ID,
		AccountID: &channel.AccountID,
		ActorName: channel.Username,
		IP:        clientIP,
		Meta:      channelMeta(channel, s.cfg, "NewProxy", content.User.RunID, TunnelProxyName(channel.ID), clientIP),
		Touch:     true,
	}
	if err := s.store.Record(ctx, record); err != nil {
		s.rejectAfterStoreError(w, "NewProxy", channel, err)
		return
	}
	s.workConnCache.Put(channel)
	writeJSON(w, http.StatusOK, changeResponse(canonical))
}

// authorize reads the tunnel row and applies the identity lifecycle checks in
// the same order the Node plugin did (existence, status, expiry, token). It may
// return a non-nil tunnel together with a rejection code so the caller can
// audit account-owned facts.
func (s *Server) authorize(ctx context.Context, channelID, token string) (*Tunnel, string, string) {
	if !validTunnelID(channelID) {
		return nil, "unknown_channel", "隧道不存在"
	}
	snapshot, err := s.store.Lookup(ctx, channelID)
	if err != nil {
		s.logger.Error("tunnel lookup failed", "channel_id", channelID, "error", err)
		return nil, "lookup_failed", "服务暂时不可用，请稍后重试"
	}
	if snapshot == nil {
		return nil, "unknown_channel", "隧道不存在"
	}
	if code, reason := checkTunnelLifecycle(snapshot, time.Now()); code != "" {
		return snapshot, code, reason
	}
	if !TokenMatches(token, snapshot.TokenHash) {
		return snapshot, "invalid_token", "隧道令牌无效"
	}
	return snapshot, "", ""
}

// checkTunnelLifecycle applies the identity lifecycle checks shared by Login,
// NewProxy and NewWorkConn. The caller verifies the token separately.
func checkTunnelLifecycle(snapshot *Tunnel, now time.Time) (code, reason string) {
	if snapshot.AccountStatus != "active" {
		return "account_disabled", "账号已停用"
	}
	// An explicit `expired` row and an `active` row whose deadline passed are
	// the same fact to the user; revoked is a different fact. A nil deadline
	// means the endpoint never expires (the product default).
	if snapshot.Status == "expired" ||
		(snapshot.Status == "active" && snapshot.ExpiresAt != nil && !snapshot.ExpiresAt.After(now)) {
		return "channel_expired", "隧道已过期"
	}
	if snapshot.Status != "active" {
		return "channel_inactive", "隧道已停用"
	}
	return "", ""
}

// authorizeCached is the NewWorkConn hot path: a Login/NewProxy snapshot can
// authorise work connections for a bounded TTL without a DB round trip. A
// cache miss falls back to a read-only Store.Lookup (no last_seen write).
func (s *Server) authorizeCached(ctx context.Context, channelID, token string) (*Tunnel, string, string) {
	if snapshot := s.workConnCache.Get(channelID); snapshot != nil {
		if code, _ := checkTunnelLifecycle(snapshot, time.Now()); code == "" &&
			TokenMatches(token, snapshot.TokenHash) {
			return snapshot, "", ""
		}
		s.workConnCache.Delete(channelID)
	}
	channel, code, reason := s.authorize(ctx, channelID, token)
	if code == "" {
		s.workConnCache.Put(channel)
	}
	return channel, code, reason
}

func (s *Server) recordReject(
	ctx context.Context,
	op, channelID string,
	channel *Tunnel,
	code, reason, ip string,
	extra map[string]any,
) {
	eventType := EventPluginReject
	switch op {
	case "Login":
		eventType = EventLoginFail
	case "NewProxy":
		eventType = EventProxyReject
	case "NewWorkConn":
		eventType = EventWorkConnReject
	case "Ping":
		eventType = EventPingReject
	}

	meta := map[string]any{
		"op":          op,
		"reason":      code,
		"reasonLabel": reason,
	}
	if channelID != "" {
		meta["channelId"] = channelID
	}
	if channel != nil {
		meta["proxyName"] = TunnelProxyName(channel.ID)
		meta["subdomain"] = channel.Subdomain
		meta["targetHost"] = channel.TargetHost
		meta["targetPort"] = channel.TargetPort
	}
	for key, value := range extra {
		if value == nil {
			continue
		}
		if text, ok := value.(string); ok && text == "" {
			continue
		}
		meta[key] = value
	}

	record := AuditRecord{
		EventType: eventType,
		Summary:   rejectSummary(op, reason),
		Severity:  audit.SeverityWarning,
		TunnelID:  channelID,
		ActorName: "tunnel-plugin",
		IP:        ip,
		Meta:      meta,
	}
	if channel != nil {
		record.AccountID = &channel.AccountID
		record.ActorName = channel.Username
		if record.TunnelID == "" {
			record.TunnelID = channel.ID
		}
	}
	if err := s.store.Record(ctx, record); err != nil {
		s.logger.Error("tunnel rejection audit failed",
			"op", op,
			"channel_id", record.TunnelID,
			"reason", code,
			"error", err,
		)
	}
}

// rejectAfterStoreError keeps the fail-closed contract without leaking SQL or
// audit details to frpc. last_seen_at (when requested) was rolled back.
func (s *Server) rejectAfterStoreError(w http.ResponseWriter, op string, channel *Tunnel, err error) {
	if errors.Is(err, ErrTunnelInactive) {
		s.logger.Warn("tunnel became inactive during write", "op", op, "channel_id", channel.ID)
		writeJSON(w, http.StatusOK, rejectResponse("隧道已失效"))
		return
	}
	s.logger.Error("tunnel audit write failed", "op", op, "channel_id", channel.ID, "error", err)
	writeJSON(w, http.StatusOK, rejectResponse("服务暂时不可用，请稍后重试"))
}

func rejectSummary(op, reason string) string {
	switch op {
	case "Login":
		return "隧道登录被拒绝：" + reason
	case "NewProxy":
		return "隧道代理被拒绝：" + reason
	default:
		return "隧道插件请求被拒绝：" + reason
	}
}

func channelMeta(channel *Tunnel, cfg Config, op, runID, proxyName, clientIP string) map[string]any {
	meta := map[string]any{
		"op":         op,
		"channelId":  channel.ID,
		"proxyName":  proxyName,
		"subdomain":  channel.Subdomain,
		"fqdn":       cfg.FQDN(channel.Subdomain),
		"targetHost": channel.TargetHost,
		"targetPort": channel.TargetPort,
	}
	if runID != "" {
		meta["runID"] = runID
	}
	if clientIP != "" {
		meta["clientAddress"] = clientIP
	}
	return meta
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
