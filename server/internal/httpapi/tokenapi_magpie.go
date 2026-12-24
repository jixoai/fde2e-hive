package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jackc/pgx/v5"
	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// tokenAPIMagpieUsageInput is the REST form of the Magpie usage query. The
// response body is Magpie's /api/usage/requests (web login) or
// /v1/magpie/usage/requests (gateway bearer) JSON object verbatim (with
// caller-key summaries scoped to the requested API key).
type tokenAPIMagpieUsageInput struct {
	Body struct {
		APIKey   string `json:"apiKey" doc:"Magpie gateway API Key（服务端据此解析 caller key）"`
		Period   string `json:"period,omitempty" doc:"时间范围：today / last:24h / 7d / 30d / all（24h 别名会映射为 last:24h；默认 30d）"`
		Offset   int    `json:"offset,omitempty" doc:"分页偏移（默认 0）"`
		Limit    int    `json:"limit,omitempty" doc:"每页条数（1–200，默认 100）"`
		TZ       string `json:"tz,omitempty" doc:"时区标识"`
		Day      string `json:"day,omitempty" doc:"单日筛选 YYYY-MM-DD"`
		Agent    string `json:"agent,omitempty" doc:"Agent 筛选"`
		Purpose  string `json:"purpose,omitempty" doc:"用途筛选"`
		Provider string `json:"provider,omitempty" doc:"供应商筛选"`
		Account  string `json:"account,omitempty" doc:"账号筛选"`
		Computer string `json:"computer,omitempty" doc:"主机筛选"`
		Via      string `json:"via,omitempty" doc:"路由筛选"`
		Route    string `json:"route,omitempty" doc:"线路筛选"`
		Model    string `json:"model,omitempty" doc:"模型筛选"`
		Query    string `json:"q,omitempty" doc:"关键词搜索"`
		Failed   bool   `json:"failed,omitempty" doc:"只看失败请求"`
		Retried  bool   `json:"retried,omitempty" doc:"只看重试请求"`
	}
}

type tokenAPIMagpieUsageBody map[string]json.RawMessage

type tokenAPIMagpieUsageOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         tokenAPIMagpieUsageBody
}

// tokenAPIMagpieMeInput is the REST form of the official /v1/magpie/me
// gateway endpoint (models + limits + usage for one API key). The body is
// Magpie's JSON object verbatim.
type tokenAPIMagpieMeInput struct {
	Body struct {
		APIKey string `json:"apiKey" doc:"Magpie 网关 API Key（服务端转发为 Bearer 调用 /v1/magpie/me）"`
	}
}

type tokenAPIMagpieMeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         tokenAPIMagpieUsageBody
}

func init() { registerAPISlice("tokenapi-magpie", registerTokenAPIMagpie) }

func registerTokenAPIMagpie(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-magpie-usage",
		Method:      http.MethodPost,
		Path:        "/api/token-api/magpie/usage",
		Summary:     "按 API-KEY 查询 Magpie 用量",
		Description: "按模板 server.url 选择 Magpie：配置 server.webKey 时用 MAGPIE_WEB_KEY 登录 Magpie Web 解析 caller key 后代理 /api/usage/requests；未配置时以 API-KEY 为 Bearer 直调 /v1/magpie/usage/requests。返回结构与 Magpie 一致，且 callerKeys / by.callerKey 仅保留该 API-KEY 自身。",
		Tags:        []string{"token-api", "magpie"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 502, 503},
	}, func(ctx context.Context, in *tokenAPIMagpieUsageInput) (*tokenAPIMagpieUsageOutput, error) {
		return a.tokenAPIMagpieUsageHandler(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-magpie-me",
		Method:      http.MethodPost,
		Path:        "/api/token-api/magpie/me",
		Summary:     "按 API-KEY 查询 Magpie 网关服务信息（模型/额度/用量）",
		Description: "服务端以该 API-KEY 作为 Bearer 调官方 /v1/magpie/me，原样返回模型列表、额度与用量结构。",
		Tags:        []string{"token-api", "magpie"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 502, 503},
	}, func(ctx context.Context, in *tokenAPIMagpieMeInput) (*tokenAPIMagpieMeOutput, error) {
		return a.tokenAPIMagpieMeHandler(ctx, in)
	})
}

