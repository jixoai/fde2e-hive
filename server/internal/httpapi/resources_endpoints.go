package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/bandwidth"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/edge/site"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type endpointTargetDTO struct {
	Host string `json:"host" doc:"默认本地服务 host（隧道模式）"`
	Port int    `json:"port" doc:"默认本地服务端口（隧道模式）"`
}

type endpointFrpsDTO struct {
	ServerAddr string `json:"serverAddr" doc:"官方 frps 地址"`
	ServerPort int    `json:"serverPort" doc:"官方 frps 端口"`
	TLS        bool   `json:"tls" doc:"是否启用传输层 TLS"`
}

type endpointFrpcDTO struct {
	ServerAddr    string `json:"serverAddr" doc:"官方 frps 地址"`
	ServerPort    int    `json:"serverPort" doc:"官方 frps 端口"`
	TLS           bool   `json:"tls" doc:"是否启用传输层 TLS"`
	Protocol      string `json:"protocol" enum:"http,tcp" doc:"frpc 代理类型"`
	Fqdn          string `json:"fqdn" doc:"接入点完整域名（TCP 模式下不参与路由）"`
	Subdomain     string `json:"subdomain" doc:"frps subdomain（仅 HTTP 隧道）"`
	SubdomainHost string `json:"subdomainHost" doc:"frps subdomainHost（站点根域）"`
	ProxyName     string `json:"proxyName" doc:"frps proxy 名（全局唯一）"`
	TargetHost    string `json:"targetHost" doc:"用户本地服务 host"`
	TargetPort    int    `json:"targetPort" doc:"用户本地服务端口"`
	RemotePort    *int   `json:"remotePort" doc:"TCP 隧道公网端口（仅 TCP）"`
	PublicURL     string `json:"publicUrl" doc:"公网访问地址（tcp://host:port 或 https://fqdn）"`
	// BandwidthKbps is the cap this configuration currently advertises: the
	// fixed reservation, or the elastic share valid at render time. frps builds
	// the limiter at proxy registration, so allocation changes take effect on
	// the next frpc reconnect.
	BandwidthKbps int `json:"bandwidthKbps" doc:"本次配置下发的带宽上限（fixed＝固定预留；elastic＝渲染时份额）；变更需重连 frpc 生效"`
}

type endpointDTO struct {
	ID       string  `json:"id" doc:"接入点 id"`
	UserID   string  `json:"userId" doc:"归属账号 id"`
	Username *string `json:"username" doc:"归属账号用户名（无则为 null）"`
	Label    string  `json:"label" doc:"公网子域 label"`
	Fqdn     string  `json:"fqdn" doc:"完整域名"`
	URL      string  `json:"url" doc:"访问地址（TCP 为 tcp://host:port，其余 https://<fqdn>）"`
	Mode     string  `json:"mode" enum:"proxy,tunnel" doc:"接入模式"`
	Protocol string  `json:"protocol" enum:"http,https,tcp" doc:"协议（也是 frp 代理类型）"`
	// Client names the runtime that terminates the endpoint on the user side.
	// Tunnel endpoints are driven by the official frpc; proxy endpoints have no
	// client at all (empty string). Presentation layers should label a tunnel
	// by Client (FRPC), not by Protocol (HTTP), because the protocol only
	// describes the frp proxy type.
	Client           string   `json:"client" doc:"客户端形态：tunnel 为 frpc；proxy 无客户端（空串）"`
	Status           string   `json:"status" enum:"active,revoked,expired" doc:"状态（已按到期时间派生）"`
	TargetURL        *string  `json:"targetUrl" doc:"代理模式的上游 URL（隧道模式为 null）"`
	UpstreamPathMode string   `json:"upstreamPathMode" enum:"prefix,strip" doc:"代理路径拼接模式"`
	TargetHost       *string  `json:"targetHost" doc:"隧道目标 host（代理模式为 null）"`
	TargetPort       *int     `json:"targetPort" doc:"隧道目标端口（代理模式为 null）"`
	RemotePort       *int     `json:"remotePort" doc:"TCP 隧道公网端口（仅 tunnel+tcp）"`
	PublicURL        string   `json:"publicUrl" doc:"公网访问地址（TCP 为 tcp://host:port，其余为 https://fqdn）"`
	HeaderNames      []string `json:"headerNames" doc:"自定义请求头名称（值永不回显）"`
	BandwidthKbps    int      `json:"bandwidthKbps" doc:"固定带宽值（kbps）；弹性模式恒为 0，实际可用量见 effectiveBandwidthKbps"`
	BandwidthMode    string   `json:"bandwidthMode" enum:"fixed,elastic" doc:"带宽分配模式：fixed＝固定预留；elastic＝按权重共享剩余池"`
	BandwidthWeight  int      `json:"bandwidthWeight" doc:"弹性权重（1–100）；固定模式恒为 1"`
	// EffectiveBandwidthKbps is the cap this endpoint may use right now: the
	// fixed reservation, or the elastic share of the pool after TURN and every
	// fixed reservation. Recalculated on every read, so it follows changes made
	// to sibling endpoints.
	EffectiveBandwidthKbps int              `json:"effectiveBandwidthKbps" doc:"当前生效带宽（kbps）：fixed＝固定值；elastic＝共享池按权重的份额（随其它接入点变化）"`
	ExpiresAt              *time.Time       `json:"expiresAt" doc:"到期时间（null＝永不过期）"`
	CreatedAt              time.Time        `json:"createdAt" doc:"创建时间"`
	RevokedAt              *time.Time       `json:"revokedAt" doc:"吊销时间（未吊销为 null）"`
	LastSeenAt             *time.Time       `json:"lastSeenAt" doc:"最近一次隧道连接时间"`
	Frpc                   *endpointFrpcDTO `json:"frpc,omitempty" doc:"隧道连接参数（不含凭据）"`
}

type endpointsPageResponse struct {
	Total    int64         `json:"total" doc:"符合条件的总条数"`
	Page     int           `json:"page" doc:"当前页码（从 1 开始）"`
	PageSize int           `json:"pageSize" doc:"每页条数（默认 20，上限 100）"`
	Items    []endpointDTO `json:"items" doc:"当前页接入点"`
}

type endpointsPageOutput struct {
	Body endpointsPageResponse
}

type endpointResponse struct {
	Endpoint endpointDTO `json:"endpoint" doc:"接入点"`
	// ClientRestartRequired is true when a tunnel change only reaches the data
	// plane after the user reconnects frpc (frps builds the bandwidth limiter
	// and target routing at proxy registration).
	ClientRestartRequired bool `json:"clientRestartRequired,omitempty" doc:"隧道配置已变，需重启 frpc 生效"`
}

type endpointOutput struct {
	Body endpointResponse
}

type endpointCreateResponse struct {
	Endpoint endpointDTO `json:"endpoint" doc:"创建后的接入点"`
	// Kept for client compatibility: the same values are re-readable from
	// GET /api/endpoints/{id}/credentials.
	Token    *string `json:"token,omitempty" doc:"隧道令牌（仅隧道模式；之后可在凭据接口再次查看）"`
	FrpcToml *string `json:"frpcToml,omitempty" doc:"可直接粘贴的 frpc 配置（含令牌；之后可在凭据接口再次查看）"`
}

type endpointCreateOutput struct {
	CacheControl string `header:"Cache-Control" doc:"一次性凭据相关响应禁止缓存"`
	Body         endpointCreateResponse
}

type endpointActionResponse struct {
	OK       bool        `json:"ok" doc:"请求已处理"`
	Revoked  bool        `json:"revoked" doc:"true＝本次吊销生效；false＝此前已吊销"`
	Endpoint endpointDTO `json:"endpoint" doc:"操作后的接入点"`
}

type endpointActionOutput struct {
	Body endpointActionResponse
}

type endpointRotateResponse struct {
	Endpoint endpointDTO `json:"endpoint" doc:"轮换后的接入点"`
	Token    string      `json:"token" doc:"新的隧道令牌（之后可在凭据接口再次查看）"`
	FrpcToml string      `json:"frpcToml" doc:"可直接粘贴的 frpc 配置（含新令牌；之后可在凭据接口再次查看）"`
}

type endpointRotateOutput struct {
	CacheControl string `header:"Cache-Control" doc:"一次性凭据相关响应禁止缓存"`
	Body         endpointRotateResponse
}

// endpointCredentialsResponse is the controlled reveal payload. It is exactly
// the same document creation/rotation returns, re-derived from the sealed copy.
type endpointCredentialsResponse struct {
	Token    string `json:"token" doc:"隧道令牌明文（响应禁止缓存）"`
	FrpcToml string `json:"frpcToml" doc:"可直接粘贴的 frpc 配置（含令牌）"`
}

type endpointCredentialsOutput struct {
	CacheControl string `header:"Cache-Control" doc:"凭据响应禁止缓存"`
	Body         endpointCredentialsResponse
}

type tcpPortRangeDTO struct {
	Start int  `json:"start" doc:"TCP 端口段起始（含）"`
	End   int  `json:"end" doc:"TCP 端口段结束（含）"`
	Count int  `json:"count" doc:"可用端口数"`
	Ready bool `json:"ready" doc:"true＝TCP 隧道已启用；false＝尚未启用"`
}

type endpointOptionsDTO struct {
	SiteDomain             string            `json:"siteDomain" doc:"站点根域"`
	LabelPattern           string            `json:"labelPattern" doc:"label 正则（前端只做提示，服务端为准）"`
	MaxLabelLength         int               `json:"maxLabelLength" doc:"label 最大长度"`
	ReservedLabels         []string          `json:"reservedLabels" doc:"保留 label（创建时拒绝）"`
	Modes                  []string          `json:"modes" enum:"proxy,tunnel" doc:"可选接入模式"`
	Protocols              []string          `json:"protocols" enum:"http,https,tcp" doc:"可选协议"`
	TunnelProtocols        []string          `json:"tunnelProtocols" enum:"http,tcp" doc:"隧道模式可用协议（前端按此渲染，不只依赖 protocols）"`
	TCPPortRange           tcpPortRangeDTO   `json:"tcpPortRange" doc:"TCP 隧道公网端口段（仅 tunnelProtocols 含 tcp 时有效）"`
	PathModes              []string          `json:"pathModes" enum:"prefix,strip" doc:"代理路径拼接模式"`
	BandwidthModes         []string          `json:"bandwidthModes" enum:"fixed,elastic" doc:"带宽分配模式：fixed＝固定预留；elastic＝按权重共享剩余池"`
	DefaultBandwidthKbps   int               `json:"defaultBandwidthKbps" doc:"固定模式新接入点默认带宽（弹性模式不使用）"`
	MinBandwidthKbps       int               `json:"minBandwidthKbps" doc:"固定带宽最小预留（弹性模式不使用）"`
	MaxBandwidthKbps       int               `json:"maxBandwidthKbps" doc:"固定带宽最大预留（弹性模式不使用）"`
	DefaultBandwidthWeight int               `json:"defaultBandwidthWeight" doc:"弹性模式默认权重"`
	MaxBandwidthWeight     int               `json:"maxBandwidthWeight" doc:"弹性权重上限（1–该值）"`
	AccountBandwidthKbps   int               `json:"accountBandwidthKbps" doc:"账号带宽总额度"`
	TurnBandwidthKbps      int               `json:"turnBandwidthKbps" doc:"TURN 预留带宽"`
	AllocatedKbps          int64             `json:"allocatedKbps" doc:"已固定预留的带宽（＝fixedAllocatedKbps，保留字段）"`
	FixedAllocatedKbps     int64             `json:"fixedAllocatedKbps" doc:"已固定预留的带宽（弹性接入点不占额度）"`
	ElasticPoolKbps        int64             `json:"elasticPoolKbps" doc:"弹性共享池（总额度 − TURN 预留 − 固定预留，最小 0）"`
	ElasticWeightTotal     int64             `json:"elasticWeightTotal" doc:"当前生效弹性接入点的权重之和"`
	AvailableKbps          int64             `json:"availableKbps" doc:"剩余可固定预留的带宽（＝elasticPoolKbps）"`
	MaxHeaders             int               `json:"maxHeaders" doc:"每接入点最大自定义头数量"`
	MaxHeaderValueBytes    int               `json:"maxHeaderValueBytes" doc:"单个自定义头值的最大字节数"`
	DefaultTarget          endpointTargetDTO `json:"defaultTarget" doc:"隧道模式默认目标"`
	Frps                   endpointFrpsDTO   `json:"frps" doc:"官方 frps 连接信息"`
	Username               string            `json:"username" doc:"当前账号用户名"`
	LabelSuffix            string            `json:"labelSuffix" doc:"公网地址自动追加的账号后缀（label 后直接拼接，例如 -hiveowner）"`
	Example                string            `json:"example" doc:"fqdn 预览示例（label 已含账号后缀）"`
}

