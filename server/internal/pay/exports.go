package pay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Minimal read-only exports shared by the independent pay gateway and the
// control plane. They decrypt sealed values without writing a "viewed" audit
// (by design only the control-plane view endpoint audits secret reads); the
// gateway authenticates the app cryptographically before calling them.

// APISecretRaw decrypts an app's API secret and returns the 32-byte HMAC key
// (the "pp_api_" prefix and base64url envelope are stripped).
func (s *Store) APISecretRaw(ctx context.Context, id string) ([]byte, error) {
	if !isUUID(id) {
		return nil, errNotFound("应用")
	}
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT sealed_api_secret FROM pay_apps WHERE id = $1::uuid`, id).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound("应用")
	}
	if err != nil {
		return nil, errInternal("读取应用密钥失败")
	}
	plain, err := open(s.key, sealed, aadApp(id, "api-secret"))
	if err != nil {
		return nil, err
	}
	return DecodeAPISecret(string(plain))
}

// DecodeAPISecret turns the display plaintext ("pp_api_" + base64url(32B))
// into the raw 32-byte HMAC secret.
func DecodeAPISecret(plaintext string) ([]byte, error) {
	v := strings.TrimSpace(plaintext)
	if !strings.HasPrefix(v, apiSecretPrefix) {
		return nil, errInvalid("API 密钥格式无效")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(v, apiSecretPrefix))
	if err != nil || len(raw) != secretRandomBytes {
		return nil, errInvalid("API 密钥格式无效")
	}
	return raw, nil
}

// EpayCredentials returns the app's epay pid and decrypted epay config map
// without auditing a secret view (gateway-internal use). The config is empty
// when the app has no sealed epay config.
func (s *Store) EpayCredentials(ctx context.Context, id string) (string, map[string]string, error) {
	if !isUUID(id) {
		return "", nil, errNotFound("应用")
	}
	var pid pgtype.Text
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT epay_pid, sealed_epay_config FROM pay_apps WHERE id = $1::uuid`, id).Scan(&pid, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, errNotFound("应用")
	}
	if err != nil {
		return "", nil, errInternal("读取易支付配置失败")
	}
	out := map[string]string{}
	if len(sealed) > 0 {
		plain, oerr := open(s.key, sealed, aadApp(id, "epay-config"))
		if oerr != nil {
			return "", nil, oerr
		}
		if jerr := json.Unmarshal(plain, &out); jerr != nil {
			return "", nil, errInternal("解析易支付配置失败")
		}
	}
	return textPtrValue(pid), out, nil
}

// GetAppByEpayPid looks up an app by its public epay merchant id (pid).
func (s *Store) GetAppByEpayPid(ctx context.Context, pid string) (App, error) {
	pid = strings.TrimSpace(pid)
	if pid == "" {
		return App{}, errNotFound("应用")
	}
	row := s.pool.QueryRow(ctx, `SELECT `+appColumns+` FROM pay_apps WHERE epay_pid = $1`, pid)
	app, err := scanApp(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, errNotFound("应用")
	}
	if err != nil {
		return App{}, errInternal("读取应用失败")
	}
	return app, nil
}

// ChannelCodePayload decrypts a channel config and returns the collection-code
// payload (the QR content shown on the checkout page). It never returns the
// private key material.
func (s *Store) ChannelCodePayload(ctx context.Context, channelID string) (string, error) {
	cfg, err := s.channelConfig(ctx, channelID)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(cfg.QRCodePayload), nil
}

// ChannelCodePayloadForAmount returns the per-amount collection-code payload
// for the order's payable amount when the channel configures amountQrCodes for
// it; otherwise it falls back to the default QRCodePayload.
func (s *Store) ChannelCodePayloadForAmount(ctx context.Context, channelID string, payableCents int64) (string, error) {
	cfg, err := s.channelConfig(ctx, channelID)
	if err != nil {
		return "", err
	}
	if payableCents > 0 && len(cfg.AmountQRCodes) > 0 {
		if payload := strings.TrimSpace(cfg.AmountQRCodes[strconv.FormatInt(payableCents, 10)]); payload != "" {
			return payload, nil
		}
	}
	return strings.TrimSpace(cfg.QRCodePayload), nil
}

