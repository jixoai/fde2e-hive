// Model manager WebSocket: revision-change notification only (change
// hive-model-manager). The device connects with its Hive credential (bearer
// token with models:read, or the browser owner cookie) plus
// X-Model-Device-Secret, receives the current revision immediately, then one
// {"type":"revision","revision":N} message whenever the account's model
// revision changes. Configuration is never pushed over this socket; the device
// pulls the snapshot via GET /api/models/devices/{deviceId}/sync.
//
// Mounted directly on chi (not a huma operation) because WebSockets cannot be
// described by the OpenAPI contract; it authenticates itself and is therefore
// skipped by the session middleware.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	modelsWSReadLimit        = 1 << 16
	modelsWSWriteTimeout     = 10 * time.Second
	modelsWSHeartbeatTimeout = 45 * time.Second
	modelsWSAuthTimeout      = 10 * time.Second
)

// modelsWSRecheckInterval bounds how long an accepted WS socket can outlive its
// credential (session logout/expiry, URL-token revocation/expiry, account
// ban). A failed recheck closes the socket. Tests may lower it.
var modelsWSRecheckInterval = 30 * time.Second

type modelsWSClientMessage struct {
	Type string `json:"type"`
}

// modelsWebSocket is mounted directly on the chi router at /api/models/ws.
func (a *api) modelsWebSocket(w http.ResponseWriter, r *http.Request) {
	deviceID, apiErr := modelsValidateDeviceID(r.URL.Query().Get("deviceId"))
	if apiErr != nil {
		apierr.Write(w, apiErr)
		return
	}
	// Authenticate before accepting the upgrade so an unauthenticated caller
	// receives a normal HTTP error instead of an ambiguous socket close.
	snap, apiErr := a.modelsWSAuthenticate(r)
	if apiErr != nil {
		apierr.Write(w, apiErr)
		return
	}
	if apiErr := a.modelsCheckDeviceSecret(r.Context(), snap, deviceID, r.Header.Get(modelsDeviceSecretHdr)); apiErr != nil {
		apierr.Write(w, apiErr)
		return
	}
	if _, err := a.modelsDeviceRow(r.Context(), snap.AccountID, deviceID); errors.Is(err, pgx.ErrNoRows) {
		apierr.Write(w, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册").
			WithAction("请先调用 /api/models/devices/register"))
		return
	} else if err != nil {
		apierr.Write(w, internalError(a.logger, "load models device for ws", err))
		return
	}
	if err := a.modelsUpsertDeviceSeen(r.Context(), snap.AccountID, deviceID); err != nil {
		a.logger.Warn("models ws touch device failed", "error", err)
	}

	// Default origin policy (same-host only when an Origin header is present):
	// browser cookie sessions keep the same-origin CSWSH boundary while machine
	// clients (no Origin header) authenticate explicitly with Bearer + secret.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		return
	}
	conn.SetReadLimit(modelsWSReadLimit)
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// coder/websocket permits only one concurrent writer; the reader loop
	// (pong replies) and the revision notifier both write, so serialize them.
	var writeMu sync.Mutex
	writeMessage := func(payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		writeCtx, writeCancel := context.WithTimeout(ctx, modelsWSWriteTimeout)
		defer writeCancel()
		return conn.Write(writeCtx, websocket.MessageText, payload)
	}

	// Reader loop: drains client pings and detects disconnect.
	go func() {
		defer cancel()
		for {
			readCtx, readCancel := context.WithTimeout(ctx, modelsWSHeartbeatTimeout)
			msgType, payload, readErr := conn.Read(readCtx)
			readCancel()
			if readErr != nil {
				return
			}
			if msgType != websocket.MessageText {
				continue
			}
			var msg modelsWSClientMessage
			if err := json.Unmarshal(payload, &msg); err != nil {
				continue
			}
			if msg.Type == "ping" {
				_ = a.modelsUpsertDeviceSeen(context.Background(), snap.AccountID, deviceID)
				_ = writeMessage([]byte(`{"type":"pong"}`))
			}
		}
	}()

	// Long-lived sockets must not outlive their credential: re-check every
	// modelsWSRecheckInterval (URL-token identities re-validate the token row,
	// cookie sessions the sessions row). A failed check cancels ctx and closes
	// the socket.
	go func() {
		ticker := time.NewTicker(modelsWSRecheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkCtx, cancelCheck := context.WithTimeout(ctx, 5*time.Second)
				_, alive := a.revalidatedStreamIdentity(checkCtx, snap)
				cancelCheck()
				if !alive {
					cancel()
					return
				}
			}
		}
	}()

	notify := modelsHub.subscribe(snap.AccountID)
	defer modelsHub.unsubscribe(snap.AccountID, notify)

	lastRev := int64(-1)
	sendRev := func() bool {
		rev, revErr := a.modelsRevision(ctx, snap.AccountID)
		if revErr != nil {
			a.logger.Warn("models ws read revision failed", "error", revErr)
			return true
		}
		if rev == lastRev {
			return true
		}
		lastRev = rev
		writeErr := writeMessage([]byte(`{"type":"revision","revision":` + strconv.FormatInt(rev, 10) + `}`))
		return writeErr == nil
	}

	if !sendRev() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-notify:
			if !sendRev() {
				return
			}
		}
	}
}

