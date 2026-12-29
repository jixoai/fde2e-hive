package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
)

// token-api WebSocket (change token-api-service).
//
// The desktop client authenticates in the first JSON frame (`hello`) with the
// authorization code + its own device id/secret, then receives the resolved
// template config and the seats list. Hive pushes seat/config updates and
// forces a close when the code is revoked or the device unbound. The client
// runs its embedded reply9842-rs kernel only while this connection is open.
//
// The route is mounted directly on chi (not as a huma operation) because
// WebSockets cannot be described by the OpenAPI contract; it authenticates
// itself and is therefore skipped by the session middleware.

const (
	tokenAPIWSHelloTimeout     = 10 * time.Second
	tokenAPIWSHeartbeatTimeout = 45 * time.Second
	tokenAPIWSWriteTimeout     = 10 * time.Second
	tokenAPIWSReadLimit        = 1 << 20
	tokenAPIWSSendBuffer       = 32

	tokenAPIWSCloseRevoked = websocket.StatusCode(4001)
	tokenAPIWSCloseUnbound = websocket.StatusCode(4003)
)

type tokenAPIWSError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type tokenAPIWSServerError struct {
	Type  string          `json:"type"`
	Error tokenAPIWSError `json:"error"`
}

type tokenAPIWSSession struct {
	codeID          string
	accountID       string
	memberAccountID string
	deviceID        string
	conn            *websocket.Conn
	send            chan []byte
	closeReq        chan tokenAPIWSCloseRequest
	closeOnce       sync.Once
	writerDone      chan struct{}

	// Usage subscription state. A session may have at most one active
	// subscription (a newer usage.subscribe replaces it); stop/wake are nil
	// while none is active.
	mu        sync.Mutex
	closed    bool
	usageStop chan struct{}
	usageWake chan struct{}
}

type tokenAPIWSCloseRequest struct {
	code   websocket.StatusCode
	reason string
}

func newTokenAPIWSSession(codeID, accountID, deviceID string, conn *websocket.Conn) *tokenAPIWSSession {
	return &tokenAPIWSSession{
		codeID:     codeID,
		accountID:  accountID,
		deviceID:   deviceID,
		conn:       conn,
		send:       make(chan []byte, tokenAPIWSSendBuffer),
		closeReq:   make(chan tokenAPIWSCloseRequest, 1),
		writerDone: make(chan struct{}),
	}
}

func (s *tokenAPIWSSession) enqueue(data []byte) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()
	select {
	case s.send <- data:
		return true
	default:
		return false
	}
}

func (s *tokenAPIWSSession) closeWith(code websocket.StatusCode, reason string, final []byte) {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		if s.usageStop != nil {
			close(s.usageStop)
			s.usageStop = nil
		}
		s.usageWake = nil
		s.mu.Unlock()
		if len(final) > 0 {
			select {
			case s.send <- final:
			default:
			}
		}
		select {
		case s.closeReq <- tokenAPIWSCloseRequest{code: code, reason: reason}:
		default:
		}
	})
}

// startUsageSubscription replaces (or starts) this session's single usage
// subscription and launches the server-driven push loop.
func (a *api) startUsageSubscription(s *tokenAPIWSSession, codeID, id string, params url.Values) {
	stop := make(chan struct{})
	wake := make(chan struct{}, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.usageStop != nil {
		close(s.usageStop)
	}
	s.usageStop = stop
	s.usageWake = wake
	s.mu.Unlock()
	go a.tokenAPIRunUsageSubscription(s, codeID, id, params, stop, wake)
}

func (s *tokenAPIWSSession) stopUsageSubscription() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.usageStop != nil {
		close(s.usageStop)
		s.usageStop = nil
	}
	s.usageWake = nil
}

// wakeUsage asks the active subscription to refresh immediately (used when a
// config push changes the API key or route data).
func (s *tokenAPIWSSession) wakeUsage() {
	s.mu.Lock()
	wake := s.usageWake
	s.mu.Unlock()
	if wake == nil {
		return
	}
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (s *tokenAPIWSSession) writeLoop() {
	defer close(s.writerDone)
	ctx := context.Background()
	for {
		select {
		case data := <-s.send:
			writeCtx, cancel := context.WithTimeout(ctx, tokenAPIWSWriteTimeout)
			err := s.conn.Write(writeCtx, websocket.MessageText, data)
			cancel()
			if err != nil {
				return
			}
		case req := <-s.closeReq:
			// Drain anything already queued (including the final message) so
			// the peer reads the event before the close frame.
			for {
				select {
				case data := <-s.send:
					writeCtx, cancel := context.WithTimeout(ctx, tokenAPIWSWriteTimeout)
					_ = s.conn.Write(writeCtx, websocket.MessageText, data)
					cancel()
				default:
					_ = s.conn.Close(req.code, req.reason)
					return
				}
			}
		}
	}
}

type tokenAPIHub struct {
	mu     sync.Mutex
	byCode map[string]map[*tokenAPIWSSession]struct{}
}

func newTokenAPIHub() *tokenAPIHub {
	return &tokenAPIHub{byCode: map[string]map[*tokenAPIWSSession]struct{}{}}
}

func (h *tokenAPIHub) register(s *tokenAPIWSSession) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.byCode[s.codeID]
	if set == nil {
		set = map[*tokenAPIWSSession]struct{}{}
		h.byCode[s.codeID] = set
	}
	set[s] = struct{}{}
}

func (h *tokenAPIHub) unregister(s *tokenAPIWSSession) {
	s.stopUsageSubscription()
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.byCode[s.codeID]
	if set == nil {
		return
	}
	delete(set, s)
	if len(set) == 0 {
		delete(h.byCode, s.codeID)
	}
}

func (h *tokenAPIHub) sessionsForCode(codeID string) []*tokenAPIWSSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.byCode[codeID]
	out := make([]*tokenAPIWSSession, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	return out
}

func (h *tokenAPIHub) onlineCount(codeID string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	devices := map[string]struct{}{}
	for s := range h.byCode[codeID] {
		devices[s.deviceID] = struct{}{}
	}
	return len(devices)
}

func (h *tokenAPIHub) onlineDevices(codeID string) map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]bool{}
	for s := range h.byCode[codeID] {
		out[s.deviceID] = true
	}
	return out
}

func (h *tokenAPIHub) closeCode(codeID, reason string) {
	final := mustJSON(map[string]any{"type": reason})
	for _, s := range h.sessionsForCode(codeID) {
		s.closeWith(tokenAPIWSCloseRevoked, reason, final)
	}
}

