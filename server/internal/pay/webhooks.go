package pay

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jixoai/pay-kit/epay"
	"github.com/jixoai/pay-kit/webhook"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/netguard"
)

// Event types (pay_events.event_type).
const (
	EventPaymentConfirmed = "PAYMENT_CONFIRMED"
	EventPaymentDisputed  = "PAYMENT_DISPUTED"
	EventRefundUpdated    = "REFUND_UPDATED"
)

// Delivery statuses.
const (
	DeliveryQueued    = "queued"
	DeliveryLeased    = "leased"
	DeliverySucceeded = "succeeded"
	DeliveryDead      = "dead"
)

// Notification formats (pay_orders.notify_format / pay_webhook_deliveries.notify_format).
const (
	NotifyFormatWebhook = "webhook"
	NotifyFormatEpayV1  = "epay_v1"
	NotifyFormatEpayV2  = "epay_v2"
)

const (
	deliveryMaxAttempts      = 8
	deliveryBackoffBase      = 5 * time.Second
	deliveryBackoffMax       = 1 * time.Hour
	deliveryResendMaxPerHour = 3
	deliveryResponseMaxBytes = 16 * 1024
	deliveryHTTPTimeout      = 10 * time.Second
	eventSchema              = "perpay:outbox-event:v2"
)

// EventPayload is the perpay:outbox-event:v2 document stored in pay_events.payload.
type EventPayload struct {
	Schema               string         `json:"schema"`
	EventID              string         `json:"event_id,omitempty"`
	EventType            string         `json:"event_type"`
	FinancialOperationID string         `json:"financial_operation_id"`
	OrderID              string         `json:"order_id"`
	MerchantOrderNo      string         `json:"merchant_order_no"`
	ProductName          string         `json:"product_name"`
	Note                 *string        `json:"note"`
	RequestedAmountCents int64          `json:"requested_amount_cents"`
	PayableAmountCents   int64          `json:"payable_amount_cents"`
	ReceivedAmountCents  int64          `json:"received_amount_cents"`
	Currency             string         `json:"currency"`
	PaymentStatus        string         `json:"payment_status"`
	PaymentBasis         string         `json:"payment_basis"`
	RefundStatus         string         `json:"refund_status"`
	EventDetails         map[string]any `json:"event_details"`
	OrderVersion         int64          `json:"order_version"`
	OccurredAt           int64          `json:"occurred_at"`
}

// Event is the projection of a pay_events row.
type Event struct {
	ID           string          `json:"id"`
	AppID        string          `json:"appId"`
	OrderID      string          `json:"orderId"`
	EventType    string          `json:"eventType"`
	OrderVersion int             `json:"orderVersion"`
	Payload      json.RawMessage `json:"payload"`
	OccurredAt   time.Time       `json:"occurredAt"`
	Revoked      bool            `json:"revoked"`
}

// Delivery is the projection of a pay_webhook_deliveries row.
type Delivery struct {
	ID            string          `json:"id"`
	EventID       string          `json:"eventId"`
	AppID         string          `json:"appId"`
	OrderID       string          `json:"orderId"`
	DeliveryNo    int             `json:"deliveryNo"`
	KeyID         string          `json:"keyId,omitempty"`
	NotifyFormat  string          `json:"notifyFormat"`
	TargetURL     string          `json:"targetUrl"`
	Status        string          `json:"status"`
	Attempt       int             `json:"attempt"`
	NextAttemptAt time.Time       `json:"nextAttemptAt"`
	LeasedUntil   *time.Time      `json:"leasedUntil,omitempty"`
	LastStatus    *int            `json:"lastStatus,omitempty"`
	LastError     *string         `json:"lastError,omitempty"`
	Ack           json.RawMessage `json:"ack,omitempty"`
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
}

const eventColumns = `id::text, app_id::text, order_id::text, event_type, order_version, payload::text, occurred_at`
const deliveryColumns = `id::text, event_id::text, app_id::text, order_id::text, delivery_no, COALESCE(key_id::text, ''), notify_format, target_url,
	status, attempt, next_attempt_at, leased_until, last_status, last_error, ack::text, created_at, updated_at`

func scanEvent(row pgx.Row) (Event, error) {
	var ev Event
	var payload string
	if err := row.Scan(&ev.ID, &ev.AppID, &ev.OrderID, &ev.EventType, &ev.OrderVersion, &payload, &ev.OccurredAt); err != nil {
		return Event{}, err
	}
	ev.Payload = json.RawMessage(payload)
	return ev, nil
}

func scanDelivery(row pgx.Row) (Delivery, error) {
	var d Delivery
	var leasedUntil pgtype.Timestamptz
	var lastStatus pgtype.Int4
	var lastError, ack pgtype.Text
	if err := row.Scan(&d.ID, &d.EventID, &d.AppID, &d.OrderID, &d.DeliveryNo, &d.KeyID, &d.NotifyFormat, &d.TargetURL,
		&d.Status, &d.Attempt, &d.NextAttemptAt, &leasedUntil, &lastStatus, &lastError, &ack, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return Delivery{}, err
	}
	d.LeasedUntil = tsPtr(leasedUntil)
	d.LastStatus = int32Ptr(lastStatus)
	d.LastError = textPtr(lastError)
	if ack.Valid {
		d.Ack = json.RawMessage(ack.String)
	}
	return d, nil
}