// modelsWSAuthenticate resolves the URL token (X-Hive-Token header or GET
// query token), the browser cookie, or the machine bearer token — in the same
// precedence as sessionMiddleware (URL token wins over cookie; an explicit
// invalid URL token fails closed and never falls through).
func (a *api) modelsWSAuthenticate(r *http.Request) (session.Snapshot, *apierr.Error) {
	var snap session.Snapshot
	var have bool
	viaCookie := false
	if raw, ok := readURLTokenCredential(r); ok {
		resolved, _, _, _, tokenErr := a.resolveURLTokenLogin(r.Context(), raw, requestHost(r, a.cfg.TrustProxy))
		if tokenErr != nil {
			if errors.Is(tokenErr, errInvalidURLToken) {
				return snap, invalidURLTokenError()
			}
			return snap, internalError(a.logger, "resolve models ws url token", tokenErr)
		}
		snap, have = resolved, true
	}
	if !have {
		if cookie, err := r.Cookie(session.CookieName); err == nil && cookie.Value != "" {
			if resolved, lookupErr := a.sessions.Lookup(r.Context(), cookie.Value); lookupErr == nil {
				snap, have, viaCookie = resolved, true, true
			} else if !errors.Is(lookupErr, session.ErrInvalidSession) {
				return snap, internalError(a.logger, "resolve models ws session", lookupErr)
			}
		}
	}
	if !have {
		raw, ok := readTokenCredential(r.Header)
		if !ok {
			return snap, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录").
				WithAction("WS 需携带 Bearer 令牌、URL 令牌或登录 Cookie")
		}
		resolved, _, tokenErr := a.resolveToken(r.Context(), raw)
		if tokenErr != nil {
			if errors.Is(tokenErr, errInvalidToken) {
				return snap, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录")
			}
			return snap, internalError(a.logger, "resolve models ws token", tokenErr)
		}
		snap, have = resolved, true
	}
	if !have {
		return snap, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录")
	}
	if snap.Account.Banned() {
		return snap, apierr.New(http.StatusUnauthorized, apierr.CodeAccountBanned, "账号已被禁用，请联系管理员")
	}
	// WS is mounted outside the session middleware: enforce the same host
	// audience boundary here. Browser identities (cookie sessions AND
	// URL-token identities, which carry the request Host audience) must be
	// accounts-audience; machine credentials are not host-bound.
	if (viaCookie || snap.TokenSession()) && snap.Audience != session.AudienceAccounts {
		a.auditFailedGate(r.Context(), snap, "admin.access.denied", "wrong_session_audience", map[string]any{"path": r.URL.Path, "method": r.Method})
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该接口只接受 accounts 用户端会话").
			WithHint("当前会话属于 hive 管理端").
			WithAction("请使用 account.fde2e.com 登录")
	}
	if snap.Scoped() && !snap.HasScope(modelsScopeRead) {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此令牌没有该操作的权限").
			WithHint("令牌作用域为 " + strings.Join(snap.TokenScopes, ", ")).
			WithAction("请新建包含 " + modelsScopeRead + " 的令牌")
	}
	if apiErr := a.requireModuleCapability(r.Context(), snap, capModelsRead); apiErr != nil {
		return snap, apiErr
	}
	if apiErr := a.enforceAppGate(r.Context(), snap, "models"); apiErr != nil {
		return snap, apiErr
	}
	// WS is mounted outside mustChangeGate: apply the same exemption predicate
	// (URL-token identities and attachment-issued Bearer tokens pass; browser
	// sessions, self-service PATs and CLI tokens stay gated).
	if snap.Account.MustChangePassword && !mustChangeExempt(snap) {
		return snap, apierr.New(http.StatusForbidden, apierr.CodePasswordChangeRequired, "首次登录须先修改初始密码，之后才能使用其它功能").
			WithAction("请先修改初始密码")
	}
	return snap, nil
}
