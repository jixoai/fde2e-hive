// Chat 应用管理（chat 前端运行时配置）。
//
// chat.fde2e.com 是纯前端静态站：访客不填 Key，运行时从 Hive 拉取管理员配置
// （默认 Magpie 服务派生网关地址 / 默认模型 / 可选模型 / 系统提示词）。本切片提供：
//
//	GET  /api/apps/chat/config   管理员读取配置（绑定服务/派生 baseUrl/模型选择器开关）
//	PUT  /api/apps/chat/config   管理员保存配置（绑定启用的 Magpie 服务；审计不含 Key）
//	POST /api/apps/chat/test     用所选 Magpie 服务地址或已保存配置探测网关 /v1/models
//	GET  /api/chat/public-config 匿名下发运行时配置（仅放行 chat 站点来源，no-store）
//
// chat 网关地址不再由管理员自由填写，而是绑定到 Magpie 服务（magpieServiceId）；
// 派生 baseUrl 始终来自所选/默认启用服务，避免用户专属 Key 与运行时配置指向不同网关。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/netguard"
)

const (
	chatSettingKey   = "chat.app_config"
	chatDefaultModel = "auto/deepseek-v4.1-flash"

	chatBaseURLMaxLen      = 512
	chatAPIKeyMaxLen       = 512
	chatModelMaxLen        = 128
	chatModelsMax          = 200
	chatSystemPromptMaxRun = 8000
	chatTestTimeout        = 10 * time.Second
	chatTestMaxBody        = 1 << 20
)

// chatDefaultOrigins are the origins allowed to read /api/chat/public-config
// when CHAT_CLIENT_ORIGINS is not set.
var chatDefaultOrigins = []string{
	"https://chat.fde2e.com",
	"https://alpha-chat.fde2e.com",
	"http://localhost:8090",
	"http://127.0.0.1:8090",
}

var chatModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

// chatStoredConfig is the JSON document kept in settings.value under
// chatSettingKey (runtime model/prompt settings; no API key).
type chatStoredConfig struct {
	Enabled           bool     `json:"enabled"`
	MagpieServiceID   string   `json:"magpieServiceId,omitempty"`
	Model             string   `json:"model"`
	Models            []string `json:"models"`
	SystemPrompt      string   `json:"systemPrompt"`
	ShowModelSelector bool     `json:"showModelSelector"`
	UpdatedBy         string   `json:"updatedBy,omitempty"`
}

func chatDefaultStored() chatStoredConfig {
	return chatStoredConfig{
		Enabled:           false,
		Model:             chatDefaultModel,
		Models:            []string{},
		ShowModelSelector: true,
	}
}

// chatLoadStored reads the persisted config. Missing settings row (or missing
// value) yields defaults; an unreadable row is an internal error so a corrupt
// document never silently drops the API key. Unmarshaling over the default
// struct keeps ShowModelSelector=true for legacy stored JSON that predates the
// field, while an explicit false still overrides it.
func (a *api) chatLoadStored(ctx context.Context) (chatStoredConfig, *time.Time, *apierr.Error) {
	cfg := chatDefaultStored()
	row, err := a.queries.GetSetting(ctx, chatSettingKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return cfg, nil, nil
	}
	if err != nil {
		return cfg, nil, internalError(a.logger, "read chat config", err)
	}
	if len(row.Value) > 0 {
		if err := json.Unmarshal(row.Value, &cfg); err != nil {
			a.logger.Error("chat config value is corrupt")
			return cfg, nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "Chat 应用配置数据损坏")
		}
	}
	cfg.MagpieServiceID = strings.TrimSpace(cfg.MagpieServiceID)
	if cfg.Model == "" {
		cfg.Model = chatDefaultModel
	}
	if cfg.Models == nil {
		cfg.Models = []string{}
	}
	if !row.UpdatedAt.Valid {
		return cfg, nil, nil
	}
	updatedAt := row.UpdatedAt.Time
	return cfg, &updatedAt, nil
}

// ---------------------------------------------------------------------------
// validation helpers
// ---------------------------------------------------------------------------

