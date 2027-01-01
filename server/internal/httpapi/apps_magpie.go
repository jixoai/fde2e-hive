// Hive Magpie 服务管理（独立于 Token API 模板的 Magpie 控制面）。
//
// 管三件事：
//   - Magpie 实例（base_url + AES-256-GCM 加密存储的 web key，不返回明文）
//   - 用户分组（普通组 / VIP 组 / SVIP 组；默认余额额度与并发；修改并发时经
//     Magpie Web API 批量更新该分组所有用户 Key 的 maxConcurrency）
//   - 用户专属 Magpie Key 的绑定与余额（积分余额＝Hive 钱包；Magpie limit 仅内部派生为 余额+已用，不是用户概念）
//
// 边界：用户自己的 gateway key 只在登录者的 /api/chat/key/ensure 响应里出现；
// 管理面只回显掩码；审计只记变更事实，不含 Key 或 Web Key 明文。
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
)

const (
	magpieSecretMask      = "••••••••"
	magpieMaxBalanceCents = 100000000 // $1,000,000.00
	magpieMaxConcurrency  = 1000
	magpieMinCostDollars  = 0.0001 // Magpie cost 0 表示无限；$0 额度映射到最小正数上限
	magpieBalanceGrantAdd = "add"
	magpieBalanceGrantSet = "set"
	magpieDefaultGroupKey = "normal"
	magpieTestTimeout     = 10 * time.Second
)

var (
	magpieSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)
	magpieUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// magpieServiceWebKeyAAD binds a sealed web key to its service row; a DB dump
// cannot replay it onto another service id.
func magpieServiceWebKeyAAD(serviceID string) []byte {
	return []byte("magpie-service/" + serviceID + "/web-key")
}

// magpieUserKeyAAD binds a sealed per-user gateway key to its account + service.
func magpieUserKeyAAD(accountID, serviceID string) []byte {
	return []byte("magpie-user-key/" + accountID + "/" + serviceID)
}

// magpieCostDollarsFromCents converts an INTERNAL derived Magpie total-cost
// limit (cents; balance + used) into the USD cost value sent to Magpie. A zero
// limit must still block usage, but Magpie treats cost 0 as "no limit", so it
// maps to the smallest positive cap (0.0001 USD, Magpie's rounding precision).
func magpieCostDollarsFromCents(cents int32) float64 {
	if cents <= 0 {
		return magpieMinCostDollars
	}
	return float64(cents) / 100
}

func magpieAdminErrorMessage(err error) string {
	switch {
	case errors.Is(err, magpie.ErrNotConfigured):
		return "未配置 Magpie Web Key"
	case errors.Is(err, magpie.ErrUnauthorized):
		return "Magpie Web 登录失败（Web Key 可能已失效）"
	case errors.Is(err, magpie.ErrUpstream):
		return "Magpie 上游请求失败"
	default:
		return "Magpie 请求失败"
	}
}

func magpieAdminError(err error) *apierr.Error {
	switch {
	case errors.Is(err, magpie.ErrNotConfigured):
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 服务尚未配置 Web Key").
			WithAction("请先在 Magpie 管理页配置服务的 Web Key")
	case errors.Is(err, magpie.ErrUnauthorized):
		return apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"Magpie Web 登录失败").
			WithHint("服务端保存的 Magpie Web Key 可能已失效").
			WithAction("请在 Magpie 管理页更新 Web Key 并测试连接")
	case errors.Is(err, magpie.ErrUpstream):
		return apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"Magpie 上游请求失败").
			WithHint("Magpie Web API 返回异常或网络不可达").
			WithAction("请稍后重试；持续失败请检查服务地址与连通性")
	default:
		return apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"Magpie 请求失败").
			WithHint("Magpie Web API 返回异常或网络不可达").
			WithAction("请稍后重试")
	}
}

// ---------------------------------------------------------------------------
// crypto helpers
// ---------------------------------------------------------------------------

func (a *api) magpieSeal(plain string, aad []byte) ([]byte, *apierr.Error) {
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		a.logger.Error("magpie: derive config key failed", "error", err)
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"服务端未配置配置加密密钥，无法保存 Magpie 凭据").
			WithAction("请联系管理员配置 AUTH_SECRET")
	}
	sealed, err := endpointcrypto.Encrypt(key, []byte(plain), aad)
	if err != nil {
		a.logger.Error("magpie: encrypt credential failed", "error", err)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "Magpie 凭据加密失败")
	}
	return sealed, nil
}

func (a *api) magpieOpen(sealed []byte, aad []byte) (string, error) {
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		return "", err
	}
	plain, err := endpointcrypto.Decrypt(key, sealed, aad)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// magpieClientFor builds a web client for one service. Non-loopback hosts go
// through netguard so an operator-supplied URL cannot reach private ranges.
func (a *api) magpieClientFor(baseURL, webKey string) *magpie.Client {
	return magpie.NewWithTransport(baseURL, strings.TrimSpace(webKey), chatProbeTransport(baseURL))
}

func magpieTruncate(value string, max int) string {
	if utf8.RuneCountInString(value) <= max {
		return value
	}
	return string([]rune(value)[:max]) + "…"
}

func (a *api) magpieValidateWebKey(raw string) (string, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", "Magpie Web Key 不能为空"
	}
	if len(value) > 512 {
		return "", "Magpie Web Key 过长（上限 512）"
	}
	if strings.ContainsAny(value, "\r\n\t ") {
		return "", "Magpie Web Key 不能包含空白字符"
	}
	return value, ""
}

func (a *api) magpieValidateServiceInput(slug, name, baseURL string, requireWebKey bool, webKey string) (string, string, string, string, *apierr.Error) {
	slug = strings.TrimSpace(slug)
	if !magpieSlugPattern.MatchString(slug) {
		return "", "", "", "", chatValidationError("服务标识只能使用小写字母、数字、_ 与 -（2–32 位）", "body.slug")
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return "", "", "", "", chatValidationError("服务名称不能为空且不超过 64 字", "body.name")
	}
	normalizedBase, problem := chatNormalizeBaseURL(baseURL)
	if problem != "" {
		return "", "", "", "", chatValidationError(problem, "body.baseUrl")
	}
	key, problem := a.magpieValidateWebKey(webKey)
	if problem != "" && requireWebKey {
		return "", "", "", "", chatValidationError(problem, "body.webKey")
	}
	return slug, name, normalizedBase, key, nil
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type magpieServiceDTO struct {
	ID               string    `json:"id" doc:"服务 id"`
	Slug             string    `json:"slug" doc:"服务唯一标识"`
	Name             string    `json:"name" doc:"服务名称"`
	BaseURL          string    `json:"baseUrl" doc:"Magpie Web/网关地址"`
	Enabled          bool      `json:"enabled" doc:"是否启用"`
	IsDefault        bool      `json:"isDefault" doc:"是否默认服务（chat 首次绑定使用）"`
	WebKeyConfigured bool      `json:"webKeyConfigured" doc:"是否已保存 Web Key"`
	WebKeyMask       string    `json:"webKeyMask" doc:"Web Key 掩码（未配置为空串）"`
	UserKeyCount     int       `json:"userKeyCount" doc:"已绑定的用户 Key 数"`
	CreatedAt        time.Time `json:"createdAt" doc:"创建时间"`
	UpdatedAt        time.Time `json:"updatedAt" doc:"更新时间"`
}

type magpieServiceListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []magpieServiceDTO `json:"items" doc:"Magpie 服务列表"`
	}
}

type magpieServiceCreateInput struct {
	Body struct {
		Slug      string `json:"slug" doc:"服务唯一标识（小写字母/数字/_/-，2–32）"`
		Name      string `json:"name" doc:"服务名称（1–64）"`
		BaseURL   string `json:"baseUrl" doc:"Magpie Web/网关地址（https；仅本机回环允许 http）"`
		WebKey    string `json:"webKey" doc:"Magpie Web Key（加密存储，不回显明文）"`
		Enabled   *bool  `json:"enabled,omitempty" doc:"是否启用（默认 true）"`
		IsDefault *bool  `json:"isDefault,omitempty" doc:"是否设为默认服务（首个服务自动为默认）"`
	}
}

type magpieServiceOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Service magpieServiceDTO `json:"service" doc:"Magpie 服务"`
	}
}

type magpieServiceIDInput struct {
	ID string `path:"id" doc:"Magpie 服务 id"`
}

type magpieServiceUpdateInput struct {
	ID   string `path:"id" doc:"Magpie 服务 id"`
	Body struct {
		Name        *string `json:"name,omitempty" doc:"新名称"`
		BaseURL     *string `json:"baseUrl,omitempty" doc:"新地址（已有用户 Key 绑定时不可修改）"`
		WebKey      string  `json:"webKey,omitempty" doc:"新 Web Key（留空保持现有）"`
		ClearWebKey bool    `json:"clearWebKey,omitempty" doc:"true＝清除 Web Key（仅未启用时允许）"`
		Enabled     *bool   `json:"enabled,omitempty" doc:"是否启用"`
		IsDefault   *bool   `json:"isDefault,omitempty" doc:"是否设为默认服务"`
	}
}

type magpieServiceDeleteOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否已删除"`
	}
}

type magpieServiceTestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK        bool   `json:"ok" doc:"是否连通且 Web Key 有效"`
		BaseURL   string `json:"baseUrl" doc:"测试的服务地址"`
		KeyCount  int    `json:"keyCount" doc:"Magpie 返回的网关 Key 数量"`
		LatencyMs int64  `json:"latencyMs" doc:"请求耗时（毫秒）"`
	}
}

type magpieGroupDTO struct {
	Key                 string    `json:"key" doc:"分组标识"`
	Name                string    `json:"name" doc:"分组名称"`
	DefaultBalanceCents int       `json:"defaultBalanceCents" doc:"新绑定用户的初始余额（分）"`
	Concurrency         int       `json:"concurrency" doc:"并发上限"`
	SortOrder           int       `json:"sortOrder" doc:"排序"`
	MemberCount         int       `json:"memberCount" doc:"组内用户 Key 数"`
	UpdatedAt           time.Time `json:"updatedAt" doc:"更新时间"`
}

type magpieGroupListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []magpieGroupDTO `json:"items" doc:"分组列表"`
	}
}

type magpieGroupApplyFailureDTO struct {
	AccountID string `json:"accountId" doc:"账号 id"`
	Username  string `json:"username" doc:"用户名"`
	Error     string `json:"error" doc:"失败原因"`
}

type magpieGroupApplyDTO struct {
	Total     int                          `json:"total" doc:"尝试更新的用户 Key 数"`
	Succeeded int                          `json:"succeeded" doc:"成功数"`
	Failed    []magpieGroupApplyFailureDTO `json:"failed" doc:"失败项"`
}

type magpieGroupUpdateInput struct {
	Key  string `path:"key" doc:"分组标识"`
	Body struct {
		Name                *string `json:"name,omitempty" doc:"新名称"`
		DefaultBalanceCents *int    `json:"defaultBalanceCents,omitempty" doc:"新绑定用户的初始余额（分）"`
		Concurrency         *int    `json:"concurrency,omitempty" doc:"新并发（传入即向组内所有用户 Key 批量下发 maxConcurrency）"`
	}
}

type magpieGroupUpdateOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Group magpieGroupDTO       `json:"group" doc:"分组"`
		Apply *magpieGroupApplyDTO `json:"apply" doc:"并发批量下发结果（仅在传入 concurrency 时返回）"`
	}
}

type magpieBindingDTO struct {
	AccountID       string     `json:"accountId" doc:"账号 id"`
	Username        string     `json:"username" doc:"用户名"`
	DisplayName     string     `json:"displayName" doc:"展示名"`
	ServiceID       string     `json:"serviceId" doc:"Magpie 服务 id"`
	ServiceSlug     string     `json:"serviceSlug" doc:"服务标识"`
	ServiceName     string     `json:"serviceName" doc:"服务名称"`
	BaseURL         string     `json:"baseUrl" doc:"服务地址"`
	MagpieKeyID     string     `json:"magpieKeyId" doc:"Magpie 网关 Key id"`
	MagpieKeyName   string     `json:"magpieKeyName" doc:"Magpie 网关 Key 名称"`
	MagpieKeyMasked string     `json:"magpieKeyMasked" doc:"Magpie 网关 Key 掩码"`
	GroupKey        string     `json:"groupKey" doc:"分组标识"`
	GroupName       string     `json:"groupName" doc:"分组名称"`
	Concurrency     int        `json:"concurrency" doc:"该用户 Key 的分组并发"`
	BalanceCents    int        `json:"balanceCents" doc:"积分余额（分；可花费）"`
	QuotasEnabled   bool       `json:"quotasEnabled" doc:"Magpie Key 是否已开启可看额度（quotas-key）"`
	UsedCents       int        `json:"usedCents" doc:"已使用（分；同步自 Magpie used.cost，缺失用 spend.total.cost）"`
	UsageSyncedAt   *time.Time `json:"usageSyncedAt,omitempty" doc:"用量缓存最近同步时间（尚未同步为空）"`
	CreatedAt       time.Time  `json:"createdAt" doc:"绑定时间"`
	UpdatedAt       time.Time  `json:"updatedAt" doc:"更新时间"`
}

type magpieBindingsListInput struct {
	Query    string `query:"q,omitempty" doc:"搜索用户名、展示名或 Key 名称"`
	GroupKey string `query:"groupKey,omitempty" doc:"按分组过滤"`
}

type magpieBindingsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []magpieBindingDTO `json:"items" doc:"已绑定用户 Key 列表"`
	}
}

type magpieBindingUpdateInput struct {
	AccountID string `path:"accountId" doc:"账号 id"`
	Body      struct {
		GroupKey     *string `json:"groupKey,omitempty" doc:"新分组；未提供 balanceCents 时使用新分组初始余额"`
		BalanceCents *int    `json:"balanceCents,omitempty" doc:"新积分余额（分）"`
	}
}

type magpieBindingOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Binding magpieBindingDTO `json:"binding" doc:"用户 Key 绑定"`
	}
}

type magpieAccountOptionDTO struct {
	ID            string     `json:"id" doc:"账号 id"`
	Username      string     `json:"username" doc:"用户名"`
	DisplayName   string     `json:"displayName" doc:"展示名"`
	Role          string     `json:"role" doc:"角色"`
	Status        string     `json:"status" doc:"状态"`
	Bound         bool       `json:"bound" doc:"是否已绑定 Magpie Key"`
	GroupKey      string     `json:"groupKey,omitempty" doc:"已绑定分组"`
	BalanceCents  int        `json:"balanceCents,omitempty" doc:"积分余额（分；可花费）"`
	QuotasEnabled bool       `json:"quotasEnabled" doc:"Magpie Key 是否已开启可看额度（quotas-key）"`
	UsedCents     int        `json:"usedCents" doc:"已使用（分；同步自 Magpie cost）"`
	UsageSyncedAt *time.Time `json:"usageSyncedAt,omitempty" doc:"用量缓存最近同步时间"`
}

type magpieAccountsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []magpieAccountOptionDTO `json:"items" doc:"账号列表（供批量选择目标）"`
	}
}

type magpieGrantFailureDTO struct {
	AccountID string `json:"accountId" doc:"账号 id"`
	Username  string `json:"username" doc:"用户名（未知账号为空）"`
	Error     string `json:"error" doc:"失败原因"`
}

type magpieGrantInput struct {
	Body struct {
		GroupKey    string   `json:"groupKey,omitempty" doc:"目标分组（与 accountIds 二选一）"`
		AccountIDs  []string `json:"accountIds,omitempty" doc:"目标账号 id 列表（与 groupKey 二选一）"`
		AmountCents int      `json:"amountCents" doc:"分发额度（分）"`
		Mode        string   `json:"mode,omitempty" doc:"add＝在现有余额上累加（默认）；set＝设为指定余额"`
	}
}

type magpieGrantOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Mode        string                  `json:"mode" doc:"add | set"`
		AmountCents int                     `json:"amountCents" doc:"分发额度（分）"`
		Total       int                     `json:"total" doc:"目标总数"`
		Succeeded   int                     `json:"succeeded" doc:"成功数"`
		Failed      []magpieGrantFailureDTO `json:"failed" doc:"失败项"`
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func init() { registerAPISlice("apps-magpie", registerMagpieOperations) }

func registerMagpieOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-services-list",
		Method:      http.MethodGet,
		Path:        "/api/apps/magpie/services",
		Summary:     "列出 Magpie 服务（管理员）",
		Description: "返回已配置的 Magpie 实例列表；Web Key 只返回是否配置与掩码，绝不返回明文。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.listMagpieServices)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "apps-magpie-services-create",
		Method:        http.MethodPost,
		Path:          "/api/apps/magpie/services",
		Summary:       "新增 Magpie 服务（管理员）",
		Description:   "保存 baseUrl + Magpie Web Key（AES-256-GCM 加密入库，AAD 绑定服务 id）；首个服务自动设为默认。",
		Tags:          []string{"apps", "magpie"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, a.createMagpieService)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-services-update",
		Method:      http.MethodPut,
		Path:        "/api/apps/magpie/services/{id}",
		Summary:     "修改 Magpie 服务（管理员）",
		Description: "局部更新名称、Web Key、启用状态与默认标记；已有用户 Key 绑定时禁止修改 Base URL。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.updateMagpieService)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-services-delete",
		Method:      http.MethodDelete,
		Path:        "/api/apps/magpie/services/{id}",
		Summary:     "删除 Magpie 服务（管理员）",
		Description: "仅当服务没有绑定的用户 Key 时可删除；删除后默认标记随之清除。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, a.deleteMagpieService)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-services-test",
		Method:      http.MethodPost,
		Path:        "/api/apps/magpie/services/{id}/test",
		Summary:     "测试 Magpie 服务连通性（管理员）",
		Description: "使用保存的 Web Key 登录 Magpie Web API 并列出网关 Key，验证地址与 Web Key 可用。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 502, 503},
	}, a.testMagpieService)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-groups-list",
		Method:      http.MethodGet,
		Path:        "/api/apps/magpie/groups",
		Summary:     "列出 Magpie 用户分组（管理员）",
		Description: "返回分组默认余额额度（分）、并发与成员数。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.listMagpieGroups)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-groups-update",
		Method:      http.MethodPut,
		Path:        "/api/apps/magpie/groups/{key}",
		Summary:     "修改 Magpie 分组（管理员）",
		Description: "更新分组名称、默认余额额度与并发；传入 concurrency 时逐一对组内用户 Key 调用 Magpie concurrency-key 批量下发并返回结果。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 502, 503},
	}, a.updateMagpieGroup)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-bindings-list",
		Method:      http.MethodGet,
		Path:        "/api/apps/magpie/bindings",
		Summary:     "列出用户 Magpie Key 绑定（管理员）",
		Description: "返回已绑定用户专属 Key 的分组、掩码、积分余额、已使用与更新时间（绝不含 Key 明文）。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.listMagpieBindings)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-accounts-list",
		Method:      http.MethodGet,
		Path:        "/api/apps/magpie/accounts",
		Summary:     "列出账号（附 Magpie 绑定状态，管理员）",
		Description: "一次性返回账号列表及是否绑定 Magpie Key、所属分组与余额额度，供批量分发余额选择目标。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.listMagpieAccounts)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-bindings-update",
		Method:      http.MethodPut,
		Path:        "/api/apps/magpie/bindings/{accountId}",
		Summary:     "调整用户 Magpie Key（管理员）",
		Description: "修改绑定用户的分组和/或积分余额；分组变更时调用 Magpie 更新该 Key 的并发，余额变更后内部派生下发 Magpie limit（余额+已用）与 on/off。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 502, 503},
	}, a.updateMagpieBinding)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "apps-magpie-balances-grant",
		Method:      http.MethodPost,
		Path:        "/api/apps/magpie/balances/grant",
		Summary:     "批量分发 Magpie 余额（管理员）",
		Description: "对指定分组或一批账号调整积分余额（mode=add 累加、mode=set 设为指定余额）；内部派生下发 Magpie limit 与 on/off；逐用户报告成功与失败。",
		Tags:        []string{"apps", "magpie"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 502, 503},
	}, a.grantMagpieBalances)
}

// ---------------------------------------------------------------------------
// service handlers
// ---------------------------------------------------------------------------

func (a *api) magpieServiceFromListRow(row sqlcgen.ListMagpieServicesRow) magpieServiceDTO {
	dto := magpieServiceDTO{
		ID:               row.ID,
		Slug:             row.Slug,
		Name:             row.Name,
		BaseURL:          row.BaseUrl,
		Enabled:          row.Enabled,
		IsDefault:        row.IsDefault,
		WebKeyConfigured: row.WebKeyConfigured,
		UserKeyCount:     int(row.UserKeyCount),
	}
	if row.WebKeyConfigured {
		dto.WebKeyMask = magpieSecretMask
	}
	if row.CreatedAt.Valid {
		dto.CreatedAt = row.CreatedAt.Time
	}
	if row.UpdatedAt.Valid {
		dto.UpdatedAt = row.UpdatedAt.Time
	}
	return dto
}

func (a *api) listMagpieServices(ctx context.Context, _ *struct{}) (*magpieServiceListOutput, error) {
	if _, err := requireAdminConsole(ctx); err != nil {
		return nil, err
	}
	rows, err := a.queries.ListMagpieServices(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list magpie services", err)
	}
	out := &magpieServiceListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]magpieServiceDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, a.magpieServiceFromListRow(row))
	}
	return out, nil
}

func (a *api) createMagpieService(ctx context.Context, in *magpieServiceCreateInput) (*magpieServiceOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	slug, name, baseURL, webKey, apiErr := a.magpieValidateServiceInput(
		in.Body.Slug, in.Body.Name, in.Body.BaseURL, true, in.Body.WebKey)
	if apiErr != nil {
		return nil, apiErr
	}
	enabled := true
	if in.Body.Enabled != nil {
		enabled = *in.Body.Enabled
	}
	id, uuidErr := tokenAPINewUUID()
	if uuidErr != nil {
		return nil, internalError(a.logger, "generate magpie service id", uuidErr)
	}
	sealed, apiErr := a.magpieSeal(webKey, magpieServiceWebKeyAAD(id))
	if apiErr != nil {
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)
	var created magpieServiceDTO
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		count, err := q.CountMagpieServices(ctx)
		if err != nil {
			return err
		}
		// The first service is always the default: the chat first-use binding
		// needs an enabled default instance, and create dialogs default the
		// switch to off when the list was empty.
		isDefault := count == 0
		if count > 0 && in.Body.IsDefault != nil {
			isDefault = *in.Body.IsDefault
		}
		if isDefault {
			if err := q.ClearDefaultMagpieService(ctx, id); err != nil {
				return err
			}
		}
		row, err := q.InsertMagpieService(ctx, sqlcgen.InsertMagpieServiceParams{
			ID:           id,
			Slug:         slug,
			Name:         name,
			BaseUrl:      baseURL,
			WebKeySealed: sealed,
			Enabled:      enabled,
			IsDefault:    isDefault,
			CreatedBy:    &snap.AccountID,
		})
		if err != nil {
			return err
		}
		created = magpieServiceDTO{
			ID:               row.ID,
			Slug:             row.Slug,
			Name:             row.Name,
			BaseURL:          row.BaseUrl,
			Enabled:          row.Enabled,
			IsDefault:        row.IsDefault,
			WebKeyConfigured: true,
			WebKeyMask:       magpieSecretMask,
			UserKeyCount:     0,
		}
		if row.CreatedAt.Valid {
			created.CreatedAt = row.CreatedAt.Time
		}
		if row.UpdatedAt.Valid {
			created.UpdatedAt = row.UpdatedAt.Time
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "magpie.service.create",
			TargetKind: "magpie_service",
			TargetID:   &id,
			Summary:    audit.Summary("magpie.service.create", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"slug":             slug,
				"name":             name,
				"baseUrl":          baseURL,
				"enabled":          enabled,
				"isDefault":        isDefault,
				"webKeyConfigured": true,
			},
		})
	})
	if txErr != nil {
		if isUniqueViolation(txErr) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
				"已存在相同标识或地址的 Magpie 服务").WithAction("请修改 slug 或 baseUrl")
		}
		return nil, internalError(a.logger, "create magpie service", txErr)
	}
	return &magpieServiceOutput{CacheControl: "no-store", Body: struct {
		Service magpieServiceDTO `json:"service" doc:"Magpie 服务"`
	}{Service: created}}, nil
}

