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
	EventPathRejected    = "gateway.400"
	EventBlockedTarget   = "gateway.403"
	EventUpstreamError   = "gateway.502"
	EventUpstreamTimeout = "gateway.504"
)

const (
	// defaultUpstreamTimeout bounds connection setup and the wait for upstream
	// response headers only. Response bodies (SSE, WebSocket, large downloads)
	// are intentionally not bounded by it.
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
	// UpstreamTimeout bounds connection setup and the wait for upstream
	// response headers. It is deliberately NOT a whole-exchange deadline:
	// SSE and WebSocket connections must outlive it.
	UpstreamTimeout time.Duration
	// AllowPrivateUpstreams disables the SSRF guard for user-supplied
	// upstream targets (SITE_ALLOW_PRIVATE_UPSTREAMS). Local testing and
	// special deployments only; production must keep this false.
	AllowPrivateUpstreams bool
	// DNSResolver is the resolver used by the SSRF guard. Defaults to
	// net.DefaultResolver; tests inject a fake.
	DNSResolver IPResolver
	// Transport optionally overrides the transport used for trusted channel
	// routes. User upstream routes always use the SSRF-guarded transport.
	Transport http.RoundTripper
	Logger    *slog.Logger
	// OnError observes gateway failure events (must not block).
	OnError func(ErrorEvent)
	// NewRequestID is injectable for tests; the default generates UUIDv4.
	NewRequestID func() string
	// Now is injectable for tests.
	Now func() time.Time
}

// Gateway is the site data plane HTTP handler. It implements
// `GET /healthz` plus Host-routed reverse proxying.
type Gateway struct {
	resolver              Resolver
	trustedTransport      http.RoundTripper
	guardedTransport      http.RoundTripper
	allowPrivateUpstreams bool
	logger                *slog.Logger
	onError               func(ErrorEvent)
	newRequestID          func() string
	now                   func() time.Time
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
	// Channel routes point at operator-controlled infrastructure (the frps
	// vhost), so they keep the unguarded transport. User upstream targets get
	// a dialer that resolves and rejects internal addresses on every dial.
	trustedTransport := cfg.Transport
	if trustedTransport == nil {
		trustedTransport = newTrustedTransport(timeout)
	}
	guardedTransport := newGuardedTransport(timeout, cfg.AllowPrivateUpstreams, cfg.DNSResolver)
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if cfg.AllowPrivateUpstreams {
		logger.Warn("SITE_ALLOW_PRIVATE_UPSTREAMS is enabled: user-supplied upstreams may reach private, loopback and metadata addresses; keep this disabled in production")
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
		resolver:              cfg.Resolver,
		trustedTransport:      trustedTransport,
		guardedTransport:      guardedTransport,
		allowPrivateUpstreams: cfg.AllowPrivateUpstreams,
		logger:                logger,
		onError:               cfg.OnError,
		newRequestID:          newRequestID,
		now:                   now,
	}, nil
}

// baseTransport mirrors the Node proxy's connection behaviour: pooled
// keep-alive connections, bounded idle time, and no ambient proxy environment
// variables (tenant targets are explicit upstreams).
func baseTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxIdleConns = 256
	transport.MaxIdleConnsPerHost = 32
	transport.IdleConnTimeout = 90 * time.Second
	transport.ForceAttemptHTTP2 = true
	return transport
}

// newTrustedTransport is used for channel routes: plain dialer, response
// header timeout only.
func newTrustedTransport(timeout time.Duration) *http.Transport {
	transport := baseTransport()
	transport.DialContext = defaultDialer(timeout).DialContext
	transport.ResponseHeaderTimeout = timeout
	return transport
}