// chatNormalizeBaseURL validates an http(s) gateway origin and strips a
// trailing slash. Plain http is accepted only for loopback hosts (local dev).
// It is shared with Magpie service management, whose base URLs feed chat's
// derived gateway address.
func chatNormalizeBaseURL(raw string) (string, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", "网关地址不能为空"
	}
	if len(value) > chatBaseURLMaxLen {
		return "", "网关地址过长"
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", "网关地址必须是合法的 http(s) URL"
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "网关地址不能包含用户信息、查询串或片段"
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
	case "http":
		host := strings.ToLower(parsed.Hostname())
		if host != "localhost" && host != "127.0.0.1" {
			return "", "网关地址必须使用 https（仅本机回环允许 http）"
		}
	default:
		return "", "网关地址必须使用 https"
	}
	return strings.TrimRight(parsed.String(), "/"), ""
}

func chatNormalizeModel(raw string) string {
	return strings.TrimSpace(raw)
}

func chatNormalizeModels(raw []string) ([]string, string) {
	if len(raw) > chatModelsMax {
		return nil, "可选模型数量过多（上限 200）"
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		model := chatNormalizeModel(item)
		if model == "" {
			continue
		}
		if len(model) > chatModelMaxLen || !chatModelPattern.MatchString(model) {
			return nil, "模型标识非法：" + truncateForMessage(model, 40)
		}
		if seen[model] {
			continue
		}
		seen[model] = true
		out = append(out, model)
	}
	return out, ""
}

func chatNormalizeAPIKey(raw string) (string, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", ""
	}
	if len(value) > chatAPIKeyMaxLen {
		return "", "API Key 过长"
	}
	if strings.ContainsAny(value, "\r\n\t ") {
		return "", "API Key 不能包含空白字符"
	}
	return value, ""
}

func truncateForMessage(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "…"
}

// ---------------------------------------------------------------------------
// Magpie gateway service resolution
// ---------------------------------------------------------------------------

// chatGatewayService is the subset of a Magpie service row chat needs to
// derive its gateway address and (on first use) create per-user keys.
type chatGatewayService struct {
	ID           string
	Slug         string
	Name         string
	BaseURL      string
	WebKeySealed []byte
	Enabled      bool
}

func chatGatewayServiceFromDefault(row sqlcgen.GetDefaultMagpieServiceRow) chatGatewayService {
	return chatGatewayService{
		ID:           row.ID,
		Slug:         row.Slug,
		Name:         row.Name,
		BaseURL:      row.BaseUrl,
		WebKeySealed: row.WebKeySealed,
		Enabled:      row.Enabled,
	}
}

func chatGatewayServiceFromByID(row sqlcgen.GetMagpieServiceByIDRow) chatGatewayService {
	return chatGatewayService{
		ID:           row.ID,
		Slug:         row.Slug,
		Name:         row.Name,
		BaseURL:      row.BaseUrl,
		WebKeySealed: row.WebKeySealed,
		Enabled:      row.Enabled,
	}
}

func chatNoGatewayServiceError() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
		"Magpie 服务尚未配置默认实例").
		WithAction("请管理员在 Hive Magpie 管理页配置并启用默认服务")
}

