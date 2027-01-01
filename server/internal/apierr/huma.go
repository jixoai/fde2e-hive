package apierr

import (
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// InstallHuma replaces huma's RFC 9457 error model with the Hive error
// contract. huma consults these package-level factories for every error it
// writes (validation, routing, handler errors), and `defineErrors` derives the
// OpenAPI error schema from the returned type, so overriding both keeps the
// runtime body and the published contract identical.
//
// Call this before registering operations.
func InstallHuma() {
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		return fromStatus(status, msg, errs...)
	}
	huma.NewErrorWithContext = func(ctx huma.Context, status int, msg string, errs ...error) huma.StatusError {
		// Chat 配置保存的输入类型错误（如 thinkingBudgetTokens 非整数 / temperature 非数字）
		// 属于请求体校验：对外统一 400 E_VALIDATION（与 OpenSpec chat-model-params 契约一致），
		// 而不是 huma 默认的 422。
		if status == http.StatusUnprocessableEntity && ctx != nil &&
			ctx.Method() == http.MethodPut && ctx.URL().Path == "/api/apps/chat/config" {
			status = http.StatusBadRequest
		}
		// Center icon upload: huma's body reader answers 413/408 before the
		// handler runs; map them onto the typed center errors so the UI can
		// guide the admin (master size / slow network) instead of the generic
		// "请求参数校验失败".
		if ctx != nil && ctx.Method() == http.MethodPost &&
			strings.HasPrefix(ctx.URL().Path, "/api/admin/center/icons/") {
			switch status {
			case http.StatusRequestEntityTooLarge:
				return centerIconTooLargeError()
			case http.StatusRequestTimeout:
				return centerIconTimeoutError()
			}
		}
		return fromStatus(status, msg, errs...)
	}
}

// fromStatus maps an arbitrary status/message (often produced by huma itself)
// onto the Hive contract. The original message is never used as the user
// sentence for framework errors: it can be English or leak internals. It is
// preserved as a technical detail instead.
func fromStatus(status int, msg string, errs ...error) *Error {
	code, message, hint := defaultFor(status)

	details := make([]Detail, 0, len(errs))
	for _, err := range errs {
		if err == nil {
			continue
		}
		var detailer huma.ErrorDetailer
		if errors.As(err, &detailer) {
			d := detailer.ErrorDetail()
			// Deliberately drop d.Value: it may contain the rejected password
			// or other sensitive input.
			details = append(details, Detail{Message: d.Message, Location: d.Location})
			continue
		}
		details = append(details, Detail{Message: err.Error()})
	}
	if len(details) == 0 && msg != "" && status >= 500 {
		details = append(details, Detail{Message: msg})
	}

	e := New(status, code, message).WithHint(hint)
	if len(details) > 0 {
		e = e.WithDetails(details...)
	}
	return e
}

func centerIconTooLargeError() *Error {
	return New(http.StatusRequestEntityTooLarge, CodeCenterIconTooLarge, "图标母图超过 8 MiB").
		WithHint("母图须为 8-bit、正方形 512..1536 px 的 PNG，且不超过 8 MiB").
		WithAction("请压缩或缩小母图后重新上传")
}

func centerIconTimeoutError() *Error {
	return New(http.StatusRequestTimeout, CodeCenterIconTimeout, "读取上传内容超时").
		WithHint("上传体读取超过 60 秒；请检查网络后重试").
		WithAction("请重试上传")
}

func defaultFor(status int) (Code, string, string) {
	switch {
	case status == http.StatusUnauthorized:
		return CodeUnauthenticated, "请先登录", "登录状态可能已过期"
	case status == http.StatusForbidden:
		return CodeForbidden, "没有权限执行该操作", ""
	case status == http.StatusNotFound:
		return CodeNotFound, "请求的资源不存在", ""
	case status == http.StatusConflict:
		return CodeConflict, "操作冲突，请刷新后重试", ""
	case status == http.StatusTooManyRequests:
		return CodeRateLimited, "请求过于频繁，请稍后再试", ""
	case status == http.StatusServiceUnavailable:
		return CodeUnavailable, "服务暂时不可用，请稍后重试", ""
	case status >= 400 && status < 500:
		return CodeValidation, "请求参数校验失败", "请检查输入内容后重试"
	case status >= 500:
		return CodeInternal, "服务暂时不可用，请稍后重试", ""
	default:
		return CodeInternal, "请求处理失败", ""
	}
}

// ApplyOpenAPIEnum publishes the error-code catalog on the `Error.code` schema.
// The enum is derived from AllCodes, so a new constant automatically appears in
// the generated OpenAPI document.
// DropChatConfigValidationError422 removes the auto-published 422 response from
// PUT /api/apps/chat/config: huma adds 422 to every operation with a request
// body, but this endpoint maps body-validation errors to 400 E_VALIDATION at
// runtime (InstallHuma), so the contract only advertises 400.
func DropChatConfigValidationError422(doc *huma.OpenAPI) {
	if doc == nil {
		return
	}
	item := doc.Paths["/api/apps/chat/config"]
	if item == nil || item.Put == nil {
		return
	}
	delete(item.Put.Responses, "422")
}

func ApplyOpenAPIEnum(doc *huma.OpenAPI) {
	if doc == nil || doc.Components == nil || doc.Components.Schemas == nil {
		return
	}
	schema := doc.Components.Schemas.Map()["Error"]
	if schema == nil || schema.Properties == nil {
		return
	}
	codeSchema := schema.Properties["code"]
	if codeSchema == nil {
		return
	}
	values := make([]any, len(AllCodes))
	for i, code := range AllCodes {
		values[i] = string(code)
	}
	codeSchema.Enum = values
}
