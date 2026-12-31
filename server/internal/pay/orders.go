package pay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	kitamount "github.com/jixoai/pay-kit/amount"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

const (
	PaymentStatusUnpaid    = "UNPAID"
	PaymentStatusConfirmed = "CONFIRMED"
	PaymentStatusDisputed  = "DISPUTED"

	CheckoutStatusOpen    = "OPEN"
	CheckoutStatusExpired = "EXPIRED"
	CheckoutStatusClosed  = "CLOSED"

	BasisNone     = "NONE"
	BasisInferred = "INFERRED"
	BasisManual   = "MANUAL"
)

// Order is the projection of a pay_orders row.
type Order struct {
	ID              string          `json:"id"`
	AppID           string          `json:"appId"`
	ChannelID       string          `json:"channelId"`
	ChannelKind     string          `json:"channelKind"`
	MerchantOrderNo string          `json:"merchantOrderNo"`
	IdempotencyKey  *string         `json:"idempotencyKey,omitempty"`
	RequestedCents  int64           `json:"requestedCents"`
	PayableCents    int64           `json:"payableCents"`
	ReceivedCents   *int64          `json:"receivedCents,omitempty"`
	PaymentStatus   string          `json:"paymentStatus"`
	CheckoutStatus  string          `json:"checkoutStatus"`
	Basis           string          `json:"basis"`
	Version         int             `json:"version"`
	CreatedAt       time.Time       `json:"createdAt"`
	ExpiresAt       time.Time       `json:"expiresAt"`
	ClosedAt        *time.Time      `json:"closedAt,omitempty"`
	PaidAt          *time.Time      `json:"paidAt,omitempty"`
	ConfirmedAt     *time.Time      `json:"confirmedAt,omitempty"`
	ProductName     *string         `json:"productName,omitempty"`
	Note            *string         `json:"note,omitempty"`
	NotifyURL       *string         `json:"notifyUrl,omitempty"`
	ReturnURL       *string         `json:"returnUrl,omitempty"`
	Metadata        json.RawMessage `json:"metadata"`
}

// OrderCreated is returned by CreateOrder, including idempotent replays: the
// same checkout link is returned on replay so the buyer's link stays valid
// (the token is stored sealed; the lookup column keeps only its sha256 hash).
type OrderCreated struct {
	Order         Order  `json:"order"`
	CheckoutToken string `json:"checkoutToken"`
}

// OrderCreateInput describes a new order.
type OrderCreateInput struct {
	// AppRowID is the pay_apps.id (control plane). Gateway resolves appid→row first.
	AppRowID        string
	MerchantOrderNo string
	IdempotencyKey  *string
	RequestedCents  int64
	ProductName     *string
	Note            *string
	NotifyURL       *string
	ReturnURL       *string
	Metadata        json.RawMessage
	// NotifyFormat is fixed by the creating surface: ""/"webhook" for the
	// native API (perpay:webhook:v1), "epay_v1"/"epay_v2" for EasyPay orders.
	// It is stored on the order so delivery never trusts client metadata.
	NotifyFormat     string
	ChannelID        *string // optional explicit channel (must be bound + active)
	ExpiresInSeconds *int
	// ExactPayableCents, when non-nil, skips tail allocation and reserves this
	// exact payable amount on ChannelID (which must be set). Product QR-pool
	// orders use it: the caller already picked an amount mapped to a QR code.
	// Valid range is RequestedCents ± MaxTailSlot cents and >= 1.
	ExactPayableCents *int64
}

// OrderFilter filters ListOrders.
type OrderFilter struct {
	AppID          *string
	ChannelID      *string
	PaymentStatus  *string
	CheckoutStatus *string
	Limit          int
	Offset         int
}

const orderColumns = `id::text, app_id::text, channel_id::text, channel_kind, merchant_order_no, idempotency_key,
	requested_cents, payable_cents, received_cents, payment_status, checkout_status, basis, version,
	created_at, expires_at, closed_at, paid_at, confirmed_at, product_name, note, notify_url, return_url,
	metadata::text`