// newGuardedTransport is used for user-supplied upstream routes: every dial is
// resolved and screened by the SSRF guard, and only the response header wait is
// bounded.
func newGuardedTransport(timeout time.Duration, allowPrivate bool, resolver IPResolver) *http.Transport {
	transport := baseTransport()
	transport.DialContext = guardedDialContext(allowPrivate, timeout, resolver)
	transport.ResponseHeaderTimeout = timeout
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
			attrs = append(attrs, "route_version", route.Version, "route_mode", route.Mode)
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

	// User-supplied proxy targets are untrusted: screen literal addresses and
	// private host names before contacting anything. Tunnel routes point at
	// operator-configured infrastructure and are exempt; the dial-time guard
	// remains the authoritative check either way.
	trustedTarget := route.TrustedUpstream || g.allowPrivateUpstreams
	target, targetErr := validateTarget(route.Target, trustedTarget)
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

	outboundURL, pathErr := buildTargetURL(target, r.URL, route.PathMode)
	if pathErr != nil {
		rejectedPath := truncateRunes(r.URL.Path, maxHostEchoLength)
		g.recordError(ErrorEvent{
			Host:   parts.FQDN,
			Type:   EventPathRejected,
			Reason: "path_traversal",
			Method: r.Method,
			Path:   rejectedPath,
			IP:     remoteIP,
			At:     startedAt,
		})
		// The rejected path is attacker-controlled and may contain encoded
		// internals; the branded page deliberately says nothing about it.
		g.logger.Warn("site request path rejected",
			"host", parts.FQDN, "method", r.Method,
			"raw_path", truncateRunes(r.URL.EscapedPath(), maxHostEchoLength))
		g.writeError(recorder, requestID, http.StatusBadRequest, "请求无效", "请求路径包含不允许的片段，已被安全策略拒绝。", parts.FQDN)
		finish(http.StatusBadRequest, route)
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
	if route.Mode == ModeTunnel {
		outboundHost = parts.FQDN
	}
	// Trusted tunnel routes dial operator infrastructure; everything else goes
	// through the SSRF-guarded transport.
	transport := g.guardedTransport
	if route.TrustedUpstream {
		transport = g.trustedTransport
	}

	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1, // stream immediately (SSE, large downloads)
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = outboundURL
			pr.Out.Host = outboundHost
			// Node strips the client's Accept-Encoding in both branches. For
			// upstream the Go transport then negotiates and transparently
			// decompresses (like undici); for channel we pin identity so the
			// user's app sees exactly what the Node proxy forwarded.
			pr.Out.Header.Del("Accept-Encoding")
			if route.Mode == ModeTunnel {
				pr.Out.Header.Set("Accept-Encoding", "identity")
			}
			pr.Out.Header.Set("X-Forwarded-For", forwardedFor)
			pr.Out.Header.Set("X-Forwarded-Host", hostHeader)
			pr.Out.Header.Set("X-Forwarded-Proto", forwardedProto)
			pr.Out.Header.Set("X-Request-ID", requestID)
			// Custom headers are decrypted by the resolver; the deny list is
			// enforced again here so a corrupted row cannot override Host,
			// client credentials or forwarding metadata.
			for name, value := range route.Headers {
				if IsForbiddenRequestHeader(name) {
					continue
				}
				if strings.ContainsAny(value, "\r\n\x00") {
					continue
				}
				pr.Out.Header.Set(name, value)
			}
		},
		ModifyResponse: func(res *http.Response) error {
			res.Header.Set("X-Request-ID", requestID)
			res.Header.Set("X-Site-Route-Version", strconv.FormatInt(route.Version, 10))
			if route.Mode == ModeProxy {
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
			// The SSRF guard rejected the resolved target. Never echo the
			// address or the dial error to the client.
			if errors.Is(proxyErr, ErrBlockedTarget) {
				g.recordError(ErrorEvent{
					Host:   parts.FQDN,
					Type:   EventBlockedTarget,
					Reason: "blocked_target",
					Method: r.Method,
					Path:   r.URL.Path,
					IP:     remoteIP,
					At:     startedAt,
				})
				g.logger.Warn("site upstream blocked by SSRF guard",
					"host", parts.FQDN, "target", route.Target, "error", proxyErr)
				g.writeError(rw, requestID, http.StatusForbidden, "访问被拒绝", "站点目标地址不在允许的出口范围内。", parts.FQDN)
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

	// No request-scoped deadline: long-lived SSE/WebSocket streams must be able
	// to outlive the response-header timeout configured on the transport.
	proxy.ServeHTTP(recorder, r)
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

// parseTarget validates a route target's shape (http/https, absolute host).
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
	return target, nil
}

// validateTarget applies the untrusted-target policy on top of parseTarget.
// It rejects literal internal addresses and obviously local host names before
// any connection is attempted. DNS answers are checked again at dial time by
// guardedDialContext, which is the authoritative (rebinding-safe) gate.
//
// trusted is true for operator-controlled tunnel targets and for the explicit
// SITE_ALLOW_PRIVATE_UPSTREAMS escape hatch.
func validateTarget(raw string, trusted bool) (*url.URL, error) {
	if trusted {
		return parseTarget(raw)
	}
	return ValidateUpstreamTarget(raw, 0)
}

// buildTargetURL joins the target base path with the incoming request path and
// query. Two modes are supported:
//
//   - prefix (default): trailing slashes of the base are trimmed and the
//     incoming path is appended (target /api + /users -> /api/users).
//   - strip: when the request path is the base path or lives under it, the
//     base prefix is removed (target /api + /api/users -> /users); requests
//     outside the prefix pass through unchanged.
//
// The target's own query/fragment are discarded in favour of the client's.
//
// Both the configured base path and the request path are screened for dot
// segments (`.`/`..`), backslashes and control characters, including encoded
// (%2e%2e) and double-encoded (%252e%252e) variants. Escaping the base path
// would turn the gateway into a path-traversal pivot into the upstream app.
func buildTargetURL(base *url.URL, incoming *url.URL, pathMode string) (*url.URL, error) {
	if base == nil || incoming == nil {
		return nil, errInvalidPath
	}
	baseEscapedPath := base.EscapedPath()
	baseDecodedPath, err := sanitizePath(baseEscapedPath)
	if err != nil {
		return nil, err
	}
	incomingEscapedPath := incoming.EscapedPath()
	if _, err := sanitizePath(incomingEscapedPath); err != nil {
		return nil, err
	}
	baseEscaped := strings.TrimRight(baseEscapedPath, "/")

	incomingEscaped := incomingEscapedPath
	if incomingEscaped == "" {
		incomingEscaped = "/"
	}
	if !strings.HasPrefix(incomingEscaped, "/") {
		incomingEscaped = "/" + incomingEscaped
	}

	var rawPath, decodedPath string
	switch pathMode {
	case "", PathModePrefix:
		rawPath = baseEscaped + incomingEscaped
		decodedPath, err = url.PathUnescape(rawPath)
		if err != nil {
			return nil, errInvalidPath
		}
		if _, err := sanitizePath(rawPath); err != nil {
			return nil, err
		}
	case PathModeStrip:
		incomingDecoded, decodeErr := sanitizePath(incomingEscaped)
		if decodeErr != nil {
			return nil, decodeErr
		}
		rest, underBase := stripPathPrefix(incomingDecoded, baseDecodedPath)
		if !underBase {
			// Outside the mount: the path is passed through unchanged.
			decodedPath = incomingDecoded
			rawPath = ""
			break
		}
		decodedPath = rest
		// Preserve the client's raw escaping only when stripping the raw base
		// prefix yields exactly the decoded remainder.
		if incomingEscaped == baseEscaped || strings.HasPrefix(incomingEscaped, baseEscaped+"/") {
			candidate := strings.TrimPrefix(incomingEscaped, baseEscaped)
			if candidate == "" {
				candidate = "/"
			}
			if decodedCandidate, unescapeErr := url.PathUnescape(candidate); unescapeErr == nil && decodedCandidate == decodedPath {
				rawPath = candidate
			}
		}
	default:
		return nil, errInvalidPath
	}

	out := *base
	out.Path = decodedPath
	out.RawPath = ""
	if rawPath != "" && rawPath != decodedPath {
		out.RawPath = rawPath
	}
	out.RawQuery = incoming.RawQuery
	out.Fragment = ""
	return &out, nil
}

// stripPathPrefix removes a mount base path from a decoded request path.
// It reports false when the request is outside the mount.
func stripPathPrefix(requestPath, basePath string) (string, bool) {
	base := strings.TrimRight(basePath, "/")
	if base == "" {
		return requestPath, true
	}
	if requestPath == base {
		return "/", true
	}
	if strings.HasPrefix(requestPath, base+"/") {
		return requestPath[len(base):], true
	}
	return "", false
}

var errInvalidPath = errors.New("site gateway: invalid request path")

// sanitizePath decodes an escaped path and rejects traversal material. It
// checks up to three additional decoding rounds so %252e%252e and similar
// nested encodings cannot smuggle a `..` segment past the first decode.
func sanitizePath(escaped string) (string, error) {
	if escaped == "" {
		return "", nil
	}
	decoded, err := url.PathUnescape(escaped)
	if err != nil {
		return "", errInvalidPath
	}
	value := decoded
	for round := 0; round < 4; round++ {
		if err := checkPathSegments(value); err != nil {
			return "", err
		}
		next, unescapeErr := url.PathUnescape(value)
		if unescapeErr != nil || next == value {
			return decoded, nil
		}
		value = next
	}
	// Still changing after four rounds: encoded soup, refuse it.
	return "", errInvalidPath
}

func checkPathSegments(decoded string) error {
	for _, r := range decoded {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return errInvalidPath
		}
	}
	for _, segment := range strings.Split(decoded, "/") {
		if segment == "." || segment == ".." {
			return errInvalidPath
		}
	}
	return nil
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
