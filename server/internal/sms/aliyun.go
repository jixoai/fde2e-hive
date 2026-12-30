package sms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/aliyunrpc"
)

// AliyunProvider adapts Alibaba Cloud Dysmsapi (2017-05-25). Signing and the
// shared RPC transport live in internal/aliyunrpc; this adapter owns the SMS
// actions and SMS-specific error mapping.
type AliyunProvider struct {
	// HTTPClient defaults to a bounded client. Tests inject a client whose
	// transport targets an httptest server via cfg.Endpoint.
	HTTPClient *http.Client
	// Now overrides the clock for deterministic signing tests.
	Now func() time.Time
}

const (
	aliyunAPIVersion      = "2017-05-25"
	aliyunDefaultEndpoint = "https://dysmsapi.aliyuncs.com/"
	aliyunRegionDefault   = "cn-hangzhou"
)

func (p *AliyunProvider) Name() string { return ProviderAliyun }

func (p *AliyunProvider) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now().UTC()
}

func (p *AliyunProvider) endpoint(cfg Config) string {
	ep := strings.TrimSpace(cfg.Endpoint)
	if ep == "" {
		ep = aliyunDefaultEndpoint
	}
	return ep
}

func (p *AliyunProvider) region(cfg Config) string {
	if r := strings.TrimSpace(cfg.RegionID); r != "" {
		return r
	}
	return aliyunRegionDefault
}

// aliyunPercentEncode keeps the historical test-facing helper; encoding lives
// in aliyunrpc so SMS and other services share one implementation.
func aliyunPercentEncode(value string) string { return aliyunrpc.PercentEncode(value) }

// AliyunSign computes the RPC HMAC-SHA1 signature for params (action/version
// parameter set) using the shared aliyunrpc POST signature scheme.
func AliyunSign(params map[string]string, accessKeySecret string) string {
	return aliyunrpc.Sign(params, accessKeySecret)
}

type aliyunEnvelope struct {
	Code      string `json:"Code"`
	Message   string `json:"Message"`
	RequestID string `json:"RequestId"`
	BizID     string `json:"BizId"`
	// QuerySendDetails fields
	SmsSendDetailDTOs *struct {
		SmsSendDetailDTO []aliyunSendDetail `json:"SmsSendDetailDTO"`
	} `json:"SmsSendDetailDTOs"`
	// CreateSmsSign / GetSmsSign / CreateSmsTemplate / GetSmsTemplate fields.
	// AuditInfo (upstream reject reason text) is deliberately NOT decoded:
	// the adapter only maps the numeric review status and never stores,
	// logs or returns upstream audit text.
	SignName        string              `json:"SignName"`
	SignStatus      *aliyunStatusNumber `json:"SignStatus"`
	TemplateCode    string              `json:"TemplateCode"`
	TemplateName    string              `json:"TemplateName"`
	TemplateStatus  *aliyunStatusNumber `json:"TemplateStatus"`
	RelatedSignName string              `json:"RelatedSignName"`
	// List response fields (QuerySmsSignList / QuerySmsTemplateList). The
	// list body is a top-level JSON array on both APIs; some older doc
	// samples wrap it as {"SmsSign":[...]}. Both shapes decode via the custom
	// unmarshaler below. Reason/RejectInfo (upstream audit text) is never
	// decoded, stored, logged or returned.
	TotalCount      int             `json:"TotalCount"`
	CurrentPage     int             `json:"CurrentPage"`
	PageSize        int             `json:"PageSize"`
	SmsSignList     json.RawMessage `json:"SmsSignList"`
	SmsTemplateList json.RawMessage `json:"SmsTemplateList"`
}

// aliyunSignList decodes QuerySmsSignList rows, tolerating both the documented
// top-level array and the legacy {"SmsSign":[...]} wrapper.
type aliyunSignListItem struct {
	SignName    string `json:"SignName"`
	AuditStatus string `json:"AuditStatus"`
}

type aliyunTemplateListItem struct {
	TemplateCode      string `json:"TemplateCode"`
	TemplateName      string `json:"TemplateName"`
	TemplateContent   string `json:"TemplateContent"`
	AuditStatus       string `json:"AuditStatus"`
	OuterTemplateType *int   `json:"OuterTemplateType"`
	TemplateType      *int   `json:"TemplateType"`
	SignatureName     string `json:"SignatureName"`
	RelatedSignName   string `json:"RelatedSignName"`
}