func scanOrder(row pgx.Row) (Order, error) {
	var o Order
	var idemKey, productName, note, notifyURL, returnURL pgtype.Text
	var received pgtype.Int8
	var closedAt, paidAt, confirmedAt pgtype.Timestamptz
	var metaRaw string
	if err := row.Scan(&o.ID, &o.AppID, &o.ChannelID, &o.ChannelKind, &o.MerchantOrderNo, &idemKey,
		&o.RequestedCents, &o.PayableCents, &received, &o.PaymentStatus, &o.CheckoutStatus, &o.Basis, &o.Version,
		&o.CreatedAt, &o.ExpiresAt, &closedAt, &paidAt, &confirmedAt, &productName, &note, &notifyURL, &returnURL,
		&metaRaw); err != nil {
		return Order{}, err
	}
	o.IdempotencyKey = textPtr(idemKey)
	o.ReceivedCents = int64Ptr(received)
	o.ClosedAt = tsPtr(closedAt)
	o.PaidAt = tsPtr(paidAt)
	o.ConfirmedAt = tsPtr(confirmedAt)
	o.ProductName = textPtr(productName)
	o.Note = textPtr(note)
	o.NotifyURL = textPtr(notifyURL)
	o.ReturnURL = textPtr(returnURL)
	if metaRaw != "" {
		o.Metadata = json.RawMessage(metaRaw)
	} else {
		o.Metadata = json.RawMessage(`{}`)
	}
	return o, nil
}

// validateCallbackURL enforces the SSRF / origin rules for order-level URLs:
// https (or localhost in development), and same host as the app origin.
func (s *Store) validateCallbackURL(raw, origin, settingName string) (string, error) {
	v := strings.TrimRight(strings.TrimSpace(raw), "/")
	if v == "" {
		return "", nil
	}
	if !isValidOriginURL(v) {
		return "", newError(CodeWebhookTargetInvalid, 422, "回调地址无效")
	}
	u, err := url.Parse(v)
	if err != nil {
		return "", newError(CodeWebhookTargetInvalid, 422, "回调地址无效")
	}
	if !(s.AllowLocalhostCallbacks && isLocalhostOrigin(v)) && u.Scheme != "https" {
		return "", newError(CodeWebhookTargetInvalid, 422, "回调地址必须使用 https")
	}
	if strings.TrimSpace(origin) == "" {
		return "", newError(CodeWebhookTargetInvalid, 422, "应用未配置"+settingName+"域")
	}
	ou, err := url.Parse(origin)
	if err != nil || !strings.EqualFold(ou.Host, u.Host) {
		return "", newError(CodeWebhookTargetInvalid, 422, "回调地址必须与"+settingName+"域同主机")
	}
	return v, nil
}

func isValidOriginURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	return true
}

func isLocalhostOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// computeOrderFingerprint hashes the canonical order payload for idempotency.
func computeOrderFingerprint(in OrderCreateInput, canonicalMeta string) string {
	key := in.IdempotencyKey
	idem := ""
	if key != nil {
		idem = *key
	}
	exact := ""
	if in.ExactPayableCents != nil {
		exact = int64Text(*in.ExactPayableCents)
	}
	parts := []string{
		in.AppRowID,
		in.MerchantOrderNo,
		idem,
		int64Text(in.RequestedCents),
		derefString(in.ProductName),
		derefString(in.Note),
		derefString(in.NotifyURL),
		derefString(in.ReturnURL),
		canonicalMeta,
		derefString(in.ChannelID),
		exact,
	}
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hexString(h.Sum(nil))
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func int64Text(n int64) string {
	return strings.TrimSpace(jsonNumberString(n))
}

func jsonNumberString(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func hexString(b []byte) string {
	const hex = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = hex[v>>4]
		out[i*2+1] = hex[v&0x0f]
	}
	return string(out)
}

type candidateBinding struct {
	channelID string
	mode      kitamount.Mode
	weight    int64
}

// CreateOrder creates an order, allocating a tail slot on a bound channel.
// Idempotency: same (app_id, idempotency_key) + same fingerprint returns the
// original order; a different fingerprint is a 409 pay_idempotency_conflict.
func (s *Store) CreateOrder(ctx context.Context, in OrderCreateInput, actor Actor) (OrderCreated, bool, error) {
	if strings.TrimSpace(in.AppRowID) == "" || !isUUID(in.AppRowID) {
		return OrderCreated{}, false, errNotFound("应用")
	}
	in.MerchantOrderNo = strings.TrimSpace(in.MerchantOrderNo)
	if n := utf8.RuneCountInString(in.MerchantOrderNo); n < 1 || n > 128 {
		return OrderCreated{}, false, errInvalid("商户订单号长度需为 1~128 字")
	}
	if in.IdempotencyKey != nil {
		k := strings.TrimSpace(*in.IdempotencyKey)
		if k == "" {
			in.IdempotencyKey = nil
		} else if utf8.RuneCountInString(k) > 128 {
			return OrderCreated{}, false, errInvalid("幂等键过长")
		} else {
			in.IdempotencyKey = &k
		}
	}
	if err := kitamount.ValidateCents(in.RequestedCents); err != nil {
		return OrderCreated{}, false, errInvalid("订单金额无效")
	}
	if in.ExactPayableCents != nil {
		exact := *in.ExactPayableCents
		if in.ChannelID == nil || strings.TrimSpace(*in.ChannelID) == "" {
			return OrderCreated{}, false, errInvalid("指定应付金额时必须显式指定渠道")
		}
		if exact < 1 || exact < in.RequestedCents-int64(kitamount.MaxTailSlot) || exact > in.RequestedCents+int64(kitamount.MaxTailSlot) {
			return OrderCreated{}, false, errInvalid("指定应付金额超出尾数范围")
		}
	}
	canonicalMeta, err := canonicalJSON(in.Metadata)
	if err != nil {
		return OrderCreated{}, false, errInvalid("订单元数据无效")
	}
	if canonicalMeta == "" {
		canonicalMeta = "{}"
	}
	notifyFormat := strings.TrimSpace(in.NotifyFormat)
	switch notifyFormat {
	case "":
		notifyFormat = NotifyFormatWebhook
	case NotifyFormatWebhook, NotifyFormatEpayV1, NotifyFormatEpayV2:
	default:
		return OrderCreated{}, false, errInvalid("通知格式无效")
	}
	fp := computeOrderFingerprint(in, canonicalMeta)

	var created OrderCreated
	var replay bool
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var appStatus, appOwner string
		var notifOrigin, returnOrigin pgtype.Text
		err := tx.QueryRow(ctx, `
			SELECT status, owner_account_id::text, notification_origin, return_origin
			  FROM pay_apps WHERE id = $1::uuid`, in.AppRowID).Scan(&appStatus, &appOwner, &notifOrigin, &returnOrigin)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("应用")
		}
		if err != nil {
			return errInternal("读取应用失败")
		}
		if appStatus != AppStatusActive {
			return newError(CodeSitePaused, 503, "应用已暂停接单")
		}

		// Idempotency replay check (before validation that depends on mutable state).
		if in.IdempotencyKey != nil {
			row := tx.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE app_id = $1::uuid AND idempotency_key = $2`, in.AppRowID, *in.IdempotencyKey)
			existing, existingFP, err := scanOrderWithFingerprint(row)
			if err == nil {
				if existingFP == fp {
					token, terr := s.checkoutTokenTx(ctx, tx, existing.ID)
					if terr != nil {
						return terr
					}
					created = OrderCreated{Order: existing, CheckoutToken: token}
					replay = true
					return nil
				}
				return errConflict(CodeIdempotencyConflict, "幂等键已用于不同载荷")
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return errInternal("读取幂等订单失败")
			}
		}

		// merchant_order_no conflict check (different idempotency key or none).
		var existingFingerprint string
		err = tx.QueryRow(ctx, `SELECT request_fingerprint FROM pay_orders WHERE app_id = $1::uuid AND merchant_order_no = $2`, in.AppRowID, in.MerchantOrderNo).Scan(&existingFingerprint)
		if err == nil {
			// Same merchant_order_no with same payload is also a replay.
			if existingFingerprint == fp {
				row := tx.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE app_id = $1::uuid AND merchant_order_no = $2`, in.AppRowID, in.MerchantOrderNo)
				existing, _, serr := scanOrderWithFingerprint(row)
				if serr != nil {
					return errInternal("读取订单失败")
				}
				token, terr := s.checkoutTokenTx(ctx, tx, existing.ID)
				if terr != nil {
					return terr
				}
				created = OrderCreated{Order: existing, CheckoutToken: token}
				replay = true
				return nil
			}
			return errConflict(CodeMerchantOrderNoConflict, "商户订单号已存在")
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return errInternal("读取商户订单号失败")
		}

		// Validate callback URLs against app origins.
		var notifyURL, returnURL *string
		if in.NotifyURL != nil && strings.TrimSpace(*in.NotifyURL) != "" {
			v, verr := s.validateCallbackURL(*in.NotifyURL, textPtrValue(notifOrigin), "通知")
			if verr != nil {
				return verr
			}
			notifyURL = &v
		}
		if in.ReturnURL != nil && strings.TrimSpace(*in.ReturnURL) != "" {
			v, verr := s.validateCallbackURL(*in.ReturnURL, textPtrValue(returnOrigin), "回跳")
			if verr != nil {
				return verr
			}
			returnURL = &v
		}

		// Determine candidate channels: explicit channel or app bindings.
		candidates, err := s.orderChannelCandidatesTx(ctx, tx, in.AppRowID, in.ChannelID)
		if err != nil {
			return err
		}
		if len(candidates) == 0 {
			return newError(CodeChannelUnavailable, 422, "应用未绑定可用渠道")
		}

		now := s.now()
		ttl := s.OrderTTL
		if in.ExpiresInSeconds != nil && *in.ExpiresInSeconds > 0 {
			ttl = time.Duration(*in.ExpiresInSeconds) * time.Second
		}
		expiresAt := now.Add(ttl)
		orderID, err := NewID()
		if err != nil {
			return errInternal("生成订单 ID 失败")
		}
		token, tokenHash, err := generateCheckoutToken()
		if err != nil {
			return errInternal("生成收银台令牌失败")
		}
		sealedToken, err := seal(s.key, []byte(token), aadOrderToken(orderID))
		if err != nil {
			return errInternal("加密收银台令牌失败")
		}

		// Pick a channel (kit selection) that has a free tail slot. Each
		// candidate channel row is locked FOR UPDATE so concurrent order
		// creation on the same channel serialises; the partial unique index
		// pay_payment_slots_active_uq is the hard backstop.
		tried := make(map[string]bool)
		var chosenChannel, chosenKind string
		var probeErr error
		for len(tried) < len(candidates) && chosenChannel == "" {
			remaining := make([]candidateBinding, 0, len(candidates))
			for _, c := range candidates {
				if !tried[c.channelID] {
					remaining = append(remaining, c)
				}
			}
			if len(remaining) == 0 {
				break
			}
			selected, selErr := selectBinding(remaining)
			if selErr != nil {
				return newError(CodeChannelUnavailable, 422, "没有可用的交易渠道")
			}
			tried[selected.channelID] = true
			var kind string
			if err := tx.QueryRow(ctx, `
				SELECT kind FROM pay_channels
				 WHERE id = $1::uuid AND status = 'active'
				 FOR UPDATE`, selected.channelID).Scan(&kind); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				}
				return errInternal("读取渠道失败")
			}
			// Probe slot availability under the channel lock (exact-payable
			// orders check their specific amount in allocateExactSlotTx).
			if in.ExactPayableCents == nil {
				if perr := s.probeSlotTx(ctx, tx, selected.channelID, in.RequestedCents, now); perr != nil {
					probeErr = perr
					if IsCode(perr, CodeSlotsExhausted) {
						continue
					}
					return perr
				}
			}
			chosenChannel, chosenKind = selected.channelID, kind
		}
		if chosenChannel == "" {
			if probeErr != nil {
				return probeErr
			}
			return newError(CodeSlotsExhausted, 503, "应付金额槽位已耗尽，请稍后重试")
		}

		var productName, note *string
		if in.ProductName != nil {
			v := truncateRunes(strings.TrimSpace(*in.ProductName), 200)
			productName = &v
		}
		if in.Note != nil {
			v := truncateRunes(strings.TrimSpace(*in.Note), 1000)
			note = &v
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO pay_orders (
				id, app_id, channel_id, channel_kind, merchant_order_no, idempotency_key,
				requested_cents, payable_cents, payment_status, checkout_status, basis, version,
				created_at, expires_at, product_name, note, notify_url, return_url,
				checkout_token_hash, sealed_checkout_token, request_fingerprint, metadata, notify_format
			) VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $7, 'UNPAID', 'OPEN', 'NONE', 0,
			          $8, $9, $10, $11, $12, $13, $14, $15, $16, $17::jsonb, $18)`,
			orderID, in.AppRowID, chosenChannel, chosenKind, in.MerchantOrderNo, in.IdempotencyKey,
			in.RequestedCents, now, expiresAt, productName, note, notifyURL, returnURL,
			tokenHash, sealedToken, fp, canonicalMeta, notifyFormat); err != nil {
			return err
		}
		var allocation allocationResult
		var allocErr error
		if in.ExactPayableCents != nil {
			allocation, allocErr = s.allocateExactSlotTx(ctx, tx, chosenChannel, *in.ExactPayableCents, orderID, now)
		} else {
			allocation, allocErr = s.allocateSlotTx(ctx, tx, chosenChannel, in.RequestedCents, orderID, now)
		}
		if allocErr != nil {
			return allocErr
		}
		row := tx.QueryRow(ctx, `
			UPDATE pay_orders SET payable_cents = $2 WHERE id = $1::uuid RETURNING `+orderColumns,
			orderID, allocation.PayableCents)
		order, err := scanOrder(row)
		if err != nil {
			return err
		}
		_ = appOwner
		if err := s.auditTx(ctx, tx, actor, "pay.order.created", "创建交易订单", "pay_order", order.ID, audit.SeverityInfo, map[string]any{
			"orderId": order.ID, "appId": order.AppID, "channelId": order.ChannelID,
			"merchantOrderNo": order.MerchantOrderNo, "requestedCents": order.RequestedCents,
			"payableCents": order.PayableCents,
		}); err != nil {
			return err
		}
		created = OrderCreated{Order: order, CheckoutToken: token}
		return nil
	})
	if txErr != nil {
		if isUniqueViolation(txErr) {
			// Concurrent duplicate: re-resolve idempotency / merchant no.
			if in.IdempotencyKey != nil {
				row := s.pool.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE app_id = $1::uuid AND idempotency_key = $2`, in.AppRowID, *in.IdempotencyKey)
				existing, existingFP, err := scanOrderWithFingerprint(row)
				if err == nil {
					if existingFP == fp {
						token, terr := s.checkoutTokenForOrder(ctx, existing.ID)
						if terr != nil {
							return OrderCreated{}, false, terr
						}
						return OrderCreated{Order: existing, CheckoutToken: token}, true, nil
					}
					return OrderCreated{}, false, errConflict(CodeIdempotencyConflict, "幂等键已用于不同载荷")
				}
			}
			row := s.pool.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE app_id = $1::uuid AND merchant_order_no = $2`, in.AppRowID, in.MerchantOrderNo)
			if _, _, err := scanOrderWithFingerprint(row); err == nil {
				return OrderCreated{}, false, errConflict(CodeMerchantOrderNoConflict, "商户订单号已存在")
			}
			return OrderCreated{}, false, errConflict(CodeConflict, "订单并发冲突")
		}
		return OrderCreated{}, false, txErr
	}
	return created, replay, nil
}

func textPtrValue(v pgtype.Text) string {
	if !v.Valid {
		return ""
	}
	return v.String
}

func selectBinding(candidates []candidateBinding) (candidateBinding, error) {
	mode := candidates[0].mode
	if mode == "" {
		mode = kitamount.ModeFixed
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	weights := make([]kitamount.ChannelWeight, 0, len(candidates))
	for _, c := range candidates {
		w := c.weight
		if w <= 0 {
			w = 1
		}
		if mode == kitamount.ModeRandom {
			w = 1
		}
		weights = append(weights, kitamount.ChannelWeight{Code: c.channelID, Weight: w})
	}
	selected, err := kitamount.SelectChannel(mode, weights, cryptoRandSource{})
	if err != nil {
		return candidateBinding{}, err
	}
	for _, c := range candidates {
		if c.channelID == selected.Code {
			return c, nil
		}
	}
	return candidateBinding{}, errInvalid("渠道选择失败")
}

type cryptoRandSource struct{}

func (cryptoRandSource) Int63n(n int64) (int64, error) {
	if n <= 0 {
		return 0, errors.New("invalid bound")
	}
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return 0, err
	}
	var v uint64
	for _, b := range buf {
		v = (v << 8) | uint64(b)
	}
	return int64(v % uint64(n)), nil
}

// orderChannelCandidatesTx resolves enabled bindings (or an explicit channel)
// to selectable channels. Explicit channels must be bound+enabled+active.
func (s *Store) orderChannelCandidatesTx(ctx context.Context, tx pgx.Tx, appID string, explicitChannelID *string) ([]candidateBinding, error) {
	if explicitChannelID != nil && strings.TrimSpace(*explicitChannelID) != "" {
		id := strings.TrimSpace(*explicitChannelID)
		if !isUUID(id) {
			return nil, errNotFound("渠道")
		}
		var mode string
		var weight int
		var enabled bool
		var status string
		err := tx.QueryRow(ctx, `
			SELECT ac.mode, ac.weight, ac.enabled, c.status
			  FROM pay_app_channels ac
			  JOIN pay_channels c ON c.id = ac.channel_id
			 WHERE ac.app_id = $1::uuid AND ac.channel_id = $2::uuid`, appID, id).Scan(&mode, &weight, &enabled, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, newError(CodeChannelUnavailable, 422, "渠道未绑定到应用")
		}
		if err != nil {
			return nil, errInternal("读取渠道绑定失败")
		}
		if !enabled || status != ChannelStatusActive {
			return nil, newError(CodeChannelUnavailable, 422, "渠道不可用")
		}
		return []candidateBinding{{channelID: id, mode: kitamount.Mode(mode), weight: int64(weight)}}, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT ac.channel_id::text, ac.mode, ac.weight
		  FROM pay_app_channels ac
		  JOIN pay_channels c ON c.id = ac.channel_id
		 WHERE ac.app_id = $1::uuid AND ac.enabled = true AND c.status = 'active'
		 ORDER BY ac.created_at, ac.channel_id`, appID)
	if err != nil {
		return nil, errInternal("读取渠道绑定失败")
	}
	defer rows.Close()
	out := make([]candidateBinding, 0)
	for rows.Next() {
		var b candidateBinding
		var mode string
		var weight int
		if err := rows.Scan(&b.channelID, &mode, &weight); err != nil {
			return nil, errInternal("读取渠道绑定失败")
		}
		b.mode = kitamount.Mode(mode)
		b.weight = int64(weight)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取渠道绑定失败")
	}
	return out, nil
}

