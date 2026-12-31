// 用户子域 HTTP 网关：Hive 按 Host 后缀（HOST_GATEWAY_SUFFIX，默认
// .user.chat.fde2e.com；本地 E2E 用 .user.chat.fde2e.localhost）识别
// {username}.user.chat.fde2e.com 请求并转交给该账号在线的 host 客户端
// （WebSocket host.register 连接）应答；离线 503，无此账号 404，超时 504。
//
// 安全边界：
//   - 匿名公开数据面：不读取/不下发任何 cookie（请求头 cookie/authorization 被
//     剥离，响应 Set-Cookie 被丢弃，故跳过 originGuard 也不会被 CSRF 利用）。
//   - 服务器自身产生的状态/错误响应与 OPTIONS 预检一律带 CORS 头（chat 允许
//     来源回显 Origin，否则 *）。
//   - 请求体 ≤1MiB，响应体 ≤4MiB，10s 超时。
package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	hostGatewayDefaultSuffix   = ".user.chat.fde2e.com"
	hostGatewayTimeout         = 10 * time.Second
	hostGatewayMaxRequestBytes = 1 << 20
)

func hostGatewaySuffix(configured string) string {
	suffix := strings.ToLower(strings.TrimSpace(configured))
	if suffix == "" {
		return hostGatewayDefaultSuffix
	}
	if !strings.HasPrefix(suffix, ".") {
		suffix = "." + suffix
	}
	return suffix
}

// hostGatewaySubdomain returns the username when Host matches
// "<username><suffix>" (the port is stripped).
func hostGatewaySubdomain(host, suffix string) (string, bool) {
	suffix = hostGatewaySuffix(suffix)
	host = strings.ToLower(strings.TrimSpace(host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !strings.HasSuffix(host, suffix) {
		return "", false
	}
	label := strings.TrimSuffix(host, suffix)
	// 子域 must be a single account username label (lowercase alnum, 3..30).
	if label == "" || strings.Contains(label, ".") || len(label) < 3 || len(label) > 30 {
		return "", false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return "", false
		}
	}
	return label, true
}

// hostGatewayCORS writes CORS headers for gateway-generated responses and
// preflights: echo the Origin when it is a chat-allowed origin, else "*".
func (a *api) hostGatewayCORS(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		w.Header().Add("Vary", "Origin")
		if allowed, ok := a.chatCORSOrigin(origin); ok {
			w.Header().Set("Access-Control-Allow-Origin", allowed)
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
	} else {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
}

func writeHostGatewayError(w http.ResponseWriter, _ *http.Request, status int, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `{"error":"`+code+`"}`+"\n")
}

// hostGatewayMiddleware intercepts requests whose Host matches the configured
// user-subdomain suffix. It runs before originGuard/session middleware: these
// requests are anonymous public data-plane calls that never carry cookies.
func (a *api) hostGatewayMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, ok := hostGatewaySubdomain(r.Host, a.cfg.HostGatewaySuffix)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		a.hostGatewayServe(w, r, username)
	})
}