// closeAccount terminates every WebSocket session owned by accountID (used
// when the account is banned). It matches both the workspace owner account
// and a member account enabled under a workspace. It sends an error frame
// before closing.
func (h *tokenAPIHub) closeAccount(accountID, message string) {
	h.mu.Lock()
	var sessions []*tokenAPIWSSession
	for _, set := range h.byCode {
		for s := range set {
			if s.accountID == accountID || s.memberAccountID == accountID {
				sessions = append(sessions, s)
			}
		}
	}
	h.mu.Unlock()
	if len(sessions) == 0 {
		return
	}
	final := mustJSON(map[string]any{
		"type":  "error",
		"error": tokenAPIWSError{Code: "account_banned", Message: message},
	})
	for _, s := range sessions {
		s.closeWith(websocket.StatusPolicyViolation, "account_banned", final)
	}
}

// closeMemberAccount terminates WebSocket sessions for a member account after
// its credentials were rotated. Guest sessions owned by the same workspace are
// untouched: they authenticate with their own authorization code, not the
// member's password.
func (h *tokenAPIHub) closeMemberAccount(accountID, message string) {
	h.mu.Lock()
	var sessions []*tokenAPIWSSession
	for _, set := range h.byCode {
		for s := range set {
			if s.memberAccountID == accountID {
				sessions = append(sessions, s)
			}
		}
	}
	h.mu.Unlock()
	if len(sessions) == 0 {
		return
	}
	final := mustJSON(map[string]any{
		"type":  "error",
		"error": tokenAPIWSError{Code: "invalid_member_token", Message: message},
	})
	for _, s := range sessions {
		s.closeWith(websocket.StatusPolicyViolation, "member_credentials_rotated", final)
	}
}

func (h *tokenAPIHub) closeDevice(codeID, deviceID, reason string) {
	final := mustJSON(map[string]any{"type": reason})
	for _, s := range h.sessionsForCode(codeID) {
		if s.deviceID == deviceID {
			s.closeWith(tokenAPIWSCloseUnbound, reason, final)
		}
	}
}

func (h *tokenAPIHub) broadcastSeats(ctx context.Context, a *api, codeID string, skip *tokenAPIWSSession) {
	sessions := h.sessionsForCode(codeID)
	if len(sessions) == 0 {
		return
	}
	var maxDevices int
	if err := a.pool.QueryRow(ctx, `
SELECT max_devices FROM token_api_codes WHERE id = $1::text::uuid`, codeID).Scan(&maxDevices); err != nil {
		return
	}
	devices, err := a.tokenAPILoadDevices(ctx, codeID)
	if err != nil {
		return
	}
	for _, s := range sessions {
		if s == skip {
			continue
		}
		seats := tokenAPISeatsPayload{
			MaxDevices: maxDevices,
			Used:       len(devices),
			Devices:    make([]tokenAPIDeviceDTO, len(devices)),
		}
		for i, d := range devices {
			d.Self = d.DeviceID == s.deviceID
			seats.Devices[i] = d
		}
		payload := mustJSON(map[string]any{"type": "seats", "data": seats})
		if !s.enqueue(payload) {
			s.closeWith(websocket.StatusPolicyViolation, "slow consumer", nil)
		}
	}
}

func (h *tokenAPIHub) broadcastConfig(ctx context.Context, a *api, codeID string) {
	sessions := h.sessionsForCode(codeID)
	if len(sessions) == 0 {
		return
	}
	row, err := a.tokenAPILoadCodeByID(ctx, codeID)
	if err != nil {
		a.logger.Warn("token-api: push config load code failed", "code_id", codeID, "error", err)
		return
	}
	config, ref, apiErr := a.tokenAPIResolveConfig(ctx, row)
	if apiErr != nil {
		a.logger.Warn("token-api: push config resolve failed", "code_id", codeID, "error", apiErr.Error())
		config = nil
		ref = nil
	}
	payload := mustJSON(map[string]any{
		"type": "config",
		"data": map[string]any{"config": config, "template": ref},
	})
	for _, s := range sessions {
		if !s.enqueue(payload) {
			s.closeWith(websocket.StatusPolicyViolation, "slow consumer", nil)
			continue
		}
		// A new template or API key may change the usage data; refresh any
		// active usage subscription immediately.
		s.wakeUsage()
	}
}

type tokenAPISeatsPayload struct {
	MaxDevices int                 `json:"maxDevices"`
	Used       int                 `json:"used"`
	Devices    []tokenAPIDeviceDTO `json:"devices"`
}

type tokenAPIWSCodeRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type tokenAPIWSDeviceRef struct {
	DeviceID   string `json:"deviceId"`
	Name       string `json:"name"`
	Platform   string `json:"platform"`
	AppVersion string `json:"appVersion"`
}

