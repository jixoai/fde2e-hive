// Dive remote config sync slice (change dive-remote-config).
//
// Hive is the control plane for FDE2E Dive devices:
//   - profiles: account-shared or device-private model/provider configurations;
//   - devices: per-account device bindings with online presence (last_seen);
//   - sync: long-poll snapshot with revision + active profile (plaintext keys).
//
// Security: every query is scoped to the session account; device-private
// profiles are visible only to their device. Machine credentials (account
// PATs) are additionally device-bound: every device-scoped request must send
// the device's own secret in X-Dive-Device-Secret and the server compares
// sha256(secret) against dive_devices.secret_hash in constant time (mismatch
// is a uniform 404 so device existence never leaks). Provider API keys are
// sealed at rest (AES-256-GCM, AAD bound to the profile id) and masked in
// non-device responses and in write-only save responses. No config or secret
// is ever written to audit/logs.
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("dive", registerDive) }

const (
	diveScopeRead  = "dive:read"
	diveScopeWrite = "dive:write"

	diveOnlineWindow = 60 * time.Second
	diveMaxWait      = 25
	diveMaxConfigLen = 64 * 1024

	diveSecretMask       = "••••••••"
	diveSecretMaskPrefix = "•"
)

var (
	diveDeviceIDPattern   = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)
	diveVendorPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	diveSecretHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
	diveProfileAADPfx     = "dive-profile/"
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type diveProfileConfig map[string]any

type diveProfileDTO struct {
	ID          string            `json:"id" doc:"配置档 id"`
	Name        string            `json:"name" doc:"配置档名称"`
	Description string            `json:"description" doc:"描述"`
	Scope       string            `json:"scope" enum:"shared,device" doc:"shared＝账号共享；device＝设备私有副本"`
	DeviceID    *string           `json:"deviceId" doc:"device 档绑定的设备 id（shared 档为 null）"`
	Version     int               `json:"version" doc:"版本号（每次更新 +1）"`
	Config      diveProfileConfig `json:"config" doc:"模型与服务配置；api_keys 在非设备响应中为掩码"`
	CreatedAt   time.Time         `json:"createdAt" doc:"创建时间"`
	UpdatedAt   time.Time         `json:"updatedAt" doc:"更新时间"`
}

type diveDeviceDTO struct {
	DeviceID        string     `json:"deviceId" doc:"设备稳定 id"`
	Name            string     `json:"name" doc:"设备名称"`
	Platform        string     `json:"platform" doc:"平台（macOS/Windows/Linux）"`
	AppVersion      string     `json:"appVersion" doc:"Dive 版本"`
	Online          bool       `json:"online" doc:"是否在线（last_seen 在 60s 内）"`
	ActiveProfileID *string    `json:"activeProfileId" doc:"当前选中的配置档 id（未选为 null）"`
	LastSeenAt      *time.Time `json:"lastSeenAt" doc:"最近一次长轮询/心跳时间"`
	CreatedAt       time.Time  `json:"createdAt" doc:"绑定时间"`
	UpdatedAt       time.Time  `json:"updatedAt" doc:"更新时间"`
}

type diveAccountDTO struct {
	ID          string `json:"id" doc:"账号 id（Hive sub）"`
	Username    string `json:"username" doc:"用户名"`
	DisplayName string `json:"displayName" doc:"展示名"`
}

type diveSnapshotDTO struct {
	Account       diveAccountDTO   `json:"account" doc:"当前账号"`
	Revision      int64            `json:"revision" doc:"账号配置 revision（变更时递增）"`
	Changed       bool             `json:"changed" doc:"本次长轮询期间是否有变更"`
	Device        diveDeviceDTO    `json:"device" doc:"当前设备状态"`
	Profiles      []diveProfileDTO `json:"profiles" doc:"设备可见配置档（api_keys 掩码）"`
	ActiveProfile *diveProfileDTO  `json:"activeProfile" doc:"当前档（明文配置，供设备物化）；未选为 null"`
}

type diveProfilesResponse struct {
	Items []diveProfileDTO `json:"items" doc:"配置档列表"`
}

type diveDevicesResponse struct {
	Items []diveDeviceDTO `json:"items" doc:"设备列表"`
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type diveProfilesListInput struct {
	DeviceID     string `query:"deviceId" doc:"设备 id；给定后只返回该设备可见的配置档（shared + 该设备私有）"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌带 deviceId 时必填）"`
}

type diveProfilesListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         diveProfilesResponse
}

type diveCreateProfileInput struct {
	Body struct {
		Name        string            `json:"name" doc:"配置档名称（1–64）"`
		Description string            `json:"description,omitempty" doc:"描述（≤500）"`
		Config      diveProfileConfig `json:"config" doc:"模型/服务配置（含 base_urls、api_keys 等；api_keys 省略/空对象＝无密钥；null 或空串值＝删除；以 • 开头的掩码值＝保持）"`
	}
}

type diveProfileOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Profile diveProfileDTO `json:"profile" doc:"配置档"`
	}
}

type diveDeleteProfileOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否已删除"`
	}
}

type diveProfileIDInput struct {
	ID           string `path:"id" doc:"配置档 id"`
	DeviceID     string `query:"deviceId,omitempty" doc:"设备 id（机器凭据访问 device 档时必填，且须带设备 secret）"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌携带 deviceId 时必填）"`
}

type diveUpdateProfileInput struct {
	ID           string `path:"id" doc:"配置档 id"`
	DeviceID     string `query:"deviceId,omitempty" doc:"设备 id（机器凭据访问 device 档时必填，且须带设备 secret）"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌携带 deviceId 时必填）"`
	Body         struct {
		Name        *string            `json:"name,omitempty" doc:"新名称"`
		Description *string            `json:"description,omitempty" doc:"新描述"`
		Config      *diveProfileConfig `json:"config,omitempty" doc:"新配置（api_keys 省略＝保持；api_keys:null＝清空全部；对象内 vendor 为 null/空串＝删除该 vendor；以 • 开头的掩码值＝保持；新值＝覆盖）"`
	}
}

type diveCopyProfileInput struct {
	ID           string `path:"id" doc:"源配置档 id"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌访问时必填）"`
	Body         struct {
		DeviceID string `json:"deviceId" doc:"目标设备 id"`
		Name     string `json:"name,omitempty" doc:"副本名称（默认“<原名> 副本”）"`
	}
}

type diveRegisterDeviceInput struct {
	Body struct {
		DeviceID   string `json:"deviceId" doc:"设备稳定 id（8–128）"`
		Name       string `json:"name" doc:"设备名称"`
		Platform   string `json:"platform" doc:"平台"`
		AppVersion string `json:"appVersion,omitempty" doc:"Dive 版本"`
		SecretHash string `json:"secretHash" doc:"设备凭据的 sha256 hex（客户端计算 sha256(deviceSecret)，64 位小写十六进制）；同 deviceId 再次注册须匹配，否则 404"`
	}
}

type diveDeviceOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Device diveDeviceDTO `json:"device" doc:"设备"`
	}
}

type diveDevicesListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         diveDevicesResponse
}

type diveDeviceIDInput struct {
	DeviceID     string `path:"deviceId" doc:"设备 id"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌必填）"`
}

type diveSelectProfileInput struct {
	DeviceID     string `path:"deviceId" doc:"设备 id"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌必填）"`
	Body         struct {
		ProfileID string `json:"profileId" doc:"要选用的配置档 id"`
	}
}

type diveHeartbeatOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Online     bool      `json:"online" doc:"在线"`
		Revision   int64     `json:"revision" doc:"当前账号 revision"`
		ServerTime time.Time `json:"serverTime" doc:"服务端时间"`
	}
}

