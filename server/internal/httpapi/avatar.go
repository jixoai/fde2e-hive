// 账号头像 HTTP 面（change feat-account-avatar-upload）：
//
//	PUT    /api/me/avatar                上传本人头像（原始二进制 ≤50 KiB；客户端裁剪后的 WebP/PNG/JPEG/GIF）
//	DELETE /api/me/avatar                幂等移除本人头像 + avatar.remove 审计
//	GET    /api/avatars/{accountId}/{size} 登录会话读取 64/128/256 三档 WebP（ETag/304、private 缓存）
//
// 语义：PUT 的请求体在进入 huma 前由 avatarUploadMiddleware 限长读取（>51200 字节
// 返回 413 E_AVATAR_TOO_LARGE），随后 avatar.Process 做内容嗅探、尺寸校验（宽或高
// >256 → 400）、中心裁正方形与 64/128/256 三档 WebP 派生；Upsert 与 avatar.update
// 审计同事务。PUT/DELETE 仅接受浏览器会话（机器凭据 403）并受 per-account 速率限制，
// 首登强改密门由全局 mustChangeGate 覆盖。
package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/avatar"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

const (
	// avatarMaxBodyBytes is the hard request-body limit (50 KiB).
	avatarMaxBodyBytes = avatar.MaxBytes
	// avatarReadLimit lets the middleware detect one byte over the limit.
	avatarReadLimit = avatarMaxBodyBytes + 1
	// avatarBodyReadTimeout bounds how long a client may take to send the upload
	// body; the production http.Server sets ReadHeaderTimeout only.
	avatarBodyReadTimeout = 30 * time.Second
)

// Browser-only reasons stamped onto OpenAPI as x-hive-reason. The adjacent
// `// hive-cli:ignore:` comments mirror these strings.
const (
	reasonAvatarUpload  = "账号头像是浏览器安全面：上传体是客户端遮罩裁剪后的 WebP 字节（≤50 KiB/256px），仅 accounts 浏览器会话可写，CLI 无裁剪交互与等价命令行面"
	reasonAvatarRemove  = "账号头像仅本人浏览器会话可修改且机器凭据被拒（403），CLI 不得代持网页登录态移除头像"
	reasonAvatarGet     = "头像读取是浏览器图像展示面：仅登录浏览器会话可读（机器凭据 403），返回二进制 WebP 与 ETag 缓存协商，CLI 无等价命令面"
	avatarTooLargeHint  = "头像须为 256×256 以内、不超过 51200 字节（50 KiB）"
	avatarTooLargeAct   = "请在浏览器裁剪并降低画质后重试"
	avatarUnknownImgMsg = "无法识别的图片文件"
)

func init() { registerAPISlice("avatar", registerAvatarOperations) }

// avatarNoStore is the no-store middleware for avatar responses.
var avatarNoStore = func(ctx huma.Context, next func(huma.Context)) {
	ctx.SetHeader("Cache-Control", "no-store")
	next(ctx)
}

type avatarMutationBody struct {
	OK              bool       `json:"ok" doc:"操作是否成功"`
	AvatarURL       *string    `json:"avatarUrl" nullable:"true" doc:"头像基础路径 /api/avatars/{accountId}；移除后为 null"`
	AvatarUpdatedAt *time.Time `json:"avatarUpdatedAt" nullable:"true" doc:"头像更新时间（RFC3339）；移除后为 null"`
}

type avatarMutationOutput struct {
	CacheControl string `header:"Cache-Control" doc:"本人头像写操作禁止缓存"`
	Body         avatarMutationBody
}

type avatarPutInput struct {
	// RawBody is the uploaded image payload. Runtime reads are intercepted by
	// avatarUploadMiddleware before huma buffers the body so the 50 KiB limit
	// maps to E_AVATAR_TOO_LARGE instead of the generic validation error.
	RawBody []byte `contentType:"application/octet-stream"`
}

type avatarDeleteInput struct{}