type tokenAPIWSMemberRef struct {
	AccountID   string `json:"accountId"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type tokenAPIWSWelcomeData struct {
	Kind     string               `json:"kind" enum:"guest,member"`
	Member   *tokenAPIWSMemberRef `json:"member,omitempty"`
	Code     tokenAPIWSCodeRef    `json:"code"`
	Device   tokenAPIWSDeviceRef  `json:"device"`
	Seats    tokenAPISeatsPayload `json:"seats"`
	Config   map[string]any       `json:"config"`
	Template *tokenAPITemplateRef `json:"template"`
}

type tokenAPIWSClientMessage struct {
	Type         string          `json:"type"`
	ID           string          `json:"id,omitempty"`
	Code         string          `json:"code,omitempty"`
	MemberToken  string          `json:"memberToken,omitempty"`
	DeviceID     string          `json:"deviceId,omitempty"`
	DeviceSecret string          `json:"deviceSecret,omitempty"`
	Name         string          `json:"name,omitempty"`
	Platform     string          `json:"platform,omitempty"`
	AppVersion   string          `json:"appVersion,omitempty"`
	Params       json.RawMessage `json:"params,omitempty"`
}

func mustJSON(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		return []byte(`{"type":"error","error":{"code":"internal","message":"消息编码失败"}}`)
	}
	return data
}

// tokenAPICleanText removes C0 control characters (including NUL) and DEL so
// device-supplied names cannot break SQL text or terminal output.
func tokenAPICleanText(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if (r < 0x20 && r != '\t') || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	if utf8.RuneCountInString(b.String()) > max {
		return string([]rune(b.String())[:max])
	}
	return b.String()
}

func tokenAPITruncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

// tokenAPIWebSocket is mounted directly on the chi router.
func (a *api) tokenAPIWebSocket(w http.ResponseWriter, r *http.Request) {
	if a.tokenAPIHub == nil {
		a.tokenAPIHub = newTokenAPIHub()
	}
	if a.tokenAPIWSLimiter != nil {
		ip := r.RemoteAddr
		if host, _, err := net.SplitHostPort(ip); err == nil {
			ip = host
		}
		if allowed, _ := a.tokenAPIWSLimiter.allow("ws:" + ip); !allowed {
			http.Error(w, "too many token-api websocket attempts", http.StatusTooManyRequests)
			return
		}
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Native clients authenticate in the first frame with an explicit
		// authorization code + device secret (no ambient cookie), so origin
		// verification cannot be used as a CSRF boundary here.
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(tokenAPIWSReadLimit)

	helloCtx, cancel := context.WithTimeout(context.Background(), tokenAPIWSHelloTimeout)
	msgType, data, err := conn.Read(helloCtx)
	cancel()
	if err != nil || msgType != websocket.MessageText {
		writeWSFatal(conn, "invalid_hello", "连接后需先发送 hello 消息", websocket.StatusPolicyViolation, "hello required")
		return
	}
	var hello tokenAPIWSClientMessage
	if err := json.Unmarshal(data, &hello); err != nil || hello.Type != "hello" {
		writeWSFatal(conn, "invalid_hello", "hello 消息格式不合法", websocket.StatusPolicyViolation, "invalid hello")
		return
	}
	code := tokenAPINormalizeCode(hello.Code)
	memberToken := strings.TrimSpace(hello.MemberToken)
	deviceID := strings.TrimSpace(hello.DeviceID)
	deviceSecret := hello.DeviceSecret
	useMember := code == "" && memberToken != ""
	if !useMember && !tokenAPICodePattern.MatchString(code) {
		writeWSFatal(conn, "invalid_code", "授权码格式不正确（应为 TK-XXXX-XXXX-XXXX-XXXX）", websocket.StatusPolicyViolation, "invalid code")
		return
	}
	if useMember && (len(memberToken) < 16 || len(memberToken) > 128) {
		writeWSFatal(conn, "invalid_member_token", "成员令牌缺失或不合法", websocket.StatusPolicyViolation, "invalid member token")
		return
	}
	if !tokenAPIDeviceIDPattern.MatchString(deviceID) {
		writeWSFatal(conn, "invalid_device", "设备 id 不合法", websocket.StatusPolicyViolation, "invalid device")
		return
	}
	if len(deviceSecret) < 8 || len(deviceSecret) > 256 {
		writeWSFatal(conn, "invalid_device_secret", "设备凭据缺失或不合法", websocket.StatusPolicyViolation, "invalid secret")
		return
	}
	name := tokenAPITruncateRunes(tokenAPICleanText(hello.Name, 64), 64)
	platform := tokenAPITruncateRunes(tokenAPICleanText(hello.Platform, 32), 32)
	appVersion := tokenAPITruncateRunes(tokenAPICleanText(hello.AppVersion, 64), 64)

	var codeID, accountID, memberAccountID string
	if useMember {
		var wsErr *tokenAPIWSError
		codeID, accountID, memberAccountID, wsErr = a.tokenAPIWSBindMemberSession(r.Context(), memberToken, deviceID, deviceSecret, name, platform, appVersion)
		if wsErr != nil {
			writeWSFatal(conn, wsErr.Code, wsErr.Message, websocket.StatusPolicyViolation, wsErr.Code)
			return
		}
	} else {
		var wsErr *tokenAPIWSError
		codeID, accountID, _, wsErr = a.tokenAPILookupCodeForWS(r.Context(), code)
		if wsErr != nil {
			writeWSFatal(conn, wsErr.Code, wsErr.Message, websocket.StatusPolicyViolation, wsErr.Code)
			return
		}
		if wsErr := a.tokenAPIBindDevice(r.Context(), codeID, deviceID, deviceSecret, name, platform, appVersion); wsErr != nil {
			writeWSFatal(conn, wsErr.Code, wsErr.Message, websocket.StatusPolicyViolation, wsErr.Code)
			return
		}
	}

	sess := newTokenAPIWSSession(codeID, accountID, deviceID, conn)
	sess.memberAccountID = memberAccountID
	go sess.writeLoop()

	row, loadErr := a.tokenAPILoadCodeByID(r.Context(), codeID)
	if loadErr != nil {
		a.tokenAPIHub.unregister(sess)
		sess.closeWith(websocket.StatusInternalError, "load code failed", mustJSON(map[string]any{
			"type": "error", "error": tokenAPIWSError{Code: "internal", Message: "服务端读取授权码失败"},
		}))
		a.tokenAPIWSWaitClose(sess)
		return
	}
	config, templateRef, resolveErr := a.tokenAPIResolveConfig(r.Context(), row)
	if resolveErr != nil {
		a.logger.Warn("token-api: ws resolve config failed", "code_id", codeID, "error", resolveErr.Error())
		config = nil
		templateRef = nil
	}
	devices, devicesErr := a.tokenAPILoadDevices(r.Context(), codeID)
	if devicesErr != nil {
		a.tokenAPIHub.unregister(sess)
		sess.closeWith(websocket.StatusInternalError, "load seats failed", mustJSON(map[string]any{
			"type": "error", "error": tokenAPIWSError{Code: "internal", Message: "服务端读取设备席位失败"},
		}))
		a.tokenAPIWSWaitClose(sess)
		return
	}
	seats := tokenAPISeatsPayload{MaxDevices: row.MaxDevices, Used: len(devices), Devices: make([]tokenAPIDeviceDTO, len(devices))}
	for i, d := range devices {
		d.Self = d.DeviceID == deviceID
		if d.Self {
			// The welcome is built before the session is registered in the hub;
			// the connecting device itself is online by definition.
			d.Online = true
		}
		seats.Devices[i] = d
	}
	welcomeData := tokenAPIWSWelcomeData{
		Kind:     row.Kind,
		Code:     tokenAPIWSCodeRef{ID: row.ID, Name: row.Name},
		Device:   tokenAPIWSDeviceRef{DeviceID: deviceID, Name: name, Platform: platform, AppVersion: appVersion},
		Seats:    seats,
		Config:   config,
		Template: templateRef,
	}
	if row.Kind == "member" && row.MemberAccountID != nil {
		username := ""
		if row.MemberUsername != nil {
			username = *row.MemberUsername
		}
		displayName := ""
		if row.MemberDisplayName != nil {
			displayName = *row.MemberDisplayName
		}
		welcomeData.Member = &tokenAPIWSMemberRef{
			AccountID: *row.MemberAccountID, Username: username, DisplayName: displayName,
		}
	}
	welcome := map[string]any{
		"type": "welcome",
		"data": welcomeData,
	}
	if !sess.enqueue(mustJSON(welcome)) {
		sess.closeWith(websocket.StatusPolicyViolation, "slow consumer", nil)
	}
	a.tokenAPIHub.register(sess)
	a.tokenAPIHub.broadcastSeats(context.Background(), a, codeID, sess)

	// Reader loop.
	for {
		readCtx, cancel := context.WithTimeout(context.Background(), tokenAPIWSHeartbeatTimeout)
		msgType, payload, readErr := conn.Read(readCtx)
		cancel()
		if readErr != nil {
			break
		}
		if msgType != websocket.MessageText {
			continue
		}
		var msg tokenAPIWSClientMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "ping":
			a.tokenAPITouchDevice(context.Background(), codeID, deviceID)
			if !sess.enqueue(mustJSON(map[string]any{"type": "pong"})) {
				sess.closeWith(websocket.StatusPolicyViolation, "slow consumer", nil)
			}
		case "usage.query":
			a.tokenAPIWSHandleUsage(context.Background(), sess, codeID, msg)
			a.tokenAPITouchDevice(context.Background(), codeID, deviceID)
		case "usage.subscribe":
			a.tokenAPIWSHandleUsageSubscribe(context.Background(), sess, codeID, msg)
			a.tokenAPITouchDevice(context.Background(), codeID, deviceID)
		case "usage.unsubscribe":
			sess.stopUsageSubscription()
		case "service.query":
			a.tokenAPIWSHandleService(context.Background(), sess, codeID, msg)
			a.tokenAPITouchDevice(context.Background(), codeID, deviceID)
		default:
			// Unknown message types are ignored so future client versions can
			// add fields without breaking older servers.
		}
	}

	a.tokenAPIHub.unregister(sess)
	sess.closeWith(websocket.StatusNormalClosure, "bye", nil)
	a.tokenAPIWSWaitClose(sess)
	a.tokenAPIHub.broadcastSeats(context.Background(), a, codeID, nil)
}

func (a *api) tokenAPIWSWaitClose(sess *tokenAPIWSSession) {
	select {
	case <-sess.writerDone:
	case <-time.After(2 * time.Second):
	}
	_ = sess.conn.CloseNow()
}

func writeWSFatal(conn *websocket.Conn, code, message string, closeCode websocket.StatusCode, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data := mustJSON(tokenAPIWSServerError{
		Type:  "error",
		Error: tokenAPIWSError{Code: code, Message: message},
	})
	_ = conn.Write(ctx, websocket.MessageText, data)
	_ = conn.Close(closeCode, reason)
}

// tokenAPILookupCodeForWS resolves an authorization code hash to its row
// identity; invalid and revoked codes get distinct readable errors. Only
// guest rows match: member rows keep an internal random code hash that is
// never revealed and must connect through memberToken.
func (a *api) tokenAPILookupCodeForWS(ctx context.Context, code string) (id, accountID, name string, wsErr *tokenAPIWSError) {
	var status, accountStatus, accountRealm, accountUsername string
	err := a.pool.QueryRow(ctx, `
SELECT c.id::text, c.account_id::text, c.name, c.status, a.status, a.realm, a.username
FROM token_api_codes c JOIN accounts a ON a.id = c.account_id
WHERE c.code_hash = $1::text AND c.kind = 'guest'`, tokenAPICodeHash(code)).Scan(&id, &accountID, &name, &status, &accountStatus, &accountRealm, &accountUsername)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", &tokenAPIWSError{Code: "invalid_code", Message: "授权码无效：请检查是否输入完整或联系管理员"}
	}
	if err != nil {
		a.logger.Error("token-api: ws lookup code failed", "error", err)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端读取授权码失败"}
	}
	if accountStatus != "active" {
		return "", "", "", &tokenAPIWSError{Code: "account_banned", Message: "账号已被封禁：请联系管理员"}
	}
	if status == "revoked" {
		return "", "", "", &tokenAPIWSError{Code: "code_revoked", Message: "授权码已注销：请联系管理员恢复或更换授权码"}
	}
	if denial, gateErr := a.tokenAPIAppGateForExternal(ctx, accountID, accountRealm, accountUsername, "guest-ws"); gateErr != nil {
		a.logger.Error("token-api: ws app gate failed", "error", gateErr)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端校验应用状态失败"}
	} else if denial != nil {
		return "", "", "", denial.wsError()
	}
	return id, accountID, name, nil
}

// tokenAPIBindDevice verifies or creates the device seat inside a transaction
// that serializes seat-count checks per code.
func (a *api) tokenAPIBindDevice(ctx context.Context, codeID, deviceID, deviceSecret, name, platform, appVersion string) *tokenAPIWSError {
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		a.logger.Error("token-api: ws begin bind tx failed", "error", err)
		return &tokenAPIWSError{Code: "internal", Message: "服务端绑定设备失败"}
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status, accountStatus, accountRealm, accountUsername, accountID string
	var maxDevices int
	if err := tx.QueryRow(ctx, `
SELECT c.status, c.max_devices, a.status, a.id::text, a.realm, a.username
FROM token_api_codes c JOIN accounts a ON a.id = c.account_id
WHERE c.id = $1::text::uuid FOR UPDATE OF c`,
		codeID).Scan(&status, &maxDevices, &accountStatus, &accountID, &accountRealm, &accountUsername); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return &tokenAPIWSError{Code: "invalid_code", Message: "授权码无效"}
		}
		a.logger.Error("token-api: ws lock code failed", "error", err)
		return &tokenAPIWSError{Code: "internal", Message: "服务端读取授权码失败"}
	}
	if accountStatus != "active" {
		return &tokenAPIWSError{Code: "account_banned", Message: "账号已被封禁：请联系管理员"}
	}
	if status == "revoked" {
		return &tokenAPIWSError{Code: "code_revoked", Message: "授权码已注销：请联系管理员恢复或更换授权码"}
	}
	if denial, gateErr := a.tokenAPIAppGateForExternal(ctx, accountID, accountRealm, accountUsername, "guest-ws-bind"); gateErr != nil {
		a.logger.Error("token-api: ws bind app gate failed", "error", gateErr)
		return &tokenAPIWSError{Code: "internal", Message: "服务端校验应用状态失败"}
	} else if denial != nil {
		return denial.wsError()
	}
	digest := hashSecret(deviceSecret)
	var stored string
	err = tx.QueryRow(ctx, `
SELECT secret_hash FROM token_api_devices
WHERE code_id = $1::text::uuid AND device_id = $2::text`, codeID, deviceID).Scan(&stored)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		var count int
		if err := tx.QueryRow(ctx, `
SELECT count(*) FROM token_api_devices WHERE code_id = $1::text::uuid`, codeID).Scan(&count); err != nil {
			a.logger.Error("token-api: ws count devices failed", "error", err)
			return &tokenAPIWSError{Code: "internal", Message: "服务端读取设备席位失败"}
		}
		if count >= maxDevices {
			return &tokenAPIWSError{
				Code:    "device_limit",
				Message: fmt.Sprintf("设备席位已满（%d/%d）：请在后台解绑旧设备或提高席位上限后重试", count, maxDevices),
			}
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO token_api_devices (code_id, device_id, name, platform, app_version, secret_hash, last_seen_at)
VALUES ($1::text::uuid, $2::text, $3, $4, $5, $6, now())`,
			codeID, deviceID, name, platform, appVersion, digest); err != nil {
			a.logger.Error("token-api: ws insert device failed", "error", err)
			return &tokenAPIWSError{Code: "internal", Message: "服务端绑定设备失败"}
		}
	case err != nil:
		a.logger.Error("token-api: ws load device failed", "error", err)
		return &tokenAPIWSError{Code: "internal", Message: "服务端读取设备失败"}
	default:
		if !constantTimeEqual(stored, digest) {
			return &tokenAPIWSError{Code: "invalid_device_secret", Message: "设备凭据不匹配：请重新生成设备身份或联系管理员解绑后重试"}
		}
		if _, err := tx.Exec(ctx, `
UPDATE token_api_devices
SET name = $3, platform = $4, app_version = $5, last_seen_at = now(), updated_at = now()
WHERE code_id = $1::text::uuid AND device_id = $2::text`,
			codeID, deviceID, name, platform, appVersion); err != nil {
			a.logger.Error("token-api: ws update device failed", "error", err)
			return &tokenAPIWSError{Code: "internal", Message: "服务端更新设备失败"}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		a.logger.Error("token-api: ws commit bind failed", "error", err)
		return &tokenAPIWSError{Code: "internal", Message: "服务端绑定设备失败"}
	}
	return nil
}

