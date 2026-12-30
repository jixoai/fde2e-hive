// Hive 短信服务 HTTP 面：分组（频道）/成员/上游通道/签名/模板/发送/消息/用量。
//
// 权限模型（admin 直通）：
//   - 能力 `sms:read|send|write|admin` 为全局能力（sms:admin 可管全部分组）；
//   - `sms_group_members.role`（viewer/operator/manager）按分组授权：
//     viewer 只读 / operator 可发 / manager 可管本组模板、通道与成员；
//   - 机器令牌需同时带对应 scope（sms:read / sms:send / sms:write）。
//
// 边界：通道密钥、号码、正文、模板参数均 AES-256-GCM 加密落库（AAD 绑定行 id），
// 接口只回掩码；审计/日志不含明文；价格永不入 schema。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/netguard"
	"github.com/jixoai/fde2e-hive/server/internal/session"
	"github.com/jixoai/fde2e-hive/server/internal/sms"
)

func init() { registerAPISlice("sms", registerSMS) }

const (
	smsScopeRead  = "sms:read"
	smsScopeSend  = "sms:send"
	smsScopeWrite = "sms:write"
	smsScopeAdmin = "sms:admin"

	smsCapRead  = "sms:read"
	smsCapSend  = "sms:send"
	smsCapWrite = "sms:write"
	smsCapAdmin = "sms:admin"
)

// ---------------------------------------------------------------------------
// crypto / AAD
// ---------------------------------------------------------------------------

func smsMessageToAAD(messageID string) []byte {
	return []byte("sms-message/" + messageID + "/to")
}

func smsMessageBodyAAD(messageID string) []byte {
	return []byte("sms-message/" + messageID + "/body")
}

func smsMessageParamsAAD(messageID string) []byte {
	return []byte("sms-message/" + messageID + "/params")
}

func (a *api) smsSeal(plain string, aad []byte) ([]byte, *apierr.Error) {
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		a.logger.Error("sms: derive config key failed", "error", err)
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"服务端未配置配置加密密钥，无法保存短信凭据").
			WithAction("请联系管理员配置 AUTH_SECRET")
	}
	sealed, err := endpointcrypto.Encrypt(key, []byte(plain), aad)
	if err != nil {
		a.logger.Error("sms: encrypt credential failed", "error", err)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "短信凭据加密失败")
	}
	return sealed, nil
}

func (a *api) smsOpen(sealed []byte, aad []byte) (string, error) {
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

// ---------------------------------------------------------------------------
// validation / helpers
// ---------------------------------------------------------------------------

func smsValidationError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

func smsMapError(a *api, op string, err error) *apierr.Error {
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		return apiErr
	}
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "sms: invalid input: ")
	msg = strings.TrimPrefix(msg, "sms: conflict: ")
	switch {
	case errors.Is(err, sms.ErrNotFound):
		return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "资源不存在")
	case errors.Is(err, sms.ErrConflict):
		return apierr.New(http.StatusConflict, apierr.CodeConflict, msg)
	case errors.Is(err, sms.ErrInvalid):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+msg).
			WithDetails(apierr.Detail{Message: msg, Location: "body"})
	case errors.Is(err, sms.ErrUnsupportedProvider):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+msg)
	case errors.Is(err, sms.ErrNotConfigured):
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "短信通道尚未配置可用凭据").
			WithAction("请在短信服务中配置通道 AccessKey")
	default:
		return internalError(a.logger, "sms: "+op, err)
	}
}

func smsProviderError(code, message string) *apierr.Error {
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "上游拒绝请求"
	}
	// The upstream Code is mapped through a fixed whitelist (sms.aliyun.go)
	// before reaching this handler; never echo arbitrary upstream text.
	if known, ok := smsProviderPublicCode(code); ok {
		return apierr.New(http.StatusBadGateway, apierr.CodeSmsProvider, "短信上游调用失败："+msg).
			WithHint("上游错误码：" + known).
			WithAction("请检查通道凭据、签名/模板审核状态与额度后重试").
			WithDetails(apierr.Detail{Message: known, Location: "provider"})
	}
	return apierr.New(http.StatusBadGateway, apierr.CodeSmsProvider, "短信上游调用失败："+msg).
		WithAction("请检查通道凭据、签名/模板审核状态与额度后重试")
}

// smsProviderPublicCode reports whether an upstream provider code may be echoed
// in API error hints: only codes in the adapter's known mapping whitelist
// (sms.PublicProviderCode) are published. Unknown identifiers and the generic
// "provider_error" placeholder are omitted so unreviewed upstream text can
// never reach the response body.
func smsProviderPublicCode(code string) (string, bool) {
	return sms.PublicProviderCode(code)
}

func smsActorFrom(ctx context.Context, snap session.Snapshot) sms.Actor {
	meta := requestMetaFrom(ctx)
	id := snap.AccountID
	return sms.Actor{AccountID: &id, Name: snap.Account.Username, IP: meta.IP, UserAgent: meta.UserAgent}
}

// smsEndpointIsLoopback reports whether host is localhost or a loopback IP.
func smsEndpointIsLoopback(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// isAliyunServiceEndpointHost reports whether host belongs to the Aliyun
// official endpoint namespace of one service (e.g. dysmsapi.aliyuncs.com or
// dysmsapi.ap-southeast-1.aliyuncs.com for SMS, alidns.* for AliDNS).
func isAliyunServiceEndpointHost(host, prefix string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return strings.HasPrefix(h, prefix+".") && strings.HasSuffix(h, ".aliyuncs.com")
}

func isAliyunSMSEndpointHost(host string) bool {
	return isAliyunServiceEndpointHost(host, "dysmsapi")
}

func isAliyunDNSEndpointHost(host string) bool {
	return isAliyunServiceEndpointHost(host, "alidns")
}

// smsNormalizeEndpoint validates an operator-supplied provider endpoint. The
// default production policy requires https to the service's own Aliyun official
// host (e.g. dysmsapi.* for SMS, alidns.* for AliDNS) — never an arbitrary
// public host — because the bound RAM account's AccessKeyId and signed request
// payload (phone numbers / template params) travel to this host. A literal
// private or loopback IP is rejected at write time and again at dial time. Only
// when allowLoopback is on (HIVE_ENV=development) may loopback hosts use http,
// for local stubs/tests.
func smsNormalizeEndpoint(raw string, allowLoopback bool, allowHost func(host string) bool) (string, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", ""
	}
	if len(value) > 512 {
		return "", "通道地址过长"
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", "通道地址必须是合法的 https URL"
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "通道地址不能包含用户信息、查询串或片段"
	}
	host := parsed.Hostname()
	loopback := smsEndpointIsLoopback(host)
	if !loopback {
		if ip := net.ParseIP(host); ip != nil && !netguard.IsPublicIP(ip) {
			return "", "通道地址不能指向内网、回环或保留地址"
		}
		if allowHost == nil || !allowHost(host) {
			return "", "通道地址必须使用该服务的阿里云官方域名（*.aliyuncs.com）"
		}
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
	case "http":
		if !loopback {
			return "", "通道地址必须使用 https"
		}
		if !allowLoopback {
			return "", "通道地址必须使用 https（回环明文地址仅本地开发允许）"
		}
	default:
		return "", "通道地址必须使用 https"
	}
	if loopback && !allowLoopback {
		return "", "通道地址不能指向回环地址"
	}
	return strings.TrimRight(parsed.String(), "/"), ""
}

// smsProviderTransport builds the outbound transport for SMS provider calls.
// The endpoint is operator-supplied, so: no environment proxy (which could
// bypass dial checks), every non-loopback destination is checked after DNS
// resolution with netguard.DialControl (private/loopback/link-local refused),
// and in development loopback mode only loopback addresses are dialable.
func (a *api) smsProviderTransport(endpoint string) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	parsed, err := url.Parse(endpoint)
	host := ""
	if err == nil {
		host = parsed.Hostname()
	}
	loopbackAllowed := a.cfg.SMSAllowLoopback && smsEndpointIsLoopback(host)
	if loopbackAllowed {
		transport.DialContext = (&net.Dialer{
			Timeout: 10 * time.Second,
			Control: func(_, address string, _ syscall.RawConn) error {
				h, _, splitErr := net.SplitHostPort(address)
				if splitErr != nil {
					return splitErr
				}
				ip := net.ParseIP(h)
				if ip == nil || !ip.IsLoopback() {
					return fmt.Errorf("sms: refusing non-loopback address %s in dev mode", h)
				}
				return nil
			},
		}).DialContext
		return transport
	}
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, Control: netguard.DialControl}).DialContext
	return transport
}

func smsMaskAccessKeyID(ak string) string {
	ak = strings.TrimSpace(ak)
	if ak == "" {
		return ""
	}
	if len(ak) <= 8 {
		return "••••••••"
	}
	return ak[:4] + "••••" + ak[len(ak)-4:]
}

const (
	smsChannelDefaultEndpoint = "https://dysmsapi.aliyuncs.com/"
	smsChannelDefaultRegion   = "cn-hangzhou"
)

func smsChannelEndpointOrDefault(endpoint string) string {
	if strings.TrimSpace(endpoint) == "" {
		return smsChannelDefaultEndpoint
	}
	return endpoint
}

func smsChannelRegionOrDefault(region string) string {
	if strings.TrimSpace(region) == "" {
		return smsChannelDefaultRegion
	}
	return region
}

// smsChannelConfig builds the adapter runtime config from the channel's own
// region/endpoint plus the bound Aliyun RAM account: secrets are decrypted at
// call time from aliyun_ram_accounts (AAD bound to the account row); a disabled
// account is a 409, missing sealed credentials stay a 503. The transport is
// SSRF-guarded for custom endpoints.
func (a *api) smsChannelConfig(ctx context.Context, ch sms.Channel) (sms.Config, *apierr.Error) {
	acct, err := a.ramAccounts().Get(ctx, ch.RamAccountID)
	if err != nil {
		if errors.Is(err, errAliyunRAMNotFound) {
			return sms.Config{}, apierr.New(http.StatusConflict, apierr.CodeConflict,
				"绑定的阿里云 RAM 账户不存在").
				WithAction("请更新通道并绑定已启用的阿里云 RAM 账户")
		}
		return sms.Config{}, internalError(a.logger, "sms: load bound ram account", err)
	}
	if acct.Status != aliyunRAMStatusActive {
		return sms.Config{}, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"绑定的阿里云 RAM 账户已停用").
			WithAction("请启用该阿里云 RAM 账户或为通道改绑其它已启用的账户")
	}
	if len(acct.AccessKeyIDSealed) == 0 || len(acct.AccessKeySecretSld) == 0 {
		return sms.Config{}, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"该通道绑定的阿里云 RAM 账户尚未配置 AccessKey").
			WithAction("请先在阿里云 RAM 管理中更新账户并填写 AccessKeyId / AccessKeySecret")
	}
	accessKeyID, openErr := a.aliyunRAMOpen(acct.ID, "access-key-id", acct.AccessKeyIDSealed)
	if openErr != nil {
		a.logger.Error("sms: open ram account access key id failed", "error", openErr, "account_id", acct.ID)
		return sms.Config{}, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "阿里云 RAM 账户凭据无法解密")
	}
	accessKeySecret, openErr := a.aliyunRAMOpen(acct.ID, "access-key-secret", acct.AccessKeySecretSld)
	if openErr != nil {
		a.logger.Error("sms: open ram account access key secret failed", "error", openErr, "account_id", acct.ID)
		return sms.Config{}, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "阿里云 RAM 账户凭据无法解密")
	}
	if strings.TrimSpace(accessKeyID) == "" || strings.TrimSpace(accessKeySecret) == "" {
		return sms.Config{}, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"该通道绑定的阿里云 RAM 账户 AccessKey 不完整").
			WithAction("请先在阿里云 RAM 管理中更新账户并填写 AccessKeyId / AccessKeySecret")
	}
	endpoint := smsChannelEndpointOrDefault(ch.Endpoint)
	// Defense in depth: re-check the stored endpoint at call time too, so a
	// legacy row (written before the host allowlist existed) cannot send the
	// bound RAM credentials and signed payload to an arbitrary host.
	if normalized, problem := smsNormalizeEndpoint(endpoint, a.cfg.SMSAllowLoopback, isAliyunSMSEndpointHost); problem != "" || normalized == "" {
		return sms.Config{}, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"短信通道 endpoint 不在允许范围").
			WithAction("请将通道 endpoint 更新为阿里云官方域名（dysmsapi.*.aliyuncs.com）")
	}
	return sms.Config{
		RegionID:        smsChannelRegionOrDefault(ch.Region),
		Endpoint:        endpoint,
		AccessKeyID:     accessKeyID,
		AccessKeySecret: accessKeySecret,
		Transport:       a.smsProviderTransport(endpoint),
	}, nil
}

// ---------------------------------------------------------------------------
// access control
// ---------------------------------------------------------------------------

type smsAccess struct {
	snap  session.Snapshot
	admin bool
	held  map[string]bool
	roles map[string]string // groupID → viewer|operator|manager
}

func (acc smsAccess) hasGlobal(slug string) bool {
	if acc.admin {
		return true
	}
	if acc.held[slug] {
		return true
	}
	switch slug {
	case smsCapRead:
		// Any sms:* capability implies read-only visibility.
		return acc.held[smsCapSend] || acc.held[smsCapWrite] || acc.held[smsCapAdmin]
	case smsCapSend:
		// sms:admin is the global equivalent of a group manager (which may
		// send). sms:write ("编辑短信模板") does NOT imply sending.
		return acc.held[smsCapAdmin]
	case smsCapWrite:
		return acc.held[smsCapAdmin]
	}
	return false
}