// MapListAuditStatus maps a Dysmsapi list AuditStatus string onto the neutral
// vocabulary: AUDIT_STATE_INIT→submitted, AUDIT_STATE_PASS→approved,
// AUDIT_STATE_NOT_PASS→rejected, AUDIT_SATE_CANCEL/AUDIT_STATE_CANCEL→disabled.
func MapListAuditStatus(raw string) (string, bool) {
	switch strings.TrimSpace(raw) {
	case "AUDIT_STATE_INIT":
		return StatusSubmitted, true
	case "AUDIT_STATE_PASS":
		return StatusApproved, true
	case "AUDIT_STATE_NOT_PASS":
		return StatusRejected, true
	case "AUDIT_SATE_CANCEL", "AUDIT_STATE_CANCEL":
		return StatusDisabled, true
	}
	return "", false
}

// mapListTemplateCategory maps the provider template type onto the neutral
// category. OuterTemplateType is the documented outward enum (0 otp,
// 1 notification, 2 marketing, 3 international); TemplateType uses the
// internal enum (0 notification, 1 marketing, 2 verification, 6 international).
func mapListTemplateCategory(outer, inner *int) (string, bool) {
	if outer != nil {
		switch *outer {
		case 0:
			return CategoryOTP, true
		case 1:
			return CategoryNotification, true
		case 2:
			return CategoryMarketing, true
		}
	}
	if inner != nil {
		switch *inner {
		case 0:
			return CategoryNotification, true
		case 1:
			return CategoryMarketing, true
		case 2:
			return CategoryOTP, true
		}
	}
	return "", false
}