const orderSelectColumns = `id::text, app_id::text, channel_id::text, channel_kind, merchant_order_no, idempotency_key,
	requested_cents, payable_cents, received_cents, payment_status, checkout_status, basis, version,
	created_at, expires_at, closed_at, paid_at, confirmed_at, product_name, note, notify_url, return_url,
	metadata::text, request_fingerprint`

func scanOrderWithFingerprint(row pgx.Row) (Order, string, error) {
	var o Order
	var idemKey, productName, note, notifyURL, returnURL pgtype.Text
	var received pgtype.Int8
	var closedAt, paidAt, confirmedAt pgtype.Timestamptz
	var metaRaw, fp string
	if err := row.Scan(&o.ID, &o.AppID, &o.ChannelID, &o.ChannelKind, &o.MerchantOrderNo, &idemKey,
		&o.RequestedCents, &o.PayableCents, &received, &o.PaymentStatus, &o.CheckoutStatus, &o.Basis, &o.Version,
		&o.CreatedAt, &o.ExpiresAt, &closedAt, &paidAt, &confirmedAt, &productName, &note, &notifyURL, &returnURL,
		&metaRaw, &fp); err != nil {
		return Order{}, "", err
	}
	o.IdempotencyKey = textPtr(idemKey)
	o.ReceivedCents = int64Ptr(received)
	o.ClosedAt = tsPtr(closedAt)
	o.PaidAt = tsPtr(paidAt)
	o.ConfirmedAt = tsPtr(confirmedAt)
	o.ProductName = textPtr(productName)
	o.Note = textPtr(note)
	o.NotifyURL = textPtr(notifyURL)
	o.ReturnURL = textPtr(returnURL)
	o.Metadata = json.RawMessage(`{}`)
	if metaRaw != "" {
		o.Metadata = json.RawMessage(metaRaw)
	}
	return o, fp, nil
}