func (acc smsAccess) globalRank() int {
	switch {
	case acc.admin || acc.held[smsCapAdmin]:
		return 4
	case acc.held[smsCapWrite]:
		return 3
	case acc.held[smsCapSend]:
		return 2
	case acc.held[smsCapRead]:
		return 1
	default:
		return 0
	}
}

func (acc smsAccess) roleRank(groupID string) int {
	if acc.admin || acc.held[smsCapAdmin] {
		return 4
	}
	return sms.MemberRoleRank(acc.roles[groupID])
}

// canReadGroup: any group role or global sms:read+.
func (acc smsAccess) canReadGroup(groupID string) bool {
	return acc.hasGlobal(smsCapRead) || sms.MemberRoleRank(acc.roles[groupID]) >= 1
}

// canSendGroup: group operator/manager or global sms:send+.
func (acc smsAccess) canSendGroup(groupID string) bool {
	if acc.hasGlobal(smsCapSend) {
		return true
	}
	return sms.MemberRoleRank(acc.roles[groupID]) >= 2
}

// canWriteContent: group manager or global sms:write+ (templates/signatures).
func (acc smsAccess) canWriteContent(groupID string) bool {
	if acc.hasGlobal(smsCapWrite) {
		return true
	}
	return sms.MemberRoleRank(acc.roles[groupID]) >= 3
}

// canManageGroup: group manager or global sms:admin (channels/members/group meta).
func (acc smsAccess) canManageGroup(groupID string) bool {
	if acc.admin || acc.held[smsCapAdmin] {
		return true
	}
	return acc.roles[groupID] == "manager"
}

// canAdminAllGroups: create/delete groups and manage every group.
func (acc smsAccess) canAdminAllGroups() bool {
	return acc.admin || acc.held[smsCapAdmin]
}

func (acc smsAccess) hasAnyAccess() bool {
	return acc.hasGlobal(smsCapRead) || len(acc.roles) > 0
}

// accessibleGroupIDs returns nil for full visibility (admin/global capability)
// or the restricted membership key list.
func (acc smsAccess) accessibleGroupIDs() []string {
	if acc.hasGlobal(smsCapRead) {
		return nil
	}
	out := make([]string, 0, len(acc.roles))
	for gid := range acc.roles {
		out = append(out, gid)
	}
	return out
}

func (a *api) smsAccessFor(ctx context.Context, scope string) (smsAccess, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return smsAccess{}, apiErr
	}
	if snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": "sms"})
		return smsAccess{}, smsForbidden("该功能仅对内部账号开放", "外部账号不可访问内部资源")
	}
	if scope != "" {
		if scopeErr := requireScope(ctx, scope); scopeErr != nil {
			return smsAccess{}, scopeErr
		}
	}
	acc := smsAccess{snap: snap, admin: isAdmin(snap)}
	if !acc.admin {
		held, capErr := a.effectiveCapabilities(ctx, snap)
		if capErr != nil {
			return smsAccess{}, capErr
		}
		acc.held = held
		roles, roleErr := a.sms.MemberRoles(ctx, snap.AccountID)
		if roleErr != nil {
			return smsAccess{}, internalError(a.logger, "sms: load member roles", roleErr)
		}
		acc.roles = roles
	}
	return acc, nil
}

func smsForbidden(message, hint string) *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, message).
		WithHint(hint).WithAction("请联系管理员为你的分组授权或开通短信能力")
}

func (a *api) smsRequireAnyAccess(ctx context.Context, scope string) (smsAccess, *apierr.Error) {
	acc, apiErr := a.smsAccessFor(ctx, scope)
	if apiErr != nil {
		return acc, apiErr
	}
	if !acc.hasAnyAccess() {
		return acc, smsForbidden("没有短信服务的访问权限", "账号未加入任何短信分组，也没有 sms:read 能力")
	}
	return acc, nil
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type smsGroupDTO struct {
	ID             string    `json:"id" doc:"分组 id"`
	Slug           string    `json:"slug" doc:"分组唯一标识"`
	Name           string    `json:"name" doc:"分组名称"`
	Description    string    `json:"description" doc:"分组描述"`
	Status         string    `json:"status" enum:"active,disabled" doc:"分组状态"`
	MemberCount    int       `json:"memberCount" doc:"成员数"`
	ChannelCount   int       `json:"channelCount" doc:"通道数"`
	SignatureCount int       `json:"signatureCount" doc:"签名数"`
	TemplateCount  int       `json:"templateCount" doc:"模板数"`
	MyRole         string    `json:"myRole" doc:"当前账号在该分组的分组成员角色（非成员为空串）"`
	CanSend        bool      `json:"canSend" doc:"当前账号是否可在此分组发送"`
	CanWrite       bool      `json:"canWrite" doc:"当前账号是否可编辑此分组模板/签名"`
	CanManage      bool      `json:"canManage" doc:"当前账号是否可管理此分组（成员/通道）"`
	CreatedAt      time.Time `json:"createdAt" doc:"创建时间"`
	UpdatedAt      time.Time `json:"updatedAt" doc:"更新时间"`
}

func smsGroupDTOSync(g sms.Group, acc smsAccess) smsGroupDTO {
	return smsGroupDTO{
		ID: g.ID, Slug: g.Slug, Name: g.Name, Description: g.Description, Status: g.Status,
		MemberCount: g.MemberCount, ChannelCount: g.ChannelCount, SignatureCount: g.SignatureCount,
		TemplateCount: g.TemplateCount, MyRole: acc.roles[g.ID],
		CanSend: acc.canSendGroup(g.ID), CanWrite: acc.canWriteContent(g.ID), CanManage: acc.canManageGroup(g.ID),
		CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt,
	}
}

type smsGroupListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []smsGroupDTO `json:"items" doc:"短信分组列表"`
		Total int           `json:"total" doc:"分组总数"`
	}
}

type smsGroupOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Group smsGroupDTO `json:"group" doc:"短信分组"`
	}
}

type smsGroupCreateInput struct {
	Body struct {
		Slug        string `json:"slug" doc:"分组标识（小写字母/数字/_/-，2–32）"`
		Name        string `json:"name" doc:"分组名称（1–64）"`
		Description string `json:"description,omitempty" doc:"描述（≤500）"`
	}
}

type smsGroupIDInput struct {
	ID string `path:"id" doc:"短信分组 id"`
}

type smsGroupUpdateInput struct {
	ID   string `path:"id" doc:"短信分组 id"`
	Body struct {
		Name        *string `json:"name,omitempty" doc:"新名称"`
		Description *string `json:"description,omitempty" doc:"新描述"`
		Status      *string `json:"status,omitempty" doc:"active 或 disabled"`
	}
}

type smsOKOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否成功"`
	}
}

type smsMemberListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []sms.Member `json:"items" doc:"分组成员列表"`
	}
}

type smsMemberSetInput struct {
	GroupID   string `path:"groupId" doc:"短信分组 id"`
	AccountID string `path:"accountId" doc:"账号 id"`
	Body      struct {
		Role string `json:"role" enum:"viewer,operator,manager" doc:"分组角色"`
	}
}

type smsMemberOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Member sms.Member `json:"member" doc:"分组成员"`
	}
}

type smsMemberIDInput struct {
	GroupID   string `path:"groupId" doc:"短信分组 id"`
	AccountID string `path:"accountId" doc:"账号 id"`
}

type smsChannelListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []sms.Channel `json:"items" doc:"通道列表（密钥只回掩码）"`
	}
}

type smsChannelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Channel sms.Channel `json:"channel" doc:"短信通道（密钥只回掩码）"`
	}
}

type smsChannelCreateInput struct {
	GroupID string `path:"groupId" doc:"短信分组 id"`
	Body    struct {
		Name         string            `json:"name" doc:"通道名称（1–64）"`
		Provider     string            `json:"provider,omitempty" doc:"上游适配器（缺省 aliyun）"`
		Region       string            `json:"region,omitempty" doc:"阿里云区域 id（缺省 cn-hangzhou，≤64 字）"`
		Endpoint     string            `json:"endpoint,omitempty" doc:"短信上游 endpoint（空＝默认 https://dysmsapi.aliyuncs.com/；生产仅允许 https 阿里云官方域名 dysmsapi.*.aliyuncs.com）"`
		RamAccountID string            `json:"ramAccountId" doc:"绑定的阿里云 RAM 账户 id（必填；账户必须存在且 status=active）"`
		Config       sms.ChannelConfig `json:"config,omitempty" doc:"公开配置（defaultSignName）"`
		Status       string            `json:"status,omitempty" enum:"draft,active,disabled" doc:"状态（缺省 draft）；启用要求绑定账户 active"`
		Priority     *int              `json:"priority,omitempty" doc:"优先级（0–10000，默认 100）"`
	}
}

type smsChannelUpdateInput struct {
	ID   string `path:"id" doc:"通道 id"`
	Body struct {
		Name         *string            `json:"name,omitempty" doc:"新名称"`
		Region       *string            `json:"region,omitempty" doc:"新区域（空串视为未提供、保持原值）"`
		Endpoint     *string            `json:"endpoint,omitempty" doc:"新 endpoint（空串视为未提供、保持原值；生产仅允许 https 阿里云官方域名 dysmsapi.*.aliyuncs.com）"`
		RamAccountID *string            `json:"ramAccountId,omitempty" doc:"改绑的阿里云 RAM 账户 id（须存在且 status=active）"`
		Config       *sms.ChannelConfig `json:"config,omitempty" doc:"公开配置（只更新提供的字段，其余保留）"`
		Status       *string            `json:"status,omitempty" enum:"draft,active,disabled" doc:"新状态；启用要求绑定账户 active"`
		Priority     *int               `json:"priority,omitempty" doc:"新优先级"`
	}
}

type smsChannelIDInput struct {
	ID string `path:"id" doc:"通道 id"`
}

type smsChannelTestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK        bool   `json:"ok" doc:"凭据与连通性是否有效"`
		Provider  string `json:"provider" doc:"适配器名称"`
		LatencyMs int64  `json:"latencyMs" doc:"耗时（毫秒）"`
	}
}

type smsSignatureListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []sms.Signature `json:"items" doc:"签名列表"`
	}
}

type smsSignatureOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Signature sms.Signature `json:"signature" doc:"短信签名"`
	}
}

type smsSignatureCreateInput struct {
	GroupID string `path:"groupId" doc:"短信分组 id"`
	Body    struct {
		Name     string `json:"name" doc:"签名名称（2–25）"`
		Provider string `json:"provider,omitempty" doc:"上游（缺省 aliyun）"`
		Notes    string `json:"notes,omitempty" doc:"备注（≤500）"`
	}
}

type smsSignatureIDInput struct {
	ID string `path:"id" doc:"签名 id"`
}

type smsSignatureUpdateInput struct {
	ID   string `path:"id" doc:"签名 id"`
	Body struct {
		Name   *string `json:"name,omitempty" doc:"新名称"`
		Status *string `json:"status,omitempty" enum:"draft,submitted,approved,rejected,disabled" doc:"新状态"`
		Notes  *string `json:"notes,omitempty" doc:"新备注"`
	}
}

type smsTemplateListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []sms.Template `json:"items" doc:"模板列表"`
	}
}

type smsTemplateListInput struct {
	GroupID  string `path:"groupId" doc:"短信分组 id"`
	Category string `query:"category" doc:"分类过滤：otp|notification|marketing"`
	Status   string `query:"status" doc:"状态过滤：draft|submitted|approved|rejected|disabled"`
}

type smsTemplateOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Template sms.Template `json:"template" doc:"短信模板"`
	}
}

type smsTemplateSubmitOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Template sms.Template `json:"template" doc:"短信模板"`
		Note     string       `json:"note,omitempty" doc:"提交提示（如推广短信仅企业认证账号可申请）"`
	}
}

type smsTemplateIDInput struct {
	ID string `path:"id" doc:"模板 id"`
}

type smsTemplateCreateInput struct {
	GroupID string `path:"groupId" doc:"短信分组 id"`
	Body    struct {
		Name         string             `json:"name" doc:"模板名称（1–64）"`
		Description  string             `json:"description,omitempty" doc:"描述（≤500）"`
		Category     string             `json:"category,omitempty" enum:"otp,notification,marketing" doc:"分类（缺省 notification）"`
		Content      string             `json:"content" doc:"模板内容（{{var}} 方言，≤500）"`
		Variables    []sms.VariableSpec `json:"variables,omitempty" doc:"变量元数据（缺省由内容推导）"`
		ProviderRefs sms.ProviderRefs   `json:"providerRefs,omitempty" doc:"厂商映射（如 aliyun.templateCode）"`
	}
}

type smsTemplateUpdateInput struct {
	ID   string `path:"id" doc:"模板 id"`
	Body struct {
		Name         *string             `json:"name,omitempty" doc:"新名称"`
		Description  *string             `json:"description,omitempty" doc:"新描述"`
		Category     *string             `json:"category,omitempty" enum:"otp,notification,marketing" doc:"新分类"`
		Content      *string             `json:"content,omitempty" doc:"新内容（改动会递增 version 并重置为 draft）"`
		Variables    *[]sms.VariableSpec `json:"variables,omitempty" doc:"新变量元数据"`
		ProviderRefs *sms.ProviderRefs   `json:"providerRefs,omitempty" doc:"新厂商映射"`
	}
}