func (a *api) updateMagpieService(ctx context.Context, in *magpieServiceUpdateInput) (*magpieServiceOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 服务不存在")
	}
	flags := in.Body
	if flags.Name == nil && flags.BaseURL == nil && flags.WebKey == "" && !flags.ClearWebKey &&
		flags.Enabled == nil && flags.IsDefault == nil {
		return nil, chatValidationError("至少提供一个要修改的字段", "body")
	}
	if flags.WebKey != "" && flags.ClearWebKey {
		return nil, chatValidationError("webKey 与 clearWebKey 不能同时提供", "body.webKey")
	}
	chatBoundServiceID, bindErr := a.chatBoundServiceID(ctx)
	if bindErr != nil {
		return nil, bindErr
	}
	meta := requestMetaFrom(ctx)
	var updated magpieServiceDTO
	var existingKeyCount int
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, err := q.GetMagpieServiceForUpdate(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 服务不存在")
		}
		if err != nil {
			return err
		}
		count, countErr := q.CountMagpieUserKeysByService(ctx, in.ID)
		if countErr != nil {
			return countErr
		}
		existingKeyCount = int(count)
		name := row.Name
		if flags.Name != nil {
			name = strings.TrimSpace(*flags.Name)
			if name == "" || utf8.RuneCountInString(name) > 64 {
				return chatValidationError("服务名称不能为空且不超过 64 字", "body.name")
			}
		}
		baseURL := row.BaseUrl
		if flags.BaseURL != nil {
			normalized, problem := chatNormalizeBaseURL(*flags.BaseURL)
			if problem != "" {
				return chatValidationError(problem, "body.baseUrl")
			}
			baseURL = normalized
		}
		if baseURL != row.BaseUrl {
			bound, countErr := q.CountMagpieUserKeysByService(ctx, in.ID)
			if countErr != nil {
				return countErr
			}
			if bound > 0 {
				return apierr.New(http.StatusConflict, apierr.CodeConflict,
					"已有用户 Key 绑定该服务，不能修改 Base URL").
					WithHint("已创建的 Magpie Key 只存在于原实例").
					WithAction("请新建服务并重新绑定用户")
			}
		}
		sealed := row.WebKeySealed
		webKeyChanged := false
		if flags.ClearWebKey {
			// web_key_sealed is NOT NULL; an empty bytea is the cleared state.
			sealed = []byte{}
			webKeyChanged = true
		} else if flags.WebKey != "" {
			key, problem := a.magpieValidateWebKey(flags.WebKey)
			if problem != "" {
				return chatValidationError(problem, "body.webKey")
			}
			nextSealed, sealErr := a.magpieSeal(key, magpieServiceWebKeyAAD(row.ID))
			if sealErr != nil {
				return sealErr
			}
			sealed = nextSealed
			webKeyChanged = true
		}
		enabled := row.Enabled
		if flags.Enabled != nil {
			enabled = *flags.Enabled
		}
		if enabled && len(sealed) == 0 {
			return chatValidationError("启用前需要配置 Magpie Web Key", "body.webKey")
		}
		// Chat binds its default gateway to a Magpie service; disabling a bound
		// service would leave the chat config pointing at a non-usable instance.
		if row.Enabled && !enabled && chatBoundServiceID == row.ID {
			return apierr.New(http.StatusConflict, apierr.CodeConflict,
				"Chat 应用配置绑定了该 Magpie 服务，不能停用").
				WithHint("停用后聊天页会拿不到可用网关地址").
				WithAction("请先在 /apps/chat 改绑其它已启用的服务")
		}
		isDefault := row.IsDefault
		if flags.IsDefault != nil {
			isDefault = *flags.IsDefault
		}
		if isDefault {
			if err := q.ClearDefaultMagpieService(ctx, row.ID); err != nil {
				return err
			}
		}
		if _, err := q.UpdateMagpieService(ctx, sqlcgen.UpdateMagpieServiceParams{
			Name:         name,
			BaseUrl:      baseURL,
			WebKeySealed: sealed,
			Enabled:      enabled,
			IsDefault:    isDefault,
			ID:           row.ID,
		}); err != nil {
			return err
		}
		updated = magpieServiceDTO{
			ID:               row.ID,
			Slug:             row.Slug,
			Name:             name,
			BaseURL:          baseURL,
			Enabled:          enabled,
			IsDefault:        isDefault,
			WebKeyConfigured: len(sealed) > 0,
			UserKeyCount:     existingKeyCount,
		}
		if len(sealed) > 0 {
			updated.WebKeyMask = magpieSecretMask
		}
		if row.CreatedAt.Valid {
			updated.CreatedAt = row.CreatedAt.Time
		}
		now := time.Now().UTC()
		updated.UpdatedAt = now
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "magpie.service.update",
			TargetKind: "magpie_service",
			TargetID:   &row.ID,
			Summary:    audit.Summary("magpie.service.update", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"slug":             row.Slug,
				"name":             name,
				"baseUrl":          baseURL,
				"enabled":          enabled,
				"isDefault":        isDefault,
				"webKeyChanged":    webKeyChanged,
				"webKeyConfigured": len(sealed) > 0,
			},
		})
	})
	if txErr != nil {
		var apiErr *apierr.Error
		if errors.As(txErr, &apiErr) {
			return nil, apiErr
		}
		if isUniqueViolation(txErr) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
				"已存在相同标识或地址的 Magpie 服务")
		}
		return nil, internalError(a.logger, "update magpie service", txErr)
	}
	return &magpieServiceOutput{CacheControl: "no-store", Body: struct {
		Service magpieServiceDTO `json:"service" doc:"Magpie 服务"`
	}{Service: updated}}, nil
}

func int32ToInt(v int32) int { return int(v) }

func (a *api) deleteMagpieService(ctx context.Context, in *magpieServiceIDInput) (*magpieServiceDeleteOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 服务不存在")
	}
	chatBoundServiceID, bindErr := a.chatBoundServiceID(ctx)
	if bindErr != nil {
		return nil, bindErr
	}
	meta := requestMetaFrom(ctx)
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, err := q.GetMagpieServiceForUpdate(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 服务不存在")
		}
		if err != nil {
			return err
		}
		if chatBoundServiceID == row.ID {
			return apierr.New(http.StatusConflict, apierr.CodeConflict,
				"Chat 应用配置绑定了该 Magpie 服务，不能删除").
				WithHint("删除后会留下悬空的 chat 网关绑定").
				WithAction("请先在 /apps/chat 改绑其它已启用的服务")
		}
		bound, countErr := q.CountMagpieUserKeysByService(ctx, in.ID)
		if countErr != nil {
			return countErr
		}
		if bound > 0 {
			return apierr.New(http.StatusConflict, apierr.CodeConflict,
				"仍有用户 Key 绑定该服务，不能删除").
				WithHint("请先迁移或停用已绑定的用户 Key")
		}
		if _, err := q.DeleteMagpieService(ctx, row.ID); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "magpie.service.delete",
			TargetKind: "magpie_service",
			TargetID:   &row.ID,
			Summary:    audit.Summary("magpie.service.delete", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"slug":    row.Slug,
				"name":    row.Name,
				"baseUrl": row.BaseUrl,
			},
		})
	})
	if txErr != nil {
		var apiErr *apierr.Error
		if errors.As(txErr, &apiErr) {
			return nil, apiErr
		}
		return nil, internalError(a.logger, "delete magpie service", txErr)
	}
	return &magpieServiceDeleteOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否已删除"`
	}{OK: true}}, nil
}

func (a *api) testMagpieService(ctx context.Context, in *magpieServiceIDInput) (*magpieServiceTestOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 服务不存在")
	}
	row, err := a.queries.GetMagpieServiceByID(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 服务不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load magpie service for test", err)
	}
	webKey, openErr := a.magpieOpen(row.WebKeySealed, magpieServiceWebKeyAAD(row.ID))
	if openErr != nil || strings.TrimSpace(webKey) == "" {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Magpie 服务尚未配置可用 Web Key")
	}
	client := a.magpieClientFor(row.BaseUrl, webKey)
	testCtx, cancel := context.WithTimeout(ctx, magpieTestTimeout)
	defer cancel()
	started := time.Now()
	keys, err := client.CallerKeys(testCtx)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		return nil, magpieAdminError(err)
	}
	out := &magpieServiceTestOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.BaseURL = row.BaseUrl
	out.Body.KeyCount = len(keys)
	out.Body.LatencyMs = latency
	return out, nil
}

// ---------------------------------------------------------------------------
// group handlers
// ---------------------------------------------------------------------------

func magpieGroupDTOFromRow(row sqlcgen.ListMagpieGroupsRow) magpieGroupDTO {
	return magpieGroupDTO{
		Key:                 row.Key,
		Name:                row.Name,
		DefaultBalanceCents: int(row.DefaultBalanceCents),
		Concurrency:         int(row.Concurrency),
		SortOrder:           int(row.SortOrder),
		MemberCount:         int(row.MemberCount),
	}
}

func (a *api) listMagpieGroups(ctx context.Context, _ *struct{}) (*magpieGroupListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListMagpieGroups(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list magpie groups", err)
	}
	out := &magpieGroupListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]magpieGroupDTO, 0, len(rows))
	for _, row := range rows {
		dto := magpieGroupDTOFromRow(row)
		if row.UpdatedAt.Valid {
			dto.UpdatedAt = row.UpdatedAt.Time
		}
		out.Body.Items = append(out.Body.Items, dto)
	}
	return out, nil
}