// insertEventTx writes a pay_events row idempotently on
// (order_id, event_type, order_version) and stamps event_id into the payload.
func (s *Store) insertEventTx(ctx context.Context, tx pgx.Tx, appID, orderID, eventType string, orderVersion int, payload EventPayload, now time.Time) (string, error) {
	payload.EventID = ""
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", errInternal("编码事件载荷失败")
	}
	var eventID string
	err = tx.QueryRow(ctx, `
		INSERT INTO pay_events (app_id, order_id, event_type, order_version, payload, occurred_at)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5::jsonb, $6)
		ON CONFLICT (order_id, event_type, order_version) DO NOTHING
		RETURNING id::text`, appID, orderID, eventType, orderVersion, string(raw), now).Scan(&eventID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Existing event: return its id (idempotent replay).
		if err := tx.QueryRow(ctx, `
			SELECT id::text FROM pay_events
			 WHERE order_id = $1::uuid AND event_type = $2 AND order_version = $3`,
			orderID, eventType, orderVersion).Scan(&eventID); err != nil {
			return "", errInternal("读取事件失败")
		}
		return eventID, nil
	}
	if err != nil {
		return "", errInternal("写入事件失败")
	}
	// Stamp the event id into the stored payload so receivers see event_id.
	payload.EventID = eventID
	stamped, _ := json.Marshal(payload)
	if _, err := tx.Exec(ctx, `UPDATE pay_events SET payload = $2::jsonb WHERE id = $1::uuid`, eventID, string(stamped)); err != nil {
		return "", errInternal("更新事件载荷失败")
	}
	return eventID, nil
}

// createFirstDeliveryTx writes the initial delivery (delivery_no=1) for an
// event, snapshotting the target URL and using the app's active signing key.
func (s *Store) createFirstDeliveryTx(ctx context.Context, tx pgx.Tx, eventID, appID, orderID string, now time.Time) error {
	// If a delivery for this event already exists (replay), do nothing.
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pay_webhook_deliveries WHERE event_id = $1::uuid AND delivery_no = 1)`, eventID).Scan(&exists); err != nil {
		return errInternal("读取通知投递失败")
	}
	if exists {
		return nil
	}
	target, err := resolveDeliveryTargetTx(ctx, tx, appID, orderID)
	if err != nil {
		return err
	}
	if target == "" {
		// No notification target configured: record no delivery (nothing to send).
		return nil
	}
	format, err := orderNotifyFormatTx(ctx, tx, orderID)
	if err != nil {
		return err
	}
	var keyID any
	if format == "webhook" {
		var kid string
		err = tx.QueryRow(ctx, `SELECT key_id::text FROM pay_webhook_signing_keys WHERE app_id = $1::uuid AND status = 'active'`, appID).Scan(&kid)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("签名密钥")
		}
		if err != nil {
			return errInternal("读取签名密钥失败")
		}
		keyID = kid
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO pay_webhook_deliveries (event_id, app_id, order_id, delivery_no, key_id, notify_format, target_url, status, attempt, next_attempt_at, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 1, $4::uuid, $5, $6, 'queued', 0, $7, $7, $7)`,
		eventID, appID, orderID, keyID, format, target, now); err != nil {
		return errInternal("写入通知投递失败")
	}
	return nil
}

// orderNotifyFormatTx reports how this order's notifications are delivered.
// The format is fixed at order creation time (pay_orders.notify_format): the
// EasyPay gateway sets epay_v1/epay_v2, the native API always uses webhook.
// Client-supplied metadata can never change the delivery protocol.
func orderNotifyFormatTx(ctx context.Context, tx pgx.Tx, orderID string) (string, error) {
	var format string
	err := tx.QueryRow(ctx, `SELECT notify_format FROM pay_orders WHERE id = $1::uuid`, orderID).Scan(&format)
	if errors.Is(err, pgx.ErrNoRows) {
		return NotifyFormatWebhook, nil
	}
	if err != nil {
		return "", errInternal("读取订单通知格式失败")
	}
	switch format {
	case NotifyFormatWebhook, NotifyFormatEpayV1, NotifyFormatEpayV2:
		return format, nil
	default:
		return NotifyFormatWebhook, nil
	}
}

// resolveDeliveryTargetTx returns the order-level notify_url when set, else the
// app notification_origin (both validated at config/creation time).
func resolveDeliveryTargetTx(ctx context.Context, tx pgx.Tx, appID, orderID string) (string, error) {
	var notifyURL pgtype.Text
	err := tx.QueryRow(ctx, `SELECT notify_url FROM pay_orders WHERE id = $1::uuid`, orderID).Scan(&notifyURL)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", errInternal("读取订单通知地址失败")
	}
	if notifyURL.Valid && strings.TrimSpace(notifyURL.String) != "" {
		return strings.TrimSpace(notifyURL.String), nil
	}
	var origin pgtype.Text
	if err := tx.QueryRow(ctx, `SELECT notification_origin FROM pay_apps WHERE id = $1::uuid`, appID).Scan(&origin); err != nil {
		return "", errInternal("读取应用通知域失败")
	}
	if origin.Valid {
		return strings.TrimSpace(origin.String), nil
	}
	return "", nil
}