type smsTemplateApproveInput struct {
	ID   string `path:"id" doc:"模板 id"`
	Body struct {
		ProviderRefs sms.ProviderRefs `json:"providerRefs,omitempty" doc:"厂商映射（须含 aliyun.templateCode）"`
	}
}

type smsSignatureSubmitInput struct {
	ID   string `path:"id" doc:"签名 id"`
	Body struct {
		QualificationID int     `json:"qualificationId" minimum:"1" doc:"阿里云资质 id（正整数，必填）"`
		SignSource      int     `json:"signSource" minimum:"0" maximum:"5" doc:"签名来源（0–5，必填）"`
		SignType        *int    `json:"signType,omitempty" minimum:"0" maximum:"1" doc:"签名类型（0 验证码 / 1 通用，可选）"`
		Remark          *string `json:"remark,omitempty" maxLength:"200" doc:"备注（≤200，可选；rejected 重提时可修改后由 UpdateSmsSign 送审）"`
	}
}

type smsSignatureSyncOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Signature sms.Signature `json:"signature" doc:"同步后的短信签名"`
		Changed   bool          `json:"changed" doc:"本次是否改变了状态"`
	}
}

type smsTemplateSubmitInput struct {
	ID   string `path:"id" doc:"模板 id"`
	Body struct {
		SignName     *string `json:"signName,omitempty" maxLength:"25" doc:"关联的已审核签名名称（缺省按 providerRefs.aliyun.signName → 通道默认签名 → 分组最早 approved 签名解析）"`
		Remark       *string `json:"remark,omitempty" maxLength:"200" doc:"备注（≤200，可选）"`
		TemplateRule *string `json:"templateRule,omitempty" doc:"变量规则 JSON 字符串（缺省自动生成）"`
	}
}

type smsTemplateSyncOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Template sms.Template `json:"template" doc:"同步后的短信模板"`
		Changed  bool         `json:"changed" doc:"本次是否改变了状态"`
	}
}

type smsSendInput struct {
	Body struct {
		GroupID       string            `json:"groupId" doc:"短信分组 id"`
		TemplateID    string            `json:"templateId" doc:"已审核模板 id"`
		SignatureID   string            `json:"signatureId,omitempty" doc:"已审核签名 id（可选）"`
		SignatureName string            `json:"signatureName,omitempty" doc:"已审核签名名称（可选）"`
		To            string            `json:"to" doc:"接收号码（+86/11 位或 E.164）"`
		Params        map[string]string `json:"params,omitempty" doc:"模板变量取值"`
		RequestID     string            `json:"requestId,omitempty" doc:"幂等请求 id（同分组内唯一）"`
		ChannelID     string            `json:"channelId,omitempty" doc:"指定通道 id（缺省按优先级选启用通道）"`
	}
}

type smsSendOutput struct {
	CacheControl string `header:"Cache-Control"`
	Status       int
	Body         struct {
		Message   sms.Message `json:"message" doc:"发送记录（失败消息也落库）"`
		Duplicate bool        `json:"duplicate" doc:"true＝同一 requestId 重放返回既有消息"`
	}
}

type smsMessageListInput struct {
	GroupID   string `query:"groupId" doc:"分组 id 过滤"`
	Status    string `query:"status" doc:"状态过滤：sent|delivered|failed|delivery_failed；failed 同时包含 failed 与 delivery_failed（与 KPI/用量的失败口径一致）"`
	RequestID string `query:"requestId" doc:"requestId 过滤"`
	Page      int    `query:"page" default:"1"`
	PageSize  int    `query:"pageSize" default:"20"`
}

type smsMessageListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items    []sms.Message `json:"items" doc:"发送记录列表（号码/正文只回掩码）"`
		Total    int           `json:"total" doc:"匹配总数"`
		Page     int           `json:"page" doc:"页码"`
		PageSize int           `json:"pageSize" doc:"每页数量"`
	}
}

type smsMessageOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Message sms.Message `json:"message" doc:"发送记录（含尝试记录）"`
	}
}

type smsMessageSyncOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Message sms.Message `json:"message" doc:"同步后的发送记录"`
		Synced  bool        `json:"synced" doc:"上游是否返回了状态"`
		Changed bool        `json:"changed" doc:"本次是否改变了状态"`
	}
}

type smsUsageInput struct {
	GroupID string `query:"groupId" doc:"分组 id 过滤"`
	From    string `query:"from" doc:"开始时间（RFC3339）"`
	To      string `query:"to" doc:"结束时间（RFC3339，不含）"`
	Bucket  string `query:"bucket" doc:"时间桶粒度（仅支持 day）；day 时返回按 UTC 日分桶序列 series"`
}

type smsUsageOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Summary sms.UsageSummary     `json:"summary" doc:"用量汇总（仅条数与分段，不含价格）"`
		Items   []sms.UsageBreakdown `json:"items" doc:"按 provider/group/outcome 分组明细"`
		Series  []sms.UsageDayBucket `json:"series,omitempty" doc:"bucket=day 时返回的按 UTC 日分桶序列（空桶省略，升序；求和等于 summary）"`
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerSMS(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-groups-list",
		Method:      http.MethodGet,
		Path:        "/api/sms/groups",
		Summary:     "列出短信分组（频道）",
		Description: "admin 或全局 sms:* 能力可见全部分组；其余仅见所属分组成员关系。",
		Tags:        []string{"sms"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.smsGroupsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "sms-groups-create",
		Method:        http.MethodPost,
		Path:          "/api/sms/groups",
		Summary:       "创建短信分组（频道）",
		Description:   "需要 admin 或 sms:admin 能力；写入 sms.group.create 审计。",
		Tags:          []string{"sms"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, a.smsGroupCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-groups-get",
		Method:      http.MethodGet,
		Path:        "/api/sms/groups/{id}",
		Summary:     "读取短信分组详情",
		Description: "需要该分组的读权限。",
		Tags:        []string{"sms"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsGroupGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-groups-update",
		Method:      http.MethodPatch,
		Path:        "/api/sms/groups/{id}",
		Summary:     "更新短信分组",
		Description: "需要分组 manager、全局 sms:admin 或 admin；写入 sms.group.update 审计。",
		Tags:        []string{"sms"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.smsGroupUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-groups-delete",
		Method:      http.MethodDelete,
		Path:        "/api/sms/groups/{id}",
		Summary:     "删除短信分组",
		Description: "需要 admin 或 sms:admin；级联删除组内通道/签名/模板/消息与成员，操作不可恢复。",
		Tags:        []string{"sms"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsGroupDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-members-list",
		Method:      http.MethodGet,
		Path:        "/api/sms/groups/{id}/members",
		Summary:     "列出分组成员",
		Description: "需要分组 manager、sms:admin 或 admin。",
		Tags:        []string{"sms", "members"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsMembersList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-members-set",
		Method:      http.MethodPut,
		Path:        "/api/sms/groups/{groupId}/members/{accountId}",
		Summary:     "设置分组成员角色",
		Description: "需要分组 manager、sms:admin 或 admin；role ∈ viewer|operator|manager；写 sms.member.set 审计。",
		Tags:        []string{"sms", "members"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.smsMemberSet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-members-remove",
		Method:      http.MethodDelete,
		Path:        "/api/sms/groups/{groupId}/members/{accountId}",
		Summary:     "移除分组成员",
		Description: "需要分组 manager、sms:admin 或 admin；写 sms.member.remove 审计。",
		Tags:        []string{"sms", "members"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsMemberRemove)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-channels-list",
		Method:      http.MethodGet,
		Path:        "/api/sms/groups/{id}/channels",
		Summary:     "列出分组上游通道",
		Description: "需要分组读权限；密钥只回是否配置与掩码。",
		Tags:        []string{"sms", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsChannelsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "sms-channels-create",
		Method:        http.MethodPost,
		Path:          "/api/sms/groups/{groupId}/channels",
		Summary:       "创建上游通道",
		Description:   "需要分组 manager、sms:admin 或 admin；绑定一个已启用的阿里云 RAM 账户（AccessKey 由账户托管），通道自带 region/endpoint（缺省 cn-hangzhou / https://dysmsapi.aliyuncs.com/；生产仅允许 https 阿里云官方域名 dysmsapi.*.aliyuncs.com，回环/内网/其他公网域名写入即拒）。",
		Tags:          []string{"sms", "channels"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
	}, a.smsChannelCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-ram-accounts-list",
		Method:      http.MethodGet,
		Path:        "/api/sms/ram-accounts",
		Summary:     "列出可绑定的阿里云 RAM 账户选项",
		Description: "创建/编辑短信通道时选择绑定账户的下拉选项：需要 sms:read 作用域且为 admin、持有 sms:admin 或任一短信分组 manager。只返回 id/名称/描述/掩码/状态，不含 endpoint 与密钥明文。",
		Tags:        []string{"sms", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.smsRamAccountsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-channels-get",
		Method:      http.MethodGet,
		Path:        "/api/sms/channels/{id}",
		Summary:     "读取通道详情",
		Description: "需要该通道所属分组的读权限。",
		Tags:        []string{"sms", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsChannelGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-channels-update",
		Method:      http.MethodPut,
		Path:        "/api/sms/channels/{id}",
		Summary:     "更新上游通道",
		Description: "需要分组 manager、sms:admin 或 admin；可改绑 ramAccountId（须存在且 active）、修改 region/endpoint（空串视为未提供、保持原值；生产 endpoint 仅允许 https 阿里云官方域名 dysmsapi.*.aliyuncs.com；仅提交空串等未提供字段的 PATCH 返回 400 E_VALIDATION）；启用通道要求绑定账户 active。",
		Tags:        []string{"sms", "channels"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.smsChannelUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-channels-delete",
		Method:      http.MethodDelete,
		Path:        "/api/sms/channels/{id}",
		Summary:     "删除上游通道",
		Description: "需要分组 manager、sms:admin 或 admin。",
		Tags:        []string{"sms", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsChannelDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-channels-test",
		Method:      http.MethodPost,
		Path:        "/api/sms/channels/{id}/test",
		Summary:     "测试通道凭据连通性",
		Description: "使用绑定阿里云 RAM 账户的凭据与通道自身 region/endpoint 调用阿里云 QuerySmsSignList 验证连通与鉴权（POST 签名）；绑定账户已停用返回 409 E_CONFLICT。",
		Tags:        []string{"sms", "channels"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 502, 503},
	}, a.smsChannelTest)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-signatures-list",
		Method:      http.MethodGet,
		Path:        "/api/sms/groups/{id}/signatures",
		Summary:     "列出分组短信签名",
		Description: "需要分组读权限。",
		Tags:        []string{"sms", "signatures"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsSignaturesList)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "sms-signatures-create",
		Method:        http.MethodPost,
		Path:          "/api/sms/groups/{groupId}/signatures",
		Summary:       "创建短信签名登记",
		Description:   "需要分组 manager、sms:write+ 或 admin；签名审核在厂商控制台完成，此处登记状态与映射。",
		Tags:          []string{"sms", "signatures"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
	}, a.smsSignatureCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-signatures-update",
		Method:      http.MethodPut,
		Path:        "/api/sms/signatures/{id}",
		Summary:     "更新短信签名",
		Description: "需要分组 manager、sms:write+ 或 admin；status 反映厂商审核结果。仅 draft 签名可改名（submitted/rejected/approved/disabled 已绑定上游 SignName，改名返回 409「审核中或已通过的签名不能改名」）。",
		Tags:        []string{"sms", "signatures"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.smsSignatureUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-signatures-delete",
		Method:      http.MethodDelete,
		Path:        "/api/sms/signatures/{id}",
		Summary:     "删除短信签名",
		Description: "需要分组 manager、sms:write+ 或 admin。",
		Tags:        []string{"sms", "signatures"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsSignatureDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-signatures-submit",
		Method:      http.MethodPost,
		Path:        "/api/sms/signatures/{id}/submit",
		Summary:     "提交短信签名审核",
		Description: "需要分组 manager、sms:write+ 或 admin；用分组 active 通道绑定的 RAM 凭据调用阿里云 CreateSmsSign（SignName/SignSource/QualificationId/SignType/Remark）；rejected 签名重提走 UpdateSmsSign（同名 Create 会被上游判重），body 可带更新后的 Remark。签名名须 2–18 字且不含【】()[] 或空格（阿里云签名规范，提交前预检）。仅 draft/rejected 签名可提交；成功后状态置 submitted 并写 sms.signature.submit 审计（上游已接受后的本地落库/审计脱离请求取消并重试一次，客户端断开不会丢失）。分组停用/无 active 通道 409、绑定账户停用 409、缺凭据 503、上游失败 502 E_SMS_PROVIDER 固定文案（不回显上游原文）。",
		Tags:        []string{"sms", "signatures"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 422, 500, 502, 503},
	}, a.smsSignatureSubmit)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-signatures-sync",
		Method:      http.MethodPost,
		Path:        "/api/sms/signatures/{id}/sync",
		Summary:     "同步短信签名审核状态",
		Description: "需要分组 manager、sms:write+ 或 admin；仅 submitted/approved/rejected/disabled 签名可同步（draft 返回 409「签名未提交审核，无法同步审核状态」）；调用阿里云 GetSmsSign 并按 0→submitted、1→approved、2→rejected、10→disabled 映射更新本地状态。sync 以上游审核状态为准，可覆盖本地 approved（含降级为 rejected/disabled/submitted），降级后发送门拒绝直到重新 approved；上游仍为 approved 时保持。写 sms.signature.sync 审计（仅状态变化时），上游已接受后的本地落库/审计脱离请求取消并重试一次。上游拒绝原因原文不落库不回显。",
		Tags:        []string{"sms", "signatures"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 502, 503},
	}, a.smsSignatureSync)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-templates-list",
		Method:      http.MethodGet,
		Path:        "/api/sms/groups/{groupId}/templates",
		Summary:     "列出分组短信模板",
		Description: "需要分组读权限；可按 category/status 过滤。",
		Tags:        []string{"sms", "templates"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsTemplatesList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-templates-get",
		Method:      http.MethodGet,
		Path:        "/api/sms/templates/{id}",
		Summary:     "读取短信模板详情",
		Description: "需要模板所属分组的读权限。",
		Tags:        []string{"sms", "templates"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsTemplateGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "sms-templates-create",
		Method:        http.MethodPost,
		Path:          "/api/sms/groups/{groupId}/templates",
		Summary:       "创建短信模板",
		Description:   "沿用 {{var}} 标准方言校验；新模板为 draft，内容改动递增 version 并重置 draft。",
		Tags:          []string{"sms", "templates"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
	}, a.smsTemplateCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-templates-update",
		Method:      http.MethodPut,
		Path:        "/api/sms/templates/{id}",
		Summary:     "更新短信模板",
		Description: "内容/分类/变量变化会递增 version 并重置为 draft（需重新审核）。",
		Tags:        []string{"sms", "templates"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.smsTemplateUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-templates-approve",
		Method:      http.MethodPost,
		Path:        "/api/sms/templates/{id}/approve",
		Summary:     "审核通过短信模板",
		Description: "标记模板为 approved 并合并厂商映射（必须提供 providerRefs.aliyun.templateCode）；审核通过后方可发送。",
		Tags:        []string{"sms", "templates"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.smsTemplateApprove)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-templates-delete",
		Method:      http.MethodDelete,
		Path:        "/api/sms/templates/{id}",
		Summary:     "删除短信模板",
		Description: "需要分组 manager、sms:write+ 或 admin。",
		Tags:        []string{"sms", "templates"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsTemplateDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-templates-submit",
		Method:      http.MethodPost,
		Path:        "/api/sms/templates/{id}/submit",
		Summary:     "提交短信模板审核",
		Description: "需要分组 manager、sms:write+ 或 admin；调用阿里云 CreateSmsTemplate；rejected 模板重提走 UpdateSmsTemplate（带已存的 providerRefs.aliyun.templateCode；被拒绝模板缺 templateCode 返回 409，需新建模板）。内容 {{var}} 转 ${var} 并剥离匹配关联签名的开头【签名】前缀（内容含【】或 ${ 等非 Hive 方言写法返回 400），按 category 映射 TemplateType（otp=0/notification=1/marketing=2；推广短信（marketing）仅企业认证账号可申请），生成或接受 templateRule；模板名须 ≤30 字、关联签名须为该分组已 approved 签名（body.signName → providerRefs.aliyun.signName → 通道默认签名 → 分组最早 approved 签名）；响应 note 字段对 marketing 模板给出企业认证提示。仅 draft/rejected 模板可提交；成功后保存 providerRefs.aliyun.templateCode 与 signName、状态置 submitted 并写 sms.template.submit 审计（上游已接受后的本地落库/审计脱离请求取消并重试一次）。内容编辑会清空旧 templateCode 并重置 draft。分组停用/无 active 通道 409、绑定账户停用 409、缺凭据 503、上游失败 502 E_SMS_PROVIDER 固定文案。",
		Tags:        []string{"sms", "templates"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 422, 500, 502, 503},
	}, a.smsTemplateSubmit)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-templates-sync",
		Method:      http.MethodPost,
		Path:        "/api/sms/templates/{id}/sync",
		Summary:     "同步短信模板审核状态",
		Description: "需要分组 manager、sms:write+ 或 admin；仅 submitted/approved/rejected/disabled 模板可同步（draft 返回 409「模板未提交审核，无法同步审核状态」），且要求模板已有 providerRefs.aliyun.templateCode（否则 409）。调用阿里云 GetSmsTemplate 并按 0→submitted、1→approved、2→rejected、10→disabled 映射更新本地状态；sync 以上游审核状态为准，可覆盖本地 approved（含降级为 rejected/disabled/submitted），降级后发送门拒绝直到重新 approved。写 sms.template.sync 审计（仅状态变化时），上游已接受后的本地落库/审计脱离请求取消并重试一次。上游拒绝原因原文不落库不回显。",
		Tags:        []string{"sms", "templates"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 502, 503},
	}, a.smsTemplateSync)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-send",
		Method:      http.MethodPost,
		Path:        "/api/sms/send",
		Summary:     "通过已审核模板发送短信",
		Description: "校验号码/模板/签名/通道后调用上游适配器；同一分组 requestId 幂等；失败也会落库并返回 502 E_SMS_PROVIDER。",
		Tags:        []string{"sms"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 502, 503},
	}, a.smsSend)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-messages-list",
		Method:      http.MethodGet,
		Path:        "/api/sms/messages",
		Summary:     "列出短信发送记录",
		Description: "仅返回可访问分组的记录；号码/正文只回掩码。",
		Tags:        []string{"sms", "messages"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.smsMessagesList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-messages-get",
		Method:      http.MethodGet,
		Path:        "/api/sms/messages/{id}",
		Summary:     "读取短信发送记录详情",
		Description: "含尝试记录；号码/正文只回掩码。",
		Tags:        []string{"sms", "messages"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.smsMessageGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-messages-sync",
		Method:      http.MethodPost,
		Path:        "/api/sms/messages/{id}/sync",
		Summary:     "同步短信送达状态",
		Description: "调用上游 QuerySendDetails 同步 delivered/delivery_failed 并追加计量事件。",
		Tags:        []string{"sms", "messages"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 502, 503},
	}, a.smsMessageSync)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "sms-usage",
		Method:      http.MethodGet,
		Path:        "/api/sms/usage",
		Summary:     "短信用量汇总",
		Description: "append-only 计量事件汇总（条数/分段/结果），不含价格字段；bucket=day 时附按 UTC 日分桶序列 series（空桶省略，求和等于 summary）。",
		Tags:        []string{"sms", "usage"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.smsUsage)
}

// ---------------------------------------------------------------------------
// group handlers
// ---------------------------------------------------------------------------

func (a *api) smsGroupsList(ctx context.Context, _ *struct{}) (*smsGroupListOutput, error) {
	acc, apiErr := a.smsRequireAnyAccess(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	var accountFilter *string
	if !acc.hasGlobal(smsCapRead) {
		id := acc.snap.AccountID
		accountFilter = &id
	}
	groups, err := a.sms.ListGroups(ctx, accountFilter)
	if err != nil {
		return nil, smsMapError(a, "list groups", err)
	}
	out := &smsGroupListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]smsGroupDTO, 0, len(groups))
	for _, g := range groups {
		out.Body.Items = append(out.Body.Items, smsGroupDTOSync(g, acc))
	}
	out.Body.Total = len(out.Body.Items)
	return out, nil
}

func (a *api) smsGroupCreate(ctx context.Context, in *smsGroupCreateInput) (*smsGroupOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !acc.canAdminAllGroups() {
		return nil, smsForbidden("创建短信分组需要 sms:admin 能力", "当前账号没有 sms:admin 能力")
	}
	group, err := a.sms.CreateGroup(ctx, sms.GroupInput{
		Slug: in.Body.Slug, Name: in.Body.Name, Description: in.Body.Description,
	}, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "create group", err)
	}
	return &smsGroupOutput{CacheControl: "no-store", Body: struct {
		Group smsGroupDTO `json:"group" doc:"短信分组"`
	}{Group: smsGroupDTOSync(group, acc)}}, nil
}

func (a *api) smsGroupGet(ctx context.Context, in *smsGroupIDInput) (*smsGroupOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	group, err := a.sms.GetGroup(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get group", err)
	}
	if !acc.canReadGroup(group.ID) {
		return nil, smsForbidden("没有该短信分组的访问权限", "请让管理员把你加入该分组")
	}
	return &smsGroupOutput{CacheControl: "no-store", Body: struct {
		Group smsGroupDTO `json:"group" doc:"短信分组"`
	}{Group: smsGroupDTOSync(group, acc)}}, nil
}

func (a *api) smsGroupUpdate(ctx context.Context, in *smsGroupUpdateInput) (*smsGroupOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	group, err := a.sms.GetGroup(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get group", err)
	}
	if !acc.canManageGroup(group.ID) {
		return nil, smsForbidden("管理该短信分组需要分组 manager 或 sms:admin 能力", "当前账号不是该分组 manager")
	}
	updated, err := a.sms.UpdateGroup(ctx, group.ID, sms.GroupPatch{
		Name: in.Body.Name, Description: in.Body.Description, Status: in.Body.Status,
	}, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "update group", err)
	}
	return &smsGroupOutput{CacheControl: "no-store", Body: struct {
		Group smsGroupDTO `json:"group" doc:"短信分组"`
	}{Group: smsGroupDTOSync(updated, acc)}}, nil
}

func (a *api) smsGroupDelete(ctx context.Context, in *smsGroupIDInput) (*smsOKOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !acc.canAdminAllGroups() {
		return nil, smsForbidden("删除短信分组需要 sms:admin 能力", "当前账号没有 sms:admin 能力")
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	if err := a.sms.DeleteGroup(ctx, in.ID, smsActorFrom(ctx, acc.snap)); err != nil {
		return nil, smsMapError(a, "delete group", err)
	}
	return &smsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

// ---------------------------------------------------------------------------
// member handlers
// ---------------------------------------------------------------------------

func (a *api) smsManagerGroup(ctx context.Context, groupID string, scope string) (smsAccess, sms.Group, *apierr.Error) {
	acc, apiErr := a.smsAccessFor(ctx, scope)
	if apiErr != nil {
		return acc, sms.Group{}, apiErr
	}
	if !magpieUUIDPattern.MatchString(groupID) {
		return acc, sms.Group{}, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	group, err := a.sms.GetGroup(ctx, groupID)
	if err != nil {
		return acc, sms.Group{}, smsMapError(a, "get group", err)
	}
	if !acc.canManageGroup(group.ID) {
		return acc, sms.Group{}, smsForbidden("管理该短信分组需要分组 manager 或 sms:admin 能力", "当前账号不是该分组 manager")
	}
	return acc, group, nil
}

// smsWritableGroup loads a group for content writes (templates/signatures):
// allowed for group managers and for global sms:write+ holders (even without
// group membership), matching canWriteContent.
func (a *api) smsWritableGroup(ctx context.Context, groupID string, scope string) (smsAccess, sms.Group, *apierr.Error) {
	acc, apiErr := a.smsAccessFor(ctx, scope)
	if apiErr != nil {
		return acc, sms.Group{}, apiErr
	}
	if !magpieUUIDPattern.MatchString(groupID) {
		return acc, sms.Group{}, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	group, err := a.sms.GetGroup(ctx, groupID)
	if err != nil {
		return acc, sms.Group{}, smsMapError(a, "get group", err)
	}
	if !acc.canWriteContent(group.ID) {
		return acc, sms.Group{}, smsForbidden("编辑该分组模板/签名需要分组 manager 或 sms:write 能力", "当前账号没有写入权限")
	}
	return acc, group, nil
}

func (a *api) smsMembersList(ctx context.Context, in *smsGroupIDInput) (*smsMemberListOutput, error) {
	_, group, apiErr := a.smsManagerGroup(ctx, in.ID, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	members, err := a.sms.ListMembers(ctx, group.ID)
	if err != nil {
		return nil, smsMapError(a, "list members", err)
	}
	out := &smsMemberListOutput{CacheControl: "no-store"}
	out.Body.Items = members
	if out.Body.Items == nil {
		out.Body.Items = []sms.Member{}
	}
	return out, nil
}

func (a *api) smsMemberSet(ctx context.Context, in *smsMemberSetInput) (*smsMemberOutput, error) {
	acc, group, apiErr := a.smsManagerGroup(ctx, in.GroupID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.AccountID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
	}
	member, err := a.sms.SetMember(ctx, group.ID, in.AccountID, in.Body.Role, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "set member", err)
	}
	return &smsMemberOutput{CacheControl: "no-store", Body: struct {
		Member sms.Member `json:"member" doc:"分组成员"`
	}{Member: member}}, nil
}

func (a *api) smsMemberRemove(ctx context.Context, in *smsMemberIDInput) (*smsOKOutput, error) {
	acc, group, apiErr := a.smsManagerGroup(ctx, in.GroupID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.AccountID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
	}
	if err := a.sms.RemoveMember(ctx, group.ID, in.AccountID, smsActorFrom(ctx, acc.snap)); err != nil {
		return nil, smsMapError(a, "remove member", err)
	}
	return &smsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

// ---------------------------------------------------------------------------
// ram account options (for channel binding)
// ---------------------------------------------------------------------------

type smsRamAccountOptionDTO struct {
	ID              string `json:"id" doc:"阿里云 RAM 账户 id"`
	Name            string `json:"name" doc:"账户名称"`
	Description     string `json:"description" doc:"账户描述"`
	AccessKeyIDMask string `json:"accessKeyIdMask" doc:"AccessKeyId 掩码（明文只写不读）"`
	Status          string `json:"status" enum:"active,disabled" doc:"账户状态"`
}

type smsRamAccountListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []smsRamAccountOptionDTO `json:"items" doc:"可绑定的阿里云 RAM 账户选项（不含 endpoint 与密钥）"`
	}
}

func (acc smsAccess) canManageAnyGroup() bool {
	if acc.admin || acc.held[smsCapAdmin] {
		return true
	}
	for _, role := range acc.roles {
		if role == "manager" {
			return true
		}
	}
	return false
}

func (a *api) smsRamAccountsList(ctx context.Context, _ *struct{}) (*smsRamAccountListOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !acc.canManageAnyGroup() {
		return nil, smsForbidden("查看可绑定的阿里云 RAM 账户需要分组 manager 或 sms:admin 能力", "当前账号不是任何分组 manager")
	}
	accounts, err := a.ramAccounts().List(ctx)
	if err != nil {
		return nil, internalError(a.logger, "sms: list ram account options", err)
	}
	out := &smsRamAccountListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]smsRamAccountOptionDTO, 0, len(accounts))
	for _, acct := range accounts {
		out.Body.Items = append(out.Body.Items, smsRamAccountOptionDTO{
			ID: acct.ID, Name: acct.Name, Description: acct.Description,
			AccessKeyIDMask: acct.AccessKeyIDMask, Status: acct.Status,
		})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// channel handlers
// ---------------------------------------------------------------------------

func (a *api) smsChannelsList(ctx context.Context, in *smsGroupIDInput) (*smsChannelListOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	group, err := a.sms.GetGroup(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get group", err)
	}
	if !acc.canReadGroup(group.ID) {
		return nil, smsForbidden("没有该短信分组的访问权限", "请让管理员把你加入该分组")
	}
	channels, err := a.sms.ListChannels(ctx, group.ID)
	if err != nil {
		return nil, smsMapError(a, "list channels", err)
	}
	out := &smsChannelListOutput{CacheControl: "no-store"}
	out.Body.Items = channels
	if out.Body.Items == nil {
		out.Body.Items = []sms.Channel{}
	}
	return out, nil
}

func (a *api) smsChannelCreate(ctx context.Context, in *smsChannelCreateInput) (*smsChannelOutput, error) {
	acc, group, apiErr := a.smsManagerGroup(ctx, in.GroupID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	body := in.Body
	if body.Config.DefaultSignName != "" && utf8.RuneCountInString(body.Config.DefaultSignName) > 25 {
		return nil, smsValidationError("默认签名名称不能超过 25 字", "body.config.defaultSignName")
	}
	body.Config.DefaultSignName = strings.TrimSpace(body.Config.DefaultSignName)
	region := strings.TrimSpace(body.Region)
	if region == "" {
		region = smsChannelDefaultRegion
	}
	if utf8.RuneCountInString(region) > 64 {
		return nil, smsValidationError("region 不能超过 64 字", "body.region")
	}
	endpoint, problem := smsNormalizeEndpoint(body.Endpoint, a.cfg.SMSAllowLoopback, isAliyunSMSEndpointHost)
	if problem != "" {
		return nil, smsValidationError(problem, "body.endpoint")
	}
	if endpoint == "" {
		endpoint = smsChannelDefaultEndpoint
	}
	ramAccountID := strings.TrimSpace(body.RamAccountID)
	if ramAccountID == "" {
		return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
	}
	if !magpieUUIDPattern.MatchString(ramAccountID) {
		return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
	}
	acct, acctErr := a.ramAccounts().Get(ctx, ramAccountID)
	if acctErr != nil {
		if errors.Is(acctErr, errAliyunRAMNotFound) {
			return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
		}
		return nil, internalError(a.logger, "sms: load ram account for channel", acctErr)
	}
	if acct.Status != aliyunRAMStatusActive {
		return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
	}
	channelID, idErr := sms.NewID()
	if idErr != nil {
		return nil, internalError(a.logger, "sms: generate channel id", idErr)
	}
	priority := 100
	if body.Priority != nil {
		priority = *body.Priority
	}
	channel, err := a.sms.CreateChannel(ctx, group.ID, sms.ChannelInput{
		ID: channelID, Name: body.Name, Provider: body.Provider,
		Region: region, Endpoint: endpoint,
		RamAccountID: ramAccountID, Config: body.Config, Status: body.Status, Priority: priority,
	}, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "create channel", err)
	}
	return &smsChannelOutput{CacheControl: "no-store", Body: struct {
		Channel sms.Channel `json:"channel" doc:"短信通道（密钥只回掩码）"`
	}{Channel: channel}}, nil
}

func (a *api) smsChannelGet(ctx context.Context, in *smsChannelIDInput) (*smsChannelOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信通道不存在")
	}
	channel, err := a.sms.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get channel", err)
	}
	if !acc.canReadGroup(channel.GroupID) {
		return nil, smsForbidden("没有该短信通道的访问权限", "请让管理员把你加入所属分组")
	}
	return &smsChannelOutput{CacheControl: "no-store", Body: struct {
		Channel sms.Channel `json:"channel" doc:"短信通道（密钥只回掩码）"`
	}{Channel: channel}}, nil
}

func (a *api) smsChannelUpdate(ctx context.Context, in *smsChannelUpdateInput) (*smsChannelOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信通道不存在")
	}
	channel, err := a.sms.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get channel", err)
	}
	if !acc.canManageGroup(channel.GroupID) {
		return nil, smsForbidden("管理该短信通道需要分组 manager 或 sms:admin 能力", "当前账号不是该分组 manager")
	}
	body := in.Body
	patch := sms.ChannelPatch{
		Name: body.Name, RamAccountID: body.RamAccountID, Status: body.Status, Priority: body.Priority,
	}
	regionProvided := false
	if body.Region != nil {
		region := strings.TrimSpace(*body.Region)
		if region != "" {
			// Patch semantics: an empty region keeps the stored value.
			if utf8.RuneCountInString(region) > 64 {
				return nil, smsValidationError("region 不能超过 64 字", "body.region")
			}
			patch.Region = &region
			regionProvided = true
		}
	}
	endpointProvided := false
	if body.Endpoint != nil {
		if strings.TrimSpace(*body.Endpoint) != "" {
			// Patch semantics: an empty endpoint keeps the stored value.
			endpoint, problem := smsNormalizeEndpoint(*body.Endpoint, a.cfg.SMSAllowLoopback, isAliyunSMSEndpointHost)
			if problem != "" {
				return nil, smsValidationError(problem, "body.endpoint")
			}
			patch.Endpoint = &endpoint
			endpointProvided = true
		}
	}
	configProvided := false
	config := channel.Config
	if body.Config != nil && strings.TrimSpace(body.Config.DefaultSignName) != "" {
		// Patch semantics: an omitted/empty defaultSignName keeps the stored value.
		if utf8.RuneCountInString(strings.TrimSpace(body.Config.DefaultSignName)) > 25 {
			return nil, smsValidationError("默认签名名称不能超过 25 字", "body.config.defaultSignName")
		}
		config.DefaultSignName = strings.TrimSpace(body.Config.DefaultSignName)
		configProvided = true
	}
	if body.Name == nil && patch.RamAccountID == nil && body.Status == nil && body.Priority == nil &&
		!regionProvided && !endpointProvided && !configProvided {
		return nil, smsValidationError("至少提供一个要修改的字段", "body")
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
			return nil, internalError(a.logger, "sms: load ram account for channel update", acctErr)
		}
		if acct.Status != aliyunRAMStatusActive {
			return nil, smsValidationError("阿里云 RAM 账户不存在或已停用", "body.ramAccountId")
		}
		next := acct.ID
		patch.RamAccountID = &next
	}
	if configProvided {
		patch.Config = &config
	}
	updated, err := a.sms.UpdateChannel(ctx, channel.ID, patch, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "update channel", err)
	}
	return &smsChannelOutput{CacheControl: "no-store", Body: struct {
		Channel sms.Channel `json:"channel" doc:"短信通道（密钥只回掩码）"`
	}{Channel: updated}}, nil
}