type avatarGetInput struct {
	AccountID   string `path:"accountId" doc:"账号 id（UUID）"`
	Size        string `path:"size" doc:"头像档位：64 / 128 / 256"`
	IfNoneMatch string `header:"If-None-Match" doc:"上次响应的 ETag；命中返回 304 无正文"`
}

func registerAvatarOperations(humaAPI huma.API, a *api) {
	// hive-cli:ignore: 账号头像是浏览器安全面：上传体是客户端遮罩裁剪后的 WebP 字节（≤50 KiB/256px），仅 accounts 浏览器会话可写，CLI 无裁剪交互与等价命令行面
	huma.Register(humaAPI, huma.Operation{
		OperationID:  "me-avatar-put",
		Method:       http.MethodPut,
		Path:         "/api/me/avatar",
		Summary:      "上传本人头像",
		Description:  "原始二进制请求体（客户端裁剪后的 WebP/PNG/JPEG/GIF，≤50 KiB，宽高均 ≤256px）。服务端按内容嗅探格式与尺寸、中心裁正方形并派生 64/128/256 三档 WebP 存档；成功返回 avatarUrl 与 avatarUpdatedAt 并写 avatar.update 审计。仅浏览器会话（机器凭据 403），每账号 20 次/分。超 51200 字节返回 413 E_AVATAR_TOO_LARGE；尺寸超限/非图/坏图返回 400 E_VALIDATION。",
		Tags:         []string{"me", "avatar"},
		Middlewares:  huma.Middlewares{avatarNoStore, a.avatarUploadMiddleware},
		MaxBodyBytes: avatarReadLimit,
		Errors:       []int{400, 401, 403, 413, 429, 500, 503},
	}, a.putMyAvatar)

	// hive-cli:ignore: 账号头像仅本人浏览器会话可修改且机器凭据被拒（403），CLI 不得代持网页登录态移除头像
	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-avatar-delete",
		Method:      http.MethodDelete,
		Path:        "/api/me/avatar",
		Summary:     "移除本人头像",
		Description: "幂等删除当前账号头像并写 avatar.remove 审计；成功返回 {ok:true,avatarUrl:null,avatarUpdatedAt:null}。仅浏览器会话（机器凭据 403），每账号限流。",
		Tags:        []string{"me", "avatar"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 429, 500, 503},
	}, a.deleteMyAvatar)

	// hive-cli:ignore: 头像读取是浏览器图像展示面：仅登录浏览器会话可读（机器凭据 403），返回二进制 WebP 与 ETag 缓存协商，CLI 无等价命令面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "avatar-get",
		Method:      http.MethodGet,
		Path:        "/api/avatars/{accountId}/{size}",
		Summary:     "读取账号头像",
		Description: "登录浏览器会话（accounts/hive 双受众）读取任意账号头像的 64/128/256 档 WebP。响应 Content-Type: image/webp、Cache-Control: private, max-age=300、ETag 与 X-Content-Type-Options: nosniff；If-None-Match 命中返回 304 无正文。未登录 401；非法 id/size、未设置头像或未知账号一律 404 E_NOT_FOUND。",
		Tags:        []string{"avatar"},
		Errors:      []int{401, 403, 404, 500, 503},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "头像 WebP 字节流",
				Content: map[string]*huma.MediaType{
					"image/webp": {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
				},
			},
			"304": {Description: "Not Modified"},
		},
	}, a.getAvatar)
}

// avatarBasePath is the public avatar URL prefix stored in /me and returned by
// PUT. The client appends "/{size}".
func avatarBasePath(accountID string) string {
	return "/api/avatars/" + accountID
}

// avatarBrowserOnly is the readable 403 for machine credentials on the
// avatar self-service surface.
func avatarBrowserOnly(action string) *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, action+"仅支持浏览器会话").
		WithHint("头像属于 accounts 浏览器安全面，机器凭据不代持网页登录态").
		WithAction("请在浏览器登录账号后操作")
}

// avatarTooLargeError is the 413 body for bodies over 51200 bytes.
func avatarTooLargeError() *apierr.Error {
	return apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeAvatarTooLarge, "头像文件超过 50 KiB").
		WithHint(avatarTooLargeHint).
		WithAction(avatarTooLargeAct)
}

