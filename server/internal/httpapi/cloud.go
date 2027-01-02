// Hive 云资源（UCloud V1）管理端面：跨地域只读盘点 ULightHost / UHost，
// 以及 start / stop / reboot 生命周期动作（管理员确认 + 审计）。
//
// 权限：requireAdminConsole（仅管理员浏览器会话）+ 模块能力 cloud:read（盘点）/
// cloud:operate（动作，蕴含 cloud:read）；机器凭据（PAT / CLI token / URL token）
// 一律 403（交互式云操作不入 CLI，见 cli_operations.go 的 hive-cli:ignore 说明）。
// 安全：UCloud 端点为固定 https://api.ucloud.cn；响应与审计不含上游 Message、
// 密钥或公网 IP；实例 ID 仅回给管理员页面，不写日志。
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/cloud"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("cloud", registerCloud) }

const (
	cloudScopeRead  = "cloud:read"
	cloudScopeWrite = "cloud:operate"

	// cloudDefaultCacheTTL is the in-memory inventory cache window (60s).
	cloudDefaultCacheTTL = 60 * time.Second
	// cloudScanTimeout bounds one full cross-region scan request.
	cloudScanTimeout = 45 * time.Second
	// cloudProvidersTimeout bounds region discovery on the providers endpoint.
	cloudProvidersTimeout = 8 * time.Second

	cloudAuditTargetKind = "cloud_instance"
	cloudInstanceIDMax   = 128
	cloudRegionMax       = 64
	// cloudAllowedProvider is the only provider implemented in V1.
	cloudAllowedProvider = cloud.ProviderUCloud
)

// cloudActionAuditEvent maps lifecycle actions to their audit event types.
var cloudActionAuditEvent = map[string]string{
	cloud.ActionStart:  "cloud.instance.start",
	cloud.ActionStop:   "cloud.instance.stop",
	cloud.ActionReboot: "cloud.instance.reboot",
}

// cloudCacheEntry is one cached inventory keyed by provider id.
type cloudCacheEntry struct {
	inventory *cloud.Inventory
	scannedAt time.Time
}

// cloudProviders is the per-api provider registry; built once in newHandler.
type cloudProviders struct {
	providers map[string]cloud.Provider
	order     []string
}

func (p *cloudProviders) get(id string) (cloud.Provider, bool) {
	if p == nil {
		return nil, false
	}
	provider, ok := p.providers[id]
	return provider, ok
}

func (p *cloudProviders) list() []cloud.Provider {
	if p == nil {
		return nil
	}
	out := make([]cloud.Provider, 0, len(p.order))
	for _, id := range p.order {
		out = append(out, p.providers[id])
	}
	return out
}

func buildCloudProviders(cfg Config) *cloudProviders {
	ret := &cloudProviders{providers: map[string]cloud.Provider{}}
	add := func(provider cloud.Provider) {
		if provider == nil {
			return
		}
		id := strings.TrimSpace(provider.ID())
		if id == "" {
			return
		}
		if _, exists := ret.providers[id]; exists {
			return
		}
		ret.providers[id] = provider
		ret.order = append(ret.order, id)
	}
	if len(cfg.CloudProviders) > 0 {
		for _, provider := range cfg.CloudProviders {
			add(provider)
		}
	} else {
		add(cloud.NewUCloudProvider(cfg.UCloud))
	}
	return ret
}

// cloudCache holds the 60s inventory cache per provider. The mutex is held
// across the scan so concurrent refresh=1 requests coalesce on one upstream
// scan instead of stampeding the provider API.
type cloudCache struct {
	mu      sync.Mutex
	entries map[string]cloudCacheEntry
	now     func() time.Time
	ttl     time.Duration
}

func (c *cloudCache) ttlDuration() time.Duration {
	if c.ttl > 0 {
		return c.ttl
	}
	return cloudDefaultCacheTTL
}