type endpointOptionsOutput struct {
	Body endpointOptionsDTO
}

type endpointBandwidthDTO struct {
	LimitKbps int64 `json:"limitKbps" doc:"账号带宽总额度（kbps）"`
	// AllocatedKbps and FixedKbps carry the same number; AllocatedKbps is kept
	// for compatibility with earlier clients, FixedKbps names the semantics.
	AllocatedKbps      int64 `json:"allocatedKbps" doc:"已固定预留的带宽（＝fixedKbps，保留字段；弹性接入点不占额度）"`
	FixedKbps          int64 `json:"fixedKbps" doc:"已固定预留的带宽（kbps）"`
	ElasticPoolKbps    int64 `json:"elasticPoolKbps" doc:"弹性共享池（总额度 − TURN 预留 − 固定预留，最小 0）"`
	ElasticWeightTotal int64 `json:"elasticWeightTotal" doc:"当前生效弹性接入点的权重之和"`
	TurnKbps           int64 `json:"turnKbps" doc:"TURN 预留带宽（kbps）"`
	AvailableKbps      int64 `json:"availableKbps" doc:"剩余可固定预留的带宽（kbps，＝elasticPoolKbps）"`
}

type endpointBandwidthOutput struct {
	Body endpointBandwidthDTO
}

// ---------------------------------------------------------------------------
// inputs
// ---------------------------------------------------------------------------

type listEndpointsInput struct {
	Page     int    `query:"page" default:"1" doc:"页码（从 1 开始）"`
	PageSize int    `query:"pageSize" default:"20" doc:"每页条数（默认 20，上限 100）"`
	Status   string `query:"status" doc:"状态过滤：active | revoked | expired（省略表示全部）"`
	Mode     string `query:"mode" doc:"模式过滤：proxy | tunnel（省略表示全部）"`
	Search   string `query:"search" doc:"按 label/fqdn/目标模糊搜索"`
	All      bool   `query:"all" doc:"仅 admin：true 时跨账号查看"`
	UserID   string `query:"userId" doc:"仅 admin：按归属账号过滤"`
}

type createEndpointInput struct {
	Body struct {
		Mode             string            `json:"mode" enum:"proxy,tunnel" doc:"接入模式"`
		Label            string            `json:"label" doc:"公网子域 label（小写，2–31 位）"`
		Protocol         string            `json:"protocol,omitempty" enum:"http,https,tcp" doc:"协议；代理模式省略时按 targetUrl 推导，隧道模式默认 http"`
		TargetURL        string            `json:"targetUrl,omitempty" doc:"代理模式：上游 http(s) URL（可含 path，禁 query/fragment）"`
		UpstreamPathMode string            `json:"upstreamPathMode,omitempty" enum:"prefix,strip" doc:"代理模式路径拼接：prefix（默认）或 strip"`
		TargetHost       string            `json:"targetHost,omitempty" doc:"隧道模式：本地服务 host"`
		TargetPort       *int              `json:"targetPort,omitempty" doc:"隧道模式：本地服务端口"`
		Headers          map[string]string `json:"headers,omitempty" doc:"代理模式：自定义请求头（值加密存储，只回显名称）"`
		BandwidthMode    string            `json:"bandwidthMode,omitempty" enum:"fixed,elastic" doc:"带宽分配模式：fixed（默认，固定预留）/ elastic（按权重共享剩余池）"`
		BandwidthKbps    *int              `json:"bandwidthKbps,omitempty" doc:"固定预留带宽（kbps，默认 4000）；弹性模式必须省略或为 0"`
		BandwidthWeight  *int              `json:"bandwidthWeight,omitempty" doc:"弹性权重（1–100，默认 1）；固定模式必须省略或为 1"`
		ExpiresAt        *time.Time        `json:"expiresAt,omitempty" doc:"到期时间（省略/null＝永不过期；过去时间拒绝）"`
	}
}

type endpointIDInput struct {
	ID string `path:"id" doc:"接入点 id"`
}

// optionalTimestamp distinguishes "field absent" from an explicit JSON null in
// PATCH bodies: absent leaves the expiry unchanged, null clears it (never
// expires).
type optionalTimestamp struct {
	Set   bool
	Value *time.Time
}

func (o *optionalTimestamp) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}
	var value time.Time
	if err := value.UnmarshalJSON(data); err != nil {
		return err
	}
	o.Value = &value
	return nil
}

// Schema implements huma.SchemaProvider so the wire shape stays a nullable
// date-time string instead of the wrapper object.
func (optionalTimestamp) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{
		Type:        huma.TypeString,
		Format:      "date-time",
		Nullable:    true,
		Description: "到期时间（null＝永不过期；字段省略＝保持不变）",
	}
}

type updateEndpointInput struct {
	ID   string `path:"id" doc:"接入点 id"`
	Body struct {
		Protocol         *string            `json:"protocol,omitempty" enum:"http,https,tcp" doc:"协议"`
		TargetURL        *string            `json:"targetUrl,omitempty" doc:"代理模式：上游 URL"`
		UpstreamPathMode *string            `json:"upstreamPathMode,omitempty" enum:"prefix,strip" doc:"代理模式：路径拼接"`
		TargetHost       *string            `json:"targetHost,omitempty" doc:"隧道模式：本地 host"`
		TargetPort       *int               `json:"targetPort,omitempty" doc:"隧道模式：本地端口"`
		Headers          *map[string]string `json:"headers,omitempty" doc:"代理模式：整体替换自定义头（{} 清空；省略不改）"`
		BandwidthMode    *string            `json:"bandwidthMode,omitempty" enum:"fixed,elastic" doc:"带宽分配模式（切换即可只改模式：转固定时未给 bandwidthKbps 用默认 4000；转弹性时固定带宽清零）"`
		BandwidthKbps    *int               `json:"bandwidthKbps,omitempty" doc:"固定预留带宽（kbps）；弹性模式下只允许 0"`
		BandwidthWeight  *int               `json:"bandwidthWeight,omitempty" doc:"弹性权重（1–100）；固定模式只允许 1"`
		ExpiresAt        optionalTimestamp  `json:"expiresAt,omitempty" doc:"到期时间（null＝永不过期；字段省略＝保持不变）"`
	}
}

type updateBandwidthInput struct {
	Body struct {
		TurnBandwidthKbps int `json:"turnBandwidthKbps" doc:"TURN 预留带宽（kbps，0–10000000）"`
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerEndpointOperations(humaAPI huma.API, res *resourcesAPI) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-options",
		Method:      http.MethodGet,
		Path:        "/api/endpoints/options",
		Summary:     "接入点选项（单一信源）",
		Description: "返回站点根域、label 规则与保留字、模式/协议/路径模式、带宽分配模式（fixed 固定预留 / elastic 权重共享剩余池）与额度快照（固定已预留、弹性共享池、弹性权重和）、隧道默认目标与官方 frps 信息；前端不得硬编码这些规则。",
		Tags:        []string{"resources", "endpoints"},
		Errors:      []int{401, 403, 500, 503},
	}, res.endpointOptions)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-list",
		Method:      http.MethodGet,
		Path:        "/api/endpoints",
		Summary:     "接入点列表（作用域受控）",
		Description: "普通账号只看自己的接入点；admin 可用 all=true 看全库、userId 按账号过滤；支持状态、模式与搜索过滤。",
		Tags:        []string{"resources", "endpoints"},
		Errors:      []int{400, 401, 403, 500, 503},
	}, res.listEndpoints)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "endpoints-create",
		Method:        http.MethodPost,
		Path:          "/api/endpoints",
		Summary:       "创建接入点",
		Description:   "代理模式校验 http(s) 目标（SSRF/路径穿越/query/fragment）与自定义请求头（值加密）；隧道模式校验本地目标并返回令牌与 frpc 配置（HTTP 或 TCP；TCP 由服务端在端口段内分配 remotePort）。带宽两种分配：fixed（默认）在账号固定额度内原子校验，超额 409 E_BANDWIDTH_EXHAUSTED；elastic 只配权重（1–100），不占额度，按权重共享剩余池。",
		Tags:          []string{"resources", "endpoints"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 409, 503, 500},
	}, res.createEndpoint)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-get",
		Method:      http.MethodGet,
		Path:        "/api/endpoints/{id}",
		Summary:     "接入点详情",
		Description: "属主或 admin 可见；无权限与不存在统一 404；永不含令牌与自定义头值。",
		Tags:        []string{"resources", "endpoints"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, res.getEndpoint)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-update",
		Method:      http.MethodPatch,
		Path:        "/api/endpoints/{id}",
		Summary:     "修改接入点",
		Description: "可改协议/目标/路径模式/自定义头/带宽分配（模式/权重/固定值）/到期；label 与 mode 不可改（改名＝吊销后重建）。fixed→elastic 释放预留，elastic→fixed 重新校验固定额度。隧道修改需重启 frpc 生效（含带宽分配变化）。",
		Tags:        []string{"resources", "endpoints"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, res.updateEndpoint)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-revoke",
		Method:      http.MethodPost,
		Path:        "/api/endpoints/{id}/revoke",
		Summary:     "停用接入点（幂等）",
		Description: "属主或 admin；立即停止公网路由与隧道令牌新登录。已停用时返回 revoked=false，不产生重复审计。",
		Tags:        []string{"resources", "endpoints"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, res.revokeEndpoint)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-release",
		Method:      http.MethodPost,
		Path:        "/api/endpoints/{id}/release",
		Summary:     "释放接入点（revoke 的语义别名）",
		Description: "与 revoke 等效：停用公网路由与令牌；保留记录供审计。",
		Tags:        []string{"resources", "endpoints"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, res.releaseEndpoint)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-rotate-token",
		Method:      http.MethodPost,
		Path:        "/api/endpoints/{id}/rotate-token",
		Summary:     "轮换隧道令牌",
		Description: "仅隧道模式、仅生效中接入点；旧令牌立即失效，新令牌与 frpc 配置在本次响应返回（此后可从凭据接口再次查看）。",
		Tags:        []string{"resources", "endpoints"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, res.rotateEndpointToken)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-credentials",
		Method:      http.MethodGet,
		Path:        "/api/endpoints/{id}/credentials",
		Summary:     "查看接入点凭据（受控回显）",
		Description: "属主或 admin；仅隧道模式。从加密存储解密隧道令牌并返回可直接粘贴的 frpc 配置；无权限与不存在统一 404，proxy 返回 400，早期未保存密文的接入点返回 409 E_CREDENTIAL_NOT_REVEALABLE（轮换一次令牌即可回显）。已停用/过期仍可读取（配置本身不因停用失效）。响应禁止缓存，每次成功查看都写入审计 endpoint.credentials.reveal。",
		Tags:        []string{"resources", "endpoints"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, res.endpointCredentials)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-bandwidth-get",
		Method:      http.MethodGet,
		Path:        "/api/endpoints/bandwidth",
		Summary:     "账号带宽分配总览",
		Description: "返回账号带宽额度、固定已预留（allocatedKbps/fixedKbps）、弹性共享池（elasticPoolKbps）、弹性权重和与 TURN 预留（kbps）。共享池＝总额度 − TURN 预留 − 固定预留；弹性接入点不占额度。",
		Tags:        []string{"resources", "endpoints"},
		Errors:      []int{401, 403, 500, 503},
	}, res.getEndpointBandwidth)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "endpoints-bandwidth-update",
		Method:      http.MethodPut,
		Path:        "/api/endpoints/bandwidth",
		Summary:     "调整 TURN 预留带宽",
		Description: "原子校验 Σ(fixed 接入点) + TURN 预留 ≤ 账号额度（弹性接入点不参与）；超额 409 E_BANDWIDTH_EXHAUSTED。",
		Tags:        []string{"resources", "endpoints"},
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, res.updateEndpointBandwidth)
}

// ---------------------------------------------------------------------------
// record / render helpers
// ---------------------------------------------------------------------------