func (a *api) updateMagpieGroup(ctx context.Context, in *magpieGroupUpdateInput) (*magpieGroupUpdateOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 分组不存在")
	}
	flags := in.Body
	if flags.Name == nil && flags.DefaultBalanceCents == nil && flags.Concurrency == nil {
		return nil, chatValidationError("至少提供一个要修改的字段", "body")
	}
	if flags.Name != nil {
		name := strings.TrimSpace(*flags.Name)
		if name == "" || utf8.RuneCountInString(name) > 32 {
			return nil, chatValidationError("分组名称不能为空且不超过 32 字", "body.name")
		}
	}
	if flags.DefaultBalanceCents != nil && (*flags.DefaultBalanceCents < 0 || *flags.DefaultBalanceCents > magpieMaxBalanceCents) {
		return nil, chatValidationError("初始余额必须在 0 到 100000000 分之间", "body.defaultBalanceCents")
	}
	if flags.Concurrency != nil && (*flags.Concurrency < 1 || *flags.Concurrency > magpieMaxConcurrency) {
		return nil, chatValidationError("并发必须在 1 到 1000 之间", "body.concurrency")
	}
	meta := requestMetaFrom(ctx)
	var nextGroup magpieGroupDTO
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, err := q.GetMagpieGroupForUpdate(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 分组不存在")
		}
		if err != nil {
			return err
		}
		name := row.Name
		if flags.Name != nil {
			name = strings.TrimSpace(*flags.Name)
		}
		balance := row.DefaultBalanceCents
		if flags.DefaultBalanceCents != nil {
			balance = int32(*flags.DefaultBalanceCents)
		}
		concurrency := row.Concurrency
		if flags.Concurrency != nil {
			concurrency = int32(*flags.Concurrency)
		}
		updatedRow, err := q.UpdateMagpieGroup(ctx, sqlcgen.UpdateMagpieGroupParams{
			Name:                name,
			DefaultBalanceCents: balance,
			Concurrency:         concurrency,
			Key:                 key,
		})
		if err != nil {
			return err
		}
		members, err := q.ListMagpieBindingsForGroup(ctx, key)
		if err != nil {
			return err
		}
		nextGroup = magpieGroupDTO{
			Key:                 updatedRow.Key,
			Name:                updatedRow.Name,
			DefaultBalanceCents: int(updatedRow.DefaultBalanceCents),
			Concurrency:         int(updatedRow.Concurrency),
			SortOrder:           int(updatedRow.SortOrder),
			MemberCount:         len(members),
		}
		if updatedRow.UpdatedAt.Valid {
			nextGroup.UpdatedAt = updatedRow.UpdatedAt.Time
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "magpie.group.update",
			TargetKind: "magpie_group",
			TargetID:   &key,
			Summary:    audit.Summary("magpie.group.update", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"key":                 key,
				"name":                name,
				"defaultBalanceCents": balance,
				"concurrency":         concurrency,
				"concurrencyApplied":  flags.Concurrency != nil,
				"memberCount":         len(members),
			},
		})
	})
	if txErr != nil {
		var apiErr *apierr.Error
		if errors.As(txErr, &apiErr) {
			return nil, apiErr
		}
		return nil, internalError(a.logger, "update magpie group", txErr)
	}
	out := &magpieGroupUpdateOutput{CacheControl: "no-store"}
	out.Body.Group = nextGroup
	if flags.Concurrency != nil {
		degrees := int(*flags.Concurrency)
		apply := &magpieGroupApplyDTO{Total: 0, Succeeded: 0, Failed: []magpieGroupApplyFailureDTO{}}
		members, listErr := a.queries.ListMagpieBindingsForGroup(ctx, key)
		if listErr != nil {
			return nil, internalError(a.logger, "list magpie group members for apply", listErr)
		}
		memberIDs := make([]string, 0, len(members))
		for _, member := range members {
			memberIDs = append(memberIDs, member.AccountID)
		}
		apply.Total = len(members)
		if len(members) > 0 {
			sortedIDs := append([]string{}, memberIDs...)
			sort.Strings(sortedIDs)
			// Hold the per-account magpie-binding locks (same key as ensure/rebind
			// and binding/grant writes) for the whole gateway cycle, then re-read
			// the bindings under the lock so a concurrent service rebind cannot
			// leave the old key updated and the new key stale.
			tx, err := a.pool.Begin(ctx)
			if err != nil {
				return nil, internalError(a.logger, "apply group concurrency begin tx", err)
			}
			qtx := a.queries.WithTx(tx)
			for _, accountID := range sortedIDs {
				if lockErr := qtx.AcquireMagpieBindingLock(ctx, "magpie-binding:"+strings.ToLower(accountID)); lockErr != nil {
					_ = tx.Rollback(ctx)
					return nil, internalError(a.logger, "apply group concurrency acquire lock", lockErr)
				}
			}
			locked, reloadErr := qtx.ListMagpieBindingsByAccounts(ctx, memberIDs)
			if reloadErr != nil {
				_ = tx.Rollback(ctx)
				return nil, internalError(a.logger, "apply group concurrency reload bindings", reloadErr)
			}
			byAccount := map[string]sqlcgen.ListMagpieBindingsByAccountsRow{}
			for _, row := range locked {
				byAccount[row.AccountID] = row
			}
			// A concurrent group PUT may have overwritten the persisted
			// concurrency after our update committed. Only push the value that
			// is still the database truth under the per-account locks (the
			// request that owns the latest value will push it).
			currentGroup, currentErr := qtx.GetMagpieGroup(ctx, key)
			if currentErr != nil {
				_ = tx.Rollback(ctx)
				return nil, internalError(a.logger, "reload magpie group for apply", currentErr)
			}
			staleConcurrency := int(currentGroup.Concurrency) != degrees
			clients := map[string]*magpie.Client{}
			clientFor := func(serviceID string) (*magpie.Client, error) {
				if client, ok := clients[serviceID]; ok {
					return client, nil
				}
				svc, loadErr := qtx.GetMagpieServiceByID(ctx, serviceID)
				if loadErr != nil {
					return nil, loadErr
				}
				webKey, openErr := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
				if openErr != nil {
					return nil, openErr
				}
				client := a.magpieClientFor(svc.BaseUrl, webKey)
				clients[serviceID] = client
				return client, nil
			}
			for _, original := range members {
				if staleConcurrency {
					apply.Failed = append(apply.Failed, magpieGroupApplyFailureDTO{
						AccountID: original.AccountID,
						Username:  original.Username,
						Error:     "分组并发已被其他请求修改，本次未下发",
					})
					continue
				}
				member, ok := byAccount[original.AccountID]
				if !ok {
					// The binding was removed while we waited for the lock.
					apply.Failed = append(apply.Failed, magpieGroupApplyFailureDTO{
						AccountID: original.AccountID,
						Username:  original.Username,
						Error:     "该账号的 Magpie Key 绑定已变更",
					})
					continue
				}
				if member.GroupKey != key {
					// The account was moved to another group while we waited.
					apply.Failed = append(apply.Failed, magpieGroupApplyFailureDTO{
						AccountID: member.AccountID,
						Username:  member.Username,
						Error:     "该账号已不在目标分组",
					})
					continue
				}
				client, clientErr := clientFor(member.ServiceID)
				if clientErr != nil {
					apply.Failed = append(apply.Failed, magpieGroupApplyFailureDTO{
						AccountID: member.AccountID,
						Username:  member.Username,
						Error:     "读取 Magpie 服务配置失败",
					})
					continue
				}
				// Accepted asymmetry: the group-concurrency apply path only changes
				// concurrency-key, which does not alter cap/used, so it does not refresh
				// the usage cache (limit-key/off-key write paths do).
				if _, callErr := client.SetConcurrency(ctx, member.MagpieKeyID, degrees); callErr != nil {
					apply.Failed = append(apply.Failed, magpieGroupApplyFailureDTO{
						AccountID: member.AccountID,
						Username:  member.Username,
						Error:     magpieAdminErrorMessage(callErr),
					})
					continue
				}
				apply.Succeeded++
			}
			if err := tx.Commit(ctx); err != nil {
				_ = tx.Rollback(ctx)
				return nil, internalError(a.logger, "apply group concurrency commit", err)
			}
			apply.Total = apply.Succeeded + len(apply.Failed)
		}
		out.Body.Apply = apply
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// bindings / accounts / grant
// ---------------------------------------------------------------------------

// magpieBindingCacheFields fills the cached usage/quota fields shared by every
// binding DTO mapping.
func magpieBindingCacheFields(dto *magpieBindingDTO, quotasEnabled bool, usedCents int32, syncedAt pgtype.Timestamptz) {
	dto.QuotasEnabled = quotasEnabled
	dto.UsedCents = int(usedCents)
	if syncedAt.Valid {
		t := syncedAt.Time
		dto.UsageSyncedAt = &t
	}
}

func magpieBindingDTOFromRow(row sqlcgen.ListMagpieBindingsRow) magpieBindingDTO {
	dto := magpieBindingDTO{
		AccountID:       row.AccountID,
		Username:        row.Username,
		DisplayName:     row.DisplayName,
		ServiceID:       row.ServiceID,
		ServiceSlug:     row.ServiceSlug,
		ServiceName:     row.ServiceName,
		BaseURL:         row.BaseUrl,
		MagpieKeyID:     row.MagpieKeyID,
		MagpieKeyName:   row.MagpieKeyName,
		MagpieKeyMasked: row.MagpieKeyMasked,
		GroupKey:        row.GroupKey,
		GroupName:       row.GroupName,
		Concurrency:     int(row.Concurrency),
		BalanceCents:    int(row.BalanceCents),
	}
	magpieBindingCacheFields(&dto, row.QuotasEnabled, row.UsedCents, row.UsageSyncedAt)
	if row.CreatedAt.Valid {
		dto.CreatedAt = row.CreatedAt.Time
	}
	if row.UpdatedAt.Valid {
		dto.UpdatedAt = row.UpdatedAt.Time
	}
	return dto
}

func magpieBindingDTOFromAccountRow(row sqlcgen.ListMagpieBindingsByAccountsRow) magpieBindingDTO {
	dto := magpieBindingDTO{
		AccountID:       row.AccountID,
		Username:        row.Username,
		DisplayName:     row.DisplayName,
		ServiceID:       row.ServiceID,
		ServiceName:     row.ServiceName,
		BaseURL:         row.BaseUrl,
		MagpieKeyID:     row.MagpieKeyID,
		MagpieKeyName:   row.MagpieKeyName,
		MagpieKeyMasked: row.MagpieKeyMasked,
		GroupKey:        row.GroupKey,
		BalanceCents:    int(row.BalanceCents),
	}
	magpieBindingCacheFields(&dto, row.QuotasEnabled, row.UsedCents, row.UsageSyncedAt)
	if row.CreatedAt.Valid {
		dto.CreatedAt = row.CreatedAt.Time
	}
	if row.UpdatedAt.Valid {
		dto.UpdatedAt = row.UpdatedAt.Time
	}
	return dto
}

func (a *api) listMagpieBindings(ctx context.Context, in *magpieBindingsListInput) (*magpieBindingsListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListMagpieBindings(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list magpie bindings", err)
	}
	query := strings.ToLower(strings.TrimSpace(in.Query))
	groupKey := strings.TrimSpace(in.GroupKey)
	out := &magpieBindingsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]magpieBindingDTO, 0, len(rows))
	for _, row := range rows {
		if groupKey != "" && row.GroupKey != groupKey {
			continue
		}
		if query != "" {
			haystack := strings.ToLower(row.Username + " " + row.DisplayName + " " + row.MagpieKeyName + " " + row.MagpieKeyMasked)
			if !strings.Contains(haystack, query) {
				continue
			}
		}
		out.Body.Items = append(out.Body.Items, magpieBindingDTOFromRow(row))
	}
	return out, nil
}