func (a *api) smsChannelDelete(ctx context.Context, in *smsChannelIDInput) (*smsOKOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信通道不存在")
	}
	channel, err := a.sms.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get channel", err)
	}
	if !acc.canManageGroup(channel.GroupID) {
		return nil, smsForbidden("删除该短信通道需要分组 manager 或 sms:admin 能力", "当前账号不是该分组 manager")
	}
	if err := a.sms.DeleteChannel(ctx, channel.ID, smsActorFrom(ctx, acc.snap)); err != nil {
		return nil, smsMapError(a, "delete channel", err)
	}
	return &smsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

func (a *api) smsChannelTest(ctx context.Context, in *smsChannelIDInput) (*smsChannelTestOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信通道不存在")
	}
	channel, err := a.sms.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get channel", err)
	}
	if !acc.canManageGroup(channel.GroupID) {
		return nil, smsForbidden("测试该短信通道需要分组 manager 或 sms:admin 能力", "当前账号不是该分组 manager")
	}
	cfg, cfgErr := a.smsChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}
	provider, newErr := sms.New(channel.Provider)
	if newErr != nil {
		return nil, smsMapError(a, "channel provider", newErr)
	}
	testCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	started := time.Now()
	if err := provider.Check(testCtx, cfg); err != nil {
		var pe *sms.ErrProviderError
		if errors.As(err, &pe) {
			return nil, smsProviderError(pe.Code, pe.Message)
		}
		return nil, smsMapError(a, "channel test", err)
	}
	latency := time.Since(started).Milliseconds()
	return &smsChannelTestOutput{CacheControl: "no-store", Body: struct {
		OK        bool   `json:"ok" doc:"凭据与连通性是否有效"`
		Provider  string `json:"provider" doc:"适配器名称"`
		LatencyMs int64  `json:"latencyMs" doc:"耗时（毫秒）"`
	}{OK: true, Provider: provider.Name(), LatencyMs: latency}}, nil
}

// ---------------------------------------------------------------------------
// signature handlers
// ---------------------------------------------------------------------------

func (a *api) smsSignaturesList(ctx context.Context, in *smsGroupIDInput) (*smsSignatureListOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	group, err := a.sms.GetGroup(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get group", err)
	}
	if !acc.canReadGroup(group.ID) {
		return nil, smsForbidden("没有该短信分组的访问权限", "请让管理员把你加入该分组")
	}
	sigs, err := a.sms.ListSignatures(ctx, group.ID)
	if err != nil {
		return nil, smsMapError(a, "list signatures", err)
	}
	out := &smsSignatureListOutput{CacheControl: "no-store"}
	out.Body.Items = sigs
	if out.Body.Items == nil {
		out.Body.Items = []sms.Signature{}
	}
	return out, nil
}

func (a *api) smsSignatureCreate(ctx context.Context, in *smsSignatureCreateInput) (*smsSignatureOutput, error) {
	acc, group, apiErr := a.smsWritableGroup(ctx, in.GroupID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	sig, err := a.sms.CreateSignature(ctx, group.ID, in.Body.Name, in.Body.Provider, in.Body.Notes, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "create signature", err)
	}
	return &smsSignatureOutput{CacheControl: "no-store", Body: struct {
		Signature sms.Signature `json:"signature" doc:"短信签名"`
	}{Signature: sig}}, nil
}

func (a *api) smsSignatureLoadWritable(ctx context.Context, id string, scope string) (smsAccess, sms.Signature, *apierr.Error) {
	acc, apiErr := a.smsAccessFor(ctx, scope)
	if apiErr != nil {
		return acc, sms.Signature{}, apiErr
	}
	if !magpieUUIDPattern.MatchString(id) {
		return acc, sms.Signature{}, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信签名不存在")
	}
	sig, err := a.sms.GetSignature(ctx, id)
	if err != nil {
		return acc, sms.Signature{}, smsMapError(a, "get signature", err)
	}
	if !acc.canWriteContent(sig.GroupID) {
		return acc, sms.Signature{}, smsForbidden("修改该签名需要分组 manager 或 sms:write 能力", "当前账号没有写入权限")
	}
	return acc, sig, nil
}

func (a *api) smsSignatureUpdate(ctx context.Context, in *smsSignatureUpdateInput) (*smsSignatureOutput, error) {
	acc, sig, apiErr := a.smsSignatureLoadWritable(ctx, in.ID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	updated, err := a.sms.UpdateSignature(ctx, sig.ID, sms.SignaturePatch{
		Name: in.Body.Name, Status: in.Body.Status, Notes: in.Body.Notes,
	}, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "update signature", err)
	}
	return &smsSignatureOutput{CacheControl: "no-store", Body: struct {
		Signature sms.Signature `json:"signature" doc:"短信签名"`
	}{Signature: updated}}, nil
}

