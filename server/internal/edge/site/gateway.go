package site

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Gateway error types recorded for the audit/observer hook. Names match the
// Node `site_route_events.type` values so log/audit dashboards stay readable.
const (
	EventInvalidHost     = "gateway.404"
	EventUnregistered    = "gateway.404"
	EventInvalidTarget   = "gateway.502"
	EventUpstreamError   = "gateway.502"
	EventUpstreamTimeout = "gateway.504"
)

const (
	defaultUpstreamTimeout = 30 * time.Second
	maxHostEchoLength      = 200
)

// ErrorEvent is one gateway failure (best-effort observational data; it must
// never block the response).
type ErrorEvent struct {
	Host   string
	Type   string
	Reason string
	Method string
	Path   string
	IP     string
	At     time.Time
}

// GatewayConfig wires the reverse proxy.
type GatewayConfig struct {
	// Resolver resolves the Host to a route (usually a *Cache).
	Resolver Resolver
	// UpstreamTimeout bounds the whole upstream exchange (headers + body),
	// mirroring the Node fetch AbortSignal/stream timeouts.
	UpstreamTimeout time.Duration
	// Transport is optional; the gateway installs a tuned default transport.
	Transport http.RoundTripper
	Logger    *slog.Logger
	// OnError observes gateway 404/502/504 events (must not block).
	OnError func(ErrorEvent)
	// NewRequestID is injectable for tests; the default generates UUIDv4.
	NewRequestID func() string
	// Now is injectable for tests.
	Now func() time.Time
}

// Gateway is the site data plane HTTP handler. It implements
// `GET /healthz` plus Host-routed reverse proxying.
type Gateway struct {
	resolver     Resolver
	timeout      time.Duration
	transport    http.RoundTripper
	logger       *slog.Logger
	onError      func(ErrorEvent)
	newRequestID func() string
	now          func() time.Time
}

// NewGateway builds the gateway handler.
func NewGateway(cfg GatewayConfig) (*Gateway, error) {
	if cfg.Resolver == nil {
		return nil, errors.New("site gateway: resolver is required")
	}
	timeout := cfg.UpstreamTimeout
	if timeout <= 0 {
		timeout = defaultUpstreamTimeout
	}
	transport := cfg.Transport
	if transport == nil {
		transport = defaultTransport(timeout)
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	newRequestID := cfg.NewRequestID
	if newRequestID == nil {
		newRequestID = NewRequestID
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Gateway{
		resolver:     cfg.Resolver,
		timeout:      timeout,
		transport:    transport,
		logger:       logger,
		onError:      cfg.OnError,
		newRequestID: newRequestID,
		now:          now,
	}, nil
}

// defaultTransport mirrors the Node proxy's connection behaviour: pooled
// keep-alive connections, bounded idle time, and a dial timeout that does not
// exceed the upstream budget.
func defaultTransport(timeout time.Duration) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Tenant targets are explicit upstreams; ambient proxy environment
	// variables must not silently reroute them.
	transport.Proxy = nil
	transport.MaxIdleConns = 256
	transport.MaxIdleConnsPerHost = 32
	transport.IdleConnTimeout = 90 * time.Second
	transport.DialContext = (&net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}).DialContext
	transport.ForceAttemptHTTP2 = true
	return transport
}

// NewRequestID returns a random RFC 4122 v4 UUID (the Node gateway used
// crypto.randomUUID()).
func NewRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// crypto/rand failure is unrecoverable for request identity; fall back
		// to the clock so the header is still present.
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	var out [36]byte
	hex.Encode(out[0:8], buf[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], buf[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], buf[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], buf[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], buf[10:16])
	return string(out[:])
}