// avatarRateLimit applies the per-account avatar write budget.
func (a *api) avatarRateLimit(ctx context.Context, action string) (*apierr.Error, time.Duration) {
	if a.avatarLimiter == nil {
		return nil, 0
	}
	snap, ok := SessionFromContext(ctx)
	if !ok {
		return nil, 0
	}
	allowed, wait := a.avatarLimiter.allow(snap.AccountID)
	if allowed {
		return nil, 0
	}
	seconds := int(wait.Round(time.Second) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, action+"过于频繁，请稍后再试").
		WithHint(fmt.Sprintf("单账号请求已触发保护阈值；请等待 %d 秒", seconds)).
		WithAction("请稍后重试"), time.Duration(seconds) * time.Second
}

// avatarBodyContext replaces the consumed request body with the bytes read by
// the middleware so huma's RawBody binding sees them. huma.Context is embedded
// through a named field and every method is forwarded explicitly because the
// interface's own Context() method would otherwise be shadowed by the field.
type avatarBodyContext struct {
	inner huma.Context
	body  []byte
}

func (c *avatarBodyContext) Operation() *huma.Operation         { return c.inner.Operation() }
func (c *avatarBodyContext) Context() context.Context           { return c.inner.Context() }
func (c *avatarBodyContext) TLS() *tls.ConnectionState          { return c.inner.TLS() }
func (c *avatarBodyContext) Version() huma.ProtoVersion         { return c.inner.Version() }
func (c *avatarBodyContext) Method() string                     { return c.inner.Method() }
func (c *avatarBodyContext) Host() string                       { return c.inner.Host() }
func (c *avatarBodyContext) RemoteAddr() string                 { return c.inner.RemoteAddr() }
func (c *avatarBodyContext) URL() url.URL                       { return c.inner.URL() }
func (c *avatarBodyContext) Param(name string) string           { return c.inner.Param(name) }
func (c *avatarBodyContext) Query(name string) string           { return c.inner.Query(name) }
func (c *avatarBodyContext) Header(name string) string          { return c.inner.Header(name) }
func (c *avatarBodyContext) EachHeader(cb func(name, v string)) { c.inner.EachHeader(cb) }
func (c *avatarBodyContext) BodyReader() io.Reader              { return bytes.NewReader(c.body) }
func (c *avatarBodyContext) GetMultipartForm() (*multipart.Form, error) {
	return c.inner.GetMultipartForm()
}
func (c *avatarBodyContext) SetReadDeadline(deadline time.Time) error {
	return c.inner.SetReadDeadline(deadline)
}
func (c *avatarBodyContext) SetStatus(code int)              { c.inner.SetStatus(code) }
func (c *avatarBodyContext) Status() int                     { return c.inner.Status() }
func (c *avatarBodyContext) SetHeader(name, value string)    { c.inner.SetHeader(name, value) }
func (c *avatarBodyContext) AppendHeader(name, value string) { c.inner.AppendHeader(name, value) }
func (c *avatarBodyContext) BodyWriter() io.Writer           { return c.inner.BodyWriter() }

