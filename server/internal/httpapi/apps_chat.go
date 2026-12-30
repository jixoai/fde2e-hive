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
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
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

	chatBaseURLMaxLen       = 512
	chatAPIKeyMaxLen        = 512
	chatModelMaxLen         = 128
	chatModelsMax           = 200
	chatModelDisplayNameMax = 64
	chatMaxContextTokensMax = 10000000
	// 每模型采样温度（Anthropic Messages API 约定 0..1；0 为合法显式值）。
	chatTemperatureMin = 0.0
	chatTemperatureMax = 1.0
	// 每模型最大思考量（thinking.budget_tokens 推理预算；Anthropic 下限 1024）。
	chatThinkingBudgetMin  = 1024
	chatThinkingBudgetMax  = 1000000
	chatSystemPromptMaxRun = 8000
	chatTestTimeout        = 10 * time.Second
	chatTestMaxBody        = 1 << 20
)

// chatThinkingEfforts is the closed vocabulary of reasoning effort levels a
// model config may declare (null/unset is valid as well).
var chatThinkingEfforts = map[string]bool{
	"low":    true,
	"medium": true,
	"high":   true,
	"xhigh":  true,
	"max":    true,
}

// chatCaughtGroupParents maps a Magpie group key to its parent in the model
// inheritance chain. Groups not listed here inherit from "normal" with no
// override, so their resolved model config equals the normal group.
var chatGroupOverrideOrder = []string{"vip", "svip"}

// chatDefaultOrigins are the origins allowed to read /api/chat/public-config
// when CHAT_CLIENT_ORIGINS is not set.
var chatDefaultOrigins = []string{
	"https://chat.fde2e.com",
	"https://alpha-chat.fde2e.com",
	"http://localhost:8090",
	"http://127.0.0.1:8090",
}

var chatModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

// chatModelConfig is one selectable model with optional display metadata.
// The six fields always serialize (thinkingEffort/maxContextTokens/
// temperature/thinkingBudgetTokens render as JSON null when unset).
type chatModelConfig struct {
	ID                   string   `json:"id" doc:"模型 id（chatModelPattern；同列表唯一）"`
	DisplayName          string   `json:"displayName" doc:"展示名（未设置时等于 id）"`
	ThinkingEffort       *string  `json:"thinkingEffort" nullable:"true" doc:"推理强度：low/medium/high/xhigh/max 或 null"`
	MaxContextTokens     *int     `json:"maxContextTokens" nullable:"true" doc:"最大上下文 token（正整数 1..10000000 或 null）"`
	Temperature          *float64 `json:"temperature" nullable:"true" doc:"采样温度：0..1 有限数或 null（0 为合法显式值）"`
	ThinkingBudgetTokens *int     `json:"thinkingBudgetTokens" nullable:"true" doc:"最大思考量（thinking.budget_tokens）：整数 1024..1000000 或 null"`
}

// chatGroupMode is the inheritance mode of a group override.
const (
	chatGroupModeInherit   = "inherit"
	chatGroupModeAppend    = "append"
	chatGroupModeOverwrite = "overwrite"
)

// chatGroupOverride customizes the model list/default of a group relative to
// its parent group.
type chatGroupOverride struct {
	Mode   string            `json:"mode"`
	Model  *string           `json:"model"`
	Models []chatModelConfig `json:"models"`
}

// chatStoredConfig is the JSON document kept in settings.value under
// chatSettingKey (runtime model/prompt settings; no API key).
//
// Models is stored as a JSON array. A legacy array of plain id strings is
// upgraded on read to [{id, displayName:id, thinkingEffort:null,
// maxContextTokens:null, temperature:null, thinkingBudgetTokens:null}] by
// chatUpgradeLegacyModels; no other compatibility layer is kept (alpha stage).
type chatStoredConfig struct {
	Enabled           bool                         `json:"enabled"`
	MagpieServiceID   string                       `json:"magpieServiceId,omitempty"`
	Model             string                       `json:"model"`
	Models            []chatModelConfig            `json:"models"`
	GroupOverrides    map[string]chatGroupOverride `json:"groupOverrides"`
	SystemPrompt      string                       `json:"systemPrompt"`
	ShowModelSelector bool                         `json:"showModelSelector"`
	UpdatedBy         string                       `json:"updatedBy,omitempty"`
}