func (c *cloudCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// ---------------------------------------------------------------------------
// access gate
// ---------------------------------------------------------------------------

// cloudAccess enforces the cloud admin-console boundary: admin role via
// requireAdminConsole, browser-only (machine / CLI / URL-token credentials are
// refused), and the module capability (admin bypass; cloud:operate implies
// cloud:read). External realms are already impossible for an admin account.
func (a *api) cloudAccess(ctx context.Context, capability string) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	// Cloud operations are interactive admin-console work: even a browser-
	// approved CLI admin token must not drive them (hive-cli:ignore).
	if snap.Scoped() {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "云资源管理仅支持浏览器管理员会话").
			WithHint("交互式云主机操作不开放给 CLI 或机器令牌").
			WithAction("请在 Hive 管理端浏览器中以管理员身份操作")
	}
	if apiErr := a.requireModuleCapability(ctx, snap, capability); apiErr != nil {
		return snap, apiErr
	}
	return snap, nil
}

func cloudCapabilityForScope(scope string) string {
	if scope == cloudScopeWrite {
		return cloudScopeWrite
	}
	return cloudScopeRead
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type cloudProviderDTO struct {
	ID         string   `json:"id" doc:"provider 标识（ucloud）"`
	Name       string   `json:"name" doc:"provider 显示名"`
	Configured bool     `json:"configured" doc:"是否已配置可用凭据；false 时页面显示配置指引"`
	Regions    []string `json:"regions" doc:"可扫描地域列表（未配置或发现失败为空数组）"`
}

type cloudProviderListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Providers []cloudProviderDTO `json:"providers" doc:"已注册的云服务提供方"`
	}
}

type cloudInstanceSpecsDTO struct {
	CPU      int    `json:"cpu" doc:"vCPU 核数"`
	MemoryGb int    `json:"memoryGb" doc:"内存（GiB）"`
	DiskGb   int    `json:"diskGb" doc:"系统盘容量（GB）"`
	DiskType string `json:"diskType" doc:"系统盘类型（如 CLOUD_RSSD）"`
}

type cloudInstanceDTO struct {
	ID         string                `json:"id" doc:"云主机实例 ID"`
	Name       string                `json:"name" doc:"实例名称"`
	Provider   string                `json:"provider" doc:"provider 标识"`
	Kind       string                `json:"kind" enum:"ulighthost,uhost" doc:"资源类型：ulighthost（轻量应用云主机）/ uhost（标准云主机）"`
	Region     string                `json:"region" doc:"所在地域"`
	Zone       string                `json:"zone" doc:"可用区"`
	State      string                `json:"state" enum:"running,stopped,starting,stopping,unknown" doc:"归一化实例状态"`
	PrivateIPs []string              `json:"privateIps" doc:"私网 IP 列表（无为空数组）"`
	PublicIPs  []string              `json:"publicIps" doc:"公网 IP 列表（无为空数组）"`
	Specs      cloudInstanceSpecsDTO `json:"specs" doc:"规格（CPU/内存/磁盘）"`
	CreatedAt  time.Time             `json:"createdAt" doc:"创建时间（UTC；上游缺省为零值）"`
}

type cloudRegionErrorDTO struct {
	Region string `json:"region" doc:"扫描失败的地域"`
	Code   string `json:"code" doc:"稳定错误码（如 retcode_240 / timeout / http_429）；不含上游 Message"`
}

type cloudInstanceListInput struct {
	Provider string `query:"provider" doc:"provider 标识（缺省 ucloud）"`
	Refresh  string `query:"refresh" doc:"1/true 绕过 60s 服务端缓存"`
}

type cloudInstanceListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items          []cloudInstanceDTO    `json:"items" doc:"跨地域聚合的实例列表"`
		ScannedRegions int                   `json:"scannedRegions" doc:"本次盘点覆盖的地域数量"`
		Errors         []cloudRegionErrorDTO `json:"errors" doc:"单地域失败汇总（不拖垮整体；无为空数组）"`
	}
}

