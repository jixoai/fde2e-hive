// Package apierr is the single source of the Hive API error contract.
//
// Every non-2xx response uses:
//
//	{ "code": "E_*", "message": "<human readable>", "hint": "...", "action": "...", "technical": {...} }
//
// `code` is a stable machine identifier (the enum is exported to the OpenAPI
// document from AllCodes), `message` is the sentence shown to users, and
// `technical` carries detail that only belongs behind a "technical details"
// disclosure (never credentials or raw password input).
package apierr

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Code is a stable machine-readable error identifier.
type Code string

// The error-code catalog. Add new codes here only; the OpenAPI `Error.code`
// enum is derived from AllCodes, so the Go constants and the published
// contract cannot drift.
const (
	CodeValidation             Code = "E_VALIDATION"
	CodeUnauthenticated        Code = "E_UNAUTHENTICATED"
	CodeForbidden              Code = "E_FORBIDDEN"
	CodeOriginForbidden        Code = "E_ORIGIN_FORBIDDEN"
	CodePasswordChangeRequired Code = "E_PASSWORD_CHANGE_REQUIRED"
	CodeInvalidCredentials     Code = "E_INVALID_CREDENTIALS"
	CodeInitialPasswordExpired Code = "E_INITIAL_PASSWORD_EXPIRED"
	CodeAccountBanned          Code = "E_ACCOUNT_BANNED"
	CodeRateLimited            Code = "E_RATE_LIMITED"
	CodeNotFound               Code = "E_NOT_FOUND"
	CodeConflict               Code = "E_CONFLICT"
	CodeBandwidthExhausted     Code = "E_BANDWIDTH_EXHAUSTED"
	// CodeCredentialNotRevealable: the endpoint predates sealed credential
	// storage (token_sealed IS NULL). The user rotates the token once to make
	// the credentials revealable again.
	CodeCredentialNotRevealable Code = "E_CREDENTIAL_NOT_REVEALABLE"
	CodeUnavailable             Code = "E_UNAVAILABLE"
	CodeInternal                Code = "E_INTERNAL"
	// External application (Bugsink / Skills) integration codes. The app BFF
	// never forwards upstream error text: these three codes are the whole
	// user-visible contract for a dependency that is missing, refusing, or
	// broken.
	CodeAppNotConfigured  Code = "E_APP_NOT_CONFIGURED"
	CodeAppUpstreamDenied Code = "E_APP_UPSTREAM_DENIED"
	CodeAppUnavailable    Code = "E_APP_UNAVAILABLE"
	// Mail control-plane codes.
	CodeMailNotFound          Code = "E_MAIL_NOT_FOUND"
	CodeMailAddressConflict   Code = "E_MAIL_ADDRESS_CONFLICT"
	CodeMailPending           Code = "E_MAIL_PENDING"
	CodeMailEngineUnavailable Code = "E_MAIL_ENGINE_UNAVAILABLE"
	// Webmail BFF codes. Domain failures at the BFF/JMAP boundary use these;
	// framework-level authentication/validation keep E_UNAUTHENTICATED /
	// E_VALIDATION.
	CodeWebmailUnavailable    Code = "E_WEBMAIL_UNAVAILABLE"
	CodeWebmailMailboxMissing Code = "E_WEBMAIL_MAILBOX_MISSING"
	CodeWebmailMailboxPending Code = "E_WEBMAIL_MAILBOX_PENDING"
	CodeWebmailForbidden      Code = "E_WEBMAIL_FORBIDDEN"
	CodeWebmailAccountInvalid Code = "E_WEBMAIL_ACCOUNT_INVALID"
	CodeWebmailNotFound       Code = "E_WEBMAIL_NOT_FOUND"
	CodeWebmailInvalid        Code = "E_WEBMAIL_INVALID"
	CodeWebmailTooLarge       Code = "E_WEBMAIL_TOO_LARGE"
	CodeWebmailRateLimited    Code = "E_WEBMAIL_RATE_LIMITED"
	CodeWebmailSendLimit      Code = "E_WEBMAIL_SEND_LIMIT"
	CodeWebmailAuth           Code = "E_WEBMAIL_AUTH"
	CodeWebmailUpstream       Code = "E_WEBMAIL_UPSTREAM"
	CodeWebmailSendFailed     Code = "E_WEBMAIL_SEND_FAILED"
	// Contact-hub code. The public form returns this (422) when a personal lead
	// is missing company/contact/message; generic field errors stay E_VALIDATION.
	CodeContactIncompletePersonal Code = "E_CONTACT_INCOMPLETE_PERSONAL"
	// SMS provider code: the upstream vendor rejected the request (signature,
	// template, quota, flow control). The message is mapped from the vendor
	// code; the raw provider code travels in technical details only.
	CodeSmsProvider Code = "E_SMS_PROVIDER"
	// Trade points P2P codes (change trade-points-p2p).
	CodeTradeActivePending Code = "E_TRADE_ACTIVE_PENDING"
	CodeTradeIntentExpired Code = "E_TRADE_INTENT_EXPIRED"
	CodeTradeInvalidState  Code = "E_TRADE_INVALID_STATE"
	// CodePointsBalanceTooLarge is the internal per-account ledger guard: the
	// wallet balance would exceed the maximum single-account bookkeeping value.
	// It carries no Magpie cap semantics.
	CodePointsBalanceTooLarge   Code = "E_POINTS_BALANCE_TOO_LARGE"
	CodeInsufficientPoints      Code = "E_INSUFFICIENT_POINTS"
	CodeChannelSignatureInvalid Code = "E_CHANNEL_SIGNATURE_INVALID"
	// Generic Aliyun provider code: credential validation (STS) and DNS
	// (AliDNS) failures with fixed user-facing text (never the upstream
	// Message).
	CodeAliyunProvider Code = "E_ALIYUN_PROVIDER"
	// Generic cloud-resource provider code (UCloud V1 inventory scan and
	// lifecycle actions): fixed user-facing text with a stable provider code;
	// the upstream Message is never echoed.
	CodeCloudProvider Code = "E_CLOUD_PROVIDER"
	// PAY (交易) control-plane codes. They use the pay_* spelling of the
	// domain layer's pay.Error codes so clients can match the PAY contract
	// (spec pay-platform) without translation.
	CodePayNotConfigured            Code = "pay_not_configured"
	CodePayInvalid                  Code = "pay_invalid"
	CodePayNotFound                 Code = "pay_not_found"
	CodePayConflict                 Code = "pay_conflict"
	CodePayIdempotencyConflict      Code = "pay_idempotency_conflict"
	CodePayMerchantOrderConflict    Code = "pay_merchant_order_no_conflict"
	CodePayChannelUnavailable       Code = "pay_channel_unavailable"
	CodePayChannelKindUnimplemented Code = "pay_channel_kind_unimplemented"
	CodePaySlotsExhausted           Code = "pay_slots_exhausted"
	CodePaySitePaused               Code = "pay_site_paused"
	CodePayWebhookDisabled          Code = "pay_webhook_disabled"
	CodePayWebhookTargetInvalid     Code = "pay_webhook_target_invalid"
	CodePayReconcileConflict        Code = "pay_reconcile_conflict"
	CodePaySecretForbidden          Code = "pay_secret_forbidden"
	CodePayEventRevoked             Code = "pay_event_revoked"
	CodePayDeliveryAlreadySucceeded Code = "pay_delivery_already_succeeded"
	CodePayRateLimited              Code = "pay_rate_limited"
	CodePayInternal                 Code = "pay_internal"
	// Organization self-service creation is disabled: external customers must
	// submit an org_creation_request reviewed by an internal admin
	// (change hive-account-domains delta; reason org_creation_requires_review).
	CodeOrgCreationRequiresReview Code = "E_ORG_CREATION_REQUIRES_REVIEW"
	// Avatar upload body exceeds the 50 KiB (51200 bytes) hard limit
	// (change feat-account-avatar-upload).
	CodeAvatarTooLarge Code = "E_AVATAR_TOO_LARGE"
	// Center registry publish is not configured on this deployment
	// (CENTER_PUBLISH_DIR empty): management rows are still editable, but
	// publishing answers 503 with a readable hint.
	CodeCenterPublishUnconfigured Code = "E_CENTER_PUBLISH_UNCONFIGURED"
	// Center icon upload exceeds the 8 MiB master budget (typed 413; distinct
	// from the generic E_VALIDATION so the UI can guide compression).
	CodeCenterIconTooLarge Code = "E_CENTER_ICON_TOO_LARGE"
	// Center icon publish targets a key whose icon is already generated by the
	// main-repo center CI pipeline (catalog/library entry); Hive's local ladder
	// is a different hash namespace and must not overwrite it.
	CodeCenterIconOwnedByCI Code = "E_CENTER_ICON_OWNED_BY_CI"
	// Center icon upload body read timed out (huma BodyReadTimeout 60s).
	CodeCenterIconTimeout Code = "E_CENTER_ICON_TIMEOUT"
)

