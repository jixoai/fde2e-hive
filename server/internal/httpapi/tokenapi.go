// Token API application service (change token-api-service).
//
// Hive is the control plane for the fde2e-token-api desktop client:
//   - config templates: JSON bodies with {{param}} placeholders; the server
//     detects the parameter fields and demands every one when applying;
//   - authorization codes: generated/revoked, default 3 device seats, bound to
//     a template + per-code parameter values (secrets sealed at rest);
//   - devices: per-code seats with a hashed device secret and live presence
//     driven by the WebSocket hub (tokenapi_ws.go);
//   - Magpie usage proxy: query by API key with the Magpie response shape.
//
// Every query is scoped to the session account; admins may list across
// accounts with all=1 and manage rows by id. Machine credentials require the
// tokenapi:read / tokenapi:write / tokenapi:reveal scopes. Authorization-code
// plaintext is returned on creation and can be revealed at any time (with
// tokenapi:reveal); the database stores sha256(code) plus an AES-256-GCM
// sealed copy.
package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("tokenapi", registerTokenAPI) }

const (
	tokenAPIScopeRead   = "tokenapi:read"
	tokenAPIScopeWrite  = "tokenapi:write"
	tokenAPIScopeReveal = "tokenapi:reveal"

	tokenAPIDefaultMaxDevices = 3
	tokenAPIMaxDevices        = 100

	tokenAPIAlpha = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	tokenAPIMask  = "••••••••"

	tokenAPICodeAADPrefix   = "token-api-code/"
	tokenAPIParamsAADPrefix = "token-api-code-params/"
)

var (
	tokenAPICodePattern        = regexp.MustCompile(`^TK(-[A-Z0-9]{4}){4}$`)
	tokenAPIParamKeyPattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)
	tokenAPIParamPattern       = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_.-]*)\s*\}\}`)
	tokenAPIDeviceIDPattern    = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)
	tokenAPISecretHashPattern  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	tokenAPIDefaultSecretRegex = regexp.MustCompile(`(?i)(key|secret|token|password)`)
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type tokenAPIParam struct {
	Key         string `json:"key" doc:"参数名（模板中的 {{key}}）"`
	Label       string `json:"label" doc:"展示名"`
	Description string `json:"description,omitempty" doc:"字段说明"`
	Secret      bool   `json:"secret" doc:"是否敏感字段（密文存储、掩码返回）"`
	Placeholder string `json:"placeholder,omitempty" doc:"输入提示"`
}

type tokenAPIParamInput struct {
	Key         string  `json:"key" doc:"参数名（必须与模板占位符一致）"`
	Label       *string `json:"label,omitempty" doc:"展示名（缺省＝参数名）"`
	Description *string `json:"description,omitempty" doc:"字段说明"`
	Placeholder *string `json:"placeholder,omitempty" doc:"输入提示"`
	Secret      *bool   `json:"secret,omitempty" doc:"是否敏感字段（缺省按名称自动判断）"`
}

type tokenAPITemplateDTO struct {
	ID          string          `json:"id" doc:"模板 id"`
	AccountID   string          `json:"accountId" doc:"所属账号 id"`
	Name        string          `json:"name" doc:"模板名称"`
	Description string          `json:"description" doc:"描述"`
	Body        string          `json:"body" doc:"模板 JSON 文本（client/server 两段，含 {{param}} 占位符）"`
	Params      []tokenAPIParam `json:"params" doc:"自动识别的参数字段"`
	Version     int             `json:"version" doc:"版本号（每次更新 +1）"`
	UsedBy      int             `json:"usedBy" doc:"绑定的授权码数量"`
	CreatedAt   time.Time       `json:"createdAt" doc:"创建时间"`
	UpdatedAt   time.Time       `json:"updatedAt" doc:"更新时间"`
}

type tokenAPITemplateRef struct {
	ID      string `json:"id" doc:"模板 id"`
	Name    string `json:"name" doc:"模板名称"`
	Version int    `json:"version" doc:"模板版本"`
}

type tokenAPIDeviceDTO struct {
	DeviceID   string     `json:"deviceId" doc:"设备稳定 id"`
	Name       string     `json:"name" doc:"设备名称"`
	Platform   string     `json:"platform" doc:"平台"`
	AppVersion string     `json:"appVersion" doc:"应用版本"`
	Online     bool       `json:"online" doc:"是否有活跃 WebSocket 连接"`
	Self       bool       `json:"self,omitempty" doc:"是否为当前连接设备（仅 WebSocket seats 使用）"`
	LastSeenAt *time.Time `json:"lastSeenAt" doc:"最近一次活动时间"`
	CreatedAt  time.Time  `json:"createdAt" doc:"绑定时间"`
	UpdatedAt  time.Time  `json:"updatedAt" doc:"更新时间"`
}

type tokenAPIMemberRef struct {
	AccountID   string `json:"accountId" doc:"成员账号 id"`
	Username    string `json:"username" doc:"成员用户名"`
	DisplayName string `json:"displayName" doc:"成员显示名"`
}

type tokenAPICodeDTO struct {
	ID          string               `json:"id" doc:"授权码 id"`
	AccountID   string               `json:"accountId" doc:"所属账号 id"`
	Kind        string               `json:"kind" enum:"guest,member" doc:"授权主体类型"`
	Member      *tokenAPIMemberRef   `json:"member" doc:"成员信息（kind=member 时有值，否则 null）"`
	Name        string               `json:"name" doc:"授权码名称"`
	CodeMasked  string               `json:"codeMasked" doc:"掩码授权码"`
	Status      string               `json:"status" enum:"active,revoked" doc:"状态"`
	MaxDevices  int                  `json:"maxDevices" doc:"最大设备席位"`
	DeviceCount int                  `json:"deviceCount" doc:"已绑定设备数"`
	OnlineCount int                  `json:"onlineCount" doc:"当前在线设备连接数"`
	Template    *tokenAPITemplateRef `json:"template" doc:"已应用模板（未应用为 null）"`
	Params      map[string]string    `json:"params" doc:"模板参数（敏感值掩码）"`
	AppliedAt   *time.Time           `json:"appliedAt" doc:"最近应用模板时间"`
	RevokedAt   *time.Time           `json:"revokedAt" doc:"注销时间"`
	CreatedAt   time.Time            `json:"createdAt" doc:"创建时间"`
	UpdatedAt   time.Time            `json:"updatedAt" doc:"更新时间"`
	Devices     []tokenAPIDeviceDTO  `json:"devices,omitempty" doc:"设备列表（详情接口返回）"`
}

type tokenAPICodeCreatedDTO struct {
	Code      tokenAPICodeDTO `json:"code" doc:"创建的授权码"`
	Plaintext string          `json:"plaintext" doc:"授权码明文（创建响应返回；之后可随时通过 reveal 再次查看）"`
}

type tokenAPIApplyItem struct {
	CodeID string            `json:"codeId" doc:"目标授权码或成员 access id"`
	Params map[string]string `json:"params" doc:"模板参数值（每个识别到的字段都必须填写）"`
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type tokenAPIListInput struct {
	All bool `query:"all" doc:"管理员跨账号查看（非管理员传 true 返回 403）"`
}

type tokenAPITemplatesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []tokenAPITemplateDTO `json:"items" doc:"模板列表"`
	}
}

type tokenAPITemplateIDInput struct {
	ID string `path:"id" doc:"模板 id"`
}

type tokenAPITemplateCreateInput struct {
	Body struct {
		Name        string               `json:"name" doc:"模板名称（1–64）"`
		Description string               `json:"description,omitempty" doc:"描述（≤500）"`
		Body        string               `json:"body" doc:"模板 JSON 文本（client 段 routes/listen/injectHeaders/apiKey 下发客户端；server 段 url/webKey/apiKey 仅服务端使用；可用 {{param}} 占位）"`
		Params      []tokenAPIParamInput `json:"params,omitempty" doc:"参数字段元数据（缺省自动生成）"`
	}
}

type tokenAPITemplateUpdateInput struct {
	ID   string `path:"id" doc:"模板 id"`
	Body struct {
		Name        *string              `json:"name,omitempty" doc:"新名称"`
		Description *string              `json:"description,omitempty" doc:"新描述"`
		Body        *string              `json:"body,omitempty" doc:"新模板 JSON 文本"`
		Params      []tokenAPIParamInput `json:"params,omitempty" doc:"参数字段元数据覆盖"`
	}
}

type tokenAPITemplateOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Template tokenAPITemplateDTO `json:"template" doc:"模板"`
	}
}

type tokenAPITemplateDeleteOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否已删除"`
	}
}

type tokenAPITemplateApplyInput struct {
	ID   string `path:"id" doc:"模板 id"`
	Body struct {
		Items []tokenAPIApplyItem `json:"items" doc:"逐授权码填写参数并应用模板（1–200 项）"`
	}
}

type tokenAPITemplateApplyOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Count int               `json:"count" doc:"成功应用的授权码数量"`
		Items []tokenAPICodeDTO `json:"items" doc:"应用后的授权码"`
	}
}

type tokenAPICodesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []tokenAPICodeDTO `json:"items" doc:"授权码列表"`
	}
}

type tokenAPICodeCreateInput struct {
	Body struct {
		Name       string `json:"name" doc:"授权码名称（1–64）"`
		MaxDevices int    `json:"maxDevices,omitempty" doc:"最大设备席位（默认 3，1–100）"`
	}
}

type tokenAPICodeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Code tokenAPICodeDTO `json:"code" doc:"授权码"`
	}
}

type tokenAPICodeCreateOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         tokenAPICodeCreatedDTO
}

type tokenAPICodeIDInput struct {
	ID string `path:"id" doc:"授权码 id"`
}

type tokenAPICodeUpdateInput struct {
	ID   string `path:"id" doc:"授权码 id"`
	Body struct {
		Name       *string `json:"name,omitempty" doc:"新名称"`
		MaxDevices *int    `json:"maxDevices,omitempty" doc:"最大设备席位（1–100，不得低于已绑定设备数）"`
	}
}

type tokenAPICodeRevealOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Plaintext string `json:"plaintext" doc:"授权码明文"`
	}
}

type tokenAPIMemberOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Member tokenAPICodeDTO `json:"member" doc:"成员访问"`
	}
}

type tokenAPIMemberCreateInput struct {
	Body struct {
		Username   string `json:"username" minLength:"1" maxLength:"64" doc:"成员账号用户名（大小写不敏感）"`
		Name       string `json:"name,omitempty" doc:"成员显示名称（缺省＝成员账号显示名/用户名）"`
		MaxDevices int    `json:"maxDevices,omitempty" doc:"最大设备席位（默认 3，1–100）"`
	}
}

type tokenAPIMemberUpdateInput struct {
	ID   string `path:"id" doc:"成员访问 id"`
	Body struct {
		Name       *string `json:"name,omitempty" doc:"新成员显示名称"`
		MaxDevices *int    `json:"maxDevices,omitempty" doc:"最大设备席位（1–100，不得低于已绑定设备数）"`
	}
}