// AccountAssignment is one app assigned to an account, including the public
// appid so /me can derive pay.app:<appid>:<role> capability summaries.
type AccountAssignment struct {
	AppID       string `json:"appId"`
	AppIDPublic string `json:"appid"`
	Name        string `json:"name"`
	Role        string `json:"role"`
}

// ListAccountAssignments lists the apps assigned to one account.
func (s *Store) ListAccountAssignments(ctx context.Context, accountID string) ([]AccountAssignment, error) {
	if !isUUID(accountID) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id::text, a.appid, a.name, aa.role
		  FROM pay_app_assignments aa
		  JOIN pay_apps a ON a.id = aa.app_id
		 WHERE aa.account_id = $1::uuid
		 ORDER BY a.created_at DESC, a.id DESC`, accountID)
	if err != nil {
		return nil, errInternal("读取应用分配失败")
	}
	defer rows.Close()
	out := make([]AccountAssignment, 0)
	for rows.Next() {
		var a AccountAssignment
		if err := rows.Scan(&a.AppID, &a.AppIDPublic, &a.Name, &a.Role); err != nil {
			return nil, errInternal("读取应用分配失败")
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取应用分配失败")
	}
	return out, nil
}

// DeliveryFilter filters the notification delivery listing.
type DeliveryFilter struct {
	AppID   *string
	EventID *string
	Status  *string
	Limit   int
}

// ListDeliveriesFilter lists deliveries with optional status filtering (the
// control plane notifications page needs status while ListDeliveries keeps its
// original app/event signature for the scheduler tests).
func (s *Store) ListDeliveriesFilter(ctx context.Context, filter DeliveryFilter) ([]Delivery, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := []string{"TRUE"}
	args := []any{}
	add := func(clause string, val any) {
		args = append(args, val)
		where = append(where, strings.ReplaceAll(clause, "?", "$"+itoa(len(args))))
	}
	if filter.AppID != nil && isUUID(*filter.AppID) {
		add("app_id = ?::uuid", *filter.AppID)
	}
	if filter.EventID != nil && isUUID(*filter.EventID) {
		add("event_id = ?::uuid", *filter.EventID)
	}
	if filter.Status != nil && strings.TrimSpace(*filter.Status) != "" {
		add("status = ?", strings.TrimSpace(*filter.Status))
	}
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, `SELECT `+deliveryColumns+` FROM pay_webhook_deliveries WHERE `+strings.Join(where, " AND ")+
		` ORDER BY created_at DESC, id DESC LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return nil, errInternal("读取通知投递失败")
	}
	defer rows.Close()
	out := make([]Delivery, 0)
	for rows.Next() {
		d, serr := scanDelivery(rows)
		if serr != nil {
			return nil, errInternal("读取通知投递失败")
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取通知投递失败")
	}
	return out, nil
}

// EventFilter filters the event listing.
type EventFilter struct {
	AppID   *string
	OrderID *string
	Limit   int
}