func chatDefaultStored() chatStoredConfig {
	return chatStoredConfig{
		Enabled:           false,
		Model:             chatDefaultModel,
		Models:            []chatModelConfig{},
		GroupOverrides:    map[string]chatGroupOverride{},
		ShowModelSelector: true,
	}
}

// chatStoredWire is the decoding target for a persisted document. Models and
// GroupOverrides are captured raw so a legacy id-list or malformed override map
// can be inspected/rejected explicitly.
type chatStoredWire struct {
	Enabled           bool                       `json:"enabled"`
	MagpieServiceID   string                     `json:"magpieServiceId,omitempty"`
	Model             string                     `json:"model"`
	Models            json.RawMessage            `json:"models"`
	GroupOverrides    map[string]json.RawMessage `json:"groupOverrides"`
	SystemPrompt      string                     `json:"systemPrompt"`
	ShowModelSelector *bool                      `json:"showModelSelector"`
	UpdatedBy         string                     `json:"updatedBy,omitempty"`
}

// chatUpgradeLegacyModels decodes the stored models field. It accepts:
//   - absent/empty or JSON null -> empty list
//   - an array of objects -> chatModelConfig slice
//   - a legacy array of id strings -> upgraded objects with displayName=id
//
// Any other shape is a corrupt document (error).
func chatUpgradeLegacyModels(raw json.RawMessage) ([]chatModelConfig, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []chatModelConfig{}, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]chatModelConfig, 0, len(items))
	for _, item := range items {
		itemTrimmed := strings.TrimSpace(string(item))
		if strings.HasPrefix(itemTrimmed, "\"") {
			var id string
			if err := json.Unmarshal(item, &id); err != nil {
				return nil, err
			}
			id = strings.TrimSpace(id)
			if !chatValidModelID(id) {
				return nil, fmt.Errorf("legacy model id is invalid")
			}
			// The upgraded displayName defaults to the id and must satisfy the
			// same 64-rune / no-control-character bounds as an explicit one.
			if utf8.RuneCountInString(id) > chatModelDisplayNameMax || chatContainsControl(id) {
				return nil, fmt.Errorf("legacy model id exceeds the displayName bounds")
			}
			out = append(out, chatModelConfig{ID: id, DisplayName: id})
			continue
		}
		var cfg chatModelConfig
		if err := json.Unmarshal(item, &cfg); err != nil {
			return nil, fmt.Errorf("model config entry: %w", err)
		}
		cfg.ID = strings.TrimSpace(cfg.ID)
		if !chatValidModelID(cfg.ID) {
			return nil, fmt.Errorf("stored model id is invalid")
		}
		cfg.DisplayName = strings.TrimSpace(cfg.DisplayName)
		if cfg.DisplayName == "" {
			cfg.DisplayName = cfg.ID
		}
		if utf8.RuneCountInString(cfg.DisplayName) > chatModelDisplayNameMax || chatContainsControl(cfg.DisplayName) {
			return nil, fmt.Errorf("stored model displayName is invalid")
		}
		if cfg.ThinkingEffort != nil && !chatThinkingEfforts[strings.TrimSpace(*cfg.ThinkingEffort)] {
			return nil, fmt.Errorf("stored model thinkingEffort is invalid")
		}
		if cfg.MaxContextTokens != nil && (*cfg.MaxContextTokens < 1 || *cfg.MaxContextTokens > chatMaxContextTokensMax) {
			return nil, fmt.Errorf("stored model maxContextTokens is invalid")
		}
		if cfg.Temperature != nil && !chatValidTemperature(*cfg.Temperature) {
			return nil, fmt.Errorf("stored model temperature is invalid")
		}
		if cfg.ThinkingBudgetTokens != nil && (*cfg.ThinkingBudgetTokens < chatThinkingBudgetMin || *cfg.ThinkingBudgetTokens > chatThinkingBudgetMax) {
			return nil, fmt.Errorf("stored model thinkingBudgetTokens is invalid")
		}
		out = append(out, cfg)
	}
	return out, nil
}

