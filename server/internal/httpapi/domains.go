// Hive 域名管理服务：域名通道（绑定通用阿里云 RAM 账户），域名与解析记录实时
// 读写 AliDNS，不落库；通道/记录操作写审计，任何响应与错误不回显上游原文或
// 密钥。权限：requireSession + 令牌 scope（domains:read|write）+ 模块能力
// domains:read|write（admin 直通，write 蕴含 read）。
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/dns"
	"github.com/jixoai/fde2e-hive/server/internal/domainscope"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("domains", registerDomains) }

const (
	domainsScopeRead  = "domains:read"
	domainsScopeWrite = "domains:write"

	domainDefaultEndpoint = "https://alidns.aliyuncs.com/"
	domainTestTimeout     = 10 * time.Second

	domainStatusActive   = "active"
	domainStatusDisabled = "disabled"

	domainAuditChannelKind = "domain_channel"
	domainAuditRecordKind  = "domain_record"

	domainRecordDefaultTTL      = 600
	domainRecordMinTTL          = 600
	domainRecordMaxTTL          = 86400
	domainRecordDefaultLine     = "default"
	domainRecordDefaultPriority = 0
)

func domainsCapabilityForScope(scope string) string {
	if scope == domainsScopeWrite {
		return capDomainsWrite
	}
	return capDomainsRead
}

// domainsAccess enforces the domain module gate: session + token scope +
// realm (internal-only, checked before capability so ANY external caller is
// refused regardless of grants or app state) + module capability (admin
// bypass) + app catalog status gate (domains app internal-only bookkeeping).
func (a *api) domainsAccess(ctx context.Context, scope string) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	if apiErr := requireScope(ctx, scope); apiErr != nil {
		return snap, apiErr
	}
	// Domain management is internal-only (Owner decision 2026-12-30): external
	// accounts are refused regardless of grants or app state (even if the
	// domains app is accidentally switched to public_on/beta). Checked before
	// the capability gate so the reason is always realm_external.
	if snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": domainsCapabilityForScope(scope)})
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问域名管理")
	}
	if apiErr := a.requireModuleCapability(ctx, snap, domainsCapabilityForScope(scope)); apiErr != nil {
		return snap, apiErr
	}
	// The app gate is kept as a second layer for internal/beta bookkeeping.
	if apiErr := a.enforceAppGate(ctx, snap, "domains"); apiErr != nil {
		return snap, apiErr
	}
	return snap, nil
}

func domainActorFrom(ctx context.Context, snap session.Snapshot) dns.Actor {
	meta := requestMetaFrom(ctx)
	id := snap.AccountID
	return dns.Actor{AccountID: &id, Name: snap.Account.Username, IP: meta.IP, UserAgent: meta.UserAgent}
}

func domainEndpointOrDefault(endpoint string) string {
	if strings.TrimSpace(endpoint) == "" {
		return domainDefaultEndpoint
	}
	return endpoint
}

// domainChannelConfig builds the DNS adapter runtime config from the channel's
// own endpoint and the bound Aliyun RAM account: secrets are decrypted at call
// time (AAD bound to the account row); disabled account 409, missing sealed
// credentials 503. Transport is SSRF-guarded for custom endpoints.
func (a *api) domainChannelConfig(ctx context.Context, ch dns.DomainChannel) (dns.Config, *apierr.Error) {
	acct, err := a.ramAccounts().Get(ctx, ch.RamAccountID)
	if err != nil {
		if errors.Is(err, errAliyunRAMNotFound) {
			return dns.Config{}, apierr.New(http.StatusConflict, apierr.CodeConflict,
				"绑定的阿里云 RAM 账户不存在").
				WithAction("请更新域名通道并绑定已启用的阿里云 RAM 账户")
		}
		return dns.Config{}, internalError(a.logger, "domains: load bound ram account", err)
	}
	if acct.Status != aliyunRAMStatusActive {
		return dns.Config{}, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"绑定的阿里云 RAM 账户已停用").
			WithAction("请启用该阿里云 RAM 账户或为域名通道改绑其它已启用的账户")
	}
	if len(acct.AccessKeyIDSealed) == 0 || len(acct.AccessKeySecretSld) == 0 {
		return dns.Config{}, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"该域名通道绑定的阿里云 RAM 账户尚未配置 AccessKey").
			WithAction("请先在阿里云 RAM 管理中更新账户并填写 AccessKeyId / AccessKeySecret")
	}
	accessKeyID, openErr := a.aliyunRAMOpen(acct.ID, "access-key-id", acct.AccessKeyIDSealed)
	if openErr != nil {
		a.logger.Error("domains: open ram account access key id failed", "error", openErr, "account_id", acct.ID)
		return dns.Config{}, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "阿里云 RAM 账户凭据无法解密")
	}
	accessKeySecret, openErr := a.aliyunRAMOpen(acct.ID, "access-key-secret", acct.AccessKeySecretSld)
	if openErr != nil {
		a.logger.Error("domains: open ram account access key secret failed", "error", openErr, "account_id", acct.ID)
		return dns.Config{}, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "阿里云 RAM 账户凭据无法解密")
	}
	if strings.TrimSpace(accessKeyID) == "" || strings.TrimSpace(accessKeySecret) == "" {
		return dns.Config{}, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"该域名通道绑定的阿里云 RAM 账户 AccessKey 不完整").
			WithAction("请先在阿里云 RAM 管理中更新账户并填写 AccessKeyId / AccessKeySecret")
	}
	endpoint := domainEndpointOrDefault(ch.Endpoint)
	// Defense in depth: re-check the stored endpoint at call time too, so a
	// legacy row (written before the host allowlist existed) cannot send the
	// bound RAM credentials and signed payload to an arbitrary host.
	if normalized, problem := smsNormalizeEndpoint(endpoint, a.cfg.SMSAllowLoopback, isAliyunDNSEndpointHost); problem != "" || normalized == "" {
		return dns.Config{}, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"域名通道 endpoint 不在允许范围").
			WithAction("请将域名通道 endpoint 更新为阿里云官方域名（alidns.*.aliyuncs.com）")
	}
	return dns.Config{
		Endpoint:        endpoint,
		AccessKeyID:     accessKeyID,
		AccessKeySecret: accessKeySecret,
		Transport:       a.smsProviderTransport(endpoint),
	}, nil
}