// AllCodes is the published catalog (order is the order shown in OpenAPI).
var AllCodes = []Code{
	CodeValidation,
	CodeUnauthenticated,
	CodeForbidden,
	CodeOriginForbidden,
	CodePasswordChangeRequired,
	CodeInvalidCredentials,
	CodeInitialPasswordExpired,
	CodeAccountBanned,
	CodeRateLimited,
	CodeNotFound,
	CodeConflict,
	CodeBandwidthExhausted,
	CodeCredentialNotRevealable,
	CodeUnavailable,
	CodeInternal,
	CodeAppNotConfigured,
	CodeAppUpstreamDenied,
	CodeAppUnavailable,
	CodeMailNotFound,
	CodeMailAddressConflict,
	CodeMailPending,
	CodeMailEngineUnavailable,
	CodeWebmailUnavailable,
	CodeWebmailMailboxMissing,
	CodeWebmailMailboxPending,
	CodeWebmailForbidden,
	CodeWebmailAccountInvalid,
	CodeWebmailNotFound,
	CodeWebmailInvalid,
	CodeWebmailTooLarge,
	CodeWebmailRateLimited,
	CodeWebmailSendLimit,
	CodeWebmailAuth,
	CodeWebmailUpstream,
	CodeWebmailSendFailed,
	CodeContactIncompletePersonal,
	CodeSmsProvider,
	CodeTradeActivePending,
	CodeTradeIntentExpired,
	CodeTradeInvalidState,
	CodePointsBalanceTooLarge,
	CodeInsufficientPoints,
	CodeChannelSignatureInvalid,
	CodeAliyunProvider,
	CodeCloudProvider,
	CodePayNotConfigured,
	CodePayInvalid,
	CodePayNotFound,
	CodePayConflict,
	CodePayIdempotencyConflict,
	CodePayMerchantOrderConflict,
	CodePayChannelUnavailable,
	CodePayChannelKindUnimplemented,
	CodePaySlotsExhausted,
	CodePaySitePaused,
	CodePayWebhookDisabled,
	CodePayWebhookTargetInvalid,
	CodePayReconcileConflict,
	CodePaySecretForbidden,
	CodePayEventRevoked,
	CodePayDeliveryAlreadySucceeded,
	CodePayRateLimited,
	CodePayInternal,
	CodeOrgCreationRequiresReview,
	CodeAvatarTooLarge,
	CodeCenterPublishUnconfigured,
	CodeCenterIconTooLarge,
	CodeCenterIconOwnedByCI,
	CodeCenterIconTimeout,
}

