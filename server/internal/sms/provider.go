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

// Provider review statuses shared by signatures and templates (the neutral
// vocabulary mapped from each vendor's numeric review states).
const (
	StatusSubmitted = "submitted"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
	StatusDisabled  = "disabled"
)

// Signature statuses (sms_signatures.status).
const (
	SignatureDraft     = "draft"
	SignatureSubmitted = "submitted"
	SignatureApproved  = "approved"
	SignatureRejected  = "rejected"
	SignatureDisabled  = "disabled"
)

// Template statuses (sms_templates.status).
const (
	TemplateDraft     = "draft"
	TemplateSubmitted = "submitted"
	TemplateApproved  = "approved"
	TemplateRejected  = "rejected"
	TemplateDisabled  = "disabled"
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

// SignatureSubmitRequest is one provider-neutral signature application.
type SignatureSubmitRequest struct {
	SignName        string
	SignSource      int
	QualificationID int
	SignType        *int // optional: 0 verification code, 1 general
	Remark          string
}

// SignatureSubmitResult is the provider's acceptance of a signature
// application (no review outcome yet; poll with QuerySignature).
type SignatureSubmitResult struct {
	SignName  string
	RequestID string
}

// SignatureStatusResult is the provider's current review state for a
// signature. Status is one of submitted/approved/rejected/disabled. Upstream
// audit detail (reject reason text) is deliberately never carried here.
type SignatureStatusResult struct {
	SignName string
	Status   string
}

// TemplateSubmitRequest is one provider-neutral template application. Content
// is already in the provider dialect (the HTTP layer converts {{var}} to
// ${var} and strips the leading 【sign】 prefix before calling).
type TemplateSubmitRequest struct {
	TemplateName    string
	TemplateContent string
	TemplateType    int // 0 otp, 1 notification, 2 marketing
	RelatedSignName string
	Remark          string
	TemplateRule    string // JSON object: variable name → rule type
	// TemplateCode is set only on resubmission: the existing provider template
	// code (from a rejected application) that UpdateSmsTemplate rewrites.
	TemplateCode string
}

// TemplateSubmitResult is the provider's acceptance of a template application.
type TemplateSubmitResult struct {
	TemplateCode string
}

// TemplateStatusResult is the provider's current review state for a template.
// Status is one of submitted/approved/rejected/disabled. Upstream audit
// detail (reject reason text) is deliberately never carried here.
type TemplateStatusResult struct {
	TemplateCode    string
	TemplateName    string
	RelatedSignName string
	Status          string
}

// SignatureListing is one provider-side signature row returned by a list
// query. Status is the neutral review status (submitted/approved/rejected/
// disabled); unknown upstream statuses are skipped by the adapter.
type SignatureListing struct {
	SignName string
	Status   string
}

// TemplateListing is one provider-side template row returned by a list query.
// Content is already converted back to the neutral {{var}} dialect and
// Category mapped from the provider's type; unknown statuses are skipped by
// the adapter. Upstream reject text is deliberately never carried.
type TemplateListing struct {
	TemplateCode    string
	TemplateName    string
	Category        string
	Content         string
	RelatedSignName string
	Status          string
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
	// SubmitSignature applies for provider review of a signature (CreateSmsSign).
	SubmitSignature(ctx context.Context, req SignatureSubmitRequest, cfg Config) (SignatureSubmitResult, error)
	// ResubmitSignature updates a previously rejected signature application
	// (UpdateSmsSign) and sends it back for review.
	ResubmitSignature(ctx context.Context, req SignatureSubmitRequest, cfg Config) (SignatureSubmitResult, error)
	// QuerySignature fetches the provider review status of a signature.
	QuerySignature(ctx context.Context, signName string, cfg Config) (SignatureStatusResult, error)
	// SubmitTemplate applies for provider review of a template (CreateSmsTemplate).
	SubmitTemplate(ctx context.Context, req TemplateSubmitRequest, cfg Config) (TemplateSubmitResult, error)
	// ResubmitTemplate updates a previously rejected template application
	// (UpdateSmsTemplate, located by req.TemplateCode) and sends it back.
	ResubmitTemplate(ctx context.Context, req TemplateSubmitRequest, cfg Config) (TemplateSubmitResult, error)
	// QueryTemplate fetches the provider review status of a template.
	QueryTemplate(ctx context.Context, templateCode string, cfg Config) (TemplateStatusResult, error)
	// ListSignatures returns every signature the provider account knows
	// (QuerySmsSignList, all pages); entries with an unknown review status are
	// omitted.
	ListSignatures(ctx context.Context, cfg Config) ([]SignatureListing, error)
	// ListTemplates returns every template the provider account knows
	// (QuerySmsTemplateList, all pages); entries with an unknown review status
	// are omitted.
	ListTemplates(ctx context.Context, cfg Config) ([]TemplateListing, error)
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