type cloudInstanceActionInput struct {
	Kind string `path:"kind" doc:"资源类型：ulighthost / uhost"`
	ID   string `path:"id" doc:"云主机实例 ID"`
	Body struct {
		// Schema stays loose (no minLength): huma preempts schema violations
		// with a generic 422, while the handler returns the typed 400
		// E_VALIDATION for every malformed/unsafe input (including a
		// missing/false confirm).
		Provider string `json:"provider" doc:"provider 标识（仅 ucloud）"`
		Region   string `json:"region" doc:"实例所在地域"`
		Action   string `json:"action" doc:"生命周期动作：start / stop / reboot（枚举与长度在处理器校验；V1 不含破坏性操作）"`
		Confirm  bool   `json:"confirm,omitempty" required:"false" doc:"管理员确认；必须为 true，否则 400"`
	}
}

type cloudInstanceActionOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK     bool   `json:"ok" doc:"是否已提交上游并成功"`
		Action string `json:"action" enum:"start,stop,reboot" doc:"执行的动作"`
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerCloud(humaAPI huma.API, a *api) {
	// hive-cli:ignore: 云资源盘点是管理员控制台交互面（跨地域只读盘点 + 生命周期确认），CLI 机器令牌不得代持云主机操作
	huma.Register(humaAPI, huma.Operation{
		OperationID: "cloud-providers-list",
		Method:      http.MethodGet,
		Path:        "/api/cloud/providers",
		Summary:     "列出云服务提供方与配置状态",
		Description: "仅管理员控制台浏览器会话可用（能力 cloud:read）。返回已注册 provider 及其 configured 状态与可扫描地域；未配置时 configured=false（页面显示配置指引），regions 为空数组。响应 no-store。",
		Tags:        []string{"cloud"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.cloudProvidersList)

	// hive-cli:ignore: 云资源盘点是管理员控制台交互面（跨地域只读盘点 + 生命周期确认），CLI 机器令牌不得代持云主机操作
	huma.Register(humaAPI, huma.Operation{
		OperationID: "cloud-instances-list",
		Method:      http.MethodGet,
		Path:        "/api/cloud/instances",
		Summary:     "跨地域盘点云主机实例",
		Description: "仅管理员控制台浏览器会话可用（能力 cloud:read）。跨地域聚合 ULightHost / UHost，有界并发；单地域失败汇总到 errors[] 不拖垮整体；服务端 60s 内存缓存，refresh=1 绕过；错误码稳定且不回显上游 Message。响应 no-store。",
		Tags:        []string{"cloud"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 502, 503},
	}, a.cloudInstancesList)

	// hive-cli:ignore: 云主机生命周期动作（start/stop/reboot）必须在管理员浏览器中显式确认，CLI 机器令牌不得代持云主机操作
	huma.Register(humaAPI, huma.Operation{
		OperationID: "cloud-instance-action",
		Method:      http.MethodPost,
		Path:        "/api/cloud/instances/{kind}/{id}/actions",
		Summary:     "执行云主机生命周期动作（start/stop/reboot）",
		Description: "仅管理员控制台浏览器会话可用（能力 cloud:operate，蕴含 cloud:read）。仅允许 start/stop/reboot；confirm 必须为 true，否则 400。V1 不提供 create/delete/reinstall/reset/Resize/EIP/防火墙写入。成功后写审计 cloud.instance.<action>（meta: provider/kind/region/instanceId/action）；失败写 failed 审计。响应 no-store。",
		Tags:        []string{"cloud"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 502, 503},
	}, a.cloudInstanceAction)
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (a *api) cloudProvidersList(ctx context.Context, _ *struct{}) (*cloudProviderListOutput, error) {
	if _, apiErr := a.cloudAccess(ctx, cloudScopeRead); apiErr != nil {
		return nil, apiErr
	}
	out := &cloudProviderListOutput{CacheControl: "no-store"}
	out.Body.Providers = make([]cloudProviderDTO, 0, len(a.clouds.order))
	for _, provider := range a.clouds.list() {
		dto := cloudProviderDTO{
			ID:         provider.ID(),
			Name:       provider.Name(),
			Configured: provider.Configured(),
			Regions:    []string{},
		}
		if dto.Configured {
			discoverCtx, cancel := context.WithTimeout(ctx, cloudProvidersTimeout)
			regions, err := provider.Regions(discoverCtx)
			cancel()
			if err == nil {
				dto.Regions = regions
				if dto.Regions == nil {
					dto.Regions = []string{}
				}
			} else if a.logger != nil {
				a.logger.Warn("cloud: provider region discovery failed",
					"provider", provider.ID(), "code", cloud.ErrorCode(err))
			}
		}
		out.Body.Providers = append(out.Body.Providers, dto)
	}
	return out, nil
}

func (a *api) cloudInstancesList(ctx context.Context, in *cloudInstanceListInput) (*cloudInstanceListOutput, error) {
	if _, apiErr := a.cloudAccess(ctx, cloudScopeRead); apiErr != nil {
		return nil, apiErr
	}
	refresh, refreshErr := parseCloudRefresh(in.Refresh)
	if refreshErr != nil {
		return nil, refreshErr
	}
	providerID := strings.TrimSpace(in.Provider)
	if providerID == "" {
		providerID = cloudAllowedProvider
	}
	provider, ok := a.clouds.get(providerID)
	if !ok {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：未知的云服务提供方").
			WithDetails(apierr.Detail{Message: "当前仅支持 provider=ucloud", Location: "query.provider"})
	}
	if !provider.Configured() {
		return nil, cloudNotConfigured(provider.ID())
	}
	inventory, apiErr := a.cloudScan(ctx, provider, refresh)
	if apiErr != nil {
		return nil, apiErr
	}
	out := &cloudInstanceListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]cloudInstanceDTO, 0, len(inventory.Items))
	for _, item := range inventory.Items {
		out.Body.Items = append(out.Body.Items, cloudInstanceToDTO(item))
	}
	out.Body.ScannedRegions = inventory.ScannedRegions
	out.Body.Errors = make([]cloudRegionErrorDTO, 0, len(inventory.Errors))
	for _, regionErr := range inventory.Errors {
		out.Body.Errors = append(out.Body.Errors, cloudRegionErrorDTO{Region: regionErr.Region, Code: regionErr.Code})
	}
	return out, nil
}

// cloudScan returns the cached inventory or performs one bounded aggregate
// scan. The cache mutex is held across a scan so concurrent callers coalesce.
func (a *api) cloudScan(ctx context.Context, provider cloud.Provider, refresh bool) (*cloud.Inventory, *apierr.Error) {
	cache := a.cloudCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.entries == nil {
		cache.entries = map[string]cloudCacheEntry{}
	}
	if !refresh {
		if entry, ok := cache.entries[provider.ID()]; ok && entry.inventory != nil &&
			cache.clock().Sub(entry.scannedAt) < cache.ttlDuration() {
			return entry.inventory, nil
		}
	}
	scanCtx, cancel := context.WithTimeout(ctx, cloudScanTimeout)
	defer cancel()
	inventory, err := cloud.Aggregate(scanCtx, provider, cloud.AggregateOptions{Concurrency: cloud.DefaultConcurrency})
	if err != nil {
		if errors.Is(err, cloud.ErrNotConfigured) {
			return nil, cloudNotConfigured(provider.ID())
		}
		if a.logger != nil {
			a.logger.Warn("cloud: inventory scan failed", "provider", provider.ID(), "code", cloud.ErrorCode(err))
		}
		status := http.StatusBadGateway
		if isCloudLocalFailure(err) {
			status = http.StatusServiceUnavailable
		}
		return nil, apierr.New(status, apierr.CodeCloudProvider, "云资源盘点失败").
			WithHint("无法获取地域列表或上游不可达").
			WithAction("请稍后重试并检查 UCloud 凭据配置").
			WithDetails(apierr.Detail{Message: "provider code: " + cloud.ErrorCode(err)})
	}
	cache.entries[provider.ID()] = cloudCacheEntry{inventory: inventory, scannedAt: cache.clock()}
	return inventory, nil
}

func (a *api) cloudInstanceAction(ctx context.Context, in *cloudInstanceActionInput) (*cloudInstanceActionOutput, error) {
	snap, apiErr := a.cloudAccess(ctx, cloudCapabilityForScope(cloudScopeWrite))
	if apiErr != nil {
		return nil, apiErr
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != cloud.KindULightHost && kind != cloud.KindUHost {
		return nil, cloudValidationError("kind 只能是 ulighthost 或 uhost", "path.kind")
	}
	instanceID := strings.TrimSpace(in.ID)
	if instanceID == "" || len(instanceID) > cloudInstanceIDMax {
		return nil, cloudValidationError("实例 id 不能为空且不超过 128 字符", "path.id")
	}
	providerID := strings.TrimSpace(in.Body.Provider)
	if providerID != cloudAllowedProvider {
		return nil, cloudValidationError("provider 只能是 ucloud", "body.provider")
	}
	region := strings.TrimSpace(in.Body.Region)
	if region == "" || utf8.RuneCountInString(region) > cloudRegionMax {
		return nil, cloudValidationError("region 不能为空且不超过 64 字符", "body.region")
	}
	action := strings.ToLower(strings.TrimSpace(in.Body.Action))
	if action != cloud.ActionStart && action != cloud.ActionStop && action != cloud.ActionReboot {
		return nil, cloudValidationError("action 只能是 start/stop/reboot（V1 不含破坏性操作）", "body.action")
	}
	eventType := cloudActionAuditEvent[action]
	if !in.Body.Confirm {
		return nil, cloudValidationError("该操作需要确认：confirm 必须为 true", "body.confirm")
	}
	provider, ok := a.clouds.get(providerID)
	if !ok {
		return nil, cloudValidationError("未知的云服务提供方", "body.provider")
	}
	if !provider.Configured() {
		return nil, cloudNotConfigured(providerID)
	}
	meta := map[string]any{
		"provider":   providerID,
		"kind":       kind,
		"region":     region,
		"instanceId": instanceID,
		"action":     action,
	}
	actErr := provider.Act(ctx, cloud.ActInput{
		Kind: kind, Region: region, InstanceID: instanceID, Action: action, Confirm: true,
	})
	if actErr != nil {
		code := cloud.ErrorCode(actErr)
		if apiAuditErr := a.cloudAuditDurable(ctx, snap, eventType, audit.ResultFailed, audit.SeverityWarning,
			instanceID, code, meta); apiAuditErr != nil {
			return nil, apiAuditErr
		}
		if a.logger != nil {
			a.logger.Warn("cloud: instance action failed", "provider", providerID, "kind", kind, "action", action, "code", code)
		}
		switch {
		case errors.Is(actErr, cloud.ErrNotConfigured):
			return nil, cloudNotConfigured(providerID)
		case code == "action_not_allowed", code == "unsupported_kind", code == "confirm_required", code == "invalid_request":
			return nil, cloudValidationError("该操作不在 V1 允许范围", "body.action")
		}
		return nil, apierr.New(http.StatusBadGateway, apierr.CodeCloudProvider, "云服务拒绝了该操作").
			WithHint("UCloud API 返回失败；请核对凭据权限、实例状态与地域").
			WithAction("请稍后重试或查看审计日志").
			WithDetails(apierr.Detail{Message: "provider code: " + code})
	}
	// The remote change already happened: audit must still be written even if
	// the client disconnected (detached context + bounded retry).
	if apiAuditErr := a.cloudAuditDurable(ctx, snap, eventType, audit.ResultOK, audit.SeverityInfo,
		instanceID, "", meta); apiAuditErr != nil {
		return nil, apiAuditErr
	}
	// Invalidate the cached inventory so the next read reflects the action.
	a.cloudInvalidate(providerID)
	out := &cloudInstanceActionOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.Action = action
	return out, nil
}

func (a *api) cloudInvalidate(providerID string) {
	cache := a.cloudCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	delete(cache.entries, providerID)
}

// cloudAuditDurable writes the cloud lifecycle audit fact without depending on
// the request context lifetime, retrying once. target_id is the instance id
// (audit surface only; never logged).
func (a *api) cloudAuditDurable(ctx context.Context, snap session.Snapshot, eventType, result, severity, instanceID, reason string, meta map[string]any) *apierr.Error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	requestMeta := requestMetaFrom(writeCtx)
	metaCopy := make(map[string]any, len(meta)+1)
	for k, v := range meta {
		metaCopy[k] = v
	}
	if reason != "" {
		metaCopy["reason"] = reason
	}
	target := instanceID
	event := audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		TargetKind: cloudAuditTargetKind,
		TargetID:   &target,
		Summary:    audit.Summary(eventType, reason),
		Severity:   severity,
		IP:         requestMeta.IP,
		UserAgent:  requestMeta.UserAgent,
		Meta:       metaCopy,
		Result:     result,
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		if err := audit.Insert(writeCtx, a.queries, event); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	if a.logger != nil {
		a.logger.Error("cloud: audit write failed", "event", eventType, "error", lastErr)
	}
	return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "云主机操作审计写入失败").
		WithHint("远端操作可能已生效，但本系统未能记录审计事实").
		WithAction("请检查数据库并人工核对实例状态")
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func cloudInstanceToDTO(item cloud.Instance) cloudInstanceDTO {
	privateIPs := item.PrivateIPs
	if privateIPs == nil {
		privateIPs = []string{}
	}
	publicIPs := item.PublicIPs
	if publicIPs == nil {
		publicIPs = []string{}
	}
	return cloudInstanceDTO{
		ID:         item.ID,
		Name:       item.Name,
		Provider:   item.Provider,
		Kind:       item.Kind,
		Region:     item.Region,
		Zone:       item.Zone,
		State:      item.State,
		PrivateIPs: privateIPs,
		PublicIPs:  publicIPs,
		Specs: cloudInstanceSpecsDTO{
			CPU:      item.Specs.CPU,
			MemoryGb: item.Specs.MemoryGb,
			DiskGb:   item.Specs.DiskGb,
			DiskType: item.Specs.DiskType,
		},
		CreatedAt: item.CreatedAt,
	}
}

func parseCloudRefresh(raw string) (bool, *apierr.Error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	default:
		return false, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：refresh 取值须为 1/0（或 true/false）").
			WithDetails(apierr.Detail{Message: "refresh=1 绕过 60s 缓存", Location: "query.refresh"})
	}
}

func cloudValidationError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

func cloudNotConfigured(providerID string) *apierr.Error {
	name := strings.TrimSpace(providerID)
	if name == "" {
		name = "云服务"
	}
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
		name+" 未配置，无法盘点云资源").
		WithHint("需要在服务端环境配置 UCLOUD_ACCESS_KEY_ID 与 UCLOUD_ACCESS_KEY_SECRET").
		WithAction("请联系部署管理员在服务端 env 中配置 UCloud 凭据后重试")
}

// isCloudLocalFailure reports whether a scan error is a request-side failure
// (bad configuration/timeout) rather than an upstream refusal.
func isCloudLocalFailure(err error) bool {
	var cloudErr *cloud.Error
	if errors.As(err, &cloudErr) {
		switch cloudErr.Code {
		case "timeout", "transport_error", "response_too_large":
			return true
		}
	}
	return false
}