// avatarUploadMiddleware runs before huma reads the PUT body: it enforces the
// browser-session boundary, the per-account rate limit and the 50 KiB hard
// limit with the dedicated E_AVATAR_TOO_LARGE code. The accepted bytes are
// handed to huma through a replaced BodyReader.
func (a *api) avatarUploadMiddleware(ctx huma.Context, next func(huma.Context)) {
	_, w := humachi.Unwrap(ctx)
	ctx2 := ctx.Context()
	snap, ok := SessionFromContext(ctx2)
	if !ok {
		apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录").
			WithAction("请重新登录"))
		return
	}
	if snap.Machine() {
		apierr.Write(w, avatarBrowserOnly("头像上传"))
		return
	}
	if apiErr, wait := a.avatarRateLimit(ctx2, "上传头像"); apiErr != nil {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
		apierr.Write(w, apiErr)
		return
	}
	reader := ctx.BodyReader()
	if reader == nil {
		reader = bytes.NewReader(nil)
	}
	// 慢速上传保护：读体期间设 30s 读超时（仅本次请求；defer 清除 deadline，
	// 避免影响同连接后续 keep-alive 请求）。生产 http.Server 只设了 ReadHeaderTimeout，
	// 没有整连接 ReadTimeout，所以必须在中间件里显式限时；httptest 的
	// ResponseController 也支持 SetReadDeadline，单测可验证慢读被拒绝。
	if rc := http.NewResponseController(w); rc != nil {
		_ = rc.SetReadDeadline(time.Now().Add(avatarBodyReadTimeout))
		defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	}
	data, err := io.ReadAll(io.LimitReader(reader, avatarReadLimit))
	if err != nil {
		apierr.Write(w, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "读取上传内容失败").
			WithHint("请求体在读取过程中中断").WithAction("请重试上传"))
		return
	}
	if len(data) > avatarMaxBodyBytes {
		apierr.Write(w, avatarTooLargeError())
		return
	}
	next(&avatarBodyContext{inner: ctx, body: data})
}

// putMyAvatar validates/transcodes the uploaded bytes and persists the three
// WebP variants plus the avatar.update audit fact in one transaction.
func (a *api) putMyAvatar(ctx context.Context, in *avatarPutInput) (*avatarMutationOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Machine() {
		return nil, avatarBrowserOnly("头像上传")
	}
	raw := in.RawBody
	if len(raw) > avatarMaxBodyBytes {
		return nil, avatarTooLargeError()
	}
	result, err := avatar.Process(raw)
	if err != nil {
		switch {
		case errors.Is(err, avatar.ErrDimensions):
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "头像尺寸超过 256×256").
				WithHint("图片宽和高都不能超过 256 像素，否则会被拒绝").
				WithAction("请在上传前裁剪缩小图片").
				WithDetails(apierr.Detail{Message: "width/height must be <= 256", Location: "body"})
		case errors.Is(err, avatar.ErrTooComplex):
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "头像内容过于复杂，无法压缩到 50 KiB 以内").
				WithHint(avatarTooLargeHint).
				WithAction(avatarTooLargeAct)
		case errors.Is(err, avatar.ErrInvalid):
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, avatarUnknownImgMsg).
				WithHint("仅支持 WebP/PNG/JPEG/GIF 图片；内容不是有效图片或已损坏").
				WithAction("请重新选择图片").
				WithDetails(apierr.Detail{Message: "body is empty, not an image, or corrupt", Location: "body"})
		default:
			return nil, internalError(a.logger, "process avatar upload", err)
		}
	}
	if len(result.Image256) == 0 || len(result.Image256) > avatarMaxBodyBytes {
		return nil, internalError(a.logger, "avatar 256 variant out of budget", errors.New("variant size out of range"))
	}

	accountID := snap.AccountID
	updatedAt := time.Time{}
	meta := requestMetaFrom(ctx)
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		ts, upsertErr := q.UpsertAccountAvatar(ctx, sqlcgen.UpsertAccountAvatarParams{
			AccountID:    accountID,
			Image64:      result.Image64,
			Image128:     result.Image128,
			Image256:     result.Image256,
			Width:        int32(result.Width),
			Height:       int32(result.Height),
			SourceFormat: result.SourceFormat,
			Bytes:        int32(len(result.Image256)),
		})
		if upsertErr != nil {
			return upsertErr
		}
		if ts.Valid {
			updatedAt = ts.Time
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &accountID,
			ActorName:  snap.Account.Username,
			EventType:  "avatar.update",
			TargetKind: "account",
			TargetID:   &accountID,
			Summary:    audit.Summary("avatar.update", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"sourceFormat": result.SourceFormat,
				"width":        result.Width,
				"height":       result.Height,
				"bytes":        len(result.Image256),
			},
		})
	})
	if txErr != nil {
		var apiErr *apierr.Error
		if errors.As(txErr, &apiErr) {
			return nil, apiErr
		}
		return nil, internalError(a.logger, "save account avatar", txErr)
	}
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	avatarURL := avatarBasePath(accountID)
	out := &avatarMutationOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.AvatarURL = &avatarURL
	out.Body.AvatarUpdatedAt = &updatedAt
	return out, nil
}