type endpointRecord struct {
	ID               string
	AccountID        string
	Username         string
	Label            string
	Fqdn             string
	Mode             string
	Protocol         string
	Status           string
	TargetURL        *string
	UpstreamPathMode string
	TargetHost       *string
	TargetPort       *int32
	RemotePort       *int32
	BandwidthKbps    int32
	BandwidthMode    string
	BandwidthWeight  int32
	// EffectiveBandwidthKbps is the currently valid cap (fixed reservation or
	// elastic share). Reads always come from the effective-active aggregation.
	EffectiveBandwidthKbps int32
	ExpiresAt              pgtype.Timestamptz
	CreatedAt              pgtype.Timestamptz
	RevokedAt              pgtype.Timestamptz
	LastSeenAt             pgtype.Timestamptz
}

func endpointRecordFromListRow(row sqlcgen.ListEndpointsRow) endpointRecord {
	return endpointRecord{
		ID: row.ID, AccountID: row.AccountID, Username: row.Username,
		Label: row.Label, Fqdn: row.Fqdn, Mode: row.Mode, Protocol: row.Protocol,
		Status: row.EffectiveStatus, TargetURL: row.TargetUrl,
		UpstreamPathMode: row.UpstreamPathMode, TargetHost: row.TargetHost,
		TargetPort: row.TargetPort, RemotePort: row.RemotePort,
		BandwidthKbps:          row.BandwidthKbps,
		BandwidthMode:          row.BandwidthMode,
		BandwidthWeight:        row.BandwidthWeight,
		EffectiveBandwidthKbps: row.EffectiveBandwidthKbps,
		ExpiresAt:              row.ExpiresAt, CreatedAt: row.CreatedAt,
		RevokedAt: row.RevokedAt, LastSeenAt: row.LastSeenAt,
	}
}

func endpointRecordFromDetailRow(row sqlcgen.GetEndpointByIDRow) endpointRecord {
	return endpointRecord{
		ID: row.ID, AccountID: row.AccountID, Username: row.Username,
		Label: row.Label, Fqdn: row.Fqdn, Mode: row.Mode, Protocol: row.Protocol,
		Status: row.EffectiveStatus, TargetURL: row.TargetUrl,
		UpstreamPathMode: row.UpstreamPathMode, TargetHost: row.TargetHost,
		TargetPort: row.TargetPort, RemotePort: row.RemotePort,
		BandwidthKbps:          row.BandwidthKbps,
		BandwidthMode:          row.BandwidthMode,
		BandwidthWeight:        row.BandwidthWeight,
		EffectiveBandwidthKbps: row.EffectiveBandwidthKbps,
		ExpiresAt:              row.ExpiresAt, CreatedAt: row.CreatedAt,
		RevokedAt: row.RevokedAt, LastSeenAt: row.LastSeenAt,
	}
}

func (r *resourcesAPI) renderEndpoint(rec endpointRecord, headerNames []string) endpointDTO {
	var usernamePtr *string
	if rec.Username != "" {
		value := rec.Username
		usernamePtr = &value
	}
	var targetPort *int
	if rec.TargetPort != nil {
		value := int(*rec.TargetPort)
		targetPort = &value
	}
	var remotePort *int
	if rec.RemotePort != nil {
		value := int(*rec.RemotePort)
		remotePort = &value
	}
	names := headerNames
	if names == nil {
		names = []string{}
	}
	publicURL := r.endpointPublicURL(rec)
	client := ""
	if rec.Mode == site.ModeTunnel {
		// Tunnel endpoints are driven by frpc; proxy endpoints have no client.
		client = "frpc"
	}
	dto := endpointDTO{
		ID:                     rec.ID,
		UserID:                 rec.AccountID,
		Username:               usernamePtr,
		Label:                  rec.Label,
		Fqdn:                   rec.Fqdn,
		URL:                    publicURL,
		PublicURL:              publicURL,
		Mode:                   rec.Mode,
		Protocol:               rec.Protocol,
		Client:                 client,
		Status:                 rec.Status,
		TargetURL:              rec.TargetURL,
		UpstreamPathMode:       rec.UpstreamPathMode,
		TargetHost:             rec.TargetHost,
		TargetPort:             targetPort,
		RemotePort:             remotePort,
		HeaderNames:            names,
		BandwidthKbps:          int(rec.BandwidthKbps),
		BandwidthMode:          bandwidthModeOrDefault(rec.BandwidthMode),
		BandwidthWeight:        bandwidthWeightOrDefault(rec.BandwidthWeight),
		EffectiveBandwidthKbps: int(rec.EffectiveBandwidthKbps),
		ExpiresAt:              timePtr(rec.ExpiresAt),
		CreatedAt:              rec.CreatedAt.Time,
		RevokedAt:              timePtr(rec.RevokedAt),
		LastSeenAt:             timePtr(rec.LastSeenAt),
	}
	if rec.Mode == site.ModeTunnel && rec.TargetHost != nil && targetPort != nil {
		subdomain := endpointSubdomain(rec.Fqdn)
		if rec.Protocol == "tcp" {
			// TCP never traverses the HTTP vhost; do not advertise a subdomain.
			subdomain = ""
		}
		dto.Frpc = &endpointFrpcDTO{
			ServerAddr:    r.cfg.TunnelFrpsServerAddr,
			ServerPort:    r.cfg.TunnelFrpsServerPort,
			TLS:           r.cfg.TunnelFrpsTLS,
			Protocol:      rec.Protocol,
			Fqdn:          rec.Fqdn,
			Subdomain:     subdomain,
			SubdomainHost: r.cfg.SiteDomain,
			ProxyName:     endpointProxyName(rec.ID),
			TargetHost:    *rec.TargetHost,
			TargetPort:    *targetPort,
			RemotePort:    remotePort,
			PublicURL:     publicURL,
			BandwidthKbps: int(rec.EffectiveBandwidthKbps),
		}
	}
	return dto
}

// bandwidthModeOrDefault normalises a zero value (test fixtures / legacy
// records built before the mode existed) to the product default.
func bandwidthModeOrDefault(mode string) string {
	if mode == "" {
		return bandwidth.ModeFixed
	}
	return mode
}

func bandwidthWeightOrDefault(weight int32) int {
	if weight <= 0 {
		return bandwidth.DefaultWeight
	}
	return int(weight)
}

// endpointPublicURL is the address a user should dial. TCP tunnels use the
// frps control host plus the DB-assigned remote port; every other endpoint is
// served by the site vhost over https.
func (r *resourcesAPI) endpointPublicURL(rec endpointRecord) string {
	if rec.Mode == site.ModeTunnel && rec.Protocol == "tcp" && rec.RemotePort != nil {
		return fmt.Sprintf("tcp://%s:%d", r.cfg.TunnelFrpsServerAddr, *rec.RemotePort)
	}
	return "https://" + rec.Fqdn
}

// loadEndpoint resolves an id to a record. Invalid/unknown ids are a uniform
// 404 (no existence disclosure).
func (r *resourcesAPI) loadEndpoint(ctx context.Context, id string) (endpointRecord, *apierr.Error) {
	id = strings.TrimSpace(id)
	if !isValidUUID(id) {
		return endpointRecord{}, notFoundError("接入点不存在")
	}
	row, err := r.api.queries.GetEndpointByID(ctx, id)
	if isNoRows(err) {
		return endpointRecord{}, notFoundError("接入点不存在")
	}
	if err != nil {
		return endpointRecord{}, internalError(r.api.logger, "load endpoint", err)
	}
	return endpointRecordFromDetailRow(row), nil
}

func (r *resourcesAPI) headerNames(ctx context.Context, endpointID string) ([]string, *apierr.Error) {
	names, err := r.api.queries.ListEndpointHeaderNames(ctx, endpointID)
	if err != nil {
		return nil, internalError(r.api.logger, "list endpoint header names", err)
	}
	if names == nil {
		names = []string{}
	}
	return names, nil
}

// ---------------------------------------------------------------------------
// options
// ---------------------------------------------------------------------------

func (r *resourcesAPI) endpointOptions(ctx context.Context, _ *struct{}) (*endpointOptionsOutput, error) {
	if err := requireScope(ctx, "endpoints:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	bandwidthSnapshot, usageErr := r.bandwidthSnapshot(ctx, r.api.queries, snap.AccountID)
	if usageErr != nil {
		return nil, internalError(r.api.logger, "read endpoint bandwidth options", usageErr)
	}
	username := strings.TrimSpace(snap.Account.Username)
	labelSuffix := endpointLabelSuffix(username)
	example := fmt.Sprintf("my-app%s.%s", labelSuffix, r.cfg.SiteDomain)
	return &endpointOptionsOutput{Body: endpointOptionsDTO{
		SiteDomain:      r.cfg.SiteDomain,
		LabelPattern:    `^[a-z0-9][a-z0-9-]{1,30}$`,
		MaxLabelLength:  site.EndpointLabelMaxLength,
		ReservedLabels:  site.ReservedLabels(),
		Modes:           []string{site.ModeProxy, site.ModeTunnel},
		Protocols:       []string{"http", "https", "tcp"},
		TunnelProtocols: r.cfg.tunnelProtocols(),
		TCPPortRange: tcpPortRangeDTO{
			Start: r.cfg.TunnelTCPPortMin,
			End:   r.cfg.TunnelTCPPortMax,
			Count: r.cfg.TunnelTCPPortMax - r.cfg.TunnelTCPPortMin + 1,
			Ready: r.cfg.TunnelTCPEnabled,
		},
		PathModes:              []string{site.PathModePrefix, site.PathModeStrip},
		BandwidthModes:         bandwidth.Modes(),
		DefaultBandwidthKbps:   defaultEndpointBandwidthKbps,
		MinBandwidthKbps:       minEndpointBandwidthKbps,
		MaxBandwidthKbps:       maxEndpointBandwidthKbps,
		DefaultBandwidthWeight: bandwidth.DefaultWeight,
		MaxBandwidthWeight:     bandwidth.MaxWeight,
		AccountBandwidthKbps:   int(bandwidthSnapshot.LimitKbps),
		TurnBandwidthKbps:      int(bandwidthSnapshot.TurnKbps),
		AllocatedKbps:          bandwidthSnapshot.AllocatedKbps,
		FixedAllocatedKbps:     bandwidthSnapshot.FixedKbps,
		ElasticPoolKbps:        bandwidthSnapshot.ElasticPoolKbps,
		ElasticWeightTotal:     bandwidthSnapshot.ElasticWeightTotal,
		AvailableKbps:          bandwidthSnapshot.AvailableKbps,
		MaxHeaders:             site.MaxEndpointHeaders,
		MaxHeaderValueBytes:    site.MaxHeaderValueBytes,
		DefaultTarget: endpointTargetDTO{
			Host: r.cfg.TunnelDefaultTargetHost,
			Port: r.cfg.TunnelDefaultTargetPort,
		},
		Frps: endpointFrpsDTO{
			ServerAddr: r.cfg.TunnelFrpsServerAddr,
			ServerPort: r.cfg.TunnelFrpsServerPort,
			TLS:        r.cfg.TunnelFrpsTLS,
		},
		Username:    username,
		LabelSuffix: labelSuffix,
		Example:     example,
	}}, nil
}

// ---------------------------------------------------------------------------
// address + credential helpers
// ---------------------------------------------------------------------------

// endpointLabelSuffix is the account part appended to the user's label. The
// 2026-11-13 product decision restored the legacy account-scoped address space:
// `<label>-<username>.<root>` (username is globally unique and DNS-safe:
// ^[a-z0-9]{3,30}$).
func endpointLabelSuffix(username string) string {
	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" {
		return ""
	}
	return "-" + username
}

// buildEndpointFqdn joins the validated user label with the account suffix and
// the site root, enforcing the DNS single-label bound (63) that the site data
// plane parses. The label segment keeps the published 2..31 rule; only the
// server-added suffix can widen the first label.
func buildEndpointFqdn(label, username, siteDomain string) (string, *apierr.Error) {
	label = strings.ToLower(strings.TrimSpace(label))
	subdomain := label + endpointLabelSuffix(username)
	if len(subdomain) > site.SiteHostMaxLabelLength {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"公网地址前缀过长：拼接账号名后超过 63 个字符").
			WithHint(fmt.Sprintf("拼接后的公网地址单级最长 %d 个字符；本账号自动追加 %q，label 可用长度上限为 %d 个字符",
				site.SiteHostMaxLabelLength, endpointLabelSuffix(username),
				site.SiteHostMaxLabelLength-len(endpointLabelSuffix(username)))).
			WithDetails(apierr.Detail{Message: "拼接后单级域名超长", Location: "body.label"})
	}
	fqdn := subdomain + "." + siteDomain
	if len(fqdn) > 253 {
		return "", validationError("域名过长", "body.label")
	}
	return fqdn, nil
}

