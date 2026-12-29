// Model manager slice (change hive-model-manager).
//
// Hive is the control plane for app-neutral model configurations:
//   - profiles: account-shared or device-private model documents aligned with
//     Keel's v2 model taxonomy (providers / models / capability routes);
//   - devices: per-account device bindings with online presence (last_seen);
//   - sync: long-poll snapshot with revision + active profile (plaintext
//     credentials), plus a WebSocket revision-notify channel that tells devices
//     when to pull again (see models_ws.go).
//
// Security mirrors dive-remote-config: every query is scoped to the session
// account; device-private profiles are visible only to their device. Machine
// credentials (account PATs) are device-bound: every device-scoped request must
// send the device's own secret in X-Model-Device-Secret and the server compares
// sha256(secret) against model_devices.secret_hash in constant time (mismatch
// is a uniform 404 so device existence never leaks). Provider credentials are
// sealed at rest (AES-256-GCM, AAD bound to the profile id) and masked in every
// response except the device sync snapshot's activeProfile. No config or secret
// is ever written to audit/logs.
package httpapi

import (
	"context"
	"crypto/rand"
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
	"github.com/jixoai/fde2e-hive/server/internal/modeldoc"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("models", registerModels) }

const (
	modelsScopeRead  = "models:read"
	modelsScopeWrite = "models:write"

	modelsOnlineWindow     = 60 * time.Second
	modelsMaxWait          = 25
	modelsMaxConfigLen     = 96 * 1024
	modelsDeviceSecretHdr  = "X-Model-Device-Secret"
	modelsSecretMask       = "••••••••"
	modelsSecretMaskPrefix = "•"
	modelsProfileAADPfx    = "model-profile/"
	modelsCredentialsKey   = "credentials"
	modelsCredentialKeyMax = 4096
)

var (
	modelsDeviceIDPattern   = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)
	modelsSecretHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type modelsProfileConfig map[string]any

type modelsProfileDTO struct {
	ID          string              `json:"id" doc:"配置档 id"`
	Name        string              `json:"name" doc:"配置档名称"`
	Description string              `json:"description" doc:"描述"`
	Scope       string              `json:"scope" enum:"shared,device" doc:"shared＝账号共享；device＝设备私有副本"`
	DeviceID    *string             `json:"deviceId" doc:"device 档绑定的设备 id（shared 档为 null）"`
	Version     int                 `json:"version" doc:"版本号（每次更新 +1）"`
	Config      modelsProfileConfig `json:"config" doc:"Keel 归一模型文档（schemaVersion=2 / providers / models / routes）；credentials 在非设备响应中为掩码"`
	CreatedAt   time.Time           `json:"createdAt" doc:"创建时间"`
	UpdatedAt   time.Time           `json:"updatedAt" doc:"更新时间"`
}

type modelsDeviceDTO struct {
	DeviceID        string     `json:"deviceId" doc:"设备稳定 id"`
	Name            string     `json:"name" doc:"设备名称"`
	Platform        string     `json:"platform" doc:"平台（macOS/Windows/Linux）"`
	AppVersion      string     `json:"appVersion" doc:"应用版本"`
	Online          bool       `json:"online" doc:"是否在线（last_seen 在 60s 内）"`
	ActiveProfileID *string    `json:"activeProfileId" doc:"当前选中的配置档 id（未选为 null）"`
	LastSeenAt      *time.Time `json:"lastSeenAt" doc:"最近一次长轮询/心跳时间"`
	CreatedAt       time.Time  `json:"createdAt" doc:"绑定时间"`
	UpdatedAt       time.Time  `json:"updatedAt" doc:"更新时间"`
}

type modelsAccountDTO struct {
	ID          string `json:"id" doc:"账号 id（Hive sub）"`
	Username    string `json:"username" doc:"用户名"`
	DisplayName string `json:"displayName" doc:"展示名"`
}

type modelsSnapshotDTO struct {
	Account       modelsAccountDTO   `json:"account" doc:"当前账号"`
	Revision      int64              `json:"revision" doc:"账号配置 revision（变更时递增）"`
	Changed       bool               `json:"changed" doc:"本次长轮询期间是否有变更"`
	Device        modelsDeviceDTO    `json:"device" doc:"当前设备状态"`
	Profiles      []modelsProfileDTO `json:"profiles" doc:"设备可见配置档（credentials 掩码）"`
	ActiveProfile *modelsProfileDTO  `json:"activeProfile" doc:"当前档（明文 credentials，供设备物化）；未选为 null"`
}

type modelsProfilesResponse struct {
	Items []modelsProfileDTO `json:"items" doc:"配置档列表"`
}

type modelsDevicesResponse struct {
	Items []modelsDeviceDTO `json:"items" doc:"设备列表"`
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type modelsProfilesListInput struct {
	DeviceID     string `query:"deviceId" doc:"设备 id；给定后只返回该设备可见的配置档（shared + 该设备私有）"`
	DeviceSecret string `header:"X-Model-Device-Secret" doc:"设备凭据明文 secret（机器令牌带 deviceId 时必填）"`
}

type modelsProfilesListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         modelsProfilesResponse
}

type modelsCreateProfileInput struct {
	Body struct {
		Name        string              `json:"name" doc:"配置档名称（1–64）"`
		Description string              `json:"description,omitempty" doc:"描述（≤500）"`
		Config      modelsProfileConfig `json:"config" doc:"Keel 归一模型文档（schemaVersion=2 / providers / models / routes）；credentials 为 provider 凭据（加密存储，响应掩码）"`
	}
}

type modelsProfileOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Profile modelsProfileDTO `json:"profile" doc:"配置档"`
	}
}

type modelsDeleteProfileOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否已删除"`
	}
}

type modelsProfileIDInput struct {
	ID           string `path:"id" doc:"配置档 id"`
	DeviceID     string `query:"deviceId,omitempty" doc:"设备 id（机器凭据访问 device 档时必填，且须带设备 secret）"`
	DeviceSecret string `header:"X-Model-Device-Secret" doc:"设备凭据明文 secret（机器令牌携带 deviceId 时必填）"`
}

