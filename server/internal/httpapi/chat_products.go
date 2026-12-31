// Chat 积分充值商品面（登录者可见）：
//
//	GET /api/chat/products/categories   当前收款应用的 listed 商品分类（含计数）
//	GET /api/chat/products              按分类分页列商品（含动态商品二维码池计数）
//
// 商品来自 pay_products（category=chat-points 由 /pay/products 上架），只下发
// 商品元数据与二维码池计数；池由渠道统一 amountQrCodes 按 [price-10, price+10]
// 动态过滤，不存储。
package httpapi

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

const (
	chatProductListDefaultLimit = 20
	chatProductListMaxLimit     = 50
)

type chatProductCategoryDTO struct {
	Category string `json:"category" doc:"商品分类"`
	Count    int    `json:"count" doc:"该分类 listed 商品数"`
}

type chatProductCategoriesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Categories []chatProductCategoryDTO `json:"categories" doc:"商品分类列表"`
	}
}

type chatProductListInput struct {
	Header struct {
		Authorization string `header:"Authorization" doc:"Bearer chat 会话令牌"`
	}
	Category string `query:"category" required:"true" doc:"商品分类（必填）"`
	Limit    int    `query:"limit" default:"20" minimum:"1" maximum:"50" doc:"每页条数（默认 20，≤50）"`
	Offset   int    `query:"offset" default:"0" minimum:"0" doc:"偏移量"`
}

type chatProductDTO struct {
	ID              string  `json:"id" doc:"商品 id"`
	Category        string  `json:"category" doc:"分类"`
	Name            string  `json:"name" doc:"名称"`
	Description     string  `json:"description" doc:"描述"`
	ThumbnailURL    *string `json:"thumbnailUrl,omitempty" doc:"缩略图 https URL"`
	PriceCents      int64   `json:"priceCents" doc:"原价（人民币分）"`
	CreditsCents    *int    `json:"creditsCents,omitempty" doc:"到账积分"`
	MinPayableCents int64   `json:"minPayableCents" doc:"可支付最小金额（原价 -0.10 元，≥1 分）"`
	MaxPayableCents int64   `json:"maxPayableCents" doc:"可支付最大金额（原价 +0.10 元）"`
	QRPoolCount     int     `json:"qrPoolCount" doc:"二维码池：价格 ±0.10 元区间内渠道已配按金额收款码数（动态，0 表示需手输金额）"`
	QRPoolAvailable int     `json:"qrPoolAvailable" doc:"二维码池：当前未被锁定的可用码数"`
	SortOrder       int     `json:"sortOrder" doc:"排序"`
}

type chatProductListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items  []chatProductDTO `json:"items" doc:"商品列表"`
		Total  int              `json:"total" doc:"本页条数"`
		Limit  int              `json:"limit" doc:"每页条数"`
		Offset int              `json:"offset" doc:"偏移量"`
	}
}

func (a *api) chatRequireRechargeEnabled(ctx context.Context) (sessionUser, chatRechargeStored, *apierr.Error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return sessionUser{}, chatRechargeStored{}, apiErr
	}
	cfg, cfgErr := a.chatLoadRechargeConfig(ctx)
	if cfgErr != nil {
		return sessionUser{}, chatRechargeStored{}, cfgErr
	}
	if !cfg.Enabled || cfg.PayAppID == "" {
		return sessionUser{}, chatRechargeStored{}, apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured,
			"Chat 积分充值尚未启用").
			WithAction("请联系管理员在 FDE2E Chat 应用配置中启用积分充值")
	}
	if a.pay == nil {
		return sessionUser{}, chatRechargeStored{}, payUnconfigured()
	}
	return sessionUser{ID: snap.AccountID, Username: snap.Account.Username}, cfg, nil
}

type sessionUser struct {
	ID       string
	Username string
}

func chatPayableRange(priceCents int64) (int64, int64) {
	low := priceCents + pay.ProductTailMinSlot
	if low < 1 {
		low = 1
	}
	high := priceCents + pay.ProductTailMaxSlot
	return low, high
}

func (a *api) chatProductDTO(ctx context.Context, product pay.Product, now time.Time) chatProductDTO {
	withPool := a.pay.AttachProductPool(ctx, product, now)
	low, high := chatPayableRange(product.PriceCents)
	return chatProductDTO{
		ID: withPool.ID, Category: withPool.Category, Name: withPool.Name, Description: withPool.Description,
		ThumbnailURL: withPool.ThumbnailURL, PriceCents: withPool.PriceCents, CreditsCents: withPool.CreditsCents,
		MinPayableCents: low, MaxPayableCents: high,
		QRPoolCount: withPool.QRPoolCount, QRPoolAvailable: withPool.QRPoolAvail, SortOrder: withPool.SortOrder,
	}
}

func (a *api) chatProductsCategories(ctx context.Context, _ *chatRechargeCurrentOrderInput) (*chatProductCategoriesOutput, error) {
	_, cfg, apiErr := a.chatRequireRechargeEnabled(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	products, err := a.pay.ListProducts(ctx, pay.ProductFilter{AppID: &cfg.PayAppID, Status: pay.ProductStatusListed, Limit: 200})
	if err != nil {
		return nil, payMapError(a, "list chat products", err)
	}
	counts := map[string]int{}
	for _, product := range products {
		counts[product.Category]++
	}
	categories := make([]chatProductCategoryDTO, 0, len(counts))
	for key, count := range counts {
		categories = append(categories, chatProductCategoryDTO{Category: key, Count: count})
	}
	sort.Slice(categories, func(i, j int) bool { return categories[i].Category < categories[j].Category })
	out := &chatProductCategoriesOutput{CacheControl: "no-store"}
	out.Body.Categories = categories
	return out, nil
}

func (a *api) chatProductsList(ctx context.Context, in *chatProductListInput) (*chatProductListOutput, error) {
	_, cfg, apiErr := a.chatRequireRechargeEnabled(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	category := strings.ToLower(strings.TrimSpace(in.Category))
	if category == "" {
		return nil, chatValidationError("category 必填（先查分类列表除非非常确定）", "query.category")
	}
	limit := in.Limit
	if limit <= 0 {
		limit = chatProductListDefaultLimit
	}
	if limit > chatProductListMaxLimit {
		limit = chatProductListMaxLimit
	}
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}
	products, err := a.pay.ListProducts(ctx, pay.ProductFilter{
		AppID: &cfg.PayAppID, Category: category, Status: pay.ProductStatusListed, Limit: limit, Offset: offset,
	})
	if err != nil {
		return nil, payMapError(a, "list chat products", err)
	}
	now := time.Now().UTC()
	out := &chatProductListOutput{CacheControl: "no-store"}
	for _, product := range products {
		out.Body.Items = append(out.Body.Items, a.chatProductDTO(ctx, product, now))
	}
	if out.Body.Items == nil {
		out.Body.Items = []chatProductDTO{}
	}
	out.Body.Total = len(out.Body.Items)
	out.Body.Limit = limit
	out.Body.Offset = offset
	return out, nil
}