// endpointSubdomain is the first DNS label of an endpoint's public host — the
// routing key shared by the site gateway (fqdn resolution) and the frps
// subdomain check. It is derived from the stored fqdn, never re-synthesised.
func endpointSubdomain(fqdn string) string {
	if index := strings.IndexByte(fqdn, '.'); index > 0 {
		return fqdn[:index]
	}
	return fqdn
}

// endpointTokenParams seals a freshly minted tunnel token for controlled
// reveal and returns the atomic (hash, sealed) update. Without AUTH_SECRET the
// row would be un-revealable forever, so callers fail closed instead.
func (r *resourcesAPI) endpointTokenParams(endpointID, token string) (sqlcgen.UpdateEndpointTokenParams, *apierr.Error) {
	if len(r.cfg.HeaderKey) != endpointcrypto.KeySize {
		return sqlcgen.UpdateEndpointTokenParams{}, internalError(r.api.logger,
			"seal endpoint token", endpointcrypto.ErrInvalidKey)
	}
	sealed, err := endpointcrypto.Encrypt(r.cfg.HeaderKey, []byte(token),
		endpointcrypto.TunnelTokenAAD(endpointID))
	if err != nil {
		return sqlcgen.UpdateEndpointTokenParams{}, internalError(r.api.logger, "seal endpoint token", err)
	}
	return sqlcgen.UpdateEndpointTokenParams{
		TokenHash:   hashToken(token),
		TokenSealed: sealed,
		EndpointID:  endpointID,
	}, nil
}

// ---------------------------------------------------------------------------
// list
// ---------------------------------------------------------------------------

func (r *resourcesAPI) listEndpoints(ctx context.Context, in *listEndpointsInput) (*endpointsPageOutput, error) {
	if err := requireScope(ctx, "endpoints:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	if _, _, scopeErr := resolveScope(ctx, in.All); scopeErr != nil {
		return nil, scopeErr
	}
	admin := isAdmin(snap)

	requestedUserID := strings.TrimSpace(in.UserID)
	if requestedUserID != "" && !admin {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能查看自己的接入点").
			WithHint("userId 过滤仅管理员可用").WithAction("请去掉 userId 参数或联系管理员")
	}
	if requestedUserID != "" && !isValidUUID(requestedUserID) {
		return nil, validationError("userId 非法", "query.userId")
	}

	var filterAccountID *string
	switch {
	case requestedUserID != "":
		filterAccountID = &requestedUserID
	case admin && in.All:
		filterAccountID = nil
	default:
		filterAccountID = &snap.AccountID
	}

	status := strings.TrimSpace(in.Status)
	if status != "" && status != "active" && status != "revoked" && status != "expired" {
		return nil, validationError("参数校验失败：status 非法", "query.status")
	}
	var statusFilter *string
	if status != "" {
		statusFilter = &status
	}
	mode := strings.TrimSpace(in.Mode)
	if mode != "" && mode != site.ModeProxy && mode != site.ModeTunnel {
		return nil, validationError("参数校验失败：mode 非法", "query.mode")
	}
	var modeFilter *string
	if mode != "" {
		modeFilter = &mode
	}
	search := strings.TrimSpace(in.Search)
	if len(search) > 64 {
		return nil, validationError("搜索词过长（最多 64 字符）", "query.search")
	}
	var searchFilter *string
	if search != "" {
		searchFilter = &search
	}

	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	tx, txErr := r.api.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin endpoints list transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	total, err := qtx.CountEndpoints(ctx, sqlcgen.CountEndpointsParams{
		AccountID: filterAccountID,
		Status:    statusFilter,
		Mode:      modeFilter,
		Search:    searchFilter,
	})
	if err != nil {
		return nil, internalError(r.api.logger, "count endpoints", err)
	}
	rows, err := qtx.ListEndpoints(ctx, sqlcgen.ListEndpointsParams{
		AccountID: filterAccountID,
		Status:    statusFilter,
		Mode:      modeFilter,
		Search:    searchFilter,
		Page:      int32(page),
		PageSize:  int32(pageSize),
	})
	if err != nil {
		return nil, internalError(r.api.logger, "list endpoints", err)
	}
	// Batch header names for the page (proxy endpoints only) instead of one
	// query per row; reading inside the transaction keeps the page and its
	// header names on the same snapshot.
	proxyIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Mode == site.ModeProxy {
			proxyIDs = append(proxyIDs, row.ID)
		}
	}
	headerNamesByEndpoint := make(map[string][]string, len(proxyIDs))
	if len(proxyIDs) > 0 {
		headerRows, headerErr := qtx.ListEndpointHeaderNamesForEndpoints(ctx, proxyIDs)
		if headerErr != nil {
			return nil, internalError(r.api.logger, "list endpoint header names", headerErr)
		}
		for _, headerRow := range headerRows {
			headerNamesByEndpoint[headerRow.EndpointID] = append(headerNamesByEndpoint[headerRow.EndpointID], headerRow.Name)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit endpoints list transaction", err)
	}

	items := make([]endpointDTO, 0, len(rows))
	for _, row := range rows {
		rec := endpointRecordFromListRow(row)
		var names []string
		if rec.Mode == site.ModeProxy {
			names = headerNamesByEndpoint[rec.ID]
			if names == nil {
				names = []string{}
			}
		}
		items = append(items, r.renderEndpoint(rec, names))
	}
	return &endpointsPageOutput{Body: endpointsPageResponse{
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Items:    items,
	}}, nil
}

// ---------------------------------------------------------------------------
// create
// ---------------------------------------------------------------------------

type headerPair struct {
	Name  string
	Value string
}

func validateEndpointHeaderSet(raw map[string]string) ([]headerPair, *apierr.Error) {
	if len(raw) > site.MaxEndpointHeaders {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			fmt.Sprintf("自定义请求头最多 %d 个", site.MaxEndpointHeaders)).
			WithDetails(apierr.Detail{Message: "请求头数量超限", Location: "body.headers"})
	}
	// Deterministic order (insert order and audit meta must not depend on map
	// iteration).
	rawNames := make([]string, 0, len(raw))
	for name := range raw {
		rawNames = append(rawNames, name)
	}
	sort.Strings(rawNames)

	seen := make(map[string]bool, len(raw))
	total := 0
	out := make([]headerPair, 0, len(raw))
	for _, rawName := range rawNames {
		name, ok := site.ValidateHeaderName(rawName)
		if !ok {
			message := "请求头名称不合法"
			if site.IsForbiddenRequestHeader(rawName) {
				message = "该请求头禁止由接入点注入"
			}
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, message).
				WithHint("禁止 Host/Authorization/Cookie/X-Forwarded-*/Content-Length 等敏感或协议头").
				WithDetails(apierr.Detail{Message: "请求头名称不合法：" + rawName, Location: "body.headers"})
		}
		if seen[name] {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "自定义请求头重复（名称大小写不敏感）").
				WithDetails(apierr.Detail{Message: "重复的请求头：" + name, Location: "body.headers"})
		}
		seen[name] = true
		value := raw[rawName]
		if value == "" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "自定义请求头值不能为空").
				WithHint("要移除已配置的头，请通过 PATCH 整体替换 headers").
				WithDetails(apierr.Detail{Message: "请求头值为空：" + name, Location: "body.headers"})
		}
		if len(value) > site.MaxHeaderValueBytes {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				fmt.Sprintf("自定义请求头值过长（最多 %d 字节）", site.MaxHeaderValueBytes)).
				WithDetails(apierr.Detail{Message: "请求头值过长：" + name, Location: "body.headers"})
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "自定义请求头值包含非法控制字符").
				WithDetails(apierr.Detail{Message: "请求头值含 CR/LF/NUL：" + name, Location: "body.headers"})
		}
		total += len(name) + len(value)
		out = append(out, headerPair{Name: name, Value: value})
	}
	if total > site.MaxHeaderTotalBytes {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			fmt.Sprintf("自定义请求头总量过长（最多 %d 字节）", site.MaxHeaderTotalBytes)).
			WithDetails(apierr.Detail{Message: "请求头总量超限", Location: "body.headers"})
	}
	return out, nil
}

func (r *resourcesAPI) insertEndpointHeaders(ctx context.Context, q *sqlcgen.Queries, endpointID string, headers []headerPair) *apierr.Error {
	if len(headers) == 0 {
		return nil
	}
	if len(r.cfg.HeaderKey) != endpointcrypto.KeySize {
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"自定义请求头加密未配置（AUTH_SECRET），请联系管理员").
			WithAction("请联系管理员配置 AUTH_SECRET")
	}
	for _, header := range headers {
		sealed, err := endpointcrypto.Encrypt(
			r.cfg.HeaderKey, []byte(header.Value), endpointcrypto.HeaderAAD(endpointID, header.Name))
		if err != nil {
			return internalError(r.api.logger, "encrypt endpoint header", err)
		}
		if err := q.InsertEndpointHeader(ctx, sqlcgen.InsertEndpointHeaderParams{
			EndpointID: endpointID,
			Name:       header.Name,
			ValueEnc:   sealed,
		}); err != nil {
			return internalError(r.api.logger, "insert endpoint header", err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// bandwidth allocation validation
// ---------------------------------------------------------------------------

// endpointBandwidthAllocation is the validated (mode, weight, fixed kbps)
// triple the database constraints require.
type endpointBandwidthAllocation struct {
	Mode      string
	Weight    int
	FixedKbps int
}

func bandwidthModeError(location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "带宽分配模式不合法").
		WithHint(fmt.Sprintf("bandwidthMode 只能是 %s（固定预留）或 %s（按权重共享剩余池）",
			bandwidth.ModeFixed, bandwidth.ModeElastic)).
		WithDetails(apierr.Detail{Message: "bandwidthMode 非法", Location: location})
}

func bandwidthWeightError(location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation,
		fmt.Sprintf("弹性权重须在 %d–%d 之间", bandwidth.MinWeight, bandwidth.MaxWeight)).
		WithDetails(apierr.Detail{Message: "bandwidthWeight 超出范围", Location: location})
}

func fixedBandwidthError(location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation,
		fmt.Sprintf("固定带宽须在 %d–%d kbps 之间", minEndpointBandwidthKbps, maxEndpointBandwidthKbps)).
		WithDetails(apierr.Detail{Message: "带宽超出允许范围", Location: location})
}

// elasticFixedValueError rejects a fixed value on an elastic endpoint instead of
// silently ignoring it: the user's intent (reserve exactly N) cannot be honoured
// by the shared-pool mode.
func elasticFixedValueError(location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation,
		"弹性带宽不接受固定带宽值").
		WithHint("弹性接入点按权重共享剩余池；如需固定预留请把 bandwidthMode 设为 fixed").
		WithDetails(apierr.Detail{Message: "弹性模式下 bandwidthKbps 必须省略或为 0", Location: location})
}

func fixedWeightError(location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation,
		"固定带宽模式权重必须为 1").
		WithHint("权重只对弹性接入点有意义；如需按权重共享，请把 bandwidthMode 设为 elastic").
		WithDetails(apierr.Detail{Message: "固定模式下 bandwidthWeight 只能为 1", Location: location})
}

// resolveCreateBandwidth normalises a create body into the triple the schema
// accepts. fixed is the default; elastic defaults to weight 1 and never carries
// a fixed reservation.
func resolveCreateBandwidth(modeRaw string, kbps *int, weight *int) (endpointBandwidthAllocation, *apierr.Error) {
	mode := strings.TrimSpace(modeRaw)
	if mode == "" {
		mode = bandwidth.ModeFixed
	}
	if !bandwidth.ValidMode(mode) {
		return endpointBandwidthAllocation{}, bandwidthModeError("body.bandwidthMode")
	}
	if mode == bandwidth.ModeElastic {
		if kbps != nil && *kbps != 0 {
			return endpointBandwidthAllocation{}, elasticFixedValueError("body.bandwidthKbps")
		}
		value := bandwidth.DefaultWeight
		if weight != nil {
			if *weight < bandwidth.MinWeight || *weight > bandwidth.MaxWeight {
				return endpointBandwidthAllocation{}, bandwidthWeightError("body.bandwidthWeight")
			}
			value = *weight
		}
		return endpointBandwidthAllocation{Mode: mode, Weight: value, FixedKbps: 0}, nil
	}

	fixedKbps := defaultEndpointBandwidthKbps
	if kbps != nil {
		fixedKbps = *kbps
	}
	if fixedKbps < minEndpointBandwidthKbps || fixedKbps > maxEndpointBandwidthKbps {
		return endpointBandwidthAllocation{}, fixedBandwidthError("body.bandwidthKbps")
	}
	if weight != nil && *weight != bandwidth.DefaultWeight {
		return endpointBandwidthAllocation{}, fixedWeightError("body.bandwidthWeight")
	}
	return endpointBandwidthAllocation{Mode: bandwidth.ModeFixed, Weight: bandwidth.DefaultWeight, FixedKbps: fixedKbps}, nil
}