// ListEventsFilter lists events with an optional app filter (control plane
// events page).
func (s *Store) ListEventsFilter(ctx context.Context, filter EventFilter) ([]Event, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := []string{"TRUE"}
	args := []any{}
	add := func(clause string, val any) {
		args = append(args, val)
		where = append(where, strings.ReplaceAll(clause, "?", "$"+itoa(len(args))))
	}
	if filter.AppID != nil && isUUID(*filter.AppID) {
		add("e.app_id = ?::uuid", *filter.AppID)
	}
	if filter.OrderID != nil && isUUID(*filter.OrderID) {
		add("e.order_id = ?::uuid", *filter.OrderID)
	}
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, `
		SELECT e.id::text, e.app_id::text, e.order_id::text, e.event_type, e.order_version, e.payload::text, e.occurred_at,
		       o.payment_status, o.version
		  FROM pay_events e JOIN pay_orders o ON o.id = e.order_id
		 WHERE `+strings.Join(where, " AND ")+`
		 ORDER BY e.occurred_at DESC, e.id DESC LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return nil, errInternal("读取事件列表失败")
	}
	defer rows.Close()
	out := make([]Event, 0)
	for rows.Next() {
		var ev Event
		var payload, paymentStatus string
		var currentVersion int
		if err := rows.Scan(&ev.ID, &ev.AppID, &ev.OrderID, &ev.EventType, &ev.OrderVersion, &payload, &ev.OccurredAt,
			&paymentStatus, &currentVersion); err != nil {
			return nil, errInternal("读取事件列表失败")
		}
		ev.Payload = json.RawMessage(payload)
		ev.Revoked = eventRevoked(ev.EventType, ev.OrderVersion, currentVersion, paymentStatus)
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取事件列表失败")
	}
	return out, nil
}

// ScanChannelNow exposes the bounded synchronous channel scan for the public
// checkout "check" action (progress probe). Callers should rate-limit it.
func (s *Store) ScanChannelNow(ctx context.Context, channelID string) (int, error) {
	return s.scanChannelNow(ctx, channelID)
}

// Ping reports whether the underlying database pool is reachable (gateway
// /readyz probe).
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// CheckoutToken returns the existing sealed checkout bearer token for an
// order. Idempotent replays and EasyPay lookups reuse the same link; the token
// is never rotated on read (rotating would invalidate the link already shown
// to the buyer and any polling page).
func (s *Store) CheckoutToken(ctx context.Context, orderID string) (string, error) {
	if !isUUID(orderID) {
		return "", errNotFound("订单")
	}
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT sealed_checkout_token FROM pay_orders WHERE id = $1::uuid`, orderID).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotFound("订单")
	}
	if err != nil {
		return "", errInternal("读取收银台令牌失败")
	}
	if len(sealed) == 0 {
		// Pre-0048 row: no sealed token to recover; existing buyer link stays
		// valid via checkout_token_hash, callers omit the URL instead of 500.
		return "", nil
	}
	plain, oerr := open(s.key, sealed, aadOrderToken(orderID))
	if oerr != nil {
		return "", oerr
	}
	return string(plain), nil
}

// WebhookSigningSecret decrypts one webhook signing key for inbound webhook
// verification and returns the raw 32-byte HMAC secret plus the owning app row
// id. Retired keys past their grace window are refused; unknown or malformed
// key ids are not found. It never audits a secret view (verification only).
func (s *Store) WebhookSigningSecret(ctx context.Context, keyID string) ([]byte, string, error) {
	keyID = strings.TrimSpace(keyID)
	if !isUUID(keyID) {
		return nil, "", errNotFound("签名密钥")
	}
	var appID, status string
	var sealed []byte
	var expiresAt pgtype.Timestamptz
	err := s.pool.QueryRow(ctx, `
		SELECT app_id::text, sealed_secret, status, expires_at
		  FROM pay_webhook_signing_keys
		 WHERE key_id = $1::uuid`, keyID).Scan(&appID, &sealed, &status, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", errNotFound("签名密钥")
	}
	if err != nil {
		return nil, "", errInternal("读取签名密钥失败")
	}
	if status == "retired" && (!expiresAt.Valid || !expiresAt.Time.After(s.now())) {
		// A retired key must carry a grace expiry; missing expiry is treated
		// as expired rather than accepted forever.
		return nil, "", errNotFound("签名密钥")
	}
	secret, oerr := open(s.key, sealed, aadSigningKey(keyID))
	if oerr != nil {
		return nil, "", oerr
	}
	return secret, appID, nil
}

// ChannelAmountQRCodes returns the channel's unified per-amount collection
// code library (payable cents → validated payload). It never returns private
// key material; an empty map means no per-amount codes configured.
func (s *Store) ChannelAmountQRCodes(ctx context.Context, channelID string) (map[int64]string, error) {
	cfg, err := s.channelConfig(ctx, channelID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(cfg.AmountQRCodes))
	for key, payload := range cfg.AmountQRCodes {
		cents, perr := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
		if perr != nil || cents < 1 {
			continue
		}
		if v := strings.TrimSpace(payload); v != "" {
			out[cents] = v
		}
	}
	return out, nil
}

