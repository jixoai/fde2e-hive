// Package sms is Hive's provider-neutral SMS standard layer.
//
// Hive owns the domain vocabulary (groups/channels/signatures/templates/
// messages); providers such as Alibaba Cloud are adapters behind the Provider
// interface. Each adapter faithfully maps Hive's neutral send/query request onto
// the provider's own wire contract (signature, dialect, error codes) without
// pretending there is a cross-vendor transport standard.
package sms

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Provider names accepted by the SMS service.
const (
	ProviderAliyun = "aliyun"
)

// Message categories (Hive-neutral; providers map them to their own scenes).
const (
	CategoryOTP          = "otp"
	CategoryNotification = "notification"
	CategoryMarketing    = "marketing"
)

// Message statuses stored in sms_messages.status.
const (
	StatusSent           = "sent"
	StatusDelivered      = "delivered"
	StatusFailed         = "failed"
	StatusDeliveryFailed = "delivery_failed"
)

// Template statuses.
const (
	TemplateDraft    = "draft"
	TemplateApproved = "approved"
	TemplateDisabled = "disabled"
)

// SendRequest is one provider-neutral send instruction.
type SendRequest struct {
	To            string
	SignName      string
	TemplateCode  string
	TemplateParam map[string]string
	OutID         string // caller request id (provider out_id / correlation)
}

// SendResult is the provider's immediate (gateway acceptance) outcome.
// Accepted only means the gateway accepted the request; delivery is a later
// status query (providers return BizId/MessageId here, never proof of delivery).
type SendResult struct {
	Accepted      bool
	ProviderMsgID string
	ProviderReqID string
	ErrorCode     string
	ErrorMessage  string
	Retryable     bool
	Raw           map[string]any
}

// QueryStatusRequest asks a provider for the delivery status of one message.
type QueryStatusRequest struct {
	To            string
	ProviderMsgID string
	SendDate      time.Time // date the message was sent (provider day-scoped queries)
}

// QueryStatusResult is the latest delivery status known to the provider.
type QueryStatusResult struct {
	// Status is one of StatusDelivered / StatusDeliveryFailed / StatusSent
	// (still in flight) / "" (unknown to provider).
	Status       string
	ErrorCode    string
	ErrorMessage string
	Found        bool
}

// Provider is a thin vendor adapter. Implementations must never invent
// success on transport errors, and must keep secrets out of error messages.
type Provider interface {
	Name() string
	Send(ctx context.Context, req SendRequest, cfg Config) (SendResult, error)
	QueryStatus(ctx context.Context, req QueryStatusRequest, cfg Config) (QueryStatusResult, error)
	// Check performs a read-only authenticated call to verify credentials and
	// connectivity (used by the channel test endpoint).
	Check(ctx context.Context, cfg Config) error
}

// Config is the full runtime provider configuration (public config + secrets
// decrypted at call time; never persisted as plaintext, never logged).
type Config struct {
	RegionID        string
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	// Transport optionally overrides the default HTTP transport (the HTTP
	// layer injects the SSRF-guarded probe transport for operator endpoints).
	Transport http.RoundTripper
}

// ErrProviderError wraps a provider business rejection so callers can map it
// into the API error contract without leaking transports details.
type ErrProviderError struct {
	Provider  string
	Code      string
	Message   string
	Retryable bool
}

func (e *ErrProviderError) Error() string {
	return fmt.Sprintf("%s provider error %s: %s", e.Provider, e.Code, e.Message)
}

// New builds a provider adapter by name.
func New(name string) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ProviderAliyun:
		return &AliyunProvider{}, nil
	default:
		return nil, fmt.Errorf("unsupported sms provider: %q", name)
	}
}

// SupportedProviders returns the adapters registered in this build.
func SupportedProviders() []string {
	return []string{ProviderAliyun}
}

// ---------------------------------------------------------------------------
// phone helpers (CN mobile numbers; the first provider is domestic-only)
// ---------------------------------------------------------------------------

var (
	// cnMobilePattern matches mainland China mobile numbers.
	cnMobilePattern = regexp.MustCompile(`^1[3-9][0-9]{9}$`)
	phoneClean      = regexp.MustCompile(`[\s\-()（）]+`)
)

// ErrInvalidPhone reports a malformed recipient number.
var ErrInvalidPhone = errors.New("sms: invalid phone number")

// NormalizePhone strips formatting and validates a mainland China mobile
// number or an E.164 international number. China numbers are returned as bare
// 11 digits; international numbers keep their leading '+'.
func NormalizePhone(raw string) (string, error) {
	cleaned := phoneClean.ReplaceAllString(strings.TrimSpace(raw), "")
	if strings.HasPrefix(cleaned, "+") {
		digits := cleaned[1:]
		if len(digits) >= 8 && len(digits) <= 15 && !strings.HasPrefix(digits, "0") {
			valid := true
			for _, r := range digits {
				if r < '0' || r > '9' {
					valid = false
					break
				}
			}
			if valid {
				if strings.HasPrefix(cleaned, "+86") && len(cleaned) == 14 {
					cn := cleaned[3:]
					if cnMobilePattern.MatchString(cn) {
						return cn, nil
					}
				}
				return "+" + digits, nil
			}
		}
		return "", ErrInvalidPhone
	}
	cleaned = strings.TrimPrefix(cleaned, "+86")
	if len(cleaned) == 13 && strings.HasPrefix(cleaned, "86") {
		cleaned = cleaned[2:]
	}
	if !cnMobilePattern.MatchString(cleaned) {
		return "", ErrInvalidPhone
	}
	return cleaned, nil
}

// MaskPhone renders a privacy-safe representation (138****8000).
func MaskPhone(phone string) string {
	if len(phone) == 11 {
		return phone[:3] + "****" + phone[7:]
	}
	if len(phone) <= 4 {
		return strings.Repeat("•", len(phone))
	}
	return phone[:2] + strings.Repeat("•", len(phone)-4) + phone[len(phone)-2:]
}

// ErrMissingHashKey means the deployment secret needed for keyed phone hashing
// is not configured.
var ErrMissingHashKey = errors.New("sms: phone hash secret not configured")

// HashPhone returns the lowercase HMAC-SHA256 hex of a normalized phone under a
// deployment key (derived from AUTH_SECRET). A bare sha256(phone) next to a
// 7-of-11-digit mask is trivially reversible by enumerating 10^4 candidates, so
// the hash must be keyed and unrecoverable from a database dump alone.
func HashPhone(secret, phone string) (string, error) {
	key := strings.TrimSpace(secret)
	if len(key) < 16 {
		return "", ErrMissingHashKey
	}
	mac := hmac.New(sha256.New, []byte("fde2e-hive/sms-phone/v1:"+key))
	mac.Write([]byte(phone))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// SegmentCount estimates the SMS billing segments for a rendered body (one
// segment up to 70 Unicode characters, then 67 per concatenated segment).
func SegmentCount(body string) int {
	runes := []rune(body)
	if len(runes) <= 70 {
		return 1
	}
	return 1 + (len(runes)-67+66)/67
}

// MaskBody renders a privacy-safe body preview: every template parameter value
// is replaced by bullets and the result is truncated so stored previews never
// leak codes or full text.
func MaskBody(rendered string, params map[string]string) string {
	masked := rendered
	for _, value := range params {
		if value == "" {
			continue
		}
		masked = strings.ReplaceAll(masked, value, strings.Repeat("•", len([]rune(value))))
	}
	runes := []rune(masked)
	if len(runes) > 120 {
		return string(runes[:120]) + "…"
	}
	return masked
}