func (a *api) listMagpieAccounts(ctx context.Context, _ *struct{}) (*magpieAccountsListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	accounts, err := a.queries.ListAccountsBrief(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list accounts for magpie", err)
	}
	bindings, err := a.queries.ListMagpieBindings(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list magpie bindings for accounts", err)
	}
	byAccount := make(map[string]sqlcgen.ListMagpieBindingsRow, len(bindings))
	for _, row := range bindings {
		byAccount[row.AccountID] = row
	}
	out := &magpieAccountsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]magpieAccountOptionDTO, 0, len(accounts))
	for _, row := range accounts {
		item := magpieAccountOptionDTO{
			ID:          row.ID,
			Username:    row.Username,
			DisplayName: row.DisplayName,
			Role:        row.Role,
			Status:      row.Status,
		}
		if binding, ok := byAccount[row.ID]; ok {
			item.Bound = true
			item.GroupKey = binding.GroupKey
			item.BalanceCents = int(binding.BalanceCents)
			item.QuotasEnabled = binding.QuotasEnabled
			item.UsedCents = int(binding.UsedCents)
			if binding.UsageSyncedAt.Valid {
				t := binding.UsageSyncedAt.Time
				item.UsageSyncedAt = &t
			}
		}
		out.Body.Items = append(out.Body.Items, item)
	}
	return out, nil
}

func (a *api) updateMagpieBinding(ctx context.Context, in *magpieBindingUpdateInput) (*magpieBindingOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.AccountID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该账号尚未绑定 Magpie Key")
	}
	accountID := strings.ToLower(in.AccountID)
	flags := in.Body
	if flags.GroupKey == nil && flags.BalanceCents == nil {
		return nil, chatValidationError("至少提供一个要修改的字段", "body")
	}
	if flags.GroupKey != nil && strings.TrimSpace(*flags.GroupKey) == "" {
		return nil, chatValidationError("groupKey 不能为空", "body.groupKey")
	}
	if flags.BalanceCents != nil && (*flags.BalanceCents < 0 || *flags.BalanceCents > magpieMaxBalanceCents) {
		return nil, chatValidationError("余额必须在 0 到 100000000 分之间", "body.balanceCents")
	}

	// Hold the per-account magpie-binding advisory lock (the same key used by
	// /api/chat/key/ensure and rebind) for the whole read→gateway→DB cycle so a
	// concurrent admin rebind cannot split gateway state from the stored row.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "update magpie binding begin tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	if err := qtx.AcquireMagpieBindingLock(ctx, "magpie-binding:"+accountID); err != nil {
		return nil, internalError(a.logger, "update magpie binding acquire lock", err)
	}

	detail, err := qtx.GetMagpieUserKeyDetailByAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该账号尚未绑定 Magpie Key")
	}
	if err != nil {
		return nil, internalError(a.logger, "load magpie binding detail", err)
	}
	newGroupKey := detail.GroupKey
	var newGroup sqlcgen.GetMagpieGroupRow
	groupChanged := false
	if flags.GroupKey != nil {
		requested := strings.TrimSpace(*flags.GroupKey)
		groupRow, groupErr := qtx.GetMagpieGroup(ctx, requested)
		if errors.Is(groupErr, pgx.ErrNoRows) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 分组不存在")
		}
		if groupErr != nil {
			return nil, internalError(a.logger, "load magpie group", groupErr)
		}
		newGroup = groupRow
		groupChanged = requested != detail.GroupKey
		newGroupKey = requested
	} else {
		groupRow, groupErr := qtx.GetMagpieGroup(ctx, detail.GroupKey)
		if groupErr != nil {
			return nil, internalError(a.logger, "load current magpie group", groupErr)
		}
		newGroup = groupRow
	}
	svc, svcErr := qtx.GetMagpieServiceByID(ctx, detail.ServiceID)
	if svcErr != nil {
		return nil, internalError(a.logger, "load magpie service for binding", svcErr)
	}
	webKey, openErr := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
	if openErr != nil {
		return nil, apierr.New(http.StatusBadGateway, apierr.CodeAppUnavailable,
			"无法解密 Magpie 服务 Web Key").WithAction("请在 Magpie 管理页更新 Web Key")
	}
	client := a.magpieClientFor(svc.BaseUrl, webKey)
	oldConcurrency := int(detail.Concurrency)
	oldCents := int(detail.BalanceCents)
	if oldCents < 0 {
		oldCents = 0
	}
	oldUsed := int(detail.UsedCents)
	if oldUsed < 0 {
		oldUsed = 0
	}
	// Prefer the gateway's real pre-change state (costLeft-derived balance,
	// used and off flag) so rollback/derivation use fresh gateway truth and an
	// operator-disabled key is never silently flipped; fall back to the cached
	// row when the list is unavailable. Bound the probe so a slow gateway
	// cannot pin the binding lock for the client's full timeout.
	probeCtx, cancelProbe := context.WithTimeout(ctx, 3*time.Second)
	remote := magpieProbeRemoteKey(probeCtx, client, detail.MagpieKeyID)
	cancelProbe()
	if remote.balanceOK {
		oldCents = remote.balance
	}
	if remote.usedOK {
		oldUsed = remote.used
	}
	oldOff := oldCents <= 0
	if remote.offOK {
		oldOff = remote.off
	}
	// New balance: explicit flag wins; a group change resets to the new
	// group's initial balance; otherwise keep the fresh costLeft-derived
	// balance so a concurrency-only patch cannot clobber recent spend.
	newBalance := oldCents
	if flags.BalanceCents != nil {
		newBalance = *flags.BalanceCents
	} else if groupChanged {
		newBalance = int(newGroup.DefaultBalanceCents)
	}
	newOff := newBalance <= 0
	// The Magpie total-cost limit is Hive-internal, derived from balance + used.
	newLimitCents := magpieLimitCents(newBalance, oldUsed)
	oldLimitCents := magpieLimitCents(oldCents, oldUsed)
	// Roll back the gateway to its pre-change state with a short bounded
	// context so a failing Magpie call cannot hold the binding lock for the
	// client's full timeout chain. Callers release the transaction and its
	// advisory lock before invoking this.
	rollbackGateway := func() {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, restoreErr := client.SetConcurrency(undo, detail.MagpieKeyID, oldConcurrency); restoreErr != nil {
			a.logger.Warn("magpie binding rollback concurrency failed", "error", restoreErr)
		}
		if _, restoreErr := client.SetTotalCostLimit(undo, detail.MagpieKeyID, magpieCostDollarsFromCents(int32(oldLimitCents))); restoreErr != nil {
			a.logger.Warn("magpie binding rollback cost limit failed", "error", restoreErr)
		}
		if _, restoreErr := client.SetKeyOff(undo, detail.MagpieKeyID, oldOff); restoreErr != nil {
			a.logger.Warn("magpie binding rollback key state failed", "error", restoreErr)
		}
	}
	rollbackAndRelease := func() {
		_ = tx.Rollback(ctx)
		rollbackGateway()
	}
	if _, callErr := client.SetConcurrency(ctx, detail.MagpieKeyID, int(newGroup.Concurrency)); callErr != nil {
		return nil, magpieAdminError(callErr)
	}
	updatedKey, hasUpdatedKey, callErr := a.applyMagpieLimitChange(ctx, client, detail.MagpieKeyID, newLimitCents, newBalance)
	if callErr != nil {
		rollbackAndRelease()
		return nil, magpieAdminError(callErr)
	}
	if _, err := qtx.UpdateMagpieUserGroupAndBalance(ctx, sqlcgen.UpdateMagpieUserGroupAndBalanceParams{
		GroupKey:     newGroupKey,
		BalanceCents: int32(newBalance),
		AccountID:    accountID,
	}); err != nil {
		rollbackAndRelease()
		return nil, internalError(a.logger, "update magpie binding", err)
	}
	usedCents, fresh, cacheOK := magpieUsedCacheFromKey(updatedKey, hasUpdatedKey, oldUsed)
	if cacheOK {
		// Snapshot AFTER the balance update stamped updated_at so the guard
		// never skips this write path's own refresh.
		snapshotAt, clockErr := qtx.GetMagpieClockTime(ctx)
		if clockErr != nil {
			rollbackAndRelease()
			return nil, internalError(a.logger, "update magpie binding read db clock", clockErr)
		}
		if err := a.persistMagpieUsageCache(ctx, qtx, accountID, detail.MagpieKeyID, usedCents, nil, fresh, snapshotAt.Time); err != nil {
			rollbackAndRelease()
			return nil, internalError(a.logger, "update magpie binding usage cache", err)
		}
	}
	meta := requestMetaFrom(ctx)
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "magpie.binding.update",
		TargetKind: "account",
		TargetID:   &accountID,
		Summary:    audit.Summary("magpie.binding.update", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"accountId":    accountID,
			"username":     detail.Username,
			"groupKey":     newGroupKey,
			"balanceCents": newBalance,
			"concurrency":  newGroup.Concurrency,
			"groupChanged": groupChanged,
			"keyOff":       newOff,
		},
	}); err != nil {
		// Keep Magpie and Hive consistent when the audit fails: undo all
		// gateway settings back to the persisted binding values.
		rollbackAndRelease()
		return nil, internalError(a.logger, "update magpie binding", err)
	}
	if err := tx.Commit(ctx); err != nil {
		rollbackAndRelease()
		return nil, internalError(a.logger, "update magpie binding commit", err)
	}
	rows, rowsErr := a.queries.ListMagpieBindingsByAccounts(ctx, []string{accountID})
	if rowsErr != nil {
		return nil, internalError(a.logger, "reload magpie binding", rowsErr)
	}
	if len(rows) == 0 {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该账号尚未绑定 Magpie Key")
	}
	binding := magpieBindingDTORow(rows[0], newGroup)
	return &magpieBindingOutput{CacheControl: "no-store", Body: struct {
		Binding magpieBindingDTO `json:"binding" doc:"用户 Key 绑定"`
	}{Binding: binding}}, nil
}