// ServeHTTP implements http.Handler.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}

	startedAt := g.now()
	requestID := g.newRequestID()
	remoteIP := remoteIPOf(r)
	hostHeader := r.Host
	if hostHeader == "" {
		hostHeader = r.URL.Host
	}
	recorder := &statusWriter{ResponseWriter: w}
	recorder.Header().Set("X-Request-ID", requestID)

	logRequest := func(route *Route, status int, extra map[string]any) {
		attrs := []any{
			"request_id", requestID,
			"host", hostHeader,
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"duration_ms", g.now().Sub(startedAt).Milliseconds(),
			"ip", remoteIP,
		}
		if route != nil {
			attrs = append(attrs, "route_version", route.Version, "target_kind", route.Kind)
		}
		for key, value := range extra {
			attrs = append(attrs, key, value)
		}
		g.logger.Info("site request", attrs...)
	}

	finish := func(status int, route *Route) {
		logRequest(route, status, nil)
	}

	parts, ok := ParseHost(hostHeader)
	if !ok {
		g.recordError(ErrorEvent{
			Host:   truncateRunes(hostHeader, maxHostEchoLength),
			Type:   EventInvalidHost,
			Reason: "invalid_host",
			Method: r.Method,
			Path:   r.URL.Path,
			IP:     remoteIP,
			At:     startedAt,
		})
		g.writeError(recorder, requestID, http.StatusNotFound, "站点不存在", "该地址未绑定任何站点，或已被释放。", truncateRunes(hostHeader, maxHostEchoLength))
		finish(http.StatusNotFound, nil)
		return
	}

	route, err := g.resolver.Resolve(r.Context(), parts.FQDN)
	if err != nil {
		g.logger.Error("site route resolution failed", "host", parts.FQDN, "error", err)
		g.writeError(recorder, requestID, http.StatusInternalServerError, "服务异常", "请求处理失败，请稍后重试。", parts.FQDN)
		finish(http.StatusInternalServerError, nil)
		return
	}
	if route == nil {
		g.recordError(ErrorEvent{
			Host:   parts.FQDN,
			Type:   EventUnregistered,
			Reason: "unregistered",
			Method: r.Method,
			Path:   r.URL.Path,
			IP:     remoteIP,
			At:     startedAt,
		})
		g.writeError(recorder, requestID, http.StatusNotFound, "站点未开通", "该站点尚未注册或已停止服务。", parts.FQDN)
		finish(http.StatusNotFound, nil)
		return
	}

	target, targetErr := parseTarget(route.Target)
	if targetErr != nil {
		g.recordError(ErrorEvent{
			Host:   parts.FQDN,
			Type:   EventInvalidTarget,
			Reason: "invalid_target",
			Method: r.Method,
			Path:   r.URL.Path,
			IP:     remoteIP,
			At:     startedAt,
		})
		g.logger.Error("site target is invalid", "host", parts.FQDN, "target", route.Target, "error", targetErr)
		g.writeError(recorder, requestID, http.StatusBadGateway, "上游配置异常", "站点目标地址配置无效。", parts.FQDN)
		finish(http.StatusBadGateway, route)
		return
	}

	// The original Host header is what X-Forwarded-Host must carry; the
	// outbound Host is the site FQDN for channel routes (frps vhost selects
	// the proxy by Host) and the target authority for upstream routes.
	forwardedFor := strings.TrimSpace(strings.Join(r.Header.Values("X-Forwarded-For"), ", "))
	if remoteIP != "" {
		if forwardedFor != "" {
			forwardedFor += ", " + remoteIP
		} else {
			forwardedFor = remoteIP
		}
	}
	if forwardedFor == "" {
		forwardedFor = "unknown"
	}
	forwardedProto := r.Header.Get("X-Forwarded-Proto")
	if forwardedProto == "" {
		forwardedProto = "http"
	}
	outboundHost := target.Host
	if route.Kind == KindChannel {
		outboundHost = parts.FQDN
	}
	outboundURL := buildTargetURL(target, r.URL)

	proxy := &httputil.ReverseProxy{
		Transport:     g.transport,
		FlushInterval: -1, // stream immediately (SSE, large downloads)
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = outboundURL
			pr.Out.Host = outboundHost
			// Node strips the client's Accept-Encoding in both branches. For
			// upstream the Go transport then negotiates and transparently
			// decompresses (like undici); for channel we pin identity so the
			// user's app sees exactly what the Node proxy forwarded.
			pr.Out.Header.Del("Accept-Encoding")
			if route.Kind == KindChannel {
				pr.Out.Header.Set("Accept-Encoding", "identity")
			}
			pr.Out.Header.Set("X-Forwarded-For", forwardedFor)
			pr.Out.Header.Set("X-Forwarded-Host", hostHeader)
			pr.Out.Header.Set("X-Forwarded-Proto", forwardedProto)
			pr.Out.Header.Set("X-Request-ID", requestID)
		},
		ModifyResponse: func(res *http.Response) error {
			res.Header.Set("X-Request-ID", requestID)
			res.Header.Set("X-Site-Route-Version", strconv.FormatInt(route.Version, 10))
			if route.Kind == KindUpstream {
				// Matches the Node fetch branch: undici decomposes the body, so
				// the encoding/length of the upstream wire response must not be
				// passed to the client.
				res.Header.Del("Content-Encoding")
				res.Header.Del("Content-Length")
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
			// Client went away: there is nobody to answer.
			if errors.Is(proxyErr, context.Canceled) && req.Context().Err() != nil {
				g.logger.Debug("site client disconnected", "host", parts.FQDN, "error", proxyErr)
				return
			}
			status := http.StatusBadGateway
			if isTimeout(proxyErr) {
				status = http.StatusGatewayTimeout
			}
			eventType := EventUpstreamError
			reason := "upstream_error"
			title, message := "上游不可达", "站点服务暂时不可达。"
			if status == http.StatusGatewayTimeout {
				eventType = EventUpstreamTimeout
				reason = "timeout"
				title, message = "上游超时", "站点服务响应超时，请稍后重试。"
			}
			g.recordError(ErrorEvent{
				Host:   parts.FQDN,
				Type:   eventType,
				Reason: reason,
				Method: r.Method,
				Path:   r.URL.Path,
				IP:     remoteIP,
				At:     startedAt,
			})
			g.logger.Error("site upstream failed",
				"host", parts.FQDN, "target", route.Target, "status", status, "error", proxyErr)
			g.writeError(rw, requestID, status, title, message, parts.FQDN)
		},
	}

	ctx, cancel := context.WithTimeout(r.Context(), g.timeout)
	defer cancel()
	proxy.ServeHTTP(recorder, r.WithContext(ctx))
	finish(recorder.statusCode(), route)
}