type tokenAPIMemberLoginInput struct {
	Body struct {
		Identifier   string `json:"identifier" minLength:"1" maxLength:"254" doc:"用户名或邮箱（大小写不敏感，同 Hive 登录）"`
		Password     string `json:"password" minLength:"1" maxLength:"256" doc:"成员账号密码（只在请求体中出现，不写入日志/审计）"`
		DeviceID     string `json:"deviceId" minLength:"1" maxLength:"128" doc:"设备稳定 id（8–128 位字母数字 . _ : -）"`
		DeviceSecret string `json:"deviceSecret" minLength:"1" maxLength:"256" doc:"设备凭据（客户端生成；服务端只存 sha256）"`
		Name         string `json:"name,omitempty" doc:"设备名称"`
		Platform     string `json:"platform,omitempty" doc:"设备平台"`
		AppVersion   string `json:"appVersion,omitempty" doc:"客户端版本"`
	}
}

type tokenAPIMemberLoginResponse struct {
	Token     string          `json:"token" doc:"成员设备令牌（hm_ 开头，仅本次响应返回；库内只存 sha256）"`
	ExpiresAt time.Time       `json:"expiresAt" doc:"令牌过期时间（30 天）"`
	Access    tokenAPICodeDTO `json:"access" doc:"成员访问"`
}

type tokenAPIMemberLoginOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         tokenAPIMemberLoginResponse
}

type tokenAPICodeDeleteOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否已删除"`
	}
}

type tokenAPIDeviceIDInput struct {
	ID       string `path:"id" doc:"授权码 id"`
	DeviceID string `path:"deviceId" doc:"设备 id"`
}

type tokenAPIDeviceDeleteOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否已解绑"`
	}
}

type tokenAPIOKOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok"`
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerTokenAPI(humaAPI huma.API, a *api) {
	if a.tokenAPIHub == nil {
		a.tokenAPIHub = newTokenAPIHub()
	}

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-templates-list", Method: http.MethodGet, Path: "/api/token-api/templates",
		Summary:     "列出 Token API 配置模板",
		Description: "返回当前账号的配置模板（管理员 all=1 可见全部）；含服务端自动识别的参数字段列表与绑定授权码数量。",
		Tags:        []string{"token-api", "templates"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, func(ctx context.Context, in *tokenAPIListInput) (*tokenAPITemplatesOutput, error) {
		return a.tokenAPIListTemplates(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-templates-create", Method: http.MethodPost, Path: "/api/token-api/templates",
		Summary:       "创建 Token API 配置模板",
		Description:   "body 必须是 JSON 对象且含非空 routes 数组；服务端识别全部 {{param}} 占位符形成参数字段。",
		Tags:          []string{"token-api", "templates"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 500, 503},
	}, func(ctx context.Context, in *tokenAPITemplateCreateInput) (*tokenAPITemplateOutput, error) {
		return a.tokenAPICreateTemplate(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-templates-get", Method: http.MethodGet, Path: "/api/token-api/templates/{id}",
		Summary:     "Token API 配置模板详情",
		Description: "属主或管理员可见。",
		Tags:        []string{"token-api", "templates"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPITemplateIDInput) (*tokenAPITemplateOutput, error) {
		return a.tokenAPIGetTemplate(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-templates-update", Method: http.MethodPut, Path: "/api/token-api/templates/{id}",
		Summary:     "更新 Token API 配置模板",
		Description: "更新模板并递增 version；绑定该模板的在线设备会收到最新 config 推送。",
		Tags:        []string{"token-api", "templates"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPITemplateUpdateInput) (*tokenAPITemplateOutput, error) {
		return a.tokenAPIUpdateTemplate(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-templates-delete", Method: http.MethodDelete, Path: "/api/token-api/templates/{id}",
		Summary:     "删除 Token API 配置模板",
		Description: "仍有授权码绑定该模板时返回 409。",
		Tags:        []string{"token-api", "templates"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, func(ctx context.Context, in *tokenAPITemplateIDInput) (*tokenAPITemplateDeleteOutput, error) {
		return a.tokenAPIDeleteTemplate(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-templates-apply", Method: http.MethodPost, Path: "/api/token-api/templates/{id}/apply",
		Summary:     "批量应用配置模板到授权码或成员访问",
		Description: "为每个授权码或成员 access id 分别填写模板参数字段并应用同一模板；任一目标缺少参数则整体拒绝（不写入任何行）。",
		Tags:        []string{"token-api", "templates"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, func(ctx context.Context, in *tokenAPITemplateApplyInput) (*tokenAPITemplateApplyOutput, error) {
		return a.tokenAPIApplyTemplate(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-members-list", Method: http.MethodGet, Path: "/api/token-api/members",
		Summary:     "列出 Token API 成员账号",
		Description: "返回当前账号已启用的成员账号访问（管理员 all=1 可见全部）；只包含 kind=member 的行。",
		Tags:        []string{"token-api", "members"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, func(ctx context.Context, in *tokenAPIListInput) (*tokenAPICodesOutput, error) {
		return a.tokenAPIListMembers(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-members-create", Method: http.MethodPost, Path: "/api/token-api/members",
		Summary:       "启用成员账号 Token API",
		Description:   "把企业成员账号（username）启用为 Token API 成员；一个成员账号全局只能在一个工作区启用一次。",
		Tags:          []string{"token-api", "members"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, func(ctx context.Context, in *tokenAPIMemberCreateInput) (*tokenAPIMemberOutput, error) {
		return a.tokenAPICreateMember(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-members-get", Method: http.MethodGet, Path: "/api/token-api/members/{id}",
		Summary:     "Token API 成员详情",
		Description: "返回成员访问、模板摘要与已绑定设备席位（含在线状态）。",
		Tags:        []string{"token-api", "members"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPIMemberOutput, error) {
		return a.tokenAPIGetMember(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-members-update", Method: http.MethodPatch, Path: "/api/token-api/members/{id}",
		Summary:     "修改 Token API 成员",
		Description: "修改成员显示名称或设备席位上限；上限不得低于已绑定设备数，席位变更广播 seats。",
		Tags:        []string{"token-api", "members"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, func(ctx context.Context, in *tokenAPIMemberUpdateInput) (*tokenAPIMemberOutput, error) {
		return a.tokenAPIUpdateMember(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-members-revoke", Method: http.MethodPost, Path: "/api/token-api/members/{id}/revoke",
		Summary:     "注销 Token API 成员访问",
		Description: "状态置为 revoked，在线设备收到 revoked 后以 4001 断开；后续成员登录与 WebSocket hello 被拒绝。",
		Tags:        []string{"token-api", "members"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPIMemberOutput, error) {
		return a.tokenAPIRevokeMember(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-members-restore", Method: http.MethodPost, Path: "/api/token-api/members/{id}/restore",
		Summary:     "恢复 Token API 成员访问",
		Description: "已注销的成员访问恢复为 active（已绑定设备保持不变）。",
		Tags:        []string{"token-api", "members"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPIMemberOutput, error) {
		return a.tokenAPIRestoreMember(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-members-delete", Method: http.MethodDelete, Path: "/api/token-api/members/{id}",
		Summary:     "删除 Token API 成员访问",
		Description: "删除成员访问及其设备席位与成员令牌，并断开在线连接。",
		Tags:        []string{"token-api", "members"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeDeleteOutput, error) {
		return a.tokenAPIDeleteMember(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-members-devices-delete", Method: http.MethodDelete, Path: "/api/token-api/members/{id}/devices/{deviceId}",
		Summary:     "解绑 Token API 成员设备",
		Description: "移除成员设备席位并断开其 WebSocket（unbound + 4003），向同成员其它设备广播最新席位。",
		Tags:        []string{"token-api", "members"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPIDeviceIDInput) (*tokenAPIDeviceDeleteOutput, error) {
		return a.tokenAPIUnbindMemberDevice(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-list", Method: http.MethodGet, Path: "/api/token-api/codes",
		Summary:     "列出 Token API 授权码",
		Description: "返回当前账号的授权码（管理员 all=1 可见全部）；包含设备数、在线连接数与模板摘要。",
		Tags:        []string{"token-api", "codes"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, func(ctx context.Context, in *tokenAPIListInput) (*tokenAPICodesOutput, error) {
		return a.tokenAPIListCodes(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-create", Method: http.MethodPost, Path: "/api/token-api/codes",
		Summary:       "生成 Token API 授权码",
		Description:   "生成 TK-XXXX-XXXX-XXXX-XXXX 授权码；明文仅在本次响应返回；默认 maxDevices=3。",
		Tags:          []string{"token-api", "codes"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeCreateInput) (*tokenAPICodeCreateOutput, error) {
		return a.tokenAPICreateCode(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-get", Method: http.MethodGet, Path: "/api/token-api/codes/{id}",
		Summary:     "Token API 授权码详情",
		Description: "返回授权码、模板摘要与已绑定设备席位（含在线状态）。",
		Tags:        []string{"token-api", "codes"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeOutput, error) {
		return a.tokenAPIGetCode(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-update", Method: http.MethodPatch, Path: "/api/token-api/codes/{id}",
		Summary:     "修改 Token API 授权码",
		Description: "修改名称或设备席位上限；上限不得低于已绑定设备数。",
		Tags:        []string{"token-api", "codes"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeUpdateInput) (*tokenAPICodeOutput, error) {
		return a.tokenAPIUpdateCode(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-revoke", Method: http.MethodPost, Path: "/api/token-api/codes/{id}/revoke",
		Summary:     "注销 Token API 授权码",
		Description: "状态置为 revoked，在线设备收到 revoked 后断开；后续 WebSocket hello 返回 code_revoked。",
		Tags:        []string{"token-api", "codes"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeOutput, error) {
		return a.tokenAPIRevokeCode(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-restore", Method: http.MethodPost, Path: "/api/token-api/codes/{id}/restore",
		Summary:     "恢复 Token API 授权码",
		Description: "已注销授权码恢复为 active（已绑定设备保持不变）。",
		Tags:        []string{"token-api", "codes"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeOutput, error) {
		return a.tokenAPIRestoreCode(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-reveal", Method: http.MethodPost, Path: "/api/token-api/codes/{id}/reveal",
		Summary:     "查看 Token API 授权码明文",
		Description: "解密并返回授权码明文（授权码可随时再次查看；API 令牌需要 tokenapi:reveal scope），同时写入审计事件。",
		Tags:        []string{"token-api", "codes"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeRevealOutput, error) {
		return a.tokenAPIRevealCode(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-delete", Method: http.MethodDelete, Path: "/api/token-api/codes/{id}",
		Summary:     "删除 Token API 授权码",
		Description: "删除授权码及其设备席位，并断开在线连接。",
		Tags:        []string{"token-api", "codes"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeDeleteOutput, error) {
		return a.tokenAPIDeleteCode(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-codes-template-detach", Method: http.MethodDelete, Path: "/api/token-api/codes/{id}/template",
		Summary:     "解除授权码的模板绑定",
		Description: "清空模板绑定与参数；在线设备收到 config=null 并停止内核服务。",
		Tags:        []string{"token-api", "codes"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeOutput, error) {
		return a.tokenAPIDetachTemplate(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-devices-delete", Method: http.MethodDelete, Path: "/api/token-api/codes/{id}/devices/{deviceId}",
		Summary:     "解绑授权码设备",
		Description: "移除设备席位、断开其 WebSocket，并向同授权码其它设备广播最新席位。",
		Tags:        []string{"token-api", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *tokenAPIDeviceIDInput) (*tokenAPIDeviceDeleteOutput, error) {
		return a.tokenAPIUnbindDevice(ctx, in)
	})
	huma.Register(humaAPI, huma.Operation{
		OperationID: "tokenapi-member-login", Method: http.MethodPost, Path: "/api/token-api/member/login",
		Summary:     "成员账号登录换取 Token API 设备令牌",
		Description: "公开端点：校验成员账号密码与设备席位后签发 30 天有效的 hm_ 成员设备令牌；一个成员账号只允许在一个工作区启用 Token API。",
		Tags:        []string{"token-api", "members"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 422, 429, 500, 503},
	}, func(ctx context.Context, in *tokenAPIMemberLoginInput) (*tokenAPIMemberLoginOutput, error) {
		return a.tokenAPIMemberLogin(ctx, in)
	})
}

// ---------------------------------------------------------------------------
// template parsing / validation (pure helpers)
// ---------------------------------------------------------------------------

// tokenAPIDefaultSecret guess: names that look like credentials are secret
// unless the template metadata says otherwise.
func tokenAPIDefaultSecret(key string) bool {
	return tokenAPIDefaultSecretRegex.MatchString(key)
}

// tokenAPIExtractParams returns the placeholder names in body, in order of
// first appearance.
func tokenAPIExtractParams(body string) []string {
	matches := tokenAPIParamPattern.FindAllStringSubmatch(body, -1)
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) != 2 || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		out = append(out, match[1])
	}
	return out
}

func tokenAPIValidation(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

// tokenAPIValidateTemplateBody checks the template JSON object and returns
// the detected parameter names. A template body is either the split shape
// `{"client": {...}, "server": {...}}` or a legacy flat client object
// (optionally with a top-level `server` section) whose client routes live at
// the top level.
func tokenAPIValidateTemplateBody(raw string) (string, []string, *apierr.Error) {
	body := strings.TrimSpace(raw)
	if body == "" {
		return "", nil, tokenAPIValidation("模板内容不能为空：填写 JSON，至少包含 client.routes 数组", "body.body")
	}
	if len(body) > 64*1024 {
		return "", nil, tokenAPIValidation("模板内容不能超过 64 KB", "body.body")
	}
	if strings.ContainsRune(body, '\x00') {
		return "", nil, tokenAPIValidation("模板内容包含非法空字符", "body.body")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &obj); err != nil || obj == nil {
		return "", nil, tokenAPIValidation(
			"模板 body 必须是合法 JSON 对象；占位符写在字符串值里，例如 \"apiKey\": \"{{apiKey}}\"", "body.body")
	}
	if rawClient, ok := obj["client"]; ok {
		var client map[string]json.RawMessage
		if err := json.Unmarshal(rawClient, &client); err != nil || client == nil {
			return "", nil, tokenAPIValidation("模板 client 必须是 JSON 对象", "body.body.client")
		}
		if err := tokenAPIValidateClientObject(client, "body.body.client"); err != nil {
			return "", nil, err
		}
		for key := range obj {
			if key != "client" && key != "server" {
				return "", nil, tokenAPIValidation("拆分模板的顶层只能包含 client 与 server："+key, "body.body")
			}
		}
	} else {
		client := make(map[string]json.RawMessage, len(obj))
		for key, value := range obj {
			if key == "server" {
				continue
			}
			client[key] = value
		}
		if err := tokenAPIValidateClientObject(client, "body.body"); err != nil {
			return "", nil, err
		}
	}
	if rawServer, ok := obj["server"]; ok {
		if err := tokenAPIValidateServerObject(rawServer, "body.body.server"); err != nil {
			return "", nil, err
		}
	}
	return body, tokenAPIExtractParams(body), nil
}

// tokenAPIValidateClientObject validates the client-facing kernel config
// (routes/listen/injectHeaders/apiKey). The location prefix is `body.body` for
// legacy flat bodies and `body.body.client` for split bodies.
func tokenAPIValidateClientObject(obj map[string]json.RawMessage, loc string) *apierr.Error {
	rawRoutes, ok := obj["routes"]
	if !ok {
		return tokenAPIValidation("模板必须包含 routes 数组（reply9842 线路配置）", loc+".routes")
	}
	var routes []map[string]json.RawMessage
	if err := json.Unmarshal(rawRoutes, &routes); err != nil || len(routes) == 0 {
		return tokenAPIValidation("模板 routes 必须是非空数组", loc+".routes")
	}
	routeIDs := make(map[string]bool, len(routes))
	enabledCount := 0
	for i, route := range routes {
		routeLoc := fmt.Sprintf("%s.routes[%d]", loc, i)
		id := rawStringField(route, "id")
		if strings.TrimSpace(id) == "" {
			return tokenAPIValidation("每条线路必须有非空 id", routeLoc+".id")
		}
		if routeIDs[strings.TrimSpace(id)] {
			return tokenAPIValidation("线路 id 不能重复："+id, routeLoc+".id")
		}
		routeIDs[strings.TrimSpace(id)] = true
		server := rawStringField(route, "server")
		if strings.TrimSpace(server) == "" {
			return tokenAPIValidation("每条线路必须有非空 server（host:port）", routeLoc+".server")
		}
		host, port, splitErr := net.SplitHostPort(strings.TrimSpace(server))
		if splitErr != nil || strings.TrimSpace(host) == "" {
			return tokenAPIValidation("线路 server 必须是 host:port（如 fde2e.aiweb.xin:443）", routeLoc+".server")
		}
		if portNum, convErr := strconv.Atoi(port); convErr != nil || portNum < 1 || portNum > 65535 {
			return tokenAPIValidation("线路 server 端口必须是 1–65535 的数字", routeLoc+".server")
		}
		if kind, ok := route["kind"]; ok {
			var value string
			if err := json.Unmarshal(kind, &value); err != nil {
				return tokenAPIValidation("线路 kind 必须是字符串", routeLoc+".kind")
			}
			switch value {
			case "", "direct", "proxy", "relay", "service":
			default:
				return tokenAPIValidation("线路 kind 只支持 direct / proxy / relay / service", routeLoc+".kind")
			}
		}
		if rawProxy, ok := route["proxy"]; ok {
			var value string
			if err := json.Unmarshal(rawProxy, &value); err != nil {
				return tokenAPIValidation("线路 proxy 必须是字符串", routeLoc+".proxy")
			}
		}
		if rawName, ok := route["serverName"]; ok {
			var value string
			if err := json.Unmarshal(rawName, &value); err != nil {
				return tokenAPIValidation("线路 serverName 必须是字符串", routeLoc+".serverName")
			}
		}
		enabled := true
		if rawEnabled, ok := route["enabled"]; ok {
			var value bool
			if err := json.Unmarshal(rawEnabled, &value); err != nil {
				return tokenAPIValidation("线路 enabled 必须是布尔值", routeLoc+".enabled")
			}
			enabled = value
		}
		if enabled {
			enabledCount++
		}
		if rawInsecure, ok := route["insecure"]; ok {
			var value bool
			if err := json.Unmarshal(rawInsecure, &value); err != nil {
				return tokenAPIValidation("线路 insecure 必须是布尔值", routeLoc+".insecure")
			}
		}
		if rawTransport, ok := route["transport"]; ok {
			var value string
			if err := json.Unmarshal(rawTransport, &value); err != nil {
				return tokenAPIValidation("线路 transport 必须是字符串", routeLoc+".transport")
			}
			switch value {
			case "", "auto", "tcp", "quic":
			default:
				return tokenAPIValidation("线路 transport 只支持 auto / tcp / quic", routeLoc+".transport")
			}
		}
	}
	if enabledCount == 0 {
		return tokenAPIValidation("模板至少需要一条启用的线路（enabled 不能全为 false）", loc+".routes")
	}
	if rawListen, ok := obj["listen"]; ok {
		var value string
		if err := json.Unmarshal(rawListen, &value); err != nil || strings.TrimSpace(value) == "" {
			return tokenAPIValidation("listen 必须是非空字符串，如 127.0.0.1:18899", loc+".listen")
		}
		host, port, splitErr := net.SplitHostPort(strings.TrimSpace(value))
		ip := net.ParseIP(host)
		if splitErr != nil || ip == nil || !ip.IsLoopback() || port == "" {
			return tokenAPIValidation("listen 必须是本机回环地址（127.0.0.1 或 ::1）", loc+".listen")
		}
		if portNum, convErr := strconv.Atoi(port); convErr != nil || portNum < 1 || portNum > 65535 {
			return tokenAPIValidation("listen 端口必须是 1–65535 的数字", loc+".listen")
		}
	}
	if rawHeaders, ok := obj["injectHeaders"]; ok {
		var value map[string]string
		if err := json.Unmarshal(rawHeaders, &value); err != nil {
			return tokenAPIValidation("injectHeaders 必须是字符串键值对象", loc+".injectHeaders")
		}
		for k, v := range value {
			if !tokenAPIHeaderNameOK(k) {
				return tokenAPIValidation("injectHeaders 的 header 名不合法："+k, loc+".injectHeaders")
			}
			if !tokenAPIHeaderValueOK(v) {
				return tokenAPIValidation("injectHeaders 的 header 值不合法："+k, loc+".injectHeaders")
			}
		}
	}
	if rawKey, ok := obj["apiKey"]; ok {
		var value string
		if err := json.Unmarshal(rawKey, &value); err != nil {
			return tokenAPIValidation("apiKey 必须是字符串", loc+".apiKey")
		}
	}
	return nil
}

// tokenAPIValidateServerObject validates the server-side usage-query section.
// It carries the Magpie web origin, its web key (never sent to clients) and an
// optional API key override.
func tokenAPIValidateServerObject(raw json.RawMessage, loc string) *apierr.Error {
	var srv map[string]json.RawMessage
	if err := json.Unmarshal(raw, &srv); err != nil || srv == nil {
		return tokenAPIValidation("模板 server 必须是 JSON 对象", loc)
	}
	for key := range srv {
		switch key {
		case "url", "webKey", "apiKey":
		default:
			return tokenAPIValidation("模板 server 只支持 url / webKey / apiKey："+key, loc)
		}
	}
	urlRaw, ok := srv["url"]
	if !ok {
		return tokenAPIValidation("模板 server 必须包含 url（Magpie Web 地址，如 https://fde2e.aiweb.xin）", loc+".url")
	}
	var serverURL string
	if err := json.Unmarshal(urlRaw, &serverURL); err != nil || strings.TrimSpace(serverURL) == "" {
		return tokenAPIValidation("server.url 必须是非空字符串", loc+".url")
	}
	if !tokenAPIParamPattern.MatchString(serverURL) {
		if err := validateTokenAPIMagpieURL(serverURL); err != nil {
			return tokenAPIValidation(err.Error(), loc+".url")
		}
	}
	if webKeyRaw, ok := srv["webKey"]; ok {
		var webKey string
		if err := json.Unmarshal(webKeyRaw, &webKey); err != nil || strings.TrimSpace(webKey) == "" {
			return tokenAPIValidation("server.webKey 必须是非空字符串（可用 {{MAGPIE_WEB_KEY}} 占位符）", loc+".webKey")
		}
	}
	if rawAPIKey, ok := srv["apiKey"]; ok {
		var apiKey string
		if err := json.Unmarshal(rawAPIKey, &apiKey); err != nil {
			return tokenAPIValidation("server.apiKey 必须是字符串", loc+".apiKey")
		}
	}
	return nil
}

func validateTokenAPIMagpieURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("server.url 必须是 http(s)://host 形式的 Magpie Web 地址")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("server.url 只支持 http / https")
	}
	if parsed.User != nil {
		return fmt.Errorf("server.url 不能包含用户凭据")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("server.url 不能包含查询串或片段")
	}
	if p := strings.TrimRight(parsed.Path, "/"); p != "" {
		return fmt.Errorf("server.url 只能是 origin（不带路径）")
	}
	return nil
}

// tokenAPIHeaderNameOK mirrors the Rust kernel's inject_headers name rules.
func tokenAPIHeaderNameOK(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c))) {
			return false
		}
	}
	switch strings.ToLower(name) {
	case "host", "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade", "content-length":
		return false
	}
	return true
}

// tokenAPIHeaderValueOK mirrors the Rust kernel's inject_headers value rules.
func tokenAPIHeaderValueOK(value string) bool {
	if strings.HasPrefix(value, " ") || strings.HasPrefix(value, "\t") {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

func rawStringField(obj map[string]json.RawMessage, key string) string {
	raw, ok := obj[key]
	if !ok {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}

// tokenAPIResolveParams merges detected placeholders with template metadata.
// Metadata referencing a key absent from the body is rejected.
func tokenAPIResolveParams(detected []string, provided []tokenAPIParamInput, existing []tokenAPIParam) ([]tokenAPIParam, *apierr.Error) {
	detectedSet := make(map[string]bool, len(detected))
	for _, key := range detected {
		detectedSet[key] = true
	}
	existingByKey := make(map[string]tokenAPIParam, len(existing))
	for _, p := range existing {
		existingByKey[p.Key] = p
	}
	providedByKey := make(map[string]tokenAPIParamInput, len(provided))
	for i, p := range provided {
		key := strings.TrimSpace(p.Key)
		if !tokenAPIParamKeyPattern.MatchString(key) {
			return nil, tokenAPIValidation("参数名不合法：须以字母/下划线开头，仅含字母数字 . _ -，最长 64 字符",
				fmt.Sprintf("body.params[%d].key", i))
		}
		if !detectedSet[key] {
			return nil, tokenAPIValidation(fmt.Sprintf("参数「%s」未出现在模板 body 的 {{%s}} 占位符中", key, key),
				fmt.Sprintf("body.params[%d].key", i))
		}
		if _, dup := providedByKey[key]; dup {
			return nil, tokenAPIValidation(fmt.Sprintf("参数「%s」重复", key), fmt.Sprintf("body.params[%d].key", i))
		}
		providedByKey[key] = p
	}
	out := make([]tokenAPIParam, 0, len(detected))
	for _, key := range detected {
		param, ok := existingByKey[key]
		if !ok {
			param = tokenAPIParam{Key: key, Label: key, Secret: tokenAPIDefaultSecret(key)}
		}
		if input, ok := providedByKey[key]; ok {
			if input.Label != nil {
				param.Label = strings.TrimSpace(*input.Label)
			}
			if input.Description != nil {
				param.Description = strings.TrimSpace(*input.Description)
			}
			if input.Placeholder != nil {
				param.Placeholder = strings.TrimSpace(*input.Placeholder)
			}
			if input.Secret != nil {
				param.Secret = *input.Secret
			}
		}
		if param.Label == "" {
			param.Label = key
		}
		if utf8.RuneCountInString(param.Label) > 64 {
			return nil, tokenAPIValidation(fmt.Sprintf("参数「%s」的展示名不能超过 64 个字符", key), "body.params")
		}
		if utf8.RuneCountInString(param.Description) > 200 {
			return nil, tokenAPIValidation(fmt.Sprintf("参数「%s」的说明不能超过 200 个字符", key), "body.params")
		}
		if utf8.RuneCountInString(param.Placeholder) > 120 {
			return nil, tokenAPIValidation(fmt.Sprintf("参数「%s」的输入提示不能超过 120 个字符", key), "body.params")
		}
		out = append(out, param)
	}
	return out, nil
}

// tokenAPIServerConfig is the rendered server-side section: which Magpie web
// origin/key to query for this code, and optionally which API key to use.
type tokenAPIServerConfig struct {
	URL    string
	WebKey string
	APIKey string
}

// tokenAPIRenderedTemplate is a template body rendered with a code's values.
// Client is the only part ever sent over WebSocket/config pushes; Server stays
// on Hive.
type tokenAPIRenderedTemplate struct {
	Client map[string]any
	Server tokenAPIServerConfig
}

// tokenAPIRenderTemplate substitutes values into the whole body (both client
// and server sections), then splits the result. Legacy flat bodies render as
// client only with a zero Server section (global MAGPIE_* fallback).
func tokenAPIRenderTemplate(params []tokenAPIParam, body string, values map[string]string) (tokenAPIRenderedTemplate, *apierr.Error) {
	missing := make([]apierr.Detail, 0)
	for _, param := range params {
		if strings.TrimSpace(values[param.Key]) == "" {
			missing = append(missing, apierr.Detail{
				Message:  fmt.Sprintf("缺少必填参数「%s」（%s）", param.Label, param.Key),
				Location: "params." + param.Key,
			})
		}
	}
	if len(missing) > 0 {
		return tokenAPIRenderedTemplate{}, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"模板参数未填写完整：请为每个识别到的参数字段填写值").WithDetails(missing...)
	}
	var tree any
	if err := json.Unmarshal([]byte(body), &tree); err != nil {
		return tokenAPIRenderedTemplate{}, tokenAPIValidation("模板替换参数后不是合法 JSON 对象", "body.body")
	}
	renderedTree := tokenAPISubstituteTree(tree, values)
	rendered, err := json.Marshal(renderedTree)
	if err != nil {
		return tokenAPIRenderedTemplate{}, tokenAPIValidation("模板替换参数后不是合法 JSON 对象", "body.body")
	}
	if leftover := tokenAPIParamPattern.FindString(string(rendered)); leftover != "" {
		return tokenAPIRenderedTemplate{}, tokenAPIValidation("模板仍包含未解析的占位符："+leftover, "body.body")
	}
	var full map[string]any
	if err := json.Unmarshal(rendered, &full); err != nil || full == nil {
		return tokenAPIRenderedTemplate{}, tokenAPIValidation("模板替换参数后不是合法 JSON 对象", "body.body")
	}
	out := tokenAPIRenderedTemplate{}
	if rawClient, ok := full["client"]; ok {
		client, ok := rawClient.(map[string]any)
		if !ok || client == nil {
			return tokenAPIRenderedTemplate{}, tokenAPIValidation("模板 client 必须是 JSON 对象", "body.body.client")
		}
		out.Client = client
	} else {
		client := make(map[string]any, len(full))
		for key, value := range full {
			if key == "server" {
				continue
			}
			client[key] = value
		}
		out.Client = client
	}
	if rawServer, ok := full["server"]; ok {
		srv, ok := rawServer.(map[string]any)
		if !ok || srv == nil {
			return tokenAPIRenderedTemplate{}, tokenAPIValidation("模板 server 必须是 JSON 对象", "body.body.server")
		}
		asString := func(key string) (string, *apierr.Error) {
			raw, ok := srv[key]
			if !ok {
				return "", nil
			}
			value, ok := raw.(string)
			if !ok {
				return "", tokenAPIValidation(fmt.Sprintf("server.%s 必须是字符串", key), "body.body.server."+key)
			}
			return strings.TrimSpace(value), nil
		}
		var apiErr *apierr.Error
		if out.Server.URL, apiErr = asString("url"); apiErr != nil {
			return tokenAPIRenderedTemplate{}, apiErr
		}
		if out.Server.WebKey, apiErr = asString("webKey"); apiErr != nil {
			return tokenAPIRenderedTemplate{}, apiErr
		}
		if out.Server.APIKey, apiErr = asString("apiKey"); apiErr != nil {
			return tokenAPIRenderedTemplate{}, apiErr
		}
		if out.Server.URL == "" {
			return tokenAPIRenderedTemplate{}, tokenAPIValidation("server.url 渲染后不能为空", "body.body.server.url")
		}
		if err := validateTokenAPIMagpieURL(out.Server.URL); err != nil {
			return tokenAPIRenderedTemplate{}, tokenAPIValidation(err.Error(), "body.body.server.url")
		}
		if rawWebKey, ok := srv["webKey"]; ok {
			if out.Server.WebKey == "" {
				return tokenAPIRenderedTemplate{}, tokenAPIValidation("server.webKey 渲染后不能为空", "body.body.server.webKey")
			}
			_ = rawWebKey
		}
	}
	return out, nil
}

// tokenAPIRenderConfig substitutes values into body and returns the rendered
// client section (the only part that may reach a client).
func tokenAPIRenderConfig(params []tokenAPIParam, body string, values map[string]string) (map[string]any, *apierr.Error) {
	rendered, apiErr := tokenAPIRenderTemplate(params, body, values)
	if apiErr != nil {
		return nil, apiErr
	}
	return rendered.Client, apiErr
}

// tokenAPISubstituteTree replaces {{param}} placeholders inside JSON string
// values after parsing, so parameter values are escaped by json.Marshal and
// cannot inject additional JSON structure.
func tokenAPISubstituteTree(node any, values map[string]string) any {
	replace := func(s string) string {
		return tokenAPIParamPattern.ReplaceAllStringFunc(s, func(match string) string {
			sub := tokenAPIParamPattern.FindStringSubmatch(match)
			if len(sub) != 2 {
				return match
			}
			return values[sub[1]]
		})
	}
	switch typed := node.(type) {
	case string:
		return replace(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = tokenAPISubstituteTree(item, values)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			out[replace(k)] = tokenAPISubstituteTree(v, values)
		}
		return out
	default:
		return node
	}
}

func tokenAPISplitParams(params []tokenAPIParam, values map[string]string) (nonSecret map[string]string, secrets map[string]string) {
	nonSecret = map[string]string{}
	secrets = map[string]string{}
	for _, param := range params {
		value := values[param.Key]
		if param.Secret {
			secrets[param.Key] = value
		} else {
			nonSecret[param.Key] = value
		}
	}
	return nonSecret, secrets
}

// ---------------------------------------------------------------------------
// crypto helpers
// ---------------------------------------------------------------------------

func tokenAPICryptoKey(a *api) ([]byte, *apierr.Error) {
	key, err := endpointcrypto.DeriveTokenAPIKey(a.cfg.AuthSecret)
	if err != nil {
		a.logger.Error("token-api: derive secrets key failed", "error", err)
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"服务端未配置凭据加密密钥").
			WithAction("请联系管理员配置 AUTH_SECRET")
	}
	return key, nil
}

func tokenAPISealString(a *api, aad, plaintext string) ([]byte, *apierr.Error) {
	key, apiErr := tokenAPICryptoKey(a)
	if apiErr != nil {
		return nil, apiErr
	}
	sealed, err := endpointcrypto.Encrypt(key, []byte(plaintext), []byte(aad))
	if err != nil {
		a.logger.Error("token-api: encrypt failed", "error", err)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据加密失败")
	}
	return sealed, nil
}

func tokenAPIOpenString(a *api, aad string, sealed []byte) (string, *apierr.Error) {
	if len(sealed) == 0 {
		return "", apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据数据缺失")
	}
	key, apiErr := tokenAPICryptoKey(a)
	if apiErr != nil {
		return "", apiErr
	}
	plain, err := endpointcrypto.Decrypt(key, sealed, []byte(aad))
	if err != nil {
		a.logger.Error("token-api: decrypt failed", "aad_prefix", strings.SplitN(aad, "/", 2)[0])
		return "", apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据解密失败")
	}
	return string(plain), nil
}

func tokenAPISealSecrets(a *api, codeID string, secrets map[string]string) ([]byte, *apierr.Error) {
	if len(secrets) == 0 {
		return nil, nil
	}
	plain, err := json.Marshal(secrets)
	if err != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据处理失败")
	}
	return tokenAPISealString(a, tokenAPIParamsAADPrefix+codeID, string(plain))
}

func tokenAPIOpenSecrets(a *api, codeID string, sealed []byte) (map[string]string, *apierr.Error) {
	if len(sealed) == 0 {
		return map[string]string{}, nil
	}
	plain, apiErr := tokenAPIOpenString(a, tokenAPIParamsAADPrefix+codeID, sealed)
	if apiErr != nil {
		return nil, apiErr
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(plain), &out); err != nil {
		a.logger.Error("token-api: decode secrets failed", "code_id", codeID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据数据损坏")
	}
	return out, nil
}

func tokenAPINewUUID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	h := hex.EncodeToString(buf)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32], nil
}

func tokenAPIGenerateCode() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("TK")
	for i := 0; i < 16; i++ {
		if i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(tokenAPIAlpha[int(buf[i])%len(tokenAPIAlpha)])
	}
	return b.String(), nil
}

func tokenAPINormalizeCode(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

func tokenAPICodeHash(code string) string {
	sum := sha256.Sum256([]byte(tokenAPINormalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

func tokenAPIMaskCode(code string) string {
	if utf8.RuneCountInString(code) <= 10 {
		return "••••"
	}
	runes := []rune(code)
	return string(runes[:7]) + "…" + string(runes[len(runes)-4:])
}

// ---------------------------------------------------------------------------
// access / audit / load helpers
// ---------------------------------------------------------------------------

func (a *api) tokenAPIRequireScope(ctx context.Context, scope string) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return session.Snapshot{}, apiErr
	}
	if apiErr := requireScope(ctx, scope); apiErr != nil {
		return session.Snapshot{}, apiErr
	}
	if apiErr := a.requireModuleCapability(ctx, snap, tokenAPICapabilityForScope(scope)); apiErr != nil {
		return session.Snapshot{}, apiErr
	}
	if apiErr := a.enforceAppGate(ctx, snap, "tokenapi"); apiErr != nil {
		return session.Snapshot{}, apiErr
	}
	return snap, nil
}

// tokenAPIAdminConsole reports whether the snapshot may act across accounts.
// Matches requireAdminConsole: a browser admin session or a CLI-minted admin
// token, never a self-service PAT (even for an admin account).
func tokenAPIAdminConsole(snap session.Snapshot) bool {
	if !isAdmin(snap) {
		return false
	}
	return !snap.Machine() || snap.TokenIssuedVia == session.IssuedViaCLI
}

func (a *api) tokenAPIListAccountFilter(snap session.Snapshot, all bool) (accountID string, err *apierr.Error) {
	if all && !tokenAPIAdminConsole(snap) {
		return "", apierr.New(http.StatusForbidden, apierr.CodeForbidden, "不能查看其它账号的数据").
			WithHint("all=1 仅管理员控制台可用").WithAction("请去掉 all 参数或联系管理员")
	}
	if all {
		return "", nil
	}
	return snap.AccountID, nil
}

func (a *api) tokenAPICanAccess(snap session.Snapshot, ownerAccountID string) bool {
	return snap.AccountID == ownerAccountID || tokenAPIAdminConsole(snap)
}

func tokenAPINotFound(message string) *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, message)
}

type tokenAPITemplateRow struct {
	ID          string
	AccountID   string
	Name        string
	Description string
	Body        string
	Params      []tokenAPIParam
	Version     int
	UsedBy      int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func tokenAPIScanTemplate(row pgx.Row) (tokenAPITemplateRow, error) {
	var r tokenAPITemplateRow
	var rawParams []byte
	err := row.Scan(&r.ID, &r.AccountID, &r.Name, &r.Description, &r.Body, &rawParams,
		&r.Version, &r.UsedBy, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(rawParams, &r.Params); err != nil {
		return r, err
	}
	if r.Params == nil {
		r.Params = []tokenAPIParam{}
	}
	return r, nil
}

func (r tokenAPITemplateRow) dto() tokenAPITemplateDTO {
	return tokenAPITemplateDTO{
		ID:          r.ID,
		AccountID:   r.AccountID,
		Name:        r.Name,
		Description: r.Description,
		Body:        r.Body,
		Params:      r.Params,
		Version:     r.Version,
		UsedBy:      r.UsedBy,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

const tokenAPITemplateColumns = `
t.id::text, t.account_id::text, t.name, t.description, t.body, t.params,
t.version, (SELECT count(*) FROM token_api_codes c WHERE c.template_id = t.id) AS used_by,
t.created_at, t.updated_at`

func (a *api) tokenAPILoadTemplate(ctx context.Context, snap session.Snapshot, id string) (tokenAPITemplateRow, *apierr.Error) {
	if !isUUID(id) {
		return tokenAPITemplateRow{}, tokenAPINotFound("模板不存在")
	}
	row, err := tokenAPIScanTemplate(a.pool.QueryRow(ctx, `
SELECT `+tokenAPITemplateColumns+`
FROM token_api_templates t WHERE t.id = $1::text::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return tokenAPITemplateRow{}, tokenAPINotFound("模板不存在")
	}
	if err != nil {
		return tokenAPITemplateRow{}, internalError(a.logger, "token-api: load template", err)
	}
	if !a.tokenAPICanAccess(snap, row.AccountID) {
		return tokenAPITemplateRow{}, tokenAPINotFound("模板不存在")
	}
	return row, nil
}

type tokenAPICodeRow struct {
	ID                string
	AccountID         string
	Kind              string
	MemberAccountID   *string
	MemberUsername    *string
	MemberDisplayName *string
	Name              string
	CodeSealed        []byte
	Status            string
	MaxDevices        int
	TemplateID        *string
	TemplateName      *string
	TemplateVer       *int
	Params            map[string]string
	Secrets           []byte
	AppliedAt         *time.Time
	RevokedAt         *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
	DeviceCount       int
}

func tokenAPIScanCode(row pgx.Row, withDevices bool) (tokenAPICodeRow, error) {
	var r tokenAPICodeRow
	var templateID, templateName, memberAccountID, memberUsername, memberDisplayName pgtype.Text
	var templateVer pgtype.Int4
	var paramsRaw []byte
	var appliedAt, revokedAt pgtype.Timestamptz
	err := row.Scan(&r.ID, &r.AccountID, &r.Kind, &memberAccountID, &memberUsername, &memberDisplayName,
		&r.Name, &r.CodeSealed, &r.Status, &r.MaxDevices,
		&templateID, &templateName, &templateVer, &paramsRaw, &r.Secrets,
		&appliedAt, &revokedAt, &r.CreatedAt, &r.UpdatedAt, &r.DeviceCount)
	if err != nil {
		return r, err
	}
	if templateID.Valid {
		v := templateID.String
		r.TemplateID = &v
	}
	if templateName.Valid {
		v := templateName.String
		r.TemplateName = &v
	}
	if templateVer.Valid {
		v := int(templateVer.Int32)
		r.TemplateVer = &v
	}
	if memberAccountID.Valid {
		v := memberAccountID.String
		r.MemberAccountID = &v
	}
	if memberUsername.Valid {
		v := memberUsername.String
		r.MemberUsername = &v
	}
	if memberDisplayName.Valid {
		v := memberDisplayName.String
		r.MemberDisplayName = &v
	}
	if appliedAt.Valid {
		v := appliedAt.Time
		r.AppliedAt = &v
	}
	if revokedAt.Valid {
		v := revokedAt.Time
		r.RevokedAt = &v
	}
	r.Params = map[string]string{}
	if len(paramsRaw) > 0 {
		_ = json.Unmarshal(paramsRaw, &r.Params)
	}
	_ = withDevices
	return r, nil
}

const tokenAPICodeColumns = `
c.id::text, c.account_id::text, c.kind, c.member_account_id::text, m.username, m.display_name,
c.name, c.code_sealed, c.status, c.max_devices,
c.template_id::text, t.name, t.version, c.params, c.secrets_sealed,
c.applied_at, c.revoked_at, c.created_at, c.updated_at,
(SELECT count(*) FROM token_api_devices d WHERE d.code_id = c.id) AS device_count`

const tokenAPICodeFrom = `
FROM token_api_codes c
LEFT JOIN token_api_templates t ON t.id = c.template_id
LEFT JOIN accounts m ON m.id = c.member_account_id`

func (a *api) tokenAPILoadCode(ctx context.Context, snap session.Snapshot, id string) (tokenAPICodeRow, *apierr.Error) {
	if !isUUID(id) {
		return tokenAPICodeRow{}, tokenAPINotFound("授权码不存在")
	}
	row, err := tokenAPIScanCode(a.pool.QueryRow(ctx, `
SELECT `+tokenAPICodeColumns+`
`+tokenAPICodeFrom+`
WHERE c.id = $1::text::uuid`, id), false)
	if errors.Is(err, pgx.ErrNoRows) {
		return tokenAPICodeRow{}, tokenAPINotFound("授权码不存在")
	}
	if err != nil {
		return tokenAPICodeRow{}, internalError(a.logger, "token-api: load code", err)
	}
	if !a.tokenAPICanAccess(snap, row.AccountID) {
		return tokenAPICodeRow{}, tokenAPINotFound("授权码不存在")
	}
	return row, nil
}

func isUUID(raw string) bool {
	if len(raw) != 36 {
		return false
	}
	for i, c := range raw {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

// tokenAPICodeDTO builds the API representation. devices is only loaded for
// detail responses (pass nil for list).
func (a *api) tokenAPICodeDTO(ctx context.Context, row tokenAPICodeRow, devices []tokenAPIDeviceDTO) (tokenAPICodeDTO, *apierr.Error) {
	plain, apiErr := tokenAPIOpenString(a, tokenAPICodeAADPrefix+row.ID, row.CodeSealed)
	if apiErr != nil {
		return tokenAPICodeDTO{}, apiErr
	}
	secrets, apiErr := tokenAPIOpenSecrets(a, row.ID, row.Secrets)
	if apiErr != nil {
		return tokenAPICodeDTO{}, apiErr
	}
	params := make(map[string]string, len(row.Params)+len(secrets))
	for k, v := range row.Params {
		params[k] = v
	}
	for k := range secrets {
		params[k] = tokenAPIMask
	}
	dto := tokenAPICodeDTO{
		ID:          row.ID,
		AccountID:   row.AccountID,
		Kind:        row.Kind,
		Name:        row.Name,
		CodeMasked:  tokenAPIMaskCode(plain),
		Status:      row.Status,
		MaxDevices:  row.MaxDevices,
		DeviceCount: row.DeviceCount,
		OnlineCount: a.tokenAPIHub.onlineCount(row.ID),
		Params:      params,
		AppliedAt:   row.AppliedAt,
		RevokedAt:   row.RevokedAt,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
		Devices:     devices,
	}
	if row.Kind == "member" && row.MemberAccountID != nil {
		username := ""
		if row.MemberUsername != nil {
			username = *row.MemberUsername
		}
		displayName := ""
		if row.MemberDisplayName != nil {
			displayName = *row.MemberDisplayName
		}
		dto.Member = &tokenAPIMemberRef{AccountID: *row.MemberAccountID, Username: username, DisplayName: displayName}
	}
	if row.TemplateID != nil && row.TemplateName != nil && row.TemplateVer != nil {
		dto.Template = &tokenAPITemplateRef{ID: *row.TemplateID, Name: *row.TemplateName, Version: *row.TemplateVer}
	}
	return dto, nil
}

func (a *api) tokenAPILoadDevices(ctx context.Context, codeID string) ([]tokenAPIDeviceDTO, error) {
	rows, err := a.pool.Query(ctx, `
SELECT device_id, name, platform, app_version, last_seen_at, created_at, updated_at
FROM token_api_devices WHERE code_id = $1::text::uuid
ORDER BY created_at ASC, device_id ASC`, codeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	online := a.tokenAPIHub.onlineDevices(codeID)
	out := make([]tokenAPIDeviceDTO, 0)
	for rows.Next() {
		var d tokenAPIDeviceDTO
		var lastSeen pgtype.Timestamptz
		if err := rows.Scan(&d.DeviceID, &d.Name, &d.Platform, &d.AppVersion, &lastSeen, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		if lastSeen.Valid {
			v := lastSeen.Time
			d.LastSeenAt = &v
		}
		d.Online = online[d.DeviceID]
		out = append(out, d)
	}
	return out, rows.Err()
}

func (a *api) tokenAPIAudit(ctx context.Context, qtx *sqlcgen.Queries, snap session.Snapshot, eventType, targetID string, meta map[string]any) error {
	metaReq := requestMetaFrom(ctx)
	var target *string
	if targetID != "" {
		target = &targetID
	}
	return audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		TargetKind: "token-api",
		TargetID:   target,
		Summary:    audit.Summary(eventType, ""),
		Severity:   audit.SeverityInfo,
		IP:         metaReq.IP,
		UserAgent:  metaReq.UserAgent,
		Meta:       meta,
	})
}

func (a *api) tokenAPIBegin(ctx context.Context) (pgx.Tx, *sqlcgen.Queries, *apierr.Error) {
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, nil, internalError(a.logger, "token-api: begin transaction", err)
	}
	return tx, a.queries.WithTx(tx), nil
}

// ---------------------------------------------------------------------------
// template handlers
// ---------------------------------------------------------------------------

func (a *api) tokenAPIListTemplates(ctx context.Context, in *tokenAPIListInput) (*tokenAPITemplatesOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	accountID, apiErr := a.tokenAPIListAccountFilter(snap, in.All)
	if apiErr != nil {
		return nil, apiErr
	}
	var rows pgx.Rows
	var err error
	if accountID == "" {
		rows, err = a.pool.Query(ctx, `SELECT `+tokenAPITemplateColumns+`
FROM token_api_templates t ORDER BY t.created_at DESC, t.id DESC`)
	} else {
		rows, err = a.pool.Query(ctx, `SELECT `+tokenAPITemplateColumns+`
FROM token_api_templates t WHERE t.account_id = $1::text::uuid
ORDER BY t.created_at DESC, t.id DESC`, accountID)
	}
	if err != nil {
		return nil, internalError(a.logger, "token-api: list templates", err)
	}
	defer rows.Close()
	items := make([]tokenAPITemplateDTO, 0)
	for rows.Next() {
		row, scanErr := tokenAPIScanTemplate(rows)
		if scanErr != nil {
			return nil, internalError(a.logger, "token-api: scan template", scanErr)
		}
		items = append(items, row.dto())
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "token-api: iterate templates", rowsErr)
	}
	out := &tokenAPITemplatesOutput{CacheControl: "no-store"}
	out.Body.Items = items
	return out, nil
}

func tokenAPIValidateTemplateName(raw string) (string, *apierr.Error) {
	name := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return "", tokenAPIValidation("模板名称须为 1–64 个字符", "body.name")
	}
	return name, nil
}

func tokenAPIValidateDescription(raw string) (string, *apierr.Error) {
	desc := strings.TrimSpace(raw)
	if utf8.RuneCountInString(desc) > 500 {
		return "", tokenAPIValidation("描述不能超过 500 个字符", "body.description")
	}
	return desc, nil
}

func (a *api) tokenAPICreateTemplate(ctx context.Context, in *tokenAPITemplateCreateInput) (*tokenAPITemplateOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	name, apiErr := tokenAPIValidateTemplateName(in.Body.Name)
	if apiErr != nil {
		return nil, apiErr
	}
	desc, apiErr := tokenAPIValidateDescription(in.Body.Description)
	if apiErr != nil {
		return nil, apiErr
	}
	body, detected, apiErr := tokenAPIValidateTemplateBody(in.Body.Body)
	if apiErr != nil {
		return nil, apiErr
	}
	params, apiErr := tokenAPIResolveParams(detected, in.Body.Params, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return nil, internalError(a.logger, "token-api: encode params", err)
	}
	id, err := tokenAPINewUUID()
	if err != nil {
		return nil, internalError(a.logger, "token-api: uuid", err)
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var createdAt, updatedAt time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO token_api_templates (id, account_id, name, description, body, params)
VALUES ($1::text::uuid, $2::text::uuid, $3, $4, $5, $6::jsonb)
RETURNING created_at, updated_at`,
		id, snap.AccountID, name, desc, body, paramsJSON).Scan(&createdAt, &updatedAt); err != nil {
		return nil, internalError(a.logger, "token-api: insert template", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.template.create", id, map[string]any{
		"name": name, "params": len(params),
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit template create", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit template create", err)
	}
	row := tokenAPITemplateRow{
		ID: id, AccountID: snap.AccountID, Name: name, Description: desc, Body: body,
		Params: params, Version: 1, UsedBy: 0, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
	return &tokenAPITemplateOutput{CacheControl: "no-store", Body: struct {
		Template tokenAPITemplateDTO `json:"template" doc:"模板"`
	}{Template: row.dto()}}, nil
}

func (a *api) tokenAPIGetTemplate(ctx context.Context, in *tokenAPITemplateIDInput) (*tokenAPITemplateOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadTemplate(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	return &tokenAPITemplateOutput{CacheControl: "no-store", Body: struct {
		Template tokenAPITemplateDTO `json:"template" doc:"模板"`
	}{Template: row.dto()}}, nil
}

func (a *api) tokenAPIUpdateTemplate(ctx context.Context, in *tokenAPITemplateUpdateInput) (*tokenAPITemplateOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadTemplate(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	name := row.Name
	if in.Body.Name != nil {
		name, apiErr = tokenAPIValidateTemplateName(*in.Body.Name)
		if apiErr != nil {
			return nil, apiErr
		}
	}
	desc := row.Description
	if in.Body.Description != nil {
		desc, apiErr = tokenAPIValidateDescription(*in.Body.Description)
		if apiErr != nil {
			return nil, apiErr
		}
	}
	body := row.Body
	existingParams := row.Params
	if in.Body.Body != nil {
		validated, detected, vErr := tokenAPIValidateTemplateBody(*in.Body.Body)
		if vErr != nil {
			return nil, vErr
		}
		body = validated
		existingParams = filterParamsToDetected(row.Params, detected)
	}
	_, detected, vErr := tokenAPIValidateTemplateBody(body)
	if vErr != nil {
		return nil, vErr
	}
	params, apiErr := tokenAPIResolveParams(detected, in.Body.Params, existingParams)
	if apiErr != nil {
		return nil, apiErr
	}
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return nil, internalError(a.logger, "token-api: encode params", err)
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize with concurrent template applies and validate every bound code
	// before changing anything: an added/renamed parameter or a changed body
	// must never silently render a null config for already-bound devices.
	if err := tx.QueryRow(ctx, `
SELECT version FROM token_api_templates WHERE id = $1::text::uuid FOR UPDATE`, row.ID).Scan(new(int)); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, tokenAPINotFound("模板不存在")
		}
		return nil, internalError(a.logger, "token-api: lock template for update", err)
	}
	if err := a.tokenAPIMigrateTemplateCodes(ctx, tx, row.ID, params, body); err != nil {
		return nil, err
	}

	var version int
	var updatedAt time.Time
	if err := tx.QueryRow(ctx, `
UPDATE token_api_templates
SET name = $2, description = $3, body = $4, params = $5::jsonb,
    version = version + 1, updated_at = now()
WHERE id = $1::text::uuid
RETURNING version, updated_at`, row.ID, name, desc, body, paramsJSON).Scan(&version, &updatedAt); err != nil {
		return nil, internalError(a.logger, "token-api: update template", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.template.update", row.ID, map[string]any{
		"name": name, "version": version,
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit template update", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit template update", err)
	}
	row.Name, row.Description, row.Body, row.Params, row.Version, row.UpdatedAt = name, desc, body, params, version, updatedAt
	// Push the new resolved config to every bound code's online devices.
	if codeIDs, err := a.tokenAPICodeIDsForTemplate(ctx, row.ID); err == nil {
		for _, codeID := range codeIDs {
			a.tokenAPIHub.broadcastConfig(ctx, a, codeID)
		}
	} else {
		a.logger.Warn("token-api: list codes for template push failed", "template_id", row.ID, "error", err)
	}
	return &tokenAPITemplateOutput{CacheControl: "no-store", Body: struct {
		Template tokenAPITemplateDTO `json:"template" doc:"模板"`
	}{Template: row.dto()}}, nil
}

// tokenAPIMigrateTemplateCodes validates every code bound to templateID
// against the new params/body and migrates stored parameter values when a
// field becomes secret (moved into secrets_sealed) or is removed. Any code
// missing a required parameter or failing to render rejects the update.
func (a *api) tokenAPIMigrateTemplateCodes(ctx context.Context, tx pgx.Tx, templateID string, params []tokenAPIParam, body string) *apierr.Error {
	rows, err := tx.Query(ctx, `
SELECT id::text, name, params, secrets_sealed
FROM token_api_codes WHERE template_id = $1::text::uuid FOR UPDATE`, templateID)
	if err != nil {
		return internalError(a.logger, "token-api: lock bound codes for template update", err)
	}
	type boundCode struct {
		id      string
		name    string
		nonSec  map[string]string
		secrets map[string]string
	}
	codes := make([]boundCode, 0)
	for rows.Next() {
		var code boundCode
		var rawParams, sealed []byte
		if scanErr := rows.Scan(&code.id, &code.name, &rawParams, &sealed); scanErr != nil {
			rows.Close()
			return internalError(a.logger, "token-api: scan bound code", scanErr)
		}
		code.nonSec = map[string]string{}
		if len(rawParams) > 0 {
			_ = json.Unmarshal(rawParams, &code.nonSec)
		}
		opened, openErr := tokenAPIOpenSecrets(a, code.id, sealed)
		if openErr != nil {
			rows.Close()
			return openErr
		}
		code.secrets = opened
		codes = append(codes, code)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return internalError(a.logger, "token-api: read bound codes", err)
	}
	rows.Close()

	paramSecrets := make(map[string]bool, len(params))
	for _, p := range params {
		paramSecrets[p.Key] = p.Secret
	}
	for _, code := range codes {
		values := make(map[string]string, len(params))
		for _, p := range params {
			if v, ok := code.secrets[p.Key]; ok && strings.TrimSpace(v) != "" {
				values[p.Key] = v
			} else if v, ok := code.nonSec[p.Key]; ok && strings.TrimSpace(v) != "" {
				values[p.Key] = v
			}
		}
		if _, renderErr := tokenAPIRenderTemplate(params, body, values); renderErr != nil {
			missing := make([]string, 0)
			for _, p := range params {
				if strings.TrimSpace(values[p.Key]) == "" {
					missing = append(missing, p.Key)
				}
			}
			if len(missing) > 0 {
				return apierr.New(http.StatusConflict, apierr.CodeValidation,
					fmt.Sprintf("模板新增或修改了参数（%s），已绑定授权码「%s」需要重新填写参数", strings.Join(missing, ", "), code.name)).
					WithHint("请先解除相关授权码绑定，或用批量应用为它们重新填写参数后再更新模板")
			}
			return apierr.New(http.StatusConflict, apierr.CodeValidation,
				fmt.Sprintf("新模板无法为已绑定授权码「%s」生成有效配置，请检查模板占位符与 JSON", code.name))
		}
		// Rebuild stored values according to the new secret flags; dropped
		// parameters are removed so stale values never linger in responses.
		nextNonSec := map[string]string{}
		nextSecrets := map[string]string{}
		changed := false
		for key, value := range code.nonSec {
			if _, ok := paramSecrets[key]; !ok {
				changed = true
				continue
			}
			if paramSecrets[key] {
				nextSecrets[key] = value
				changed = true
			} else {
				nextNonSec[key] = value
			}
		}
		for key, value := range code.secrets {
			if _, ok := paramSecrets[key]; !ok {
				changed = true
				continue
			}
			if paramSecrets[key] {
				nextSecrets[key] = value
			} else {
				nextNonSec[key] = value
				changed = true
			}
		}
		if !changed {
			continue
		}
		sealed, sealErr := tokenAPISealSecrets(a, code.id, nextSecrets)
		if sealErr != nil {
			return sealErr
		}
		encoded, encodeErr := json.Marshal(nextNonSec)
		if encodeErr != nil {
			return internalError(a.logger, "token-api: encode migrated params", encodeErr)
		}
		if _, execErr := tx.Exec(ctx, `
UPDATE token_api_codes SET params = $2::jsonb, secrets_sealed = $3, updated_at = now()
WHERE id = $1::text::uuid`, code.id, encoded, sealed); execErr != nil {
			return internalError(a.logger, "token-api: migrate bound code params", execErr)
		}
	}
	return nil
}

func filterParamsToDetected(existing []tokenAPIParam, detected []string) []tokenAPIParam {
	set := make(map[string]bool, len(detected))
	for _, key := range detected {
		set[key] = true
	}
	out := make([]tokenAPIParam, 0, len(existing))
	for _, p := range existing {
		if set[p.Key] {
			out = append(out, p)
		}
	}
	return out
}

func (a *api) tokenAPICodeIDsForTemplate(ctx context.Context, templateID string) ([]string, error) {
	rows, err := a.pool.Query(ctx, `
SELECT id::text FROM token_api_codes WHERE template_id = $1::text::uuid ORDER BY created_at ASC`, templateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (a *api) tokenAPIDeleteTemplate(ctx context.Context, in *tokenAPITemplateIDInput) (*tokenAPITemplateDeleteOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadTemplate(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	if row.UsedBy > 0 {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			fmt.Sprintf("模板仍被 %d 个授权码使用，无法删除", row.UsedBy)).
			WithHint("请先在批量应用中改绑其它模板，或解除模板绑定").
			WithAction("先解除相关授权码的模板绑定")
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM token_api_templates WHERE id = $1::text::uuid`, row.ID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
				"模板仍被授权码使用，无法删除").
				WithHint("请先解除相关授权码的模板绑定")
		}
		return nil, internalError(a.logger, "token-api: delete template", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.template.delete", row.ID, map[string]any{"name": row.Name}); err != nil {
		return nil, internalError(a.logger, "token-api: audit template delete", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit template delete", err)
	}
	out := &tokenAPITemplateDeleteOutput{CacheControl: "no-store"}
	out.Body.OK = true
	return out, nil
}

func (a *api) tokenAPIApplyTemplate(ctx context.Context, in *tokenAPITemplateApplyInput) (*tokenAPITemplateApplyOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	template, apiErr := a.tokenAPILoadTemplate(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	items := in.Body.Items
	if len(items) == 0 {
		return nil, tokenAPIValidation("请至少选择一个授权码", "body.items")
	}
	if len(items) > 200 {
		return nil, tokenAPIValidation("一次最多应用 200 个授权码", "body.items")
	}
	seen := make(map[string]bool, len(items))
	for i, item := range items {
		codeID := strings.TrimSpace(item.CodeID)
		if !isUUID(codeID) {
			return nil, tokenAPIValidation("授权码 id 不合法", fmt.Sprintf("body.items[%d].codeId", i))
		}
		if seen[codeID] {
			return nil, tokenAPIValidation("同一授权码重复出现", fmt.Sprintf("body.items[%d].codeId", i))
		}
		seen[codeID] = true
	}

	type prepared struct {
		row       tokenAPICodeRow
		nonSecret map[string]string
		secrets   map[string]string
	}
	paramsByKey := make(map[string]tokenAPIParam, len(template.Params))
	for _, p := range template.Params {
		paramsByKey[p.Key] = p
	}
	preparedItems := make([]prepared, 0, len(items))
	for i, item := range items {
		codeID := strings.TrimSpace(item.CodeID)
		row, loadErr := a.tokenAPILoadCode(ctx, snap, codeID)
		if loadErr != nil {
			if loadErr.Code == apierr.CodeNotFound {
				return nil, tokenAPIValidation("授权码不存在或无权访问", fmt.Sprintf("body.items[%d].codeId", i))
			}
			return nil, loadErr
		}
		if row.AccountID != template.AccountID {
			return nil, tokenAPIValidation("模板与授权码必须属于同一账号", fmt.Sprintf("body.items[%d].codeId", i))
		}
		values := make(map[string]string, len(template.Params))
		unknown := make([]string, 0)
		for key, value := range item.Params {
			if _, ok := paramsByKey[key]; !ok {
				unknown = append(unknown, key)
				continue
			}
			values[key] = strings.TrimSpace(value)
		}
		if len(unknown) > 0 {
			return nil, tokenAPIValidation(
				"提交了模板未声明的参数："+strings.Join(unknown, ", "),
				fmt.Sprintf("body.items[%d].params", i))
		}
		if _, renderErr := tokenAPIRenderTemplate(template.Params, template.Body, values); renderErr != nil {
			return nil, withLocationPrefix(renderErr, fmt.Sprintf("body.items[%d].", i))
		}
		nonSecret, secrets := tokenAPISplitParams(template.Params, values)
		preparedItems = append(preparedItems, prepared{row: row, nonSecret: nonSecret, secrets: secrets})
	}

	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedVersion int
	if err := tx.QueryRow(ctx, `
SELECT version FROM token_api_templates WHERE id = $1::text::uuid FOR SHARE`, template.ID).Scan(&lockedVersion); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, tokenAPINotFound("模板不存在")
		}
		return nil, internalError(a.logger, "token-api: lock template for apply", err)
	}
	if lockedVersion != template.Version {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "模板已被更新，请刷新后重新应用").
			WithHint("重新打开批量应用对话框以获取最新版本")
	}
	appliedAt := time.Now()
	for _, item := range preparedItems {
		sealed, sealErr := tokenAPISealSecrets(a, item.row.ID, item.secrets)
		if sealErr != nil {
			return nil, sealErr
		}
		nonSecretJSON, err := json.Marshal(item.nonSecret)
		if err != nil {
			return nil, internalError(a.logger, "token-api: encode params", err)
		}
		if _, err := tx.Exec(ctx, `
UPDATE token_api_codes
SET template_id = $2::text::uuid, params = $3::jsonb, secrets_sealed = $4,
    applied_at = now(), updated_at = now()
WHERE id = $1::text::uuid`, item.row.ID, template.ID, nonSecretJSON, sealed); err != nil {
			return nil, internalError(a.logger, "token-api: apply template", err)
		}
	}
	codeIDs := make([]string, 0, len(preparedItems))
	for _, item := range preparedItems {
		codeIDs = append(codeIDs, item.row.ID)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.template.apply", template.ID, map[string]any{
		"templateVersion": template.Version,
		"codeIds":         codeIDs,
		"count":           len(preparedItems),
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit template apply", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit template apply", err)
	}

	out := &tokenAPITemplateApplyOutput{CacheControl: "no-store"}
	out.Body.Count = len(preparedItems)
	out.Body.Items = make([]tokenAPICodeDTO, 0, len(preparedItems))
	for _, item := range preparedItems {
		row, loadErr := a.tokenAPILoadCode(ctx, snap, item.row.ID)
		if loadErr != nil {
			return nil, loadErr
		}
		devices, err := a.tokenAPILoadDevices(ctx, row.ID)
		if err != nil {
			return nil, internalError(a.logger, "token-api: load devices", err)
		}
		dto, dtoErr := a.tokenAPICodeDTO(ctx, row, devices)
		if dtoErr != nil {
			return nil, dtoErr
		}
		out.Body.Items = append(out.Body.Items, dto)
		a.tokenAPIHub.broadcastConfig(ctx, a, row.ID)
	}
	_ = appliedAt
	return out, nil
}

func withLocationPrefix(err *apierr.Error, prefix string) *apierr.Error {
	if err == nil || prefix == "" {
		return err
	}
	if err.Technical != nil {
		for i := range err.Technical.Details {
			loc := err.Technical.Details[i].Location
			if !strings.HasPrefix(loc, "body.") {
				err.Technical.Details[i].Location = "body." + prefix + loc
			}
		}
	}
	return err
}

// ---------------------------------------------------------------------------
// code handlers
// ---------------------------------------------------------------------------

func tokenAPIValidateCodeName(raw string) (string, *apierr.Error) {
	name := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return "", tokenAPIValidation("授权码名称须为 1–64 个字符", "body.name")
	}
	return name, nil
}

func tokenAPIValidateMaxDevices(raw int) (int, *apierr.Error) {
	if raw < 1 || raw > tokenAPIMaxDevices {
		return 0, tokenAPIValidation(fmt.Sprintf("设备席位上限须为 1–%d", tokenAPIMaxDevices), "body.maxDevices")
	}
	return raw, nil
}

func (a *api) tokenAPIListCodes(ctx context.Context, in *tokenAPIListInput) (*tokenAPICodesOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	accountID, apiErr := a.tokenAPIListAccountFilter(snap, in.All)
	if apiErr != nil {
		return nil, apiErr
	}
	var rows pgx.Rows
	var err error
	if accountID == "" {
		rows, err = a.pool.Query(ctx, `SELECT `+tokenAPICodeColumns+`
`+tokenAPICodeFrom+`
WHERE c.kind = 'guest'
ORDER BY c.created_at DESC, c.id DESC`)
	} else {
		rows, err = a.pool.Query(ctx, `SELECT `+tokenAPICodeColumns+`
`+tokenAPICodeFrom+`
WHERE c.kind = 'guest' AND c.account_id = $1::text::uuid
ORDER BY c.created_at DESC, c.id DESC`, accountID)
	}
	if err != nil {
		return nil, internalError(a.logger, "token-api: list codes", err)
	}
	defer rows.Close()
	items := make([]tokenAPICodeDTO, 0)
	for rows.Next() {
		row, scanErr := tokenAPIScanCode(rows, false)
		if scanErr != nil {
			return nil, internalError(a.logger, "token-api: scan code", scanErr)
		}
		dto, dtoErr := a.tokenAPICodeDTO(ctx, row, nil)
		if dtoErr != nil {
			return nil, dtoErr
		}
		items = append(items, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "token-api: iterate codes", rowsErr)
	}
	out := &tokenAPICodesOutput{CacheControl: "no-store"}
	out.Body.Items = items
	return out, nil
}

func (a *api) tokenAPICreateCode(ctx context.Context, in *tokenAPICodeCreateInput) (*tokenAPICodeCreateOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	name, apiErr := tokenAPIValidateCodeName(in.Body.Name)
	if apiErr != nil {
		return nil, apiErr
	}
	maxDevices := in.Body.MaxDevices
	if maxDevices == 0 {
		maxDevices = tokenAPIDefaultMaxDevices
	}
	maxDevices, apiErr = tokenAPIValidateMaxDevices(maxDevices)
	if apiErr != nil {
		return nil, apiErr
	}
	plaintext, err := tokenAPIGenerateCode()
	if err != nil {
		return nil, internalError(a.logger, "token-api: generate code", err)
	}
	id, err := tokenAPINewUUID()
	if err != nil {
		return nil, internalError(a.logger, "token-api: uuid", err)
	}
	sealed, apiErr := tokenAPISealString(a, tokenAPICodeAADPrefix+id, plaintext)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var createdAt, updatedAt time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO token_api_codes (id, account_id, name, code_hash, code_sealed, max_devices)
VALUES ($1::text::uuid, $2::text::uuid, $3, $4, $5, $6)
RETURNING created_at, updated_at`,
		id, snap.AccountID, name, tokenAPICodeHash(plaintext), sealed, maxDevices).Scan(&createdAt, &updatedAt); err != nil {
		return nil, internalError(a.logger, "token-api: insert code", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.code.create", id, map[string]any{
		"name": name, "maxDevices": maxDevices,
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit code create", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit code create", err)
	}
	row := tokenAPICodeRow{
		ID: id, AccountID: snap.AccountID, Kind: "guest", Name: name, CodeSealed: sealed,
		Status: "active", MaxDevices: maxDevices, Params: map[string]string{},
		CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
	dto, dtoErr := a.tokenAPICodeDTO(ctx, row, []tokenAPIDeviceDTO{})
	if dtoErr != nil {
		return nil, dtoErr
	}
	out := &tokenAPICodeCreateOutput{CacheControl: "no-store"}
	out.Body.Code = dto
	out.Body.Plaintext = plaintext
	return out, nil
}

func (a *api) tokenAPIGetCode(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadGuestCode(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	devices, err := a.tokenAPILoadDevices(ctx, row.ID)
	if err != nil {
		return nil, internalError(a.logger, "token-api: load devices", err)
	}
	dto, apiErr := a.tokenAPICodeDTO(ctx, row, devices)
	if apiErr != nil {
		return nil, apiErr
	}
	out := &tokenAPICodeOutput{CacheControl: "no-store"}
	out.Body.Code = dto
	return out, nil
}

func (a *api) tokenAPIUpdateCode(ctx context.Context, in *tokenAPICodeUpdateInput) (*tokenAPICodeOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadGuestCode(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	name := row.Name
	if in.Body.Name != nil {
		name, apiErr = tokenAPIValidateCodeName(*in.Body.Name)
		if apiErr != nil {
			return nil, apiErr
		}
	}
	maxDevices := row.MaxDevices
	if in.Body.MaxDevices != nil {
		maxDevices, apiErr = tokenAPIValidateMaxDevices(*in.Body.MaxDevices)
		if apiErr != nil {
			return nil, apiErr
		}
		if maxDevices < row.DeviceCount {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
				fmt.Sprintf("已绑定 %d 台设备，席位上限不能低于 %d", row.DeviceCount, row.DeviceCount)).
				WithHint("请先解绑多余设备再降低上限")
		}
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.QueryRow(ctx, `
SELECT max_devices FROM token_api_codes WHERE id = $1::text::uuid FOR UPDATE`, row.ID).Scan(new(int)); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, tokenAPINotFound("授权码不存在")
		}
		return nil, internalError(a.logger, "token-api: lock code for update", err)
	}
	var boundDevices int
	if err := tx.QueryRow(ctx, `
SELECT count(*) FROM token_api_devices WHERE code_id = $1::text::uuid`, row.ID).Scan(&boundDevices); err != nil {
		return nil, internalError(a.logger, "token-api: count devices for update", err)
	}
	if in.Body.MaxDevices != nil && maxDevices < boundDevices {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			fmt.Sprintf("已绑定 %d 台设备，席位上限不能低于 %d", boundDevices, boundDevices)).
			WithHint("请先解绑多余设备再降低上限")
	}
	if _, err := tx.Exec(ctx, `
UPDATE token_api_codes SET name = $2, max_devices = $3, updated_at = now()
WHERE id = $1::text::uuid`, row.ID, name, maxDevices); err != nil {
		return nil, internalError(a.logger, "token-api: update code", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.code.update", row.ID, map[string]any{
		"name": name, "maxDevices": maxDevices,
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit code update", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit code update", err)
	}
	row, apiErr = a.tokenAPILoadCode(ctx, snap, row.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	a.tokenAPIHub.broadcastSeats(ctx, a, row.ID, nil)
	devices, err := a.tokenAPILoadDevices(ctx, row.ID)
	if err != nil {
		return nil, internalError(a.logger, "token-api: load devices", err)
	}
	dto, apiErr := a.tokenAPICodeDTO(ctx, row, devices)
	if apiErr != nil {
		return nil, apiErr
	}
	out := &tokenAPICodeOutput{CacheControl: "no-store"}
	out.Body.Code = dto
	return out, nil
}

func (a *api) tokenAPISetCodeStatus(ctx context.Context, snap session.Snapshot, id, status string) (*tokenAPICodeOutput, error) {
	row, apiErr := a.tokenAPILoadGuestCode(ctx, snap, id)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if status == "revoked" {
		if _, err := tx.Exec(ctx, `
UPDATE token_api_codes SET status = 'revoked', revoked_at = now(), updated_at = now()
WHERE id = $1::text::uuid`, row.ID); err != nil {
			return nil, internalError(a.logger, "token-api: revoke code", err)
		}
		if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.code.revoke", row.ID, map[string]any{"name": row.Name}); err != nil {
			return nil, internalError(a.logger, "token-api: audit code revoke", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `
UPDATE token_api_codes SET status = 'active', revoked_at = NULL, updated_at = now()
WHERE id = $1::text::uuid`, row.ID); err != nil {
			return nil, internalError(a.logger, "token-api: restore code", err)
		}
		if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.code.restore", row.ID, map[string]any{"name": row.Name}); err != nil {
			return nil, internalError(a.logger, "token-api: audit code restore", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit code status", err)
	}
	if status == "revoked" {
		a.tokenAPIHub.closeCode(row.ID, "revoked")
	}
	row, apiErr = a.tokenAPILoadCode(ctx, snap, row.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	devices, err := a.tokenAPILoadDevices(ctx, row.ID)
	if err != nil {
		return nil, internalError(a.logger, "token-api: load devices", err)
	}
	dto, apiErr := a.tokenAPICodeDTO(ctx, row, devices)
	if apiErr != nil {
		return nil, apiErr
	}
	out := &tokenAPICodeOutput{CacheControl: "no-store"}
	out.Body.Code = dto
	return out, nil
}

func (a *api) tokenAPIRevokeCode(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	return a.tokenAPISetCodeStatus(ctx, snap, in.ID, "revoked")
}

func (a *api) tokenAPIRestoreCode(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	return a.tokenAPISetCodeStatus(ctx, snap, in.ID, "active")
}

func (a *api) tokenAPIRevealCode(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeRevealOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeReveal)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadCode(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	if row.Kind == "member" {
		return nil, tokenAPIValidation("成员账号没有授权码明文", "path.id")
	}
	plain, apiErr := tokenAPIOpenString(a, tokenAPICodeAADPrefix+row.ID, row.CodeSealed)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.code.reveal", row.ID, map[string]any{"name": row.Name}); err != nil {
		return nil, internalError(a.logger, "token-api: audit code reveal", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit code reveal", err)
	}
	out := &tokenAPICodeRevealOutput{CacheControl: "no-store"}
	out.Body.Plaintext = plain
	return out, nil
}

func (a *api) tokenAPIDeleteCode(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeDeleteOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadGuestCode(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM token_api_codes WHERE id = $1::text::uuid`, row.ID); err != nil {
		return nil, internalError(a.logger, "token-api: delete code", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.code.delete", row.ID, map[string]any{"name": row.Name}); err != nil {
		return nil, internalError(a.logger, "token-api: audit code delete", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit code delete", err)
	}
	a.tokenAPIHub.closeCode(row.ID, "revoked")
	out := &tokenAPICodeDeleteOutput{CacheControl: "no-store"}
	out.Body.OK = true
	return out, nil
}

func (a *api) tokenAPIDetachTemplate(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadGuestCode(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
UPDATE token_api_codes
SET template_id = NULL, params = '{}'::jsonb, secrets_sealed = NULL,
    applied_at = NULL, updated_at = now()
WHERE id = $1::text::uuid`, row.ID); err != nil {
		return nil, internalError(a.logger, "token-api: detach template", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.code.detach_template", row.ID, map[string]any{"name": row.Name}); err != nil {
		return nil, internalError(a.logger, "token-api: audit detach template", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit detach template", err)
	}
	a.tokenAPIHub.broadcastConfig(ctx, a, row.ID)
	row, apiErr = a.tokenAPILoadCode(ctx, snap, row.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	devices, err := a.tokenAPILoadDevices(ctx, row.ID)
	if err != nil {
		return nil, internalError(a.logger, "token-api: load devices", err)
	}
	dto, apiErr := a.tokenAPICodeDTO(ctx, row, devices)
	if apiErr != nil {
		return nil, apiErr
	}
	out := &tokenAPICodeOutput{CacheControl: "no-store"}
	out.Body.Code = dto
	return out, nil
}

func (a *api) tokenAPIUnbindDevice(ctx context.Context, in *tokenAPIDeviceIDInput) (*tokenAPIDeviceDeleteOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadGuestCode(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID := strings.TrimSpace(in.DeviceID)
	if !tokenAPIDeviceIDPattern.MatchString(deviceID) {
		return nil, tokenAPIValidation("设备 id 不合法", "path.deviceId")
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
DELETE FROM token_api_devices WHERE code_id = $1::text::uuid AND device_id = $2::text`, row.ID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "token-api: unbind device", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, tokenAPINotFound("设备不存在")
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.device.unbind", row.ID, map[string]any{
		"name": row.Name, "deviceId": deviceID,
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit unbind", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit unbind", err)
	}
	a.tokenAPIHub.closeDevice(row.ID, deviceID, "unbound")
	a.tokenAPIHub.broadcastSeats(ctx, a, row.ID, nil)
	out := &tokenAPIDeviceDeleteOutput{CacheControl: "no-store"}
	out.Body.OK = true
	return out, nil
}

// Keep the generic helpers referenced: they are used by the WebSocket slice
// and tests in this package.
var _ = pgtype.Text{}