// AppEnabledChannelIDs lists the app's bound channels that are bound enabled
// and currently active, ordered deterministically.
func (s *Store) AppEnabledChannelIDs(ctx context.Context, appID string) ([]string, error) {
	if !isUUID(appID) {
		return nil, errNotFound("应用")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT ac.channel_id::text
		  FROM pay_app_channels ac
		  JOIN pay_channels c ON c.id = ac.channel_id
		 WHERE ac.app_id = $1::uuid AND ac.enabled = true AND c.status = 'active'
		 ORDER BY ac.created_at, ac.channel_id`, appID)
	if err != nil {
		return nil, errInternal("读取渠道绑定失败")
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, errInternal("读取渠道绑定失败")
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取渠道绑定失败")
	}
	return out, nil
}

// ChannelAmountBusy reports whether payableCents is unavailable now on the
// channel: an active slot exists or a released slot is still cooling down.
func (s *Store) ChannelAmountBusy(ctx context.Context, channelID string, payableCents int64, now time.Time) (bool, error) {
	if now.IsZero() {
		now = s.now()
	}
	var busy bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pay_payment_slots
			 WHERE channel_id = $1::uuid AND payable_cents = $2
			   AND (released_at IS NULL OR cooling_until > $3)
		)`, channelID, payableCents, now).Scan(&busy)
	if err != nil {
		return false, errInternal("读取金额槽位失败")
	}
	return busy, nil
}

// ChannelSlotForAmount reports the current occupancy of one payable amount on
// a channel: the active order holding it (if any) or the cooling-until time of
// its most recent release. busy is true when active or still cooling.
func (s *Store) ChannelSlotForAmount(ctx context.Context, channelID string, payableCents int64, now time.Time) (activeOrderID string, cooldownUntil time.Time, busy bool, err error) {
	if now.IsZero() {
		now = s.now()
	}
	var orderID string
	var releasedAt, cooling pgtype.Timestamptz
	qerr := s.pool.QueryRow(ctx, `
		SELECT order_id::text, released_at, cooling_until
		  FROM pay_payment_slots
		 WHERE channel_id = $1::uuid AND payable_cents = $2
		   AND (released_at IS NULL OR cooling_until > $3)
		 ORDER BY (released_at IS NULL) DESC, occupied_at DESC
		 LIMIT 1`, channelID, payableCents, now).Scan(&orderID, &releasedAt, &cooling)
	if errors.Is(qerr, pgx.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if qerr != nil {
		return "", time.Time{}, false, errInternal("读取金额槽位失败")
	}
	if !releasedAt.Valid {
		return orderID, time.Time{}, true, nil
	}
	if cooling.Valid && cooling.Time.After(now) {
		return "", cooling.Time, true, nil
	}
	return "", time.Time{}, false, nil
}

// ReleaseOrderSlotsImmediate clears the reuse cooldown on every released slot
// of orderID so the payable amount becomes immediately reusable (recharge
// queue: after a credit the amount's QR code returns to the pool right away).
func (s *Store) ReleaseOrderSlotsImmediate(ctx context.Context, orderID string) error {
	if !isUUID(orderID) {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE pay_payment_slots
		   SET cooling_until = released_at
		 WHERE order_id = $1::uuid AND released_at IS NOT NULL AND cooling_until > released_at`, orderID); err != nil {
		return errInternal("释放金额槽位冷却失败")
	}
	return nil
}

// PayOrderExpiresAt returns the expires_at of a pay order (used by the
// recharge queue to estimate when a busy amount becomes free).
func (s *Store) PayOrderExpiresAt(ctx context.Context, orderID string) (time.Time, error) {
	if !isUUID(orderID) {
		return time.Time{}, errNotFound("订单")
	}
	var expires time.Time
	if err := s.pool.QueryRow(ctx, `SELECT expires_at FROM pay_orders WHERE id = $1::uuid`, orderID).Scan(&expires); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return time.Time{}, errNotFound("订单")
		}
		return time.Time{}, errInternal("读取订单失败")
	}
	return expires, nil
}