type modelsUpdateProfileInput struct {
	ID           string `path:"id" doc:"配置档 id"`
	DeviceID     string `query:"deviceId,omitempty" doc:"设备 id（机器凭据访问 device 档时必填，且须带设备 secret）"`
	DeviceSecret string `header:"X-Model-Device-Secret" doc:"设备凭据明文 secret（机器令牌携带 deviceId 时必填）"`
	Body         struct {
		Name        *string              `json:"name,omitempty" doc:"新名称"`
		Description *string              `json:"description,omitempty" doc:"新描述"`
		Config      *modelsProfileConfig `json:"config,omitempty" doc:"新模型文档（credentials 省略＝保持；credentials:null＝清空全部；对象内键为 null/空串＝删除；以 • 开头的掩码值＝保持；新值＝覆盖）"`
	}
}

type modelsCopyProfileInput struct {
	ID           string `path:"id" doc:"源配置档 id"`
	DeviceSecret string `header:"X-Model-Device-Secret" doc:"设备凭据明文 secret（机器令牌访问时必填）"`
	Body         struct {
		DeviceID string `json:"deviceId" doc:"目标设备 id"`
		Name     string `json:"name,omitempty" doc:"副本名称（默认“<原名> 副本”）"`
	}
}

type modelsRegisterDeviceInput struct {
	Body struct {
		DeviceID   string `json:"deviceId" doc:"设备稳定 id（8–128）"`
		Name       string `json:"name" doc:"设备名称"`
		Platform   string `json:"platform" doc:"平台"`
		AppVersion string `json:"appVersion,omitempty" doc:"应用版本"`
		SecretHash string `json:"secretHash" doc:"设备凭据的 sha256 hex（客户端计算 sha256(deviceSecret)，64 位小写十六进制）；同 deviceId 再次注册须匹配，否则 404"`
	}
}

type modelsDeviceOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Device modelsDeviceDTO `json:"device" doc:"设备"`
	}
}

type modelsDevicesListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         modelsDevicesResponse
}

type modelsDeviceIDInput struct {
	DeviceID     string `path:"deviceId" doc:"设备 id"`
	DeviceSecret string `header:"X-Model-Device-Secret" doc:"设备凭据明文 secret（机器令牌必填）"`
}

type modelsSelectProfileInput struct {
	DeviceID     string `path:"deviceId" doc:"设备 id"`
	DeviceSecret string `header:"X-Model-Device-Secret" doc:"设备凭据明文 secret（机器令牌必填）"`
	Body         struct {
		ProfileID string `json:"profileId" doc:"要选用的配置档 id"`
	}
}

type modelsHeartbeatOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Online     bool      `json:"online" doc:"在线"`
		Revision   int64     `json:"revision" doc:"当前账号 revision"`
		ServerTime time.Time `json:"serverTime" doc:"服务端时间"`
	}
}

type modelsSyncInput struct {
	DeviceID     string `path:"deviceId" doc:"设备 id"`
	DeviceSecret string `header:"X-Model-Device-Secret" doc:"设备凭据明文 secret（机器令牌必填）"`
	Revision     int64  `query:"revision" default:"-1" doc:"客户端上次拿到的 revision（省略/负数＝强制返回快照）；相等时服务端可长轮询等待（WS 订阅为推荐主路径）"`
	Wait         int    `query:"wait" default:"0" doc:"长轮询等待秒数（0–25）"`
}

type modelsSyncOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         modelsSnapshotDTO
}

type modelsOfflineOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否标记离线"`
	}
}

// ---------------------------------------------------------------------------
// in-process change notification (long-poll + WS wakeups)
// ---------------------------------------------------------------------------

type modelsNotifier struct {
	mu      sync.Mutex
	waiters map[string]map[chan struct{}]struct{}
}

var modelsHub = &modelsNotifier{waiters: map[string]map[chan struct{}]struct{}{}}

func (n *modelsNotifier) subscribe(accountID string) chan struct{} {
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

func (n *modelsNotifier) unsubscribe(accountID string, ch chan struct{}) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if set := n.waiters[accountID]; set != nil {
		delete(set, ch)
		if len(set) == 0 {
			delete(n.waiters, accountID)
		}
	}
}