func (a *api) tokenAPIMagpieMeHandler(ctx context.Context, in *tokenAPIMagpieMeInput) (*tokenAPIMagpieMeOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	apiKey := strings.TrimSpace(in.Body.APIKey)
	if apiKey == "" {
		return nil, tokenAPIValidation("apiKey 不能为空：填写要查询的 Magpie API Key", "body.apiKey")
	}
	if a.tokenAPIUsageLimiter != nil {
		if allowed, wait := a.tokenAPIUsageLimiter.allow("account:" + snap.AccountID); !allowed {
			return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited,
				"查询过于频繁，请稍后重试").
				WithHint(fmt.Sprintf("约 %d 秒后可重试", int(wait.Seconds())+1))
		}
	}
	if !tokenAPIAdminConsole(snap) {
		owned, ownErr := a.tokenAPIAccountHasUsageKey(ctx, snap.AccountID, apiKey)
		if ownErr != nil {
			return nil, ownErr
		}
		if !owned {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound,
				"未找到该 API Key 对应的授权码").
				WithHint("只能查询本账号授权码模板中配置的 API Key")
		}
	}
	client, clientErr := a.tokenAPIMagpieClientForAPIKey(ctx, queryAccountID(snap), apiKey)
	if clientErr != nil {
		return nil, clientErr
	}
	if client == nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 服务查询尚未配置").
			WithHint("模板 server.url 与全局 MAGPIE_WEB_URL 均未配置").
			WithAction("请在模板 server 段配置 url，或联系管理员配置 MAGPIE_WEB_URL")
	}
	body, apiErr := a.tokenAPIMagpieMeWithClient(ctx, client, apiKey)
	if apiErr != nil {
		return nil, apiErr
	}
	return &tokenAPIMagpieMeOutput{CacheControl: "no-store", Body: body}, nil
}

// queryAccountID scopes code lookup to the caller's account for non-admin
// callers; admins may match a key owned by any account.
func queryAccountID(snap session.Snapshot) string {
	if tokenAPIAdminConsole(snap) {
		return ""
	}
	return snap.AccountID
}

func (a *api) tokenAPIMagpieUsageHandler(ctx context.Context, in *tokenAPIMagpieUsageInput) (*tokenAPIMagpieUsageOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	apiKey := strings.TrimSpace(in.Body.APIKey)
	if apiKey == "" {
		return nil, tokenAPIValidation("apiKey 不能为空：填写要查询用量的 Magpie API Key", "body.apiKey")
	}
	if a.tokenAPIUsageLimiter != nil {
		if allowed, wait := a.tokenAPIUsageLimiter.allow("account:" + snap.AccountID); !allowed {
			return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited,
				"用量查询过于频繁，请稍后重试").
				WithHint(fmt.Sprintf("约 %d 秒后可重试", int(wait.Seconds())+1))
		}
	}
	client, clientErr := a.tokenAPIMagpieClientForAPIKey(ctx, queryAccountID(snap), apiKey)
	if clientErr != nil {
		return nil, clientErr
	}
	if client == nil || !client.UsageCapable() {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 用量查询尚未配置").
			WithHint("模板 server.webKey 与全局 MAGPIE_WEB_KEY 均未配置").
			WithAction("请在模板 server 段配置 webKey，或联系管理员配置 MAGPIE_WEB_KEY")
	}
	if !tokenAPIAdminConsole(snap) {
		owned, ownErr := a.tokenAPIAccountHasUsageKey(ctx, snap.AccountID, apiKey)
		if ownErr != nil {
			return nil, ownErr
		}
		if !owned {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound,
				"未找到该 API Key 对应的授权码").
				WithHint("只能查询本账号授权码模板中配置的 API Key").
				WithAction("确认 API Key 已应用到本账号的授权码，或通过客户端查询")
		}
	}
	params := url.Values{}
	set := func(key, value string) {
		if v := strings.TrimSpace(value); v != "" {
			params.Set(key, v)
		}
	}
	set("period", in.Body.Period)
	if in.Body.Offset > 0 {
		params.Set("offset", strconv.Itoa(in.Body.Offset))
	}
	if in.Body.Limit > 0 {
		params.Set("limit", strconv.Itoa(in.Body.Limit))
	}
	set("tz", in.Body.TZ)
	set("day", in.Body.Day)
	set("agent", in.Body.Agent)
	set("purpose", in.Body.Purpose)
	set("provider", in.Body.Provider)
	set("account", in.Body.Account)
	set("computer", in.Body.Computer)
	set("via", in.Body.Via)
	set("route", in.Body.Route)
	set("model", in.Body.Model)
	set("q", in.Body.Query)
	if in.Body.Failed {
		params.Set("failed", "1")
	}
	if in.Body.Retried {
		params.Set("retried", "1")
	}
	body, apiErr := a.tokenAPIMagpieUsageWithClient(ctx, client, apiKey, params)
	if apiErr != nil {
		return nil, apiErr
	}
	return &tokenAPIMagpieUsageOutput{CacheControl: "no-store", Body: body}, nil
}