// domainProviderError maps a provider failure to the fixed 502 contract; the
// upstream Message is never echoed.
func domainProviderError(err error) *apierr.Error {
	msg := ""
	var pe *dns.ErrProviderError
	if errors.As(err, &pe) {
		msg = pe.Message
	}
	if strings.TrimSpace(msg) == "" {
		msg = "阿里云 DNS 服务拒绝请求"
	}
	return apierr.New(http.StatusBadGateway, apierr.CodeAliyunProvider, "阿里云 DNS 上游调用失败："+msg).
		WithAction("请检查域名通道绑定的 AccessKey 权限、域名归属与解析记录参数后重试")
}

func domainsMapStoreError(a *api, op string, err error) *apierr.Error {
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		return apiErr
	}
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "dns: invalid input: ")
	msg = strings.TrimPrefix(msg, "dns: conflict: ")
	switch {
	case errors.Is(err, dns.ErrNotFound):
		return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "资源不存在")
	case errors.Is(err, dns.ErrConflict):
		return apierr.New(http.StatusConflict, apierr.CodeConflict, msg)
	case errors.Is(err, dns.ErrInvalid):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+msg).
			WithDetails(apierr.Detail{Message: msg, Location: "body"})
	case errors.Is(err, dns.ErrUnsupportedProvider):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+msg)
	default:
		return internalError(a.logger, "domains: "+op, err)
	}
}

// resolveDomainChannel selects the explicit channelId (if present) or the
// highest-priority active channel. No channel → 409 "没有可用的域名通道";
// explicit channel must exist (404) and be active (409).
func (a *api) resolveDomainChannel(ctx context.Context, channelID string) (dns.DomainChannel, *apierr.Error) {
	channelID = strings.TrimSpace(channelID)
	if channelID != "" {
		if !magpieUUIDPattern.MatchString(channelID) {
			return dns.DomainChannel{}, smsValidationError("channelId 不合法", "channelId")
		}
		ch, err := a.dns.GetChannel(ctx, channelID)
		if err != nil {
			return dns.DomainChannel{}, domainsMapStoreError(a, "get channel", err)
		}
		if ch.Status != domainStatusActive {
			return dns.DomainChannel{}, apierr.New(http.StatusConflict, apierr.CodeConflict,
				"域名通道已停用").
				WithAction("请启用该域名通道或选择其它已启用的通道")
		}
		return ch, nil
	}
	ch, err := a.dns.ActiveChannel(ctx)
	if err != nil {
		if errors.Is(err, dns.ErrNotFound) {
			return dns.DomainChannel{}, apierr.New(http.StatusConflict, apierr.CodeConflict,
				"没有可用的域名通道").
				WithAction("请先在域名管理中创建并启用一个域名通道")
		}
		return dns.DomainChannel{}, internalError(a.logger, "domains: active channel", err)
	}
	return ch, nil
}

// ---------------------------------------------------------------------------
// DTOs / inputs
// ---------------------------------------------------------------------------

type domainsRAMAccountOptionDTO struct {
	ID              string `json:"id" doc:"阿里云 RAM 账户 id"`
	Name            string `json:"name" doc:"账户名称"`
	Description     string `json:"description" doc:"账户描述"`
	AccessKeyIDMask string `json:"accessKeyIdMask" doc:"AccessKeyId 掩码（明文只写不读）"`
	Status          string `json:"status" enum:"active,disabled" doc:"账户状态"`
}

type domainsRAMAccountListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []domainsRAMAccountOptionDTO `json:"items" doc:"可绑定的阿里云 RAM 账户选项（不含密钥）"`
	}
}

type domainChannelListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []dns.DomainChannel `json:"items" doc:"域名通道列表（密钥只回掩码）"`
	}
}

type domainChannelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Channel dns.DomainChannel `json:"channel" doc:"域名通道（密钥只回掩码）"`
	}
}

type domainChannelIDInput struct {
	ID string `path:"id" doc:"域名通道 id"`
}

type domainChannelCreateInput struct {
	Body struct {
		Name         string `json:"name" doc:"通道名称（1–64）"`
		Provider     string `json:"provider,omitempty" doc:"上游适配器（缺省 aliyun）"`
		RamAccountID string `json:"ramAccountId" doc:"绑定的阿里云 RAM 账户 id（必填；账户必须存在且 status=active）"`
		Endpoint     string `json:"endpoint,omitempty" doc:"AliDNS endpoint（空＝默认 https://alidns.aliyuncs.com/；生产仅允许 https 阿里云官方域名 alidns.*.aliyuncs.com）"`
		Status       string `json:"status,omitempty" enum:"active,disabled" doc:"状态（缺省 active，启用要求绑定账户 active）"`
		Priority     *int   `json:"priority,omitempty" doc:"优先级（0–10000，默认 100）"`
	}
}

type domainChannelUpdateInput struct {
	ID   string `path:"id" doc:"域名通道 id"`
	Body struct {
		Name         *string `json:"name,omitempty" doc:"新名称"`
		RamAccountID *string `json:"ramAccountId,omitempty" doc:"改绑的阿里云 RAM 账户 id（须存在且 status=active）"`
		Endpoint     *string `json:"endpoint,omitempty" doc:"新 endpoint（空串视为未提供、保持原值；生产仅允许 https 阿里云官方域名 alidns.*.aliyuncs.com）"`
		Status       *string `json:"status,omitempty" enum:"active,disabled" doc:"新状态；启用要求绑定账户 active"`
		Priority     *int    `json:"priority,omitempty" doc:"新优先级"`
	}
}

type domainChannelTestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK        bool      `json:"ok" doc:"凭据与连通性是否有效"`
		Provider  string    `json:"provider" doc:"适配器名称"`
		LatencyMs int64     `json:"latencyMs" doc:"耗时（毫秒）"`
		CheckedAt time.Time `json:"checkedAt" doc:"校验时间"`
	}
}

type domainsOKOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否成功"`
	}
}

type domainListItemDTO struct {
	DomainName  string `json:"domainName" doc:"域名"`
	DomainID    string `json:"domainId" doc:"AliDNS 域名 id"`
	ChannelID   string `json:"channelId" doc:"命中的域名通道 id"`
	ChannelName string `json:"channelName" doc:"命中的域名通道名称"`
}

type domainsListInput struct {
	ChannelID string `query:"channelId" doc:"域名通道 id（缺省取最高优先级 active 通道）"`
	Keyword   string `query:"keyword" doc:"域名关键字过滤（≤128 字）"`
	Page      int    `query:"page" default:"1" doc:"页码"`
	PageSize  int    `query:"pageSize" default:"20" doc:"每页数量（max 100）"`
}

type domainsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items    []domainListItemDTO `json:"items" doc:"域名列表"`
		Total    int                 `json:"total" doc:"匹配总数"`
		Page     int                 `json:"page" doc:"页码"`
		PageSize int                 `json:"pageSize" doc:"每页数量"`
	}
}

type domainRecordsListInput struct {
	DomainName   string `path:"domainName" doc:"域名"`
	ChannelID    string `query:"channelId" doc:"域名通道 id（缺省取最高优先级 active 通道）"`
	RRKeyword    string `query:"rrKeyword" doc:"主机记录关键字（≤128 字）"`
	TypeKeyword  string `query:"typeKeyword" doc:"记录类型关键字（≤128 字）"`
	ValueKeyword string `query:"valueKeyword" doc:"记录值关键字（≤128 字）"`
	Page         int    `query:"page" default:"1" doc:"页码"`
	PageSize     int    `query:"pageSize" default:"20" doc:"每页数量（max 100）"`
}

type domainRecordsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items    []dns.Record `json:"items" doc:"解析记录列表"`
		Total    int          `json:"total" doc:"匹配总数"`
		Page     int          `json:"page" doc:"页码"`
		PageSize int          `json:"pageSize" doc:"每页数量"`
	}
}

type domainRecordCreateInput struct {
	DomainName string `path:"domainName" doc:"域名"`
	Body       struct {
		ChannelID string `json:"channelId,omitempty" doc:"域名通道 id（缺省取最高优先级 active 通道）"`
		RR        string `json:"rr" doc:"主机记录（必填）"`
		Type      string `json:"type" doc:"记录类型（必填，如 A/AAAA/CNAME/TXT/MX）"`
		Value     string `json:"value" doc:"记录值（必填）"`
		TTL       *int   `json:"ttl,omitempty" doc:"TTL 秒（600–86400，缺省 600）"`
		Priority  *int   `json:"priority,omitempty" doc:"MX 优先级（缺省 0）"`
		Line      string `json:"line,omitempty" doc:"解析线路（缺省 default）"`
	}
}

type domainRecordUpdateInput struct {
	RecordID string `path:"recordId" doc:"解析记录 id"`
	Body     struct {
		ChannelID string `json:"channelId,omitempty" doc:"域名通道 id（缺省取最高优先级 active 通道）"`
		RR        string `json:"rr" doc:"主机记录（必填）"`
		Type      string `json:"type" doc:"记录类型（必填）"`
		Value     string `json:"value" doc:"记录值（必填）"`
		TTL       *int   `json:"ttl,omitempty" doc:"TTL 秒（显式提供须 600–86400；省略保持原记录值）"`
		Priority  *int   `json:"priority,omitempty" doc:"MX 优先级（缺省 0）"`
		Line      string `json:"line,omitempty" doc:"解析线路（缺省 default）"`
	}
}

type domainRecordOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Record dns.Record `json:"record" doc:"解析记录"`
	}
}