func magpieBindingDTORow(row sqlcgen.ListMagpieBindingsByAccountsRow, group sqlcgen.GetMagpieGroupRow) magpieBindingDTO {
	dto := magpieBindingDTOFromAccountRow(row)
	dto.GroupKey = group.Key
	dto.GroupName = group.Name
	dto.Concurrency = int(group.Concurrency)
	dto.BalanceCents = int(row.BalanceCents)
	return dto
}

func (a *api) grantMagpieBalances(ctx context.Context, in *magpieGrantInput) (*magpieGrantOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	groupKey := strings.TrimSpace(in.Body.GroupKey)
	accountIDs := make([]string, 0, len(in.Body.AccountIDs))
	seen := map[string]bool{}
	for _, raw := range in.Body.AccountIDs {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		accountIDs = append(accountIDs, id)
	}
	if (groupKey == "") == (len(accountIDs) == 0) {
		return nil, chatValidationError("groupKey 与 accountIds 必须且只能提供一项", "body")
	}
	mode := strings.ToLower(strings.TrimSpace(in.Body.Mode))
	if mode == "" {
		mode = magpieBalanceGrantAdd
	}
	if mode != magpieBalanceGrantAdd && mode != magpieBalanceGrantSet {
		return nil, chatValidationError("mode 只能是 add 或 set", "body.mode")
	}
	if in.Body.AmountCents < 0 || in.Body.AmountCents > magpieMaxBalanceCents {
		return nil, chatValidationError("amountCents 必须在 0 到 100000000 之间", "body.amountCents")
	}
	if mode == magpieBalanceGrantAdd && in.Body.AmountCents == 0 {
		return nil, chatValidationError("累加模式下 amountCents 必须大于 0", "body.amountCents")
	}

	out := &magpieGrantOutput{CacheControl: "no-store"}
	out.Body.Mode = mode
	out.Body.AmountCents = in.Body.AmountCents
	out.Body.Failed = []magpieGrantFailureDTO{}

	type target struct {
		accountID        string
		username         string
		serviceID        string
		magpieKeyID      string
		currentCents     int
		currentUsedCents int
	}
	// Resolve the target set first (outside the lock) so validation failures
	// stay cheap; the authoritative binding snapshot is taken again under the
	// per-account advisory lock below.
	preTargets := make([]target, 0)
	if groupKey != "" {
		if _, groupErr := a.queries.GetMagpieGroup(ctx, groupKey); errors.Is(groupErr, pgx.ErrNoRows) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "Magpie 分组不存在")
		} else if groupErr != nil {
			return nil, internalError(a.logger, "load magpie group for grant", groupErr)
		}
		members, listErr := a.queries.ListMagpieBindingsForGroup(ctx, groupKey)
		if listErr != nil {
			return nil, internalError(a.logger, "list magpie group members for grant", listErr)
		}
		for _, member := range members {
			preTargets = append(preTargets, target{
				accountID:        member.AccountID,
				username:         member.Username,
				serviceID:        member.ServiceID,
				magpieKeyID:      member.MagpieKeyID,
				currentCents:     int(member.BalanceCents),
				currentUsedCents: int(member.UsedCents),
			})
		}
	} else {
		existing, listErr := a.queries.GetAccountsByIDs(ctx, accountIDs)
		if listErr != nil {
			return nil, internalError(a.logger, "resolve grant accounts", listErr)
		}
		accountName := map[string]string{}
		for _, row := range existing {
			accountName[row.ID] = row.Username
		}
		bindings, bindErr := a.queries.ListMagpieBindingsByAccounts(ctx, accountIDs)
		if bindErr != nil {
			return nil, internalError(a.logger, "resolve grant bindings", bindErr)
		}
		bindingByAccount := map[string]sqlcgen.ListMagpieBindingsByAccountsRow{}
		for _, row := range bindings {
			bindingByAccount[row.AccountID] = row
		}
		for _, id := range accountIDs {
			username, exists := accountName[id]
			if !exists {
				out.Body.Failed = append(out.Body.Failed, magpieGrantFailureDTO{
					AccountID: id,
					Error:     "账号不存在",
				})
				continue
			}
			binding, bound := bindingByAccount[id]
			if !bound {
				out.Body.Failed = append(out.Body.Failed, magpieGrantFailureDTO{
					AccountID: id,
					Username:  username,
					Error:     "该账号尚未绑定 Magpie Key",
				})
				continue
			}
			preTargets = append(preTargets, target{
				accountID:        binding.AccountID,
				username:         binding.Username,
				serviceID:        binding.ServiceID,
				magpieKeyID:      binding.MagpieKeyID,
				currentCents:     int(binding.BalanceCents),
				currentUsedCents: int(binding.UsedCents),
			})
		}
	}
	out.Body.Total = len(preTargets) + len(out.Body.Failed)
	if len(preTargets) == 0 {
		return out, nil
	}

	// Lock every target account (sorted to avoid deadlocks) for the whole
	// gateway→DB cycle, using the same advisory lock key as /api/chat/key/ensure
	// and rebind. This guarantees a concurrent service rebind cannot move a
	// binding while this grant still writes to the old gateway key.
	targetAccounts := make([]string, 0, len(preTargets))
	for _, item := range preTargets {
		targetAccounts = append(targetAccounts, item.accountID)
	}
	sortedAccounts := append([]string{}, targetAccounts...)
	sort.Strings(sortedAccounts)

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "grant magpie balances begin tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	for _, accountID := range sortedAccounts {
		if err := qtx.AcquireMagpieBindingLock(ctx, "magpie-binding:"+accountID); err != nil {
			return nil, internalError(a.logger, "grant magpie balances acquire lock", err)
		}
	}

	// Re-read authoritative bindings under the lock; a concurrent rebind may
	// have changed service/key while we waited.
	lockedBindings, listErr := qtx.ListMagpieBindingsByAccounts(ctx, targetAccounts)
	if listErr != nil {
		return nil, internalError(a.logger, "grant reload bindings under lock", listErr)
	}
	lockedByAccount := map[string]sqlcgen.ListMagpieBindingsByAccountsRow{}
	for _, row := range lockedBindings {
		lockedByAccount[row.AccountID] = row
	}
	targets := make([]target, 0, len(preTargets))
	for _, item := range preTargets {
		locked, ok := lockedByAccount[item.accountID]
		if !ok {
			out.Body.Failed = append(out.Body.Failed, magpieGrantFailureDTO{
				AccountID: item.accountID,
				Username:  item.username,
				Error:     "该账号尚未绑定 Magpie Key",
			})
			continue
		}
		if groupKey != "" && locked.GroupKey != groupKey {
			// Group membership changed while waiting for the lock: do not apply
			// a group-targeted grant to an account that has left the group.
			out.Body.Failed = append(out.Body.Failed, magpieGrantFailureDTO{
				AccountID: item.accountID,
				Username:  item.username,
				Error:     "该账号已不在目标分组",
			})
			continue
		}
		targets = append(targets, target{
			accountID:        locked.AccountID,
			username:         locked.Username,
			serviceID:        locked.ServiceID,
			magpieKeyID:      locked.MagpieKeyID,
			currentCents:     int(locked.BalanceCents),
			currentUsedCents: int(locked.UsedCents),
		})
	}

	clients := map[string]*magpie.Client{}
	clientErrByService := map[string]string{}
	clientFor := func(serviceID string) (*magpie.Client, string) {
		if client, ok := clients[serviceID]; ok {
			return client, ""
		}
		if msg, failed := clientErrByService[serviceID]; failed {
			return nil, msg
		}
		svc, err := qtx.GetMagpieServiceByID(ctx, serviceID)
		if err != nil {
			clientErrByService[serviceID] = "读取 Magpie 服务配置失败"
			return nil, clientErrByService[serviceID]
		}
		webKey, err := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
		if err != nil {
			clientErrByService[serviceID] = "无法解密 Magpie 服务 Web Key"
			return nil, clientErrByService[serviceID]
		}
		client := a.magpieClientFor(svc.BaseUrl, webKey)
		clients[serviceID] = client
		return client, ""
	}
	// Rollback runs after the transaction failed, so it must not use the
	// transaction-bound qtx (a failed tx rejects further queries). This client
	// cache reads services through the pool instead.
	rollbackClients := map[string]*magpie.Client{}
	rollbackClientFor := func(callCtx context.Context, serviceID string) (*magpie.Client, string) {
		if client, ok := rollbackClients[serviceID]; ok {
			return client, ""
		}
		svc, err := a.queries.GetMagpieServiceByID(callCtx, serviceID)
		if err != nil {
			return nil, "读取 Magpie 服务配置失败"
		}
		webKey, err := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
		if err != nil {
			return nil, "无法解密 Magpie 服务 Web Key"
		}
		client := a.magpieClientFor(svc.BaseUrl, webKey)
		rollbackClients[serviceID] = client
		return client, ""
	}

	succeeded := make([]magpieGrantApplied, 0, len(targets))
	for _, item := range targets {
		client, clientMsg := clientFor(item.serviceID)
		if client == nil {
			out.Body.Failed = append(out.Body.Failed, magpieGrantFailureDTO{
				AccountID: item.accountID,
				Username:  item.username,
				Error:     clientMsg,
			})
			continue
		}
		// Fresh gateway state: the pre-operation wallet balance is costLeft
		// derived from the live caller-key record when readable, else the
		// cached row (avoids stale-cache double counting of recent spend).
		curCents := item.currentCents
		if curCents < 0 {
			curCents = 0
		}
		usedCents := item.currentUsedCents
		if usedCents < 0 {
			usedCents = 0
		}
		prevOff := curCents <= 0
		probeCtx, cancelProbe := context.WithTimeout(ctx, 3*time.Second)
		remote := magpieProbeRemoteKey(probeCtx, client, item.magpieKeyID)
		cancelProbe()
		if remote.balanceOK {
			curCents = remote.balance
		}
		if remote.usedOK {
			usedCents = remote.used
		}
		if remote.offOK {
			prevOff = remote.off
		}
		next := in.Body.AmountCents
		if mode == magpieBalanceGrantAdd {
			next = curCents + in.Body.AmountCents
		}
		if next > magpieMaxBalanceCents {
			out.Body.Failed = append(out.Body.Failed, magpieGrantFailureDTO{
				AccountID: item.accountID,
				Username:  item.username,
				Error:     "余额超过单账号最大额度（$1,000,000.00）",
			})
			continue
		}
		limitCents := magpieLimitCents(next, usedCents)
		prevLimitCents := magpieLimitCents(curCents, usedCents)
		updatedKey, hasUpdatedKey, callErr := a.applyMagpieLimitChange(ctx, client, item.magpieKeyID, limitCents, next)
		if callErr != nil {
			// applyMagpieLimitChange may have applied the limit before off-key
			// failed; restore both best-effort to keep the gateway consistent.
			undo, cancelUndo := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			if _, restoreErr := client.SetTotalCostLimit(undo, item.magpieKeyID, magpieCostDollarsFromCents(int32(prevLimitCents))); restoreErr != nil {
				a.logger.Warn("magpie balance grant rollback cost limit failed", "error", restoreErr)
			}
			if _, restoreErr := client.SetKeyOff(undo, item.magpieKeyID, prevOff); restoreErr != nil {
				a.logger.Warn("magpie balance grant rollback key state failed", "error", restoreErr)
			}
			cancelUndo()
			out.Body.Failed = append(out.Body.Failed, magpieGrantFailureDTO{
				AccountID: item.accountID,
				Username:  item.username,
				Error:     magpieAdminErrorMessage(callErr),
			})
			continue
		}
		succeeded = append(succeeded, magpieGrantApplied{
			accountID:     item.accountID,
			serviceID:     item.serviceID,
			magpieKeyID:   item.magpieKeyID,
			previousCents: curCents,
			previousLimit: prevLimitCents,
			previousOff:   prevOff,
			cents:         next,
			updatedKey:    updatedKey,
			hasUpdatedKey: hasUpdatedKey,
			prevUsedCents: usedCents,
		})
	}

	if len(succeeded) == 0 {
		return out, nil
	}
	meta := requestMetaFrom(ctx)
	for _, item := range succeeded {
		if _, err := qtx.UpdateMagpieUserBalance(ctx, sqlcgen.UpdateMagpieUserBalanceParams{
			BalanceCents: int32(item.cents),
			AccountID:    item.accountID,
		}); err != nil {
			_ = tx.Rollback(ctx)
			a.rollbackMagpieGrant(ctx, succeeded, rollbackClientFor)
			return nil, internalError(a.logger, "persist magpie balance grant", err)
		}
		usedCents, fresh, cacheOK := magpieUsedCacheFromKey(item.updatedKey, item.hasUpdatedKey, item.prevUsedCents)
		if cacheOK {
			snapshotAt, clockErr := qtx.GetMagpieClockTime(ctx)
			if clockErr != nil {
				_ = tx.Rollback(ctx)
				a.rollbackMagpieGrant(ctx, succeeded, rollbackClientFor)
				return nil, internalError(a.logger, "persist magpie balance grant read db clock", clockErr)
			}
			if err := a.persistMagpieUsageCache(ctx, qtx, item.accountID, item.magpieKeyID, usedCents, nil, fresh, snapshotAt.Time); err != nil {
				_ = tx.Rollback(ctx)
				a.rollbackMagpieGrant(ctx, succeeded, rollbackClientFor)
				return nil, internalError(a.logger, "persist magpie balance grant usage cache", err)
			}
		}
	}
	targetMeta := map[string]any{
		"groupKey":    groupKey,
		"accountIds":  accountIDs,
		"mode":        mode,
		"amountCents": in.Body.AmountCents,
		"total":       out.Body.Total,
		"succeeded":   len(succeeded),
		"failed":      len(out.Body.Failed),
	}
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "magpie.balance.grant",
		TargetKind: "magpie_group",
		TargetID:   stringPtrIf(groupKey),
		Summary:    audit.Summary("magpie.balance.grant", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta:       targetMeta,
	}); err != nil {
		_ = tx.Rollback(ctx)
		a.rollbackMagpieGrant(ctx, succeeded, rollbackClientFor)
		return nil, internalError(a.logger, "persist magpie balance grant", err)
	}
	if err := tx.Commit(ctx); err != nil {
		_ = tx.Rollback(ctx)
		a.rollbackMagpieGrant(ctx, succeeded, rollbackClientFor)
		return nil, internalError(a.logger, "persist magpie balance grant", err)
	}
	out.Body.Succeeded = len(succeeded)
	out.Body.Total = out.Body.Succeeded + len(out.Body.Failed)
	return out, nil
}

