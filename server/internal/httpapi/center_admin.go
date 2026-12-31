// 应用中心（center.fde2e.com）管理面（change feat-hive-center-management）。
//
// Hive admin console BFF over the static FDE2E 应用中心 registry:
//
//	GET  /api/admin/center/apps                   中心目录 ∪ 图标库 ∪ Hive 本地登记（合并视图）
//	GET  /api/admin/center/icons                  图标库索引 ∪ Hive 本地登记
//	PUT  /api/admin/center/apps/{key}             登记/修改应用公开信息（Hive DB）
//	POST /api/admin/center/apps/{key}/publish     发布公开信息到 center 静态根（CENTER_PUBLISH_DIR）
//	POST /api/admin/center/icons/{key}            上传图标母图（PNG 512..1024 正方形，原始二进制）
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
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/center"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

const centerMaxIconRequestBytes = center.MaxIconBytes + 1024

type centerAPI struct {
	api       *api
	client    *center.Client
	publisher *center.Publisher
}

func init() { registerAPISlice("center-admin", registerCenterAdmin) }

func registerCenterAdmin(humaAPI huma.API, a *api) {
	svc := &centerAPI{
		api:       a,
		client:    center.NewClient(a.cfg.CenterOrigin),
		publisher: center.NewPublisher(a.cfg.CenterPublishDir),
	}
	registerCenterOperations(humaAPI, svc)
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
	Key          string     `json:"key"`
	Name         string     `json:"name"`
	Sha256       string     `json:"sha256"`
	MasterSha    string     `json:"masterSha256"`
	Sizes        []int      `json:"sizes"`
	InCenter     bool       `json:"inCenter"`
	HasLocal     bool       `json:"hasLocal"`
	LocalSha256  string     `json:"localSha256"`
	LocalMaster  string     `json:"localMasterSha256"`
	Width        int        `json:"width"`
	Height       int        `json:"height"`
	UpdatedAt    *time.Time `json:"localUpdatedAt,omitempty"`
	PublishedAt  *string    `json:"localPublishedAt,omitempty"`
	UpdatedBy    string     `json:"localUpdatedBy"`
	PublishState string     `json:"publishState" enum:"none,unpublished,published,stale"`
	PreviewURL   string     `json:"previewUrl"`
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

type centerIconUploadInput struct {
	Key     string `path:"key" doc:"应用标识（slug）"`
	Name    string `query:"name" doc:"图标显示名（缺省取应用名）"`
	RawBody []byte `contentType:"image/png" doc:"PNG 母图（正方形 512..1024 px，≤8 MiB）"`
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
		OperationID:  "admin-center-icon-upload",
		Method:       http.MethodPost,
		Path:         "/api/admin/center/icons/{key}",
		MaxBodyBytes: centerMaxIconRequestBytes,
		Summary:      "上传应用图标母图（管理员）",
		Description:  "原始二进制 PNG（正方形 512..1024 px，≤8 MiB）。服务端校验 PNG 签名与尺寸，派生 16/32/64/128/256/512/1024 七档 PNG 并计算图标集哈希（主仓 gen-api 同规则），保存母图与 128px 预览到 Hive DB 并写 center.icon.update 审计。非法图/尺寸 400 E_VALIDATION；超限 413 E_VALIDATION；不直接改 center 静态站（发布走 POST .../publish）。",
		Tags:         []string{"admin", "center"},
		Errors:       []int{400, 401, 403, 413, 500, 503},
	}, svc.uploadIcon)

	// hive-cli:ignore: 应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-center-icon-publish",
		Method:      http.MethodPost,
		Path:        "/api/admin/center/icons/{key}/publish",
		Summary:     "发布应用图标到应用中心（管理员）",
		Description: "从 Hive 登记的母图重新派生七档阶梯，写入 CENTER_PUBLISH_DIR 的 icons/<key>/<size>.png 与 icons/<sha256>/<size>.png，并合并 icons/index.json；回写 published_at/published_sha256 并写 center.icon.publish 审计。未配置 CENTER_PUBLISH_DIR 返回 503 E_CENTER_PUBLISH_UNCONFIGURED；未登记图标返回 404。",
		Tags:        []string{"admin", "center"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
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
	degraded = []string{}
	if s.client == nil {
		return nil, nil, degraded
	}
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
	return manifest, iconIndex, degraded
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
		PublishConfigured: s.publisher.Configured(),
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
		PublishConfigured: s.publisher.Configured(),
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
		return nil, centerValidationError(vErr)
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
	if len(in.RawBody) > center.MaxIconBytes {
		return nil, centerIconTooLarge()
	}
	generated, genErr := center.ProcessIcon(in.RawBody)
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
	meta := requestMetaFrom(ctx)
	var saved sqlcgen.UpsertCenterIconRow
	txErr := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, upsertErr := q.UpsertCenterIcon(ctx, sqlcgen.UpsertCenterIconParams{
			Key:          in.Key,
			Name:         name,
			MasterPng:    generated.MasterPNG,
			PreviewPng:   preview,
			MasterSha256: generated.MasterSha256,
			IconSha256:   generated.IconSha256,
			Width:        int32(generated.Width),
			Height:       int32(generated.Height),
			UpdatedBy:    snap.Account.Username,
		})
		if upsertErr != nil {
			return upsertErr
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
				"bytes":        len(generated.MasterPNG),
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
	row, err := s.api.queries.GetCenterIconMaster(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该应用尚未在 Hive 登记图标").
			WithHint("请先在应用中心管理页上传图标母图再发布").
			WithAction("上传图标后重试发布")
	}
	if err != nil {
		return nil, internalError(s.api.logger, "load center icon", err)
	}
	generated, genErr := center.ProcessIcon(row.MasterPng)
	if genErr != nil {
		return nil, s.publishFailure(ctx, "regenerate center icon", genErr)
	}
	if generated.IconSha256 != row.IconSha256 {
		// Should not happen: the master and hash were persisted together. Heal
		// the row so the published state matches the bytes actually written.
		if _, updErr := s.api.queries.UpsertCenterIcon(ctx, sqlcgen.UpsertCenterIconParams{
			Key: row.Key, Name: row.Name, MasterPng: row.MasterPng, PreviewPng: row.PreviewPng,
			MasterSha256: generated.MasterSha256, IconSha256: generated.IconSha256,
			Width: int32(generated.Width), Height: int32(generated.Height), UpdatedBy: snap.Account.Username,
		}); updErr != nil {
			return nil, internalError(s.api.logger, "heal center icon hash", updErr)
		}
	}
	published, pubErr := s.publisher.PublishIcon(row.Key, row.Name, generated)
	if pubErr != nil {
		return nil, s.publishFailure(ctx, "publish center icon", pubErr)
	}
	meta := requestMetaFrom(ctx)
	txErr := db.WithTx(ctx, s.api.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.SetCenterIconPublished(ctx, sqlcgen.SetCenterIconPublishedParams{
			IconSha256: generated.IconSha256, Key: row.Key,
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
				"iconSha256":   generated.IconSha256,
				"masterSha256": generated.MasterSha256,
				"bytes":        published.Bytes,
				"publishPath":  published.Path,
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
	out := &centerAppPublishOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.Key = row.Key
	out.Body.PublishPath = published.Path
	out.Body.Bytes = published.Bytes
	out.Body.PublishedAt = published.UpdatedAt
	return out, nil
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
	if row, err := s.api.queries.GetCenterIconMaster(ctx, key); err == nil && strings.TrimSpace(row.Name) != "" {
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

// ---------------------------------------------------------------------------
// error helpers
// ---------------------------------------------------------------------------

func centerValidationError(vErr *center.ValidationError) error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, vErr.Message).
		WithDetails(apierr.Detail{Message: vErr.Message, Location: "body." + vErr.Field})
}

func centerIconTooLarge() error {
	return apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeValidation, "图标母图超过 8 MiB").
		WithHint("母图须为正方形 512..1024 px 的 PNG，且不超过 8 MiB").
		WithAction("请压缩或缩小母图后重新上传")
}

func centerIconProcessError(err error) error {
	switch {
	case errors.Is(err, center.ErrIconEmpty):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "上传内容为空").
			WithHint("请选择正方形 512..1024 px 的 PNG 母图")
	case errors.Is(err, center.ErrIconTooLarge):
		return centerIconTooLarge()
	case errors.Is(err, center.ErrIconDimensions):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "图标尺寸不符合要求").
			WithHint("母图须为正方形，宽高 512..1024 px").
			WithAction("请上传 1024×1024 的 PNG 母图")
	case errors.Is(err, center.ErrIconNotPNG):
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "无法识别的 PNG 图片").
			WithHint("仅支持有效的 PNG 文件；内容损坏或不是 PNG").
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
	s.api.logger.Error("center publish failed", "op", op, "error", err, "request_id", requestMetaFrom(ctx).RequestID)
	apiErr := apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "写入应用中心静态目录失败").
		WithHint("CENTER_PUBLISH_DIR 不可写或目录结构异常；中心线上内容未改变").
		WithAction("请检查部署侧目录权限后重试；联系运维处理残留临时文件")
	return withNoStore(apiErr)
}
