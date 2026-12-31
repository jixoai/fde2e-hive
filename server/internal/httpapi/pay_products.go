// Hive PAY 控制面 API —— 商品货架（上架商品）。
//
//	GET    /api/pay/products           列出商品（含动态商品二维码池计数 qrPoolCount/qrPoolAvailable）
//	POST   /api/pay/products           创建商品（需 pay:operate + 应用 manage 角色；写审计 pay.product.created）
//	GET    /api/pay/products/{id}      读取商品
//	PUT    /api/pay/products/{id}      更新商品（写审计 pay.product.updated）
//	DELETE /api/pay/products/{id}      删除商品（被充值订单引用时 409，可下架；写审计 pay.product.deleted）
//
// 商品本身不存二维码池字段：池由所属应用绑定的启用渠道的统一「按金额收款码」
// （amountQrCodes）按 [priceCents-10, priceCents+10] 动态过滤得到，只回计数。
package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

func init() { registerAPISlice("pay-products", registerPayProducts) }

type payProductDTO struct {
	ID           string    `json:"id" doc:"商品 id"`
	AppID        string    `json:"appId" doc:"归属交易应用行 id"`
	AppName      string    `json:"appName,omitempty" doc:"归属交易应用名称"`
	AppIDPublic  string    `json:"appid,omitempty" doc:"归属交易应用 appid"`
	Category     string    `json:"category" doc:"商品分类（小写字母/数字/_/-）"`
	Name         string    `json:"name" doc:"商品名称"`
	Description  string    `json:"description" doc:"商品描述"`
	ThumbnailURL *string   `json:"thumbnailUrl,omitempty" doc:"缩略图 https URL"`
	PriceCents   int64     `json:"priceCents" doc:"原价（人民币分；实付为 price ± 0.10 元尾数）"`
	CreditsCents *int      `json:"creditsCents,omitempty" doc:"到账积分（可选）"`
	Status       string    `json:"status" enum:"listed,unlisted" doc:"上架状态"`
	SortOrder    int       `json:"sortOrder" doc:"排序（降序）"`
	QRPoolCount  int       `json:"qrPoolCount" doc:"商品二维码池：价格 ±0.10 元区间内渠道已配按金额收款码数（动态）"`
	QRPoolAvail  int       `json:"qrPoolAvailable" doc:"商品二维码池：当前未被锁定/冷却的可用码数（动态）"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type payProductListInput struct {
	AppID    string `query:"appId" doc:"应用 id 过滤"`
	Category string `query:"category" doc:"分类过滤"`
	Status   string `query:"status" doc:"状态过滤：listed|unlisted"`
	Limit    string `query:"limit" doc:"每页条数（默认 50，≤200）"`
	Offset   string `query:"offset" doc:"偏移量"`
}

type payProductListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items  []payProductDTO `json:"items" doc:"商品列表"`
		Total  int             `json:"total" doc:"符合条件的商品总数（与分页无关）"`
		Limit  int             `json:"limit" doc:"每页条数"`
		Offset int             `json:"offset" doc:"偏移量"`
	}
}

type payProductIDInput struct {
	ID string `path:"id" doc:"商品 id"`
}

type payProductOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Product payProductDTO `json:"product" doc:"商品"`
	}
}

type payProductCreateInput struct {
	Body struct {
		AppID        string  `json:"appId" doc:"归属交易应用行 id"`
		Category     string  `json:"category" doc:"分类（1..40 位小写字母/数字/_/-）"`
		Name         string  `json:"name" doc:"商品名称（1..80 字）"`
		Description  string  `json:"description,omitempty" doc:"描述（≤500 字）"`
		ThumbnailURL *string `json:"thumbnailUrl,omitempty" doc:"缩略图 https URL（8..500 字符）"`
		PriceCents   int64   `json:"priceCents" doc:"原价（人民币分，11..9999999998）"`
		CreditsCents *int    `json:"creditsCents,omitempty" doc:"到账积分（可选，1..100000000）"`
		Status       string  `json:"status,omitempty" doc:"状态 listed|unlisted（默认 listed）"`
		SortOrder    int     `json:"sortOrder,omitempty" doc:"排序（默认 0）"`
	}
}

type payProductUpdateInput struct {
	ID   string `path:"id" doc:"商品 id"`
	Body struct {
		Category     *string `json:"category,omitempty" doc:"分类"`
		Name         *string `json:"name,omitempty" doc:"商品名称"`
		Description  *string `json:"description,omitempty" doc:"描述"`
		ThumbnailURL *string `json:"thumbnailUrl,omitempty" doc:"缩略图 https URL；空串清除"`
		PriceCents   *int64  `json:"priceCents,omitempty" doc:"原价（分）"`
		CreditsCents *int    `json:"creditsCents,omitempty" doc:"到账积分；负数清除"`
		Status       *string `json:"status,omitempty" doc:"状态 listed|unlisted"`
		SortOrder    *int    `json:"sortOrder,omitempty" doc:"排序"`
	}
}

func registerPayProducts(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-products-list", Method: http.MethodGet, Path: "/api/pay/products",
		Summary: "列出商品", Description: "admin/pay:admin 可见全部；其他账号限 owner/分配应用范围；支持 appId/category/status/limit/offset；每项含动态商品二维码池计数（qrPoolCount/qrPoolAvailable）。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 500, 503},
	}, a.payProductsList)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-products-create", Method: http.MethodPost, Path: "/api/pay/products",
		Summary: "创建商品", Description: "需要 pay:operate 与归属应用的 manage 角色；写 pay.product.created 审计。商品无二维码池字段（池按价格 ±0.10 元从渠道按金额收款码动态过滤）；请求体含未知字段（如 qrPool）返回 400。",
		Tags: []string{"pay"}, DefaultStatus: http.StatusCreated, Middlewares: noStore, Errors: []int{400, 401, 403, 404, 409, 422, 500, 503},
	}, a.payProductCreate)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-products-get", Method: http.MethodGet, Path: "/api/pay/products/{id}",
		Summary: "读取商品详情", Description: "需要商品所属应用的 read+ 角色。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 500, 503},
	}, a.payProductGet)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-products-update", Method: http.MethodPut, Path: "/api/pay/products/{id}",
		Summary: "更新商品", Description: "需要商品所属应用的 manage 角色；写 pay.product.updated 审计。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{400, 401, 403, 404, 409, 422, 500, 503},
	}, a.payProductUpdate)
	huma.Register(humaAPI, huma.Operation{
		OperationID: "pay-products-delete", Method: http.MethodDelete, Path: "/api/pay/products/{id}",
		Summary: "删除商品", Description: "需要商品所属应用的 manage 角色；被充值订单引用时返回 409（可改为 unlisted 下架）；写 pay.product.deleted 审计。",
		Tags: []string{"pay"}, Middlewares: noStore, Errors: []int{401, 403, 404, 409, 500, 503},
	}, a.payProductDelete)
}

func (a *api) payProductToDTO(actx context.Context, product pay.Product, acc payAccess, now time.Time) payProductDTO {
	withPool := a.pay.AttachProductPool(actx, product, now)
	dto := payProductDTO{
		ID: withPool.ID, AppID: withPool.AppID, Category: withPool.Category, Name: withPool.Name,
		Description: withPool.Description, ThumbnailURL: withPool.ThumbnailURL, PriceCents: withPool.PriceCents,
		CreditsCents: withPool.CreditsCents, Status: withPool.Status, SortOrder: withPool.SortOrder,
		QRPoolCount: withPool.QRPoolCount, QRPoolAvail: withPool.QRPoolAvail,
		CreatedAt: withPool.CreatedAt, UpdatedAt: withPool.UpdatedAt,
	}
	if app, err := a.pay.GetApp(actx, product.AppID); err == nil {
		dto.AppName = app.Name
		dto.AppIDPublic = app.AppID
	}
	return dto
}

func (a *api) payProductsList(ctx context.Context, in *payProductListInput) (*payProductListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	limit := payParseLimit(in.Limit, 50, 200)
	offset := payParseOffset(in.Offset)
	filter := pay.ProductFilter{Category: in.Category, Status: in.Status, Limit: limit, Offset: offset}
	if appID := strings.TrimSpace(in.AppID); appID != "" {
		filter.AppID = &appID
		if !acc.admin && !acc.hasGlobal(capPayAdmin) {
			if _, roleErr := a.requirePayAppRole(ctx, acc, appID, pay.RoleRead); roleErr != nil {
				return nil, roleErr
			}
		}
	}
	products, err := a.pay.ListProducts(actx, filter)
	if err != nil {
		return nil, payMapError(a, "list products", err)
	}
	now := time.Now().UTC()
	out := &payProductListOutput{CacheControl: "no-store"}
	for _, product := range products {
		if !acc.admin && !acc.hasGlobal(capPayAdmin) {
			if _, roleErr := a.requirePayAppRole(ctx, acc, product.AppID, pay.RoleRead); roleErr != nil {
				continue
			}
		}
		out.Body.Items = append(out.Body.Items, a.payProductToDTO(actx, product, acc, now))
	}
	if out.Body.Items == nil {
		out.Body.Items = []payProductDTO{}
	}
	total, terr := a.payProductVisibleCount(ctx, acc, filter)
	if terr != nil {
		return nil, terr
	}
	out.Body.Total = total
	out.Body.Limit = limit
	out.Body.Offset = offset
	return out, nil
}

// payProductVisibleCount counts products matching filter within the caller's
// app scope (all apps for admin/pay:admin; owned + assigned apps otherwise).
func (a *api) payProductVisibleCount(ctx context.Context, acc payAccess, filter pay.ProductFilter) (int, *apierr.Error) {
	if acc.admin || acc.hasGlobal(capPayAdmin) {
		n, err := a.pay.CountProducts(ctx, filter)
		if err != nil {
			return 0, payMapError(a, "count products", err)
		}
		return n, nil
	}
	appIDs := map[string]bool{}
	if filter.AppID != nil && strings.TrimSpace(*filter.AppID) != "" {
		appIDs[strings.ToLower(strings.TrimSpace(*filter.AppID))] = true
	} else {
		ownerID := acc.snap.AccountID
		owned, err := a.pay.ListApps(ctx, &ownerID)
		if err != nil {
			return 0, payMapError(a, "list owned apps", err)
		}
		for _, app := range owned {
			appIDs[app.ID] = true
		}
		assignments, aerr := a.payAssignmentsFor(ctx, ownerID)
		if aerr != nil {
			return 0, aerr
		}
		for _, item := range assignments {
			appIDs[item.AppID] = true
		}
	}
	total := 0
	for appID := range appIDs {
		f := filter
		id := appID
		f.AppID = &id
		n, err := a.pay.CountProducts(ctx, f)
		if err != nil {
			return 0, payMapError(a, "count products", err)
		}
		total += n
	}
	return total, nil
}

func (a *api) payProductGet(ctx context.Context, in *payProductIDInput) (*payProductOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	product, err := a.pay.GetProduct(actx, in.ID)
	if err != nil {
		return nil, payMapError(a, "get product", err)
	}
	if _, roleErr := a.requirePayAppRole(ctx, acc, product.AppID, pay.RoleRead); roleErr != nil {
		return nil, roleErr
	}
	out := &payProductOutput{Status: http.StatusOK, CacheControl: "no-store"}
	out.Body.Product = a.payProductToDTO(actx, product, acc, time.Now().UTC())
	return out, nil
}

func (a *api) payProductCreate(ctx context.Context, in *payProductCreateInput) (*payProductOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	appID := strings.ToLower(strings.TrimSpace(in.Body.AppID))
	if appID == "" || !payUUIDPattern(appID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：归属交易应用 id 无效").
			WithDetails(apierr.Detail{Message: "应用 id 格式无效", Location: "body.appId"})
	}
	if _, roleErr := a.requirePayAppRole(ctx, acc, appID, pay.RoleManage); roleErr != nil {
		return nil, roleErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	input := pay.ProductInput{
		AppID: appID, Category: in.Body.Category, Name: in.Body.Name, Description: in.Body.Description,
		ThumbnailURL: in.Body.ThumbnailURL, PriceCents: in.Body.PriceCents, CreditsCents: in.Body.CreditsCents,
		Status: in.Body.Status, SortOrder: in.Body.SortOrder,
	}
	created, err := a.pay.CreateProduct(actx, input, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, payMapError(a, "create product", err)
	}
	out := &payProductOutput{CacheControl: "no-store"}
	out.Status = http.StatusCreated
	out.Body.Product = a.payProductToDTO(actx, created, acc, time.Now().UTC())
	return out, nil
}

func (a *api) payProductUpdate(ctx context.Context, in *payProductUpdateInput) (*payProductOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	current, err := a.pay.GetProduct(actx, in.ID)
	if err != nil {
		return nil, payMapError(a, "get product", err)
	}
	if _, roleErr := a.requirePayAppRole(ctx, acc, current.AppID, pay.RoleManage); roleErr != nil {
		return nil, roleErr
	}
	patch := pay.ProductPatch{
		Category: in.Body.Category, Name: in.Body.Name, Description: in.Body.Description,
		ThumbnailURL: in.Body.ThumbnailURL, PriceCents: in.Body.PriceCents, CreditsCents: in.Body.CreditsCents,
		Status: in.Body.Status, SortOrder: in.Body.SortOrder,
	}
	updated, err := a.pay.UpdateProduct(actx, in.ID, patch, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, payMapError(a, "update product", err)
	}
	out := &payProductOutput{Status: http.StatusOK, CacheControl: "no-store"}
	out.Body.Product = a.payProductToDTO(actx, updated, acc, time.Now().UTC())
	return out, nil
}

func (a *api) payProductDelete(ctx context.Context, in *payProductIDInput) (*smsOKOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	current, err := a.pay.GetProduct(actx, in.ID)
	if err != nil {
		return nil, payMapError(a, "get product", err)
	}
	if _, roleErr := a.requirePayAppRole(ctx, acc, current.AppID, pay.RoleManage); roleErr != nil {
		return nil, roleErr
	}
	if err := a.pay.DeleteProduct(actx, in.ID, payActorFrom(ctx, acc.snap)); err != nil {
		return nil, payMapError(a, "delete product", err)
	}
	return &smsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}