// resolveUpdateBandwidth merges a PATCH body with the stored allocation and
// validates the result. A mode switch is self-contained: elastic→fixed without
// bandwidthKbps applies the create default, fixed→elastic zeroes the
// reservation and keeps/replaces the weight.
func resolveUpdateBandwidth(existing endpointRecord, modeRaw *string, kbps *int, weight *int) (endpointBandwidthAllocation, *apierr.Error) {
	mode := bandwidthModeOrDefault(existing.BandwidthMode)
	weightValue := bandwidthWeightOrDefault(existing.BandwidthWeight)
	fixedKbps := int(existing.BandwidthKbps)
	modeChanged := false
	if modeRaw != nil {
		next := strings.TrimSpace(*modeRaw)
		if !bandwidth.ValidMode(next) {
			return endpointBandwidthAllocation{}, bandwidthModeError("body.bandwidthMode")
		}
		modeChanged = next != mode
		mode = next
	}

	if mode == bandwidth.ModeElastic {
		if kbps != nil && *kbps != 0 {
			return endpointBandwidthAllocation{}, elasticFixedValueError("body.bandwidthKbps")
		}
		fixedKbps = 0
		if weight != nil {
			if *weight < bandwidth.MinWeight || *weight > bandwidth.MaxWeight {
				return endpointBandwidthAllocation{}, bandwidthWeightError("body.bandwidthWeight")
			}
			weightValue = *weight
		} else if modeChanged {
			// Coming from fixed the stored weight is the fixed sentinel 1.
			weightValue = bandwidth.DefaultWeight
		}
		return endpointBandwidthAllocation{Mode: mode, Weight: weightValue, FixedKbps: 0}, nil
	}

	if weight != nil && *weight != bandwidth.DefaultWeight {
		return endpointBandwidthAllocation{}, fixedWeightError("body.bandwidthWeight")
	}
	weightValue = bandwidth.DefaultWeight
	switch {
	case kbps != nil:
		if *kbps < minEndpointBandwidthKbps || *kbps > maxEndpointBandwidthKbps {
			return endpointBandwidthAllocation{}, fixedBandwidthError("body.bandwidthKbps")
		}
		fixedKbps = *kbps
	case modeChanged:
		// elastic → fixed without an explicit value: use the create default.
		fixedKbps = defaultEndpointBandwidthKbps
	}
	if fixedKbps < minEndpointBandwidthKbps || fixedKbps > maxEndpointBandwidthKbps {
		return endpointBandwidthAllocation{}, fixedBandwidthError("body.bandwidthKbps")
	}
	return endpointBandwidthAllocation{Mode: bandwidth.ModeFixed, Weight: bandwidth.DefaultWeight, FixedKbps: fixedKbps}, nil
}

func (r *resourcesAPI) createEndpoint(ctx context.Context, in *createEndpointInput) (*endpointCreateOutput, error) {
	if err := requireScope(ctx, "endpoints:write"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}

	mode := strings.TrimSpace(in.Body.Mode)
	if mode != site.ModeProxy && mode != site.ModeTunnel {
		return nil, validationError("参数校验失败：mode 须为 proxy 或 tunnel", "body.mode")
	}
	label, ok := site.ValidateLabel(in.Body.Label)
	if !ok {
		message := "label 不合法"
		if site.LabelReserved(in.Body.Label) {
			message = "该 label 被系统保留，请更换"
		}
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, message).
			WithHint(fmt.Sprintf("label 规则：%s（2–31 位小写字母/数字/连字符，结尾不得为连字符）", `^[a-z0-9][a-z0-9-]{1,30}$`)).
			WithDetails(apierr.Detail{Message: "label 不合法", Location: "body.label"})
	}
	fqdn, fqdnErr := buildEndpointFqdn(label, snap.Account.Username, r.cfg.SiteDomain)
	if fqdnErr != nil {
		return nil, fqdnErr
	}

	allocation, allocationErr := resolveCreateBandwidth(
		in.Body.BandwidthMode, in.Body.BandwidthKbps, in.Body.BandwidthWeight)
	if allocationErr != nil {
		return nil, allocationErr
	}

	expiresAt, expiryErr := validateEndpointExpiry(in.Body.ExpiresAt, time.Now())
	if expiryErr != nil {
		return nil, expiryErr
	}

	params := sqlcgen.CreateEndpointParams{
		AccountID:       snap.AccountID,
		Label:           label,
		Fqdn:            fqdn,
		Mode:            mode,
		BandwidthKbps:   int32(allocation.FixedKbps),
		BandwidthMode:   allocation.Mode,
		BandwidthWeight: int32(allocation.Weight),
		ExpiresAt:       expiresAt,
	}
	var headers []headerPair
	var token string
	needsTCPPort := false
	switch mode {
	case site.ModeProxy:
		target, err := site.ValidateUpstreamTarget(in.Body.TargetURL, r.cfg.MaxTargetLength)
		if err != nil {
			return nil, invalidTargetError(err)
		}
		pathMode := strings.TrimSpace(in.Body.UpstreamPathMode)
		if pathMode == "" {
			pathMode = site.PathModePrefix
		}
		if pathMode != site.PathModePrefix && pathMode != site.PathModeStrip {
			return nil, validationError("参数校验失败：upstreamPathMode 须为 prefix 或 strip", "body.upstreamPathMode")
		}
		protocol := strings.TrimSpace(in.Body.Protocol)
		if protocol == "" {
			protocol = strings.ToLower(target.Scheme)
		}
		if protocol != "http" && protocol != "https" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"代理模式协议须与 targetUrl 的 http(s) scheme 一致").
				WithDetails(apierr.Detail{Message: "代理模式仅支持 http/https", Location: "body.protocol"})
		}
		if protocol != strings.ToLower(target.Scheme) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"代理模式协议与 targetUrl 的 scheme 不一致").
				WithDetails(apierr.Detail{Message: "protocol 与 targetUrl 不一致", Location: "body.protocol"})
		}
		if len(in.Body.TargetHost) > 0 || in.Body.TargetPort != nil {
			return nil, validationError("代理模式不允许设置 targetHost/targetPort", "body.targetHost")
		}
		var headersErr *apierr.Error
		headers, headersErr = validateEndpointHeaderSet(in.Body.Headers)
		if headersErr != nil {
			return nil, headersErr
		}
		targetValue := target.String()
		params.Protocol = protocol
		params.TargetUrl = &targetValue
		params.UpstreamPathMode = pathMode
	case site.ModeTunnel:
		if strings.TrimSpace(in.Body.TargetURL) != "" || len(in.Body.Headers) > 0 {
			return nil, validationError("隧道模式不允许设置 targetUrl/headers", "body.targetUrl")
		}
		protocol := strings.TrimSpace(in.Body.Protocol)
		if protocol == "" {
			protocol = "http"
		}
		if protocol != "http" && protocol != "tcp" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"隧道模式仅支持 http 或 tcp 协议").
				WithDetails(apierr.Detail{Message: "隧道协议仅支持 http/tcp", Location: "body.protocol"})
		}
		if protocol == "tcp" && !r.cfg.TunnelTCPEnabled {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"TCP 隧道暂未开放").
				WithHint("TCP 隧道需要 frps allowPorts 与防火墙端口段批准").
				WithDetails(apierr.Detail{Message: "TCP 隧道未启用", Location: "body.protocol"})
		}
		targetHostRaw := strings.TrimSpace(in.Body.TargetHost)
		if targetHostRaw == "" {
			targetHostRaw = r.cfg.TunnelDefaultTargetHost
		}
		targetHost, valid := validateTunnelTargetHost(targetHostRaw)
		if !valid {
			return nil, validationError("目标主机须为合法主机名或 IP（不含端口/路径）", "body.targetHost")
		}
		targetPort := r.cfg.TunnelDefaultTargetPort
		if in.Body.TargetPort != nil {
			targetPort = *in.Body.TargetPort
		}
		if !validateTunnelTargetPort(targetPort) {
			return nil, validationError("目标端口须为 1–65535 的整数", "body.targetPort")
		}
		minted, mintErr := randomToken(32)
		if mintErr != nil {
			return nil, internalError(r.api.logger, "mint endpoint token", mintErr)
		}
		token = minted
		hash := hashToken(token)
		port := int32(targetPort)
		params.Protocol = protocol
		params.UpstreamPathMode = site.PathModePrefix
		params.TargetHost = &targetHost
		params.TargetPort = &port
		params.TokenHash = &hash
		needsTCPPort = protocol == "tcp"
	}

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin endpoint create transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	// Serialise bandwidth checks per account (Node-era advisory-lock pattern).
	if _, lockErr := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1::text))`, snap.AccountID); lockErr != nil {
		return nil, internalError(r.api.logger, "lock endpoint bandwidth", lockErr)
	}
	// Expired-but-still-'active' rows must not hold the global partial unique
	// index (the data plane treats them as inactive; the row only needs the
	// status normalised for registration).
	if _, sweepErr := qtx.ExpireAllStaleEndpoints(ctx); sweepErr != nil {
		return nil, internalError(r.api.logger, "expire stale endpoints", sweepErr)
	}
	if _, err := qtx.GetActiveEndpointByFQDN(ctx, fqdn); err == nil {
		return nil, conflictError("该公网地址已被占用")
	} else if !isNoRows(err) {
		return nil, internalError(r.api.logger, "pre-check active endpoint fqdn", err)
	}
	if _, err := qtx.GetActiveEndpointByAccountLabel(ctx, sqlcgen.GetActiveEndpointByAccountLabelParams{
		AccountID: snap.AccountID,
		Label:     label,
	}); err == nil {
		return nil, conflictError("该账号已有同名接入点")
	} else if !isNoRows(err) {
		return nil, internalError(r.api.logger, "pre-check active endpoint label", err)
	}
	if err := r.ensureBandwidthAvailable(ctx, qtx, snap.AccountID, int64(allocation.FixedKbps), 0); err != nil {
		return nil, err
	}
	if needsTCPPort {
		if _, lockErr := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('hive:endpoint:tcp-port'))`); lockErr != nil {
			return nil, internalError(r.api.logger, "lock tcp port allocator", lockErr)
		}
		port, allocErr := r.allocateTunnelTCPPort(ctx, qtx)
		if allocErr != nil {
			return nil, allocErr
		}
		params.RemotePort = &port
	}

	created, insertErr := qtx.CreateEndpoint(ctx, params)
	if insertErr != nil {
		if constraint, isUnique := uniqueViolation(insertErr); isUnique {
			switch constraint {
			case "endpoints_active_fqdn_uq":
				return nil, conflictError("该公网地址已被占用")
			case "endpoints_active_account_label_uq":
				return nil, conflictError("该账号已有同名接入点")
			case "endpoints_active_remote_port_uq":
				return nil, conflictError("TCP 端口刚被占用，请重试")
			default:
				// A token-hash collision is a 256-bit event: infrastructure
				// failure, not a user conflict.
				return nil, internalError(r.api.logger, "create endpoint: unique violation", insertErr)
			}
		}
		if constraint, isCheck := constraintViolation(insertErr); isCheck {
			return nil, internalError(r.api.logger, "create endpoint: check violation "+constraint, insertErr)
		}
		return nil, internalError(r.api.logger, "create endpoint", insertErr)
	}

	if mode == site.ModeTunnel {
		// The row id only exists after the insert, and the reveal ciphertext is
		// bound to it (AAD), so the sealed copy is written in the same
		// transaction right after: a tunnel token is never only-once again.
		tokenParams, sealErr := r.endpointTokenParams(created.ID, token)
		if sealErr != nil {
			return nil, sealErr
		}
		if _, updateErr := qtx.UpdateEndpointToken(ctx, tokenParams); updateErr != nil {
			return nil, internalError(r.api.logger, "store sealed endpoint token", updateErr)
		}
	}

	if err := r.insertEndpointHeaders(ctx, qtx, created.ID, headers); err != nil {
		return nil, err
	}

	headerNames := make([]string, 0, len(headers))
	for _, header := range headers {
		headerNames = append(headerNames, header.Name)
	}
	// The elastic share is only knowable after the write (this row now counts in
	// the weight sum), so read the pool inside the same transaction.
	pool, poolErr := r.bandwidthPool(ctx, qtx, snap.AccountID)
	if poolErr != nil {
		return nil, poolErr
	}
	effectiveKbps := pool.EffectiveKbps(allocation.Mode, allocation.FixedKbps, allocation.Weight)
	meta := requestMetaFrom(ctx)
	auditMeta := map[string]any{
		"endpointId":             created.ID,
		"fqdn":                   created.Fqdn,
		"label":                  created.Label,
		"mode":                   created.Mode,
		"protocol":               created.Protocol,
		"bandwidthMode":          created.BandwidthMode,
		"bandwidthWeight":        created.BandwidthWeight,
		"bandwidthKbps":          created.BandwidthKbps,
		"effectiveBandwidthKbps": effectiveKbps,
		"headerNames":            headerNames,
	}
	if created.TargetUrl != nil {
		auditMeta["targetUrl"] = *created.TargetUrl
	}
	if created.TargetHost != nil {
		auditMeta["targetHost"] = *created.TargetHost
		auditMeta["targetPort"] = *created.TargetPort
	}
	if created.RemotePort != nil {
		auditMeta["remotePort"] = *created.RemotePort
		auditMeta["publicUrl"] = r.endpointPublicURL(endpointRecord{
			Fqdn: created.Fqdn, Mode: created.Mode, Protocol: created.Protocol, RemotePort: created.RemotePort,
		})
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "endpoint.create",
		TargetKind: "endpoint",
		TargetID:   &created.ID,
		Summary:    audit.Summary("endpoint.create", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta:       auditMeta,
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit endpoint create", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit endpoint create transaction", err)
	}
	r.invalidateRoute(fqdn)

	// Reload so the response carries the same effective share the list/detail
	// reads compute (SQL is the read path's single source).
	rec, recErr := r.loadEndpoint(ctx, created.ID)
	if recErr != nil {
		return nil, recErr
	}
	out := &endpointCreateOutput{
		CacheControl: "no-store",
		Body: endpointCreateResponse{
			Endpoint: r.renderEndpoint(rec, headerNamesForProxy(mode, headerNames)),
		},
	}
	if mode == site.ModeTunnel {
		out.Body.Token = &token
		remotePort := 0
		if created.RemotePort != nil {
			remotePort = int(*created.RemotePort)
		}
		toml := renderFrpcToml(
			r.cfg.TunnelFrpsServerAddr, r.cfg.TunnelFrpsServerPort, r.cfg.TunnelFrpsTLS,
			created.ID, endpointProxyName(created.ID), endpointSubdomain(created.Fqdn), token,
			*created.TargetHost, int(*created.TargetPort), created.Protocol, remotePort,
			effectiveKbps,
		)
		out.Body.FrpcToml = &toml
	}
	return out, nil
}