type diveSyncInput struct {
	DeviceID     string `path:"deviceId" doc:"设备 id"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌必填）"`
	Revision     int64  `query:"revision" default:"-1" doc:"客户端上次拿到的 revision（省略/负数＝强制返回快照）；相等时服务端可长轮询等待"`
	Wait         int    `query:"wait" default:"0" doc:"长轮询等待秒数（0–25）"`
}

type diveSyncOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         diveSnapshotDTO
}

type diveSaveProfileInput struct {
	DeviceID     string `path:"deviceId" doc:"设备 id"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌必填）"`
	Body         struct {
		Mode      string            `json:"mode" enum:"shared,copy" doc:"shared＝保存回原档（多设备同步）；copy＝另存副本（仅当前设备）"`
		ProfileID string            `json:"profileId" doc:"源配置档 id"`
		Name      string            `json:"name,omitempty" doc:"另存副本时的名称"`
		Config    diveProfileConfig `json:"config" doc:"修改后的配置（api_keys 省略＝保持；api_keys:null＝清空全部；对象内 vendor 为 null/空串＝删除该 vendor；以 • 开头的掩码值＝保持；新值＝覆盖）"`
	}
}

type diveSaveProfileOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Profile  diveProfileDTO  `json:"profile" doc:"保存后的配置档（掩码）"`
		Snapshot diveSnapshotDTO `json:"snapshot" doc:"最新设备快照（仅浏览器会话或具备 dive:read 的令牌含明文 activeProfile.api_keys；仅 dive:write 时为掩码）"`
	}
}

type diveOfflineInput struct {
	DeviceID     string `path:"deviceId" doc:"设备 id"`
	DeviceSecret string `header:"X-Dive-Device-Secret" doc:"设备凭据明文 secret（机器令牌必填）"`
}

type diveOfflineOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否标记离线"`
	}
}

// ---------------------------------------------------------------------------
// in-process change notification (long-poll wakeups)
// ---------------------------------------------------------------------------

type diveNotifier struct {
	mu      sync.Mutex
	waiters map[string]map[chan struct{}]struct{}
}

var diveHub = &diveNotifier{waiters: map[string]map[chan struct{}]struct{}{}}

func (n *diveNotifier) subscribe(accountID string) chan struct{} {
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	defer n.mu.Unlock()
	set := n.waiters[accountID]
	if set == nil {
		set = map[chan struct{}]struct{}{}
		n.waiters[accountID] = set
	}
	set[ch] = struct{}{}
	return ch
}

func (n *diveNotifier) unsubscribe(accountID string, ch chan struct{}) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if set := n.waiters[accountID]; set != nil {
		delete(set, ch)
		if len(set) == 0 {
			delete(n.waiters, accountID)
		}
	}
}