// tokenAPIAccountHasUsageKey reports whether apiKey is the exact resolved
// usage key of one of the account's authorized codes. The REST endpoint uses
// it to keep mask-only Magpie matching from becoming a cross-account oracle.
func (a *api) tokenAPIAccountHasUsageKey(ctx context.Context, accountID, apiKey string) (bool, *apierr.Error) {
	rows, err := a.pool.Query(ctx, `
SELECT id::text FROM token_api_codes WHERE account_id = $1::text::uuid`, accountID)
	if err != nil {
		return false, internalError(a.logger, "token-api: list codes for usage ownership", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return false, internalError(a.logger, "token-api: scan code for usage ownership", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, internalError(a.logger, "token-api: read codes for usage ownership", err)
	}
	rows.Close()
	for _, id := range ids {
		key, apiErr := a.tokenAPICodeUsageKey(ctx, id)
		if apiErr != nil {
			continue
		}
		if constantTimeEqual(key, apiKey) {
			return true, nil
		}
	}
	return false, nil
}

// tokenAPIMagpieClientForAPIKey resolves the Magpie web client for a REST
// query that names an API key: if one of the account's codes carries that key
// in its template, use that template's server section; otherwise fall back to
// the global MAGPIE_* client.
func (a *api) tokenAPIMagpieClientForAPIKey(ctx context.Context, accountID, apiKey string) (*magpie.Client, *apierr.Error) {
	var rows pgx.Rows
	var err error
	if accountID == "" {
		rows, err = a.pool.Query(ctx, `
SELECT id::text FROM token_api_codes WHERE template_id IS NOT NULL AND status = 'active' ORDER BY created_at ASC`)
	} else {
		rows, err = a.pool.Query(ctx, `
SELECT id::text FROM token_api_codes WHERE account_id = $1::text::uuid AND template_id IS NOT NULL AND status = 'active' ORDER BY created_at ASC`, accountID)
	}
	if err != nil {
		return a.cfg.Magpie, nil
	}
	var ids []string
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		target, apiErr := a.tokenAPICodeUsageTarget(ctx, id)
		if apiErr != nil {
			continue
		}
		if constantTimeEqual(target.APIKey, apiKey) {
			return a.tokenAPIMagpieClientFor(target.Server), nil
		}
	}
	return a.cfg.Magpie, nil
}

// tokenAPIMagpieMeWithClient proxies the official /v1/magpie/me gateway
// endpoint with the API key as Bearer. The response body is Magpie's JSON
// verbatim.
func (a *api) tokenAPIMagpieMeWithClient(ctx context.Context, client *magpie.Client, apiKey string) (map[string]json.RawMessage, *apierr.Error) {
	if client == nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 服务查询尚未配置").
			WithHint("服务端缺少模板 server.url 或 MAGPIE_WEB_URL").
			WithAction("请在模板 server 段配置 url，或联系管理员配置 MAGPIE_WEB_URL 后重试")
	}
	body, err := client.Me(ctx, apiKey)
	switch {
	case err == nil:
		return body, nil
	case errors.Is(err, magpie.ErrInvalidAPIKey):
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"该 API Key 未被 Magpie 网关接受").
			WithHint("确认授权码模板里的 API Key 仍启用于 Magpie Gateway keys").
			WithAction("请联系管理员在 Magpie 中核对该 API Key")
	case errors.Is(err, magpie.ErrKeyNotFound):
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"API Key 不能为空")
	default:
		a.logger.Warn("token-api: magpie me query failed", "error", err)
		return nil, apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"Magpie 服务信息暂时不可用").
			WithHint("Magpie 上游返回异常或网络不可达").
			WithAction("稍后重试；持续失败请联系管理员")
	}
}