// Detail is one machine-readable validation/structure detail.
type Detail struct {
	Message  string `json:"message" doc:"细节说明（技术信息，可折叠展示）"`
	Location string `json:"location,omitempty" doc:"出错的字段位置，例如 body.password"`
}

// Technical carries the raw values behind a human error. It must never contain
// passwords, cookies, session tokens or API token plaintext.
type Technical struct {
	Details []Detail `json:"details,omitempty" doc:"逐字段的技术细节"`
}

// Error is both the API response body and a huma StatusError. The unexported
// status keeps the HTTP status out of the serialized body.
type Error struct {
	Code      Code       `json:"code" doc:"稳定的机器可读错误码（E_* 枚举）"`
	Message   string     `json:"message" doc:"给用户看的中文说明"`
	Hint      string     `json:"hint,omitempty" doc:"可选提示：为什么会发生"`
	Action    string     `json:"action,omitempty" doc:"可选建议动作：下一步做什么"`
	Technical *Technical `json:"technical,omitempty" doc:"技术详情（可折叠展示；绝不含凭据）"`
	// Details carries optional structured machine-readable context that is
	// safe to expose at the top level (e.g. existingIntentId on a trade
	// conflict). It must never contain credentials or secrets.
	Details any `json:"details,omitempty" doc:"结构化附加信息（如冲突的既有意图 id；绝不含凭据）"`

	status int
}

// New builds an error with the given HTTP status, code and human message.
func New(status int, code Code, message string) *Error {
	return &Error{Code: code, Message: message, status: status}
}

// WithHint adds a user-facing hint.
func (e *Error) WithHint(hint string) *Error {
	e.Hint = hint
	return e
}

// WithAction adds a user-facing suggested action.
func (e *Error) WithAction(action string) *Error {
	e.Action = action
	return e
}

// WithDetails attaches technical field details.
func (e *Error) WithDetails(details ...Detail) *Error {
	e.Technical = &Technical{Details: details}
	return e
}

// WithTechnical attaches a technical payload.
func (e *Error) WithTechnical(t *Technical) *Error {
	e.Technical = t
	return e
}

// WithDetailsObject attaches a top-level structured details payload.
func (e *Error) WithDetailsObject(details any) *Error {
	e.Details = details
	return e
}

// Error implements error.
func (e *Error) Error() string { return e.Message }

// GetStatus implements huma.StatusError.
func (e *Error) GetStatus() int { return e.status }

// Status returns the HTTP status code. It is exported for callers outside the
// package that need to branch (e.g. tests).
func (e *Error) Status() int { return e.status }

// Write writes e as the response body with the matching status code. It is
// used by middleware that runs outside huma's request pipeline.
func Write(w http.ResponseWriter, e *Error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(e.status)
	if err := json.NewEncoder(w).Encode(e); err != nil {
		// The connection is already committed; nothing sensible can be done.
		return
	}
}

// Writef is a small convenience for internal errors used in middleware.
func Writef(w http.ResponseWriter, status int, code Code, format string, args ...any) {
	Write(w, New(status, code, fmt.Sprintf(format, args...)))
}