func (a *api) smsSignatureDelete(ctx context.Context, in *smsSignatureIDInput) (*smsOKOutput, error) {
	acc, sig, apiErr := a.smsSignatureLoadWritable(ctx, in.ID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.sms.DeleteSignature(ctx, sig.ID, smsActorFrom(ctx, acc.snap)); err != nil {
		return nil, smsMapError(a, "delete signature", err)
	}
	return &smsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

// smsGroupActiveProvider resolves the group's active channel + runtime config
// + provider adapter for upstream selector operations (submit/sync). A
// disabled group, missing active channel, disabled bound RAM account and
// missing credentials reuse the same 409/409/503 semantics as send.
func (a *api) smsGroupActiveProvider(ctx context.Context, groupID string) (sms.Channel, sms.Config, sms.Provider, *apierr.Error) {
	group, err := a.sms.GetGroup(ctx, groupID)
	if err != nil {
		return sms.Channel{}, sms.Config{}, nil, smsMapError(a, "get group", err)
	}
	if group.Status != "active" {
		return sms.Channel{}, sms.Config{}, nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "短信分组已停用").
			WithAction("请先启用该分组")
	}
	channel, err := a.sms.ActiveChannel(ctx, groupID)
	if errors.Is(err, sms.ErrNotFound) {
		return sms.Channel{}, sms.Config{}, nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"该分组没有已启用的短信通道").
			WithAction("请在通道管理中创建并启用通道")
	}
	if err != nil {
		return sms.Channel{}, sms.Config{}, nil, smsMapError(a, "active channel", err)
	}
	if channel.Provider != sms.ProviderAliyun {
		return sms.Channel{}, sms.Config{}, nil, smsMapError(a, "provider", fmtUnsupportedProvider(channel.Provider))
	}
	cfg, cfgErr := a.smsChannelConfig(ctx, channel)
	if cfgErr != nil {
		return sms.Channel{}, sms.Config{}, nil, cfgErr
	}
	provider, newErr := sms.New(channel.Provider)
	if a.smsProviderFactory != nil {
		// Test hook: lets in-package tests inject a provider stub (e.g. one that
		// cancels the request context right after the upstream call succeeds).
		provider, newErr = a.smsProviderFactory(channel.Provider)
	}
	if newErr != nil {
		return sms.Channel{}, sms.Config{}, nil, smsMapError(a, "provider", newErr)
	}
	return channel, cfg, provider, nil
}

// smsDurableAfterProvider runs a local state/audit write after the provider
// already accepted the remote change. The client request context may already
// be cancelled (client disconnect), which would otherwise roll back the
// local status update and audit while the provider-side change sticks. It
// detaches from request cancellation, bounds the write to 5s and retries once
// (same contract as domainRecordAudit).
func (a *api) smsDurableAfterProvider(ctx context.Context, op string, fn func(context.Context) error) *apierr.Error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		if err := fn(writeCtx); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return smsMapError(a, op, lastErr)
}

// smsProviderFailure converts a provider adapter error into the fixed 502
// E_SMS_PROVIDER response (upstream Message/RejectInfo never echoed).
func smsProviderFailure(err error) *apierr.Error {
	var pe *sms.ErrProviderError
	if errors.As(err, &pe) {
		return smsProviderError(pe.Code, pe.Message)
	}
	return apierr.New(http.StatusBadGateway, apierr.CodeSmsProvider, "短信上游调用失败").
		WithAction("请检查通道凭据、签名/模板审核状态与额度后重试")
}

func (a *api) smsSignatureSubmit(ctx context.Context, in *smsSignatureSubmitInput) (*smsSignatureOutput, error) {
	acc, sig, apiErr := a.smsSignatureLoadWritable(ctx, in.ID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	body := in.Body
	if sig.Status != sms.SignatureDraft && sig.Status != sms.SignatureRejected {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"只有 draft 或 rejected 状态的签名可以提交审核").
			WithHint("当前签名状态：" + sig.Status).
			WithAction("已提交/已通过的签名无需再次提交，可调用 sync 同步审核状态")
	}
	// Provider-side signature name precheck (local registration keeps its
	// historical 2–25 range; Aliyun requires 2–18 and no brackets/spaces).
	if verr := sms.ValidateProviderSignName(sig.Name); verr != nil {
		return nil, smsValidationError(verr.Message, verr.Location)
	}
	if body.QualificationID <= 0 {
		return nil, smsValidationError("qualificationId 必须为正整数", "body.qualificationId")
	}
	if body.SignSource < 0 || body.SignSource > 5 {
		return nil, smsValidationError("signSource 须在 0–5", "body.signSource")
	}
	if body.SignType != nil && (*body.SignType != 0 && *body.SignType != 1) {
		return nil, smsValidationError("signType 只能是 0 或 1", "body.signType")
	}
	remark := ""
	if body.Remark != nil {
		remark = strings.TrimSpace(*body.Remark)
		if utf8.RuneCountInString(remark) > 200 {
			return nil, smsValidationError("remark 不能超过 200 字", "body.remark")
		}
	}
	_, cfg, provider, cfgErr := a.smsGroupActiveProvider(ctx, sig.GroupID)
	if cfgErr != nil {
		return nil, cfgErr
	}
	req := sms.SignatureSubmitRequest{
		SignName: sig.Name, SignSource: body.SignSource, QualificationID: body.QualificationID,
		SignType: body.SignType, Remark: remark,
	}
	resubmit := sig.Status == sms.SignatureRejected
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var err error
	if resubmit {
		// Rejected signatures are resubmitted through UpdateSmsSign: creating
		// the same SignName again is rejected as a duplicate upstream.
		_, err = provider.ResubmitSignature(callCtx, req, cfg)
	} else {
		_, err = provider.SubmitSignature(callCtx, req, cfg)
	}
	if err != nil {
		return nil, smsProviderFailure(err)
	}
	var updated sms.Signature
	writeErr := a.smsDurableAfterProvider(ctx, "submit signature", func(writeCtx context.Context) error {
		s, markErr := a.sms.MarkSignatureSubmitted(writeCtx, sig.ID, sms.SignatureSubmission{
			SignSource: body.SignSource, QualificationID: body.QualificationID,
			SignType: body.SignType, Remark: remark, Resubmit: resubmit,
		}, smsActorFrom(writeCtx, acc.snap))
		if markErr != nil {
			// A retry after an ambiguous commit sees the row already submitted:
			// treat that as success instead of surfacing a false conflict.
			if errors.Is(markErr, sms.ErrConflict) {
				if fresh, getErr := a.sms.GetSignature(writeCtx, sig.ID); getErr == nil && fresh.Status == sms.SignatureSubmitted {
					updated = fresh
					return nil
				}
			}
			return markErr
		}
		updated = s
		return nil
	})
	if writeErr != nil {
		return nil, writeErr
	}
	return &smsSignatureOutput{CacheControl: "no-store", Body: struct {
		Signature sms.Signature `json:"signature" doc:"短信签名"`
	}{Signature: updated}}, nil
}

func (a *api) smsSignatureSync(ctx context.Context, in *smsSignatureIDInput) (*smsSignatureSyncOutput, error) {
	acc, sig, apiErr := a.smsSignatureLoadWritable(ctx, in.ID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if sig.Status == sms.SignatureDraft {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"签名未提交审核，无法同步审核状态").
			WithHint("当前签名状态：" + sig.Status).
			WithAction("请先提交签名申请（submit）获得上游审核状态")
	}
	_, cfg, provider, cfgErr := a.smsGroupActiveProvider(ctx, sig.GroupID)
	if cfgErr != nil {
		return nil, cfgErr
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result, err := provider.QuerySignature(callCtx, sig.Name, cfg)
	if err != nil {
		return nil, smsProviderFailure(err)
	}
	var (
		updated sms.Signature
		changed bool
	)
	writeErr := a.smsDurableAfterProvider(ctx, "sync signature", func(writeCtx context.Context) error {
		var syncErr error
		updated, changed, syncErr = a.sms.ApplySignatureSyncStatus(writeCtx, sig.ID, result.Status, smsActorFrom(writeCtx, acc.snap))
		return syncErr
	})
	if writeErr != nil {
		return nil, writeErr
	}
	out := &smsSignatureSyncOutput{CacheControl: "no-store"}
	out.Body.Signature = updated
	out.Body.Changed = changed
	return out, nil
}

// ---------------------------------------------------------------------------
// template handlers
// ---------------------------------------------------------------------------

func (a *api) smsTemplatesList(ctx context.Context, in *smsTemplateListInput) (*smsTemplateListOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.GroupID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	group, err := a.sms.GetGroup(ctx, in.GroupID)
	if err != nil {
		return nil, smsMapError(a, "get group", err)
	}
	if !acc.canReadGroup(group.ID) {
		return nil, smsForbidden("没有该短信分组的访问权限", "请让管理员把你加入该分组")
	}
	items, err := a.sms.ListTemplates(ctx, group.ID, strings.TrimSpace(in.Category), strings.TrimSpace(in.Status))
	if err != nil {
		return nil, smsMapError(a, "list templates", err)
	}
	out := &smsTemplateListOutput{CacheControl: "no-store"}
	out.Body.Items = items
	if out.Body.Items == nil {
		out.Body.Items = []sms.Template{}
	}
	return out, nil
}

func (a *api) smsTemplateGet(ctx context.Context, in *smsTemplateIDInput) (*smsTemplateOutput, error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信模板不存在")
	}
	tpl, err := a.sms.GetTemplate(ctx, in.ID)
	if err != nil {
		return nil, smsMapError(a, "get template", err)
	}
	if !acc.canReadGroup(tpl.GroupID) {
		return nil, smsForbidden("没有该短信模板的访问权限", "请让管理员把你加入所属分组")
	}
	return &smsTemplateOutput{CacheControl: "no-store", Body: struct {
		Template sms.Template `json:"template" doc:"短信模板"`
	}{Template: tpl}}, nil
}

func (a *api) smsTemplateCreate(ctx context.Context, in *smsTemplateCreateInput) (*smsTemplateOutput, error) {
	acc, group, apiErr := a.smsWritableGroup(ctx, in.GroupID, smsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	tpl, err := a.sms.CreateTemplate(ctx, group.ID, sms.TemplateCreate{
		Name: in.Body.Name, Description: in.Body.Description, Category: in.Body.Category,
		Content: in.Body.Content, Variables: in.Body.Variables, ProviderRefs: in.Body.ProviderRefs,
	}, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "create template", err)
	}
	return &smsTemplateOutput{CacheControl: "no-store", Body: struct {
		Template sms.Template `json:"template" doc:"短信模板"`
	}{Template: tpl}}, nil
}

func (a *api) smsTemplateLoadWritable(ctx context.Context, id string) (smsAccess, sms.Template, *apierr.Error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeWrite)
	if apiErr != nil {
		return acc, sms.Template{}, apiErr
	}
	if !magpieUUIDPattern.MatchString(id) {
		return acc, sms.Template{}, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信模板不存在")
	}
	tpl, err := a.sms.GetTemplate(ctx, id)
	if err != nil {
		return acc, sms.Template{}, smsMapError(a, "get template", err)
	}
	if !acc.canWriteContent(tpl.GroupID) {
		return acc, sms.Template{}, smsForbidden("修改该模板需要分组 manager 或 sms:write 能力", "当前账号没有写入权限")
	}
	return acc, tpl, nil
}

func (a *api) smsTemplateUpdate(ctx context.Context, in *smsTemplateUpdateInput) (*smsTemplateOutput, error) {
	acc, tpl, apiErr := a.smsTemplateLoadWritable(ctx, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	body := in.Body
	if body.Name == nil && body.Description == nil && body.Category == nil &&
		body.Content == nil && body.Variables == nil && body.ProviderRefs == nil {
		return nil, smsValidationError("至少提供一个要修改的字段", "body")
	}
	updated, err := a.sms.UpdateTemplate(ctx, tpl.ID, sms.TemplatePatch{
		Name: body.Name, Description: body.Description, Category: body.Category,
		Content: body.Content, Variables: body.Variables, ProviderRefs: body.ProviderRefs,
	}, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "update template", err)
	}
	return &smsTemplateOutput{CacheControl: "no-store", Body: struct {
		Template sms.Template `json:"template" doc:"短信模板"`
	}{Template: updated}}, nil
}