// GetOrder reads an order by id.
func (s *Store) GetOrder(ctx context.Context, id string) (Order, error) {
	if !isUUID(id) {
		return Order{}, errNotFound("订单")
	}
	order, _, err := scanOrderWithFingerprint(s.pool.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, errNotFound("订单")
	}
	if err != nil {
		return Order{}, errInternal("读取订单失败")
	}
	return order, nil
}

// GetOrderByMerchantNo reads an order by (app row id, merchant_order_no).
func (s *Store) GetOrderByMerchantNo(ctx context.Context, appRowID, merchantOrderNo string) (Order, error) {
	if !isUUID(appRowID) || strings.TrimSpace(merchantOrderNo) == "" {
		return Order{}, errNotFound("订单")
	}
	order, _, err := scanOrderWithFingerprint(s.pool.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE app_id = $1::uuid AND merchant_order_no = $2`, appRowID, merchantOrderNo))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, errNotFound("订单")
	}
	if err != nil {
		return Order{}, errInternal("读取订单失败")
	}
	return order, nil
}

// GetOrderByCheckoutTokenHash resolves the order by sha256(token).
func (s *Store) GetOrderByCheckoutTokenHash(ctx context.Context, tokenHash string) (Order, error) {
	if !isHex64(tokenHash) {
		return Order{}, errNotFound("订单")
	}
	order, _, err := scanOrderWithFingerprint(s.pool.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE checkout_token_hash = $1`, tokenHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, errNotFound("订单")
	}
	if err != nil {
		return Order{}, errInternal("读取订单失败")
	}
	return order, nil
}