// chatResolveGatewayServiceFrom resolves the effective chat gateway service:
// the configured magpieServiceId when it still exists and is enabled, otherwise
// the default enabled Magpie service. No usable service is an explicit 503.
func (a *api) chatResolveGatewayServiceFrom(ctx context.Context, cfg chatStoredConfig) (chatGatewayService, *apierr.Error) {
	if configuredID := strings.TrimSpace(cfg.MagpieServiceID); configuredID != "" && magpieUUIDPattern.MatchString(configuredID) {
		row, err := a.queries.GetMagpieServiceByID(ctx, configuredID)
		if err == nil {
			if row.Enabled {
				return chatGatewayServiceFromByID(row), nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return chatGatewayService{}, internalError(a.logger, "load chat magpie service", err)
		}
	}
	row, err := a.queries.GetDefaultMagpieService(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return chatGatewayService{}, chatNoGatewayServiceError()
	}
	if err != nil {
		return chatGatewayService{}, internalError(a.logger, "load default magpie service", err)
	}
	return chatGatewayServiceFromDefault(row), nil
}

// chatResolveGatewayService loads the stored config and resolves the effective
// gateway service; used by first-use key binding.
func (a *api) chatResolveGatewayService(ctx context.Context) (chatGatewayService, chatStoredConfig, *apierr.Error) {
	cfg, _, apiErr := a.chatLoadStored(ctx)
	if apiErr != nil {
		return chatGatewayService{}, chatStoredConfig{}, apiErr
	}
	svc, apiErr := a.chatResolveGatewayServiceFrom(ctx, cfg)
	if apiErr != nil {
		return chatGatewayService{}, cfg, apiErr
	}
	return svc, cfg, nil
}

// chatBoundServiceID returns the Magpie service id bound in chat config (empty
// when unconfigured). Magpie service delete/disable handlers use it to refuse
// breaking a live chat gateway binding.
func (a *api) chatBoundServiceID(ctx context.Context) (string, *apierr.Error) {
	cfg, _, apiErr := a.chatLoadStored(ctx)
	if apiErr != nil {
		return "", apiErr
	}
	return strings.TrimSpace(cfg.MagpieServiceID), nil
}

// chatRequireMagpieService validates an explicit service id from a request.
// Missing/malformed/unknown ids are 400 validation errors; PUT additionally
// requires the service to be enabled.
func (a *api) chatRequireMagpieService(ctx context.Context, raw string, requireEnabled bool) (chatGatewayService, *apierr.Error) {
	id := strings.TrimSpace(raw)
	if id == "" || !magpieUUIDPattern.MatchString(id) {
		return chatGatewayService{}, chatValidationError("请选择有效的 Magpie 服务", "body.magpieServiceId")
	}
	row, err := a.queries.GetMagpieServiceByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return chatGatewayService{}, chatValidationError("Magpie 服务不存在", "body.magpieServiceId")
	}
	if err != nil {
		return chatGatewayService{}, internalError(a.logger, "load magpie service by id", err)
	}
	if requireEnabled && !row.Enabled {
		return chatGatewayService{}, chatValidationError("Magpie 服务已停用，请选择已启用的服务", "body.magpieServiceId")
	}
	return chatGatewayServiceFromByID(row), nil
}

// ---------------------------------------------------------------------------
// admin DTOs / handlers
// ---------------------------------------------------------------------------

type chatConfigDTO struct {
	Enabled           bool       `json:"enabled" doc:"是否启用 chat 站点运行时配置"`
	MagpieServiceID   string     `json:"magpieServiceId" doc:"绑定的 Magpie 服务 id（生效服务）"`
	MagpieServiceName string     `json:"magpieServiceName,omitempty" doc:"绑定服务名称（只读）"`
	BaseURL           string     `json:"baseUrl" doc:"派生网关地址（来自所选 Magpie 服务，只读）"`
	ShowModelSelector bool       `json:"showModelSelector" doc:"聊天页是否显示模型选择器"`
	Model             string     `json:"model" doc:"默认模型"`
	Models            []string   `json:"models" doc:"可选模型列表（空＝使用网关 /v1/models 全集）"`
	SystemPrompt      string     `json:"systemPrompt" doc:"附加系统提示词"`
	UpdatedAt         *time.Time `json:"updatedAt" doc:"最近一次保存时间（未保存为 null）"`
	UpdatedBy         string     `json:"updatedBy" doc:"最近一次保存人用户名"`
}

type chatConfigGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatConfigDTO
}

type chatConfigPutInput struct {
	Body struct {
		Enabled           bool     `json:"enabled" doc:"是否启用"`
		MagpieServiceID   string   `json:"magpieServiceId,omitempty" doc:"默认网关绑定的 Magpie 服务 id（必须存在且启用）"`
		ShowModelSelector *bool    `json:"showModelSelector,omitempty" doc:"聊天页是否显示模型选择器（默认 true）"`
		Model             string   `json:"model" doc:"默认模型"`
		Models            []string `json:"models,omitempty" doc:"可选模型列表（空＝使用网关 /v1/models 全集）"`
		SystemPrompt      string   `json:"systemPrompt,omitempty" doc:"附加系统提示词（上限 8000 字）"`
	}
}

type chatConfigPutOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatConfigDTO
}

type chatModelOption struct {
	ID          string `json:"id" doc:"模型 id"`
	DisplayName string `json:"displayName" doc:"展示名（缺失时等于 id）"`
}

type chatTestInput struct {
	Body struct {
		MagpieServiceID string `json:"magpieServiceId,omitempty" doc:"待测试的 Magpie 服务 id；留空使用已保存配置/默认服务"`
		APIKey          string `json:"apiKey,omitempty" doc:"待测试的网关 API Key（管理员提供，必填）"`
	}
}

type chatTestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK        bool              `json:"ok" doc:"是否连通且鉴权通过"`
		BaseURL   string            `json:"baseUrl" doc:"实际测试的网关地址（来自所选 Magpie 服务）"`
		Models    []chatModelOption `json:"models" doc:"网关返回的模型列表"`
		Count     int               `json:"count" doc:"模型数量"`
		LatencyMs int64             `json:"latencyMs" doc:"请求耗时（毫秒）"`
	}
}

func registerChatAppOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-chat-config-get",
		Method:      http.MethodGet,
		Path:        "/api/apps/chat/config",
		Summary:     "读取 Chat 应用配置（管理员）",
		Description: "返回 chat 前端运行时配置（绑定 Magpie 服务、派生网关地址、模型选择器开关、模型与提示词；不含任何 API Key）；用户专属 Key 由 /api/chat/* 登录接口下发。",
		Tags:        []string{"apps", "chat"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.getChatConfig)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-chat-config-put",
		Method:      http.MethodPut,
		Path:        "/api/apps/chat/config",
		Summary:     "保存 Chat 应用配置（管理员）",
		Description: "整体保存 chat 站点运行时配置（绑定启用 Magpie 服务、模型选择器开关、模型、提示词）；网关地址由所选服务派生，不再接受自定义 baseUrl；写入与审计同事务。",
		Tags:        []string{"apps", "chat"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.putChatConfig)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-chat-config-test",
		Method:      http.MethodPost,
		Path:        "/api/apps/chat/test",
		Summary:     "测试 Chat 网关连通性（管理员）",
		Description: "使用所选 Magpie 服务（留空使用已保存配置/默认服务）的 baseUrl 与请求里的临时 API Key 请求 /v1/models，返回可用模型列表。",
		Tags:        []string{"apps", "chat"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 502, 503},
	}, a.testChatConfig)
}

func (a *api) chatConfigResponse(cfg chatStoredConfig, svc chatGatewayService, resolved bool, updatedAt *time.Time) chatConfigDTO {
	dto := chatConfigDTO{
		Enabled:           cfg.Enabled,
		MagpieServiceID:   cfg.MagpieServiceID,
		ShowModelSelector: cfg.ShowModelSelector,
		Model:             cfg.Model,
		Models:            cfg.Models,
		SystemPrompt:      cfg.SystemPrompt,
		UpdatedAt:         updatedAt,
		UpdatedBy:         cfg.UpdatedBy,
	}
	if resolved {
		dto.MagpieServiceID = svc.ID
		dto.MagpieServiceName = svc.Name
		dto.BaseURL = svc.BaseURL
	}
	return dto
}

func (a *api) getChatConfig(ctx context.Context, _ *struct{}) (*chatConfigGetOutput, error) {
	if _, err := requireAdminConsole(ctx); err != nil {
		return nil, err
	}
	cfg, updatedAt, apiErr := a.chatLoadStored(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	svc, resolveErr := a.chatResolveGatewayServiceFrom(ctx, cfg)
	resolved := resolveErr == nil
	return &chatConfigGetOutput{
		CacheControl: "no-store",
		Body:         a.chatConfigResponse(cfg, svc, resolved, updatedAt),
	}, nil
}

func (a *api) putChatConfig(ctx context.Context, in *chatConfigPutInput) (*chatConfigPutOutput, error) {
	snap, err := requireAdminConsole(ctx)
	if err != nil {
		return nil, err
	}

	svc, apiErr := a.chatRequireMagpieService(ctx, in.Body.MagpieServiceID, true)
	if apiErr != nil {
		return nil, apiErr
	}
	showModelSelector := true
	if in.Body.ShowModelSelector != nil {
		showModelSelector = *in.Body.ShowModelSelector
	}
	model := chatNormalizeModel(in.Body.Model)
	if model == "" || len(model) > chatModelMaxLen || !chatModelPattern.MatchString(model) {
		return nil, chatValidationError("默认模型不能为空，且只能包含字母、数字与 . _ : / -（最长 128）", "body.model")
	}
	models, problem := chatNormalizeModels(in.Body.Models)
	if problem != "" {
		return nil, chatValidationError(problem, "body.models")
	}
	if utf8.RuneCountInString(in.Body.SystemPrompt) > chatSystemPromptMaxRun {
		return nil, chatValidationError("系统提示词过长（上限 8000 字）", "body.systemPrompt")
	}

	next := chatStoredConfig{
		Enabled:           in.Body.Enabled,
		MagpieServiceID:   svc.ID,
		Model:             model,
		Models:            models,
		SystemPrompt:      in.Body.SystemPrompt,
		ShowModelSelector: showModelSelector,
		UpdatedBy:         snap.Account.Username,
	}
	encoded, encodeErr := encodeJSONValue(next)
	if encodeErr != nil {
		return nil, internalError(a.logger, "encode chat config", encodeErr)
	}

	meta := requestMetaFrom(ctx)
	operator := snap.Account
	var updatedAt *time.Time
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, upsertErr := q.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{
			Key:   chatSettingKey,
			Value: encoded,
		})
		if upsertErr != nil {
			return upsertErr
		}
		if row.UpdatedAt.Valid {
			at := row.UpdatedAt.Time
			updatedAt = &at
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID,
			ActorName: operator.Username,
			EventType: "app.chat.config.update",
			Summary:   audit.Summary("app.chat.config.update", ""),
			Severity:  audit.SeverityInfo,
			IP:        meta.IP,
			UserAgent: meta.UserAgent,
			Meta: map[string]any{
				"enabled":           next.Enabled,
				"magpieServiceId":   next.MagpieServiceID,
				"magpieServiceName": svc.Name,
				"baseUrl":           svc.BaseURL,
				"showModelSelector": next.ShowModelSelector,
				"model":             next.Model,
				"modelsCount":       len(next.Models),
				"systemPromptSize":  utf8.RuneCountInString(next.SystemPrompt),
			},
		})
	})
	if txErr != nil {
		return nil, internalError(a.logger, "update chat config", txErr)
	}
	if updatedAt == nil {
		now := time.Now().UTC()
		updatedAt = &now
	}

	return &chatConfigPutOutput{
		CacheControl: "no-store",
		Body:         a.chatConfigResponse(next, svc, true, updatedAt),
	}, nil
}