func headerNamesForProxy(mode string, names []string) []string {
	if mode != site.ModeProxy {
		return nil
	}
	return names
}

// invalidTargetError maps the shared SSRF/path policy to a 400 without echoing
// the blocked address to the client.
func invalidTargetError(err error) *apierr.Error {
	hint := "目标须为公网可访问的 http(s) URL；内网/回环/云元数据地址一律拒绝（内网服务请使用隧道模式）"
	if strings.Contains(err.Error(), "query") {
		hint = "targetUrl 不能携带 query string；如需固定查询参数请使用自定义请求头或在应用层处理"
	}
	if strings.Contains(err.Error(), "fragment") {
		hint = "targetUrl 不能携带 fragment"
	}
	if strings.Contains(err.Error(), "path") {
		hint = "targetUrl 的 path 不能包含 ..、反斜杠或控制字符"
	}
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "目标地址不合法或不允许").
		WithHint(hint).
		WithDetails(apierr.Detail{Message: "targetUrl 未通过安全校验", Location: "body.targetUrl"})
}

// validateEndpointExpiry normalises an optional absolute expiry. A past time is
// rejected; nil means "never expires".
func validateEndpointExpiry(raw *time.Time, now time.Time) (pgtype.Timestamptz, *apierr.Error) {
	if raw == nil {
		return pgtype.Timestamptz{}, nil
	}
	if !raw.After(now) {
		return pgtype.Timestamptz{}, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"到期时间必须晚于当前时间（留空表示永不过期）").
			WithDetails(apierr.Detail{Message: "expiresAt 不能是过去时间", Location: "body.expiresAt"})
	}
	return pgtype.Timestamptz{Time: raw.UTC(), Valid: true}, nil
}

// bandwidthExhaustedError builds the 409 contract for over-allocation with a
// human-readable breakdown (numbers only; never credentials).
func bandwidthExhaustedError(limit, fixed, requested, turn int64) *apierr.Error {
	available := limit - fixed - turn
	if available < 0 {
		available = 0
	}
	return apierr.New(http.StatusConflict, apierr.CodeBandwidthExhausted,
		"账号带宽额度不足，无法完成本次固定预留").
		WithHint(fmt.Sprintf("额度 %d kbps；已固定预留 %d kbps；TURN 预留 %d kbps；本次需要 %d kbps；可用 %d kbps（弹性接入点不占额度）",
			limit, fixed, turn, requested, available)).
		WithAction("先降低其它固定接入点带宽或 TURN 预留，或改用弹性带宽（按权重共享剩余池）").
		WithDetails(apierr.Detail{Message: "请求的固定带宽超过账号剩余额度", Location: "body.bandwidthKbps"})
}

// bandwidthPool reads the account-level allocation state inside the caller's
// transaction (or the shared pool for read-only snapshots).
func (r *resourcesAPI) bandwidthPool(ctx context.Context, q *sqlcgen.Queries, accountID string) (bandwidth.Pool, error) {
	account, err := q.GetAccountBandwidth(ctx, accountID)
	if err != nil {
		return bandwidth.Pool{}, err
	}
	usage, err := q.GetAccountEndpointBandwidthUsage(ctx, accountID)
	if err != nil {
		return bandwidth.Pool{}, err
	}
	return bandwidth.Pool{
		LimitKbps:          int64(account.BandwidthKbps),
		TurnKbps:           int64(account.TurnBandwidthKbps),
		FixedKbps:          usage.FixedKbps,
		ElasticWeightTotal: usage.ElasticWeightTotal,
	}, nil
}

// ensureBandwidthAvailable checks Σ(fixed endpoints) + TURN reservation +
// requested ≤ account limit. Elastic endpoints reserve nothing and are not part
// of the sum. `excludeFixed` is the fixed contribution of the endpoint being
// updated (0 on create), so a PATCH does not double-count its old reservation.
func (r *resourcesAPI) ensureBandwidthAvailable(ctx context.Context, q *sqlcgen.Queries, accountID string, requestedFixed int64, excludeFixed int64) *apierr.Error {
	pool, err := r.bandwidthPool(ctx, q, accountID)
	if err != nil {
		return internalError(r.api.logger, "read account bandwidth pool", err)
	}
	fixed := pool.FixedKbps - excludeFixed
	if fixed < 0 {
		fixed = 0
	}
	if fixed+pool.TurnKbps+requestedFixed > pool.LimitKbps {
		return bandwidthExhaustedError(pool.LimitKbps, fixed, requestedFixed, pool.TurnKbps)
	}
	return nil
}

// allocateTunnelTCPPort picks the lowest free port in the configured range.
// The caller must hold the global advisory lock and have run
// ExpireAllStaleEndpoints; the partial unique index is the final race guard.
func (r *resourcesAPI) allocateTunnelTCPPort(ctx context.Context, q *sqlcgen.Queries) (int32, *apierr.Error) {
	ports, err := q.ListActiveTCPPorts(ctx)
	if err != nil {
		return 0, internalError(r.api.logger, "list active tcp ports", err)
	}
	used := make(map[int32]struct{}, len(ports))
	for _, port := range ports {
		if port != nil {
			used[*port] = struct{}{}
		}
	}
	for port := r.cfg.TunnelTCPPortMin; port <= r.cfg.TunnelTCPPortMax; port++ {
		candidate := int32(port)
		if _, taken := used[candidate]; !taken {
			return candidate, nil
		}
	}
	return 0, apierr.New(http.StatusConflict, apierr.CodeConflict, "TCP 隧道端口已用尽").
		WithHint(fmt.Sprintf("可用端口段 %d–%d 已全部分配", r.cfg.TunnelTCPPortMin, r.cfg.TunnelTCPPortMax)).
		WithAction("先吊销不用的 TCP 接入点，或联系管理员扩容端口段").
		WithDetails(apierr.Detail{Message: "端口段耗尽", Location: "body.protocol"})
}

// ---------------------------------------------------------------------------
// get / update
// ---------------------------------------------------------------------------