type domainRecordDeleteInput struct {
	RecordID  string `path:"recordId" doc:"解析记录 id"`
	ChannelID string `query:"channelId" doc:"域名通道 id（缺省取最高优先级 active 通道）"`
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerDomains(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-ram-accounts-list",
		Method:      http.MethodGet,
		Path:        "/api/domains/ram-accounts",
		Summary:     "列出可绑定的阿里云 RAM 账户选项",
		Description: "创建/编辑域名通道时选择绑定账户的下拉选项：需要 domains:read 能力与作用域。只返回 id/名称/描述/掩码/状态，不含密钥。",
		Tags:        []string{"domains", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.domainsRAMAccountsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-channels-list",
		Method:      http.MethodGet,
		Path:        "/api/domains/channels",
		Summary:     "列出域名通道",
		Description: "需要 domains:read 能力与作用域；密钥只回掩码。",
		Tags:        []string{"domains", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.domainChannelsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-channels-get",
		Method:      http.MethodGet,
		Path:        "/api/domains/channels/{id}",
		Summary:     "读取域名通道详情",
		Description: "需要 domains:read 能力与作用域。",
		Tags:        []string{"domains", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.domainChannelGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "domains-channels-create",
		Method:        http.MethodPost,
		Path:          "/api/domains/channels",
		Summary:       "创建域名通道",
		Description:   "需要 domains:write 能力与作用域；绑定一个已启用的阿里云 RAM 账户，endpoint 空值使用默认 https://alidns.aliyuncs.com/（生产仅允许 https 阿里云官方域名 alidns.*.aliyuncs.com，回环/内网/其他公网域名写入即拒），默认 status=active、priority=100。写 domain.channel.create 审计。",
		Tags:          []string{"domains", "channels"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, a.domainChannelCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-channels-update",
		Method:      http.MethodPut,
		Path:        "/api/domains/channels/{id}",
		Summary:     "更新域名通道",
		Description: "需要 domains:write 能力与作用域；部分更新（endpoint 空串视为未提供、保持原值，生产仅允许 https 阿里云官方域名 alidns.*.aliyuncs.com；至少提供一个非空修改字段）；改绑或启用要求绑定账户 active。写 domain.channel.update 审计。",
		Tags:        []string{"domains", "channels"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.domainChannelUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-channels-delete",
		Method:      http.MethodDelete,
		Path:        "/api/domains/channels/{id}",
		Summary:     "删除域名通道",
		Description: "需要 domains:write 能力与作用域。写 domain.channel.delete 审计。",
		Tags:        []string{"domains", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.domainChannelDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-channels-test",
		Method:      http.MethodPost,
		Path:        "/api/domains/channels/{id}/test",
		Summary:     "测试域名通道凭据连通性",
		Description: "需要 domains:write 能力与作用域；使用绑定阿里云 RAM 账户的凭据与通道 endpoint 调用 AliDNS DescribeDomains（POST 签名），成功/失败都持久化 last_checked_at 与 last_check_ok；失败返回 502 E_ALIYUN_PROVIDER 固定文案，不回显上游原文或密钥。写 domain.channel.test 审计。",
		Tags:        []string{"domains", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 502, 503},
	}, a.domainChannelTest)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-list",
		Method:      http.MethodGet,
		Path:        "/api/domains",
		Summary:     "列出托管域名",
		Description: "需要 domains:read 能力与作用域；实时调用 AliDNS DescribeDomains。channelId 缺省取最高优先级 active 通道；无可用通道返回 409。",
		Tags:        []string{"domains"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 502, 503},
	}, a.domainsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-records-list",
		Method:      http.MethodGet,
		Path:        "/api/domains/{domainName}/records",
		Summary:     "列出域名解析记录",
		Description: "需要 domains:read 能力与作用域；实时调用 AliDNS DescribeDomainRecords（支持主机记录/类型/值关键字）。channelId 缺省取最高优先级 active 通道；无可用通道返回 409。",
		Tags:        []string{"domains", "records"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 502, 503},
	}, a.domainRecordsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "domains-records-create",
		Method:        http.MethodPost,
		Path:          "/api/domains/{domainName}/records",
		Summary:       "新增域名解析记录",
		Description:   "需要 domains:write 能力与作用域；实时调用 AliDNS AddDomainRecord（rr/type/value 必填，TTL 600–86400 缺省 600、line 默认 default、priority 默认 0）。写 domain.record.create 审计（meta 含 domainName/rr/type，无密钥）。",
		Tags:          []string{"domains", "records"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 409, 500, 502, 503},
	}, a.domainRecordCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-records-update",
		Method:      http.MethodPut,
		Path:        "/api/domains/records/{recordId}",
		Summary:     "更新域名解析记录",
		Description: "需要 domains:write 能力与作用域；实时调用 AliDNS UpdateDomainRecord（rr/type/value 必填；显式 ttl 须 600–86400，省略 ttl/priority/line 时保持原记录值）。写 domain.record.update 审计（meta 含 domainName/rr/type，无密钥）。",
		Tags:        []string{"domains", "records"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 502, 503},
	}, a.domainRecordUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-records-delete",
		Method:      http.MethodDelete,
		Path:        "/api/domains/records/{recordId}",
		Summary:     "删除域名解析记录",
		Description: "需要 domains:write 能力与作用域；先经 DescribeDomainRecordInfo 读取记录身份，再实时调用 AliDNS DeleteDomainRecord。写 domain.record.delete 审计（meta 含 domainName/rr/type，无密钥）。",
		Tags:        []string{"domains", "records"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 502, 503},
	}, a.domainRecordDelete)
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (a *api) domainsRAMAccountsList(ctx context.Context, _ *struct{}) (*domainsRAMAccountListOutput, error) {
	if _, apiErr := a.domainsManageAccess(ctx, domainsScopeRead); apiErr != nil {
		return nil, apiErr
	}
	accounts, err := a.ramAccounts().List(ctx)
	if err != nil {
		return nil, internalError(a.logger, "domains: list ram account options", err)
	}
	out := &domainsRAMAccountListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]domainsRAMAccountOptionDTO, 0, len(accounts))
	for _, acct := range accounts {
		out.Body.Items = append(out.Body.Items, domainsRAMAccountOptionDTO{
			ID: acct.ID, Name: acct.Name, Description: acct.Description,
			AccessKeyIDMask: acct.AccessKeyIDMask, Status: acct.Status,
		})
	}
	return out, nil
}

func (a *api) domainChannelsList(ctx context.Context, _ *struct{}) (*domainChannelListOutput, error) {
	if _, apiErr := a.domainsManageAccess(ctx, domainsScopeRead); apiErr != nil {
		return nil, apiErr
	}
	channels, err := a.dns.ListChannels(ctx)
	if err != nil {
		return nil, domainsMapStoreError(a, "list channels", err)
	}
	out := &domainChannelListOutput{CacheControl: "no-store"}
	out.Body.Items = channels
	if out.Body.Items == nil {
		out.Body.Items = []dns.DomainChannel{}
	}
	return out, nil
}

func (a *api) domainChannelGet(ctx context.Context, in *domainChannelIDInput) (*domainChannelOutput, error) {
	if _, apiErr := a.domainsManageAccess(ctx, domainsScopeRead); apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "域名通道不存在")
	}
	channel, err := a.dns.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, domainsMapStoreError(a, "get channel", err)
	}
	return &domainChannelOutput{CacheControl: "no-store", Body: struct {
		Channel dns.DomainChannel `json:"channel" doc:"域名通道（密钥只回掩码）"`
	}{Channel: channel}}, nil
}

