// 应用中心（center.fde2e.com）管理面（change feat-hive-center-management）。
//
// Hive admin console BFF over the static FDE2E 应用中心 registry:
//
//	GET  /api/admin/center/apps                   中心目录 ∪ 图标库 ∪ Hive 本地登记（合并视图）
//	GET  /api/admin/center/icons                  图标库索引 ∪ Hive 本地登记
//	PUT  /api/admin/center/apps/{key}             登记/修改应用公开信息（Hive DB）
//	POST /api/admin/center/apps/{key}/publish     发布公开信息到 center 静态根（CENTER_PUBLISH_DIR）
//	POST /api/admin/center/icons/{key}            上传图标母图（PNG 512..1536 正方形，原始二进制）
//	POST /api/admin/center/icons/{key}/publish    发布图标七档阶梯到 center 静态根
//	GET  /api/admin/center/icons/{key}/preview    读取本地登记图标的 128px 预览 PNG
//
// 语义：
//   - center 站点是静态产物（CI 从主仓 apps-catalog 生成）；Hive 只写「增量」静态包：
//     api/v1/app-public/<key>.json + api/v1/app-public/index.json（nginx /api/ 静态 JSON 直出）
//     icons/<key>/<size>.png + icons/<sha256>/<size>.png + icons/index.json 合并（nginx /icons/
//     名称路由 no-cache / 哈希路由 immutable 直出）。
//   - 未配置 CENTER_PUBLISH_DIR 时管理面仍可编辑登记行，发布返回 503 E_CENTER_PUBLISH_UNCONFIGURED。
//   - 全部操作 requireAdminConsole；写操作与审计同事务（审计失败回滚）；图标/总览响应 no-store。
package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/center"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	// centerIconBodyReadTimeout bounds how long a client may take to send the
	// icon upload body (set as the connection read deadline by
	// centerIconUploadMiddleware; production http.Server sets ReadHeaderTimeout
	// only).
	centerIconBodyReadTimeout = 60 * time.Second
)

type centerAPI struct {
	api         *api
	client      *center.Client
	publisher   *center.Publisher
	processHook func(ctx context.Context) error
	gateTimeout time.Duration

	// cacheMu guards the short-TTL memo for center manifest/icon index: both
	// the apps and icons tabs read the same two upstream documents; a 5s memo
	// avoids doubling upstream calls per page open without hiding CI changes
	// for long.
	cacheMu       sync.Mutex
	cacheAt       time.Time
	cacheManifest *center.Manifest
	cacheIcons    *center.IconIndex
	cacheDegraded []string
}

const centerFetchCacheTTL = 5 * time.Second

func init() { registerAPISlice("center-admin", registerCenterAdmin) }

func registerCenterAdmin(humaAPI huma.API, a *api) {
	gateTimeout := a.cfg.CenterIconGateTimeout
	if gateTimeout <= 0 {
		gateTimeout = 2 * time.Second
	}
	svc := &centerAPI{
		api:         a,
		client:      center.NewClient(a.cfg.CenterOrigin),
		publisher:   center.NewPublisher(a.cfg.CenterPublishDir),
		processHook: a.cfg.CenterIconProcessHook,
		gateTimeout: gateTimeout,
	}
	registerCenterOperations(humaAPI, svc)
}

// centerIconBodyKey carries the spooled upload file from
// centerIconUploadMiddleware to uploadIcon. The upload input struct
// intentionally has no RawBody field so huma performs no body read; the
// OpenAPI requestBody (image/png, binary, required) is attached to the
// operation right after registration.
type centerIconBodyKey struct{}

// centerIconBody is the middleware's spooled upload: the request body is
// written to a temp file while counting bytes (the ≤8 MiB master lives in the
// page cache, not the Go heap) and the handler streams it from the file,
// removing it when done. size is the exact byte length (≤ MaxIconBytes).
type centerIconBody struct {
	path string
	size int64
}

// centerIconUploadMiddleware runs before huma dispatch: it enforces the admin
// browser-session boundary, the per-admin upload budget and Content-Type:
// image/png, takes the capacity-1 icon gate BEFORE reading the body, then
// streams the body to a temp file (io.CopyBuffer, 64 KiB buffer; page cache,
// not Go heap) under a 60s read deadline with an exact 8 MiB hard limit. Only
// the file path and size travel to uploadIcon in the request context
// (centerIconBodyKey); huma never reads or buffers the body. The temp file is
// removed by defer after next() returns; the gate is held until the handler
// finishes (defer release).
func (s *centerAPI) centerIconUploadMiddleware(ctx huma.Context, next func(huma.Context)) {
	_, w := humachi.Unwrap(ctx)
	ctx2 := ctx.Context()
	snap, ok := SessionFromContext(ctx2)
	if !ok {
		apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录").WithAction("请重新登录"))
		return
	}
	if snap.Machine() && snap.TokenIssuedVia != session.IssuedViaCLI {
		apierr.Write(w, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "管理员操作不支持 API 令牌"))
		return
	}
	if !isInternalAdminSnapshot(snap) {
		apierr.Write(w, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要管理员权限"))
		return
	}
	if apiErr, wait := s.centerRateLimit(ctx2, s.api.centerIconLimiter, "上传图标"); apiErr != nil {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
		apierr.Write(w, apiErr)
		return
	}
	if ct := strings.ToLower(strings.TrimSpace(strings.SplitN(ctx.Header("Content-Type"), ";", 2)[0])); ct != "image/png" {
		apierr.Write(w, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "图标上传仅接受 image/png").
			WithHint("请求 Content-Type 须为 image/png").
			WithAction("请以 PNG 原始字节上传母图"))
		return
	}
	// Capacity-1 gate before buffering the body: a 48 MiB container must not
	// hold a second 8 MiB upload buffer while a derivation is running. A
	// concurrent upload is refused with 429 Retry-After before its body is read.
	release, gateErr := s.acquireIconGate(ctx2)
	if gateErr != nil {
		var busy *apierr.Error
		if errors.As(gateErr, &busy) {
			w.Header().Set("Retry-After", "1")
			apierr.Write(w, busy)
		} else {
			apierr.Write(w, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "图标处理繁忙，请稍后再试"))
		}
		return
	}
	defer release()
	if rc := http.NewResponseController(w); rc != nil {
		_ = rc.SetReadDeadline(time.Now().Add(centerIconBodyReadTimeout))
		defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	}
	reader := ctx.BodyReader()
	if reader == nil {
		reader = bytes.NewReader(nil)
	}
	// Spool the body to a temp file while enforcing the 8 MiB budget: the
	// master bytes stay in the page cache (file-backed, reclaimable) instead
	// of a heap slice, which is what keeps a worst-case upload inside the
	// 48 MiB container together with the 4 MiB decoded base. LimitReader stops
	// at MaxIconBytes+1 so an over-limit body is detected without the rest.
	limit := int64(center.MaxIconBytes) + 1
	spool, spoolErr := os.CreateTemp("", "hive-center-icon-*.png")
	if spoolErr != nil {
		apierr.Write(w, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "服务暂时不可用，请稍后重试"))
		return
	}
	spoolPath := spool.Name()
	// Release the temp file on every path (success, validation error, or panic
	// in next()); removing an already-removed path is ignored.
	defer func() {
		_ = os.Remove(spoolPath)
	}()
	cleanup := func() {
		_ = spool.Close()
		_ = os.Remove(spoolPath)
	}
	written, readErr := io.CopyBuffer(spool, io.LimitReader(reader, limit), make([]byte, 64<<10))
	if readErr != nil {
		cleanup()
		var nErr net.Error
		if errors.As(readErr, &nErr) && nErr.Timeout() {
			apierr.Write(w, centerIconTimeoutError())
			return
		}
		apierr.Write(w, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "读取上传内容失败").
			WithHint("请求体在读取过程中中断（60 秒读超时）").WithAction("请重试上传"))
		return
	}
	if closeErr := spool.Close(); closeErr != nil {
		_ = os.Remove(spoolPath)
		apierr.Write(w, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "服务暂时不可用，请稍后重试"))
		return
	}
	if written > center.MaxIconBytes {
		_ = os.Remove(spoolPath)
		apierr.Write(w, centerIconTooLargeError())
		return
	}
	ctx3 := context.WithValue(ctx2, centerIconBodyKey{}, &centerIconBody{path: spoolPath, size: written})
	next(huma.WithContext(ctx, ctx3))
}