// GetOrderByCheckoutToken resolves the order by the raw checkout token.
func (s *Store) GetOrderByCheckoutToken(ctx context.Context, token string) (Order, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return Order{}, errNotFound("订单")
	}
	return s.GetOrderByCheckoutTokenHash(ctx, sha256Hex([]byte(token)))
}

// checkoutTokenTx decrypts the sealed checkout token of an order inside tx.
func (s *Store) checkoutTokenTx(ctx context.Context, tx pgx.Tx, orderID string) (string, error) {
	var sealed []byte
	err := tx.QueryRow(ctx, `SELECT sealed_checkout_token FROM pay_orders WHERE id = $1::uuid`, orderID).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotFound("订单")
	}
	if err != nil {
		return "", errInternal("读取收银台令牌失败")
	}
	if len(sealed) == 0 {
		// Pre-0048 row (no sealed token): the original buyer link still works
		// through checkout_token_hash; replays simply omit the checkout URL.
		return "", nil
	}
	plain, oerr := open(s.key, sealed, aadOrderToken(orderID))
	if oerr != nil {
		return "", oerr
	}
	return string(plain), nil
}

// checkoutTokenForOrder decrypts the sealed checkout token via the pool.
func (s *Store) checkoutTokenForOrder(ctx context.Context, orderID string) (string, error) {
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT sealed_checkout_token FROM pay_orders WHERE id = $1::uuid`, orderID).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotFound("订单")
	}
	if err != nil {
		return "", errInternal("读取收银台令牌失败")
	}
	if len(sealed) == 0 {
		return "", nil
	}
	plain, oerr := open(s.key, sealed, aadOrderToken(orderID))
	if oerr != nil {
		return "", oerr
	}
	return string(plain), nil
}

// ListOrders lists orders with optional filters.
func (s *Store) ListOrders(ctx context.Context, filter OrderFilter) ([]Order, error) {
	where := []string{"TRUE"}
	args := []any{}
	add := func(clause string, val any) {
		args = append(args, val)
		where = append(where, strings.ReplaceAll(clause, "?", "$"+itoa(len(args))))
	}
	if filter.AppID != nil && isUUID(*filter.AppID) {
		add("app_id = ?::uuid", *filter.AppID)
	}
	if filter.ChannelID != nil && isUUID(*filter.ChannelID) {
		add("channel_id = ?::uuid", *filter.ChannelID)
	}
	if filter.PaymentStatus != nil && *filter.PaymentStatus != "" {
		add("payment_status = ?", *filter.PaymentStatus)
	}
	if filter.CheckoutStatus != nil && *filter.CheckoutStatus != "" {
		add("checkout_status = ?", *filter.CheckoutStatus)
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	query := `SELECT ` + orderSelectColumns + ` FROM pay_orders WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY created_at DESC, id DESC LIMIT $` + itoa(len(args)-1) + ` OFFSET $` + itoa(len(args))
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, errInternal("读取订单列表失败")
	}
	defer rows.Close()
	out := make([]Order, 0)
	for rows.Next() {
		order, _, serr := scanOrderWithFingerprint(rows)
		if serr != nil {
			return nil, errInternal("读取订单列表失败")
		}
		out = append(out, order)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取订单列表失败")
	}
	return out, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// CloseOrder closes an OPEN/UNPAID order. CONFIRMED/DISPUTED orders cannot be
// closed (409 pay_reconcile_conflict) and non-OPEN checkout statuses conflict.
func (s *Store) CloseOrder(ctx context.Context, id string, actor Actor) (Order, error) {
	if !isUUID(id) {
		return Order{}, errNotFound("订单")
	}
	var out Order
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		order, _, err := scanOrderWithFingerprint(tx.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("订单")
		}
		if err != nil {
			return errInternal("读取订单失败")
		}
		if order.PaymentStatus != PaymentStatusUnpaid || order.CheckoutStatus != CheckoutStatusOpen {
			return errConflict(CodeReconcileConflict, "订单当前状态不可关单")
		}
		now := s.now()
		if err := s.releaseOrderSlotsTx(ctx, tx, id, now); err != nil {
			return err
		}
		row := tx.QueryRow(ctx, `UPDATE pay_orders SET checkout_status = 'CLOSED', closed_at = $2 WHERE id = $1::uuid RETURNING `+orderColumns, id, now)
		updated, err := scanOrder(row)
		if err != nil {
			return errInternal("关闭订单失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.order.closed", "关闭订单", "pay_order", id, audit.SeverityInfo, map[string]any{
			"orderId": id, "appId": order.AppID, "merchantOrderNo": order.MerchantOrderNo, "payableCents": order.PayableCents,
		}); err != nil {
			return err
		}
		out = updated
		return nil
	})
	if txErr != nil {
		if IsCode(txErr, CodeReconcileConflict) {
			s.recordFailureAudit(ctx, actor, "pay.order.closed", "关单失败", "pay_order", id, map[string]any{"orderId": id, "reason": CodeReconcileConflict})
		}
		return Order{}, txErr
	}
	return out, nil
}

// CloseOrderImmediate closes an OPEN/UNPAID order and releases its slots with
// zero cooldown so the payable amount is immediately reusable (recharge queue
// cancel / recycle / expiry). It is idempotent for already closed or expired
// orders (returns the order unchanged). CONFIRMED/DISPUTED orders conflict.
func (s *Store) CloseOrderImmediate(ctx context.Context, id string, actor Actor, reason string) (Order, error) {
	if !isUUID(id) {
		return Order{}, errNotFound("订单")
	}
	var out Order
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		order, _, err := scanOrderWithFingerprint(tx.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("订单")
		}
		if err != nil {
			return errInternal("读取订单失败")
		}
		if order.PaymentStatus != PaymentStatusUnpaid {
			return errConflict(CodeReconcileConflict, "订单已确认或争议中，不可关闭")
		}
		now := s.now()
		if order.CheckoutStatus != CheckoutStatusOpen {
			// Already closed/expired: still clear any remaining cooldown so the
			// amount is immediately reusable (recharge queue semantics).
			if err := s.releaseOrderSlotsZeroCooldownTx(ctx, tx, id, now); err != nil {
				return err
			}
			out = order
			return nil
		}
		if err := s.releaseOrderSlotsZeroCooldownTx(ctx, tx, id, now); err != nil {
			return err
		}
		row := tx.QueryRow(ctx, `UPDATE pay_orders SET checkout_status = 'CLOSED', closed_at = $2 WHERE id = $1::uuid RETURNING `+orderColumns, id, now)
		updated, err := scanOrder(row)
		if err != nil {
			return errInternal("关闭订单失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.order.closed", "立即关单并释放金额", "pay_order", id, audit.SeverityInfo, map[string]any{
			"orderId": id, "appId": order.AppID, "merchantOrderNo": order.MerchantOrderNo, "payableCents": order.PayableCents, "closeReason": reason,
		}); err != nil {
			return err
		}
		out = updated
		return nil
	})
	if txErr != nil {
		if IsCode(txErr, CodeReconcileConflict) {
			s.recordFailureAudit(ctx, actor, "pay.order.closed", "关单失败", "pay_order", id, map[string]any{"orderId": id, "reason": CodeReconcileConflict})
		}
		return Order{}, txErr
	}
	return out, nil
}

// ExpireOrders expires all OPEN orders past expires_at, releasing their slots
// with cooldown anchored at expires_at. Returns the number of expired orders.
func (s *Store) ExpireOrders(ctx context.Context, limit int) (int, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	now := s.now()
	expired := 0
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id::text, expires_at
			  FROM pay_orders
			 WHERE checkout_status = 'OPEN' AND payment_status = 'UNPAID' AND expires_at <= $1
			 ORDER BY expires_at
			 LIMIT $2
			 FOR UPDATE SKIP LOCKED`, now, limit)
		if err != nil {
			return errInternal("读取过期订单失败")
		}
		type expRow struct {
			id        string
			expiresAt time.Time
		}
		pending := make([]expRow, 0)
		for rows.Next() {
			var r expRow
			if err := rows.Scan(&r.id, &r.expiresAt); err != nil {
				rows.Close()
				return errInternal("读取过期订单失败")
			}
			pending = append(pending, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return errInternal("读取过期订单失败")
		}
		for _, p := range pending {
			if err := s.releaseOrderSlotsTx(ctx, tx, p.id, p.expiresAt); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE pay_orders SET checkout_status = 'EXPIRED', closed_at = $2 WHERE id = $1::uuid`, p.id, p.expiresAt); err != nil {
				return errInternal("标记订单过期失败")
			}
			if err := s.auditTx(ctx, tx, SystemActor(), "pay.order.expired", "交易订单过期", "pay_order", p.id, audit.SeverityInfo, map[string]any{
				"orderId": p.id,
			}); err != nil {
				return err
			}
			expired++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return expired, nil
}