// tokenAPIWSBindMemberSession authenticates a member WebSocket hello by the
// device token issued from POST /api/token-api/member/login. The device was
// already bound at login: this path verifies (never creates) the seat and
// requires the device secret to match.
func (a *api) tokenAPIWSBindMemberSession(ctx context.Context, memberToken, deviceID, deviceSecret, name, platform, appVersion string) (codeID, accountID, memberAccountID string, wsErr *tokenAPIWSError) {
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		a.logger.Error("token-api: ws begin member tx failed", "error", err)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端校验成员令牌失败"}
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tokenID, tokenDeviceID string
	var expiresAt, tokenCreatedAt time.Time
	var kind, codeStatus, ownerStatus, memberStatus, memberRealm, memberActorKind, memberUsername string
	var memberInOwnerOrg bool
	var mustChangePassword bool
	var credentialExpiresAt, credentialUpdatedAt pgtype.Timestamptz
	err = tx.QueryRow(ctx, `
SELECT t.id::text, t.device_id, t.expires_at, t.created_at, c.id::text, c.kind, c.status, c.account_id::text,
       c.member_account_id::text, a.status, m.status, m.must_change_password,
       m.realm, m.actor_kind, m.username,
       EXISTS (
         SELECT 1 FROM org_members om
         JOIN orgs o ON o.id = om.org_id
         WHERE om.account_id = c.member_account_id
           AND om.status = 'active'
           AND o.status = 'active'
           AND (om.expires_at IS NULL OR om.expires_at > now())
           AND (
             o.owner_account_id = c.account_id
             OR EXISTS (
               SELECT 1 FROM org_members actor
               WHERE actor.org_id = o.id
                 AND actor.account_id = c.account_id
                 AND actor.status = 'active'
                 AND (actor.expires_at IS NULL OR actor.expires_at > now())
                 AND actor.role IN ('owner', 'admin')
             )
             OR EXISTS (SELECT 1 FROM accounts ea WHERE ea.id = c.account_id AND ea.realm = 'internal' AND ea.role = 'admin')
           )
       ) AS member_in_owner_org,
       cred.expires_at, cred.updated_at
FROM token_api_member_tokens t
JOIN token_api_codes c ON c.id = t.access_id
JOIN accounts a ON a.id = c.account_id
JOIN accounts m ON m.id = c.member_account_id
LEFT JOIN credentials cred ON cred.account_id = m.id AND cred.provider = 'password'
WHERE t.token_hash = $1::text FOR UPDATE OF t`, tokenAPIMemberTokenHash(memberToken)).Scan(
		&tokenID, &tokenDeviceID, &expiresAt, &tokenCreatedAt, &codeID, &kind, &codeStatus, &accountID,
		&memberAccountID, &ownerStatus, &memberStatus, &mustChangePassword,
		&memberRealm, &memberActorKind, &memberUsername, &memberInOwnerOrg,
		&credentialExpiresAt, &credentialUpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// Stop-service deletes external member device tokens in the same
		// transaction; prefer the readable stop error over invalid_member_token
		// so a stopped TokenAPI always reports app_stopped on reconnect.
		if app, appErr := a.queries.GetApplicationByKey(ctx, "tokenapi"); appErr == nil && app.Status == "public_off" {
			return "", "", "", &tokenAPIWSError{Code: "app_stopped", Message: "TokenAPI 已停止服务"}
		}
		return "", "", "", &tokenAPIWSError{Code: "invalid_member_token", Message: "成员令牌无效：请重新使用账号密码登录"}
	}
	if err != nil {
		a.logger.Error("token-api: ws lookup member token failed", "error", err)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端校验成员令牌失败"}
	}
	if ownerStatus != "active" || memberStatus != "active" {
		return "", "", "", &tokenAPIWSError{Code: "account_banned", Message: "账号已被封禁：请联系管理员"}
	}
	if kind != "member" || codeStatus == "revoked" {
		return "", "", "", &tokenAPIWSError{Code: "member_revoked", Message: "成员 Token API 访问已注销：请联系管理员恢复"}
	}
	if codeStatus != "active" {
		return "", "", "", &tokenAPIWSError{Code: "member_revoked", Message: "成员 Token API 访问不可用：请联系管理员"}
	}
	if denial, gateErr := a.tokenAPIAppGateForExternal(ctx, memberAccountID, memberRealm, memberUsername, "member-ws"); gateErr != nil {
		a.logger.Error("token-api: member ws app gate failed", "error", gateErr)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端校验应用状态失败"}
	} else if denial != nil {
		return "", "", "", denial.wsError()
	}
	if memberRealm != "external" || memberActorKind != "human" || !memberInOwnerOrg {
		a.auditTokenAPIMemberGate(ctx, memberAccountID, memberUsername, codeID, "org_membership_invalid")
		return "", "", "", &tokenAPIWSError{Code: "org_membership_invalid", Message: "成员账号已不再属于该组织或组织已停用：请联系管理员"}
	}
	if !expiresAt.After(time.Now()) {
		return "", "", "", &tokenAPIWSError{Code: "invalid_member_token", Message: "成员令牌已过期：请重新使用账号密码登录"}
	}
	if credentialExpiresAt.Valid && credentialExpiresAt.Time.Before(time.Now()) {
		return "", "", "", &tokenAPIWSError{Code: "invalid_member_token", Message: "初始密码已过期：请重新使用账号密码登录"}
	}
	if mustChangePassword {
		return "", "", "", &tokenAPIWSError{Code: "invalid_member_token", Message: "首次登录须先在 accounts.fde2e.com 修改初始密码"}
	}
	if credentialUpdatedAt.Valid && tokenCreatedAt.Before(credentialUpdatedAt.Time) {
		return "", "", "", &tokenAPIWSError{Code: "invalid_member_token", Message: "成员登录已失效（密码已变更）：请重新登录"}
	}
	if tokenDeviceID != deviceID {
		return "", "", "", &tokenAPIWSError{Code: "invalid_member_token", Message: "设备与成员令牌不匹配：请重新登录"}
	}
	digest := hashSecret(deviceSecret)
	var stored string
	err = tx.QueryRow(ctx, `
SELECT secret_hash FROM token_api_devices
WHERE code_id = $1::text::uuid AND device_id = $2::text`, codeID, deviceID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", &tokenAPIWSError{Code: "invalid_device_secret", Message: "设备未绑定或已解绑：请重新使用账号密码登录"}
	}
	if err != nil {
		a.logger.Error("token-api: ws load member device failed", "error", err)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端读取设备失败"}
	}
	if !constantTimeEqual(stored, digest) {
		return "", "", "", &tokenAPIWSError{Code: "invalid_device_secret", Message: "设备凭据不匹配：请检查设备身份或联系管理员解绑后重试"}
	}
	if _, err := tx.Exec(ctx, `
UPDATE token_api_devices
SET name = $3, platform = $4, app_version = $5, last_seen_at = now(), updated_at = now()
WHERE code_id = $1::text::uuid AND device_id = $2::text`,
		codeID, deviceID, name, platform, appVersion); err != nil {
		a.logger.Error("token-api: ws update member device failed", "error", err)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端更新设备失败"}
	}
	if _, err := tx.Exec(ctx, `
UPDATE token_api_member_tokens SET last_used_at = now() WHERE id = $1::text::uuid`, tokenID); err != nil {
		a.logger.Error("token-api: ws touch member token failed", "error", err)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端更新成员令牌失败"}
	}
	if err := tx.Commit(ctx); err != nil {
		a.logger.Error("token-api: ws commit member bind failed", "error", err)
		return "", "", "", &tokenAPIWSError{Code: "internal", Message: "服务端校验成员令牌失败"}
	}
	return codeID, accountID, memberAccountID, nil
}