func (g *Gateway) recordError(event ErrorEvent) {
	if g.onError == nil {
		return
	}
	g.onError(event)
}

func (g *Gateway) writeError(w http.ResponseWriter, requestID string, status int, title, message, host string) {
	body := RenderErrorPage(ErrorPage{Status: status, Title: title, Message: message, Host: host})
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Request-ID", requestID)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// parseTarget validates a route target (http/https, absolute host).
func parseTarget(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("empty target")
	}
	target, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if target.Scheme != "http" && target.Scheme != "https" {
		return nil, fmt.Errorf("unsupported scheme %q", target.Scheme)
	}
	if target.Host == "" {
		return nil, errors.New("target host is empty")
	}
	if target.User != nil {
		return nil, errors.New("target must not contain userinfo")
	}
	// Defense in depth: registration already rejects cloud metadata endpoints,
	// but the gateway re-checks so a bad row can never become an SSRF pivot.
	switch strings.ToLower(target.Hostname()) {
	case "169.254.169.254", "metadata.google.internal":
		return nil, errors.New("target must not point at a cloud metadata endpoint")
	}
	return target, nil
}

// buildTargetURL joins the target base path with the incoming request path and
// query, exactly like the Node buildTargetUrl: trailing slashes of the base are
// trimmed, the incoming path is appended, and the target's own query/fragment
// are discarded in favour of the client's.
func buildTargetURL(base *url.URL, incoming *url.URL) *url.URL {
	out := *base
	baseEscaped := strings.TrimRight(base.EscapedPath(), "/")
	incomingEscaped := incoming.EscapedPath()
	if !strings.HasPrefix(incomingEscaped, "/") {
		incomingEscaped = "/" + incomingEscaped
	}
	rawPath := baseEscaped + incomingEscaped
	decodedPath, err := url.PathUnescape(rawPath)
	if err != nil {
		rawPath = ""
		decodedPath = strings.TrimRight(base.Path, "/") + incoming.Path
	}
	out.Path = decodedPath
	out.RawPath = ""
	if rawPath != "" && rawPath != decodedPath {
		out.RawPath = rawPath
	}
	out.RawQuery = incoming.RawQuery
	out.Fragment = ""
	return &out
}

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

// remoteIPOf extracts the client IP from the socket address, ignoring any
// client-supplied forwarding header (the gateway appends, never trusts).
func remoteIPOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return strings.Trim(r.RemoteAddr, "[]")
	}
	return host
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}

// statusWriter records the status code for logging while preserving optional
// ResponseWriter interfaces used by the reverse proxy (Flush/Hijack via
// Unwrap and the explicit methods below).
type statusWriter struct {
	http.ResponseWriter
	status  int
	written bool
}

func (w *statusWriter) WriteHeader(code int) {
	// Informational responses (1xx) may be followed by the final status; only
	// 101 is terminal.
	if code >= 200 || code == http.StatusSwitchingProtocols {
		if !w.written {
			w.status = code
			w.written = true
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(data []byte) (int, error) {
	if !w.written {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusWriter) statusCode() int {
	if !w.written {
		return http.StatusOK
	}
	return w.status
}

// Unwrap lets http.ResponseController reach Flush/Hijack on the underlying
// writer (WebSocket upgrades).
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Flush implements http.Flusher.
func (w *statusWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