// rollbackMagpieGrant restores each already-applied gateway cost cap and key
// off state after the DB transaction fails, so a later add-mode grant does not
// compute from a stale local value and zero-balance keys are not left enabled.
type magpieGrantApplied struct {
	accountID     string
	serviceID     string
	magpieKeyID   string
	previousCents int
	previousLimit int
	previousOff   bool
	cents         int
	updatedKey    magpie.AdminKey
	hasUpdatedKey bool
	prevUsedCents int
}

func (a *api) rollbackMagpieGrant(ctx context.Context, succeeded []magpieGrantApplied, clientFor func(context.Context, string) (*magpie.Client, string)) {
	// Callers release the transaction/locks before calling this; keep the
	// gateway restore bounded per key so a dead service cannot pin a request
	// and one slow key does not starve the remaining restores. The context is
	// detached from the request's cancellation so a cancelled request still
	// restores what it had applied.
	base := context.WithoutCancel(ctx)
	for _, item := range succeeded {
		itemCtx, cancel := context.WithTimeout(base, 5*time.Second)
		client, clientMsg := clientFor(itemCtx, item.serviceID)
		if client == nil {
			a.logger.Warn("magpie balance rollback client unavailable", "error", clientMsg)
			cancel()
			continue
		}
		if _, restoreErr := client.SetTotalCostLimit(itemCtx, item.magpieKeyID, magpieCostDollarsFromCents(int32(item.previousLimit))); restoreErr != nil {
			a.logger.Warn("magpie balance rollback failed", "error", restoreErr)
		}
		if _, restoreErr := client.SetKeyOff(itemCtx, item.magpieKeyID, item.previousOff); restoreErr != nil {
			a.logger.Warn("magpie balance rollback key state failed", "error", restoreErr)
		}
		cancel()
	}
}

func stringPtrIf(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	v := value
	return &v
}