// eventRevoked reports whether an event must not be (re)sent: a
// PAYMENT_CONFIRMED event is revoked once the order is DISPUTED or confirmed at
// a newer version.
func eventRevoked(eventType string, orderVersion, currentOrderVersion int, paymentStatus string) bool {
	if eventType == EventPaymentConfirmed {
		if paymentStatus != PaymentStatusConfirmed {
			return true
		}
		if orderVersion != currentOrderVersion {
			return true
		}
	}
	return false
}

// ListEvents lists events for an order (or all) with revoked computed.
func (s *Store) ListEvents(ctx context.Context, orderID *string, limit int) ([]Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var rows pgx.Rows
	var err error
	if orderID != nil && isUUID(*orderID) {
		rows, err = s.pool.Query(ctx, `
			SELECT e.id::text, e.app_id::text, e.order_id::text, e.event_type, e.order_version, e.payload::text, e.occurred_at,
			       o.payment_status, o.version
			  FROM pay_events e JOIN pay_orders o ON o.id = e.order_id
			 WHERE e.order_id = $1::uuid
			 ORDER BY e.occurred_at DESC, e.id DESC LIMIT $2`, *orderID, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT e.id::text, e.app_id::text, e.order_id::text, e.event_type, e.order_version, e.payload::text, e.occurred_at,
			       o.payment_status, o.version
			  FROM pay_events e JOIN pay_orders o ON o.id = e.order_id
			 ORDER BY e.occurred_at DESC, e.id DESC LIMIT $1`, limit)
	}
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

// GetEvent reads one event by id, with revoked computed.
func (s *Store) GetEvent(ctx context.Context, id string) (Event, error) {
	if !isUUID(id) {
		return Event{}, errNotFound("事件")
	}
	var ev Event
	var payload, paymentStatus string
	var currentVersion int
	err := s.pool.QueryRow(ctx, `
		SELECT e.id::text, e.app_id::text, e.order_id::text, e.event_type, e.order_version, e.payload::text, e.occurred_at,
		       o.payment_status, o.version
		  FROM pay_events e JOIN pay_orders o ON o.id = e.order_id
		 WHERE e.id = $1::uuid`, id).Scan(&ev.ID, &ev.AppID, &ev.OrderID, &ev.EventType, &ev.OrderVersion, &payload, &ev.OccurredAt,
		&paymentStatus, &currentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, errNotFound("事件")
	}
	if err != nil {
		return Event{}, errInternal("读取事件失败")
	}
	ev.Payload = json.RawMessage(payload)
	ev.Revoked = eventRevoked(ev.EventType, ev.OrderVersion, currentVersion, paymentStatus)
	return ev, nil
}

// ListDeliveries lists deliveries, optionally filtered by app/event/status.
func (s *Store) ListDeliveries(ctx context.Context, appID, eventID *string, limit int) ([]Delivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := []string{"TRUE"}
	args := []any{}
	add := func(clause string, val any) {
		args = append(args, val)
		where = append(where, strings.ReplaceAll(clause, "?", "$"+itoa(len(args))))
	}
	if appID != nil && isUUID(*appID) {
		add("app_id = ?::uuid", *appID)
	}
	if eventID != nil && isUUID(*eventID) {
		add("event_id = ?::uuid", *eventID)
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

// GetDelivery reads one delivery by id.
func (s *Store) GetDelivery(ctx context.Context, id string) (Delivery, error) {
	if !isUUID(id) {
		return Delivery{}, errNotFound("通知投递")
	}
	d, err := scanDelivery(s.pool.QueryRow(ctx, `SELECT `+deliveryColumns+` FROM pay_webhook_deliveries WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, errNotFound("通知投递")
	}
	if err != nil {
		return Delivery{}, errInternal("读取通知投递失败")
	}
	return d, nil
}

// RetryDelivery re-queues a failed/dead delivery (manual retry). Revoked
// events or already-succeeded deliveries are refused.
func (s *Store) RetryDelivery(ctx context.Context, id string, actor Actor) (Delivery, error) {
	if !isUUID(id) {
		return Delivery{}, errNotFound("通知投递")
	}
	var out Delivery
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		d, ev, err := s.lockDeliveryEventTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if ev.Revoked {
			return newError(CodeEventRevoked, 409, "已撤销事件不可重试")
		}
		if d.Status == DeliverySucceeded {
			return newError(CodeDeliveryAlreadySucceeded, 409, "通知已送达")
		}
		if d.Status == DeliveryLeased {
			return errConflict(CodeConflict, "通知正在投递中")
		}
		now := s.now()
		row := tx.QueryRow(ctx, `
			UPDATE pay_webhook_deliveries
			   SET status = 'queued', next_attempt_at = $2, leased_until = NULL, updated_at = $2
			 WHERE id = $1::uuid
			RETURNING `+deliveryColumns, id, now)
		updated, err := scanDelivery(row)
		if err != nil {
			return errInternal("重试通知失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.notification.retried", "重试通知投递", "pay_delivery", id, audit.SeverityInfo, map[string]any{
			"deliveryId": id, "eventId": d.EventID, "orderId": d.OrderID, "deliveryNo": d.DeliveryNo, "attempt": d.Attempt,
		}); err != nil {
			return err
		}
		out = updated
		return nil
	})
	if txErr != nil {
		return Delivery{}, txErr
	}
	return out, nil
}