func (a *api) domainChannelCreate(ctx context.Context, in *domainChannelCreateInput) (*domainChannelOutput, error) {
	snap, apiErr := a.domainsManageAccess(ctx, domainsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	body := in.Body
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return nil, smsValidationError("通道名称不能为空且不超过 64 字", "body.name")
	}
	provider := strings.TrimSpace(body.Provider)
	if provider == "" {
		provider = dns.ProviderAliyun
	}
	if provider != dns.ProviderAliyun {
		return nil, smsValidationError("暂不支持 provider "+provider, "body.provider")
	}
	ramAccountID := strings.TrimSpace(body.RamAccountID)
	if ramAccountID == "" || !magpieUUIDPattern.MatchString(ramAccountID) {
		return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
	}
	acct, acctErr := a.ramAccounts().Get(ctx, ramAccountID)
	if acctErr != nil {
		if errors.Is(acctErr, errAliyunRAMNotFound) {
			return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
		}
		return nil, internalError(a.logger, "domains: load ram account for channel", acctErr)
	}
	if acct.Status != aliyunRAMStatusActive {
		return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
	}
	endpoint, problem := smsNormalizeEndpoint(body.Endpoint, a.cfg.SMSAllowLoopback, isAliyunDNSEndpointHost)
	if problem != "" {
		return nil, smsValidationError(problem, "body.endpoint")
	}
	if endpoint == "" {
		endpoint = domainDefaultEndpoint
	}
	status := strings.TrimSpace(body.Status)
	if status == "" {
		status = domainStatusActive
	}
	if status != domainStatusActive && status != domainStatusDisabled {
		return nil, smsValidationError("status 只能是 active 或 disabled", "body.status")
	}
	priority := 100
	if body.Priority != nil {
		priority = *body.Priority
	}
	channelID, idErr := dns.NewID()
	if idErr != nil {
		return nil, internalError(a.logger, "domains: generate channel id", idErr)
	}
	channel, err := a.dns.CreateChannel(ctx, dns.ChannelInput{
		ID: channelID, Name: name, Provider: provider, RamAccountID: ramAccountID,
		Endpoint: endpoint, Status: status, Priority: priority,
	}, domainActorFrom(ctx, snap))
	if err != nil {
		return nil, domainsMapStoreError(a, "create channel", err)
	}
	return &domainChannelOutput{CacheControl: "no-store", Body: struct {
		Channel dns.DomainChannel `json:"channel" doc:"域名通道（密钥只回掩码）"`
	}{Channel: channel}}, nil
}

func (a *api) domainChannelUpdate(ctx context.Context, in *domainChannelUpdateInput) (*domainChannelOutput, error) {
	snap, apiErr := a.domainsManageAccess(ctx, domainsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "域名通道不存在")
	}
	current, err := a.dns.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, domainsMapStoreError(a, "load channel for update", err)
	}
	body := in.Body
	// Empty endpoint means "keep stored value" (patch semantics), so it does not
	// count as a provided field for the at-least-one-field check below.
	nameProvided := body.Name != nil
	ramProvided := body.RamAccountID != nil
	endpointProvided := body.Endpoint != nil && strings.TrimSpace(*body.Endpoint) != ""
	statusProvided := body.Status != nil
	priorityProvided := body.Priority != nil
	if !nameProvided && !ramProvided && !endpointProvided && !statusProvided && !priorityProvided {
		return nil, smsValidationError("至少提供一个要修改的字段", "body")
	}
	patch := dns.ChannelPatch{
		Name: body.Name, Status: body.Status, Priority: body.Priority,
	}
	if endpointProvided {
		endpoint, problem := smsNormalizeEndpoint(*body.Endpoint, a.cfg.SMSAllowLoopback, isAliyunDNSEndpointHost)
		if problem != "" {
			return nil, smsValidationError(problem, "body.endpoint")
		}
		patch.Endpoint = &endpoint
	}
	if body.RamAccountID != nil {
		ramAccountID := strings.TrimSpace(*body.RamAccountID)
		if ramAccountID == "" || !magpieUUIDPattern.MatchString(ramAccountID) {
			return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
		}
		acct, acctErr := a.ramAccounts().Get(ctx, ramAccountID)
		if acctErr != nil {
			if errors.Is(acctErr, errAliyunRAMNotFound) {
				return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
			}
			return nil, internalError(a.logger, "domains: load ram account for channel update", acctErr)
		}
		if acct.Status != aliyunRAMStatusActive {
			return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
		}
		next := acct.ID
		patch.RamAccountID = &next
	}
	updated, err := a.dns.UpdateChannel(ctx, current.ID, patch, domainActorFrom(ctx, snap))
	if err != nil {
		return nil, domainsMapStoreError(a, "update channel", err)
	}
	return &domainChannelOutput{CacheControl: "no-store", Body: struct {
		Channel dns.DomainChannel `json:"channel" doc:"域名通道（密钥只回掩码）"`
	}{Channel: updated}}, nil
}

func (a *api) domainChannelDelete(ctx context.Context, in *domainChannelIDInput) (*domainsOKOutput, error) {
	snap, apiErr := a.domainsManageAccess(ctx, domainsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "域名通道不存在")
	}
	if err := a.dns.DeleteChannel(ctx, in.ID, domainActorFrom(ctx, snap)); err != nil {
		return nil, domainsMapStoreError(a, "delete channel", err)
	}
	return &domainsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

func (a *api) domainChannelTest(ctx context.Context, in *domainChannelIDInput) (*domainChannelTestOutput, error) {
	snap, apiErr := a.domainsManageAccess(ctx, domainsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "域名通道不存在")
	}
	channel, err := a.dns.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, domainsMapStoreError(a, "load channel for test", err)
	}
	cfg, cfgErr := a.domainChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}
	provider, newErr := dns.New(channel.Provider)
	if newErr != nil {
		return nil, domainsMapStoreError(a, "channel provider", newErr)
	}
	testCtx, cancel := context.WithTimeout(ctx, domainTestTimeout)
	defer cancel()
	started := time.Now()
	checkErr := provider.Check(testCtx, cfg)
	checkedAt := time.Now().UTC()
	latency := checkedAt.Sub(started).Milliseconds()
	ok := checkErr == nil
	if recordErr := a.dns.RecordCheck(ctx, channel.ID, ok, checkedAt, latency, domainActorFrom(ctx, snap)); recordErr != nil {
		return nil, domainsMapStoreError(a, "record check", recordErr)
	}
	if checkErr != nil {
		var pe *dns.ErrProviderError
		if errors.As(checkErr, &pe) {
			a.logger.Warn("domains: channel check failed", "channel_id", channel.ID, "code", pe.Code)
		} else {
			a.logger.Warn("domains: channel check failed", "channel_id", channel.ID, "error", checkErr)
		}
		return nil, apierr.New(http.StatusBadGateway, apierr.CodeAliyunProvider,
			"域名通道连通性校验失败").
			WithHint("使用绑定账户凭据调用阿里云 AliDNS 探针未通过").
			WithAction("请核对 AccessKey 权限、endpoint 与域名托管状态后重试")
	}
	return &domainChannelTestOutput{CacheControl: "no-store", Body: struct {
		OK        bool      `json:"ok" doc:"凭据与连通性是否有效"`
		Provider  string    `json:"provider" doc:"适配器名称"`
		LatencyMs int64     `json:"latencyMs" doc:"耗时（毫秒）"`
		CheckedAt time.Time `json:"checkedAt" doc:"校验时间"`
	}{OK: true, Provider: "aliyun-dns", LatencyMs: latency, CheckedAt: checkedAt}}, nil
}