func (a *api) tokenAPITouchDevice(ctx context.Context, codeID, deviceID string) {
	_, _ = a.pool.Exec(ctx, `
UPDATE token_api_devices SET last_seen_at = now(), updated_at = now()
WHERE code_id = $1::text::uuid AND device_id = $2::text`, codeID, deviceID)
}

func (a *api) tokenAPIWSHandleUsage(ctx context.Context, sess *tokenAPIWSSession, codeID string, msg tokenAPIWSClientMessage) {
	if strings.TrimSpace(msg.ID) == "" {
		a.tokenAPIWSReplyUsageError(sess, msg.ID, "invalid_request", "usage.query 缺少 id")
		return
	}
	params, err := tokenAPIUsageParamsFromJSON(msg.Params)
	if err != nil {
		a.tokenAPIWSReplyUsageError(sess, msg.ID, "invalid_request", "usage.query 参数不合法")
		return
	}
	if a.tokenAPIUsageLimiter != nil {
		if allowed, wait := a.tokenAPIUsageLimiter.allow("code:" + codeID); !allowed {
			a.tokenAPIWSReplyUsageError(sess, msg.ID, "rate_limited", fmt.Sprintf("用量查询过于频繁，请约 %d 秒后重试", int(wait.Seconds())+1))
			return
		}
	}
	body, usageErr := a.tokenAPIFetchUsage(ctx, codeID, params)
	if usageErr != nil {
		a.tokenAPIWSReplyUsageError(sess, msg.ID, usageErr.code, usageErr.message)
		return
	}
	a.tokenAPIWSReplyUsageResult(sess, msg.ID, body, false)
}