func (a *api) smsTemplateApprove(ctx context.Context, in *smsTemplateApproveInput) (*smsTemplateOutput, error) {
	acc, tpl, apiErr := a.smsTemplateLoadWritable(ctx, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	updated, err := a.sms.ApproveTemplate(ctx, tpl.ID, in.Body.ProviderRefs, smsActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, smsMapError(a, "approve template", err)
	}
	return &smsTemplateOutput{CacheControl: "no-store", Body: struct {
		Template sms.Template `json:"template" doc:"短信模板"`
	}{Template: updated}}, nil
}

func (a *api) smsTemplateDelete(ctx context.Context, in *smsTemplateIDInput) (*smsOKOutput, error) {
	acc, tpl, apiErr := a.smsTemplateLoadWritable(ctx, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.sms.DeleteTemplate(ctx, tpl.ID, smsActorFrom(ctx, acc.snap)); err != nil {
		return nil, smsMapError(a, "delete template", err)
	}
	return &smsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

// smsSubmitSignNameCandidate resolves the related signature name a template
// submission would use without requiring it to be approved: body.signName →
// providerRefs.aliyun.signName → the active channel's default signName → the
// group's earliest approved signature. Returns "" when none exists; the
// approved-signature 409 is reported afterwards by requireApprovedSignName.
func (a *api) smsSubmitSignNameCandidate(ctx context.Context, tpl sms.Template, requested string) (string, *apierr.Error) {
	signName := strings.TrimSpace(requested)
	if signName == "" && tpl.ProviderRefs.Aliyun != nil {
		signName = strings.TrimSpace(tpl.ProviderRefs.Aliyun.SignName)
	}
	if signName == "" {
		ch, err := a.sms.ActiveChannel(ctx, tpl.GroupID)
		switch {
		case err == nil:
			signName = strings.TrimSpace(ch.Config.DefaultSignName)
		case errors.Is(err, sms.ErrNotFound):
			// No active channel yet: the approved-signature fallback below and
			// the caller's channel resolution handle it.
		default:
			return "", smsMapError(a, "resolve signature channel", err)
		}
	}
	if signName == "" {
		sig, err := a.sms.FindApprovedSignature(ctx, tpl.GroupID, "")
		switch {
		case err == nil:
			signName = sig.Name
		case errors.Is(err, sms.ErrNotFound):
		default:
			return "", smsMapError(a, "resolve signature", err)
		}
	}
	return signName, nil
}

// requireApprovedSignName verifies the resolved related signature exists and
// is approved in the template's group (409 otherwise). It is the single gate
// after smsSubmitSignNameCandidate + ValidateProviderContent.
func (a *api) requireApprovedSignName(ctx context.Context, tpl sms.Template, signName string) (string, *apierr.Error) {
	sig, err := a.sms.FindApprovedSignature(ctx, tpl.GroupID, signName)
	if errors.Is(err, sms.ErrNotFound) {
		if signName != "" {
			// Do not echo the caller-supplied name in the conflict message.
			return "", apierr.New(http.StatusConflict, apierr.CodeConflict,
				"关联签名不是该分组已审核通过的签名").
				WithHint("请选择该分组内已 approved 的签名").
				WithAction("请先提交并审核通过该签名，或改用已 approved 的签名")
		}
		return "", apierr.New(http.StatusConflict, apierr.CodeConflict, "该分组没有已审核通过的签名").
			WithAction("请在签名管理中登记签名并提交审核通过")
	}
	if err != nil {
		return "", smsMapError(a, "resolve signature", err)
	}
	return sig.Name, nil
}

func (a *api) smsTemplateSubmit(ctx context.Context, in *smsTemplateSubmitInput) (*smsTemplateSubmitOutput, error) {
	acc, tpl, apiErr := a.smsTemplateLoadWritable(ctx, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	if tpl.Status != sms.TemplateDraft && tpl.Status != sms.TemplateRejected {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"只有 draft 或 rejected 状态的模板可以提交审核").
			WithHint("当前模板状态：" + tpl.Status).
			WithAction("已提交/已通过的模板无需再次提交，可调用 sync 同步审核状态")
	}
	body := in.Body
	remark := ""
	if body.Remark != nil {
		remark = strings.TrimSpace(*body.Remark)
		if utf8.RuneCountInString(remark) > 200 {
			return nil, smsValidationError("remark 不能超过 200 字", "body.remark")
		}
	}
	explicitRule := ""
	if body.TemplateRule != nil {
		explicitRule = strings.TrimSpace(*body.TemplateRule)
	}
	// Local validation runs before signature/channel resolution so an
	// over-long template name or malformed templateRule is a 400 regardless of
	// the group's signature/channel state.
	if verr := sms.ValidateProviderTemplateName(tpl.Name); verr != nil {
		return nil, smsValidationError(verr.Message, verr.Location)
	}
	if explicitRule != "" {
		variables := make([]string, 0, len(tpl.Variables))
		for _, spec := range tpl.Variables {
			variables = append(variables, spec.Key)
		}
		if _, verr := sms.ParseTemplateRule(explicitRule, variables); verr != nil {
			return nil, smsValidationError(verr.Message, verr.Location)
		}
	}
	resubmit := tpl.Status == sms.TemplateRejected
	existingCode := ""
	if tpl.ProviderRefs.Aliyun != nil {
		existingCode = strings.TrimSpace(tpl.ProviderRefs.Aliyun.TemplateCode)
	}
	if resubmit && existingCode == "" {
		// A rejected template without its upstream code cannot be updated in
		// place; creating a new application would need a different template.
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"被拒绝的模板缺少上游 templateCode，无法通过 UpdateSmsTemplate 重新提交").
			WithAction("请新建一个模板并重新提交审核")
	}
	// Provider-dialect content validation runs before signature resolution so
	// malformed content (【】 / ${ etc.) is a 400 even when the group has no
	// approved signature; the full conversion (including the exact related
	// sign name) runs again after resolution.
	requestedSign := strings.TrimSpace(derefString(body.SignName))
	candidateSign, candErr := a.smsSubmitSignNameCandidate(ctx, tpl, requestedSign)
	if candErr != nil {
		return nil, candErr
	}
	if verr := sms.ValidateProviderContent(tpl.Content, candidateSign); verr != nil {
		return nil, smsValidationError(verr.Message, verr.Location)
	}
	signName, sigErr := a.requireApprovedSignName(ctx, tpl, candidateSign)
	if sigErr != nil {
		return nil, sigErr
	}
	dialect, verr := sms.BuildProviderDialect(sms.TemplateInput{
		Category: tpl.Category, Content: tpl.Content, Variables: tpl.Variables,
	}, tpl.Name, signName, explicitRule)
	if verr != nil {
		return nil, smsValidationError(verr.Message, verr.Location)
	}
	_, cfg, provider, cfgErr := a.smsGroupActiveProvider(ctx, tpl.GroupID)
	if cfgErr != nil {
		return nil, cfgErr
	}
	req := sms.TemplateSubmitRequest{
		TemplateName: dialect.TemplateName, TemplateContent: dialect.TemplateContent,
		TemplateType: dialect.TemplateType, RelatedSignName: signName,
		Remark: remark, TemplateRule: dialect.TemplateRule,
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var result sms.TemplateSubmitResult
	var err error
	if resubmit {
		// Rejected templates are resubmitted through UpdateSmsTemplate located
		// by the stored provider templateCode (CreateSmsTemplate would be
		// rejected as a duplicate name).
		req.TemplateCode = existingCode
		result, err = provider.ResubmitTemplate(callCtx, req, cfg)
	} else {
		result, err = provider.SubmitTemplate(callCtx, req, cfg)
	}
	if err != nil {
		return nil, smsProviderFailure(err)
	}
	templateCode := strings.TrimSpace(result.TemplateCode)
	if templateCode == "" {
		if resubmit {
			// UpdateSmsTemplate may only echo RequestId; the stored code stays
			// authoritative for the updated application.
			templateCode = existingCode
		} else {
			return nil, smsProviderFailure(&sms.ErrProviderError{Provider: sms.ProviderAliyun, Code: "invalid_response"})
		}
	}
	var updated sms.Template
	writeErr := a.smsDurableAfterProvider(ctx, "submit template", func(writeCtx context.Context) error {
		t, markErr := a.sms.MarkTemplateSubmitted(writeCtx, tpl.ID, templateCode, signName, smsActorFrom(writeCtx, acc.snap))
		if markErr != nil {
			// Retry after an ambiguous commit: the row already carries the
			// submitted state and the same templateCode → success.
			if errors.Is(markErr, sms.ErrConflict) {
				if fresh, getErr := a.sms.GetTemplate(writeCtx, tpl.ID); getErr == nil && fresh.Status == sms.TemplateSubmitted &&
					fresh.ProviderRefs.Aliyun != nil && fresh.ProviderRefs.Aliyun.TemplateCode == templateCode {
					updated = fresh
					return nil
				}
			}
			return markErr
		}
		updated = t
		return nil
	})
	if writeErr != nil {
		return nil, writeErr
	}
	out := &smsTemplateSubmitOutput{CacheControl: "no-store"}
	out.Body.Template = updated
	if tpl.Category == sms.CategoryMarketing {
		out.Body.Note = "推广短信（marketing）仅企业认证账号可申请，审核可能被阿里云拒绝"
	}
	return out, nil
}

func (a *api) smsTemplateSync(ctx context.Context, in *smsTemplateIDInput) (*smsTemplateSyncOutput, error) {
	acc, tpl, apiErr := a.smsTemplateLoadWritable(ctx, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	if tpl.Status != sms.TemplateSubmitted && tpl.Status != sms.TemplateApproved &&
		tpl.Status != sms.TemplateRejected && tpl.Status != sms.TemplateDisabled {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"模板未提交审核，无法同步审核状态").
			WithHint("当前模板状态：" + tpl.Status).
			WithAction("请先提交模板申请（submit）获得上游 templateCode")
	}
	templateCode := ""
	if tpl.ProviderRefs.Aliyun != nil {
		templateCode = strings.TrimSpace(tpl.ProviderRefs.Aliyun.TemplateCode)
	}
	if templateCode == "" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			"模板缺少上游 templateCode 映射，无法同步审核状态").
			WithAction("请先提交模板申请（submit）或填写 providerRefs.aliyun.templateCode")
	}
	_, cfg, provider, cfgErr := a.smsGroupActiveProvider(ctx, tpl.GroupID)
	if cfgErr != nil {
		return nil, cfgErr
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result, err := provider.QueryTemplate(callCtx, templateCode, cfg)
	if err != nil {
		return nil, smsProviderFailure(err)
	}
	var (
		updated sms.Template
		changed bool
	)
	writeErr := a.smsDurableAfterProvider(ctx, "sync template", func(writeCtx context.Context) error {
		var syncErr error
		updated, changed, syncErr = a.sms.ApplyTemplateSyncStatus(writeCtx, tpl.ID, result.Status, smsActorFrom(writeCtx, acc.snap))
		return syncErr
	})
	if writeErr != nil {
		return nil, writeErr
	}
	out := &smsTemplateSyncOutput{CacheControl: "no-store"}
	out.Body.Template = updated
	out.Body.Changed = changed
	return out, nil
}

// ---------------------------------------------------------------------------
// send / messages / usage
// ---------------------------------------------------------------------------

func (a *api) smsSend(ctx context.Context, in *smsSendInput) (*smsSendOutput, error) {
	body := in.Body
	acc, apiErr := a.smsAccessFor(ctx, smsScopeSend)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(body.GroupID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
	}
	group, err := a.sms.GetGroup(ctx, body.GroupID)
	if err != nil {
		return nil, smsMapError(a, "get group", err)
	}
	if !acc.canSendGroup(group.ID) {
		return nil, smsForbidden("在该分组发送短信需要分组 operator/manager 或 sms:send 能力", "当前账号没有发送权限")
	}
	requestID := strings.TrimSpace(body.RequestID)
	if len([]rune(requestID)) > 128 {
		return nil, smsValidationError("requestId 不能超过 128 字符", "body.requestId")
	}
	// Idempotent replay is resolved before prerequisite checks: once a request
	// succeeded, replaying the same (groupId, requestId) must return that
	// message even if the template/channel/signature changed or was removed.
	if requestID != "" {
		if existing, found, findErr := a.sms.FindMessageByRequestID(ctx, group.ID, requestID); findErr != nil {
			return nil, smsMapError(a, "find replay", findErr)
		} else if found {
			out := &smsSendOutput{CacheControl: "no-store", Status: http.StatusOK}
			out.Body.Message = existing
			out.Body.Duplicate = true
			return out, nil
		}
	}
	if group.Status != "active" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "短信分组已停用").
			WithAction("请先启用该分组")
	}
	if !magpieUUIDPattern.MatchString(body.TemplateID) {
		return nil, smsValidationError("templateId 不合法", "body.templateId")
	}
	tpl, err := a.sms.GetTemplate(ctx, body.TemplateID)
	if err != nil {
		return nil, smsMapError(a, "get template", err)
	}
	if tpl.GroupID != group.ID {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "模板不属于该短信分组").
			WithDetails(apierr.Detail{Message: "模板与分组不匹配", Location: "body.templateId"})
	}
	if tpl.Status != sms.TemplateApproved {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "模板未审核通过，不能发送").
			WithHint("当前模板状态：" + tpl.Status).
			WithAction("请先审核通过模板并配置上游 templateCode")
	}
	templateCode := ""
	if tpl.ProviderRefs.Aliyun != nil {
		templateCode = strings.TrimSpace(tpl.ProviderRefs.Aliyun.TemplateCode)
	}
	if templateCode == "" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "模板缺少上游 templateCode 映射").
			WithAction("请审核通过模板并填写 providerRefs.aliyun.templateCode")
	}

	// Signature: explicit id → name (request / template ref / channel default) → earliest approved.
	var signature sms.Signature
	if body.SignatureID != "" {
		if !magpieUUIDPattern.MatchString(body.SignatureID) {
			return nil, smsValidationError("signatureId 不合法", "body.signatureId")
		}
		sig, err := a.sms.GetSignature(ctx, body.SignatureID)
		if err != nil {
			return nil, smsMapError(a, "get signature", err)
		}
		if sig.GroupID != group.ID || sig.Status != "approved" {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "签名不可用（未审核通过或不属于该分组）").
				WithAction("请选择已审核通过的签名")
		}
		signature = sig
	} else {
		sigName := strings.TrimSpace(body.SignatureName)
		if sigName == "" && tpl.ProviderRefs.Aliyun != nil {
			sigName = strings.TrimSpace(tpl.ProviderRefs.Aliyun.SignName)
		}
		if sigName == "" {
			sigName = strings.TrimSpace(groupChannelDefaultSignName(ctx, a, group.ID))
		}
		sig, err := a.sms.FindApprovedSignature(ctx, group.ID, sigName)
		if errors.Is(err, sms.ErrNotFound) {
			if sigName != "" {
				return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "未找到已审核通过的签名："+sigName).
					WithAction("请在签名管理中登记并标记为 approved")
			}
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该分组没有已审核通过的签名").
				WithAction("请在签名管理中登记签名并标记为 approved")
		}
		if err != nil {
			return nil, smsMapError(a, "resolve signature", err)
		}
		signature = sig
	}

	// Channel selection.
	var channel sms.Channel
	if body.ChannelID != "" {
		if !magpieUUIDPattern.MatchString(body.ChannelID) {
			return nil, smsValidationError("channelId 不合法", "body.channelId")
		}
		ch, err := a.sms.GetChannel(ctx, body.ChannelID)
		if err != nil {
			return nil, smsMapError(a, "get channel", err)
		}
		if ch.GroupID != group.ID || ch.Status != "active" {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "通道不可用（未启用或不属于该分组）").
				WithAction("请选择该分组下已启用的通道")
		}
		channel = ch
	} else {
		ch, err := a.sms.ActiveChannel(ctx, group.ID)
		if errors.Is(err, sms.ErrNotFound) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该分组没有已启用的短信通道").
				WithAction("请在通道管理中创建并启用通道")
		}
		if err != nil {
			return nil, smsMapError(a, "active channel", err)
		}
		channel = ch
	}
	if channel.Provider != sms.ProviderAliyun {
		return nil, smsMapError(a, "provider", fmtUnsupportedProvider(channel.Provider))
	}
	cfg, cfgErr := a.smsChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}

	phone, normErr := sms.NormalizePhone(body.To)
	if normErr != nil {
		return nil, smsValidationError("接收号码格式不正确", "body.to")
	}
	phoneHash, hashErr := sms.HashPhone(a.cfg.AuthSecret, phone)
	if hashErr != nil {
		return nil, internalError(a.logger, "sms: hash phone", hashErr)
	}
	rendered, renderErr := sms.RenderTemplate(tpl.Content, tpl.Variables, body.Params)
	if renderErr != nil {
		return nil, smsValidationError(renderErr.Error(), "body.params")
	}

	messageID, idErr := sms.NewID()
	if idErr != nil {
		return nil, internalError(a.logger, "sms: generate message id", idErr)
	}
	toSealed, sealErr := a.smsSeal(phone, smsMessageToAAD(messageID))
	if sealErr != nil {
		return nil, sealErr
	}
	bodySealed, sealErr := a.smsSeal(rendered, smsMessageBodyAAD(messageID))
	if sealErr != nil {
		return nil, sealErr
	}
	paramsJSON, _ := json.Marshal(body.Params)
	paramsSealed, sealErr := a.smsSeal(string(paramsJSON), smsMessageParamsAAD(messageID))
	if sealErr != nil {
		return nil, sealErr
	}
	var requestIDPtr *string
	if requestID != "" {
		requestIDPtr = &requestID
	}
	segments := sms.SegmentCount(rendered)
	provider, newErr := sms.New(channel.Provider)
	if newErr != nil {
		return nil, smsMapError(a, "provider", newErr)
	}
	var createdBy *string
	accountID := acc.snap.AccountID
	createdBy = &accountID
	exec := sms.SendExecution{
		MessageID: messageID, GroupID: group.ID, ChannelID: channel.ID,
		SignatureID: signature.ID, TemplateID: tpl.ID, Provider: channel.Provider,
		To: phone, ToMasked: sms.MaskPhone(phone), ToHash: phoneHash, ToSealed: toSealed,
		BodyMasked: sms.MaskBody(rendered, body.Params), BodySealed: bodySealed, ParamsSealed: paramsSealed,
		RequestID: requestIDPtr, Segments: segments, SegmentsSet: true, CreatedBy: createdBy,
	}
	actor := smsActorFrom(ctx, acc.snap)
	message, duplicate, execErr := a.sms.ExecuteSend(ctx, exec, actor, func(callCtx context.Context) (sms.ProviderOutcome, error) {
		result, sendErr := provider.Send(callCtx, sms.SendRequest{
			To: phone, SignName: signature.Name, TemplateCode: templateCode,
			TemplateParam: passTemplateParams(body.Params), OutID: requestID,
		}, cfg)
		if sendErr != nil {
			var pe *sms.ErrProviderError
			if errors.As(sendErr, &pe) {
				return sms.ProviderOutcome{Accepted: false, ErrorCode: pe.Code, ErrorMessage: pe.Message, Retryable: pe.Retryable}, nil
			}
			return sms.ProviderOutcome{}, sendErr
		}
		return sms.ProviderOutcome{
			Accepted: result.Accepted, ProviderMsgID: result.ProviderMsgID, ProviderReqID: result.ProviderReqID,
			ErrorCode: result.ErrorCode, ErrorMessage: result.ErrorMessage, Retryable: result.Retryable,
		}, nil
	})
	if execErr != nil {
		return nil, smsMapError(a, "send", execErr)
	}
	if !duplicate && message.Status == sms.StatusFailed {
		code, msg := "", ""
		if message.ErrorCode != nil {
			code = *message.ErrorCode
		}
		if message.ErrorMessage != nil {
			msg = *message.ErrorMessage
		}
		hint := "失败记录 id：" + message.ID
		if known, ok := smsProviderPublicCode(code); ok {
			hint = "上游错误码：" + known + "；" + hint
		}
		return nil, smsProviderError(code, msg).WithHint(hint)
	}
	out := &smsSendOutput{CacheControl: "no-store", Status: http.StatusOK}
	out.Body.Message = message
	out.Body.Duplicate = duplicate
	return out, nil
}