const (
	// scopedDomainScanPageSize is AliDNS's maximum DescribeDomains page size.
	scopedDomainScanPageSize = 100
	// scopedDomainScanMaxPages bounds a restricted account's full scan to 10
	// provider pages (1000 domains). When the cap is hit, total reflects the
	// filtered domains observed so far so items/total/pages stay consistent.
	scopedDomainScanMaxPages = 10
)

// listScopedDomains scans up to scopedDomainScanMaxPages provider pages with
// the max page size (single-channel scan cap: 1000 domains; when exceeded the
// result is truncated in upstream page order and total reflects the filtered
// domains observed so far), filters by the caller's subtree scopes and
// paginates the filtered set with the requested page/pageSize. Page/pageSize
// in the response describe the filtered result (total is the filtered count
// observed). Out-of-range pages return an empty slice without panicking; page
// overflow is guarded by comparing page-1 against the filtered count instead
// of multiplying first.
func listScopedDomains(ctx context.Context, provider dns.Provider, cfg dns.Config, keyword string, page, pageSize int, scopes []string) ([]dns.Domain, int, error) {
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	filtered := make([]dns.Domain, 0)
	for scanPage := 1; scanPage <= scopedDomainScanMaxPages; scanPage++ {
		batch, upstreamTotal, err := provider.ListDomains(ctx, dns.ListDomainsQuery{
			Keyword: keyword, Page: scanPage, PageSize: scopedDomainScanPageSize,
		}, cfg)
		if err != nil {
			return nil, 0, err
		}
		for _, item := range batch {
			if domainscope.MatchAny(scopes, item.DomainName) {
				filtered = append(filtered, item)
			}
		}
		if len(batch) < scopedDomainScanPageSize || scanPage*scopedDomainScanPageSize >= upstreamTotal {
			break
		}
	}
	if page > 1 && page-1 > len(filtered)/pageSize {
		return []dns.Domain{}, len(filtered), nil
	}
	start := (page - 1) * pageSize
	if start >= len(filtered) {
		return []dns.Domain{}, len(filtered), nil
	}
	end := start + pageSize
	if end > len(filtered) {
		end = len(filtered)
	}
	return filtered[start:end], len(filtered), nil
}

func (a *api) domainsList(ctx context.Context, in *domainsListInput) (*domainsListOutput, error) {
	snap, apiErr := a.domainsAccess(ctx, domainsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	keyword := strings.TrimSpace(in.Keyword)
	if validErr := domainKeywordValid(keyword, "query.keyword"); validErr != nil {
		return nil, validErr
	}
	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	scopeAccess, scopeErr := a.domainScopeGrants(ctx, snap, capDomainsRead)
	if scopeErr != nil {
		return nil, scopeErr
	}
	if !scopeAccess.Unrestricted && len(scopeAccess.Scopes) == 0 {
		// Restricted to an empty scope set: nothing can match. The capability
		// gate already passed, so this is only reachable if a direct grant
		// disappeared between checks; short-circuit empty without calling the
		// provider or requiring a channel.
		out := &domainsListOutput{CacheControl: "no-store"}
		out.Body.Items = []domainListItemDTO{}
		out.Body.Total = 0
		out.Body.Page = page
		out.Body.PageSize = pageSize
		return out, nil
	}
	channel, apiErr := a.resolveDomainChannel(ctx, in.ChannelID)
	if apiErr != nil {
		return nil, apiErr
	}
	cfg, cfgErr := a.domainChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}
	provider, newErr := dns.New(channel.Provider)
	if newErr != nil {
		return nil, domainsMapStoreError(a, "provider", newErr)
	}
	var domains []dns.Domain
	var total int
	if scopeAccess.Unrestricted {
		var listErr error
		domains, total, listErr = provider.ListDomains(ctx, dns.ListDomainsQuery{
			Keyword: keyword, Page: page, PageSize: pageSize,
		}, cfg)
		if listErr != nil {
			return nil, domainProviderError(listErr)
		}
	} else {
		var listErr error
		domains, total, listErr = listScopedDomains(ctx, provider, cfg, keyword, page, pageSize, scopeAccess.Scopes)
		if listErr != nil {
			return nil, domainProviderError(listErr)
		}
	}
	out := &domainsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]domainListItemDTO, 0, len(domains))
	for _, item := range domains {
		out.Body.Items = append(out.Body.Items, domainListItemDTO{
			DomainName: item.DomainName, DomainID: item.DomainID,
			ChannelID: channel.ID, ChannelName: channel.Name,
		})
	}
	out.Body.Total = total
	out.Body.Page = page
	out.Body.PageSize = pageSize
	return out, nil
}