func (a *api) tokenAPIWSHandleUsageSubscribe(ctx context.Context, sess *tokenAPIWSSession, codeID string, msg tokenAPIWSClientMessage) {
	if strings.TrimSpace(msg.ID) == "" {
		a.tokenAPIWSReplyUsageError(sess, msg.ID, "invalid_request", "usage.subscribe 缺少 id")
		return
	}
	params, err := tokenAPIUsageParamsFromJSON(msg.Params)
	if err != nil {
		a.tokenAPIWSReplyUsageError(sess, msg.ID, "invalid_request", "usage.subscribe 参数不合法")
		return
	}
	a.startUsageSubscription(sess, codeID, msg.ID, params)
}

type tokenAPIUsageFetchError struct {
	code    string
	message string
}

func (a *api) tokenAPIFetchUsage(ctx context.Context, codeID string, params url.Values) (map[string]json.RawMessage, *tokenAPIUsageFetchError) {
	target, apiErr := a.tokenAPICodeUsageTarget(ctx, codeID)
	if apiErr != nil {
		code := "api_key_missing"
		if apiErr.Code != apierr.CodeValidation {
			code = "usage_unavailable"
		}
		return nil, &tokenAPIUsageFetchError{code: code, message: apiErr.Message}
	}
	client := a.tokenAPIMagpieClientFor(target.Server)
	body, apiErr := a.tokenAPIMagpieUsageWithClient(ctx, client, target.APIKey, params)
	if apiErr != nil {
		return nil, &tokenAPIUsageFetchError{code: string(apiErr.Code), message: apiErr.Message}
	}
	return body, nil
}

func (a *api) tokenAPIWSReplyUsageError(sess *tokenAPIWSSession, id, code, message string) {
	if !sess.enqueue(mustJSON(map[string]any{
		"type": "usage.error", "id": id, "error": tokenAPIWSError{Code: code, Message: message},
	})) {
		sess.closeWith(websocket.StatusPolicyViolation, "slow consumer", nil)
	}
}

func (a *api) tokenAPIWSReplyUsageResult(sess *tokenAPIWSSession, id string, body map[string]json.RawMessage, push bool) {
	payload := map[string]any{"type": "usage.result", "id": id, "data": body}
	if push {
		payload["push"] = true
	}
	if !sess.enqueue(mustJSON(payload)) {
		sess.closeWith(websocket.StatusPolicyViolation, "slow consumer", nil)
	}
}