func (a *api) hostGatewayServe(w http.ResponseWriter, r *http.Request, username string) {
	// Gateway paths never read or issue cookies: the request is an anonymous
	// public data-plane call (forwarded cookie/authorization are stripped and
	// response Set-Cookie is dropped), which is why it can skip originGuard.
	w.Header().Set("Cache-Control", "no-store")
	// CORS headers apply to every gateway response, including forwarded ones
	// unless the client handler itself returns Access-Control-Allow-Origin.
	a.hostGatewayCORS(w, r)
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if a.commHub == nil || a.queries == nil {
		writeHostGatewayError(w, r, http.StatusServiceUnavailable, "HOST_UNAVAILABLE")
		return
	}
	dbCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	account, err := a.queries.GetChatAccountByUsername(dbCtx, username)
	cancel()
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeHostGatewayError(w, r, http.StatusNotFound, "ACCOUNT_NOT_FOUND")
			return
		}
		a.logger.Error("host gateway load account failed", "error", err)
		writeHostGatewayError(w, r, http.StatusServiceUnavailable, "HOST_UNAVAILABLE")
		return
	}
	if account.Status != "active" {
		writeHostGatewayError(w, r, http.StatusNotFound, "ACCOUNT_NOT_FOUND")
		return
	}
	// Offline fast path BEFORE reading/buffering the request body: no host
	// connection means there is nobody to forward to, so do not spend up to
	// 1MiB of body memory first.
	if !a.commHub.hostOnline(account.ID) {
		writeHostGatewayError(w, r, http.StatusServiceUnavailable, "HOST_OFFLINE")
		return
	}
	// Per-account (2) / process-wide (4) in-flight host request gate: bounds
	// concurrent 1MiB request bodies + host.request frames + pending responses.
	// The same inbound budget also charges the 1MiB request body (and the
	// decoded host response bodies up to 4x4MiB until the gateway writes them).
	if !a.commHub.acquireHostInflight(account.ID) {
		writeHostGatewayError(w, r, http.StatusServiceUnavailable, "HOST_BUSY")
		return
	}
	defer a.commHub.releaseHostInflight(account.ID)
	// Memory budget for the request: 1MiB body + ~2.4MiB base64/JSON encoding
	// scratch is charged as commHostRequestCharge (4MiB) before allocating the
	// body buffer; released after the handler finishes (the enqueued frame is
	// then accounted by the outbound queue budget).
	ok, bodyRelease := a.commHub.chargeInbound(commHostRequestCharge, int64(commInboundWait/time.Millisecond))
	if !ok {
		writeHostGatewayError(w, r, http.StatusServiceUnavailable, "HOST_BUSY")
		return
	}
	// bodyRelease is idempotent (sync.Once): dispatch releases it right after
	// the request frame is enqueued (queue budget owns the frame from then on);
	// the defer covers early error returns (body read/encode failures).
	defer bodyRelease()
	clientGone := r.Context()
	stopWatch := context.AfterFunc(clientGone, func() {
		_ = r.Body.Close()
	})
	defer stopWatch()

	// Request body ≤1MiB.
	body, readErr := io.ReadAll(io.LimitReader(r.Body, hostGatewayMaxRequestBytes+1))
	if readErr != nil {
		writeHostGatewayError(w, r, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	if len(body) > hostGatewayMaxRequestBytes {
		writeHostGatewayError(w, r, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE")
		return
	}

	// Sanitized headers: drop cookie/authorization and hop-by-hop headers;
	// keep content-type/accept/origin and other end-to-end headers.
	forwardHeaders := make(map[string]string, len(r.Header))
	for key, values := range r.Header {
		lower := strings.ToLower(key)
		switch lower {
		case "cookie", "authorization", "proxy-authorization", "connection", "keep-alive",
			"proxy-connection", "transfer-encoding", "upgrade", "te", "trailer", "content-length",
			"host", "accept-encoding":
			continue
		}
		if len(values) > 0 {
			forwardHeaders[lower] = strings.Join(values, ", ")
		}
	}
	// The contract guarantees these three keys are always present on
	// host.request.headers (empty string when the browser did not send one).
	for _, key := range []string{"content-type", "origin", "accept"} {
		if _, ok := forwardHeaders[key]; !ok {
			forwardHeaders[key] = ""
		}
	}
	if forwardHeaders["content-type"] == "" && len(body) > 0 {
		forwardHeaders["content-type"] = "application/json"
	}

	reqID := randomUUIDv4()
	reqJSON, encErr := encodeHostRequest(reqID, hostGatewayWireRequest{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery,
		Headers: forwardHeaders, Body: body,
	})
	// The request bytes are now inside reqJSON; drop the separate body backing
	// array before waiting so the 1MiB body + base64 + JSON peak is not held
	// alongside the queued frame for the whole 10s wait.
	body = nil
	_ = body
	if encErr != nil {
		writeHostGatewayError(w, r, http.StatusInternalServerError, "HOST_UNAVAILABLE")
		return
	}
	timeout := a.hostGatewayTimeout()
	waitCtx, waitCancel := context.WithTimeout(r.Context(), timeout)
	defer waitCancel()
	res, code := a.commHub.dispatchHostRequest(waitCtx, account.ID, reqID, reqJSON, timeout, bodyRelease)
	// reqJSON is enqueued (shared slice references); dropping the local header
	// lets GC release it once every connection writer dequeues the frame.
	reqJSON = nil
	_ = reqJSON
	switch code {
	case "":
	case "OFFLINE":
		writeHostGatewayError(w, r, http.StatusServiceUnavailable, "HOST_OFFLINE")
		return
	case "BUSY":
		writeHostGatewayError(w, r, http.StatusServiceUnavailable, "HOST_BUSY")
		return
	case "TIMEOUT":
		writeHostGatewayError(w, r, http.StatusGatewayTimeout, "HOST_TIMEOUT")
		return
	default:
		writeHostGatewayError(w, r, http.StatusBadGateway, "HOST_UNAVAILABLE")
		return
	}
	if res.release != nil {
		defer res.release()
	}
	if res.bad {
		writeHostGatewayError(w, r, http.StatusBadGateway, "HOST_BAD_RESPONSE")
		return
	}
	// Copy client-returned headers except hop-by-hop and Set-Cookie. A client
	// Access-Control-Allow-Origin replaces the gateway's default instead of
	// duplicating the header.
	for key := range res.headers {
		if strings.EqualFold(key, "Access-Control-Allow-Origin") {
			w.Header().Del("Access-Control-Allow-Origin")
			break
		}
	}
	for key, values := range res.headers {
		lower := strings.ToLower(key)
		switch lower {
		case "set-cookie", "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
			"te", "trailer", "transfer-encoding", "upgrade", "content-length":
			continue
		}
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(res.status)
	_, _ = w.Write(res.body)
}

func (a *api) hostGatewayTimeout() time.Duration {
	if a != nil && a.cfg.HostGatewayTimeout > 0 {
		return a.cfg.HostGatewayTimeout
	}
	return hostGatewayTimeout
}

// hostGatewayWireRequest is the decoded request side of a host.request frame.
type hostGatewayWireRequest struct {
	Method  string
	Path    string
	Query   string
	Headers map[string]string
	Body    []byte
}

// encodeHostRequest builds the host.request wire JSON shared by the gateway
// middleware and tests. It writes the envelope and streams the base64 body
// straight into the output buffer, avoiding an intermediate base64 string and
// struct copy of the full 1MiB payload.
func encodeHostRequest(reqID string, req hostGatewayWireRequest) ([]byte, error) {
	head := struct {
		Type    string            `json:"type"`
		ReqID   string            `json:"reqId"`
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Query   string            `json:"query"`
		Headers map[string]string `json:"headers"`
	}{
		Type: "host.request", ReqID: reqID,
		Method: req.Method, Path: req.Path, Query: req.Query,
		Headers: req.Headers,
	}
	headJSON, err := json.Marshal(head)
	if err != nil {
		return nil, err
	}
	// Strip the trailing '}' to append the bodyBase64 member.
	if len(headJSON) == 0 || headJSON[len(headJSON)-1] != '}' {
		return nil, errors.New("encodeHostRequest: unexpected head encoding")
	}
	bodyLen := base64.StdEncoding.EncodedLen(len(req.Body)) + len(req.Body) + 256
	buf := bytes.NewBuffer(make([]byte, 0, len(headJSON)-1+bodyLen))
	buf.Write(headJSON[:len(headJSON)-1])
	buf.WriteString(`,"bodyBase64":"`)
	if len(req.Body) > 0 {
		enc := base64.NewEncoder(base64.StdEncoding, buf)
		if _, werr := enc.Write(req.Body); werr != nil {
			return nil, werr
		}
		if cerr := enc.Close(); cerr != nil {
			return nil, cerr
		}
	}
	buf.WriteString(`"}`)
	return buf.Bytes(), nil
}