func (a *api) domainRecordsList(ctx context.Context, in *domainRecordsListInput) (*domainRecordsListOutput, error) {
	snap, apiErr := a.domainsAccess(ctx, domainsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	domainName := strings.TrimSpace(in.DomainName)
	if domainName == "" || utf8.RuneCountInString(domainName) > 253 {
		return nil, smsValidationError("域名不能为空且不超过 253 字", "path.domainName")
	}
	if scopeErr := a.enforceDomainScope(ctx, snap, capDomainsRead, domainName, ""); scopeErr != nil {
		return nil, scopeErr
	}
	channel, apiErr := a.resolveDomainChannel(ctx, in.ChannelID)
	if apiErr != nil {
		return nil, apiErr
	}
	cfg, cfgErr := a.domainChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}
	provider, newErr := dns.New(channel.Provider)
	if newErr != nil {
		return nil, domainsMapStoreError(a, "provider", newErr)
	}
	rrKeyword := strings.TrimSpace(in.RRKeyword)
	typeKeyword := strings.TrimSpace(in.TypeKeyword)
	valueKeyword := strings.TrimSpace(in.ValueKeyword)
	for _, kw := range []struct{ value, field string }{
		{rrKeyword, "query.rrKeyword"}, {typeKeyword, "query.typeKeyword"}, {valueKeyword, "query.valueKeyword"},
	} {
		if validErr := domainKeywordValid(kw.value, kw.field); validErr != nil {
			return nil, validErr
		}
	}
	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	records, total, err := provider.ListRecords(ctx, dns.ListRecordsQuery{
		DomainName: domainName, RRKeyword: rrKeyword,
		TypeKeyword: typeKeyword, ValueKeyword: valueKeyword,
		Page: page, PageSize: pageSize,
	}, cfg)
	if err != nil {
		return nil, domainProviderError(err)
	}
	out := &domainRecordsListOutput{CacheControl: "no-store"}
	out.Body.Items = records
	if out.Body.Items == nil {
		out.Body.Items = []dns.Record{}
	}
	out.Body.Total = total
	out.Body.Page = page
	out.Body.PageSize = pageSize
	return out, nil
}

// domainRecordAudit writes the durable audit fact for an already-applied
// upstream DNS mutation. It retries once and ignores caller cancellation
// (context.WithoutCancel) so a dropped client connection cannot lose the only
// record of a remote DNS change.
func (a *api) domainRecordAudit(ctx context.Context, snap session.Snapshot, eventType, summary, recordID string, meta map[string]any) *apierr.Error {
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		if err := a.dns.Audit(auditCtx, domainActorFrom(auditCtx, snap), eventType, summary, recordID, meta); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return internalError(a.logger, "domains: audit "+eventType, lastErr)
}

func domainRecordFieldsValid(rr, recordType, value string) *apierr.Error {
	if strings.TrimSpace(rr) == "" || utf8.RuneCountInString(strings.TrimSpace(rr)) > 255 {
		return smsValidationError("rr 不能为空且不超过 255 字", "body.rr")
	}
	if strings.TrimSpace(recordType) == "" || len(strings.TrimSpace(recordType)) > 32 {
		return smsValidationError("type 不能为空", "body.type")
	}
	if strings.TrimSpace(value) == "" || utf8.RuneCountInString(strings.TrimSpace(value)) > 2048 {
		return smsValidationError("value 不能为空且不超过 2048 字", "body.value")
	}
	return nil
}

// domainRecordLineValid caps the line value forwarded upstream (the provider
// accepts line names like default/telecom/unicom; never send an unbounded blob).
func domainRecordLineValid(line string) *apierr.Error {
	if line != "" && utf8.RuneCountInString(line) > 64 {
		return smsValidationError("line 不能超过 64 字", "body.line")
	}
	return nil
}

// domainKeywordValid caps search keywords forwarded upstream as RPC params.
func domainKeywordValid(value, field string) *apierr.Error {
	if utf8.RuneCountInString(value) > 128 {
		return smsValidationError("关键字不能超过 128 字", field)
	}
	return nil
}

// domainRecordTTLValid enforces the AliDNS provider TTL range (600–86400).
// Only explicit client-supplied values are validated: an update that omits ttl
// keeps the existing record value, even for legacy rows below the range (the
// provider rejects those and the fixed error mapping surfaces it).
func domainRecordTTLValid(ttl int) *apierr.Error {
	if ttl < domainRecordMinTTL || ttl > domainRecordMaxTTL {
		return smsValidationError("ttl 须在 600–86400 秒", "body.ttl")
	}
	return nil
}

func (a *api) domainRecordCreate(ctx context.Context, in *domainRecordCreateInput) (*domainRecordOutput, error) {
	snap, apiErr := a.domainsAccess(ctx, domainsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	domainName := strings.TrimSpace(in.DomainName)
	if domainName == "" || utf8.RuneCountInString(domainName) > 253 {
		return nil, smsValidationError("域名不能为空且不超过 253 字", "path.domainName")
	}
	if scopeErr := a.enforceDomainScope(ctx, snap, capDomainsWrite, domainName, ""); scopeErr != nil {
		return nil, scopeErr
	}
	// Scope check precedes body-field validation: both are pure and read-only,
	// and keeping the scope gate first ensures a scoped caller learns about
	// out-of-scope domains before any upstream/provider work. No upstream
	// mutation happens until provider.CreateRecord below.
	body := in.Body
	if validErr := domainRecordFieldsValid(body.RR, body.Type, body.Value); validErr != nil {
		return nil, validErr
	}
	// Validate explicit ttl locally before channel/provider resolution or any
	// upstream call: an invalid ttl must always be 400 regardless of channel state.
	ttl := domainRecordDefaultTTL
	if body.TTL != nil {
		ttl = *body.TTL
		if validErr := domainRecordTTLValid(ttl); validErr != nil {
			return nil, validErr
		}
	}
	channel, apiErr := a.resolveDomainChannel(ctx, body.ChannelID)
	if apiErr != nil {
		return nil, apiErr
	}
	cfg, cfgErr := a.domainChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}
	provider, newErr := dns.New(channel.Provider)
	if newErr != nil {
		return nil, domainsMapStoreError(a, "provider", newErr)
	}
	priority := domainRecordDefaultPriority
	if body.Priority != nil {
		priority = *body.Priority
	}
	if priority < 0 || priority > 65535 {
		return nil, smsValidationError("priority 须在 0–65535", "body.priority")
	}
	line := strings.TrimSpace(body.Line)
	if validErr := domainRecordLineValid(line); validErr != nil {
		return nil, validErr
	}
	if line == "" {
		line = domainRecordDefaultLine
	}
	record, err := provider.CreateRecord(ctx, dns.CreateRecordInput{
		DomainName: domainName, RR: strings.TrimSpace(body.RR), Type: strings.TrimSpace(body.Type),
		Value: strings.TrimSpace(body.Value), TTL: ttl, Priority: priority, Line: line,
	}, cfg)
	if err != nil {
		return nil, domainProviderError(err)
	}
	if record.DomainName == "" {
		record.DomainName = domainName
	}
	if auditErr := a.domainRecordAudit(ctx, snap, "domain.record.create", "新增域名解析记录", record.RecordID, map[string]any{
		"domainName": domainName, "rr": record.RR, "type": record.Type, "channelId": channel.ID,
	}); auditErr != nil {
		return nil, auditErr
	}
	return &domainRecordOutput{CacheControl: "no-store", Body: struct {
		Record dns.Record `json:"record" doc:"解析记录"`
	}{Record: record}}, nil
}