// deleteMyAvatar removes the caller's avatar idempotently and writes the
// avatar.remove audit fact in the same transaction.
func (a *api) deleteMyAvatar(ctx context.Context, _ *avatarDeleteInput) (*avatarMutationOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Machine() {
		return nil, avatarBrowserOnly("移除头像")
	}
	if apiErr, wait := a.avatarRateLimit(ctx, "移除头像"); apiErr != nil {
		return nil, huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {strconv.Itoa(int(wait.Seconds()))}})
	}
	accountID := snap.AccountID
	meta := requestMetaFrom(ctx)
	removed := false
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		rows, deleteErr := q.DeleteAccountAvatar(ctx, accountID)
		if deleteErr != nil {
			return deleteErr
		}
		removed = rows > 0
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &accountID,
			ActorName:  snap.Account.Username,
			EventType:  "avatar.remove",
			TargetKind: "account",
			TargetID:   &accountID,
			Summary:    audit.Summary("avatar.remove", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta:       map[string]any{"removed": removed},
		})
	})
	if txErr != nil {
		var errAPI *apierr.Error
		if errors.As(txErr, &errAPI) {
			return nil, errAPI
		}
		return nil, internalError(a.logger, "remove account avatar", txErr)
	}
	out := &avatarMutationOutput{CacheControl: "no-store"}
	out.Body.OK = true
	return out, nil
}

// avatarParseSize accepts exactly the three stored variants.
func avatarParseSize(raw string) (int, bool) {
	switch raw {
	case "64":
		return avatar.Size64, true
	case "128":
		return avatar.Size128, true
	case "256":
		return avatar.Size256, true
	default:
		return 0, false
	}
}

// avatarETag is a strong content validator derived from the stored image bytes.
func avatarETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// avatarETagMatches implements If-None-Match comparison (weak prefixes and
// comma-separated lists, plus "*").
func avatarETagMatches(ifNoneMatch, etag string) bool {
	value := strings.TrimSpace(ifNoneMatch)
	if value == "" {
		return false
	}
	for _, part := range strings.Split(value, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" {
			return true
		}
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

// getAvatar streams one stored WebP variant with ETag negotiation. Every
// "does not exist / bad parameter" case collapses to the same 404 so account
// existence is not probeable.
func (a *api) getAvatar(ctx context.Context, in *avatarGetInput) (*huma.StreamResponse, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Machine() {
		return nil, avatarBrowserOnly("读取头像")
	}
	notFound := apierr.New(http.StatusNotFound, apierr.CodeNotFound, "头像不存在")
	size, ok := avatarParseSize(in.Size)
	if !ok {
		return nil, notFound
	}
	if !magpieUUIDPattern.MatchString(in.AccountID) {
		return nil, notFound
	}
	row, err := a.queries.GetAccountAvatar(ctx, in.AccountID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, notFound
		}
		return nil, internalError(a.logger, "load account avatar", err)
	}
	var data []byte
	switch size {
	case avatar.Size64:
		data = row.Image64
	case avatar.Size128:
		data = row.Image128
	case avatar.Size256:
		data = row.Image256
	}
	if len(data) == 0 {
		return nil, notFound
	}
	etag := avatarETag(data)
	notModified := avatarETagMatches(in.IfNoneMatch, etag)
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		// Headers must be set before SetStatus: chiContext.SetStatus calls
		// WriteHeader immediately, so setting them afterwards is a no-op.
		hctx.SetHeader("Content-Type", "image/webp")
		hctx.SetHeader("Cache-Control", "private, max-age=300")
		hctx.SetHeader("X-Content-Type-Options", "nosniff")
		hctx.SetHeader("ETag", etag)
		if notModified {
			hctx.SetStatus(http.StatusNotModified)
			return
		}
		hctx.SetHeader("Content-Length", strconv.Itoa(len(data)))
		_, _ = hctx.BodyWriter().Write(data)
	}}, nil
}