func (r *resourcesAPI) getEndpoint(ctx context.Context, in *endpointIDInput) (*endpointOutput, error) {
	if err := requireScope(ctx, "endpoints:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	rec, loadErr := r.loadEndpoint(ctx, in.ID)
	if loadErr != nil {
		return nil, loadErr
	}
	// Uniform 404 for "not yours" and "not found" (no existence disclosure).
	if rec.AccountID != snap.AccountID && !isAdmin(snap) {
		return nil, notFoundError("接入点不存在")
	}
	var names []string
	if rec.Mode == site.ModeProxy {
		var namesErr *apierr.Error
		names, namesErr = r.headerNames(ctx, rec.ID)
		if namesErr != nil {
			return nil, namesErr
		}
	}
	return &endpointOutput{Body: endpointResponse{Endpoint: r.renderEndpoint(rec, names)}}, nil
}

func (r *resourcesAPI) updateEndpoint(ctx context.Context, in *updateEndpointInput) (*endpointOutput, error) {
	if err := requireScope(ctx, "endpoints:write"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	existing, loadErr := r.loadEndpoint(ctx, in.ID)
	if loadErr != nil {
		return nil, loadErr
	}
	if existing.AccountID != snap.AccountID && !isAdmin(snap) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能修改自己的接入点")
	}
	if existing.Status == "revoked" {
		return nil, conflictError("接入点已停用，不能修改").
			WithAction("请新建一个接入点")
	}

	protocol := existing.Protocol
	targetURL := existing.TargetURL
	pathMode := existing.UpstreamPathMode
	targetHost := existing.TargetHost
	targetPort := existing.TargetPort
	remotePort := existing.RemotePort
	expiresAt := existing.ExpiresAt
	changed := make([]string, 0, 10)

	if in.Body.Protocol != nil {
		protocol = strings.TrimSpace(*in.Body.Protocol)
		changed = append(changed, "protocol")
	}
	if in.Body.TargetURL != nil {
		if existing.Mode != site.ModeProxy {
			return nil, validationError("隧道模式不允许设置 targetUrl", "body.targetUrl")
		}
		target, err := site.ValidateUpstreamTarget(*in.Body.TargetURL, r.cfg.MaxTargetLength)
		if err != nil {
			return nil, invalidTargetError(err)
		}
		value := target.String()
		targetURL = &value
		if in.Body.Protocol == nil {
			protocol = strings.ToLower(target.Scheme)
		}
		changed = append(changed, "targetUrl")
	}
	if in.Body.UpstreamPathMode != nil {
		if existing.Mode != site.ModeProxy {
			return nil, validationError("隧道模式不允许设置 upstreamPathMode", "body.upstreamPathMode")
		}
		pathMode = strings.TrimSpace(*in.Body.UpstreamPathMode)
		changed = append(changed, "upstreamPathMode")
	}
	if in.Body.TargetHost != nil || in.Body.TargetPort != nil {
		if existing.Mode != site.ModeTunnel {
			return nil, validationError("代理模式不允许设置 targetHost/targetPort", "body.targetHost")
		}
		host := ""
		if targetHost != nil {
			host = *targetHost
		}
		if in.Body.TargetHost != nil {
			host = *in.Body.TargetHost
			changed = append(changed, "targetHost")
		}
		normalizedHost, valid := validateTunnelTargetHost(host)
		if !valid {
			return nil, validationError("目标主机须为合法主机名或 IP（不含端口/路径）", "body.targetHost")
		}
		port := 0
		if targetPort != nil {
			port = int(*targetPort)
		}
		if in.Body.TargetPort != nil {
			port = *in.Body.TargetPort
			changed = append(changed, "targetPort")
		}
		if !validateTunnelTargetPort(port) {
			return nil, validationError("目标端口须为 1–65535 的整数", "body.targetPort")
		}
		targetHost = &normalizedHost
		port32 := int32(port)
		targetPort = &port32
	}
	allocation, allocationErr := resolveUpdateBandwidth(
		existing, in.Body.BandwidthMode, in.Body.BandwidthKbps, in.Body.BandwidthWeight)
	if allocationErr != nil {
		return nil, allocationErr
	}
	if allocation.Mode != bandwidthModeOrDefault(existing.BandwidthMode) {
		changed = append(changed, "bandwidthMode")
	}
	if allocation.Weight != bandwidthWeightOrDefault(existing.BandwidthWeight) {
		changed = append(changed, "bandwidthWeight")
	}
	if allocation.FixedKbps != int(existing.BandwidthKbps) {
		changed = append(changed, "bandwidthKbps")
	}
	if in.Body.ExpiresAt.Set {
		if in.Body.ExpiresAt.Value == nil {
			expiresAt = pgtype.Timestamptz{}
		} else {
			normalized, expiryErr := validateEndpointExpiry(in.Body.ExpiresAt.Value, time.Now())
			if expiryErr != nil {
				return nil, expiryErr
			}
			expiresAt = normalized
		}
		changed = append(changed, "expiresAt")
	}

	var headers []headerPair
	replaceHeaders := in.Body.Headers != nil
	if replaceHeaders {
		if existing.Mode != site.ModeProxy {
			return nil, validationError("隧道模式不支持自定义请求头", "body.headers")
		}
		var headersErr *apierr.Error
		headers, headersErr = validateEndpointHeaderSet(*in.Body.Headers)
		if headersErr != nil {
			return nil, headersErr
		}
		changed = append(changed, "headers")
	}

	// Mode-specific protocol/field consistency after merging.
	needsTCPPort := false
	if existing.Mode == site.ModeProxy {
		remotePort = nil
		if protocol != "http" && protocol != "https" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"代理模式协议须为 http 或 https").
				WithDetails(apierr.Detail{Message: "代理模式仅支持 http/https", Location: "body.protocol"})
		}
		if targetURL == nil {
			return nil, validationError("代理模式必须有 targetUrl", "body.targetUrl")
		}
		parsed, parseErr := site.ValidateUpstreamTarget(*targetURL, r.cfg.MaxTargetLength)
		if parseErr != nil {
			return nil, invalidTargetError(parseErr)
		}
		if strings.ToLower(parsed.Scheme) != protocol {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"代理模式协议与 targetUrl 的 scheme 不一致").
				WithDetails(apierr.Detail{Message: "protocol 与 targetUrl 不一致", Location: "body.protocol"})
		}
		if pathMode != site.PathModePrefix && pathMode != site.PathModeStrip {
			return nil, validationError("upstreamPathMode 须为 prefix 或 strip", "body.upstreamPathMode")
		}
	} else {
		if protocol != "http" && protocol != "tcp" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"隧道模式仅支持 http 或 tcp 协议").
				WithDetails(apierr.Detail{Message: "隧道协议仅支持 http/tcp", Location: "body.protocol"})
		}
		switch protocol {
		case "tcp":
			if !r.cfg.TunnelTCPEnabled && existing.Protocol != "tcp" {
				return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
					"TCP 隧道暂未开放").
					WithHint("TCP 隧道需要 frps allowPorts 与防火墙端口段批准")
			}
			if remotePort == nil {
				needsTCPPort = true
			}
		default:
			remotePort = nil
		}
		if targetHost == nil || targetPort == nil {
			return nil, validationError("隧道接入点缺少目标", "body.targetHost")
		}
	}

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin endpoint update transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	if _, lockErr := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1::text))`, snap.AccountID); lockErr != nil {
		return nil, internalError(r.api.logger, "lock endpoint bandwidth", lockErr)
	}
	// If this endpoint currently counts against the account, exclude its old
	// fixed reservation from the sum before adding the new one. Elastic rows
	// reserve nothing, so they never subtract.
	excludeFixed := int64(0)
	if existing.Status == "active" && bandwidthModeOrDefault(existing.BandwidthMode) == bandwidth.ModeFixed {
		excludeFixed = int64(existing.BandwidthKbps)
	}
	if err := r.ensureBandwidthAvailable(ctx, qtx, snap.AccountID, int64(allocation.FixedKbps), excludeFixed); err != nil {
		return nil, err
	}
	if needsTCPPort {
		if _, lockErr := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('hive:endpoint:tcp-port'))`); lockErr != nil {
			return nil, internalError(r.api.logger, "lock tcp port allocator", lockErr)
		}
		port, allocErr := r.allocateTunnelTCPPort(ctx, qtx)
		if allocErr != nil {
			return nil, allocErr
		}
		remotePort = &port
	}

	updated, updateErr := qtx.UpdateEndpoint(ctx, sqlcgen.UpdateEndpointParams{
		Protocol:         protocol,
		TargetUrl:        targetURL,
		UpstreamPathMode: pathMode,
		TargetHost:       targetHost,
		TargetPort:       targetPort,
		RemotePort:       remotePort,
		BandwidthKbps:    int32(allocation.FixedKbps),
		BandwidthMode:    allocation.Mode,
		BandwidthWeight:  int32(allocation.Weight),
		ExpiresAt:        expiresAt,
		EndpointID:       existing.ID,
	})
	if isNoRows(updateErr) {
		return nil, conflictError("接入点已停用，不能修改")
	}
	if updateErr != nil {
		if constraint, isUnique := uniqueViolation(updateErr); isUnique && constraint == "endpoints_active_remote_port_uq" {
			return nil, conflictError("TCP 端口刚被占用，请重试")
		}
		return nil, internalError(r.api.logger, "update endpoint", updateErr)
	}
	if replaceHeaders {
		if delErr := qtx.DeleteEndpointHeaders(ctx, existing.ID); delErr != nil {
			return nil, internalError(r.api.logger, "clear endpoint headers", delErr)
		}
		if err := r.insertEndpointHeaders(ctx, qtx, existing.ID, headers); err != nil {
			return nil, err
		}
	}

	headerNames := make([]string, 0, len(headers))
	for _, header := range headers {
		headerNames = append(headerNames, header.Name)
	}
	// The elastic share only settles after the write, so read the pool inside
	// the same transaction (same arithmetic as the read path).
	pool, poolErr := r.bandwidthPool(ctx, qtx, snap.AccountID)
	if poolErr != nil {
		return nil, poolErr
	}
	effectiveKbps := pool.EffectiveKbps(allocation.Mode, allocation.FixedKbps, allocation.Weight)
	meta := requestMetaFrom(ctx)
	auditMeta := map[string]any{
		"endpointId":             updated.ID,
		"fqdn":                   updated.Fqdn,
		"mode":                   updated.Mode,
		"bandwidthMode":          updated.BandwidthMode,
		"bandwidthWeight":        updated.BandwidthWeight,
		"bandwidthKbps":          updated.BandwidthKbps,
		"effectiveBandwidthKbps": effectiveKbps,
		"changed":                changed,
		"headerNames":            headerNames,
	}
	if updated.TargetUrl != nil {
		auditMeta["targetUrl"] = *updated.TargetUrl
	}
	if updated.TargetHost != nil {
		auditMeta["targetHost"] = *updated.TargetHost
		auditMeta["targetPort"] = *updated.TargetPort
	}
	if updated.RemotePort != nil {
		auditMeta["remotePort"] = *updated.RemotePort
		auditMeta["publicUrl"] = r.endpointPublicURL(endpointRecord{
			Fqdn: updated.Fqdn, Mode: updated.Mode, Protocol: updated.Protocol, RemotePort: updated.RemotePort,
		})
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "endpoint.update",
		TargetKind: "endpoint",
		TargetID:   &updated.ID,
		Summary:    audit.Summary("endpoint.update", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta:       auditMeta,
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit endpoint update", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit endpoint update transaction", err)
	}
	r.invalidateRoute(updated.Fqdn)

	// Reload so the response's effective share comes from the same SQL read path
	// the list/detail endpoints use.
	rec, recErr := r.loadEndpoint(ctx, updated.ID)
	if recErr != nil {
		return nil, recErr
	}
	var names []string
	if rec.Mode == site.ModeProxy {
		names = headerNames
		if !replaceHeaders {
			var namesErr *apierr.Error
			names, namesErr = r.headerNames(ctx, rec.ID)
			if namesErr != nil {
				return nil, namesErr
			}
		}
	}
	return &endpointOutput{Body: endpointResponse{
		Endpoint:              r.renderEndpoint(rec, names),
		ClientRestartRequired: tunnelClientRestartRequired(rec.Mode, changed),
	}}, nil
}

// tunnelClientRestartRequired reports whether the committed change only takes
// effect after frpc reconnects: frps creates the per-proxy bandwidth limiter
// and the frpc-side target at NewProxy registration, not on subsequent DB
// reads. Bandwidth allocation changes are included: the limiter is built from
// the share valid at registration time.
func tunnelClientRestartRequired(mode string, changed []string) bool {
	if mode != site.ModeTunnel {
		return false
	}
	for _, field := range changed {
		switch field {
		case "protocol", "targetHost", "targetPort", "bandwidthKbps", "bandwidthMode", "bandwidthWeight":
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// revoke / release / rotate
// ---------------------------------------------------------------------------

func (r *resourcesAPI) revokeEndpoint(ctx context.Context, in *endpointIDInput) (*endpointActionOutput, error) {
	return r.endpointAction(ctx, in, "endpoint.revoke")
}

func (r *resourcesAPI) releaseEndpoint(ctx context.Context, in *endpointIDInput) (*endpointActionOutput, error) {
	return r.endpointAction(ctx, in, "endpoint.release")
}

func (r *resourcesAPI) endpointAction(ctx context.Context, in *endpointIDInput, eventType string) (*endpointActionOutput, error) {
	if err := requireScope(ctx, "endpoints:write"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	existing, loadErr := r.loadEndpoint(ctx, in.ID)
	if loadErr != nil {
		return nil, loadErr
	}
	if existing.AccountID != snap.AccountID && !isAdmin(snap) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能停用自己的接入点")
	}

	if existing.Status == "revoked" {
		names := []string{}
		if existing.Mode == site.ModeProxy {
			var namesErr *apierr.Error
			names, namesErr = r.headerNames(ctx, existing.ID)
			if namesErr != nil {
				return nil, namesErr
			}
		}
		return &endpointActionOutput{Body: endpointActionResponse{
			OK: true, Revoked: false, Endpoint: r.renderEndpoint(existing, names),
		}}, nil
	}

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin endpoint revoke transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	revoked, revokeErr := qtx.RevokeEndpoint(ctx, existing.ID)
	if isNoRows(revokeErr) {
		// Concurrent revoke: idempotent success, no duplicate audit. Reload so
		// the response reflects the state the other request committed.
		current, reloadErr := r.loadEndpoint(ctx, existing.ID)
		if reloadErr != nil {
			return nil, reloadErr
		}
		var names []string
		if current.Mode == site.ModeProxy {
			var namesErr *apierr.Error
			names, namesErr = r.headerNames(ctx, current.ID)
			if namesErr != nil {
				return nil, namesErr
			}
		}
		return &endpointActionOutput{Body: endpointActionResponse{
			OK: true, Revoked: false, Endpoint: r.renderEndpoint(current, names),
		}}, nil
	}
	if revokeErr != nil {
		return nil, internalError(r.api.logger, "revoke endpoint", revokeErr)
	}

	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		TargetKind: "endpoint",
		TargetID:   &revoked.ID,
		Summary:    audit.Summary(eventType, ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"endpointId": revoked.ID,
			"fqdn":       revoked.Fqdn,
			"mode":       revoked.Mode,
			"ownerId":    revoked.AccountID,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit endpoint revoke", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit endpoint revoke transaction", err)
	}
	r.invalidateRoute(revoked.Fqdn)

	rec, recErr := r.loadEndpoint(ctx, revoked.ID)
	if recErr != nil {
		return nil, recErr
	}
	var names []string
	if rec.Mode == site.ModeProxy {
		var namesErr *apierr.Error
		names, namesErr = r.headerNames(ctx, rec.ID)
		if namesErr != nil {
			return nil, namesErr
		}
	}
	return &endpointActionOutput{Body: endpointActionResponse{
		OK: true, Revoked: true, Endpoint: r.renderEndpoint(rec, names),
	}}, nil
}

func (r *resourcesAPI) rotateEndpointToken(ctx context.Context, in *endpointIDInput) (*endpointRotateOutput, error) {
	if err := requireScope(ctx, "endpoints:write"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	existing, loadErr := r.loadEndpoint(ctx, in.ID)
	if loadErr != nil {
		return nil, loadErr
	}
	if existing.AccountID != snap.AccountID && !isAdmin(snap) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能轮换自己的接入点令牌")
	}
	if existing.Mode != site.ModeTunnel {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"只有隧道接入点拥有令牌").
			WithDetails(apierr.Detail{Message: "代理模式没有令牌", Location: "path.id"})
	}
	if existing.Status != "active" {
		return nil, conflictError("接入点已停用或已过期，不能轮换令牌")
	}

	token, mintErr := randomToken(32)
	if mintErr != nil {
		return nil, internalError(r.api.logger, "mint endpoint token", mintErr)
	}
	tokenParams, sealErr := r.endpointTokenParams(existing.ID, token)
	if sealErr != nil {
		return nil, sealErr
	}
	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin endpoint rotate transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	updated, updateErr := qtx.UpdateEndpointToken(ctx, tokenParams)
	if isNoRows(updateErr) {
		return nil, conflictError("接入点已停用或已过期，不能轮换令牌")
	}
	if updateErr != nil {
		return nil, internalError(r.api.logger, "rotate endpoint token", updateErr)
	}

	// The rendered frpc document advertises the share valid right now (frps
	// rebuilds the limiter on proxy registration), so read the pool in the same
	// transaction as the rotation.
	pool, poolErr := r.bandwidthPool(ctx, qtx, snap.AccountID)
	if poolErr != nil {
		return nil, poolErr
	}
	effectiveKbps := pool.EffectiveKbps(updated.BandwidthMode, int(updated.BandwidthKbps), int(updated.BandwidthWeight))

	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "endpoint.token.rotate",
		TargetKind: "endpoint",
		TargetID:   &updated.ID,
		Summary:    audit.Summary("endpoint.token.rotate", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"endpointId": updated.ID,
			"fqdn":       updated.Fqdn,
			"mode":       updated.Mode,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit endpoint token rotation", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit endpoint rotate transaction", err)
	}
	r.invalidateRoute(updated.Fqdn)

	rec, recErr := r.loadEndpoint(ctx, updated.ID)
	if recErr != nil {
		return nil, recErr
	}
	remotePort := 0
	if updated.RemotePort != nil {
		remotePort = int(*updated.RemotePort)
	}
	toml := renderFrpcToml(
		r.cfg.TunnelFrpsServerAddr, r.cfg.TunnelFrpsServerPort, r.cfg.TunnelFrpsTLS,
		updated.ID, endpointProxyName(updated.ID), endpointSubdomain(updated.Fqdn), token,
		*updated.TargetHost, int(*updated.TargetPort), updated.Protocol, remotePort,
		effectiveKbps,
	)
	return &endpointRotateOutput{
		CacheControl: "no-store",
		Body: endpointRotateResponse{
			Endpoint: r.renderEndpoint(rec, nil),
			Token:    token,
			FrpcToml: toml,
		},
	}, nil
}