func (n *modelsNotifier) notify(accountID string) {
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

func registerModels(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-profiles-list", Method: http.MethodGet, Path: "/api/models/profiles",
		Summary:     "列出模型配置档",
		Description: "返回当前账号的模型配置档（Keel 归一模型文档）；带 deviceId 时仅返回该设备可见（shared + 该设备私有），credentials 掩码。机器令牌不带 deviceId 时只返回 shared；带 deviceId 必须同时提交 X-Model-Device-Secret（不匹配 404）。",
		Tags:        []string{"models", "profiles"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsProfilesListInput) (*modelsProfilesListOutput, error) {
		return a.modelsListProfiles(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-profiles-create", Method: http.MethodPost, Path: "/api/models/profiles",
		Summary:       "创建模型配置档",
		Description:   "创建账号级 shared 模型配置档；config 按 Keel v2 模型文档严格校验（providers/models/routes），credentials 加密存储（AES-256-GCM，AAD 绑定 profile id），响应掩码。",
		Tags:          []string{"models", "profiles"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 500, 503},
	}, func(ctx context.Context, in *modelsCreateProfileInput) (*modelsProfileOutput, error) {
		return a.modelsCreateProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-profiles-get", Method: http.MethodGet, Path: "/api/models/profiles/{id}",
		Summary:     "模型配置档详情",
		Description: "属主可见；device 档对机器凭据需要匹配的 deviceId，且携带 deviceId 的机器请求须提交 X-Model-Device-Secret。credentials 掩码。",
		Tags:        []string{"models", "profiles"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsProfileIDInput) (*modelsProfileOutput, error) {
		return a.modelsGetProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-profiles-update", Method: http.MethodPut, Path: "/api/models/profiles/{id}",
		Summary:     "更新模型配置档",
		Description: "更新配置档并递增 version；当前使用该配置档的设备（activeProfileId 指向它）在下次 sync 拿到新配置。credentials 省略＝保持；null＝清空全部；对象内键为 null/空串＝删除；以 • 开头的掩码值＝保持；新值＝覆盖。机器令牌携带 deviceId 时须提交 X-Model-Device-Secret。",
		Tags:        []string{"models", "profiles"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsUpdateProfileInput) (*modelsProfileOutput, error) {
		return a.modelsUpdateProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-profiles-delete", Method: http.MethodDelete, Path: "/api/models/profiles/{id}",
		Summary:     "删除模型配置档",
		Description: "属主删除配置档；当前使用该配置档的设备（activeProfileId 指向它）会被置空。机器令牌携带 deviceId 时须提交 X-Model-Device-Secret。",
		Tags:        []string{"models", "profiles"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsProfileIDInput) (*modelsDeleteProfileOutput, error) {
		return a.modelsDeleteProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-profiles-copy", Method: http.MethodPost, Path: "/api/models/profiles/{id}/copy",
		Summary:       "另存配置档副本（仅指定设备）",
		Description:   "复制源配置档为绑定 deviceId 的 device 私有档，并设为该设备当前档；其他设备不受影响。机器令牌须提交目标设备的 X-Model-Device-Secret。",
		Tags:          []string{"models", "profiles"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsCopyProfileInput) (*modelsProfileOutput, error) {
		return a.modelsCopyProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-devices-register", Method: http.MethodPost, Path: "/api/models/devices/register",
		Summary:     "注册/更新模型设备",
		Description: "按当前账号绑定设备并刷新 last_seen；首次注册保存 secretHash（客户端 sha256(deviceSecret)）。同 deviceId 已存在时 secretHash 必须匹配（不匹配返回 404），匹配则幂等更新 name/platform/appVersion。",
		Tags:        []string{"models", "devices"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsRegisterDeviceInput) (*modelsDeviceOutput, error) {
		return a.modelsRegisterDevice(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-devices-list", Method: http.MethodGet, Path: "/api/models/devices",
		Summary:     "列出模型设备",
		Description: "返回当前账号绑定的设备、在线状态与当前配置档。",
		Tags:        []string{"models", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, func(ctx context.Context, in *struct{}) (*modelsDevicesListOutput, error) {
		return a.modelsListDevices(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-devices-select-profile", Method: http.MethodPost, Path: "/api/models/devices/{deviceId}/active-profile",
		Summary:     "设备选择配置档",
		Description: "校验配置档对该设备可见后切换当前档并广播变更。机器令牌须提交 X-Model-Device-Secret。",
		Tags:        []string{"models", "devices"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsSelectProfileInput) (*modelsDeviceOutput, error) {
		return a.modelsSelectProfile(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-devices-heartbeat", Method: http.MethodPost, Path: "/api/models/devices/{deviceId}/heartbeat",
		Summary:     "模型设备心跳",
		Description: "刷新设备 last_seen，返回当前 revision 与服务端时间。机器令牌须提交 X-Model-Device-Secret。",
		Tags:        []string{"models", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsDeviceIDInput) (*modelsHeartbeatOutput, error) {
		return a.modelsHeartbeat(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-devices-sync", Method: http.MethodGet, Path: "/api/models/devices/{deviceId}/sync",
		Summary:     "模型设备同步（长轮询）",
		Description: "返回账号/设备/配置档快照；revision 未变且 wait>0 时最多挂起 wait 秒等待变更。activeProfile 含明文 credentials。WS 订阅（/api/models/ws）为推荐主路径，本接口为拉取与兼容兜底。机器令牌须提交 X-Model-Device-Secret。",
		Tags:        []string{"models", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsSyncInput) (*modelsSyncOutput, error) {
		return a.modelsSync(ctx, in)
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "models-devices-offline", Method: http.MethodPost, Path: "/api/models/devices/{deviceId}/offline",
		Summary:     "模型设备离线",
		Description: "可选：设备退出同步时主动标记离线（last_seen 归零）。机器令牌须提交 X-Model-Device-Secret。",
		Tags:        []string{"models", "devices"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, func(ctx context.Context, in *modelsDeviceIDInput) (*modelsOfflineOutput, error) {
		return a.modelsOffline(ctx, in)
	})
}

// ---------------------------------------------------------------------------
// helpers: auth / validation / secrets
// ---------------------------------------------------------------------------

func (a *api) modelsRequireScope(ctx context.Context, scope string) (session.Snapshot, *apierr.Error) {
	s, e := requireSession(ctx)
	if e != nil {
		return session.Snapshot{}, e
	}
	if e := requireScope(ctx, scope); e != nil {
		return session.Snapshot{}, e
	}
	if e := a.requireModuleCapability(ctx, s, modelsCapabilityForScope(scope)); e != nil {
		return session.Snapshot{}, e
	}
	if e := a.enforceAppGate(ctx, s, "models"); e != nil {
		return session.Snapshot{}, e
	}
	return s, nil
}

func modelsValidateDeviceID(raw string) (string, *apierr.Error) {
	id := strings.TrimSpace(raw)
	if !modelsDeviceIDPattern.MatchString(id) {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：deviceId 须为 8–128 位字母数字或 . _ : -").
			WithDetails(apierr.Detail{Message: "deviceId 长度 8–128，字符集 A-Za-z0-9._:-", Location: "body.deviceId"})
	}
	return id, nil
}

// modelsDeviceAccessDenied is the single response for every failed device
// binding check (unknown device, missing or mismatched secret).
func modelsDeviceAccessDenied() *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备不存在或凭据不匹配")
}

func (a *api) modelsCheckDeviceSecret(ctx context.Context, snap session.Snapshot, deviceID, rawSecret string) *apierr.Error {
	if !snap.Machine() {
		return nil
	}
	digest := hashSecret(rawSecret)
	if rawSecret == "" {
		return modelsDeviceAccessDenied()
	}
	var stored string
	err := a.pool.QueryRow(ctx, `
SELECT secret_hash FROM model_devices
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return modelsDeviceAccessDenied()
	}
	if err != nil {
		return internalError(a.logger, "load model device secret", err)
	}
	if stored == "" || !constantTimeEqual(stored, digest) {
		return modelsDeviceAccessDenied()
	}
	return nil
}

func modelsValidateSecretHash(raw string) (string, *apierr.Error) {
	hash := strings.ToLower(strings.TrimSpace(raw))
	if !modelsSecretHashPattern.MatchString(hash) {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：secretHash 须为 64 位十六进制字符串").
			WithDetails(apierr.Detail{Message: "sha256(deviceSecret) 的 64 位小写 hex", Location: "body.secretHash"})
	}
	return hash, nil
}

func (a *api) modelsScopeDeviceID(ctx context.Context, snap session.Snapshot, rawDeviceID, rawSecret string) (string, *apierr.Error) {
	deviceID := strings.TrimSpace(rawDeviceID)
	if deviceID == "" {
		return "", nil
	}
	validated, apiErr := modelsValidateDeviceID(deviceID)
	if apiErr != nil {
		return "", apiErr
	}
	if apiErr := a.modelsCheckDeviceSecret(ctx, snap, validated, rawSecret); apiErr != nil {
		return "", apiErr
	}
	return validated, nil
}

func modelsValidateName(raw string) (string, *apierr.Error) {
	name := strings.TrimSpace(raw)
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 64 {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：配置档名称须为 1–64 个字符").
			WithDetails(apierr.Detail{Message: "名称长度 1–64", Location: "body.name"})
	}
	return name, nil
}

func modelsTruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

func modelsNewUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[0x6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// splitModelConfig validates the incoming config as a Keel-normalized model
// document and splits non-secret settings from credentials.
//
// credentials semantics match dive api_keys: omitted = keep; null = clear all;
// a key with null/"" = delete that credential; any value starting with "•" =
// keep existing; a new string = overwrite.
func splitModelConfig(raw modelsProfileConfig, existingSecrets map[string]string) (json.RawMessage, modeldoc.Document, map[string]string, *apierr.Error) {
	if raw == nil {
		return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：缺少 config").
			WithDetails(apierr.Detail{Message: "config 必须是 Keel 归一模型文档对象", Location: "body.config"})
	}
	nonSecret := make(map[string]any, len(raw))
	for k, v := range raw {
		if k == modelsCredentialsKey {
			continue
		}
		nonSecret[k] = v
	}
	encoded, err := json.Marshal(nonSecret)
	if err != nil {
		return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：config 无法序列化")
	}

	secrets := make(map[string]string, len(existingSecrets))
	for k, v := range existingSecrets {
		secrets[k] = v
	}
	if rawCreds, hasCreds := raw[modelsCredentialsKey]; hasCreds {
		if rawCreds == nil {
			secrets = map[string]string{}
		} else {
			obj, ok := rawCreds.(map[string]any)
			if !ok {
				return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
					"参数校验失败：config.credentials 必须是对象").
					WithDetails(apierr.Detail{Message: "credentials 形状 { NAME: secret } 或 null", Location: "body.config.credentials"})
			}
			for rawName, rawValue := range obj {
				name := strings.TrimSpace(rawName)
				if !modeldoc.CredentialNameValid(name) {
					return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
						"参数校验失败：credentials 的名称非法").
						WithDetails(apierr.Detail{Message: "名称仅允许字母数字下划线，以字母或下划线开头，最长 64", Location: "body.config.credentials." + rawName})
				}
				if rawValue == nil {
					delete(secrets, name)
					continue
				}
				value, ok := rawValue.(string)
				if !ok {
					return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
						"参数校验失败：credentials 的值必须是字符串或 null").
						WithDetails(apierr.Detail{Message: "value 类型错误", Location: "body.config.credentials." + name})
				}
				if strings.HasPrefix(value, modelsSecretMaskPrefix) {
					continue
				}
				if value == "" {
					delete(secrets, name)
					continue
				}
				if len(value) > modelsCredentialKeyMax {
					return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
						"参数校验失败：单个凭据过长").
						WithDetails(apierr.Detail{Message: "凭据上限 4096 字节", Location: "body.config.credentials." + name})
				}
				secrets[name] = value
			}
		}
	}

	if len(encoded) > modelsMaxConfigLen {
		return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			fmt.Sprintf("配置过大（上限 %d 字节）", modelsMaxConfigLen)).
			WithDetails(apierr.Detail{Message: "请精简配置内容", Location: "body.config"})
	}
	doc, parseErr := modeldoc.ParseStrict(encoded)
	if parseErr != nil {
		return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：模型文档不合法").
			WithDetails(apierr.Detail{Message: parseErr.Error(), Location: "body.config"}).
			WithHint(parseErr.Error())
	}
	if refErr := modeldoc.ValidateCredentialsRefs(doc, secrets); refErr != nil {
		return nil, modeldoc.Document{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：凭据引用缺失").
			WithDetails(apierr.Detail{Message: refErr.Error(), Location: "body.config.credentials"}).
			WithHint(refErr.Error())
	}
	return encoded, doc, secrets, nil
}

func modelsSealSecrets(a *api, profileID string, secrets map[string]string) ([]byte, *apierr.Error) {
	if len(secrets) == 0 {
		return nil, nil
	}
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		a.logger.Error("models: derive secrets key failed", "error", err)
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"服务端未配置凭据加密密钥，无法保存凭据").WithAction("请联系管理员配置 AUTH_SECRET")
	}
	plain, err := json.Marshal(secrets)
	if err != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据处理失败")
	}
	sealed, err := endpointcrypto.Encrypt(key, plain, []byte(modelsProfileAADPfx+profileID))
	if err != nil {
		a.logger.Error("models: encrypt secrets failed", "error", err)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据加密失败")
	}
	return sealed, nil
}

func modelsOpenSecrets(a *api, profileID string, sealed []byte) (map[string]string, *apierr.Error) {
	if len(sealed) == 0 {
		return map[string]string{}, nil
	}
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		a.logger.Error("models: derive secrets key failed", "error", err)
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "服务端凭据密钥不可用")
	}
	plain, err := endpointcrypto.Decrypt(key, sealed, []byte(modelsProfileAADPfx+profileID))
	if err != nil {
		a.logger.Error("models: decrypt secrets failed", "profile_id", profileID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据解密失败")
	}
	out := map[string]string{}
	if err := json.Unmarshal(plain, &out); err != nil {
		a.logger.Error("models: decode secrets failed", "profile_id", profileID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "凭据数据损坏")
	}
	return out, nil
}

func modelsConfigMap(raw []byte) map[string]any {
	out := map[string]any{}
	if len(raw) == 0 {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func modelsConfigForResponse(raw []byte, secrets map[string]string, reveal bool) modelsProfileConfig {
	cfg := modelsConfigMap(raw)
	if len(secrets) > 0 {
		creds := make(map[string]any, len(secrets))
		for k, v := range secrets {
			if reveal {
				creds[k] = v
			} else {
				creds[k] = modelsSecretMask
			}
		}
		cfg[modelsCredentialsKey] = creds
	}
	return modelsProfileConfig(cfg)
}

type modelsProfileRow struct {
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

func modelsScanProfile(row pgx.Row) (modelsProfileRow, error) {
	var r modelsProfileRow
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

func (a *api) modelsLoadProfile(ctx context.Context, id string) (modelsProfileRow, error) {
	const query = `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM model_profiles WHERE id = $1::text::uuid`
	return modelsScanProfile(a.pool.QueryRow(ctx, query, id))
}

func modelsProfileVisible(r modelsProfileRow, snap session.Snapshot, deviceID string) bool {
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
	return !snap.Machine()
}

func (a *api) modelsProfileDTO(r modelsProfileRow, reveal bool) (modelsProfileDTO, *apierr.Error) {
	secrets, apiErr := modelsOpenSecrets(a, r.ID, r.Secrets)
	if apiErr != nil {
		return modelsProfileDTO{}, apiErr
	}
	return modelsProfileDTO{
		ID:          r.ID,
		Name:        r.Name,
		Description: r.Description,
		Scope:       r.Scope,
		DeviceID:    r.DeviceID,
		Version:     r.Version,
		Config:      modelsConfigForResponse(r.Config, secrets, reveal),
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}, nil
}

func (a *api) modelsRevision(ctx context.Context, accountID string) (int64, error) {
	var rev int64
	err := a.pool.QueryRow(ctx,
		`SELECT revision FROM model_account_states WHERE account_id = $1::text::uuid`, accountID).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return rev, err
}

func bumpModelsRevisionTx(ctx context.Context, tx pgx.Tx, accountID string) (int64, error) {
	var rev int64
	err := tx.QueryRow(ctx, `
INSERT INTO model_account_states (account_id, revision, updated_at)
VALUES ($1::text::uuid, 1, now())
ON CONFLICT (account_id) DO UPDATE
SET revision = model_account_states.revision + 1, updated_at = now()
RETURNING revision`, accountID).Scan(&rev)
	return rev, err
}

func (a *api) modelsBegin(ctx context.Context) (pgx.Tx, *sqlcgen.Queries, *apierr.Error) {
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, nil, internalError(a.logger, "begin models transaction", err)
	}
	return tx, a.queries.WithTx(tx), nil
}

func (a *api) modelsAudit(ctx context.Context, qtx *sqlcgen.Queries, snap session.Snapshot, eventType string, meta map[string]any, targetID string) error {
	metaReq := requestMetaFrom(ctx)
	var target *string
	if targetID != "" {
		target = &targetID
	}
	return audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		TargetKind: "model",
		TargetID:   target,
		Summary:    audit.Summary(eventType, ""),
		Severity:   audit.SeverityInfo,
		IP:         metaReq.IP,
		UserAgent:  metaReq.UserAgent,
		Meta:       meta,
	})
}

func (a *api) modelsUpsertDeviceSeen(ctx context.Context, accountID, deviceID string) error {
	_, err := a.pool.Exec(ctx, `
UPDATE model_devices SET last_seen_at = now(), updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, accountID, deviceID)
	return err
}

func (a *api) modelsDeviceRow(ctx context.Context, accountID, deviceID string) (modelsDeviceDTO, error) {
	const query = `
SELECT device_id, name, platform, app_version, active_profile_id::text, last_seen_at,
       created_at, updated_at
FROM model_devices WHERE account_id = $1::text::uuid AND device_id = $2::text`
	var (
		dto           modelsDeviceDTO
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
		dto.Online = time.Since(t) <= modelsOnlineWindow
	}
	return dto, nil
}

func (a *api) modelsBuildSnapshot(ctx context.Context, snap session.Snapshot, deviceID string, revealActive bool) (modelsSnapshotDTO, *apierr.Error) {
	rev, err := a.modelsRevision(ctx, snap.AccountID)
	if err != nil {
		return modelsSnapshotDTO{}, internalError(a.logger, "models revision", err)
	}
	device, err := a.modelsDeviceRow(ctx, snap.AccountID, deviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return modelsSnapshotDTO{}, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册").
			WithAction("请先调用 /api/models/devices/register")
	}
	if err != nil {
		return modelsSnapshotDTO{}, internalError(a.logger, "models device", err)
	}
	rows, err := a.pool.Query(ctx, `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM model_profiles
WHERE account_id = $1::text::uuid
  AND (scope = 'shared' OR (scope = 'device' AND device_id = $2::text))
ORDER BY created_at DESC, id DESC`, snap.AccountID, deviceID)
	if err != nil {
		return modelsSnapshotDTO{}, internalError(a.logger, "models profiles for snapshot", err)
	}
	defer rows.Close()
	profiles := make([]modelsProfileDTO, 0)
	for rows.Next() {
		row, scanErr := modelsScanProfile(rows)
		if scanErr != nil {
			return modelsSnapshotDTO{}, internalError(a.logger, "scan models profile", scanErr)
		}
		dto, apiErr := a.modelsProfileDTO(row, false)
		if apiErr != nil {
			return modelsSnapshotDTO{}, apiErr
		}
		profiles = append(profiles, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return modelsSnapshotDTO{}, internalError(a.logger, "iterate models profiles", rowsErr)
	}

	var active *modelsProfileDTO
	if device.ActiveProfileID != nil {
		row, loadErr := a.modelsLoadProfile(ctx, *device.ActiveProfileID)
		if loadErr == nil && modelsProfileVisible(row, snap, deviceID) {
			dto, apiErr := a.modelsProfileDTO(row, revealActive)
			if apiErr != nil {
				return modelsSnapshotDTO{}, apiErr
			}
			active = &dto
		} else if loadErr != nil && !errors.Is(loadErr, pgx.ErrNoRows) {
			return modelsSnapshotDTO{}, internalError(a.logger, "load active models profile", loadErr)
		}
	}

	return modelsSnapshotDTO{
		Account: modelsAccountDTO{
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

func (a *api) modelsListProfiles(ctx context.Context, in *modelsProfilesListInput) (*modelsProfilesListOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := a.modelsScopeDeviceID(ctx, snap, in.DeviceID, in.DeviceSecret)
	if apiErr != nil {
		return nil, apiErr
	}
	var rows pgx.Rows
	var err error
	if deviceID != "" {
		rows, err = a.pool.Query(ctx, `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM model_profiles
WHERE account_id = $1::text::uuid
  AND (scope = 'shared' OR (scope = 'device' AND device_id = $2::text))
ORDER BY created_at DESC, id DESC`, snap.AccountID, deviceID)
	} else if snap.Machine() {
		rows, err = a.pool.Query(ctx, `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM model_profiles
WHERE account_id = $1::text::uuid AND scope = 'shared'
ORDER BY created_at DESC, id DESC`, snap.AccountID)
	} else {
		rows, err = a.pool.Query(ctx, `
SELECT id::text, account_id::text, name, description, scope, device_id, config,
       secrets_sealed, version, created_at, updated_at
FROM model_profiles
WHERE account_id = $1::text::uuid
ORDER BY created_at DESC, id DESC`, snap.AccountID)
	}
	if err != nil {
		return nil, internalError(a.logger, "list models profiles", err)
	}
	defer rows.Close()
	items := make([]modelsProfileDTO, 0)
	for rows.Next() {
		row, scanErr := modelsScanProfile(rows)
		if scanErr != nil {
			return nil, internalError(a.logger, "scan models profile", scanErr)
		}
		dto, apiErr := a.modelsProfileDTO(row, false)
		if apiErr != nil {
			return nil, apiErr
		}
		items = append(items, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "iterate models profiles", rowsErr)
	}
	return &modelsProfilesListOutput{CacheControl: "no-store", Body: modelsProfilesResponse{Items: items}}, nil
}

func (a *api) modelsCreateProfile(ctx context.Context, in *modelsCreateProfileInput) (*modelsProfileOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	name, apiErr := modelsValidateName(in.Body.Name)
	if apiErr != nil {
		return nil, apiErr
	}
	desc := strings.TrimSpace(in.Body.Description)
	if utf8.RuneCountInString(desc) > 500 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：描述过长").
			WithDetails(apierr.Detail{Message: "描述最多 500 字符", Location: "body.description"})
	}
	configJSON, _, secrets, apiErr := splitModelConfig(in.Body.Config, nil)
	if apiErr != nil {
		return nil, apiErr
	}
	id, err := modelsNewUUID()
	if err != nil {
		return nil, internalError(a.logger, "generate models profile id", err)
	}
	sealed, apiErr := modelsSealSecrets(a, id, secrets)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.modelsBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var createdAt, updatedAt time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO model_profiles (id, account_id, name, description, scope, config, secrets_sealed, version)
VALUES ($1::text::uuid, $2::text::uuid, $3, $4, 'shared', $5::jsonb, $6, 1)
RETURNING created_at, updated_at`, id, snap.AccountID, name, desc, configJSON, sealed).Scan(&createdAt, &updatedAt); err != nil {
		return nil, internalError(a.logger, "create models profile", err)
	}
	if _, err := bumpModelsRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump models revision", err)
	}
	if err := a.modelsAudit(ctx, qtx, snap, "model.profile.create", map[string]any{
		"profileId": id, "name": name, "scope": "shared",
	}, id); err != nil {
		return nil, internalError(a.logger, "audit models profile create", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit models profile create", err)
	}
	modelsHub.notify(snap.AccountID)
	row := modelsProfileRow{ID: id, AccountID: snap.AccountID, Name: name, Description: desc, Scope: "shared",
		Config: configJSON, Secrets: sealed, Version: 1, CreatedAt: createdAt, UpdatedAt: updatedAt}
	dto, apiErr := a.modelsProfileDTO(row, false)
	if apiErr != nil {
		return nil, apiErr
	}
	return &modelsProfileOutput{CacheControl: "no-store", Body: struct {
		Profile modelsProfileDTO `json:"profile" doc:"配置档"`
	}{Profile: dto}}, nil
}

func (a *api) modelsGetProfile(ctx context.Context, in *modelsProfileIDInput) (*modelsProfileOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.modelsLoadProfile(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load models profile", err)
	}
	deviceID, deviceErr := a.modelsScopeDeviceID(ctx, snap, in.DeviceID, in.DeviceSecret)
	if deviceErr != nil {
		return nil, deviceErr
	}
	if !modelsProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	dto, apiErr := a.modelsProfileDTO(row, false)
	if apiErr != nil {
		return nil, apiErr
	}
	return &modelsProfileOutput{CacheControl: "no-store", Body: struct {
		Profile modelsProfileDTO `json:"profile" doc:"配置档"`
	}{Profile: dto}}, nil
}

func (a *api) modelsUpdateProfile(ctx context.Context, in *modelsUpdateProfileInput) (*modelsProfileOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.modelsLoadProfile(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load models profile", err)
	}
	deviceID, deviceErr := a.modelsScopeDeviceID(ctx, snap, in.DeviceID, in.DeviceSecret)
	if deviceErr != nil {
		return nil, deviceErr
	}
	if !modelsProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	name := row.Name
	if in.Body.Name != nil {
		name, apiErr = modelsValidateName(*in.Body.Name)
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
		existingSecrets, openErr := modelsOpenSecrets(a, row.ID, row.Secrets)
		if openErr != nil {
			return nil, openErr
		}
		var secrets map[string]string
		configJSON, _, secrets, apiErr = splitModelConfig(*in.Body.Config, existingSecrets)
		if apiErr != nil {
			return nil, apiErr
		}
		sealed, apiErr = modelsSealSecrets(a, row.ID, secrets)
		if apiErr != nil {
			return nil, apiErr
		}
	}
	tx, qtx, apiErr := a.modelsBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var version int
	var updatedAt time.Time
	if err := tx.QueryRow(ctx, `
UPDATE model_profiles
SET name = $2, description = $3, config = $4::jsonb, secrets_sealed = $5,
    version = version + 1, updated_at = now()
WHERE id = $1::text::uuid
RETURNING version, updated_at`, row.ID, name, desc, configJSON, sealed).Scan(&version, &updatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
		}
		return nil, internalError(a.logger, "update models profile", err)
	}
	if _, err := bumpModelsRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump models revision", err)
	}
	if err := a.modelsAudit(ctx, qtx, snap, "model.profile.update", map[string]any{
		"profileId": row.ID, "name": name, "version": version,
	}, row.ID); err != nil {
		return nil, internalError(a.logger, "audit models profile update", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit models profile update", err)
	}
	modelsHub.notify(snap.AccountID)
	row.Name, row.Description, row.Config, row.Secrets, row.Version, row.UpdatedAt = name, desc, configJSON, sealed, version, updatedAt
	dto, apiErr := a.modelsProfileDTO(row, false)
	if apiErr != nil {
		return nil, apiErr
	}
	return &modelsProfileOutput{CacheControl: "no-store", Body: struct {
		Profile modelsProfileDTO `json:"profile" doc:"配置档"`
	}{Profile: dto}}, nil
}

func (a *api) modelsDeleteProfile(ctx context.Context, in *modelsProfileIDInput) (*modelsDeleteProfileOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.modelsLoadProfile(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load models profile", err)
	}
	deviceID, deviceErr := a.modelsScopeDeviceID(ctx, snap, in.DeviceID, in.DeviceSecret)
	if deviceErr != nil {
		return nil, deviceErr
	}
	if !modelsProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	tx, qtx, apiErr := a.modelsBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `DELETE FROM model_profiles WHERE id = $1::text::uuid`, row.ID); err != nil {
		return nil, internalError(a.logger, "delete models profile", err)
	}
	if _, err := bumpModelsRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump models revision", err)
	}
	if err := a.modelsAudit(ctx, qtx, snap, "model.profile.delete", map[string]any{
		"profileId": row.ID, "name": row.Name,
	}, row.ID); err != nil {
		return nil, internalError(a.logger, "audit models profile delete", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit models profile delete", err)
	}
	modelsHub.notify(snap.AccountID)
	return &modelsDeleteProfileOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否已删除"`
	}{OK: true}}, nil
}

func (a *api) modelsCopyProfile(ctx context.Context, in *modelsCopyProfileInput) (*modelsProfileOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := modelsValidateDeviceID(in.Body.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.modelsCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	src, err := a.modelsLoadProfile(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load models profile", err)
	}
	if !modelsProfileVisible(src, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if _, err := a.modelsDeviceRow(ctx, snap.AccountID, deviceID); errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册").
			WithAction("请先注册设备")
	} else if err != nil {
		return nil, internalError(a.logger, "load models device", err)
	}
	fallbackName := src.Name + " 副本"
	if strings.TrimSpace(in.Body.Name) == "" {
		in.Body.Name = fallbackName
	}
	name, apiErr := modelsValidateName(in.Body.Name)
	if apiErr != nil {
		return nil, apiErr
	}
	newID, err := modelsNewUUID()
	if err != nil {
		return nil, internalError(a.logger, "generate models profile id", err)
	}
	sealed := src.Secrets
	if len(sealed) > 0 {
		existing, openErr := modelsOpenSecrets(a, src.ID, src.Secrets)
		if openErr != nil {
			return nil, openErr
		}
		sealed, apiErr = modelsSealSecrets(a, newID, existing)
		if apiErr != nil {
			return nil, apiErr
		}
	}
	tx, qtx, apiErr := a.modelsBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var createdAt, updatedAt time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO model_profiles (id, account_id, name, description, scope, device_id, config, secrets_sealed, version)
VALUES ($1::text::uuid, $2::text::uuid, $3, $4, 'device', $5, $6::jsonb, $7, 1)
RETURNING created_at, updated_at`, newID, snap.AccountID, name, src.Description, deviceID, src.Config, sealed).
		Scan(&createdAt, &updatedAt); err != nil {
		return nil, internalError(a.logger, "insert models profile copy", err)
	}
	if _, err := tx.Exec(ctx, `
UPDATE model_devices SET active_profile_id = $3::text::uuid, updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID, newID); err != nil {
		return nil, internalError(a.logger, "select models profile copy", err)
	}
	if _, err := bumpModelsRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump models revision", err)
	}
	if err := a.modelsAudit(ctx, qtx, snap, "model.profile.copy", map[string]any{
		"sourceProfileId": src.ID, "profileId": newID, "name": name, "deviceId": deviceID,
	}, newID); err != nil {
		return nil, internalError(a.logger, "audit models profile copy", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit models profile copy", err)
	}
	modelsHub.notify(snap.AccountID)
	row := modelsProfileRow{ID: newID, AccountID: snap.AccountID, Name: name, Description: src.Description,
		Scope: "device", DeviceID: &deviceID, Config: src.Config, Secrets: sealed, Version: 1,
		CreatedAt: createdAt, UpdatedAt: updatedAt}
	dto, apiErr := a.modelsProfileDTO(row, false)
	if apiErr != nil {
		return nil, apiErr
	}
	return &modelsProfileOutput{CacheControl: "no-store", Body: struct {
		Profile modelsProfileDTO `json:"profile" doc:"配置档"`
	}{Profile: dto}}, nil
}

// ---------------------------------------------------------------------------
// handlers: devices / sync
// ---------------------------------------------------------------------------

func (a *api) modelsRegisterDevice(ctx context.Context, in *modelsRegisterDeviceInput) (*modelsDeviceOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := modelsValidateDeviceID(in.Body.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	name := strings.TrimSpace(in.Body.Name)
	if utf8.RuneCountInString(name) > 64 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：设备名过长").
			WithDetails(apierr.Detail{Message: "最多 64 字符", Location: "body.name"})
	}
	platform := modelsTruncateRunes(strings.TrimSpace(in.Body.Platform), 32)
	version := modelsTruncateRunes(strings.TrimSpace(in.Body.AppVersion), 64)
	secretHash, apiErr := modelsValidateSecretHash(in.Body.SecretHash)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.modelsBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var existingSecret pgtype.Text
	err := tx.QueryRow(ctx, `
SELECT secret_hash FROM model_devices
WHERE account_id = $1::text::uuid AND device_id = $2::text
FOR UPDATE`, snap.AccountID, deviceID).Scan(&existingSecret)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if _, err := tx.Exec(ctx, `
INSERT INTO model_devices (account_id, device_id, name, platform, app_version, secret_hash, last_seen_at)
VALUES ($1::text::uuid, $2::text, $3, $4, $5, $6, now())`,
			snap.AccountID, deviceID, name, platform, version, secretHash); err != nil {
			return nil, internalError(a.logger, "register models device", err)
		}
	case err != nil:
		return nil, internalError(a.logger, "load models device for register", err)
	default:
		if !existingSecret.Valid || !constantTimeEqual(existingSecret.String, secretHash) {
			return nil, modelsDeviceAccessDenied()
		}
		if _, err := tx.Exec(ctx, `
UPDATE model_devices
SET name = $3, platform = $4, app_version = $5, last_seen_at = now(), updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`,
			snap.AccountID, deviceID, name, platform, version); err != nil {
			return nil, internalError(a.logger, "update models device register", err)
		}
	}
	if err := a.modelsAudit(ctx, qtx, snap, "model.device.register", map[string]any{
		"deviceId": deviceID, "name": name, "platform": platform,
	}, deviceID); err != nil {
		return nil, internalError(a.logger, "audit models device register", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit models device register", err)
	}
	dto, err := a.modelsDeviceRow(ctx, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "load models device after register", err)
	}
	return &modelsDeviceOutput{CacheControl: "no-store", Body: struct {
		Device modelsDeviceDTO `json:"device" doc:"设备"`
	}{Device: dto}}, nil
}

func (a *api) modelsListDevices(ctx context.Context, _ *struct{}) (*modelsDevicesListOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.pool.Query(ctx, `
SELECT device_id, name, platform, app_version, active_profile_id::text, last_seen_at,
       created_at, updated_at
FROM model_devices WHERE account_id = $1::text::uuid
ORDER BY updated_at DESC, device_id`, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list models devices", err)
	}
	defer rows.Close()
	items := make([]modelsDeviceDTO, 0)
	now := time.Now()
	for rows.Next() {
		var (
			dto           modelsDeviceDTO
			activeProfile pgtype.Text
			lastSeen      pgtype.Timestamptz
		)
		if scanErr := rows.Scan(&dto.DeviceID, &dto.Name, &dto.Platform, &dto.AppVersion,
			&activeProfile, &lastSeen, &dto.CreatedAt, &dto.UpdatedAt); scanErr != nil {
			return nil, internalError(a.logger, "scan models device", scanErr)
		}
		if activeProfile.Valid {
			v := activeProfile.String
			dto.ActiveProfileID = &v
		}
		if lastSeen.Valid {
			t := lastSeen.Time
			dto.LastSeenAt = &t
			dto.Online = now.Sub(t) <= modelsOnlineWindow
		}
		items = append(items, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "iterate models devices", rowsErr)
	}
	return &modelsDevicesListOutput{CacheControl: "no-store", Body: modelsDevicesResponse{Items: items}}, nil
}

func (a *api) modelsSelectProfile(ctx context.Context, in *modelsSelectProfileInput) (*modelsDeviceOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := modelsValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.modelsCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	if _, err := a.modelsDeviceRow(ctx, snap.AccountID, deviceID); errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册")
	} else if err != nil {
		return nil, internalError(a.logger, "load models device", err)
	}
	if !uuidPattern.MatchString(in.Body.ProfileID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	row, err := a.modelsLoadProfile(ctx, in.Body.ProfileID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load models profile", err)
	}
	if !modelsProfileVisible(row, snap, deviceID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "配置档不存在")
	}
	tx, qtx, apiErr := a.modelsBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `
UPDATE model_devices SET active_profile_id = $3::text::uuid, updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID, row.ID); err != nil {
		return nil, internalError(a.logger, "select models profile", err)
	}
	if _, err := bumpModelsRevisionTx(ctx, tx, snap.AccountID); err != nil {
		return nil, internalError(a.logger, "bump models revision", err)
	}
	if err := a.modelsAudit(ctx, qtx, snap, "model.device.select_profile", map[string]any{
		"deviceId": deviceID, "profileId": row.ID, "profileVersion": row.Version,
	}, deviceID); err != nil {
		return nil, internalError(a.logger, "audit models select profile", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit models select profile", err)
	}
	modelsHub.notify(snap.AccountID)
	dto, err := a.modelsDeviceRow(ctx, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "load models device after select", err)
	}
	return &modelsDeviceOutput{CacheControl: "no-store", Body: struct {
		Device modelsDeviceDTO `json:"device" doc:"设备"`
	}{Device: dto}}, nil
}

func (a *api) modelsHeartbeat(ctx context.Context, in *modelsDeviceIDInput) (*modelsHeartbeatOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := modelsValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.modelsCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	tag, err := a.pool.Exec(ctx, `
UPDATE model_devices SET last_seen_at = now(), updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "models heartbeat", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册")
	}
	rev, err := a.modelsRevision(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "models revision", err)
	}
	return &modelsHeartbeatOutput{CacheControl: "no-store", Body: struct {
		Online     bool      `json:"online" doc:"在线"`
		Revision   int64     `json:"revision" doc:"当前账号 revision"`
		ServerTime time.Time `json:"serverTime" doc:"服务端时间"`
	}{Online: true, Revision: rev, ServerTime: time.Now().UTC()}}, nil
}

func (a *api) modelsSync(ctx context.Context, in *modelsSyncInput) (*modelsSyncOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := modelsValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.modelsCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	wait := in.Wait
	if wait < 0 {
		wait = 0
	}
	if wait > modelsMaxWait {
		wait = modelsMaxWait
	}
	tag, err := a.pool.Exec(ctx, `
UPDATE model_devices SET last_seen_at = now(), updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "touch models device", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册").
			WithAction("请先调用 /api/models/devices/register")
	}

	changed := true
	if in.Revision >= 0 && wait > 0 {
		ch := modelsHub.subscribe(snap.AccountID)
		defer modelsHub.unsubscribe(snap.AccountID, ch)
		rev, err := a.modelsRevision(ctx, snap.AccountID)
		if err != nil {
			return nil, internalError(a.logger, "models revision", err)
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

	snapshot, apiErr := a.modelsBuildSnapshot(ctx, snap, deviceID, true)
	if apiErr != nil {
		return nil, apiErr
	}
	snapshot.Changed = changed
	_ = a.modelsUpsertDeviceSeen(ctx, snap.AccountID, deviceID)
	return &modelsSyncOutput{CacheControl: "no-store", Body: snapshot}, nil
}

func (a *api) modelsOffline(ctx context.Context, in *modelsDeviceIDInput) (*modelsOfflineOutput, error) {
	snap, apiErr := a.modelsRequireScope(ctx, modelsScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID, apiErr := modelsValidateDeviceID(in.DeviceID)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.modelsCheckDeviceSecret(ctx, snap, deviceID, in.DeviceSecret); apiErr != nil {
		return nil, apiErr
	}
	tag, err := a.pool.Exec(ctx, `
UPDATE model_devices SET last_seen_at = NULL, updated_at = now()
WHERE account_id = $1::text::uuid AND device_id = $2::text`, snap.AccountID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "models offline", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "设备尚未注册")
	}
	return &modelsOfflineOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否标记离线"`
	}{OK: true}}, nil
}