func chatValidationError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

func (a *api) testChatConfig(ctx context.Context, in *chatTestInput) (*chatTestOutput, error) {
	if _, err := requireAdminConsole(ctx); err != nil {
		return nil, err
	}
	stored, _, apiErr := a.chatLoadStored(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	var svc chatGatewayService
	if strings.TrimSpace(in.Body.MagpieServiceID) != "" {
		svc, apiErr = a.chatRequireMagpieService(ctx, in.Body.MagpieServiceID, false)
	} else {
		svc, apiErr = a.chatResolveGatewayServiceFrom(ctx, stored)
	}
	if apiErr != nil {
		return nil, apiErr
	}
	baseURL, problem := chatNormalizeBaseURL(svc.BaseURL)
	if problem != "" {
		return nil, chatValidationError(problem, "body.magpieServiceId")
	}
	apiKey, problem := chatNormalizeAPIKey(in.Body.APIKey)
	if problem != "" {
		return nil, chatValidationError(problem, "body.apiKey")
	}
	if apiKey == "" {
		return nil, chatValidationError("请先填写 API Key", "body.apiKey")
	}

	models, latencyMs, testErr := a.chatProbeModels(ctx, baseURL, apiKey)
	if testErr != nil {
		return nil, testErr
	}
	out := &chatTestOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.BaseURL = baseURL
	out.Body.Models = models
	out.Body.Count = len(models)
	out.Body.LatencyMs = latencyMs
	return out, nil
}

// chatProbeTransport builds the outbound transport for the admin gateway probe.
// The configured host is operator-supplied: only an explicit loopback hostname
// (local development) may reach private addresses; every other destination is
// dialed through netguard.DialControl so DNS answers resolving to private,
// loopback or link-local ranges are refused.
func chatProbeTransport(baseURL string) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	parsed, err := url.Parse(baseURL)
	host := ""
	if err == nil {
		host = strings.ToLower(parsed.Hostname())
	}
	if host == "localhost" || host == "127.0.0.1" {
		return transport
	}
	dialer := &net.Dialer{Timeout: chatTestTimeout, Control: netguard.DialControl}
	transport.DialContext = dialer.DialContext
	return transport
}

