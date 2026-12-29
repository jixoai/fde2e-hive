package paygateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// gatewayError is the gateway's unified JSON error body:
//
//	{"error":{"code":"...","message":"...","request_id":"..."}}
//
// The code vocabulary follows the domain pay.Error codes (which are also the
// PerPay-compatible wire codes: api_nonce_replayed, idempotency_conflict,
// order_not_found, ...). One adapter maps pay.Code* to those wire codes so the
// control plane and the gateway never drift.
type gatewayError struct {
	Error gatewayErrorDetail `json:"error"`
}

type gatewayErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func writeGatewayError(w http.ResponseWriter, r *http.Request, status int, code, message string, retryAfter time.Duration) {
	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retryAfter)))
	}
	meta := requestMetaFrom(r.Context())
	writeJSON(w, status, gatewayError{Error: gatewayErrorDetail{
		Code: code, Message: message, RequestID: meta.RequestID,
	}})
}

// wireCode maps a pay domain error code to the gateway's published wire code.
// Codes already shaped like api_* / order_* keep their exact spelling; the
// domain "pay_*" prefix is stripped for protocol-level codes so clients can
// match the PerPay documentation. Unknown codes pass through as-is.
func wireCode(domainCode string) string {
	switch domainCode {
	case pay.CodeNotFound:
		return "order_not_found"
	case pay.CodeInvalid:
		return "invalid_request"
	case pay.CodeForbidden:
		return "forbidden"
	case pay.CodeSecretForbidden:
		return "pay_secret_forbidden"
	case pay.CodeConflict:
		return "conflict"
	case pay.CodeIdempotencyConflict:
		return "idempotency_conflict"
	case pay.CodeMerchantOrderNoConflict:
		return "merchant_order_no_conflict"
	case pay.CodeSlotsExhausted:
		return "pay_slots_exhausted"
	case pay.CodeChannelUnavailable:
		return "pay_channel_unavailable"
	case pay.CodeChannelKindUnimplemented:
		return "channel_kind_unimplemented"
	case pay.CodeReconcileConflict:
		return "pay_reconcile_conflict"
	case pay.CodeWebhookTargetInvalid:
		return "webhook_target_invalid"
	case pay.CodeEventRevoked:
		return "pay_event_revoked"
	case pay.CodeNotConfigured:
		return "pay_not_configured"
	case pay.CodeSitePaused:
		return "pay_site_paused"
	case pay.CodeWebhookDisabled:
		return "pay_webhook_disabled"
	case pay.CodeNonceReplayed:
		return "api_nonce_replayed"
	case pay.CodeRateLimited:
		return "rate_limited"
	case pay.CodeDeliveryAlreadySucceeded:
		return "pay_delivery_already_succeeded"
	case pay.CodeInternal:
		return "internal_error"
	default:
		return domainCode
	}
}

// writePayError maps a *pay.Error (or an unexpected error) to the gateway's
// unified error response, including Retry-After when the domain sets it.
func writePayError(w http.ResponseWriter, r *http.Request, logger interface{ Error(string, ...any) }, op string, err error) {
	var pe *pay.Error
	if errors.As(err, &pe) {
		status := pe.Status
		if status < 400 || status > 599 {
			status = http.StatusInternalServerError
		}
		msg := pe.Message
		if msg == "" {
			msg = http.StatusText(status)
		}
		if status >= 500 && logger != nil {
			logger.Error("pay gateway domain error", "op", op, "code", pe.Code, "error", err)
		}
		writeGatewayError(w, r, status, wireCode(pe.Code), msg, pe.RetryAfter)
		return
	}
	if logger != nil {
		logger.Error("pay gateway internal error", "op", op, "error", err)
	}
	writeGatewayError(w, r, http.StatusInternalServerError, "internal_error", "服务暂时不可用，请稍后重试", 0)
}

// bodyError is returned by readBusinessError when a handler wants its own
// status (e.g. EasyPay's plain-text/JSON code=-1 envelope instead of the JSON
// error body).
type bodyError struct {
	Status  int
	Code    string
	Message string
	Retry   time.Duration
}

func (e *bodyError) Error() string { return e.Code + ": " + e.Message }

func asBodyError(err error) (*bodyError, bool) {
	var be *bodyError
	if errors.As(err, &be) {
		return be, true
	}
	return nil, false
}

func bodyErr(status int, code, message string) *bodyError {
	return &bodyError{Status: status, Code: code, Message: message}
}

func jsonBody(body []byte) json.RawMessage {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return json.RawMessage(`{}`)
	}
	if !json.Valid([]byte(trimmed)) {
		return nil
	}
	return json.RawMessage(trimmed)
}

// requestContext yields a bounded context for gateway handlers (the server's
// read timeouts already bound each request; this adds a hard upper bound for
// DB work).
func requestContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 15*time.Second)
}