// centerIconBodyFromContext returns the spooled upload placed in the request
// context by centerIconUploadMiddleware.
func centerIconBodyFromContext(ctx context.Context) (*centerIconBody, bool) {
	body, ok := ctx.Value(centerIconBodyKey{}).(*centerIconBody)
	if !ok || body == nil {
		return nil, false
	}
	return body, true
}

// centerRateLimit applies a per-admin-account budget; returns the typed 429
// with the wait duration so callers can set Retry-After.
func (s *centerAPI) centerRateLimit(ctx context.Context, limiter *oidcRateLimiter, action string) (*apierr.Error, time.Duration) {
	if limiter == nil {
		return nil, 0
	}
	snap, ok := SessionFromContext(ctx)
	if !ok {
		return nil, 0
	}
	allowed, wait := limiter.allow(snap.AccountID)
	if allowed {
		return nil, 0
	}
	seconds := int(wait.Round(time.Second) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, action+"过于频繁，请稍后再试").
		WithHint("管理员图标/发布操作已触发保护阈值；请等待 " + strconv.Itoa(seconds) + " 秒").
		WithAction("请稍后重试"), time.Duration(seconds) * time.Second
}

// acquireIconGate takes the single icon-derivation slot (capacity 1). When
// occupied it answers 429 E_RATE_LIMITED with Retry-After: 1s (a derivation
// takes ~0.2-0.5s, so a short interactive hint). Returns a release function.
func (s *centerAPI) acquireIconGate(ctx context.Context) (func(), error) {
	gate := s.api.centerIconGate
	if gate == nil {
		// Spec emission / tests without NewHandler: no gate configured.
		return func() {}, nil
	}
	timer := time.NewTimer(s.gateTimeout)
	defer timer.Stop()
	select {
	case gate <- struct{}{}:
		return func() { <-gate }, nil
	case <-ctx.Done():
		return nil, centerIconBusyError()
	case <-timer.C:
		return nil, centerIconBusyError()
	}
}

func centerIconBusyError() error {
	apiErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "图标处理繁忙，请稍后再试").
		WithHint("同一时间只处理一个图标（内存保护）；稍等片刻再试").
		WithAction("请稍后重试")
	return withNoStore(huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {"1"}}))
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type centerLocalAppDTO struct {
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Summary     string    `json:"summary"`
	Description string    `json:"description"`
	Category    string    `json:"category"`
	Kind        string    `json:"kind"`
	PublisherID string    `json:"publisherId"`
	Keywords    []string  `json:"keywords"`
	UpdatedBy   string    `json:"updatedBy"`
	UpdatedAt   time.Time `json:"updatedAt"`
	PublishedAt *string   `json:"publishedAt,omitempty"`
}