// chatDecodeStoredConfig decodes a persisted chat config document, applying
// defaults (showModelSelector defaults to true) and the one allowed legacy
// upgrade (models id list -> object list).
func chatDecodeStoredConfig(raw []byte, cfg *chatStoredConfig) error {
	var wire chatStoredWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	models, err := chatUpgradeLegacyModels(wire.Models)
	if err != nil {
		return err
	}
	overrides := make(map[string]chatGroupOverride, len(wire.GroupOverrides))
	for key, rawOverride := range wire.GroupOverrides {
		if strings.TrimSpace(string(rawOverride)) == "null" {
			continue
		}
		var override chatGroupOverride
		if err := json.Unmarshal(rawOverride, &override); err != nil {
			return fmt.Errorf("group override %q: %w", key, err)
		}
		if override.Models == nil {
			override.Models = []chatModelConfig{}
		}
		if override.Mode == "" {
			override.Mode = chatGroupModeInherit
		}
		overrides[key] = override
	}
	cfg.Enabled = wire.Enabled
	cfg.MagpieServiceID = wire.MagpieServiceID
	cfg.Model = wire.Model
	cfg.Models = models
	cfg.GroupOverrides = overrides
	cfg.SystemPrompt = wire.SystemPrompt
	cfg.ShowModelSelector = true
	if wire.ShowModelSelector != nil {
		cfg.ShowModelSelector = *wire.ShowModelSelector
	}
	cfg.UpdatedBy = wire.UpdatedBy
	return nil
}

// chatLoadStored reads the persisted config. Missing settings row (or missing
// value) yields defaults; an unreadable row is an internal error so a corrupt
// document never silently drops the API key. Unmarshaling over the default
// struct keeps ShowModelSelector=true for legacy stored JSON that predates the
// field, while an explicit false still overrides it.
func (a *api) chatLoadStored(ctx context.Context) (chatStoredConfig, *time.Time, *apierr.Error) {
	return a.chatLoadStoredWith(ctx, a.queries)
}