// tokenAPIMagpieMe proxies /v1/magpie/me with the global Magpie client.
func (a *api) tokenAPIMagpieMe(ctx context.Context, apiKey string) (map[string]json.RawMessage, *apierr.Error) {
	return a.tokenAPIMagpieMeWithClient(ctx, a.cfg.Magpie, apiKey)
}

// tokenAPIMagpieUsageWithClient maps the Magpie client errors to the Hive
// error contract. Upstream bodies are never echoed (they may contain account
// data).
func (a *api) tokenAPIMagpieUsageWithClient(ctx context.Context, client *magpie.Client, apiKey string, params url.Values) (map[string]json.RawMessage, *apierr.Error) {
	if client == nil || !client.UsageCapable() {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 用量查询尚未配置").
			WithHint("模板 server.webKey 与全局 MAGPIE_WEB_KEY 均未配置").
			WithAction("请在模板 server 段配置 webKey，或联系管理员配置 MAGPIE_WEB_KEY 后重试")
	}
	body, err := client.Usage(ctx, apiKey, params)
	switch {
	case err == nil:
		return body, nil
	case errors.Is(err, magpie.ErrKeyNotFound):
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound,
			"未在 Magpie 中找到该 API Key 对应的用量记录").
			WithHint("确认填写的是该 Magpie 实例的网关 API Key，且该 key 仍存在").
			WithAction("检查模板 server.url 是否指向正确的 Magpie，以及 API Key 是否填写完整")
	case errors.Is(err, magpie.ErrKeyAmbiguous):
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"该 API Key 在 Magpie 中匹配到多个调用方 key").
			WithHint("掩码前缀与后缀不足以唯一识别").WithAction("请联系管理员在 Magpie 中核对 key")
	case errors.Is(err, magpie.ErrUnauthorized):
		a.logger.Warn("token-api: magpie web login rejected")
		return nil, apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"Magpie 用量查询暂时不可用").
			WithHint("服务端无法登录 Magpie Web（模板 server.webKey 或 MAGPIE_WEB_KEY 可能已失效）").
			WithAction("请联系管理员检查模板 server.webKey 与 server.url")
	case errors.Is(err, magpie.ErrNotConfigured):
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 用量查询尚未配置")
	default:
		a.logger.Warn("token-api: magpie usage query failed", "error", err)
		return nil, apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"Magpie 用量查询暂时不可用").
			WithHint("Magpie 上游返回异常或网络不可达").
			WithAction("稍后重试；持续失败请联系管理员")
	}
}

// tokenAPIMagpieUsage queries usage with the global client (legacy/fallback).
func (a *api) tokenAPIMagpieUsage(ctx context.Context, apiKey string, params url.Values) (map[string]json.RawMessage, *apierr.Error) {
	return a.tokenAPIMagpieUsageWithClient(ctx, a.cfg.Magpie, apiKey, params)
}