type centerAppDTO struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Summary     string   `json:"summary"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	Kind        string   `json:"kind"`
	PublisherID string   `json:"publisherId"`
	Keywords    []string `json:"keywords"`

	InCenter      bool   `json:"inCenter"`
	InIconLibrary bool   `json:"inIconLibrary"`
	IconOwnedByCI bool   `json:"iconOwnedByCi"`
	LatestVersion string `json:"latestVersion"`
	Availability  string `json:"availability"`
	IconSha256    string `json:"iconSha256"`
	IconMaster    string `json:"iconMasterSha256"`
	IconSizes     []int  `json:"iconSizes"`

	HasLocal       bool               `json:"hasLocal"`
	LocalUpdatedAt *time.Time         `json:"localUpdatedAt,omitempty"`
	LocalUpdatedBy string             `json:"localUpdatedBy"`
	LocalPublished *string            `json:"localPublishedAt,omitempty"`
	PublishState   string             `json:"publishState" enum:"none,unpublished,published,stale"`
	Local          *centerLocalAppDTO `json:"local,omitempty"`
}

type centerAppsResponse struct {
	Items             []centerAppDTO `json:"items"`
	Degraded          []string       `json:"degraded"`
	CenterOrigin      string         `json:"centerOrigin"`
	PublishConfigured bool           `json:"publishConfigured"`
	Revision          string         `json:"revision"`
	GeneratedAt       string         `json:"generatedAt"`
}

type centerAppsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         centerAppsResponse
}

type centerIconDTO struct {
	Key           string     `json:"key"`
	Name          string     `json:"name"`
	Sha256        string     `json:"sha256"`
	MasterSha     string     `json:"masterSha256"`
	Sizes         []int      `json:"sizes"`
	InCenter      bool       `json:"inCenter"`
	IconOwnedByCI bool       `json:"iconOwnedByCi"`
	HasLocal      bool       `json:"hasLocal"`
	LocalSha256   string     `json:"localSha256"`
	LocalMaster   string     `json:"localMasterSha256"`
	Width         int        `json:"width"`
	Height        int        `json:"height"`
	UpdatedAt     *time.Time `json:"localUpdatedAt,omitempty"`
	PublishedAt   *string    `json:"localPublishedAt,omitempty"`
	UpdatedBy     string     `json:"localUpdatedBy"`
	PublishState  string     `json:"publishState" enum:"none,unpublished,published,stale"`
	PreviewURL    string     `json:"previewUrl"`
}

type centerIconsResponse struct {
	Items             []centerIconDTO `json:"items"`
	Degraded          []string        `json:"degraded"`
	CenterOrigin      string          `json:"centerOrigin"`
	PublishConfigured bool            `json:"publishConfigured"`
}

type centerIconsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         centerIconsResponse
}

type centerAppUpsertInput struct {
	Key  string `path:"key" doc:"应用标识（slug）"`
	Body struct {
		// omitempty keeps every field optional at the huma layer so missing
		// values reach ValidatePublicInfo and report 400 E_VALIDATION with a
		// field location instead of huma's generic 422.
		Name        string   `json:"name,omitempty" doc:"应用名称（1-64 字）"`
		Summary     string   `json:"summary,omitempty" doc:"一句话简介（1-40 字）"`
		Description string   `json:"description,omitempty" doc:"描述（1-800 字）"`
		Category    string   `json:"category,omitempty" doc:"分类：hub/automation/browser/desktop/dev-tools/voice"`
		Kind        string   `json:"kind,omitempty" doc:"类型：app/plugin/tool/extension（默认 app）"`
		PublisherID string   `json:"publisherId,omitempty" doc:"发布者标识（默认 fde2e）"`
		Keywords    []string `json:"keywords,omitempty" doc:"关键词（≤16 个，每个 1-32 字）"`
	}
}

type centerAppUpsertOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK  bool              `json:"ok"`
		App centerLocalAppDTO `json:"app"`
	}
}

type centerAppPublishOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK          bool   `json:"ok"`
		Key         string `json:"key"`
		PublishPath string `json:"publishPath"`
		Bytes       int    `json:"bytes"`
		PublishedAt string `json:"publishedAt"`
	}
}

// centerIconUploadInput has no RawBody field on purpose: the upload body is
// read once by centerIconUploadMiddleware into the request context. The
// OpenAPI requestBody is attached to the operation after registration.
type centerIconUploadInput struct {
	Key  string `path:"key" doc:"应用标识（slug）"`
	Name string `query:"name" doc:"图标显示名（缺省取应用名）"`
}

type centerIconUploadOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK   bool          `json:"ok"`
		Key  string        `json:"key"`
		Icon centerIconDTO `json:"icon"`
	}
}

type centerIconPublishInput struct {
	Key string `path:"key" doc:"应用标识（slug）"`
}

type centerIconPreviewInput struct {
	Key string `path:"key" doc:"应用标识（slug）"`
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerCenterOperations(humaAPI huma.API, svc *centerAPI) {
	// hive-cli:ignore: 应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-center-apps-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/center/apps",
		Summary:     "应用中心目录总览（管理员）",
		Description: "合并 center.fde2e.com 的 /api/v1/manifest、/icons/index.json 与 Hive 本地登记（center_apps/center_icons）。中心站点读取失败时 degraded 列出失败块并仍返回本地登记；未配置 CENTER_ORIGIN 返回 503 E_APP_NOT_CONFIGURED。响应 no-store。",
		Tags:        []string{"admin", "center"},
		Errors:      []int{401, 403, 500, 503},
	}, svc.listApps)

	// hive-cli:ignore: 应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-center-icons-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/center/icons",
		Summary:     "应用中心图标库（管理员）",
		Description: "返回 center.fde2e.com /icons/index.json 的图标条目并合并 Hive 本地图标登记（母图/图标集哈希、尺寸阶梯、发布状态）。中心站点读取失败时 degraded 含 icons 并仍返回本地登记。响应 no-store。",
		Tags:        []string{"admin", "center"},
		Errors:      []int{401, 403, 500, 503},
	}, svc.listIcons)

	// hive-cli:ignore: 应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-center-app-put",
		Method:      http.MethodPut,
		Path:        "/api/admin/center/apps/{key}",
		Summary:     "登记应用公开信息（管理员）",
		Description: "在 Hive 登记/更新应用公开信息（名称/简介/描述/分类/类型/发布者/关键词），按主仓 catalog 校验规则（名称≤64、简介≤40、描述≤800、关键词≤16×32）。写 center.app.update 审计并返回本地登记行；不直接改动 center 静态站（发布走 POST .../publish）。",
		Tags:        []string{"admin", "center"},
		Errors:      []int{400, 401, 403, 500, 503},
	}, svc.putApp)

	// hive-cli:ignore: 应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-center-app-publish",
		Method:      http.MethodPost,
		Path:        "/api/admin/center/apps/{key}/publish",
		Summary:     "发布应用公开信息到应用中心（管理员）",
		Description: "把本地登记行写入 CENTER_PUBLISH_DIR 的 api/v1/app-public/<key>.json 并重建 index.json；同时回写 published_at 并写 center.app.publish 审计。未配置 CENTER_PUBLISH_DIR 返回 503 E_CENTER_PUBLISH_UNCONFIGURED；无本地登记返回 404。",
		Tags:        []string{"admin", "center"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, svc.publishApp)

	// hive-cli:ignore: 应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-center-icon-upload",
		Method:      http.MethodPost,
		Path:        "/api/admin/center/icons/{key}",
		// No MaxBodyBytes/BodyReadTimeout: the body is read once by
		// centerIconUploadMiddleware (8 MiB hard limit, 60s read deadline)
		// with success/errors written as typed Hive errors. Attach the
		// OpenAPI requestBody right below for documentation.
		Middlewares: huma.Middlewares{svc.centerIconUploadMiddleware},
		Summary:     "上传应用图标母图（管理员）",
		Description: "原始二进制 8-bit PNG（Content-Type: image/png；非隔行；正方形 512..1536 px，≤8 MiB；60 秒读超时）。服务端先校验会话/频率/Content-Type 并占住容量 1 的图标管线，再读取请求体一次（≤8 MiB），按行流式解码（>1024px 母图解码时即盒式滤波到 1024 基图，16-bit 与隔行 PNG 直接拒绝），派生 16/32/64/128/256/512/1024 七档 PNG 并计算 Hive 命名空间图标集哈希，保存母图与 128px 预览到 Hive DB 并写 center.icon.update 审计。非法图/尺寸/16-bit/隔行/Content-Type 400 E_VALIDATION；超限 413 E_CENTER_ICON_TOO_LARGE；读超时 408 E_CENTER_ICON_TIMEOUT；管线占用中或频率超限 429 E_RATE_LIMITED；不直接改 center 静态站（发布走 POST .../publish）。",
		Tags:        []string{"admin", "center"},
		Errors:      []int{400, 401, 403, 408, 413, 429, 500, 503},
	}, svc.uploadIcon)
	// The input struct has no RawBody (body travels in the request context),
	// so huma cannot derive the requestBody; attach it for the contract.
	if item := humaAPI.OpenAPI().Paths["/api/admin/center/icons/{key}"]; item != nil && item.Post != nil {
		item.Post.RequestBody = &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"image/png": {
					Schema: &huma.Schema{Type: "string", Format: "binary"},
				},
			},
		}
	}

	// hive-cli:ignore: 应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-center-icon-publish",
		Method:      http.MethodPost,
		Path:        "/api/admin/center/icons/{key}/publish",
		Summary:     "发布应用图标到应用中心（管理员）",
		Description: "从 Hive 登记的母图重新派生七档阶梯，写入 CENTER_PUBLISH_DIR 的 icons/<key>/<size>.png 与 icons/<sha256>/<size>.png，并合并 icons/index.json（已存在但不可解析的 index 按 fail-closed 拒绝覆盖；中心 CI 已生成图标的 key 拒绝覆盖）；回写 published_at/published_sha256 并写 center.icon.publish 审计。未配置 CENTER_PUBLISH_DIR 返回 503 E_CENTER_PUBLISH_UNCONFIGURED；未登记图标返回 404；中心 CI 已生成图标 409 E_CENTER_ICON_OWNED_BY_CI；管线占用中 429 E_RATE_LIMITED。",
		Tags:        []string{"admin", "center"},
		Errors:      []int{400, 401, 403, 404, 409, 429, 500, 503},
	}, svc.publishIcon)

	// hive-cli:ignore: 应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-center-icon-preview",
		Method:      http.MethodGet,
		Path:        "/api/admin/center/icons/{key}/preview",
		Summary:     "读取本地图标预览（管理员）",
		Description: "读取 Hive 本地登记的 128px 预览 PNG（image/png，no-store，nosniff）；未登记返回 404 E_NOT_FOUND。仅管理员浏览器会话可读，机器凭据 403。",
		Tags:        []string{"admin", "center"},
		Errors:      []int{401, 403, 404, 500, 503},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "图标预览 PNG 字节流",
				Content: map[string]*huma.MediaType{
					"image/png": {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
				},
			},
		},
	}, svc.getIconPreview)
}

// ---------------------------------------------------------------------------
// listing
// ---------------------------------------------------------------------------

func (s *centerAPI) centerUnconfigured() error {
	apiErr := apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured, "应用中心地址尚未配置").
		WithHint("缺少配置：CENTER_ORIGIN").
		WithAction("请在部署环境配置 CENTER_ORIGIN 后重试")
	return withNoStore(apiErr)
}

func (s *centerAPI) fetchCenter(ctx context.Context) (manifest *center.Manifest, iconIndex *center.IconIndex, degraded []string) {
	if s.client == nil {
		return nil, nil, []string{}
	}
	s.cacheMu.Lock()
	if !s.cacheAt.IsZero() && time.Since(s.cacheAt) < centerFetchCacheTTL {
		m, idx := s.cacheManifest, s.cacheIcons
		s.cacheMu.Unlock()
		return m, idx, []string{}
	}
	s.cacheMu.Unlock()

	degraded = []string{}
	if m, err := s.client.Manifest(ctx); err != nil {
		s.api.logger.Warn("center manifest read failed", "kind", err.Kind, "status", err.StatusCode, "summary", err.Summary)
		degraded = append(degraded, "manifest")
	} else {
		manifest = m
	}
	if idx, err := s.client.Icons(ctx); err != nil {
		s.api.logger.Warn("center icon index read failed", "kind", err.Kind, "status", err.StatusCode, "summary", err.Summary)
		degraded = append(degraded, "icons")
	} else {
		iconIndex = idx
	}
	if len(degraded) == 0 {
		// Only memoise complete reads: a degraded read is retried on the next
		// request so recovery is immediate.
		s.cacheMu.Lock()
		s.cacheAt = time.Now()
		s.cacheManifest = manifest
		s.cacheIcons = iconIndex
		s.cacheDegraded = nil
		s.cacheMu.Unlock()
	}
	return manifest, iconIndex, degraded
}

// invalidateCenterCache clears the short-TTL memo after a write (publish) so
// the next read sees the fresh upstream state.
func (s *centerAPI) invalidateCenterCache() {
	s.cacheMu.Lock()
	s.cacheAt = time.Time{}
	s.cacheMu.Unlock()
}

func (s *centerAPI) listApps(ctx context.Context, _ *struct{}) (*centerAppsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if s.client == nil {
		return nil, s.centerUnconfigured()
	}
	manifest, iconIndex, degraded := s.fetchCenter(ctx)
	localApps, err := s.api.queries.ListCenterApps(ctx)
	if err != nil {
		return nil, internalError(s.api.logger, "list center apps", err)
	}
	localIcons, err := s.api.queries.ListCenterIcons(ctx)
	if err != nil {
		return nil, internalError(s.api.logger, "list center icons", err)
	}

	manifestApps := map[string]center.ManifestApp{}
	if manifest != nil {
		for _, app := range manifest.Apps {
			manifestApps[app.ID] = app
		}
	}
	iconEntries := map[string]center.IconEntry{}
	if iconIndex != nil {
		iconEntries = iconIndex.Apps
	}
	localAppMap := map[string]sqlcgen.CenterApp{}
	for _, row := range localApps {
		localAppMap[row.Key] = row
	}
	localIconMap := map[string]sqlcgen.ListCenterIconsRow{}
	for _, row := range localIcons {
		localIconMap[row.Key] = row
	}

	keys := map[string]bool{}
	for key := range manifestApps {
		keys[key] = true
	}
	for key := range localAppMap {
		keys[key] = true
	}
	for key := range iconEntries {
		keys[key] = true
	}
	for key := range localIconMap {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)

	items := make([]centerAppDTO, 0, len(ordered))
	for _, key := range ordered {
		dto := centerAppDTO{Key: key, PublisherID: "fde2e", Kind: "app", Keywords: []string{}, IconSizes: []int{}, PublishState: "none"}
		if app, ok := manifestApps[key]; ok {
			dto.InCenter = true
			dto.Name = app.Name
			dto.Summary = app.Summary
			dto.Description = app.Description
			dto.Category = app.Category
			if app.Kind != "" {
				dto.Kind = app.Kind
			}
			if app.PublisherID != "" {
				dto.PublisherID = app.PublisherID
			}
			dto.Keywords = nonNilStrings(app.Keywords)
			dto.Availability = app.Availability
			if app.LatestVersion != nil {
				dto.LatestVersion = app.LatestVersion.Version
			}
		}
		if entry, ok := iconEntries[key]; ok {
			dto.InIconLibrary = true
			dto.IconOwnedByCI = entry.Namespace == ""
			if dto.Name == "" {
				dto.Name = entry.Name
			}
			dto.IconSha256 = entry.Sha256
			dto.IconMaster = entry.MasterSha256
			dto.IconSizes = nonNilIntList(entry.Sizes)
		}
		if row, ok := localAppMap[key]; ok {
			dto.HasLocal = true
			dto.Name = row.Name
			dto.Summary = row.Summary
			dto.Description = row.Description
			dto.Category = row.Category
			dto.Kind = row.Kind
			dto.PublisherID = row.PublisherID
			dto.Keywords = nonNilStrings(row.Keywords)
			updatedAt := row.UpdatedAt.Time
			dto.LocalUpdatedAt = &updatedAt
			dto.LocalUpdatedBy = row.UpdatedBy
			var publishedAt *string
			if row.PublishedAt.Valid {
				formatted := row.PublishedAt.Time.UTC().Format(time.RFC3339)
				publishedAt = &formatted
				dto.LocalPublished = publishedAt
			}
			dto.PublishState = centerPublishState(true, updatedAt, row.PublishedAt, "", "")
			dto.Local = centerLocalAppFromRow(row)
		}
		items = append(items, dto)
	}

	resp := centerAppsResponse{
		Items:             items,
		Degraded:          degraded,
		CenterOrigin:      s.client.Origin(),
		PublishConfigured: s.publisher.Usable(),
	}
	if manifest != nil {
		resp.Revision = manifest.Revision
		resp.GeneratedAt = manifest.GeneratedAt
	}
	return &centerAppsOutput{CacheControl: "no-store", Body: resp}, nil
}

func (s *centerAPI) listIcons(ctx context.Context, _ *struct{}) (*centerIconsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if s.client == nil {
		return nil, s.centerUnconfigured()
	}
	_, iconIndex, degraded := s.fetchCenter(ctx)
	localIcons, err := s.api.queries.ListCenterIcons(ctx)
	if err != nil {
		return nil, internalError(s.api.logger, "list center icons", err)
	}
	centerEntries := map[string]center.IconEntry{}
	if iconIndex != nil {
		centerEntries = iconIndex.Apps
	}
	localMap := map[string]sqlcgen.ListCenterIconsRow{}
	for _, row := range localIcons {
		localMap[row.Key] = row
	}
	keys := map[string]bool{}
	for key := range centerEntries {
		keys[key] = true
	}
	for key := range localMap {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)

	items := make([]centerIconDTO, 0, len(ordered))
	for _, key := range ordered {
		dto := centerIconDTO{Key: key, Sizes: []int{}, PublishState: "none"}
		if entry, ok := centerEntries[key]; ok {
			dto.InCenter = true
			dto.IconOwnedByCI = entry.Namespace == ""
			dto.Name = entry.Name
			dto.Sha256 = entry.Sha256
			dto.MasterSha = entry.MasterSha256
			dto.Sizes = nonNilIntList(entry.Sizes)
		}
		if row, ok := localMap[key]; ok {
			dto.HasLocal = true
			dto.Name = row.Name
			dto.LocalSha256 = row.IconSha256
			dto.LocalMaster = row.MasterSha256
			dto.Width = int(row.Width)
			dto.Height = int(row.Height)
			dto.Sizes = nonNilInts(row.Sizes)
			updatedAt := row.UpdatedAt.Time
			dto.UpdatedAt = &updatedAt
			dto.UpdatedBy = row.UpdatedBy
			if row.PublishedAt.Valid {
				formatted := row.PublishedAt.Time.UTC().Format(time.RFC3339)
				dto.PublishedAt = &formatted
			}
			publishedSha := ""
			if row.PublishedSha256 != nil {
				publishedSha = *row.PublishedSha256
			}
			dto.PublishState = centerPublishState(true, updatedAt, row.PublishedAt, row.IconSha256, publishedSha)
			dto.PreviewURL = "/api/admin/center/icons/" + key + "/preview"
		}
		items = append(items, dto)
	}
	return &centerIconsOutput{CacheControl: "no-store", Body: centerIconsResponse{
		Items:             items,
		Degraded:          degraded,
		CenterOrigin:      s.client.Origin(),
		PublishConfigured: s.publisher.Usable(),
	}}, nil
}

func centerPublishState(hasLocal bool, updatedAt time.Time, publishedAt pgtype.Timestamptz, currentSha, publishedSha string) string {
	if !hasLocal {
		return "none"
	}
	if !publishedAt.Valid {
		return "unpublished"
	}
	if publishedSha != "" && currentSha != "" && publishedSha != currentSha {
		return "stale"
	}
	if updatedAt.After(publishedAt.Time) {
		return "stale"
	}
	return "published"
}

func centerLocalAppFromRow(row sqlcgen.CenterApp) *centerLocalAppDTO {
	dto := &centerLocalAppDTO{
		Key:         row.Key,
		Name:        row.Name,
		Summary:     row.Summary,
		Description: row.Description,
		Category:    row.Category,
		Kind:        row.Kind,
		PublisherID: row.PublisherID,
		Keywords:    nonNilStrings(row.Keywords),
		UpdatedBy:   row.UpdatedBy,
		UpdatedAt:   row.UpdatedAt.Time,
	}
	if row.PublishedAt.Valid {
		formatted := row.PublishedAt.Time.UTC().Format(time.RFC3339)
		dto.PublishedAt = &formatted
	}
	return dto
}

func nonNilInts(in []int32) []int {
	out := make([]int, 0, len(in))
	for _, v := range in {
		out = append(out, int(v))
	}
	return out
}

func nonNilIntList(in []int) []int {
	if len(in) == 0 {
		return []int{}
	}
	return append([]int(nil), in...)
}

// ---------------------------------------------------------------------------
// app public info: edit + publish
// ---------------------------------------------------------------------------

func (s *centerAPI) putApp(ctx context.Context, in *centerAppUpsertInput) (*centerAppUpsertOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if vErr := center.ValidateAppKey(in.Key); vErr != nil {
		return nil, centerValidationError(&center.ValidationError{Field: "key", Message: vErr.Message})
	}
	info := center.PublicInfo{
		Key:         in.Key,
		Name:        in.Body.Name,
		Summary:     in.Body.Summary,
		Description: in.Body.Description,
		Category:    in.Body.Category,
		Kind:        in.Body.Kind,
		PublisherID: in.Body.PublisherID,
		Keywords:    in.Body.Keywords,
	}
	if vErr := center.ValidatePublicInfo(&info); vErr != nil {
		return nil, centerValidationError(vErr)
	}
	meta := requestMetaFrom(ctx)
	var saved sqlcgen.CenterApp
	txErr := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, upsertErr := q.UpsertCenterApp(ctx, sqlcgen.UpsertCenterAppParams{
			Key:         info.Key,
			Name:        info.Name,
			Summary:     info.Summary,
			Description: info.Description,
			Category:    info.Category,
			Keywords:    info.Keywords,
			Kind:        info.Kind,
			PublisherID: info.PublisherID,
			UpdatedBy:   snap.Account.Username,
		})
		if upsertErr != nil {
			return upsertErr
		}
		saved = row
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "center.app.update",
			TargetKind: "center_app",
			TargetID:   &info.Key,
			Summary:    audit.Summary("center.app.update", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"appKey":   info.Key,
				"name":     info.Name,
				"category": info.Category,
				"kind":     info.Kind,
			},
		})
	})
	if txErr != nil {
		var errAPI *apierr.Error
		if errors.As(txErr, &errAPI) {
			return nil, errAPI
		}
		return nil, internalError(s.api.logger, "save center app", txErr)
	}
	out := &centerAppUpsertOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.App = *centerLocalAppFromRow(saved)
	return out, nil
}

func (s *centerAPI) publishApp(ctx context.Context, in *centerAppPublishInput) (*centerAppPublishOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if vErr := center.ValidateAppKey(in.Key); vErr != nil {
		return nil, centerValidationError(vErr)
	}
	if !s.publisher.Configured() {
		return nil, s.publishUnconfigured()
	}
	if apiErr, wait := s.centerRateLimit(ctx, s.api.centerPublishLimiter, "发布应用中心内容"); apiErr != nil {
		return nil, huma.ErrorWithHeaders(withNoStore(apiErr), http.Header{"Retry-After": {strconv.Itoa(int(wait.Seconds()))}})
	}
	row, err := s.api.queries.GetCenterApp(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该应用尚未在 Hive 登记公开信息").
			WithHint("请先在应用中心管理页保存公开信息再发布").
			WithAction("保存公开信息后重试发布")
	}
	if err != nil {
		return nil, internalError(s.api.logger, "load center app", err)
	}
	doc := center.PublicAppDocument{
		Version:     1,
		Key:         row.Key,
		Name:        row.Name,
		Summary:     row.Summary,
		Description: row.Description,
		Category:    row.Category,
		Kind:        row.Kind,
		PublisherID: row.PublisherID,
		Keywords:    nonNilStrings(row.Keywords),
		UpdatedAt:   row.UpdatedAt.Time.UTC(),
	}
	// Order: write the static bundle first, then the DB tx (published_at +
	// audit). The bundle is idempotent and carries the same registry row, so a
	// failed audit rolls the tx back without a "published" mark; a retry
	// rewrites the same bytes.
	published, pubErr := s.publisher.PublishApp(doc)
	if pubErr != nil {
		return nil, s.publishFailure(ctx, "publish center app", pubErr)
	}
	meta := requestMetaFrom(ctx)
	txErr := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if err := q.SetCenterAppsPublished(ctx, []string{row.Key}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "center.app.publish",
			TargetKind: "center_app",
			TargetID:   &row.Key,
			Summary:    audit.Summary("center.app.publish", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"appKey":      row.Key,
				"publishPath": published.Path,
				"bytes":       published.Bytes,
			},
		})
	})
	if txErr != nil {
		var errAPI *apierr.Error
		if errors.As(txErr, &errAPI) {
			return nil, errAPI
		}
		return nil, internalError(s.api.logger, "record center app publish", txErr)
	}
	s.invalidateCenterCache()
	out := &centerAppPublishOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.Key = row.Key
	out.Body.PublishPath = published.Path
	out.Body.Bytes = published.Bytes
	out.Body.PublishedAt = published.UpdatedAt
	return out, nil
}

type centerAppPublishInput struct {
	Key string `path:"key" doc:"应用标识（slug）"`
}

// ---------------------------------------------------------------------------
// icons: upload + publish + preview
// ---------------------------------------------------------------------------

func (s *centerAPI) uploadIcon(ctx context.Context, in *centerIconUploadInput) (*centerIconUploadOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if vErr := center.ValidateAppKey(in.Key); vErr != nil {
		return nil, centerValidationError(vErr)
	}
	body, ok := centerIconBodyFromContext(ctx)
	if !ok {
		return nil, internalError(s.api.logger, "center icon body missing from middleware", errors.New("upload body not in context"))
	}
	if body.size > center.MaxIconBytes {
		return nil, centerIconTooLarge()
	}
	// Rate budget and the capacity-1 gate are both enforced once by
	// centerIconUploadMiddleware (rate before reading the body; gate held
	// across the read and this handler, released when the middleware returns).
	if s.processHook != nil {
		if hookErr := s.processHook(ctx); hookErr != nil {
			return nil, internalError(s.api.logger, "center icon process hook", hookErr)
		}
	}
	var generated *center.GeneratedIcon
	var genErr error
	withLowGC(func() {
		generated, genErr = center.ProcessIconFile(body.path, map[int]bool{128: true})
	})
	if genErr != nil {
		return nil, centerIconProcessError(genErr)
	}
	name, nameErr := s.resolveIconName(ctx, in.Key, in.Name)
	if nameErr != nil {
		return nil, nameErr
	}
	if vErr := center.ValidateIconName(name); vErr != nil {
		return nil, centerValidationError(vErr)
	}
	preview := generated.Sizes[128]
	if len(preview) == 0 {
		return nil, internalError(s.api.logger, "center icon preview missing", errors.New("no 128px variant"))
	}
	// ProcessIconFile retained only the 128px preview; the full ladder is
	// re-derived at publish time. Upload leaves encode/decode garbage plus
	// freed pages; reclaim both before the chunked DB write and return cached
	// pages to the OS (see reclaimMemory).
	reclaimMemory()
	meta := requestMetaFrom(ctx)
	var saved sqlcgen.UpsertCenterIconMetaRow
	txErr := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, streamErr := writeSpooledCenterIconMaster(ctx, q, in.Key, body.path, sqlcgen.UpsertCenterIconMetaParams{
			Key:          in.Key,
			Name:         name,
			PreviewPng:   preview,
			MasterSha256: generated.MasterSha256,
			IconSha256:   generated.IconSha256,
			Width:        int32(generated.Width),
			Height:       int32(generated.Height),
			UpdatedBy:    snap.Account.Username,
		})
		if streamErr != nil {
			return streamErr
		}
		saved = row
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "center.icon.update",
			TargetKind: "center_icon",
			TargetID:   &in.Key,
			Summary:    audit.Summary("center.icon.update", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"appKey":       in.Key,
				"name":         name,
				"masterSha256": generated.MasterSha256,
				"iconSha256":   generated.IconSha256,
				"bytes":        int(body.size),
				"pixelWidth":   generated.Width,
				"pixelHeight":  generated.Height,
			},
		})
	})
	if txErr != nil {
		var errAPI *apierr.Error
		if errors.As(txErr, &errAPI) {
			return nil, errAPI
		}
		return nil, internalError(s.api.logger, "save center icon", txErr)
	}
	// Hand freed pages back to the OS before the response, so a follow-up
	// publish in the same process starts from a low RSS baseline.
	reclaimMemory()
	dto := centerIconDTOFromRow(saved.Key, saved.Name, saved.IconSha256, saved.MasterSha256,
		int(saved.Width), int(saved.Height), saved.Sizes, saved.UpdatedBy, saved.UpdatedAt.Time, saved.PublishedAt, saved.PublishedSha256)
	dto.PreviewURL = "/api/admin/center/icons/" + saved.Key + "/preview"
	out := &centerIconUploadOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.Key = saved.Key
	out.Body.Icon = dto
	return out, nil
}

func (s *centerAPI) publishIcon(ctx context.Context, in *centerIconPublishInput) (*centerAppPublishOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if vErr := center.ValidateAppKey(in.Key); vErr != nil {
		return nil, centerValidationError(vErr)
	}
	if !s.publisher.Configured() {
		return nil, s.publishUnconfigured()
	}
	if apiErr, wait := s.centerRateLimit(ctx, s.api.centerPublishLimiter, "发布应用中心内容"); apiErr != nil {
		return nil, huma.ErrorWithHeaders(withNoStore(apiErr), http.Header{"Retry-After": {strconv.Itoa(int(wait.Seconds()))}})
	}
	row, err := s.api.queries.GetCenterIconMeta(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该应用尚未在 Hive 登记图标").
			WithHint("请先在应用中心管理页上传图标母图再发布").
			WithAction("上传图标后重试发布")
	}
	if err != nil {
		return nil, internalError(s.api.logger, "load center icon", err)
	}
	// Stream the master straight out of Postgres in 1 MiB SQL chunks into the
	// publisher (which spools it to a file and decodes row by row): neither
	// the 8 MiB master slice nor pgx's pooled multi-MiB DataRow buffer is ever
	// held in memory, so a publish right after an upload in the same process
	// stays inside the 48 MiB container.
	masterLen, lenErr := s.api.queries.GetCenterIconMasterLength(ctx, in.Key)
	if lenErr != nil {
		return nil, internalError(s.api.logger, "load center icon master length", lenErr)
	}
	if masterLen <= 0 || masterLen > int64(center.MaxIconBytes) {
		return nil, internalError(s.api.logger, "center icon master length out of range", errors.New("master length out of range"))
	}
	masterReader := &centerIconMasterReader{ctx: ctx, svc: s, key: in.Key, total: masterLen}
	// Refuse before running the expensive pipeline: if center already has a CI-
	// generated icon for this key (icons/index.json or catalog manifest), Hive
	// must not overwrite it (different hash namespace; update apps-catalog).
	if apiErr := s.ensureIconNotCIFlag(ctx, row.Key); apiErr != nil {
		return nil, apiErr
	}
	// The previous request (typically the upload right before this publish in
	// the admin console) left decode/encode garbage on the heap and freed
	// pages mapped in the 48 MiB container; reclaim both before the heavy
	// derivation and DB read so consecutive same-process operations do not
	// accumulate.
	reclaimMemory()
	// Capacity-1 gate around the streaming derivation (memory protection; see upload).
	release, gateErr := s.acquireIconGate(ctx)
	if gateErr != nil {
		return nil, gateErr
	}
	// Deferred release: a panic inside the streaming publish must not leave the
	// capacity-1 gate permanently held.
	defer release()
	if s.processHook != nil {
		_ = s.processHook(ctx)
	}
	// PublishIconReader decodes the master straight into the ≤1024 base and
	// streams each ladder step to its temp file while feeding the IconSet
	// hash: the seven PNG byte slices are never held in memory.
	var published *center.PublishedApp
	var iconSha, masterSha string
	var pubErr error
	withLowGC(func() {
		published, iconSha, masterSha, pubErr = s.publisher.PublishIconReader(row.Key, row.Name, masterReader, masterLen)
	})
	if pubErr != nil {
		return nil, s.publishFailure(ctx, "publish center icon", pubErr)
	}
	reclaimMemory()
	meta := requestMetaFrom(ctx)
	txErr := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if iconSha != row.IconSha256 || masterSha != row.MasterSha256 {
			// Heal path: the master and hash were persisted together, so a
			// mismatch means the derivation changed (code upgrade). Rewrite
			// only the derived columns (hashes/preview/name/dimensions); the
			// master bytes are untouched, so nothing re-reads or copies the
			// ≤8 MiB bytea. Same tx as audit so no partial state survives.
			if _, updErr := q.UpdateCenterIconDerived(ctx, sqlcgen.UpdateCenterIconDerivedParams{
				Key: row.Key, Name: row.Name, PreviewPng: row.PreviewPng,
				MasterSha256: masterSha, IconSha256: iconSha,
				Width: row.Width, Height: row.Height, UpdatedBy: snap.Account.Username,
			}); updErr != nil {
				return updErr
			}
		}
		if _, err := q.SetCenterIconPublished(ctx, sqlcgen.SetCenterIconPublishedParams{
			IconSha256: iconSha, Key: row.Key,
		}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "center.icon.publish",
			TargetKind: "center_icon",
			TargetID:   &row.Key,
			Summary:    audit.Summary("center.icon.publish", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"appKey":       row.Key,
				"iconSha256":   iconSha,
				"masterSha256": masterSha,
				"bytes":        published.Bytes,
				"publishPath":  published.Path,
				"healed":       iconSha != row.IconSha256,
			},
		})
	})
	if txErr != nil {
		var errAPI *apierr.Error
		if errors.As(txErr, &errAPI) {
			return nil, errAPI
		}
		return nil, internalError(s.api.logger, "record center icon publish", txErr)
	}
	s.invalidateCenterCache()
	out := &centerAppPublishOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.Key = row.Key
	out.Body.PublishPath = published.Path
	out.Body.Bytes = published.Bytes
	out.Body.PublishedAt = published.UpdatedAt
	return out, nil
}

// ensureIconNotCIFlag checks center's icon index (and manifest) for a CI-
// generated icon entry for key; a CI key must be updated in the main repo
// apps-catalog, not overwritten by Hive. When center is unreachable the check
// is skipped (the publish adapter itself refuses any index entry without the
// Hive namespace, so the write path is still safe).
func (s *centerAPI) ensureIconNotCIFlag(ctx context.Context, key string) error {
	if _, iconIndex, _ := s.fetchCenter(ctx); iconIndex != nil {
		if entry, ok := iconIndex.Apps[key]; ok && entry.Namespace == "" {
			return centerIconOwnedByCIError(key)
		}
	}
	return nil
}

func (s *centerAPI) getIconPreview(ctx context.Context, in *centerIconPreviewInput) (*huma.StreamResponse, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	notFound := apierr.New(http.StatusNotFound, apierr.CodeNotFound, "图标预览不存在")
	if vErr := center.ValidateAppKey(in.Key); vErr != nil {
		return nil, notFound
	}
	preview, err := s.api.queries.GetCenterIconPreview(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound
	}
	if err != nil {
		return nil, internalError(s.api.logger, "load center icon preview", err)
	}
	if len(preview) == 0 {
		return nil, notFound
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", "image/png")
		hctx.SetHeader("Cache-Control", "no-store")
		hctx.SetHeader("X-Content-Type-Options", "nosniff")
		hctx.SetStatus(http.StatusOK)
		_, _ = hctx.BodyWriter().Write(preview)
	}}, nil
}

// resolveIconName picks the icon display name: explicit query > local app row >
// local icon row > center app name > center icon name > key.
func (s *centerAPI) resolveIconName(ctx context.Context, key, explicit string) (string, error) {
	if name := strings.TrimSpace(explicit); name != "" {
		return name, nil
	}
	if row, err := s.api.queries.GetCenterApp(ctx, key); err == nil && strings.TrimSpace(row.Name) != "" {
		return row.Name, nil
	}
	if row, err := s.api.queries.GetCenterIconMeta(ctx, key); err == nil && strings.TrimSpace(row.Name) != "" {
		return row.Name, nil
	}
	if manifest, mErr := s.client.Manifest(ctx); mErr == nil {
		for _, app := range manifest.Apps {
			if app.ID == key && strings.TrimSpace(app.Name) != "" {
				return app.Name, nil
			}
		}
	}
	if iconIndex, iErr := s.client.Icons(ctx); iErr == nil {
		if entry, ok := iconIndex.Apps[key]; ok && strings.TrimSpace(entry.Name) != "" {
			return entry.Name, nil
		}
	}
	return key, nil
}

func centerIconDTOFromRow(key, name, sha, masterSha string, width, height int, sizes []int32, updatedBy string, updatedAt time.Time, publishedAt pgtype.Timestamptz, publishedSha *string) centerIconDTO {
	dto := centerIconDTO{
		Key:         key,
		Name:        name,
		Sizes:       nonNilInts(sizes),
		HasLocal:    true,
		LocalSha256: sha,
		LocalMaster: masterSha,
		Width:       width,
		Height:      height,
		UpdatedAt:   &updatedAt,
		UpdatedBy:   updatedBy,
	}
	if publishedAt.Valid {
		formatted := publishedAt.Time.UTC().Format(time.RFC3339)
		dto.PublishedAt = &formatted
	}
	pubSha := ""
	if publishedSha != nil {
		pubSha = *publishedSha
	}
	dto.PublishState = centerPublishState(true, updatedAt, publishedAt, sha, pubSha)
	return dto
}

// centerIconMasterReader streams center_icons.master_png in 1 MiB SQL chunks
// as an io.Reader. Each chunk is fetched by the next Read call (bounded
// lookahead), so the ≤8 MiB master never exists as a single slice in memory.
type centerIconMasterReader struct {
	ctx   context.Context
	svc   *centerAPI
	key   string
	total int64
	off   int64
	buf   []byte
	eof   bool
}

func (r *centerIconMasterReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.eof || r.off >= r.total {
			r.eof = true
			return 0, io.EOF
		}
		n := int64(centerIconMasterChunkBytes)
		if rem := r.total - r.off; rem < n {
			n = rem
		}
		chunk, err := r.svc.api.queries.GetCenterIconMasterChunk(r.ctx, sqlcgen.GetCenterIconMasterChunkParams{
			Start: int32(r.off), Length: int32(n), Key: r.key,
		})
		if err != nil {
			return 0, err
		}
		if int64(len(chunk)) != n {
			return 0, errors.New("center icon master chunk size mismatch")
		}
		r.buf = chunk
		r.off += n
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

// withLowGC runs fn with a tighter GC target (GOGC=20 instead of the process
// default 50) and restores the previous value afterwards. The icon pipeline
// is short and allocation-heavy (decode base + encode buffers + PNG row
// temporaries); at GOGC=50 the heap goal grows to ~1.5× live and pushes the
// 48 MiB container's cgroup anon close to the limit. A temporary lower target
// keeps heap ~1.2× live during the heavy call only, without changing global
// state permanently.
func withLowGC(fn func()) {
	prev := debug.SetGCPercent(20)
	defer debug.SetGCPercent(prev)
	fn()
}

// reclaimMemory returns freed heap pages to the OS right away. The api
// container runs with a 48 MiB cap and Go's scavenger otherwise returns pages
// lazily, so two heavy operations in the same process (upload then publish)
// could stack on retained-but-free pages. debug.FreeOSMemory runs a GC and an
// immediate scavenge.
func reclaimMemory() {
	runtime.GC()
	debug.FreeOSMemory()
}

// centerIconMasterChunkBytes bounds each bytea query parameter when writing the
// uploaded master: a single ≤8 MiB parameter makes pgx's cached extended-query
// buffer grow to 16 MiB, which pushes a worst-case upload over the 48 MiB api
// container cap. Appending 1 MiB chunks keeps each parameter allocation small.
const centerIconMasterChunkBytes = 1 << 20

// writeSpooledCenterIconMaster writes the spooled upload file into the
// center_icons row in 1 MiB chunks, reading one chunk at a time: no chunk
// list or full master is held in memory. The first chunk goes through
// UpsertCenterIconMeta (which must be non-empty for the octet_length CHECK),
// the rest are appended in order by AppendCenterIconMaster.
func writeSpooledCenterIconMaster(ctx context.Context, q *sqlcgen.Queries, key, path string, params sqlcgen.UpsertCenterIconMetaParams) (sqlcgen.UpsertCenterIconMetaRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return sqlcgen.UpsertCenterIconMetaRow{}, err
	}
	defer f.Close()
	buf := make([]byte, centerIconMasterChunkBytes)
	n, readErr := io.ReadFull(f, buf)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return sqlcgen.UpsertCenterIconMetaRow{}, readErr
	}
	if n == 0 {
		return sqlcgen.UpsertCenterIconMetaRow{}, errors.New("center icon master is empty")
	}
	params.MasterChunk = buf[:n]
	row, err := q.UpsertCenterIconMeta(ctx, params)
	if err != nil {
		return sqlcgen.UpsertCenterIconMetaRow{}, err
	}
	for {
		n, readErr = io.ReadFull(f, buf)
		if readErr == io.EOF {
			break
		}
		if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			return sqlcgen.UpsertCenterIconMetaRow{}, readErr
		}
		if n > 0 {
			if err := q.AppendCenterIconMaster(ctx, sqlcgen.AppendCenterIconMasterParams{Key: key, Chunk: buf[:n]}); err != nil {
				return sqlcgen.UpsertCenterIconMetaRow{}, err
			}
		}
		if errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}
	}
	return row, nil
}

// ---------------------------------------------------------------------------
// error helpers
// ---------------------------------------------------------------------------

func centerValidationError(vErr *center.ValidationError) error {
	loc := "body." + vErr.Field
	if vErr.Field == "key" || vErr.Field == "path" {
		loc = "path.key"
	}
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, vErr.Message).
		WithDetails(apierr.Detail{Message: vErr.Message, Location: loc})
}

func centerIconTooLargeError() *apierr.Error {
	return apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeCenterIconTooLarge, "图标母图超过 8 MiB").
		WithHint("母图须为正方形 512..1536 px 的 PNG，且不超过 8 MiB").
		WithAction("请压缩或缩小母图后重新上传")
}

func centerIconTooLarge() error { return centerIconTooLargeError() }

func centerIconTimeoutError() *apierr.Error {
	return apierr.New(http.StatusRequestTimeout, apierr.CodeCenterIconTimeout, "读取上传内容超时").
		WithHint("上传体读取超过 60 秒；请检查网络后重试").
		WithAction("请重试上传")
}

func centerIconProcessError(err error) error {
	switch {
	case errors.Is(err, center.ErrIconEmpty):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "上传内容为空").
			WithHint("请选择正方形 512..1536 px 的 PNG 母图")
	case errors.Is(err, center.ErrIconTooLarge):
		return centerIconTooLarge()
	case errors.Is(err, center.ErrIconDimensions):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "图标尺寸不符合要求").
			WithHint("母图须为正方形，宽高 512..1536 px").
			WithAction("请上传 1024×1024 的 PNG 母图")
	case errors.Is(err, center.ErrIconBitDepth):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "图标母图须为 8-bit PNG").
			WithHint("16-bit PNG 解码后单缓冲即超过服务内存预算；请导出 8-bit（RGB/RGBA）PNG").
			WithAction("请在图像工具中导出 8-bit PNG 母图后重试")
	case errors.Is(err, center.ErrIconNotPNG):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "无法识别的 PNG 图片").
			WithHint("仅支持有效的 8-bit PNG 文件；内容损坏或不是 PNG").
			WithAction("请重新导出 PNG 后上传")
	default:
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "图标处理失败").
			WithHint("母图无法被解析为有效 PNG")
	}
}

func (s *centerAPI) publishUnconfigured() error {
	apiErr := apierr.New(http.StatusServiceUnavailable, apierr.CodeCenterPublishUnconfigured, "应用中心发布目录尚未配置").
		WithHint("部署侧未挂载 CENTER_PUBLISH_DIR（或未设为已存在的绝对路径目录）").
		WithAction("登记信息已保存在 Hive；请联系运维挂载中心静态根目录后发布")
	return withNoStore(apiErr)
}

func (s *centerAPI) publishFailure(ctx context.Context, op string, err error) error {
	switch {
	case errors.Is(err, center.ErrIconOwnedByCI):
		return centerIconOwnedByCIError("")
	case errors.Is(err, center.ErrCorruptPublishState):
		s.api.logger.Error("center publish state corrupt", "op", op, "error", err, "request_id", requestMetaFrom(ctx).RequestID)
		apiErr := apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "应用中心发布目录中的索引文件损坏，已拒绝覆盖").
			WithHint("icons/index.json 存在但无法解析；为避免丢条目未做覆盖，中心线上内容未改变").
			WithAction("请联系运维检查/修复该文件后重试")
		return withNoStore(apiErr)
	}
	s.api.logger.Error("center publish failed", "op", op, "error", err, "request_id", requestMetaFrom(ctx).RequestID)
	apiErr := apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "写入应用中心静态目录失败").
		WithHint("CENTER_PUBLISH_DIR 不可写或目录结构异常；中心线上内容未改变").
		WithAction("请检查部署侧目录权限后重试；联系运维处理残留临时文件")
	return withNoStore(apiErr)
}

func centerIconOwnedByCIError(key string) error {
	msg := "该应用图标已由中心 CI 生成，请在主仓 apps-catalog 更新"
	if key != "" {
		msg = "应用「" + key + "」的图标已由中心 CI 生成，请在主仓 apps-catalog 更新"
	}
	apiErr := apierr.New(http.StatusConflict, apierr.CodeCenterIconOwnedByCI, msg).
		WithHint("中心已有该 key 的 CI 图标条目（icons/index.json）；Hive 本地图标是独立哈希命名空间，覆盖会让名称路由与哈希路由字节不同源").
		WithAction("请在主仓 apps-catalog/icons/<key>/master.png 更新母图并运行 gen-api 重新生成")
	return withNoStore(apiErr)
}