// endpointCredentials re-reads the tunnel credential (2026-11-13 product
// decision: "credentials are shown only once" is gone). The plaintext is
// decrypted in-process from token_sealed with the endpoint-bound AAD; the sha256
// hash remains the frps authentication truth. Every successful reveal is
// audited inside the same transaction as the ciphertext read, so a reveal that
// cannot be audited fails closed with 500 and rolls back.
func (r *resourcesAPI) endpointCredentials(ctx context.Context, in *endpointIDInput) (*endpointCredentialsOutput, error) {
	if err := requireScope(ctx, "endpoints:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	rec, loadErr := r.loadEndpoint(ctx, in.ID)
	if loadErr != nil {
		return nil, loadErr
	}
	// Uniform 404 for "not yours" and "not found" (no existence disclosure).
	if rec.AccountID != snap.AccountID && !isAdmin(snap) {
		return nil, notFoundError("接入点不存在")
	}
	if rec.Mode != site.ModeTunnel {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"只有隧道接入点拥有可回显的凭据").
			WithDetails(apierr.Detail{Message: "代理模式没有令牌", Location: "path.id"})
	}
	// A tunnel row always has a local target; a nil here is a schema/logic
	// drift, not a user error.
	if rec.TargetHost == nil || rec.TargetPort == nil {
		return nil, internalError(r.api.logger, "reveal endpoint credentials",
			fmt.Errorf("tunnel endpoint %s has no target", rec.ID))
	}
	if len(r.cfg.HeaderKey) != endpointcrypto.KeySize {
		return nil, internalError(r.api.logger, "reveal endpoint credentials", endpointcrypto.ErrInvalidKey)
	}

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin endpoint reveal transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	sealed, sealedErr := qtx.GetEndpointTokenSealed(ctx, rec.ID)
	if isNoRows(sealedErr) {
		return nil, notFoundError("接入点不存在")
	}
	if sealedErr != nil {
		return nil, internalError(r.api.logger, "read sealed endpoint token", sealedErr)
	}
	if len(sealed) == 0 {
		// Legacy row created before sealed storage existed. The configuration
		// itself still works; only re-reading it is impossible until rotation.
		return nil, apierr.New(http.StatusConflict, apierr.CodeCredentialNotRevealable,
			"该接入点没有保存可回显的凭据").
			WithHint("早期接入点未保存可回显凭据，请轮换令牌后再查看").
			WithAction("轮换令牌").
			WithDetails(apierr.Detail{Message: "token_sealed 为空（历史接入点）", Location: "path.id"})
	}
	plaintext, decryptErr := endpointcrypto.Decrypt(r.cfg.HeaderKey, sealed, endpointcrypto.TunnelTokenAAD(rec.ID))
	if decryptErr != nil {
		// Never surface crypto detail: a mismatch means tampering, a rotated
		// AUTH_SECRET or AAD drift — all operator facts, not user facts.
		return nil, internalError(r.api.logger, "decrypt endpoint credentials", decryptErr)
	}
	token := string(plaintext)

	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "endpoint.credentials.reveal",
		TargetKind: "endpoint",
		TargetID:   &rec.ID,
		Summary:    audit.Summary("endpoint.credentials.reveal", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		// No token, no frpc document: the meta whitelist is identity only.
		Meta: map[string]any{
			"endpointId": rec.ID,
			"fqdn":       rec.Fqdn,
			"mode":       rec.Mode,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit endpoint credentials reveal", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit endpoint reveal transaction", err)
	}

	remotePort := 0
	if rec.RemotePort != nil {
		remotePort = int(*rec.RemotePort)
	}
	toml := renderFrpcToml(
		r.cfg.TunnelFrpsServerAddr, r.cfg.TunnelFrpsServerPort, r.cfg.TunnelFrpsTLS,
		rec.ID, endpointProxyName(rec.ID), endpointSubdomain(rec.Fqdn), token,
		*rec.TargetHost, int(*rec.TargetPort), rec.Protocol, remotePort,
		int(rec.EffectiveBandwidthKbps),
	)
	return &endpointCredentialsOutput{
		CacheControl: "no-store",
		Body: endpointCredentialsResponse{
			Token:    token,
			FrpcToml: toml,
		},
	}, nil
}

// ---------------------------------------------------------------------------
// bandwidth
// ---------------------------------------------------------------------------

func (r *resourcesAPI) bandwidthSnapshot(ctx context.Context, q *sqlcgen.Queries, accountID string) (endpointBandwidthDTO, error) {
	pool, err := r.bandwidthPool(ctx, q, accountID)
	if err != nil {
		return endpointBandwidthDTO{}, err
	}
	shared := pool.SharedKbps()
	return endpointBandwidthDTO{
		LimitKbps:          pool.LimitKbps,
		AllocatedKbps:      pool.FixedKbps,
		FixedKbps:          pool.FixedKbps,
		ElasticPoolKbps:    shared,
		ElasticWeightTotal: pool.ElasticWeightTotal,
		TurnKbps:           pool.TurnKbps,
		AvailableKbps:      shared,
	}, nil
}

func (r *resourcesAPI) getEndpointBandwidth(ctx context.Context, _ *struct{}) (*endpointBandwidthOutput, error) {
	if err := requireScope(ctx, "endpoints:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	snapshot, err := r.bandwidthSnapshot(ctx, r.api.queries, snap.AccountID)
	if err != nil {
		return nil, internalError(r.api.logger, "read endpoint bandwidth", err)
	}
	return &endpointBandwidthOutput{Body: snapshot}, nil
}

func (r *resourcesAPI) updateEndpointBandwidth(ctx context.Context, in *updateBandwidthInput) (*endpointBandwidthOutput, error) {
	if err := requireScope(ctx, "endpoints:write"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	turn := in.Body.TurnBandwidthKbps
	if turn < 0 || turn > maxEndpointBandwidthKbps {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			fmt.Sprintf("TURN 预留带宽须在 0–%d kbps 之间", maxEndpointBandwidthKbps)).
			WithDetails(apierr.Detail{Message: "turnBandwidthKbps 超出范围", Location: "body.turnBandwidthKbps"})
	}

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin bandwidth update transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	if _, lockErr := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1::text))`, snap.AccountID); lockErr != nil {
		return nil, internalError(r.api.logger, "lock endpoint bandwidth", lockErr)
	}
	// The requested reservation replaces the stored one, so the check must not
	// count the old value twice: compare fixed reservations + the new TURN value
	// against the pool directly.
	pool, poolErr := r.bandwidthPool(ctx, qtx, snap.AccountID)
	if poolErr != nil {
		return nil, internalError(r.api.logger, "read account bandwidth pool", poolErr)
	}
	if pool.FixedKbps+int64(turn) > pool.LimitKbps {
		available := pool.LimitKbps - pool.FixedKbps
		if available < 0 {
			available = 0
		}
		return nil, apierr.New(http.StatusConflict, apierr.CodeBandwidthExhausted,
			"账号带宽额度不足，无法设置该 TURN 预留").
			WithHint(fmt.Sprintf("额度 %d kbps；已固定预留 %d kbps；本次 TURN 预留 %d kbps；可用 %d kbps（弹性接入点不占额度）",
				pool.LimitKbps, pool.FixedKbps, turn, available)).
			WithAction("先降低固定接入点带宽或调小 TURN 预留").
			WithDetails(apierr.Detail{Message: "TURN 预留超过账号剩余额度", Location: "body.turnBandwidthKbps"})
	}
	updated, updateErr := qtx.UpdateAccountTurnBandwidth(ctx, sqlcgen.UpdateAccountTurnBandwidthParams{
		TurnBandwidthKbps: int32(turn),
		AccountID:         snap.AccountID,
	})
	if updateErr != nil {
		return nil, internalError(r.api.logger, "update account turn bandwidth", updateErr)
	}

	elasticPool := pool.LimitKbps - pool.FixedKbps - int64(turn)
	if elasticPool < 0 {
		elasticPool = 0
	}
	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "endpoint.bandwidth.update",
		TargetKind: "account",
		TargetID:   &snap.AccountID,
		Summary:    audit.Summary("endpoint.bandwidth.update", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"turnBandwidthKbps":  updated.TurnBandwidthKbps,
			"limitKbps":          updated.BandwidthKbps,
			"fixedKbps":          pool.FixedKbps,
			"elasticPoolKbps":    elasticPool,
			"elasticWeightTotal": pool.ElasticWeightTotal,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit endpoint bandwidth update", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit bandwidth update transaction", err)
	}
	// Keep the old route cache untouched: bandwidth changes take effect on the
	// next allocation check (control plane), not on the data path.
	return &endpointBandwidthOutput{Body: endpointBandwidthDTO{
		LimitKbps:          int64(updated.BandwidthKbps),
		AllocatedKbps:      pool.FixedKbps,
		FixedKbps:          pool.FixedKbps,
		ElasticPoolKbps:    elasticPool,
		ElasticWeightTotal: pool.ElasticWeightTotal,
		TurnKbps:           int64(updated.TurnBandwidthKbps),
		AvailableKbps:      elasticPool,
	}}, nil
}