// ResendDelivery creates a new delivery (delivery_no+1) for the same event for
// already-succeeded/queued deliveries — at most 3 per hour per event, only for
// unrevoked events.
func (s *Store) ResendDelivery(ctx context.Context, id string, actor Actor) (Delivery, error) {
	if !isUUID(id) {
		return Delivery{}, errNotFound("通知投递")
	}
	var out Delivery
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		d, ev, err := s.lockDeliveryEventTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if ev.Revoked {
			return newError(CodeEventRevoked, 409, "已撤销事件不可补发")
		}
		now := s.now()
		var recent int
		if err := tx.QueryRow(ctx, `
			SELECT COUNT(*) FROM pay_webhook_deliveries
			 WHERE event_id = $1::uuid AND delivery_no > 1 AND created_at > $2`, d.EventID, now.Add(-time.Hour)).Scan(&recent); err != nil {
			return errInternal("统计补发次数失败")
		}
		if recent >= deliveryResendMaxPerHour {
			return newError(CodeRateLimited, 429, "补发次数已达上限")
		}
		var maxNo int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(delivery_no), 0) FROM pay_webhook_deliveries WHERE event_id = $1::uuid`, d.EventID).Scan(&maxNo); err != nil {
			return errInternal("读取投递序号失败")
		}
		newID, err := NewID()
		if err != nil {
			return errInternal("生成投递 ID 失败")
		}
		var keyID any
		if d.KeyID != "" {
			keyID = d.KeyID
		}
		row := tx.QueryRow(ctx, `
			INSERT INTO pay_webhook_deliveries (id, event_id, app_id, order_id, delivery_no, key_id, notify_format, target_url, status, attempt, next_attempt_at, created_at, updated_at)
			VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6::uuid, $7, $8, 'queued', 0, $9, $9, $9)
			RETURNING `+deliveryColumns,
			newID, d.EventID, d.AppID, d.OrderID, maxNo+1, keyID, d.NotifyFormat, d.TargetURL, now)
		created, err := scanDelivery(row)
		if err != nil {
			return errInternal("补发通知失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.notification.resent", "补发通知", "pay_delivery", created.ID, audit.SeverityInfo, map[string]any{
			"deliveryId": created.ID, "eventId": d.EventID, "orderId": d.OrderID, "deliveryNo": created.DeliveryNo, "sourceDeliveryId": d.ID,
		}); err != nil {
			return err
		}
		out = created
		return nil
	})
	if txErr != nil {
		return Delivery{}, txErr
	}
	return out, nil
}

func (s *Store) lockDeliveryEventTx(ctx context.Context, tx pgx.Tx, deliveryID string) (Delivery, Event, error) {
	d, err := scanDelivery(tx.QueryRow(ctx, `SELECT `+deliveryColumns+` FROM pay_webhook_deliveries WHERE id = $1::uuid FOR UPDATE`, deliveryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, Event{}, errNotFound("通知投递")
	}
	if err != nil {
		return Delivery{}, Event{}, errInternal("读取通知投递失败")
	}
	var ev Event
	var payload, paymentStatus string
	var currentVersion int
	err = tx.QueryRow(ctx, `
		SELECT e.id::text, e.app_id::text, e.order_id::text, e.event_type, e.order_version, e.payload::text, e.occurred_at,
		       o.payment_status, o.version
		  FROM pay_events e JOIN pay_orders o ON o.id = e.order_id
		 WHERE e.id = $1::uuid`, d.EventID).Scan(&ev.ID, &ev.AppID, &ev.OrderID, &ev.EventType, &ev.OrderVersion, &payload, &ev.OccurredAt,
		&paymentStatus, &currentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, Event{}, errNotFound("事件")
	}
	if err != nil {
		return Delivery{}, Event{}, errInternal("读取事件失败")
	}
	ev.Payload = json.RawMessage(payload)
	ev.Revoked = eventRevoked(ev.EventType, ev.OrderVersion, currentVersion, paymentStatus)
	return d, ev, nil
}

// ---------------------------------------------------------------------------
// delivery worker
// ---------------------------------------------------------------------------

type deliveryClaim struct {
	Delivery   Delivery
	Event      Event
	Secret     []byte
	LeaseToken string
}

// ClaimDueDeliveries leases up to limit due deliveries (queued or leased whose
// lease expired) for one worker host.
func (s *Store) ClaimDueDeliveries(ctx context.Context, limit int, holder string) ([]deliveryClaim, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	now := s.now()
	lease := s.DeliveryLease
	if lease <= 0 {
		lease = 60 * time.Second
	}
	claims := make([]deliveryClaim, 0, limit)
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+deliveryColumns+`
			  FROM pay_webhook_deliveries
			 WHERE (status = 'queued' AND next_attempt_at <= $1)
			    OR (status = 'leased' AND leased_until IS NOT NULL AND leased_until <= $1)
			 ORDER BY next_attempt_at, created_at, id
			 LIMIT $2
			 FOR UPDATE SKIP LOCKED`, now, limit)
		if err != nil {
			return errInternal("领取通知投递失败")
		}
		due := make([]Delivery, 0, limit)
		for rows.Next() {
			d, serr := scanDelivery(rows)
			if serr != nil {
				rows.Close()
				return errInternal("领取通知投递失败")
			}
			due = append(due, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return errInternal("领取通知投递失败")
		}
		for _, d := range due {
			row := tx.QueryRow(ctx, `
				UPDATE pay_webhook_deliveries
				   SET status = 'leased', leased_until = $2, updated_at = $3
				 WHERE id = $1::uuid
				RETURNING `+deliveryColumns, d.ID, now.Add(lease), now)
			leased, serr := scanDelivery(row)
			if serr != nil {
				return errInternal("租用通知投递失败")
			}
			ev, _, err := s.eventRowTx(ctx, tx, d.EventID)
			if err != nil {
				return err
			}
			if ev.Revoked {
				if _, err := tx.Exec(ctx, `
					UPDATE pay_webhook_deliveries
					   SET status = 'dead', leased_until = NULL, last_error = 'event_revoked', updated_at = $2
					 WHERE id = $1::uuid`, d.ID, now); err != nil {
					return errInternal("终止已撤销事件投递失败")
				}
				continue
			}
			var secret []byte
			if d.NotifyFormat == "webhook" {
				var expired bool
				secret, expired, err = s.signingKeySecretTx(ctx, tx, d.KeyID, now)
				if err != nil {
					return err
				}
				if expired {
					if _, err := tx.Exec(ctx, `
						UPDATE pay_webhook_deliveries
						   SET status = 'dead', leased_until = NULL, last_error = 'signing_key_expired', updated_at = $2
						 WHERE id = $1::uuid`, d.ID, now); err != nil {
						return errInternal("终止过期的签名密钥投递失败")
					}
					continue
				}
			}
			claims = append(claims, deliveryClaim{Delivery: leased, Event: ev, Secret: secret, LeaseToken: holder})
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return claims, nil
}

func (s *Store) eventRowTx(ctx context.Context, tx pgx.Tx, eventID string) (Event, int, error) {
	var ev Event
	var payload, paymentStatus string
	var currentVersion int
	err := tx.QueryRow(ctx, `
		SELECT e.id::text, e.app_id::text, e.order_id::text, e.event_type, e.order_version, e.payload::text, e.occurred_at,
		       o.payment_status, o.version
		  FROM pay_events e JOIN pay_orders o ON o.id = e.order_id
		 WHERE e.id = $1::uuid`, eventID).Scan(&ev.ID, &ev.AppID, &ev.OrderID, &ev.EventType, &ev.OrderVersion, &payload, &ev.OccurredAt,
		&paymentStatus, &currentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, 0, errNotFound("事件")
	}
	if err != nil {
		return Event{}, 0, errInternal("读取事件失败")
	}
	ev.Payload = json.RawMessage(payload)
	ev.Revoked = eventRevoked(ev.EventType, ev.OrderVersion, currentVersion, paymentStatus)
	return ev, currentVersion, nil
}

// signingKeySecretTx decrypts a signing key and reports whether a retired key
// passed its 24h grace window (expired keys can no longer sign deliveries).
func (s *Store) signingKeySecretTx(ctx context.Context, tx pgx.Tx, keyID string, now time.Time) ([]byte, bool, error) {
	var sealed []byte
	var status string
	var expiresAt pgtype.Timestamptz
	err := tx.QueryRow(ctx, `SELECT sealed_secret, status, expires_at FROM pay_webhook_signing_keys WHERE key_id = $1::uuid`, keyID).Scan(&sealed, &status, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, errNotFound("签名密钥")
	}
	if err != nil {
		return nil, false, errInternal("读取签名密钥失败")
	}
	if status == "retired" && expiresAt.Valid && !expiresAt.Time.After(now) {
		return nil, true, nil
	}
	secret, oerr := open(s.key, sealed, aadSigningKey(keyID))
	if oerr != nil {
		return nil, false, oerr
	}
	return secret, false, nil
}

// deliveryHTTPOutcome is the classified result of one outbound POST.
type deliveryHTTPOutcome struct {
	Status     int
	Ack        json.RawMessage
	Error      string
	Kind       string // "ack" | "retry" | "dead"
	RetryAfter time.Duration
}

// whiteboxHTTPClient builds the outbound webhook client: netguard dial
// control (public IPs only unless AllowLocalhostCallbacks), no redirects,
// 10s timeout, bounded body read.
func (s *Store) webhookHTTPClient() *http.Client {
	if s.DeliveryHTTPClient != nil {
		return s.DeliveryHTTPClient
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if !s.AllowLocalhostCallbacks {
		dialer := &net.Dialer{Timeout: deliveryHTTPTimeout, Control: netguard.DialControl}
		transport.DialContext = dialer.DialContext
	}
	return &http.Client{
		Timeout:   deliveryHTTPTimeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// validateDeliveryTarget re-checks the target at send time: https only (or
// localhost in development) and rejects non-public hosts before dialing.
// When SSRF checks reject the target the delivery is marked dead and no
// connection is made.
func (s *Store) validateDeliveryTarget(target string) error {
	v := strings.TrimRight(strings.TrimSpace(target), "/")
	if v == "" {
		return newError(CodeWebhookTargetInvalid, 422, "通知目标为空")
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || u.User != nil {
		return newError(CodeWebhookTargetInvalid, 422, "通知目标无效")
	}
	if s.AllowLocalhostCallbacks && isLocalhostOrigin(v) {
		return nil
	}
	if u.Scheme != "https" {
		return newError(CodeWebhookTargetInvalid, 422, "通知目标必须使用 https")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "metadata.google.internal" || host == "metadata" {
		return newError(CodeWebhookTargetInvalid, 422, "通知目标不允许回环或元数据地址")
	}
	if ip := net.ParseIP(host); ip != nil && !netguard.IsPublicIP(ip) {
		return newError(CodeWebhookTargetInvalid, 422, "通知目标不允许私有地址")
	}
	return nil
}

// sendDelivery performs one outbound signed POST (perpay:webhook:v1) or the
// EasyPay V1/V2 signed GET notification and classifies the result.
func (s *Store) sendDelivery(ctx context.Context, claim deliveryClaim, now time.Time) deliveryHTTPOutcome {
	if claim.Delivery.NotifyFormat == "epay_v1" || claim.Delivery.NotifyFormat == "epay_v2" {
		return s.sendEpayDelivery(ctx, claim, now)
	}
	if err := s.validateDeliveryTarget(claim.Delivery.TargetURL); err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "webhook_target_invalid"}
	}
	body := []byte(claim.Event.Payload)
	attempt := claim.Delivery.Attempt + 1
	sig, err := webhook.Sign(claim.Secret, claim.Delivery.KeyID, now.UnixMilli(), claim.Delivery.ID, claim.Event.ID, attempt, body)
	if err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "sign_failed"}
	}
	reqCtx, cancel := context.WithTimeout(ctx, deliveryHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, claim.Delivery.TargetURL, bytes.NewReader(body))
	if err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "invalid_target"}
	}
	req.Header.Set(webhook.HeaderVersion, webhook.ProtocolVersion)
	req.Header.Set(webhook.HeaderKeyID, claim.Delivery.KeyID)
	req.Header.Set(webhook.HeaderTimestamp, fmt.Sprintf("%d", now.UnixMilli()))
	req.Header.Set(webhook.HeaderDeliveryID, claim.Delivery.ID)
	req.Header.Set(webhook.HeaderEventID, claim.Event.ID)
	req.Header.Set(webhook.HeaderAttempt, fmt.Sprintf("%d", attempt))
	req.Header.Set(webhook.HeaderSignature, sig)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hive-pay-webhook/1")

	resp, err := s.webhookHTTPClient().Do(req)
	if err != nil {
		return deliveryHTTPOutcome{Kind: "retry", Error: "transport_error"}
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, deliveryResponseMaxBytes+1))
	status := resp.StatusCode
	if readErr != nil {
		return deliveryHTTPOutcome{Status: status, Kind: "retry", Error: "read_response_error"}
	}
	if len(respBody) > deliveryResponseMaxBytes {
		return deliveryHTTPOutcome{Status: status, Kind: "dead", Error: "response_too_large"}
	}
	if status == http.StatusOK {
		ack, aerr := webhook.DecodeAck(respBody)
		if aerr == nil && ack.EventID == claim.Event.ID && ack.DeliveryID == claim.Delivery.ID {
			encoded, _ := json.Marshal(ack)
			return deliveryHTTPOutcome{Status: status, Kind: "ack", Ack: encoded}
		}
		// 200 without a valid ACK is a retryable failure.
		return deliveryHTTPOutcome{Status: status, Kind: "retry", Error: "ack_invalid"}
	}
	return classifyHTTPResponse(status, resp.Header)
}

// sendEpayDelivery sends an EasyPay order's confirmation as a signed GET
// callback (pid/trade_no/out_trade_no/type/trade_status/name/money/param/sign),
// matching PerPay's buildEpayCallbackUrl semantics: the merchant's existing
// query parameters stay in place and the full query is signed once.
func (s *Store) sendEpayDelivery(ctx context.Context, claim deliveryClaim, now time.Time) deliveryHTTPOutcome {
	if err := s.validateDeliveryTarget(claim.Delivery.TargetURL); err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "webhook_target_invalid"}
	}
	if claim.Event.EventType != EventPaymentConfirmed {
		// EasyPay V1/V2 notifications only carry TRADE_SUCCESS; a dispute has no
		// EasyPay representation, so terminate the delivery visibly instead of
		// recording a synthetic success (the row stays inspectable as dead).
		return deliveryHTTPOutcome{Kind: "dead", Error: "epay_non_confirmed_unsupported"}
	}
	var metaRaw string
	if err := s.pool.QueryRow(ctx, `SELECT o.metadata::text FROM pay_orders o WHERE o.id = $1::uuid`, claim.Event.OrderID).Scan(&metaRaw); err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "order_metadata_missing"}
	}
	var meta map[string]any
	_ = json.Unmarshal([]byte(metaRaw), &meta)
	pid, _ := meta["epay_pid"].(string)
	protocol := epay.ProtocolV1
	if claim.Delivery.NotifyFormat == "epay_v2" {
		protocol = epay.ProtocolV2
	}
	param, hasParam := meta["epay_param"].(string)
	var order Order
	var productName, note pgtype.Text
	if err := s.pool.QueryRow(ctx, `
		SELECT merchant_order_no, product_name, note, requested_cents, version, metadata::text
		  FROM pay_orders WHERE id = $1::uuid`, claim.Event.OrderID).Scan(
		&order.MerchantOrderNo, &productName, &note, &order.RequestedCents, &order.Version, &metaRaw); err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "order_missing"}
	}
	name := textPtrValue(productName)
	if strings.TrimSpace(name) == "" {
		name = "订单"
	}
	notify := epay.NotificationOrder{
		PID:        pid,
		TradeNo:    claim.Event.OrderID,
		OutTradeNo: order.MerchantOrderNo,
		Name:       name,
		MoneyCents: order.RequestedCents,
	}
	if hasParam && strings.TrimSpace(param) != "" {
		notify.Param = &param
	}
	var v1Key string
	var v2Key *rsa.PrivateKey
	_, cfg, err := s.EpayCredentials(ctx, claim.Delivery.AppID)
	if err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "epay_credentials_missing"}
	}
	v1Key = firstNonEmpty(cfg["v1Key"], cfg["v1_key"], cfg["md5Key"], cfg["md5_key"], cfg["key"])
	v2Raw := firstNonEmpty(cfg["v2PrivateKey"], cfg["v2_private_key"], cfg["v2PrivateKeyPEM"], cfg["privateKey"], cfg["private_key"])
	if v2Raw != "" {
		if k, kerr := epay.ParseRSAPrivateKey(v2Raw); kerr == nil {
			v2Key = k
		}
	}
	target, err := buildEpayNotifyURL(claim.Delivery.TargetURL, notify, protocol, v1Key, v2Key, now)
	if err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "epay_notify_prepare_failed"}
	}
	reqCtx, cancel := context.WithTimeout(ctx, deliveryHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return deliveryHTTPOutcome{Kind: "dead", Error: "invalid_target"}
	}
	req.Header.Set("User-Agent", "hive-pay-webhook/1")
	resp, err := s.webhookHTTPClient().Do(req)
	if err != nil {
		return deliveryHTTPOutcome{Kind: "retry", Error: "transport_error"}
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, deliveryResponseMaxBytes+1))
	status := resp.StatusCode
	if readErr != nil {
		return deliveryHTTPOutcome{Status: status, Kind: "retry", Error: "read_response_error"}
	}
	if len(respBody) > deliveryResponseMaxBytes {
		return deliveryHTTPOutcome{Status: status, Kind: "dead", Error: "response_too_large"}
	}
	if status >= 200 && status <= 299 && epay.SuccessAck(status, respBody) {
		return deliveryHTTPOutcome{Status: status, Kind: "ack"}
	}
	if status >= 200 && status <= 299 {
		return deliveryHTTPOutcome{Status: status, Kind: "retry", Error: "ack_invalid"}
	}
	return classifyHTTPResponse(status, resp.Header)
}

// buildEpayNotifyURL builds the signed EasyPay GET notification URL for a
// target that may already carry merchant query parameters: existing params
// are kept, the notification fields (pid/trade_no/out_trade_no/type/
// trade_status/name/money/param[/timestamp/sign_type]) are appended, and the
// signature covers the merged set (matching PerPay buildEpayCallbackUrl).
func buildEpayNotifyURL(target string, order epay.NotificationOrder, protocol epay.Protocol, v1Key string, v2Key *rsa.PrivateKey, now time.Time) (string, error) {
	if err := epay.ValidateCallbackURL(target, order.OutTradeNo); err != nil {
		return "", err
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || u.User != nil {
		return "", errors.New("invalid epay notify target")
	}
	unsigned, err := epay.BuildUnsignedNotification(order, protocol, now)
	if err != nil {
		return "", err
	}
	existing, err := epay.Parse(u.RawQuery, nil, true)
	if err != nil {
		return "", err
	}
	merged := make(epay.Params, len(existing)+len(unsigned)+1)
	for k, v := range existing {
		merged[k] = v
	}
	for k, v := range unsigned {
		merged[k] = v
	}
	delete(merged, "sign")
	switch protocol {
	case epay.ProtocolV1:
		sig, serr := epay.SignV1(merged, v1Key)
		if serr != nil {
			return "", serr
		}
		merged["sign"] = sig
	case epay.ProtocolV2:
		if v2Key == nil {
			return "", errors.New("epay v2 private key missing")
		}
		sig, serr := epay.SignV2(merged, v2Key)
		if serr != nil {
			return "", serr
		}
		merged["sign"] = sig
	default:
		return "", errors.New("unknown epay protocol")
	}
	encoded, err := epay.Encode(merged)
	if err != nil {
		return "", err
	}
	u.RawQuery = encoded
	return u.String(), nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func classifyHTTPResponse(status int, header http.Header) deliveryHTTPOutcome {
	switch {
	case status == http.StatusTooManyRequests, status >= 500, status >= 300 && status < 400:
		ra := 0
		if header != nil {
			if v := strings.TrimSpace(header.Get("Retry-After")); v != "" {
				if secs, err := parseInt(v); err == nil && secs > 0 && secs <= 86400 {
					ra = secs
				}
			}
		}
		return deliveryHTTPOutcome{Status: status, Kind: "retry", Error: fmt.Sprintf("http_%d", status), RetryAfter: time.Duration(ra) * time.Second}
	default:
		// Any other 4xx terminates the delivery.
		return deliveryHTTPOutcome{Status: status, Kind: "dead", Error: fmt.Sprintf("http_%d", status)}
	}
}

func parseInt(v string) (int, error) {
	n := 0
	if v == "" {
		return 0, errors.New("empty")
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int(c-'0')
		if n > 1_000_000 {
			return 0, errors.New("too large")
		}
	}
	return n, nil
}

// ApplyDeliveryOutcome records the result of one delivery attempt.
func (s *Store) ApplyDeliveryOutcome(ctx context.Context, deliveryID string, out deliveryHTTPOutcome) error {
	now := s.now()
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var status string
		var attempt int
		err := tx.QueryRow(ctx, `SELECT status, attempt FROM pay_webhook_deliveries WHERE id = $1::uuid FOR UPDATE`, deliveryID).Scan(&status, &attempt)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("通知投递")
		}
		if err != nil {
			return errInternal("读取通知投递失败")
		}
		if status != DeliveryLeased {
			return nil
		}
		nextAttempt := attempt + 1
		switch out.Kind {
		case "ack":
			var ack any
			if len(out.Ack) > 0 {
				ack = string(out.Ack)
			}
			_, err = tx.Exec(ctx, `
				UPDATE pay_webhook_deliveries
				   SET status = 'succeeded', attempt = $2, last_status = $3, last_error = NULL, ack = $4::jsonb,
				       leased_until = NULL, updated_at = $5
				 WHERE id = $1::uuid`, deliveryID, nextAttempt, nullableInt(out.Status), nullableString(ack), now)
		case "dead":
			_, err = tx.Exec(ctx, `
				UPDATE pay_webhook_deliveries
				   SET status = 'dead', attempt = $2, last_status = $3, last_error = $4, leased_until = NULL, updated_at = $5
				 WHERE id = $1::uuid`, deliveryID, nextAttempt, nullableInt(out.Status), nullIfEmpty(out.Error), now)
		default:
			if nextAttempt >= deliveryMaxAttempts {
				_, err = tx.Exec(ctx, `
					UPDATE pay_webhook_deliveries
					   SET status = 'dead', attempt = $2, last_status = $3, last_error = $4, leased_until = NULL, updated_at = $5
					 WHERE id = $1::uuid`, deliveryID, nextAttempt, nullableInt(out.Status), nullIfEmpty(out.Error), now)
			} else {
				delay := deliveryBackoff(nextAttempt)
				if out.RetryAfter > delay {
					delay = out.RetryAfter
				}
				if delay > deliveryBackoffMax {
					delay = deliveryBackoffMax
				}
				_, err = tx.Exec(ctx, `
					UPDATE pay_webhook_deliveries
					   SET status = 'queued', attempt = $2, last_status = $3, last_error = $4,
					       next_attempt_at = $5, leased_until = NULL, updated_at = $6
					 WHERE id = $1::uuid`, deliveryID, nextAttempt, nullableInt(out.Status), nullIfEmpty(out.Error), now.Add(delay), now)
			}
		}
		if err != nil {
			return errInternal("更新通知投递失败")
		}
		return nil
	})
}

func deliveryBackoff(attempt int) time.Duration {
	// min(5s * 2^attempt, 1h); attempt is the number of attempts already made.
	shift := attempt
	if shift > 10 {
		shift = 10
	}
	d := deliveryBackoffBase << shift
	if d > deliveryBackoffMax {
		d = deliveryBackoffMax
	}
	return d
}

func nullableInt(v int) any {
	if v == 0 {
		return nil
	}
	return v
}

func nullableString(v any) any {
	if v == nil {
		return nil
	}
	s, _ := v.(string)
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return truncateRunes(s, 300)
}

// ProcessDueDeliveries claims and sends due deliveries once (scheduler tick).
// Returns the number processed.
func (s *Store) ProcessDueDeliveries(ctx context.Context, limit int, holder string) (int, error) {
	claims, err := s.ClaimDueDeliveries(ctx, limit, holder)
	if err != nil {
		return 0, err
	}
	processed := 0
	for _, claim := range claims {
		if ctx.Err() != nil {
			return processed, ctx.Err()
		}
		out := s.sendDelivery(ctx, claim, s.now())
		if err := s.ApplyDeliveryOutcome(ctx, claim.Delivery.ID, out); err != nil {
			return processed, err
		}
		processed++
	}
	return processed, nil
}