func (a *api) domainRecordUpdate(ctx context.Context, in *domainRecordUpdateInput) (*domainRecordOutput, error) {
	snap, apiErr := a.domainsAccess(ctx, domainsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	recordID := strings.TrimSpace(in.RecordID)
	if recordID == "" || utf8.RuneCountInString(recordID) > 128 {
		return nil, smsValidationError("记录 id 不能为空", "path.recordId")
	}
	body := in.Body
	if validErr := domainRecordFieldsValid(body.RR, body.Type, body.Value); validErr != nil {
		return nil, validErr
	}
	// Validate explicit ttl locally before channel/provider resolution or the
	// upstream GetRecord call: invalid ttl is 400 regardless of channel state.
	if body.TTL != nil {
		if validErr := domainRecordTTLValid(*body.TTL); validErr != nil {
			return nil, validErr
		}
	}
	channel, apiErr := a.resolveDomainChannel(ctx, body.ChannelID)
	if apiErr != nil {
		return nil, apiErr
	}
	cfg, cfgErr := a.domainChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}
	provider, newErr := dns.New(channel.Provider)
	if newErr != nil {
		return nil, domainsMapStoreError(a, "provider", newErr)
	}
	// Read the current record first: its domainName feeds the audit meta and
	// omitted ttl/priority/line keep the existing values instead of resetting.
	// Note: this read-only provider lookup precedes the scope check because
	// the record's DomainName is not in the request; no upstream mutation
	// happens before enforceDomainScope passes.
	existing, getErr := provider.GetRecord(ctx, recordID, cfg)
	if getErr != nil {
		return nil, domainProviderError(getErr)
	}
	if scopeErr := a.enforceDomainScope(ctx, snap, capDomainsWrite, existing.DomainName, recordID); scopeErr != nil {
		return nil, scopeErr
	}
	ttl := domainRecordDefaultTTL
	if body.TTL != nil {
		ttl = *body.TTL
	} else if existing.TTL >= 1 {
		// Omitted ttl keeps the existing record value (including legacy rows
		// below 600: the provider decides and maps any rejection to fixed text).
		ttl = existing.TTL
	}
	priority := existing.Priority
	if body.Priority != nil {
		priority = *body.Priority
	}
	if priority < 0 || priority > 65535 {
		return nil, smsValidationError("priority 须在 0–65535", "body.priority")
	}
	line := strings.TrimSpace(body.Line)
	if validErr := domainRecordLineValid(line); validErr != nil {
		return nil, validErr
	}
	if line == "" {
		line = strings.TrimSpace(existing.Line)
		if line == "" {
			line = domainRecordDefaultLine
		}
	}
	record, err := provider.UpdateRecord(ctx, dns.UpdateRecordInput{
		RecordID: recordID, RR: strings.TrimSpace(body.RR), Type: strings.TrimSpace(body.Type),
		Value: strings.TrimSpace(body.Value), TTL: ttl, Priority: priority, Line: line,
	}, cfg)
	if err != nil {
		return nil, domainProviderError(err)
	}
	if record.DomainName == "" {
		record.DomainName = existing.DomainName
	}
	if auditErr := a.domainRecordAudit(ctx, snap, "domain.record.update", "更新域名解析记录", recordID, map[string]any{
		"domainName": existing.DomainName, "rr": record.RR, "type": record.Type, "channelId": channel.ID,
	}); auditErr != nil {
		return nil, auditErr
	}
	return &domainRecordOutput{CacheControl: "no-store", Body: struct {
		Record dns.Record `json:"record" doc:"解析记录"`
	}{Record: record}}, nil
}

func (a *api) domainRecordDelete(ctx context.Context, in *domainRecordDeleteInput) (*domainsOKOutput, error) {
	snap, apiErr := a.domainsAccess(ctx, domainsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	recordID := strings.TrimSpace(in.RecordID)
	if recordID == "" || utf8.RuneCountInString(recordID) > 128 {
		return nil, smsValidationError("记录 id 不能为空", "path.recordId")
	}
	channel, apiErr := a.resolveDomainChannel(ctx, in.ChannelID)
	if apiErr != nil {
		return nil, apiErr
	}
	cfg, cfgErr := a.domainChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}
	provider, newErr := dns.New(channel.Provider)
	if newErr != nil {
		return nil, domainsMapStoreError(a, "provider", newErr)
	}
	// Resolve the record's domainName/rr/type before it is deleted so the audit
	// trail names what was removed. This read-only lookup precedes the scope
	// check because the record's DomainName is not in the request; no upstream
	// mutation happens before enforceDomainScope passes.
	existing, getErr := provider.GetRecord(ctx, recordID, cfg)
	if getErr != nil {
		return nil, domainProviderError(getErr)
	}
	if scopeErr := a.enforceDomainScope(ctx, snap, capDomainsWrite, existing.DomainName, recordID); scopeErr != nil {
		return nil, scopeErr
	}
	if err := provider.DeleteRecord(ctx, recordID, cfg); err != nil {
		return nil, domainProviderError(err)
	}
	if auditErr := a.domainRecordAudit(ctx, snap, "domain.record.delete", "删除域名解析记录", recordID, map[string]any{
		"domainName": existing.DomainName, "rr": existing.RR, "type": existing.Type, "channelId": channel.ID,
	}); auditErr != nil {
		return nil, auditErr
	}
	return &domainsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}