func (a *api) tokenAPIWSHandleService(ctx context.Context, sess *tokenAPIWSSession, codeID string, msg tokenAPIWSClientMessage) {
	if strings.TrimSpace(msg.ID) == "" {
		a.tokenAPIWSReplyUsageError(sess, msg.ID, "invalid_request", "service.query 缺少 id")
		return
	}
	if a.tokenAPIUsageLimiter != nil {
		if allowed, wait := a.tokenAPIUsageLimiter.allow("code:" + codeID); !allowed {
			a.tokenAPIWSReplyServiceError(sess, msg.ID, "rate_limited", fmt.Sprintf("服务查询过于频繁，请约 %d 秒后重试", int(wait.Seconds())+1))
			return
		}
	}
	target, apiErr := a.tokenAPICodeUsageTarget(ctx, codeID)
	if apiErr != nil {
		code := "api_key_missing"
		if apiErr.Code != apierr.CodeValidation {
			code = "service_unavailable"
		}
		a.tokenAPIWSReplyServiceError(sess, msg.ID, code, apiErr.Message)
		return
	}
	client := a.tokenAPIMagpieClientFor(target.Server)
	body, apiErr := a.tokenAPIMagpieMeWithClient(ctx, client, target.APIKey)
	if apiErr != nil {
		a.tokenAPIWSReplyServiceError(sess, msg.ID, string(apiErr.Code), apiErr.Message)
		return
	}
	if !sess.enqueue(mustJSON(map[string]any{"type": "service.result", "id": msg.ID, "data": body})) {
		sess.closeWith(websocket.StatusPolicyViolation, "slow consumer", nil)
	}
}

func (a *api) tokenAPIWSReplyServiceError(sess *tokenAPIWSSession, id, code, message string) {
	if !sess.enqueue(mustJSON(map[string]any{
		"type": "service.error", "id": id, "error": tokenAPIWSError{Code: code, Message: message},
	})) {
		sess.closeWith(websocket.StatusPolicyViolation, "slow consumer", nil)
	}
}

func (a *api) tokenAPIUsagePushInterval() time.Duration {
	if a.cfg.TokenAPIUsagePushInterval > 0 {
		return a.cfg.TokenAPIUsagePushInterval
	}
	return 5 * time.Second
}

// tokenAPIRunUsageSubscription is the server-driven push loop behind
// usage.subscribe: it queries immediately, then again on every interval (or
// when a config push wakes it) until the subscription is replaced, unsubscribed
// or the session closes.
func (a *api) tokenAPIRunUsageSubscription(sess *tokenAPIWSSession, codeID, id string, params url.Values, stop, wake <-chan struct{}) {
	interval := a.tokenAPIUsagePushInterval()
	first := true
	lastErr := ""
	run := func() {
		select {
		case <-stop:
			return
		default:
		}
		if a.tokenAPIUsageLimiter != nil {
			if allowed, wait := a.tokenAPIUsageLimiter.allow("code:" + codeID); !allowed {
				if first {
					first = false
					a.tokenAPIWSReplyUsageError(sess, id, "rate_limited", fmt.Sprintf("用量查询过于频繁，请约 %d 秒后重试", int(wait.Seconds())+1))
				}
				return
			}
		}
		body, usageErr := a.tokenAPIFetchUsage(context.Background(), codeID, params)
		select {
		case <-stop:
			return
		default:
		}
		if usageErr != nil {
			first = false
			// Do not repeat the same failure every tick; a changed error or a
			// later success (which resets lastErr) reports again.
			if usageErr.code+":"+usageErr.message != lastErr {
				lastErr = usageErr.code + ":" + usageErr.message
				a.tokenAPIWSReplyUsageError(sess, id, usageErr.code, usageErr.message)
			}
			return
		}
		lastErr = ""
		a.tokenAPIWSReplyUsageResult(sess, id, body, !first)
		first = false
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			run()
		case <-wake:
			run()
		}
	}
}

func tokenAPIUsageParamsFromJSON(raw json.RawMessage) (url.Values, error) {
	out := url.Values{}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var values map[string]any
	if err := dec.Decode(&values); err != nil {
		return nil, err
	}
	for key, value := range values {
		if _, ok := tokenAPIUsageParamKeys[key]; !ok {
			return nil, fmt.Errorf("unknown usage parameter %q", key)
		}
		switch v := value.(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				out.Set(key, strings.TrimSpace(v))
			}
		case json.Number:
			out.Set(key, v.String())
		case bool:
			if v {
				out.Set(key, "1")
			}
		}
	}
	return out, nil
}

// tokenAPIUsageParamKeys mirrors the Magpie client's whitelist so unknown
// client-supplied filters are rejected instead of being silently dropped.
var tokenAPIUsageParamKeys = map[string]struct{}{
	"period": {}, "offset": {}, "limit": {}, "tz": {}, "day": {}, "agent": {},
	"purpose": {}, "provider": {}, "account": {}, "computer": {}, "via": {},
	"route": {}, "failed": {}, "retried": {}, "model": {}, "q": {},
}

// tokenAPILoadCodeByID loads a code row without a session check (WS/hub paths
// already proved possession of the code or act on behalf of an authorized
// admin mutation).
func (a *api) tokenAPILoadCodeByID(ctx context.Context, id string) (tokenAPICodeRow, error) {
	row, err := tokenAPIScanCode(a.pool.QueryRow(ctx, `
SELECT `+tokenAPICodeColumns+`
`+tokenAPICodeFrom+`
WHERE c.id = $1::text::uuid`, id), false)
	return row, err
}

// tokenAPIResolveTemplate decrypts the code's params, renders the template
// body and splits client/server sections. A code without a template returns
// nil. Server stays inside Hive and is never placed in a WebSocket payload.
func (a *api) tokenAPIResolveTemplate(ctx context.Context, row tokenAPICodeRow) (tokenAPIRenderedTemplate, *tokenAPITemplateRef, *apierr.Error) {
	if row.TemplateID == nil || row.TemplateName == nil || row.TemplateVer == nil {
		return tokenAPIRenderedTemplate{}, nil, nil
	}
	var body string
	var rawParams []byte
	if err := a.pool.QueryRow(ctx, `
SELECT body, params FROM token_api_templates WHERE id = $1::text::uuid`, *row.TemplateID).Scan(&body, &rawParams); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return tokenAPIRenderedTemplate{}, nil, tokenAPINotFound("模板不存在")
		}
		return tokenAPIRenderedTemplate{}, nil, internalError(a.logger, "token-api: load template for resolve", err)
	}
	var params []tokenAPIParam
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return tokenAPIRenderedTemplate{}, nil, internalError(a.logger, "token-api: decode template params", err)
	}
	secrets, apiErr := tokenAPIOpenSecrets(a, row.ID, row.Secrets)
	if apiErr != nil {
		return tokenAPIRenderedTemplate{}, nil, apiErr
	}
	values := make(map[string]string, len(row.Params)+len(secrets))
	for k, v := range row.Params {
		values[k] = v
	}
	for k, v := range secrets {
		values[k] = v
	}
	rendered, renderErr := tokenAPIRenderTemplate(params, body, values)
	if renderErr != nil {
		return tokenAPIRenderedTemplate{}, nil, renderErr
	}
	ref := &tokenAPITemplateRef{ID: *row.TemplateID, Name: *row.TemplateName, Version: *row.TemplateVer}
	return rendered, ref, nil
}