func (n *diveNotifier) notify(accountID string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.waiters[accountID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerDive(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-profiles-list", Method: http.MethodGet, Path: "/api/dive/profiles",
		Summary:     "列出 Dive 配置档",
		Description: "返回当前账号的配置档；带 deviceId 时仅返回该设备可见（shared + 该设备私有），api_keys 掩码。机器令牌不带 deviceId 时只返回 shared；带 deviceId 必须同时提交 X-Dive-Device-Secret（不匹配 404）。",
		Tags:        []string{"dive", "profiles"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveProfilesListInput) (*diveProfilesListOutput, error) {
		return a.diveListProfiles(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-profiles-create", Method: http.MethodPost, Path: "/api/dive/profiles",
		Summary:       "创建 Dive 配置档",
		Description:   "创建账号级 shared 配置档，api_keys 加密存储（AES-256-GCM）。",
		Tags:          []string{"dive", "profiles"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, func(ctx context.Context, in *diveCreateProfileInput) (*diveProfileOutput, error) {
		return a.diveCreateProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-profiles-get", Method: http.MethodGet, Path: "/api/dive/profiles/{id}",
		Summary:     "Dive 配置档详情",
		Description: "属主可见；device 档对机器凭据需要匹配的 deviceId，且携带 deviceId 的机器请求须提交 X-Dive-Device-Secret。api_keys 掩码。",
		Tags:        []string{"dive", "profiles"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveProfileIDInput) (*diveProfileOutput, error) {
		return a.diveGetProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-profiles-update", Method: http.MethodPut, Path: "/api/dive/profiles/{id}",
		Summary:     "更新 Dive 配置档",
		Description: "更新配置档并递增 version；所有使用该档的设备在下次同步拿到新配置。api_keys 省略＝保持；null＝清空全部；对象内 vendor 为 null/空串＝删除；以 • 开头的掩码值＝保持。机器令牌携带 deviceId 时须提交 X-Dive-Device-Secret。",
		Tags:        []string{"dive", "profiles"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, func(ctx context.Context, in *diveUpdateProfileInput) (*diveProfileOutput, error) {
		return a.diveUpdateProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-profiles-delete", Method: http.MethodDelete, Path: "/api/dive/profiles/{id}",
		Summary:     "删除 Dive 配置档",
		Description: "属主删除配置档；使用该档的设备 activeProfileId 置空。机器令牌携带 deviceId 时须提交 X-Dive-Device-Secret。",
		Tags:        []string{"dive", "profiles"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveProfileIDInput) (*diveDeleteProfileOutput, error) {
		return a.diveDeleteProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-profiles-copy", Method: http.MethodPost, Path: "/api/dive/profiles/{id}/copy",
		Summary:       "另存配置档副本（仅指定设备）",
		Description:   "复制源配置档为绑定 deviceId 的 device 私有档，并设为该设备当前档；其他设备不受影响。机器令牌须提交目标设备的 X-Dive-Device-Secret。",
		Tags:          []string{"dive", "profiles"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveCopyProfileInput) (*diveProfileOutput, error) {
		return a.diveCopyProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-devices-register", Method: http.MethodPost, Path: "/api/dive/devices/register",
		Summary:     "注册/更新 Dive 设备",
		Description: "按当前账号绑定设备并刷新 last_seen；首次注册保存 secretHash（客户端 sha256(deviceSecret)）。同 deviceId 已存在时 secretHash 必须匹配（不匹配/旧设备无 secret 返回 404），匹配则幂等更新 name/platform/appVersion。",
		Tags:        []string{"dive", "devices"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveRegisterDeviceInput) (*diveDeviceOutput, error) {
		return a.diveRegisterDevice(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-devices-list", Method: http.MethodGet, Path: "/api/dive/devices",
		Summary:     "列出 Dive 设备",
		Description: "返回当前账号绑定的设备、在线状态与当前配置档。",
		Tags:        []string{"dive", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, func(ctx context.Context, in *struct{}) (*diveDevicesListOutput, error) {
		return a.diveListDevices(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-devices-select-profile", Method: http.MethodPost, Path: "/api/dive/devices/{deviceId}/active-profile",
		Summary:     "设备选择配置档",
		Description: "校验配置档对该设备可见后切换当前档并广播变更。机器令牌须提交 X-Dive-Device-Secret。",
		Tags:        []string{"dive", "devices"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveSelectProfileInput) (*diveDeviceOutput, error) {
		return a.diveSelectProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-devices-heartbeat", Method: http.MethodPost, Path: "/api/dive/devices/{deviceId}/heartbeat",
		Summary:     "Dive 设备心跳",
		Description: "刷新设备 last_seen，返回当前 revision 与服务端时间。机器令牌须提交 X-Dive-Device-Secret。",
		Tags:        []string{"dive", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveDeviceIDInput) (*diveHeartbeatOutput, error) {
		return a.diveHeartbeat(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-devices-sync", Method: http.MethodGet, Path: "/api/dive/devices/{deviceId}/sync",
		Summary:     "Dive 设备同步（长轮询）",
		Description: "返回账号/设备/配置档快照；revision 未变且 wait>0 时最多挂起 wait 秒等待变更。activeProfile 含明文密钥。机器令牌须提交 X-Dive-Device-Secret。",
		Tags:        []string{"dive", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveSyncInput) (*diveSyncOutput, error) { return a.diveSync(ctx, in) })

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-devices-save-profile", Method: http.MethodPost, Path: "/api/dive/devices/{deviceId}/save-profile",
		Summary:     "设备保存配置（shared 或 copy）",
		Description: "mode=shared 更新原配置档（多设备同步）；mode=copy 新建仅当前设备的副本并切换。机器令牌须提交 X-Dive-Device-Secret；响应内嵌 snapshot.activeProfile 仅浏览器会话或带 dive:read 的令牌含明文密钥，仅 dive:write 时为掩码。",
		Tags:        []string{"dive", "devices"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveSaveProfileInput) (*diveSaveProfileOutput, error) {
		return a.diveSaveProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "dive-devices-offline", Method: http.MethodPost, Path: "/api/dive/devices/{deviceId}/offline",
		Summary:     "Dive 设备离线",
		Description: "可选：设备退出同步时主动标记离线（last_seen 归零）。机器令牌须提交 X-Dive-Device-Secret。",
		Tags:        []string{"dive", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *diveOfflineInput) (*diveOfflineOutput, error) {
		return a.diveOffline(ctx, in)
	})
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func (a *api) diveRequireScope(ctx context.Context, scope string) (session.Snapshot, *apierr.Error) {
	s, e := requireSession(ctx)
	if e != nil {
		return session.Snapshot{}, e
	}
	if e := requireScope(ctx, scope); e != nil {
		return session.Snapshot{}, e
	}
	if e := a.requireModuleCapability(ctx, s, diveCapabilityForScope(scope)); e != nil {
		return session.Snapshot{}, e
	}
	if e := a.enforceAppGate(ctx, s, "dive"); e != nil {
		return session.Snapshot{}, e
	}
	return s, nil
}

func diveValidateDeviceID(raw string) (string, *apierr.Error) {
	id := strings.TrimSpace(raw)
	if !diveDeviceIDPattern.MatchString(id) {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：deviceId 须为 8–128 位字母数字或 . _ : -").
			WithDetails(apierr.Detail{Message: "deviceId 长度 8–128，字符集 A-Za-z0-9._:-", Location: "body.deviceId"})
	}
	return id, nil
}

// diveDeviceAccessDenied is the single response for every failed device
// binding check (unknown device, legacy device without secret, missing or
// mismatched secret). A uniform 404 keeps device existence private.
func diveDeviceAccessDenied() *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备不存在或凭据不匹配")
}

// diveCheckDeviceSecret enforces per-device credential isolation for machine
// requests. Browser sessions are the account owner and skip the check (their
// authority is capability-gated); machine tokens must prove possession of the
// device secret whose sha256 is stored on dive_devices.secret_hash.
func (a *api) diveCheckDeviceSecret(ctx context.Context, snap session.Snapshot, deviceID, rawSecret string) *apierr.Error {
	if !snap.Scoped() {
		return nil
	}
	// Hash before touching the database so missing/unknown/mismatch paths
	// perform the same work up to the constant-time compare.
	digest := hashSecret(rawSecret)
	if rawSecret == "" {
		return diveDeviceAccessDenied()
	}
	var stored pgtype.Text
	err := a.pool.QueryRow(ctx, `
SELECT secret_hash FROM dive_devices
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return diveDeviceAccessDenied()
	}
	if err != nil {
		return internalError(a.logger, "load dive device secret", err)
	}
	if !stored.Valid || !constantTimeEqual(stored.String, digest) {
		return diveDeviceAccessDenied()
	}
	return nil
}

// diveValidateSecretHash normalizes and validates the client-computed
// sha256(deviceSecret) sent on device registration.
func diveValidateSecretHash(raw string) (string, *apierr.Error) {
	hash := strings.ToLower(strings.TrimSpace(raw))
	if !diveSecretHashPattern.MatchString(hash) {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：secretHash 须为 64 位十六进制字符串").
			WithDetails(apierr.Detail{Message: "sha256(deviceSecret) 的 64 位小写 hex", Location: "body.secretHash"})
	}
	return hash, nil
}

// diveScopeDeviceID resolves the optional deviceId carried by profile
// list/get/update/delete requests. For machine credentials a non-empty
// deviceId is validated and requires the matching X-Dive-Device-Secret.
func (a *api) diveScopeDeviceID(ctx context.Context, snap session.Snapshot, rawDeviceID, rawSecret string) (string, *apierr.Error) {
	deviceID := strings.TrimSpace(rawDeviceID)
	if deviceID == "" {
		return "", nil
	}
	validated, apiErr := diveValidateDeviceID(deviceID)
	if apiErr != nil {
		return "", apiErr
	}
	if apiErr := a.diveCheckDeviceSecret(ctx, snap, validated, rawSecret); apiErr != nil {
		return "", apiErr
	}
	return validated, nil
}

func diveValidateName(raw string, fallback string) (string, *apierr.Error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		name = fallback
	}
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 64 {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：配置档名称须为 1–64 个字符").
			WithDetails(apierr.Detail{Message: "名称长度 1–64", Location: "body.name"})
	}
	return name, nil
}

// diveTruncateRunes truncates s to at most maxRunes Unicode code points
// without splitting a multibyte sequence (never produces invalid UTF-8).
func diveTruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

func diveNewUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32], nil
}

// splitProfileConfig validates the incoming config and splits non-secret
// settings from api_keys. api_keys may contain string values, null (delete),
// or a masked value (any rune string starting with "•", keep existing).
// existingSecrets are the current plaintext keys.
func splitProfileConfig(raw diveProfileConfig, existingSecrets map[string]string) (json.RawMessage, map[string]string, *apierr.Error) {
	if raw == nil {
		return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：缺少 config").
			WithDetails(apierr.Detail{Message: "config 必须是对象", Location: "body.config"})
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：config 无法序列化")
	}
	if len(encoded) > diveMaxConfigLen {
		return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			fmt.Sprintf("配置过大（上限 %d 字节）", diveMaxConfigLen)).
			WithDetails(apierr.Detail{Message: "请精简配置内容", Location: "body.config"})
	}

	nonSecret := make(map[string]any, len(raw))
	for k, v := range raw {
		nonSecret[k] = v
	}
	secrets := make(map[string]string, len(existingSecrets))
	for k, v := range existingSecrets {
		secrets[k] = v
	}
	rawKeys, hasKeys := raw["api_keys"]
	delete(nonSecret, "api_keys")
	if hasKeys {
		if rawKeys == nil {
			// Explicit null clears every stored secret.
			secrets = map[string]string{}
		} else {
			obj, ok := rawKeys.(map[string]any)
			if !ok {
				return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
					"参数校验失败：config.api_keys 必须是对象").
					WithDetails(apierr.Detail{Message: "api_keys 形状 { vendor: key } 或 null", Location: "body.config.api_keys"})
			}
			for rawVendor, rawValue := range obj {
				vendor := strings.ToLower(strings.TrimSpace(rawVendor))
				if !diveVendorPattern.MatchString(vendor) {
					return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
						"参数校验失败：api_keys 的供应商标识非法").
						WithDetails(apierr.Detail{Message: "vendor 仅允许小写字母数字 . _ -", Location: "body.config.api_keys"})
				}
				if rawValue == nil {
					delete(secrets, vendor)
					continue
				}
				value, ok := rawValue.(string)
				if !ok {
					return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
						"参数校验失败：api_keys 的值必须是字符串或 null").
						WithDetails(apierr.Detail{Message: "value 类型错误", Location: "body.config.api_keys." + vendor})
				}
				if strings.HasPrefix(value, diveSecretMaskPrefix) {
					// Any leading mask rune (same rule as Dive materialize's
					// startswith("•")): keep the stored key untouched.
					continue
				}
				if value == "" {
					delete(secrets, vendor)
					continue
				}
				if len(value) > 4096 {
					return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
						"参数校验失败：单个 API key 过长").
						WithDetails(apierr.Detail{Message: "key 上限 4096 字节", Location: "body.config.api_keys." + vendor})
				}
				secrets[vendor] = value
			}
		}
	}
	// base_urls must be a string map when present.
	if baseURLs, ok := nonSecret["base_urls"]; ok && baseURLs != nil {
		obj, ok := baseURLs.(map[string]any)
		if !ok {
			return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：base_urls 必须是对象").
				WithDetails(apierr.Detail{Message: "base_urls 形状 { vendor: url }", Location: "body.config.base_urls"})
		}
		for vendor, value := range obj {
			if _, ok := value.(string); !ok {
				return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
					"参数校验失败：base_urls 的值必须是字符串").
					WithDetails(apierr.Detail{Message: "value 类型错误", Location: "body.config.base_urls." + vendor})
			}
		}
	}
	out, err := json.Marshal(nonSecret)
	if err != nil {
		return nil, nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "配置处理失败")
	}
	return out, secrets, nil
}

func diveSealSecrets(a *api, profileID string, secrets map[string]string) ([]byte, *apierr.Error) {
	if len(secrets) == 0 {
		return nil, nil
	}
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		a.logger.Error("dive: derive secrets key failed", "error", err)
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"服务端未配置凭据加密密钥，无法保存 API key").WithAction("请联系管理员配置 AUTH_SECRET")
	}
	plain, err := json.Marshal(secrets)
	if err != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据处理失败")
	}
	sealed, err := endpointcrypto.Encrypt(key, plain, []byte(diveProfileAADPfx+profileID))
	if err != nil {
		a.logger.Error("dive: encrypt secrets failed", "error", err)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据加密失败")
	}
	return sealed, nil
}

func diveOpenSecrets(a *api, profileID string, sealed []byte) (map[string]string, *apierr.Error) {
	if len(sealed) == 0 {
		return map[string]string{}, nil
	}
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		a.logger.Error("dive: derive secrets key failed", "error", err)
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "服务端凭据密钥不可用")
	}
	plain, err := endpointcrypto.Decrypt(key, sealed, []byte(diveProfileAADPfx+profileID))
	if err != nil {
		a.logger.Error("dive: decrypt secrets failed", "profile_id", profileID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据解密失败")
	}
	out := map[string]string{}
	if err := json.Unmarshal(plain, &out); err != nil {
		a.logger.Error("dive: decode secrets failed", "profile_id", profileID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据数据损坏")
	}
	return out, nil
}

func diveConfigMap(raw []byte) map[string]any {
	out := map[string]any{}
	if len(raw) == 0 {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func diveProfileConfigForResponse(raw []byte, secrets map[string]string, reveal bool) diveProfileConfig {
	cfg := diveConfigMap(raw)
	if reveal {
		if len(secrets) > 0 {
			keys := make(map[string]any, len(secrets))
			for k, v := range secrets {
				keys[k] = v
			}
			cfg["api_keys"] = keys
		}
		return diveProfileConfig(cfg)
	}
	if len(secrets) > 0 {
		keys := make(map[string]any, len(secrets))
		for k := range secrets {
			keys[k] = diveSecretMask
		}
		cfg["api_keys"] = keys
	}
	return diveProfileConfig(cfg)
}

type diveProfileRow struct {
	ID          string
	AccountID   string
	Name        string
	Description string
	Scope       string
	DeviceID    *string
	Config      []byte
	Secrets     []byte
	Version     int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func diveScanProfile(row pgx.Row) (diveProfileRow, error) {
	var r diveProfileRow
	var deviceID pgtype.Text
	err := row.Scan(&r.ID, &r.AccountID, &r.Name, &r.Description, &r.Scope, &deviceID,
		&r.Config, &r.Secrets, &r.Version, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return r, err
	}
	if deviceID.Valid {
		v := deviceID.String
		r.DeviceID = &v
	}
	return r, nil
}

func (a *api) diveLoadProfile(ctx context.Context, id string) (diveProfileRow, error) {
	const query = `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM dive_profiles WHERE id = $1::text::uuid`
	return diveScanProfile(a.pool.QueryRow(ctx, query, id))
}

func diveProfileVisible(r diveProfileRow, snap session.Snapshot, deviceID string) bool {
	if r.AccountID != snap.AccountID {
		return false
	}
	if r.Scope == "shared" {
		return true
	}
	if r.DeviceID == nil {
		return false
	}
	if deviceID != "" {
		return *r.DeviceID == deviceID
	}
	// Browser sessions are the account owner acting in the console; machine
	// credentials are device-bound and must name the matching device.
	return !snap.Scoped()
}

func (a *api) diveProfileDTO(ctx context.Context, r diveProfileRow, reveal bool) (diveProfileDTO, *apierr.Error) {
	secrets, apiErr := diveOpenSecrets(a, r.ID, r.Secrets)
	if apiErr != nil && !reveal {
		// A broken secret must not block listing metadata; return masked keys
		// only when decryption succeeded enough to know names. If decryption
		// fails, surface the error rather than hiding corruption.
		return diveProfileDTO{}, apiErr
	}
	if apiErr != nil {
		return diveProfileDTO{}, apiErr
	}
	cfg := diveProfileConfigForResponse(r.Config, secrets, reveal)
	return diveProfileDTO{
		ID:          r.ID,
		Name:        r.Name,
		Description: r.Description,
		Scope:       r.Scope,
		DeviceID:    r.DeviceID,
		Version:     r.Version,
		Config:      cfg,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}, nil
}

func (a *api) diveRevision(ctx context.Context, accountID string) (int64, error) {
	var rev int64
	err := a.pool.QueryRow(ctx,
		`SELECT revision FROM dive_account_states WHERE account_id = $1::text::uuid`, accountID).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return rev, err
}

func bumpDiveRevisionTx(ctx context.Context, tx pgx.Tx, accountID string) (int64, error) {
	var rev int64
	err := tx.QueryRow(ctx, `
INSERT INTO dive_account_states (account_id, revision, updated_at)
VALUES ($1::text::uuid, 1, now())
ON CONFLICT (account_id) DO UPDATE
SET revision = dive_account_states.revision + 1, updated_at = now()
RETURNING revision`, accountID).Scan(&rev)
	return rev, err
}

func (a *api) diveBegin(ctx context.Context) (pgx.Tx, *sqlcgen.Queries, *apierr.Error) {
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, nil, internalError(a.logger, "begin dive transaction", err)
	}
	return tx, a.queries.WithTx(tx), nil
}

func (a *api) diveAudit(ctx context.Context, qtx *sqlcgen.Queries, snap session.Snapshot, eventType string, meta map[string]any, targetID string) error {
	metaReq := requestMetaFrom(ctx)
	var target *string
	if targetID != "" {
		target = &targetID
	}
	return audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		TargetKind: "dive",
		TargetID:   target,
		Summary:    audit.Summary(eventType, ""),
		Severity:   audit.SeverityInfo,
		IP:         metaReq.IP,
		UserAgent:  metaReq.UserAgent,
		Meta:       meta,
	})
}

func (a *api) diveUpsertDeviceSeen(ctx context.Context, accountID, deviceID string) error {
	_, err := a.pool.Exec(ctx, `
UPDATE dive_devices SET last_seen_at = now(), updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, accountID, deviceID)
	return err
}

func (a *api) diveDeviceRow(ctx context.Context, accountID, deviceID string) (diveDeviceDTO, error) {
	const query = `
SELECT device_id, name, platform, app_version, active_profile_id::text, last_seen_at,
       created_at, updated_at
FROM dive_devices WHERE account_id = $1::text::uuid AND device_id = $2::text`
	var (
		dto           diveDeviceDTO
		activeProfile pgtype.Text
		lastSeen      pgtype.Timestamptz
	)
	err := a.pool.QueryRow(ctx, query, accountID, deviceID).Scan(
		&dto.DeviceID, &dto.Name, &dto.Platform, &dto.AppVersion, &activeProfile,
		&lastSeen, &dto.CreatedAt, &dto.UpdatedAt,
	)
	if err != nil {
		return dto, err
	}
	if activeProfile.Valid {
		v := activeProfile.String
		dto.ActiveProfileID = &v
	}
	if lastSeen.Valid {
		t := lastSeen.Time
		dto.LastSeenAt = &t
		dto.Online = time.Since(t) <= diveOnlineWindow
	}
	return dto, nil
}

// diveCanRevealSecrets reports whether the caller may receive plaintext API
// keys in an activeProfile. Browser sessions stay full-access for the owner;
// machine credentials need dive:read in addition to whatever write scope
// authorized the call (prevents a write-only token from reading keys back via
// save-profile's embedded snapshot).
func diveCanRevealSecrets(snap session.Snapshot) bool {
	return !snap.Scoped() || snap.HasScope(diveScopeRead)
}

func (a *api) diveBuildSnapshot(ctx context.Context, snap session.Snapshot, deviceID string, revealActive bool) (diveSnapshotDTO, *apierr.Error) {
	rev, err := a.diveRevision(ctx, snap.AccountID)
	if err != nil {
		return diveSnapshotDTO{}, internalError(a.logger, "dive revision", err)
	}
	device, err := a.diveDeviceRow(ctx, snap.AccountID, deviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return diveSnapshotDTO{}, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册").
			WithAction("请先调用 /api/dive/devices/register")
	}
	if err != nil {
		return diveSnapshotDTO{}, internalError(a.logger, "dive device", err)
	}
	// Device visibility filter: shared profiles + this device's private copies.
	rows, err := a.pool.Query(ctx, `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM dive_profiles
WHERE account_id = $1::text::uuid
  AND (scope = 'shared' OR (scope = 'device' AND device_id = $2::text))
ORDER BY created_at DESC, id DESC`, snap.AccountID, deviceID)
	if err != nil {
		return diveSnapshotDTO{}, internalError(a.logger, "dive profiles for snapshot", err)
	}
	defer rows.Close()
	profiles := make([]diveProfileDTO, 0)
	for rows.Next() {
		row, scanErr := diveScanProfile(rows)
		if scanErr != nil {
			return diveSnapshotDTO{}, internalError(a.logger, "scan dive profile", scanErr)
		}
		dto, apiErr := a.diveProfileDTO(ctx, row, false)
		if apiErr != nil {
			return diveSnapshotDTO{}, apiErr
		}
		profiles = append(profiles, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return diveSnapshotDTO{}, internalError(a.logger, "iterate dive profiles", rowsErr)
	}

	var active *diveProfileDTO
	if device.ActiveProfileID != nil {
		row, loadErr := a.diveLoadProfile(ctx, *device.ActiveProfileID)
		if loadErr == nil && diveProfileVisible(row, snap, deviceID) {
			dto, apiErr := a.diveProfileDTO(ctx, row, revealActive)
			if apiErr != nil {
				return diveSnapshotDTO{}, apiErr
			}
			active = &dto
		} else if loadErr != nil && !errors.Is(loadErr, pgx.ErrNoRows) {
			return diveSnapshotDTO{}, internalError(a.logger, "load active dive profile", loadErr)
		}
	}

	return diveSnapshotDTO{
		Account: diveAccountDTO{
			ID:          snap.AccountID,
			Username:    snap.Account.Username,
			DisplayName: snap.Account.DisplayName,
		},
		Revision:      rev,
		Changed:       true,
		Device:        device,
		Profiles:      profiles,
		ActiveProfile: active,
	}, nil
}

// ---------------------------------------------------------------------------
// handlers: profiles
// ---------------------------------------------------------------------------

func (a *api) diveListProfiles(ctx context.Context, in *diveProfilesListInput) (*diveProfilesListOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := a.diveScopeDeviceID(ctx, snap, in.DeviceID, in.DeviceSecret)
	if apiErr != nil {
		return nil, apiErr
	}
	var rows pgx.Rows
	var err error
	if deviceID != "" {
		rows, err = a.pool.Query(ctx, `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM dive_profiles
WHERE account_id = $1::text::uuid
  AND (scope = 'shared' OR (scope = 'device' AND device_id = $2::text))
ORDER BY created_at DESC, id DESC`, snap.AccountID, deviceID)
	} else if snap.Scoped() {
		// Machine credentials and token-login sessions without a deviceId only
		// see account-shared profiles; device-private copies require proving
		// the device secret.
		rows, err = a.pool.Query(ctx, `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM dive_profiles
WHERE account_id = $1::text::uuid AND scope = 'shared'
ORDER BY created_at DESC, id DESC`, snap.AccountID)
	} else {
		rows, err = a.pool.Query(ctx, `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM dive_profiles
WHERE account_id = $1::text::uuid
ORDER BY created_at DESC, id DESC`, snap.AccountID)
	}
	if err != nil {
		return nil, internalError(a.logger, "list dive profiles", err)
	}
	defer rows.Close()
	items := make([]diveProfileDTO, 0)
	for rows.Next() {
		row, scanErr := diveScanProfile(rows)
		if scanErr != nil {
			return nil, internalError(a.logger, "scan dive profile", scanErr)
		}
		dto, apiErr := a.diveProfileDTO(ctx, row, false)
		if apiErr != nil {
			return nil, apiErr
		}
		items = append(items, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "iterate dive profiles", rowsErr)
	}
	return &diveProfilesListOutput{CacheControl: "no-store", Body: diveProfilesResponse{Items: items}}, nil
}

func (a *api) diveCreateProfile(ctx context.Context, in *diveCreateProfileInput) (*diveProfileOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	name, apiErr := diveValidateName(in.Body.Name, "")
	if apiErr != nil {
		return nil, apiErr
	}
	desc := strings.TrimSpace(in.Body.Description)
	if utf8.RuneCountInString(desc) > 500 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：描述过长").
			WithDetails(apierr.Detail{Message: "描述最多 500 字符", Location: "body.description"})
	}
	configJSON, secrets, apiErr := splitProfileConfig(in.Body.Config, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	id, err := diveNewUUID()
	if err != nil {
		return nil, internalError(a.logger, "generate dive profile id", err)
	}
	sealed, apiErr := diveSealSecrets(a, id, secrets)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.diveBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var createdAt, updatedAt time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO dive_profiles (id, account_id, name, description, scope, config, secrets_sealed, version)
VALUES ($1::text::uuid, $2::text::uuid, $3, $4, 'shared', $5::jsonb, $6, 1)
RETURNING created_at, updated_at`, id, snap.AccountID, name, desc, configJSON, sealed).Scan(&createdAt, &updatedAt); err != nil {
		return nil, internalError(a.logger, "create dive profile", err)
	}
	if _, err := bumpDiveRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump dive revision", err)
	}
	if err := a.diveAudit(ctx, qtx, snap, "dive.profile.create", map[string]any{
		"profileId": id, "name": name, "scope": "shared",
	}, id); err != nil {
		return nil, internalError(a.logger, "audit dive profile create", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit dive profile create", err)
	}
	diveHub.notify(snap.AccountID)
	row := diveProfileRow{ID: id, AccountID: snap.AccountID, Name: name, Description: desc, Scope: "shared",
		Config: configJSON, Secrets: sealed, Version: 1, CreatedAt: createdAt, UpdatedAt: updatedAt}
	dto, apiErr := a.diveProfileDTO(ctx, row, false)
	if apiErr != nil {
		return nil, apiErr
	}
	return &diveProfileOutput{CacheControl: "no-store", Body: struct {
		Profile diveProfileDTO `json:"profile" doc:"配置档"`
	}{Profile: dto}}, nil
}

func (a *api) diveGetProfile(ctx context.Context, in *diveProfileIDInput) (*diveProfileOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.diveLoadProfile(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load dive profile", err)
	}
	deviceID, deviceErr := a.diveScopeDeviceID(ctx, snap, in.DeviceID, in.DeviceSecret)
	if deviceErr != nil {
		return nil, deviceErr
	}
	if !diveProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	dto, apiErr := a.diveProfileDTO(ctx, row, false)
	if apiErr != nil {
		return nil, apiErr
	}
	return &diveProfileOutput{CacheControl: "no-store", Body: struct {
		Profile diveProfileDTO `json:"profile" doc:"配置档"`
	}{Profile: dto}}, nil
}

func (a *api) diveUpdateProfile(ctx context.Context, in *diveUpdateProfileInput) (*diveProfileOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.diveLoadProfile(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load dive profile", err)
	}
	deviceID, deviceErr := a.diveScopeDeviceID(ctx, snap, in.DeviceID, in.DeviceSecret)
	if deviceErr != nil {
		return nil, deviceErr
	}
	if !diveProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	name := row.Name
	if in.Body.Name != nil {
		var apiErr *apierr.Error
		name, apiErr = diveValidateName(*in.Body.Name, row.Name)
		if apiErr != nil {
			return nil, apiErr
		}
	}
	desc := row.Description
	if in.Body.Description != nil {
		desc = strings.TrimSpace(*in.Body.Description)
		if utf8.RuneCountInString(desc) > 500 {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：描述过长")
		}
	}
	configJSON := row.Config
	sealed := row.Secrets
	if in.Body.Config != nil {
		existingSecrets, apiErr := diveOpenSecrets(a, row.ID, row.Secrets)
		if apiErr != nil {
			return nil, apiErr
		}
		var secrets map[string]string
		configJSON, secrets, apiErr = splitProfileConfig(*in.Body.Config, existingSecrets)
		if apiErr != nil {
			return nil, apiErr
		}
		sealed, apiErr = diveSealSecrets(a, row.ID, secrets)
		if apiErr != nil {
			return nil, apiErr
		}
	}
	tx, qtx, apiErr := a.diveBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var version int
	var updatedAt time.Time
	if err := tx.QueryRow(ctx, `
UPDATE dive_profiles
SET name = $2, description = $3, config = $4::jsonb, secrets_sealed = $5,
    version = version + 1, updated_at = now()
WHERE id = $1::text::uuid
RETURNING version, updated_at`, row.ID, name, desc, configJSON, sealed).Scan(&version, &updatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
		}
		return nil, internalError(a.logger, "update dive profile", err)
	}
	if _, err := bumpDiveRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump dive revision", err)
	}
	if err := a.diveAudit(ctx, qtx, snap, "dive.profile.update", map[string]any{
		"profileId": row.ID, "name": name, "version": version,
	}, row.ID); err != nil {
		return nil, internalError(a.logger, "audit dive profile update", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit dive profile update", err)
	}
	diveHub.notify(snap.AccountID)
	row.Name, row.Description, row.Config, row.Secrets, row.Version, row.UpdatedAt = name, desc, configJSON, sealed, version, updatedAt
	dto, apiErr := a.diveProfileDTO(ctx, row, false)
	if apiErr != nil {
		return nil, apiErr
	}
	return &diveProfileOutput{CacheControl: "no-store", Body: struct {
		Profile diveProfileDTO `json:"profile" doc:"配置档"`
	}{Profile: dto}}, nil
}

func (a *api) diveDeleteProfile(ctx context.Context, in *diveProfileIDInput) (*diveDeleteProfileOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.diveLoadProfile(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load dive profile", err)
	}
	deviceID, deviceErr := a.diveScopeDeviceID(ctx, snap, in.DeviceID, in.DeviceSecret)
	if deviceErr != nil {
		return nil, deviceErr
	}
	if !diveProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	tx, qtx, apiErr := a.diveBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `DELETE FROM dive_profiles WHERE id = $1::text::uuid`, row.ID); err != nil {
		return nil, internalError(a.logger, "delete dive profile", err)
	}
	if _, err := bumpDiveRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump dive revision", err)
	}
	if err := a.diveAudit(ctx, qtx, snap, "dive.profile.delete", map[string]any{
		"profileId": row.ID, "name": row.Name,
	}, row.ID); err != nil {
		return nil, internalError(a.logger, "audit dive profile delete", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit dive profile delete", err)
	}
	diveHub.notify(snap.AccountID)
	return &diveDeleteProfileOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否已删除"`
	}{OK: true}}, nil
}

func (a *api) diveCopyProfile(ctx context.Context, in *diveCopyProfileInput) (*diveProfileOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := diveValidateDeviceID(in.Body.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.diveCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	src, err := a.diveLoadProfile(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load dive profile", err)
	}
	if !diveProfileVisible(src, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	// The target device must already be bound to this account (registered).
	if _, err := a.diveDeviceRow(ctx, snap.AccountID, deviceID); errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册").
			WithAction("请先注册设备")
	} else if err != nil {
		return nil, internalError(a.logger, "load dive device", err)
	}
	name, apiErr := diveValidateName(in.Body.Name, src.Name+" 副本")
	if apiErr != nil {
		return nil, apiErr
	}
	newID, err := diveNewUUID()
	if err != nil {
		return nil, internalError(a.logger, "generate dive profile id", err)
	}
	sealed := src.Secrets
	if len(sealed) > 0 {
		// Re-seal with the new profile id in AAD.
		existing, apiErr := diveOpenSecrets(a, src.ID, src.Secrets)
		if apiErr != nil {
			return nil, apiErr
		}
		sealed, apiErr = diveSealSecrets(a, newID, existing)
		if apiErr != nil {
			return nil, apiErr
		}
	}
	tx, qtx, apiErr := a.diveBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var createdAt, updatedAt time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO dive_profiles (id, account_id, name, description, scope, device_id, config, secrets_sealed, version)
VALUES ($1::text::uuid, $2::text::uuid, $3, $4, 'device', $5, $6::jsonb, $7, 1)
RETURNING created_at, updated_at`, newID, snap.AccountID, name, src.Description, deviceID, src.Config, sealed).
		Scan(&createdAt, &updatedAt); err != nil {
		return nil, internalError(a.logger, "insert dive profile copy", err)
	}
	if _, err := tx.Exec(ctx, `
UPDATE dive_devices SET active_profile_id = $3::text::uuid, updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID, newID); err != nil {
		return nil, internalError(a.logger, "select dive profile copy", err)
	}
	if _, err := bumpDiveRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump dive revision", err)
	}
	if err := a.diveAudit(ctx, qtx, snap, "dive.profile.copy", map[string]any{
		"sourceProfileId": src.ID, "profileId": newID, "name": name, "deviceId": deviceID,
	}, newID); err != nil {
		return nil, internalError(a.logger, "audit dive profile copy", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit dive profile copy", err)
	}
	diveHub.notify(snap.AccountID)
	row := diveProfileRow{ID: newID, AccountID: snap.AccountID, Name: name, Description: src.Description,
		Scope: "device", DeviceID: &deviceID, Config: src.Config, Secrets: sealed, Version: 1,
		CreatedAt: createdAt, UpdatedAt: updatedAt}
	dto, apiErr := a.diveProfileDTO(ctx, row, false)
	if apiErr != nil {
		return nil, apiErr
	}
	return &diveProfileOutput{CacheControl: "no-store", Body: struct {
		Profile diveProfileDTO `json:"profile" doc:"配置档"`
	}{Profile: dto}}, nil
}

// ---------------------------------------------------------------------------
// handlers: devices / sync
// ---------------------------------------------------------------------------

func (a *api) diveRegisterDevice(ctx context.Context, in *diveRegisterDeviceInput) (*diveDeviceOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := diveValidateDeviceID(in.Body.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	name := strings.TrimSpace(in.Body.Name)
	if utf8.RuneCountInString(name) > 64 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：设备名过长").
			WithDetails(apierr.Detail{Message: "最多 64 字符", Location: "body.name"})
	}
	platform := diveTruncateRunes(strings.TrimSpace(in.Body.Platform), 32)
	version := diveTruncateRunes(strings.TrimSpace(in.Body.AppVersion), 64)
	secretHash, apiErr := diveValidateSecretHash(in.Body.SecretHash)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.diveBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var existingSecret pgtype.Text
	err := tx.QueryRow(ctx, `
SELECT secret_hash FROM dive_devices
WHERE account_id = $1::text::uuid AND device_id = $2::text
FOR UPDATE`, snap.AccountID, deviceID).Scan(&existingSecret)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if _, err := tx.Exec(ctx, `
INSERT INTO dive_devices (account_id, device_id, name, platform, app_version, secret_hash, last_seen_at)
VALUES ($1::text::uuid, $2::text, $3, $4, $5, $6, now())`,
			snap.AccountID, deviceID, name, platform, version, secretHash); err != nil {
			return nil, internalError(a.logger, "register dive device", err)
		}
	case err != nil:
		return nil, internalError(a.logger, "load dive device for register", err)
	default:
		// Existing bindings (including legacy rows without a secret) can only
		// be updated by a caller that proves the same device secret; anything
		// else is a uniform 404 (no existence oracle, no hijack path).
		if !existingSecret.Valid || !constantTimeEqual(existingSecret.String, secretHash) {
			return nil, diveDeviceAccessDenied()
		}
		if _, err := tx.Exec(ctx, `
UPDATE dive_devices
SET name = $3, platform = $4, app_version = $5, last_seen_at = now(), updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`,
			snap.AccountID, deviceID, name, platform, version); err != nil {
			return nil, internalError(a.logger, "update dive device register", err)
		}
	}
	if err := a.diveAudit(ctx, qtx, snap, "dive.device.register", map[string]any{
		"deviceId": deviceID, "name": name, "platform": platform,
	}, deviceID); err != nil {
		return nil, internalError(a.logger, "audit dive device register", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit dive device register", err)
	}
	dto, err := a.diveDeviceRow(ctx, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "load dive device after register", err)
	}
	return &diveDeviceOutput{CacheControl: "no-store", Body: struct {
		Device diveDeviceDTO `json:"device" doc:"设备"`
	}{Device: dto}}, nil
}

func (a *api) diveListDevices(ctx context.Context, _ *struct{}) (*diveDevicesListOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.pool.Query(ctx, `
SELECT device_id, name, platform, app_version, active_profile_id::text, last_seen_at,
       created_at, updated_at
FROM dive_devices WHERE account_id = $1::text::uuid
ORDER BY updated_at DESC, device_id`, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list dive devices", err)
	}
	defer rows.Close()
	items := make([]diveDeviceDTO, 0)
	now := time.Now()
	for rows.Next() {
		var (
			dto           diveDeviceDTO
			activeProfile pgtype.Text
			lastSeen      pgtype.Timestamptz
		)
		if scanErr := rows.Scan(&dto.DeviceID, &dto.Name, &dto.Platform, &dto.AppVersion,
			&activeProfile, &lastSeen, &dto.CreatedAt, &dto.UpdatedAt); scanErr != nil {
			return nil, internalError(a.logger, "scan dive device", scanErr)
		}
		if activeProfile.Valid {
			v := activeProfile.String
			dto.ActiveProfileID = &v
		}
		if lastSeen.Valid {
			t := lastSeen.Time
			dto.LastSeenAt = &t
			dto.Online = now.Sub(t) <= diveOnlineWindow
		}
		items = append(items, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "iterate dive devices", rowsErr)
	}
	return &diveDevicesListOutput{CacheControl: "no-store", Body: diveDevicesResponse{Items: items}}, nil
}

func (a *api) diveSelectProfile(ctx context.Context, in *diveSelectProfileInput) (*diveDeviceOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := diveValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.diveCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	if _, err := a.diveDeviceRow(ctx, snap.AccountID, deviceID); errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册")
	} else if err != nil {
		return nil, internalError(a.logger, "load dive device", err)
	}
	if !uuidPattern.MatchString(in.Body.ProfileID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.diveLoadProfile(ctx, in.Body.ProfileID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load dive profile", err)
	}
	if !diveProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	tx, qtx, apiErr := a.diveBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `
UPDATE dive_devices SET active_profile_id = $3::text::uuid, updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID, row.ID); err != nil {
		return nil, internalError(a.logger, "select dive profile", err)
	}
	if _, err := bumpDiveRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump dive revision", err)
	}
	if err := a.diveAudit(ctx, qtx, snap, "dive.device.select_profile", map[string]any{
		"deviceId": deviceID, "profileId": row.ID, "profileVersion": row.Version,
	}, deviceID); err != nil {
		return nil, internalError(a.logger, "audit dive select profile", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit dive select profile", err)
	}
	diveHub.notify(snap.AccountID)
	dto, err := a.diveDeviceRow(ctx, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "load dive device after select", err)
	}
	return &diveDeviceOutput{CacheControl: "no-store", Body: struct {
		Device diveDeviceDTO `json:"device" doc:"设备"`
	}{Device: dto}}, nil
}

func (a *api) diveHeartbeat(ctx context.Context, in *diveDeviceIDInput) (*diveHeartbeatOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := diveValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.diveCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	tag, err := a.pool.Exec(ctx, `
UPDATE dive_devices SET last_seen_at = now(), updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "dive heartbeat", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册")
	}
	rev, err := a.diveRevision(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "dive revision", err)
	}
	return &diveHeartbeatOutput{CacheControl: "no-store", Body: struct {
		Online     bool      `json:"online" doc:"在线"`
		Revision   int64     `json:"revision" doc:"当前账号 revision"`
		ServerTime time.Time `json:"serverTime" doc:"服务端时间"`
	}{Online: true, Revision: rev, ServerTime: time.Now().UTC()}}, nil
}

func (a *api) diveSync(ctx context.Context, in *diveSyncInput) (*diveSyncOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := diveValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.diveCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	wait := in.Wait
	if wait < 0 {
		wait = 0
	}
	if wait > diveMaxWait {
		wait = diveMaxWait
	}
	// Mark online at the start of every sync call; long-poll calls refresh at
	// least every 25s, inside the 60s online window.
	tag, err := a.pool.Exec(ctx, `
UPDATE dive_devices SET last_seen_at = now(), updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "touch dive device", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册").
			WithAction("请先调用 /api/dive/devices/register")
	}

	changed := true
	if in.Revision >= 0 && wait > 0 {
		ch := diveHub.subscribe(snap.AccountID)
		defer diveHub.unsubscribe(snap.AccountID, ch)
		// Re-read after subscribing to avoid missing a concurrent bump.
		rev, err := a.diveRevision(ctx, snap.AccountID)
		if err != nil {
			return nil, internalError(a.logger, "dive revision", err)
		}
		if rev == in.Revision {
			changed = false
			timer := time.NewTimer(time.Duration(wait) * time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-ch:
				changed = true
			case <-timer.C:
			}
		}
	}

	snapshot, apiErr := a.diveBuildSnapshot(ctx, snap, deviceID, true)
	if apiErr != nil {
		return nil, apiErr
	}
	snapshot.Changed = changed
	// Refresh last_seen right before returning so online stays accurate after
	// a 25s wait.
	_ = a.diveUpsertDeviceSeen(ctx, snap.AccountID, deviceID)
	return &diveSyncOutput{CacheControl: "no-store", Body: snapshot}, nil
}

func (a *api) diveSaveProfile(ctx context.Context, in *diveSaveProfileInput) (*diveSaveProfileOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := diveValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.diveCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	revealActive := diveCanRevealSecrets(snap)
	if in.Body.Mode != "shared" && in.Body.Mode != "copy" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：mode 只能是 shared 或 copy").
			WithDetails(apierr.Detail{Message: "shared＝保存同步；copy＝另存副本", Location: "body.mode"})
	}
	if !uuidPattern.MatchString(in.Body.ProfileID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.diveLoadProfile(ctx, in.Body.ProfileID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load dive profile", err)
	}
	if !diveProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if _, err := a.diveDeviceRow(ctx, snap.AccountID, deviceID); errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册")
	} else if err != nil {
		return nil, internalError(a.logger, "load dive device", err)
	}
	existingSecrets, apiErr := diveOpenSecrets(a, row.ID, row.Secrets)
	if apiErr != nil {
		return nil, apiErr
	}
	configJSON, secrets, apiErr := splitProfileConfig(in.Body.Config, existingSecrets)
	if apiErr != nil {
		return nil, apiErr
	}

	if in.Body.Mode == "shared" {
		sealed, apiErr := diveSealSecrets(a, row.ID, secrets)
		if apiErr != nil {
			return nil, apiErr
		}
		tx, qtx, apiErr := a.diveBegin(ctx)
		if apiErr != nil {
			return nil, apiErr
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		var version int
		var updatedAt time.Time
		if err := tx.QueryRow(ctx, `
UPDATE dive_profiles SET config = $2::jsonb, secrets_sealed = $3, version = version + 1, updated_at = now()
WHERE id = $1::text::uuid RETURNING version, updated_at`, row.ID, configJSON, sealed).Scan(&version, &updatedAt); err != nil {
			return nil, internalError(a.logger, "save shared dive profile", err)
		}
		// Ensure the saving device points at the saved profile.
		if _, err := tx.Exec(ctx, `
UPDATE dive_devices SET active_profile_id = $3::text::uuid, updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID, row.ID); err != nil {
			return nil, internalError(a.logger, "select saved dive profile", err)
		}
		if _, err := bumpDiveRevisionTx(ctx, tx, snap.AccountID); err != nil {
			return nil, internalError(a.logger, "bump dive revision", err)
		}
		if err := a.diveAudit(ctx, qtx, snap, "dive.profile.update", map[string]any{
			"profileId": row.ID, "version": version, "deviceId": deviceID, "mode": "shared",
		}, row.ID); err != nil {
			return nil, internalError(a.logger, "audit dive profile save", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, internalError(a.logger, "commit dive profile save", err)
		}
		diveHub.notify(snap.AccountID)
		row.Config, row.Secrets, row.Version, row.UpdatedAt = configJSON, sealed, version, updatedAt
		dto, apiErr := a.diveProfileDTO(ctx, row, false)
		if apiErr != nil {
			return nil, apiErr
		}
		snapshot, apiErr := a.diveBuildSnapshot(ctx, snap, deviceID, revealActive)
		if apiErr != nil {
			return nil, apiErr
		}
		return &diveSaveProfileOutput{CacheControl: "no-store", Body: struct {
			Profile  diveProfileDTO  `json:"profile" doc:"保存后的配置档（掩码）"`
			Snapshot diveSnapshotDTO `json:"snapshot" doc:"最新设备快照（仅浏览器会话或具备 dive:read 的令牌含明文 activeProfile.api_keys；仅 dive:write 时为掩码）"`
		}{Profile: dto, Snapshot: snapshot}}, nil
	}

	// mode == "copy": new device-private profile bound to this device only.
	newID, err := diveNewUUID()
	if err != nil {
		return nil, internalError(a.logger, "generate dive profile id", err)
	}
	name, apiErr := diveValidateName(in.Body.Name, row.Name+" 副本")
	if apiErr != nil {
		return nil, apiErr
	}
	sealed, apiErr := diveSealSecrets(a, newID, secrets)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.diveBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var createdAt, updatedAt time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO dive_profiles (id, account_id, name, description, scope, device_id, config, secrets_sealed, version)
VALUES ($1::text::uuid, $2::text::uuid, $3, $4, 'device', $5, $6::jsonb, $7, 1)
RETURNING created_at, updated_at`, newID, snap.AccountID, name, row.Description, deviceID, configJSON, sealed).
		Scan(&createdAt, &updatedAt); err != nil {
		return nil, internalError(a.logger, "insert dive profile copy from save", err)
	}
	if _, err := tx.Exec(ctx, `
UPDATE dive_devices SET active_profile_id = $3::text::uuid, updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID, newID); err != nil {
		return nil, internalError(a.logger, "select dive profile copy from save", err)
	}
	if _, err := bumpDiveRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump dive revision", err)
	}
	if err := a.diveAudit(ctx, qtx, snap, "dive.profile.copy", map[string]any{
		"sourceProfileId": row.ID, "profileId": newID, "name": name, "deviceId": deviceID, "mode": "copy",
	}, newID); err != nil {
		return nil, internalError(a.logger, "audit dive profile copy save", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit dive profile copy save", err)
	}
	diveHub.notify(snap.AccountID)
	newRow := diveProfileRow{ID: newID, AccountID: snap.AccountID, Name: name, Description: row.Description,
		Scope: "device", DeviceID: &deviceID, Config: configJSON, Secrets: sealed, Version: 1,
		CreatedAt: createdAt, UpdatedAt: updatedAt}
	dto, apiErr := a.diveProfileDTO(ctx, newRow, false)
	if apiErr != nil {
		return nil, apiErr
	}
	snapshot, apiErr := a.diveBuildSnapshot(ctx, snap, deviceID, revealActive)
	if apiErr != nil {
		return nil, apiErr
	}
	return &diveSaveProfileOutput{CacheControl: "no-store", Body: struct {
		Profile  diveProfileDTO  `json:"profile" doc:"保存后的配置档（掩码）"`
		Snapshot diveSnapshotDTO `json:"snapshot" doc:"最新设备快照（仅浏览器会话或具备 dive:read 的令牌含明文 activeProfile.api_keys；仅 dive:write 时为掩码）"`
	}{Profile: dto, Snapshot: snapshot}}, nil
}

func (a *api) diveOffline(ctx context.Context, in *diveOfflineInput) (*diveOfflineOutput, error) {
	snap, apiErr := a.diveRequireScope(ctx, diveScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := diveValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.diveCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	tag, err := a.pool.Exec(ctx, `
UPDATE dive_devices SET last_seen_at = NULL, updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "dive offline", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册")
	}
	return &diveOfflineOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否标记离线"`
	}{OK: true}}, nil
}