// chatProbeModels calls GET {baseUrl}/v1/models and normalizes the model list.
// Upstream response bodies are never echoed beyond the model ids themselves.
func (a *api) chatProbeModels(ctx context.Context, baseURL, apiKey string) ([]chatModelOption, int64, *apierr.Error) {
	probeCtx, cancel := context.WithTimeout(ctx, chatTestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return nil, 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "网关地址无法请求")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	client := &http.Client{Timeout: chatTestTimeout, Transport: chatProbeTransport(baseURL)}
	started := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		a.logger.Warn("chat gateway probe failed", "error", err)
		return nil, latency, apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"无法连接网关").WithHint("请检查网关地址与网络连通性")
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, chatTestMaxBody))
	if readErr != nil {
		return nil, latency, apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable, "读取网关响应失败")
	}
	if resp.StatusCode != http.StatusOK {
		message := "网关拒绝了请求（HTTP " + http.StatusText(resp.StatusCode) + "）"
		hint := "请检查 API Key 与网关地址"
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			message = "API Key 校验失败（HTTP " + strconv.Itoa(resp.StatusCode) + "）"
		case http.StatusTooManyRequests:
			message = "网关限流（HTTP 429）"
			hint = "稍后重试"
		default:
			message = "网关返回异常（HTTP " + strconv.Itoa(resp.StatusCode) + "）"
		}
		return nil, latency, apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable, message).WithHint(hint)
	}

	var parsed struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, latency, apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"网关返回的模型列表无法解析")
	}
	options := make([]chatModelOption, 0, len(parsed.Data))
	seen := make(map[string]bool, len(parsed.Data))
	for _, item := range parsed.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		name := strings.TrimSpace(item.DisplayName)
		if name == "" {
			name = id
		}
		options = append(options, chatModelOption{ID: id, DisplayName: name})
	}
	return options, latency, nil
}

// ---------------------------------------------------------------------------
// public runtime config (anonymous, CORS allowlist)
// ---------------------------------------------------------------------------

type chatPublicConfigBody struct {
	Enabled           bool     `json:"enabled"`
	BaseURL           string   `json:"baseUrl,omitempty"`
	ShowModelSelector *bool    `json:"showModelSelector,omitempty"`
	Model             string   `json:"model,omitempty"`
	Models            []string `json:"models,omitempty"`
	SystemPrompt      string   `json:"systemPrompt,omitempty"`
}

func chatOriginsFor(configured []string) []string {
	if len(configured) > 0 {
		return configured
	}
	return chatDefaultOrigins
}

func (a *api) chatOrigins() []string {
	return chatOriginsFor(a.cfg.ChatClientOrigins)
}

func (a *api) chatOriginAllowed(origin string) bool {
	if origin == "" {
		return false
	}
	for _, allowed := range a.chatOrigins() {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(allowed), "/"), origin) {
			return true
		}
	}
	return false
}

// chatSetCORS writes the CORS headers for the public config endpoint. Only an
// allowlisted Origin gets Access-Control-Allow-Origin; unknown origins still
// receive the response body but browsers refuse to expose it.
func (a *api) chatSetCORS(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return
	}
	w.Header().Add("Vary", "Origin")
	if !a.chatOriginAllowed(origin) {
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Accept, Content-Type")
	h.Set("Access-Control-Max-Age", "86400")
}

func (a *api) chatPublicConfigPreflight(w http.ResponseWriter, r *http.Request) {
	a.chatSetCORS(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) chatPublicConfig(w http.ResponseWriter, r *http.Request) {
	a.chatSetCORS(w, r)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	writeBody := func(status int, body chatPublicConfigBody) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}

	cfg, _, apiErr := a.chatLoadStored(r.Context())
	if apiErr != nil {
		writeBody(http.StatusInternalServerError, chatPublicConfigBody{Enabled: false})
		return
	}
	if !cfg.Enabled {
		writeBody(http.StatusOK, chatPublicConfigBody{Enabled: false})
		return
	}
	svc, resolveErr := a.chatResolveGatewayServiceFrom(r.Context(), cfg)
	if resolveErr != nil {
		// No usable Magpie service means the runtime is not usable: fail closed
		// so the chat site does not receive a dangling gateway address.
		writeBody(http.StatusOK, chatPublicConfigBody{Enabled: false})
		return
	}
	// 绝不向匿名访客下发任何共享 API Key：登录后通过 /api/chat/config 获取
	// 登录者本人的专属 Magpie Key。
	showModelSelector := cfg.ShowModelSelector
	writeBody(http.StatusOK, chatPublicConfigBody{
		Enabled:           true,
		BaseURL:           svc.BaseURL,
		ShowModelSelector: &showModelSelector,
		Model:             cfg.Model,
		Models:            cfg.Models,
		SystemPrompt:      cfg.SystemPrompt,
	})
}