// tokenAPIResolveConfig returns only the client section of a code's rendered
// template (welcome/config pushes). A code without a template returns nil.
func (a *api) tokenAPIResolveConfig(ctx context.Context, row tokenAPICodeRow) (map[string]any, *tokenAPITemplateRef, *apierr.Error) {
	rendered, ref, apiErr := a.tokenAPIResolveTemplate(ctx, row)
	if apiErr != nil {
		return nil, nil, apiErr
	}
	if ref == nil {
		return nil, nil, nil
	}
	return rendered.Client, ref, nil
}

// tokenAPIUsageTarget resolves one code's API key and template server section
// for usage/service queries. server.APIKey wins, then client apiKey /
// magpieApiKey / an injected Authorization or x-api-key header.
type tokenAPIUsageTarget struct {
	APIKey string
	Server tokenAPIServerConfig
}

func (a *api) tokenAPICodeUsageTarget(ctx context.Context, codeID string) (tokenAPIUsageTarget, *apierr.Error) {
	row, err := a.tokenAPILoadCodeByID(ctx, codeID)
	if err != nil {
		return tokenAPIUsageTarget{}, internalError(a.logger, "token-api: load code for usage", err)
	}
	rendered, ref, apiErr := a.tokenAPIResolveTemplate(ctx, row)
	if apiErr != nil {
		return tokenAPIUsageTarget{}, apiErr
	}
	if ref == nil {
		return tokenAPIUsageTarget{}, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"该授权码尚未应用配置模板，无法查询用量").
			WithHint("请管理员在后台为授权码应用含 apiKey 参数的模板")
	}
	cfg := rendered.Client
	extract := func(obj map[string]any, key string) string {
		if raw, ok := obj[key]; ok {
			if value, ok := raw.(string); ok {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}
	apiKey := strings.TrimSpace(rendered.Server.APIKey)
	if apiKey == "" {
		apiKey = extract(cfg, "apiKey")
	}
	if apiKey == "" {
		apiKey = extract(cfg, "magpieApiKey")
	}
	if apiKey == "" {
		// Fall back to an Authorization / x-api-key header the template injects
		// into upstream requests (e.g. "Authorization": "Bearer {{apiKey}}").
		if rawHeaders, ok := cfg["injectHeaders"]; ok {
			if headers, ok := rawHeaders.(map[string]any); ok {
				for name, rawValue := range headers {
					value, ok := rawValue.(string)
					if !ok {
						continue
					}
					lower := strings.ToLower(strings.TrimSpace(name))
					if lower != "authorization" && lower != "x-api-key" {
						continue
					}
					value = strings.TrimSpace(value)
					if len(value) > 7 && strings.EqualFold(value[:7], "bearer ") {
						value = strings.TrimSpace(value[7:])
					}
					if value != "" {
						apiKey = value
						break
					}
				}
			}
		}
	}
	if apiKey == "" {
		return tokenAPIUsageTarget{}, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"模板未配置 apiKey：无法查询用量").
			WithHint("在模板 client/server 中配置 \"apiKey\": \"{{apiKey}}\" 并重新应用")
	}
	server := rendered.Server
	if strings.TrimSpace(server.URL) == "" {
		if inferred := tokenAPIServerConfigFromClient(cfg); inferred.URL != "" {
			// Legacy flat template: a hosted magpie.aiweb.xin template stays on
			// the global MAGPIE_* client; other origins (e.g. fde2e.aiweb.xin)
			// query their own gateway usage endpoint with the code's apiKey.
			if host := tokenAPIURLHost(inferred.URL); host != "magpie.aiweb.xin" {
				server.URL = inferred.URL
			}
		}
	}
	return tokenAPIUsageTarget{APIKey: apiKey, Server: server}, nil
}

func tokenAPIURLHost(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := parsed.Hostname()
	return strings.ToLower(strings.TrimSpace(host))
}

func (a *api) tokenAPICodeUsageKey(ctx context.Context, codeID string) (string, *apierr.Error) {
	target, apiErr := a.tokenAPICodeUsageTarget(ctx, codeID)
	if apiErr != nil {
		return "", apiErr
	}
	return target.APIKey, nil
}

// tokenAPIMagpieClientFor selects the Magpie client for a rendered server
// section. A server.url with a webKey uses the cookie-authenticated web
// client; a server.url without a webKey uses the bearer-authenticated gateway
// usage endpoint with the code's apiKey; no server.url falls back to the
// global MAGPIE_* client (legacy flat templates).
func (a *api) tokenAPIMagpieClientFor(server tokenAPIServerConfig) *magpie.Client {
	url := strings.TrimSpace(server.URL)
	webKey := strings.TrimSpace(server.WebKey)
	if url == "" {
		return a.cfg.Magpie
	}
	cacheKey := url + "\x00" + webKey
	a.tokenAPIMagpieMu.Lock()
	defer a.tokenAPIMagpieMu.Unlock()
	if a.tokenAPIMagpieClients == nil {
		a.tokenAPIMagpieClients = map[string]*magpie.Client{}
	}
	if client, ok := a.tokenAPIMagpieClients[cacheKey]; ok {
		return client
	}
	var client *magpie.Client
	if webKey == "" {
		client = magpie.NewGatewayOnly(url)
	} else {
		client = magpie.New(url, webKey)
	}
	a.tokenAPIMagpieClients[cacheKey] = client
	return client
}

// tokenAPIServerConfigFromClient infers a Magpie origin from a client config
// when a legacy flat template has no server section: it uses the first enabled
// route's serverName (or its host) with https.
func tokenAPIServerConfigFromClient(cfg map[string]any) tokenAPIServerConfig {
	rawRoutes, ok := cfg["routes"]
	if !ok {
		return tokenAPIServerConfig{}
	}
	routes, ok := rawRoutes.([]any)
	if !ok {
		return tokenAPIServerConfig{}
	}
	inspect := func(route map[string]any) string {
		if name, ok := route["serverName"].(string); ok {
			if host := strings.TrimSpace(name); host != "" {
				return "https://" + host
			}
		}
		if server, ok := route["server"].(string); ok {
			server = strings.TrimSpace(server)
			if host, port, err := net.SplitHostPort(server); err == nil && strings.TrimSpace(host) != "" {
				scheme := "https"
				if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() || strings.EqualFold(host, "localhost") {
					scheme = "http"
				}
				if port == "" || port == "443" {
					return scheme + "://" + strings.TrimSpace(host)
				}
				return scheme + "://" + strings.TrimSpace(host) + ":" + port
			}
		}
		return ""
	}
	// Prefer an enabled route; fall back to any route.
	for _, raw := range routes {
		route, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if enabled, ok := route["enabled"].(bool); ok && !enabled {
			continue
		}
		if url := inspect(route); url != "" {
			return tokenAPIServerConfig{URL: url}
		}
	}
	for _, raw := range routes {
		if route, ok := raw.(map[string]any); ok {
			if url := inspect(route); url != "" {
				return tokenAPIServerConfig{URL: url}
			}
		}
	}
	return tokenAPIServerConfig{}
}