// decodeSignListRows extracts the signature rows from SmsSignList raw JSON.
func decodeSignListRows(raw json.RawMessage) ([]aliyunSignListItem, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var rows []aliyunSignListItem
	if err := json.Unmarshal(raw, &rows); err == nil {
		return rows, nil
	}
	var wrapped struct {
		SmsSign []aliyunSignListItem `json:"SmsSign"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.SmsSign, nil
}

// decodeTemplateListRows extracts the template rows from SmsTemplateList raw
// JSON (documented top-level array or legacy {"SmsTemplate":[...]} wrapper).
func decodeTemplateListRows(raw json.RawMessage) ([]aliyunTemplateListItem, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var rows []aliyunTemplateListItem
	if err := json.Unmarshal(raw, &rows); err == nil {
		return rows, nil
	}
	var wrapped struct {
		SmsTemplate []aliyunTemplateListItem `json:"SmsTemplate"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.SmsTemplate, nil
}

// aliyunStatusNumber accepts the Dysmsapi review status encoded either as a
// JSON number (GetSmsSign SignStatus) or as a JSON string (GetSmsTemplate
// TemplateStatus), normalizing both to a decimal string.
type aliyunStatusNumber string

func (s *aliyunStatusNumber) UnmarshalJSON(data []byte) error {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	switch v := raw.(type) {
	case nil:
		*s = ""
	case float64:
		*s = aliyunStatusNumber(jsonNumberString(v))
	case string:
		*s = aliyunStatusNumber(strings.TrimSpace(v))
	default:
		return errors.New("aliyun status: unexpected JSON type")
	}
	return nil
}

func jsonNumberString(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%v", v)
}

// MapAuditStatus maps an Aliyun Dysmsapi review status code onto the neutral
// Hive status vocabulary: 0→submitted, 1→approved, 2→rejected, 10→disabled.
func MapAuditStatus(raw string) (string, bool) {
	switch strings.TrimSpace(raw) {
	case "0":
		return StatusSubmitted, true
	case "1":
		return StatusApproved, true
	case "2":
		return StatusRejected, true
	case "10":
		return StatusDisabled, true
	}
	return "", false
}

type aliyunSendDetail struct {
	PhoneNum    string `json:"PhoneNum"`
	SendStatus  int    `json:"SendStatus"`
	ErrCode     string `json:"ErrCode"`
	Content     string `json:"Content"`
	SendDate    string `json:"SendDate"`
	ReceiveDate string `json:"ReceiveDate"`
	OutID       string `json:"OutId"`
}

func (p *AliyunProvider) call(ctx context.Context, action string, extra map[string]string, cfg Config) (*aliyunEnvelope, error) {
	rpcCfg := aliyunrpc.Config{
		Endpoint:        p.endpoint(cfg),
		AccessKeyID:     cfg.AccessKeyID,
		AccessKeySecret: cfg.AccessKeySecret,
		RegionID:        p.region(cfg),
		Transport:       cfg.Transport,
		HTTPClient:      p.HTTPClient,
		Now:             p.Now,
		RequireOK:       true,
	}
	env, err := aliyunrpc.Call(ctx, action, aliyunAPIVersion, extra, rpcCfg)
	if err != nil {
		var rpcErr *aliyunrpc.Error
		if errors.As(err, &rpcErr) {
			code := rpcErr.Code
			if code == "" {
				code = "invalid_response"
			}
			retryable := rpcErr.Retryable || isRetryableAliyun(code, rpcErr.HTTPStatus)
			return envelopeFromRPC(env), &ErrProviderError{
				Provider:  ProviderAliyun,
				Code:      code,
				Message:   aliyunErrorMessage(code),
				Retryable: retryable,
			}
		}
		return envelopeFromRPC(env), err
	}
	parsed := envelopeFromRPC(env)
	if parsed == nil {
		return &aliyunEnvelope{}, nil
	}
	if len(env.Raw) > 0 {
		if decodeErr := json.Unmarshal(env.Raw, parsed); decodeErr != nil {
			return parsed, &ErrProviderError{
				Provider: ProviderAliyun,
				Code:     "invalid_response",
				Message:  aliyunErrorMessage("invalid_response"),
			}
		}
	}
	return parsed, nil
}

func envelopeFromRPC(env *aliyunrpc.Envelope) *aliyunEnvelope {
	if env == nil {
		return nil
	}
	out := &aliyunEnvelope{Code: env.Code, Message: env.Message, RequestID: env.RequestID}
	if len(env.Raw) > 0 {
		_ = json.Unmarshal(env.Raw, out)
	}
	return out
}

func isRetryableAliyun(code string, status int) bool {
	switch code {
	case "isp.SYSTEM_ERROR", "isv.BUSINESS_LIMIT_CONTROL":
		return true
	}
	return status >= 500
}

// aliyunProviderMessages maps known provider codes to stable user-facing text.
// The raw upstream Message is never returned or stored: it can echo
// PhoneNumbers or TemplateParam and would put PII back into API responses and
// the database. It is also the single whitelist of codes that may be echoed in
// API hints (see PublicProviderCode): unknown identifiers are never reflected.
var aliyunProviderMessages = map[string]string{
	"isv.SMS_SIGN_NAME_ILLEGAL":       "签名不可用或未审核通过",
	"isv.SMS_SIGNATURE_ILLEGAL":       "签名不可用或未审核通过",
	"isv.SMS_SIGN_ILLEGAL":            "签名不可用或未审核通过",
	"isv.SIGN_STATE_ILLEGAL":          "签名不可用或未审核通过",
	"isv.SMS_TEMPLATE_ILLEGAL":        "模板不可用、未审核或参数不匹配",
	"isv.TEMPLATE_MISSING_PARAMETERS": "模板不可用、未审核或参数不匹配",
	"isv.SMS_SIGNATURE_SCENE_ILLEGAL": "签名与模板场景不匹配",
	"isv.MOBILE_NUMBER_ILLEGAL":       "手机号格式不正确",
	"isv.MOBILE_COUNT_OVER_LIMIT":     "单次号码数超过上限",
	"isv.BUSINESS_LIMIT_CONTROL":      "触发流控或额度限制",
	"isv.DAY_LIMIT_CONTROL":           "触发流控或额度限制",
	"isv.MONTH_LIMIT_CONTROL":         "触发流控或额度限制",
	"isv.OUT_OF_SERVICE":              "短信额度不足或服务未开通",
	"isv.AMOUNT_NOT_ENOUGH":           "短信额度不足或服务未开通",
	"isv.BLACK_KEY_CONTROL_LIMIT":     "号码在黑名单中",
	"isp.RAM_PERMISSION_DENY":         "AccessKey 权限不足",
	"NoPermission":                    "AccessKey 权限不足",
	"isv.RAM_PERMISSION_DENY":         "AccessKey 权限不足",
	"UnsupportedHTTPMethod":           "阿里云接口不支持该请求方法",
	"invalid_response":                "阿里云短信服务响应异常",
	"transport_error":                 "无法连接阿里云短信服务",
	// Signature / template application review errors (create/update).
	"InvalidSignName.Duplicate": "签名名称已存在",
	"SignNameExist":             "签名名称已存在",
	"TemplateNameExist":         "模板名称已存在",
	"TemplateName.Duplicate":    "模板名称已存在",
	"SmsContent.Illegal":        "模板内容不符合阿里云规范",
	"TemplateContent.Illegal":   "模板内容不符合阿里云规范",
	"InvalidSignName":           "签名名称不符合阿里云规范",
	"SignName.Illegal":          "签名名称不符合阿里云规范",
}

// aliyunErrorMessage maps known provider codes to fixed user-facing text; any
// unknown code falls through to the generic sentence.
func aliyunErrorMessage(code string) string {
	if text, ok := aliyunProviderMessages[code]; ok {
		return text
	}
	return "阿里云短信服务拒绝请求"
}

// PublicProviderCode reports whether code is a known provider code that may be
// echoed in API hints/diagnostics. The code is normalized first as defense in
// depth; unknown identifiers and the generic "provider_error" placeholder are
// omitted so unreviewed upstream text can never be reflected.
func PublicProviderCode(code string) (string, bool) {
	v := aliyunrpc.NormalizeCode(code)
	if v == "" || v == "provider_error" {
		return "", false
	}
	if _, ok := aliyunProviderMessages[v]; !ok {
		return "", false
	}
	return v, true
}

// Send calls SendSms for one phone number with one set of template params.
func (p *AliyunProvider) Send(ctx context.Context, req SendRequest, cfg Config) (SendResult, error) {
	paramsJSON, err := json.Marshal(req.TemplateParam)
	if err != nil {
		return SendResult{}, &ErrProviderError{Provider: ProviderAliyun, Code: "invalid_request", Message: "模板参数无法序列化"}
	}
	extra := map[string]string{
		"PhoneNumbers":  req.To,
		"SignName":      req.SignName,
		"TemplateCode":  req.TemplateCode,
		"TemplateParam": string(paramsJSON),
		"OutId":         req.OutID,
	}
	env, callErr := p.call(ctx, "SendSms", extra, cfg)
	if callErr != nil {
		var pe *ErrProviderError
		if errors.As(callErr, &pe) {
			return SendResult{Accepted: false, ErrorCode: pe.Code, ErrorMessage: pe.Message, Retryable: pe.Retryable}, nil
		}
		return SendResult{}, callErr
	}
	return SendResult{
		Accepted:      env.Code == "OK",
		ProviderMsgID: env.BizID,
		ProviderReqID: env.RequestID,
		ErrorCode:     "",
		ErrorMessage:  "",
		Retryable:     false,
		Raw:           map[string]any{"code": env.Code, "bizId": env.BizID, "requestId": env.RequestID},
	}, nil
}

// QueryStatus calls QuerySendDetails for one phone number + biz id + send date.
func (p *AliyunProvider) QueryStatus(ctx context.Context, req QueryStatusRequest, cfg Config) (QueryStatusResult, error) {
	sendDate := req.SendDate
	if sendDate.IsZero() {
		sendDate = p.now()
	}
	extra := map[string]string{
		"PhoneNumber": req.To,
		"SendDate":    sendDate.UTC().Format("20060102"),
		"BizId":       req.ProviderMsgID,
		"PageSize":    "10",
		"CurrentPage": "1",
	}
	env, callErr := p.call(ctx, "QuerySendDetails", extra, cfg)
	if callErr != nil {
		var pe *ErrProviderError
		if errors.As(callErr, &pe) {
			return QueryStatusResult{}, pe
		}
		return QueryStatusResult{}, callErr
	}
	if env.SmsSendDetailDTOs == nil || len(env.SmsSendDetailDTOs.SmsSendDetailDTO) == 0 {
		return QueryStatusResult{Found: false}, nil
	}
	var detail aliyunSendDetail
	matched := false
	for _, d := range env.SmsSendDetailDTOs.SmsSendDetailDTO {
		if req.To != "" && d.PhoneNum != "" && d.PhoneNum != req.To {
			continue
		}
		detail = d
		matched = true
		break
	}
	if !matched {
		return QueryStatusResult{Found: false}, nil
	}
	res := QueryStatusResult{Found: true, ErrorCode: aliyunrpc.NormalizeCode(detail.ErrCode)}
	switch detail.SendStatus {
	case 3:
		// Delivered is a success, not an error: leave error_code/error_message empty.
		res.Status = StatusDelivered
		res.ErrorCode = ""
	case 2:
		res.Status = StatusDeliveryFailed
		res.ErrorCode = aliyunrpc.NormalizeCode(detail.ErrCode)
		res.ErrorMessage = aliyunErrorMessage(res.ErrorCode)
	default:
		res.Status = StatusSent
		res.ErrorCode = ""
	}
	return res, nil
}

// Check calls QuerySmsSignList with a tiny page as a read-only credential probe.
func (p *AliyunProvider) Check(ctx context.Context, cfg Config) error {
	_, err := p.call(ctx, "QuerySmsSignList", map[string]string{"PageIndex": "1", "PageSize": "1"}, cfg)
	if err != nil {
		var pe *ErrProviderError
		if errors.As(err, &pe) {
			return pe
		}
		return err
	}
	return nil
}

// providerCallError converts an adapter call failure into the fixed provider
// error contract (never upstream Message text).
func providerCallError(err error) error {
	var pe *ErrProviderError
	if errors.As(err, &pe) {
		return pe
	}
	return err
}

func invalidResponseError() *ErrProviderError {
	return &ErrProviderError{
		Provider: ProviderAliyun,
		Code:     "invalid_response",
		Message:  aliyunErrorMessage("invalid_response"),
	}
}

// signatureParams builds the shared create/update parameter set for a
// signature application (CreateSmsSign / UpdateSmsSign both address the sign
// by SignName; UpdateSmsSign is used when resubmitting a rejected signature).
func signatureParams(req SignatureSubmitRequest) map[string]string {
	extra := map[string]string{
		"SignName":        req.SignName,
		"SignSource":      fmt.Sprintf("%d", req.SignSource),
		"QualificationId": fmt.Sprintf("%d", req.QualificationID),
	}
	if req.SignType != nil {
		extra["SignType"] = fmt.Sprintf("%d", *req.SignType)
	}
	if strings.TrimSpace(req.Remark) != "" {
		extra["Remark"] = strings.TrimSpace(req.Remark)
	}
	return extra
}

// templateParams builds the shared create/update parameter set for a template
// application (CreateSmsTemplate / UpdateSmsTemplate).
func templateParams(req TemplateSubmitRequest) map[string]string {
	extra := map[string]string{
		"TemplateName":    req.TemplateName,
		"TemplateContent": req.TemplateContent,
		"TemplateType":    fmt.Sprintf("%d", req.TemplateType),
		"RelatedSignName": req.RelatedSignName,
	}
	if strings.TrimSpace(req.Remark) != "" {
		extra["Remark"] = strings.TrimSpace(req.Remark)
	}
	if strings.TrimSpace(req.TemplateRule) != "" {
		extra["TemplateRule"] = req.TemplateRule
	}
	return extra
}

// SubmitSignature calls CreateSmsSign for one signature application.
func (p *AliyunProvider) SubmitSignature(ctx context.Context, req SignatureSubmitRequest, cfg Config) (SignatureSubmitResult, error) {
	env, callErr := p.call(ctx, "CreateSmsSign", signatureParams(req), cfg)
	if callErr != nil {
		return SignatureSubmitResult{}, providerCallError(callErr)
	}
	if env == nil || (strings.TrimSpace(env.SignName) == "" && strings.TrimSpace(env.RequestID) == "") {
		return SignatureSubmitResult{}, invalidResponseError()
	}
	signName := strings.TrimSpace(env.SignName)
	if signName == "" {
		signName = req.SignName
	}
	return SignatureSubmitResult{SignName: signName, RequestID: env.RequestID}, nil
}

// ResubmitSignature calls UpdateSmsSign for a previously rejected signature
// application (CreateSmsSign would be rejected as a duplicate name).
func (p *AliyunProvider) ResubmitSignature(ctx context.Context, req SignatureSubmitRequest, cfg Config) (SignatureSubmitResult, error) {
	env, callErr := p.call(ctx, "UpdateSmsSign", signatureParams(req), cfg)
	if callErr != nil {
		return SignatureSubmitResult{}, providerCallError(callErr)
	}
	if env == nil || (strings.TrimSpace(env.SignName) == "" && strings.TrimSpace(env.RequestID) == "") {
		return SignatureSubmitResult{}, invalidResponseError()
	}
	signName := strings.TrimSpace(env.SignName)
	if signName == "" {
		signName = req.SignName
	}
	return SignatureSubmitResult{SignName: signName, RequestID: env.RequestID}, nil
}

// QuerySignature calls GetSmsSign and maps the numeric review status. Upstream
// AuditInfo (reject reason text) is never decoded, stored, logged or returned.
func (p *AliyunProvider) QuerySignature(ctx context.Context, signName string, cfg Config) (SignatureStatusResult, error) {
	env, callErr := p.call(ctx, "GetSmsSign", map[string]string{"SignName": signName}, cfg)
	if callErr != nil {
		return SignatureStatusResult{}, providerCallError(callErr)
	}
	if env == nil || env.SignStatus == nil {
		return SignatureStatusResult{}, invalidResponseError()
	}
	status, ok := MapAuditStatus(string(*env.SignStatus))
	if !ok {
		return SignatureStatusResult{}, invalidResponseError()
	}
	name := strings.TrimSpace(env.SignName)
	if name == "" {
		name = signName
	}
	return SignatureStatusResult{SignName: name, Status: status}, nil
}

// SubmitTemplate calls CreateSmsTemplate for one template application.
func (p *AliyunProvider) SubmitTemplate(ctx context.Context, req TemplateSubmitRequest, cfg Config) (TemplateSubmitResult, error) {
	env, callErr := p.call(ctx, "CreateSmsTemplate", templateParams(req), cfg)
	if callErr != nil {
		return TemplateSubmitResult{}, providerCallError(callErr)
	}
	if env == nil || strings.TrimSpace(env.TemplateCode) == "" {
		return TemplateSubmitResult{}, invalidResponseError()
	}
	return TemplateSubmitResult{TemplateCode: strings.TrimSpace(env.TemplateCode)}, nil
}

// ResubmitTemplate calls UpdateSmsTemplate for a previously rejected template
// application, addressed by the stored provider template code.
func (p *AliyunProvider) ResubmitTemplate(ctx context.Context, req TemplateSubmitRequest, cfg Config) (TemplateSubmitResult, error) {
	code := strings.TrimSpace(req.TemplateCode)
	if code == "" {
		return TemplateSubmitResult{}, &ErrProviderError{
			Provider: ProviderAliyun, Code: "invalid_request", Message: "缺少待更新模板的上游 templateCode",
		}
	}
	extra := templateParams(req)
	extra["TemplateCode"] = code
	env, callErr := p.call(ctx, "UpdateSmsTemplate", extra, cfg)
	if callErr != nil {
		return TemplateSubmitResult{}, providerCallError(callErr)
	}
	if env == nil || (strings.TrimSpace(env.TemplateCode) == "" && strings.TrimSpace(env.RequestID) == "") {
		return TemplateSubmitResult{}, invalidResponseError()
	}
	return TemplateSubmitResult{TemplateCode: strings.TrimSpace(env.TemplateCode)}, nil
}

// QueryTemplate calls GetSmsTemplate and maps the review status. Upstream
// AuditInfo (reject reason text) is never decoded, stored, logged or returned.
func (p *AliyunProvider) QueryTemplate(ctx context.Context, templateCode string, cfg Config) (TemplateStatusResult, error) {
	env, callErr := p.call(ctx, "GetSmsTemplate", map[string]string{"TemplateCode": templateCode}, cfg)
	if callErr != nil {
		return TemplateStatusResult{}, providerCallError(callErr)
	}
	if env == nil || env.TemplateStatus == nil {
		return TemplateStatusResult{}, invalidResponseError()
	}
	status, ok := MapAuditStatus(string(*env.TemplateStatus))
	if !ok {
		return TemplateStatusResult{}, invalidResponseError()
	}
	code := strings.TrimSpace(env.TemplateCode)
	if code == "" {
		code = templateCode
	}
	return TemplateStatusResult{
		TemplateCode:    code,
		TemplateName:    strings.TrimSpace(env.TemplateName),
		RelatedSignName: strings.TrimSpace(env.RelatedSignName),
		Status:          status,
	}, nil
}

// listPageSize is the Dysmsapi list page size ceiling (1–50).
const listPageSize = 50

// listMaxPages bounds list pagination so a misbehaving upstream cannot loop
// forever (50 × 100 = 5000 rows per sync).
const listMaxPages = 100

// safeListTotal reads TotalCount/CurrentPage/PageSize for paging and guards
// malformed values.
func (p *AliyunProvider) listTotal(env *aliyunEnvelope) int {
	if env == nil || env.TotalCount < 0 {
		return 0
	}
	return env.TotalCount
}

// ListSignatures calls QuerySmsSignList across all pages and maps each row to
// a neutral SignatureListing. Rows with an unknown AuditStatus are skipped.
// Upstream Reason/RejectInfo is never decoded, so reject text cannot leak.
func (p *AliyunProvider) ListSignatures(ctx context.Context, cfg Config) ([]SignatureListing, error) {
	out := make([]SignatureListing, 0)
	for page := 1; page <= listMaxPages; page++ {
		env, callErr := p.call(ctx, "QuerySmsSignList", map[string]string{
			"PageIndex": fmt.Sprintf("%d", page),
			"PageSize":  fmt.Sprintf("%d", listPageSize),
		}, cfg)
		if callErr != nil {
			return nil, providerCallError(callErr)
		}
		if env == nil {
			return nil, invalidResponseError()
		}
		rows, decodeErr := decodeSignListRows(env.SmsSignList)
		if decodeErr != nil {
			return nil, invalidResponseError()
		}
		for _, row := range rows {
			name := strings.TrimSpace(row.SignName)
			status, ok := MapListAuditStatus(row.AuditStatus)
			if name == "" || !ok {
				continue
			}
			out = append(out, SignatureListing{SignName: name, Status: status})
		}
		total := p.listTotal(env)
		// Stop on an empty/short page, or once a known total is covered. When the
		// provider omits TotalCount (0) keep paging while full pages arrive,
		// bounded by listMaxPages.
		if len(rows) < listPageSize || (total > 0 && page*listPageSize >= total) {
			break
		}
	}
	return out, nil
}

// ListTemplates calls QuerySmsTemplateList across all pages, maps each row to
// a neutral TemplateListing (category from the documented OuterTemplateType
// with the internal TemplateType as fallback, content converted back from the
// provider ${var} dialect to the neutral {{var}} dialect). Rows with an
// unknown AuditStatus or unmappable category/type are skipped. Upstream
// Reason/RejectInfo is never decoded.
func (p *AliyunProvider) ListTemplates(ctx context.Context, cfg Config) ([]TemplateListing, error) {
	out := make([]TemplateListing, 0)
	for page := 1; page <= listMaxPages; page++ {
		env, callErr := p.call(ctx, "QuerySmsTemplateList", map[string]string{
			"PageIndex": fmt.Sprintf("%d", page),
			"PageSize":  fmt.Sprintf("%d", listPageSize),
		}, cfg)
		if callErr != nil {
			return nil, providerCallError(callErr)
		}
		if env == nil {
			return nil, invalidResponseError()
		}
		rows, decodeErr := decodeTemplateListRows(env.SmsTemplateList)
		if decodeErr != nil {
			return nil, invalidResponseError()
		}
		for _, row := range rows {
			code := strings.TrimSpace(row.TemplateCode)
			status, ok := MapListAuditStatus(row.AuditStatus)
			if code == "" || !ok {
				continue
			}
			category, catOK := mapListTemplateCategory(row.OuterTemplateType, row.TemplateType)
			if !catOK {
				continue
			}
			signName := strings.TrimSpace(row.SignatureName)
			if signName == "" {
				signName = strings.TrimSpace(row.RelatedSignName)
			}
			out = append(out, TemplateListing{
				TemplateCode:    code,
				TemplateName:    strings.TrimSpace(row.TemplateName),
				Category:        category,
				Content:         ProviderToNeutralContent(row.TemplateContent),
				RelatedSignName: signName,
				Status:          status,
			})
		}
		total := p.listTotal(env)
		// Stop on an empty/short page, or once a known total is covered. When the
		// provider omits TotalCount (0) keep paging while full pages arrive,
		// bounded by listMaxPages.
		if len(rows) < listPageSize || (total > 0 && page*listPageSize >= total) {
			break
		}
	}
	return out, nil
}