func fmtUnsupportedProvider(name string) error {
	return fmt.Errorf("%w: 暂不支持 provider %q", sms.ErrUnsupportedProvider, name)
}

// passTemplateParams copies caller params for the vendor payload.
func passTemplateParams(params map[string]string) map[string]string {
	out := make(map[string]string, len(params))
	for k, v := range params {
		out[k] = v
	}
	return out
}

func groupChannelDefaultSignName(ctx context.Context, a *api, groupID string) string {
	ch, err := a.sms.ActiveChannel(ctx, groupID)
	if err != nil {
		return ""
	}
	return ch.Config.DefaultSignName
}

func (a *api) smsMessagesList(ctx context.Context, in *smsMessageListInput) (*smsMessageListOutput, error) {
	acc, apiErr := a.smsRequireAnyAccess(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	filter := sms.MessageFilter{
		Status: strings.TrimSpace(in.Status), RequestID: strings.TrimSpace(in.RequestID),
		Page: in.Page, PageSize: in.PageSize,
	}
	if in.GroupID != "" {
		if !magpieUUIDPattern.MatchString(in.GroupID) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
		}
		group, err := a.sms.GetGroup(ctx, in.GroupID)
		if err != nil {
			return nil, smsMapError(a, "get group", err)
		}
		if !acc.canReadGroup(group.ID) {
			return nil, smsForbidden("没有该短信分组的访问权限", "请让管理员把你加入该分组")
		}
		filter.GroupID = group.ID
	} else {
		filter.GroupIDs = acc.accessibleGroupIDs()
	}
	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	filter.Page, filter.PageSize = page, pageSize
	items, total, err := a.sms.ListMessages(ctx, filter)
	if err != nil {
		return nil, smsMapError(a, "list messages", err)
	}
	out := &smsMessageListOutput{CacheControl: "no-store"}
	out.Body.Items = items
	if out.Body.Items == nil {
		out.Body.Items = []sms.Message{}
	}
	out.Body.Total = total
	out.Body.Page = page
	out.Body.PageSize = pageSize
	return out, nil
}

func (a *api) smsMessageLoadReadable(ctx context.Context, id string) (smsAccess, sms.Message, *apierr.Error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeRead)
	if apiErr != nil {
		return acc, sms.Message{}, apiErr
	}
	if !magpieUUIDPattern.MatchString(id) {
		return acc, sms.Message{}, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信记录不存在")
	}
	message, err := a.sms.GetMessage(ctx, id)
	if err != nil {
		return acc, sms.Message{}, smsMapError(a, "get message", err)
	}
	if !acc.canReadGroup(message.GroupID) {
		return acc, sms.Message{}, smsForbidden("没有该短信记录的访问权限", "请让管理员把你加入所属分组")
	}
	return acc, message, nil
}

func (a *api) smsMessageGet(ctx context.Context, in *smsMessageIDInput) (*smsMessageOutput, error) {
	_, message, apiErr := a.smsMessageLoadReadable(ctx, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	attempts, err := a.sms.ListAttempts(ctx, message.ID)
	if err != nil {
		return nil, smsMapError(a, "list attempts", err)
	}
	message.Attempts = attempts
	if message.Attempts == nil {
		message.Attempts = []sms.Attempt{}
	}
	return &smsMessageOutput{CacheControl: "no-store", Body: struct {
		Message sms.Message `json:"message" doc:"发送记录（含尝试记录）"`
	}{Message: message}}, nil
}

type smsMessageIDInput struct {
	ID string `path:"id" doc:"短信记录 id"`
}

func (a *api) smsMessageLoadSyncable(ctx context.Context, id string) (smsAccess, sms.Message, *apierr.Error) {
	acc, apiErr := a.smsAccessFor(ctx, smsScopeSend)
	if apiErr != nil {
		return acc, sms.Message{}, apiErr
	}
	if !magpieUUIDPattern.MatchString(id) {
		return acc, sms.Message{}, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信记录不存在")
	}
	message, err := a.sms.GetMessage(ctx, id)
	if err != nil {
		return acc, sms.Message{}, smsMapError(a, "get message", err)
	}
	if !acc.canSendGroup(message.GroupID) {
		return acc, sms.Message{}, smsForbidden("同步该短信记录需要分组 operator/manager 或 sms:send 能力", "当前账号没有发送权限")
	}
	return acc, message, nil
}

func (a *api) smsMessageSync(ctx context.Context, in *smsMessageIDInput) (*smsMessageSyncOutput, error) {
	acc, message, apiErr := a.smsMessageLoadSyncable(ctx, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	if message.ChannelID == nil || *message.ChannelID == "" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该消息没有关联通道，无法向上游同步").
			WithAction("请检查通道是否已被删除")
	}
	if message.ProviderMessageID == nil || *message.ProviderMessageID == "" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该消息没有上游消息 id，无法同步状态")
	}
	channel, err := a.sms.GetChannel(ctx, *message.ChannelID)
	if err != nil {
		return nil, smsMapError(a, "get channel", err)
	}
	cfg, cfgErr := a.smsChannelConfig(ctx, channel)
	if cfgErr != nil {
		return nil, cfgErr
	}
	provider, newErr := sms.New(channel.Provider)
	if newErr != nil {
		return nil, smsMapError(a, "provider", newErr)
	}
	toRaw := ""
	if len(message.ToSealed) > 0 {
		if plain, openErr := a.smsOpen(message.ToSealed, smsMessageToAAD(message.ID)); openErr == nil {
			toRaw = plain
		}
	}
	if toRaw == "" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该消息缺少可解密的号码，无法同步状态")
	}
	sendDate := message.CreatedAt
	if message.SentAt != nil {
		sendDate = *message.SentAt
	}
	syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, err := provider.QueryStatus(syncCtx, sms.QueryStatusRequest{
		To: toRaw, ProviderMsgID: *message.ProviderMessageID, SendDate: sendDate,
	}, cfg)
	if err != nil {
		var pe *sms.ErrProviderError
		if errors.As(err, &pe) {
			return nil, smsProviderError(pe.Code, pe.Message)
		}
		return nil, smsMapError(a, "sync status", err)
	}
	out := &smsMessageSyncOutput{CacheControl: "no-store"}
	if !status.Found {
		out.Body.Message = message
		return out, nil
	}
	updated, changed, updateErr := a.sms.UpdateMessageStatus(ctx, message.ID, status.Status, status.ErrorCode, status.ErrorMessage, smsActorFrom(ctx, acc.snap))
	if updateErr != nil {
		return nil, smsMapError(a, "update status", updateErr)
	}
	out.Body.Message = updated
	out.Body.Synced = true
	out.Body.Changed = changed
	return out, nil
}

func (a *api) smsUsage(ctx context.Context, in *smsUsageInput) (*smsUsageOutput, error) {
	acc, apiErr := a.smsRequireAnyAccess(ctx, smsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	var groupIDs []string
	if in.GroupID != "" {
		if !magpieUUIDPattern.MatchString(in.GroupID) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "短信分组不存在")
		}
		group, err := a.sms.GetGroup(ctx, in.GroupID)
		if err != nil {
			return nil, smsMapError(a, "get group", err)
		}
		if !acc.canReadGroup(group.ID) {
			return nil, smsForbidden("没有该短信分组的访问权限", "请让管理员把你加入该分组")
		}
		groupIDs = []string{group.ID}
	} else {
		groupIDs = acc.accessibleGroupIDs()
	}
	var from, to *time.Time
	if strings.TrimSpace(in.From) != "" {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(in.From))
		if err != nil {
			return nil, smsValidationError("from 必须是 RFC3339 时间", "query.from")
		}
		from = &t
	}
	if strings.TrimSpace(in.To) != "" {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(in.To))
		if err != nil {
			return nil, smsValidationError("to 必须是 RFC3339 时间", "query.to")
		}
		to = &t
	}
	bucket := strings.TrimSpace(in.Bucket)
	if bucket != "" && bucket != "day" {
		return nil, smsValidationError("bucket 只支持 day", "query.bucket")
	}
	summary, items, err := a.sms.Usage(ctx, groupIDs, from, to)
	if err != nil {
		return nil, smsMapError(a, "usage", err)
	}
	out := &smsUsageOutput{CacheControl: "no-store"}
	out.Body.Summary = summary
	out.Body.Items = items
	if out.Body.Items == nil {
		out.Body.Items = []sms.UsageBreakdown{}
	}
	if bucket == "day" {
		series, err := a.sms.UsageSeries(ctx, groupIDs, from, to)
		if err != nil {
			return nil, smsMapError(a, "usage series", err)
		}
		if series == nil {
			series = []sms.UsageDayBucket{}
		}
		out.Body.Series = series
	}
	return out, nil
}