// chatLoadStoredWith reads the persisted chat config through q so callers
// inside a transaction (holding advisory locks) never borrow a second pool
// connection while their transaction is open.
func (a *api) chatLoadStoredWith(ctx context.Context, q *sqlcgen.Queries) (chatStoredConfig, *time.Time, *apierr.Error) {
	cfg := chatDefaultStored()
	row, err := q.GetSetting(ctx, chatSettingKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return cfg, nil, nil
	}
	if err != nil {
		return cfg, nil, internalError(a.logger, "read chat config", err)
	}
	if len(row.Value) > 0 {
		if err := chatDecodeStoredConfig(row.Value, &cfg); err != nil {
			a.logger.Error("chat config value is corrupt", "error", err)
			return cfg, nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "Chat 应用配置数据损坏")
		}
	}
	cfg.MagpieServiceID = strings.TrimSpace(cfg.MagpieServiceID)
	if cfg.Model == "" {
		cfg.Model = chatDefaultModel
	}
	if cfg.Models == nil {
		cfg.Models = []chatModelConfig{}
	}
	if cfg.GroupOverrides == nil {
		cfg.GroupOverrides = map[string]chatGroupOverride{}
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

func chatValidModelID(model string) bool {
	return model != "" && len(model) <= chatModelMaxLen && chatModelPattern.MatchString(model)
}

func chatContainsControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// chatValidTemperature reports whether v is a finite number within the
// Anthropic Messages API temperature range (0..1 inclusive; NaN/Inf rejected).
func chatValidTemperature(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= chatTemperatureMin && v <= chatTemperatureMax
}

// chatModelConfigInput is one entry of a PUT models array. Every field is
// optional at the wire layer so semantic problems become field-located 400
// validation errors rather than framework 422s.
type chatModelConfigInput struct {
	ID                   string   `json:"id,omitempty" doc:"模型 id（chatModelPattern；同列表唯一）"`
	DisplayName          *string  `json:"displayName,omitempty" nullable:"true" doc:"展示名（缺省＝id；1..64 字，trim，无控制字符）"`
	ThinkingEffort       *string  `json:"thinkingEffort,omitempty" nullable:"true" doc:"推理强度：low/medium/high/xhigh/max 或 null"`
	MaxContextTokens     *int     `json:"maxContextTokens,omitempty" nullable:"true" doc:"最大上下文 token（1..10000000；0/null 表示未设置）"`
	Temperature          *float64 `json:"temperature,omitempty" nullable:"true" doc:"采样温度（0..1；null 表示未设置，0 合法）"`
	ThinkingBudgetTokens *int     `json:"thinkingBudgetTokens,omitempty" nullable:"true" doc:"最大思考量（1024..1000000 整数；0/null 表示未设置）"`
}

// chatNormalizeModelConfigs validates and normalizes a models array. prefix is
// the field location of the array (body.models or
// body.groupOverrides.<key>.models) used in validation details.
func chatNormalizeModelConfigs(raw []chatModelConfigInput, prefix string) ([]chatModelConfig, *apierr.Error) {
	if len(raw) > chatModelsMax {
		return nil, chatValidationError("可选模型数量过多（上限 200）", prefix)
	}
	out := make([]chatModelConfig, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for i, item := range raw {
		location := fmt.Sprintf("%s[%d]", prefix, i)
		id := strings.TrimSpace(item.ID)
		if !chatValidModelID(id) {
			return nil, chatValidationError("模型标识非法："+truncateForMessage(id, 40), location+".id")
		}
		if seen[id] {
			return nil, chatValidationError("模型 id 重复："+id, location+".id")
		}
		seen[id] = true
		displayName := id
		if item.DisplayName != nil {
			name := strings.TrimSpace(*item.DisplayName)
			if name == "" {
				return nil, chatValidationError("展示名不能为空", location+".displayName")
			}
			displayName = name
		}
		// The default displayName (id) must satisfy the same bounds as an
		// explicit one, so a 65..128-char id cannot bypass the 64-char limit.
		if utf8.RuneCountInString(displayName) > chatModelDisplayNameMax {
			return nil, chatValidationError("展示名过长（上限 64 字）", location+".displayName")
		}
		if chatContainsControl(displayName) {
			return nil, chatValidationError("展示名不能包含控制字符", location+".displayName")
		}
		var effort *string
		if item.ThinkingEffort != nil {
			value := strings.TrimSpace(*item.ThinkingEffort)
			if !chatThinkingEfforts[value] {
				return nil, chatValidationError("推理强度只能是 low/medium/high/xhigh/max 或 null", location+".thinkingEffort")
			}
			copied := value
			effort = &copied
		}
		var maxTokens *int
		if item.MaxContextTokens != nil {
			value := *item.MaxContextTokens
			if value != 0 {
				if value < 0 || value > chatMaxContextTokensMax {
					return nil, chatValidationError("最大上下文 token 必须在 1 到 10000000 之间", location+".maxContextTokens")
				}
				copied := value
				maxTokens = &copied
			}
		}
		var temperature *float64
		if item.Temperature != nil {
			value := *item.Temperature
			if !chatValidTemperature(value) {
				return nil, chatValidationError("采样温度必须在 0 到 1 之间", location+".temperature")
			}
			copied := value
			temperature = &copied
		}
		var thinkingBudget *int
		if item.ThinkingBudgetTokens != nil {
			value := *item.ThinkingBudgetTokens
			if value != 0 {
				if value < chatThinkingBudgetMin || value > chatThinkingBudgetMax {
					return nil, chatValidationError("最大思考量必须在 1024 到 1000000 之间", location+".thinkingBudgetTokens")
				}
				copied := value
				thinkingBudget = &copied
			}
		}
		out = append(out, chatModelConfig{
			ID:                   id,
			DisplayName:          displayName,
			ThinkingEffort:       effort,
			MaxContextTokens:     maxTokens,
			Temperature:          temperature,
			ThinkingBudgetTokens: thinkingBudget,
		})
	}
	return out, nil
}

func chatCloneModelConfig(item chatModelConfig) chatModelConfig {
	out := chatModelConfig{ID: item.ID, DisplayName: item.DisplayName}
	if item.ThinkingEffort != nil {
		value := *item.ThinkingEffort
		out.ThinkingEffort = &value
	}
	if item.MaxContextTokens != nil {
		value := *item.MaxContextTokens
		out.MaxContextTokens = &value
	}
	if item.Temperature != nil {
		value := *item.Temperature
		out.Temperature = &value
	}
	if item.ThinkingBudgetTokens != nil {
		value := *item.ThinkingBudgetTokens
		out.ThinkingBudgetTokens = &value
	}
	return out
}

func chatCloneModelConfigs(items []chatModelConfig) []chatModelConfig {
	out := make([]chatModelConfig, 0, len(items))
	for _, item := range items {
		out = append(out, chatCloneModelConfig(item))
	}
	return out
}

// chatUpsertModelConfigs merges extra into base by id: existing ids are
// replaced wholesale with the provided object, new ids are appended at the end.
func chatUpsertModelConfigs(base, extra []chatModelConfig) []chatModelConfig {
	out := chatCloneModelConfigs(base)
	index := make(map[string]int, len(out))
	for i, item := range out {
		index[item.ID] = i
	}
	for _, item := range extra {
		if idx, ok := index[item.ID]; ok {
			out[idx] = chatCloneModelConfig(item)
			continue
		}
		index[item.ID] = len(out)
		out = append(out, chatCloneModelConfig(item))
	}
	return out
}

func chatModelListHas(items []chatModelConfig, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

// chatGroupOverrideInput is the PUT representation of one group override.
type chatGroupOverrideInput struct {
	Mode   string                 `json:"mode,omitempty" doc:"inherit（默认）/append/overwrite"`
	Model  *string                `json:"model,omitempty" nullable:"true" doc:"本组默认模型；null/省略＝继承父组"`
	Models []chatModelConfigInput `json:"models,omitempty" doc:"本组追加或覆盖的模型列表"`
}

// chatNormalizeGroupOverrides validates the PUT groupOverrides map against the
// already-validated normal base, enforcing the vip <- normal, svip <- vip chain
// in order. Unknown group keys, invalid modes, invalid entries and a resulting
// default model outside the resolved group list are field-located 400s.
func chatNormalizeGroupOverrides(raw map[string]chatGroupOverrideInput, baseModel string, baseModels []chatModelConfig) (map[string]chatGroupOverride, *apierr.Error) {
	out := make(map[string]chatGroupOverride, len(raw))
	for key := range raw {
		if key != "vip" && key != "svip" {
			return nil, chatValidationError("不支持的分组覆盖："+truncateForMessage(key, 40), "body.groupOverrides."+key)
		}
	}
	currentModel := baseModel
	currentModels := chatCloneModelConfigs(baseModels)
	for _, key := range chatGroupOverrideOrder {
		input, ok := raw[key]
		if !ok {
			continue
		}
		location := "body.groupOverrides." + key
		mode := strings.TrimSpace(input.Mode)
		if mode == "" {
			mode = chatGroupModeInherit
		}
		override := chatGroupOverride{Mode: mode, Models: []chatModelConfig{}}
		switch mode {
		case chatGroupModeInherit:
			// Inherit ignores any model/models payload: parent result passes
			// through untouched.
			out[key] = override
			continue
		case chatGroupModeAppend:
		case chatGroupModeOverwrite:
		default:
			return nil, chatValidationError("分组模式只能是 inherit/append/overwrite", location+".mode")
		}
		models, normalizeErr := chatNormalizeModelConfigs(input.Models, location+".models")
		if normalizeErr != nil {
			return nil, normalizeErr
		}
		var explicitModel *string
		if input.Model != nil {
			value := strings.TrimSpace(*input.Model)
			if value != "" {
				if !chatValidModelID(value) {
					return nil, chatValidationError("默认模型非法，只能包含字母、数字与 . _ : / -", location+".model")
				}
				copied := value
				explicitModel = &copied
			}
		}
		switch mode {
		case chatGroupModeAppend:
			merged := chatUpsertModelConfigs(currentModels, models)
			if len(merged) > chatModelsMax {
				return nil, chatValidationError("追加后模型数量过多（上限 200）", location+".models")
			}
			effectiveModel := currentModel
			if explicitModel != nil {
				effectiveModel = *explicitModel
			}
			// The effective default (inherited or explicit) must stay inside the
			// merged list whenever that list is non-empty, not only when the
			// group overrides the model explicitly.
			if len(merged) > 0 && !chatModelListHas(merged, effectiveModel) {
				return nil, chatValidationError("默认模型必须是本组可选模型之一", location+".model")
			}
			currentModels = merged
			currentModel = effectiveModel
		case chatGroupModeOverwrite:
			if len(input.Models) == 0 {
				return nil, chatValidationError("overwrite 模式必须提供非空 models", location+".models")
			}
			effectiveModel := currentModel
			if explicitModel != nil {
				effectiveModel = *explicitModel
			}
			if len(models) > 0 && !chatModelListHas(models, effectiveModel) {
				return nil, chatValidationError("默认模型必须是本组可选模型之一", location+".model")
			}
			currentModels = models
			currentModel = effectiveModel
		}
		override.Model = explicitModel
		override.Models = models
		out[key] = override
	}
	return out, nil
}

// chatResolveGroupModels computes the effective default model and model list
// for a group. normal uses the base config; vip applies its override over
// normal; svip applies its override over vip's resolved result; any other
// group key resolves to the normal result. It is pure and returns an error only
// when persisted override data is corrupt (invalid mode).
func chatResolveGroupModels(cfg chatStoredConfig, groupKey string) (string, []chatModelConfig, error) {
	model := chatNormalizeModel(cfg.Model)
	if model == "" {
		model = chatDefaultModel
	}
	models := chatCloneModelConfigs(cfg.Models)
	switch strings.TrimSpace(groupKey) {
	case "vip":
		return chatApplyGroupChain(model, models, cfg.GroupOverrides, []string{"vip"})
	case "svip":
		return chatApplyGroupChain(model, models, cfg.GroupOverrides, []string{"vip", "svip"})
	default:
		return model, models, nil
	}
}

func chatApplyGroupChain(model string, models []chatModelConfig, overrides map[string]chatGroupOverride, chain []string) (string, []chatModelConfig, error) {
	for _, key := range chain {
		override, ok := overrides[key]
		if !ok {
			continue
		}
		mode := strings.TrimSpace(override.Mode)
		if mode == "" {
			mode = chatGroupModeInherit
		}
		switch mode {
		case chatGroupModeInherit:
			continue
		case chatGroupModeAppend:
			models = chatUpsertModelConfigs(models, override.Models)
		case chatGroupModeOverwrite:
			models = chatCloneModelConfigs(override.Models)
		default:
			return "", nil, fmt.Errorf("chat group override %q has invalid mode %q", key, mode)
		}
		if override.Model != nil {
			if value := strings.TrimSpace(*override.Model); value != "" {
				model = value
			}
		}
	}
	if models == nil {
		models = []chatModelConfig{}
	}
	return model, models, nil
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
	return a.chatResolveGatewayServiceFromWith(ctx, a.queries, cfg)
}

// chatResolveGatewayServiceFromWith resolves against q (transaction-bound when
// called while holding the per-account binding lock).
func (a *api) chatResolveGatewayServiceFromWith(ctx context.Context, q *sqlcgen.Queries, cfg chatStoredConfig) (chatGatewayService, *apierr.Error) {
	if configuredID := strings.TrimSpace(cfg.MagpieServiceID); configuredID != "" && magpieUUIDPattern.MatchString(configuredID) {
		row, err := q.GetMagpieServiceByID(ctx, configuredID)
		if err == nil {
			if row.Enabled {
				return chatGatewayServiceFromByID(row), nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return chatGatewayService{}, internalError(a.logger, "load chat magpie service", err)
		}
	}
	row, err := q.GetDefaultMagpieService(ctx)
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
	return a.chatResolveGatewayServiceWith(ctx, a.queries)
}

// chatResolveGatewayServiceWith loads config and resolves the effective service
// through q (used inside the binding-lock transaction).
func (a *api) chatResolveGatewayServiceWith(ctx context.Context, q *sqlcgen.Queries) (chatGatewayService, chatStoredConfig, *apierr.Error) {
	cfg, _, apiErr := a.chatLoadStoredWith(ctx, q)
	if apiErr != nil {
		return chatGatewayService{}, chatStoredConfig{}, apiErr
	}
	svc, apiErr := a.chatResolveGatewayServiceFromWith(ctx, q, cfg)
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
	Enabled           bool                            `json:"enabled" doc:"是否启用 chat 站点运行时配置"`
	MagpieServiceID   string                          `json:"magpieServiceId" doc:"绑定的 Magpie 服务 id（生效服务）"`
	MagpieServiceName string                          `json:"magpieServiceName,omitempty" doc:"绑定服务名称（只读）"`
	BaseURL           string                          `json:"baseUrl" doc:"派生网关地址（来自所选 Magpie 服务，只读）"`
	ShowModelSelector bool                            `json:"showModelSelector" doc:"聊天页是否显示模型选择器"`
	Model             string                          `json:"model" doc:"normal 组默认模型"`
	Models            []chatModelConfig               `json:"models" nullable:"false" doc:"normal 组可选模型列表（空＝使用网关 /v1/models 全集）"`
	SystemPrompt      string                          `json:"systemPrompt" doc:"附加系统提示词"`
	GroupOverrides    map[string]chatGroupOverrideDTO `json:"groupOverrides" nullable:"false" doc:"分组模型覆盖（vip/svip；空对象＝无覆盖）"`
	UpdatedAt         *time.Time                      `json:"updatedAt" doc:"最近一次保存时间（未保存为 null）"`
	UpdatedBy         string                          `json:"updatedBy" doc:"最近一次保存人用户名"`
}

// chatGroupOverrideDTO is the admin GET/PUT representation of one group
// override. Model is null when the group inherits the parent's default model;
// Models is always an array (empty when inherit).
type chatGroupOverrideDTO struct {
	Mode   string            `json:"mode" doc:"inherit/append/overwrite"`
	Model  *string           `json:"model" nullable:"true" doc:"本组默认模型；null＝继承父组"`
	Models []chatModelConfig `json:"models" nullable:"false" doc:"本组追加/覆盖的模型列表"`
}

type chatConfigGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         chatConfigDTO
}

type chatConfigPutInput struct {
	Body struct {
		Enabled           bool                              `json:"enabled" doc:"是否启用"`
		MagpieServiceID   string                            `json:"magpieServiceId,omitempty" doc:"默认网关绑定的 Magpie 服务 id（必须存在且启用）"`
		ShowModelSelector *bool                             `json:"showModelSelector,omitempty" doc:"聊天页是否显示模型选择器（默认 true）"`
		Model             string                            `json:"model" doc:"normal 组默认模型"`
		Models            []chatModelConfigInput            `json:"models,omitempty" doc:"normal 组可选模型列表（空＝使用网关 /v1/models 全集）"`
		SystemPrompt      string                            `json:"systemPrompt,omitempty" doc:"附加系统提示词（上限 8000 字）"`
		GroupOverrides    map[string]chatGroupOverrideInput `json:"groupOverrides,omitempty" doc:"分组覆盖（仅允许 vip/svip；mode=inherit/append/overwrite）"`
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
	overrides := make(map[string]chatGroupOverrideDTO, len(cfg.GroupOverrides))
	for _, key := range chatGroupOverrideOrder {
		override, ok := cfg.GroupOverrides[key]
		if !ok {
			continue
		}
		mode := strings.TrimSpace(override.Mode)
		if mode == "" {
			mode = chatGroupModeInherit
		}
		var model *string
		if override.Model != nil {
			if value := strings.TrimSpace(*override.Model); value != "" {
				copied := value
				model = &copied
			}
		}
		overrides[key] = chatGroupOverrideDTO{
			Mode:   mode,
			Model:  model,
			Models: chatCloneModelConfigs(override.Models),
		}
	}
	dto := chatConfigDTO{
		Enabled:           cfg.Enabled,
		MagpieServiceID:   cfg.MagpieServiceID,
		ShowModelSelector: cfg.ShowModelSelector,
		Model:             cfg.Model,
		Models:            chatCloneModelConfigs(cfg.Models),
		SystemPrompt:      cfg.SystemPrompt,
		GroupOverrides:    overrides,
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
	if resolveErr != nil && resolveErr.Code != apierr.CodeAppNotConfigured {
		// A database/IO failure is not "no service configured": surface the
		// 5xx instead of masking it as an unbound config.
		return nil, resolveErr
	}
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
	models, normalizeErr := chatNormalizeModelConfigs(in.Body.Models, "body.models")
	if normalizeErr != nil {
		return nil, normalizeErr
	}
	if len(models) > 0 && !chatModelListHas(models, model) {
		return nil, chatValidationError("默认模型必须是可选模型之一", "body.model")
	}
	overrides, overrideErr := chatNormalizeGroupOverrides(in.Body.GroupOverrides, model, models)
	if overrideErr != nil {
		return nil, overrideErr
	}
	if utf8.RuneCountInString(in.Body.SystemPrompt) > chatSystemPromptMaxRun {
		return nil, chatValidationError("系统提示词过长（上限 8000 字）", "body.systemPrompt")
	}

	next := chatStoredConfig{
		Enabled:           in.Body.Enabled,
		MagpieServiceID:   svc.ID,
		Model:             model,
		Models:            models,
		GroupOverrides:    overrides,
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
	overrideKeys := make([]string, 0, len(next.GroupOverrides))
	for key := range next.GroupOverrides {
		overrideKeys = append(overrideKeys, key)
	}
	sort.Strings(overrideKeys)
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
				"groupOverrides":    overrideKeys,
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
	Enabled           bool               `json:"enabled"`
	BaseURL           string             `json:"baseUrl,omitempty"`
	ShowModelSelector *bool              `json:"showModelSelector,omitempty"`
	Model             string             `json:"model,omitempty"`
	Models            *[]chatModelConfig `json:"models,omitempty"`
	SystemPrompt      string             `json:"systemPrompt,omitempty"`
	GroupKey          string             `json:"groupKey,omitempty"`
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
	// 登录者本人的专属 Magpie Key。匿名访客按 normal 组解析模型配置。
	resolvedModel, resolvedModels, resolveModelErr := chatResolveGroupModels(cfg, magpieDefaultGroupKey)
	if resolveModelErr != nil {
		a.logger.Error("chat config group resolution failed", "error", resolveModelErr)
		writeBody(http.StatusOK, chatPublicConfigBody{Enabled: false})
		return
	}
	showModelSelector := cfg.ShowModelSelector
	writeBody(http.StatusOK, chatPublicConfigBody{
		Enabled:           true,
		BaseURL:           svc.BaseURL,
		ShowModelSelector: &showModelSelector,
		Model:             resolvedModel,
		Models:            &resolvedModels,
		SystemPrompt:      cfg.SystemPrompt,
		GroupKey:          magpieDefaultGroupKey,
	})
}
