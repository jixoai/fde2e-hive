// Trade products & orders (contract §2):
//
//	GET    /api/chat/trade/products?q=&includeMine=1
//	POST   /api/chat/trade/products
//	PATCH  /api/chat/trade/products/{id}
//	GET    /api/chat/trade/products/{id}
//	POST   /api/chat/trade/orders
//	GET    /api/chat/trade/orders?role=all|buyer|seller
//	GET    /api/chat/trade/orders/{id}
//	GET    /api/chat/trade/orders/{id}/delivery
//	POST   /api/chat/trade/orders/{id}/deliver
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("trade-products", registerTradeProductOperations) }

func registerTradeProductOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-products-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/products",
		Summary:     "商品列表",
		Description: "默认只列 active 商品；includeMine=1 时附带自己（卖家）的非 active 商品；q 过滤名称/描述。每项含 sellerOnline（商品订单主题有订阅且卖家有活跃 SSE 连接）。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatTradeProductsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "chat-trade-products-create",
		Method:        http.MethodPost,
		Path:          "/api/chat/trade/products",
		Summary:       "上架商品",
		Description:   "name 1..80、description ≤500、priceCents 1..100000000、inputSchema 为 JSON 对象（≤4KB，可选，原样保存）；卖家必须已注册交易公钥，publicKeyEnc 缺省取自己的快照。",
		Tags:          []string{"chat", "trade"},
		Middlewares:   noStore,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, a.chatTradeProductCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-product-update",
		Method:      http.MethodPatch,
		Path:        "/api/chat/trade/products/{id}",
		Summary:     "修改商品（仅卖家）",
		Description: "局部更新 name/description/priceCents/inputSchema/status（active|unlisted）；仅卖家可改，否则 404。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.chatTradeProductUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-product-get",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/products/{id}",
		Summary:     "商品详情",
		Description: "按 id 读取商品；不存在 404。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.chatTradeProductGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "chat-trade-order-create",
		Method:        http.MethodPost,
		Path:          "/api/chat/trade/orders",
		Summary:       "下单（创建订单 + payment 意图）",
		Description:   "校验商品 active 且卖家有商品订单主题订阅+在线，否则 409 E_SELLER_OFFLINE；不能买自己商品 400；买家已有 pending 意图 409 E_TRADE_ACTIVE_PENDING；同事务创建 pending_payment 订单与 payment 意图（memo=order:<orderId>）。只存 buyerInputCipher 密文。",
		Tags:          []string{"chat", "trade"},
		Middlewares:   noStore,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatTradeOrderCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-orders-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/orders",
		Summary:     "订单列表",
		Description: "role=all|buyer|seller（默认 all），仅返回本人参与的订单；密文字段只对参与方可见。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatTradeOrdersList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-order-get",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/orders/{id}",
		Summary:     "订单详情",
		Description: "仅参与方可见，否则 404。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.chatTradeOrderGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-order-delivery-get",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/orders/{id}/delivery",
		Summary:     "读取发货密文（仅买家）",
		Description: "仅订单买家可读 deliveryCipher；未交付 409 E_ORDER_INVALID_STATE；非买家 404。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatTradeOrderDeliveryGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-order-deliver",
		Method:      http.MethodPost,
		Path:        "/api/chat/trade/orders/{id}/deliver",
		Summary:     "发货（仅卖家）",
		Description: "仅卖家且订单为 paid（否则 409 E_ORDER_INVALID_STATE）；保存 deliveryCipher 密文→delivered；重复同幂等键返回同订单；发布 order.delivered 到 order:<id>/buyer 账户/product 主题。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatTradeOrderDeliver)
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type chatTradeProductsListInput struct {
	Q           string `query:"q,omitempty" doc:"按名称/描述过滤（≤64）"`
	IncludeMine string `query:"includeMine,omitempty" doc:"includeMine=1 时附带自己（卖家）的非 active 商品"`
}

type chatTradeProductsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []tradeProductDTO `json:"items"`
	}
}

type chatTradeProductCreateInput struct {
	Body struct {
		Name         string          `json:"name" doc:"商品名称（1..80）"`
		Description  string          `json:"description,omitempty" doc:"描述（≤500）"`
		PriceCents   int             `json:"priceCents" doc:"价格（分，1..100000000）"`
		InputSchema  json.RawMessage `json:"inputSchema,omitempty" doc:"买家输入 schema（JSON 对象，≤4KB，可选，原样保存）"`
		PublicKeyEnc string          `json:"publicKeyEnc,omitempty" doc:"卖家加密公钥快照；缺省取自己已注册的 publicKeyEnc"`
	}
}

type chatTradeProductCreateOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Product tradeProductDTO `json:"product"`
	}
}

type chatTradeProductUpdateInput struct {
	ID   string `path:"id" doc:"商品 id"`
	Body struct {
		Name        *string         `json:"name,omitempty" doc:"名称（1..80）"`
		Description *string         `json:"description,omitempty" doc:"描述（≤500）"`
		PriceCents  *int            `json:"priceCents,omitempty" doc:"价格（分，1..100000000）"`
		InputSchema json.RawMessage `json:"inputSchema,omitempty" doc:"买家输入 schema（JSON 对象，≤4KB）"`
		Status      *string         `json:"status,omitempty" doc:"active | unlisted"`
	}
}

type chatTradeProductOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Product tradeProductDTO `json:"product"`
	}
}

type chatTradeProductIDInput struct {
	ID string `path:"id" doc:"商品 id"`
}

type chatTradeOrderCreateInput struct {
	Body struct {
		ProductID        string          `json:"productId" doc:"商品 id"`
		BuyerInputCipher json.RawMessage `json:"buyerInputCipher" doc:"买家输入密文信封 {v:2,alg:MLKEM768-HKDF-SHA3-AES256GCM,kemCt,iv,ct}（≤64KB）"`
		IdempotencyKey   string          `json:"idempotencyKey" doc:"幂等键（1..128）"`
	}
}

type chatTradeOrderCreateOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order        tradeOrderDTO        `json:"order"`
		Intent       tradeIntentFullDTO   `json:"intent"`
		Counterparty tradeCounterpartyDTO `json:"counterparty"`
		Payment      struct {
			AmountCents int    `json:"amountCents"`
			ToAccountID string `json:"toAccountId"`
			ToUsername  string `json:"toUsername"`
		} `json:"payment"`
	}
}

type chatTradeOrdersListInput struct {
	Role string `query:"role,omitempty" doc:"all | buyer | seller（默认 all）"`
}

type chatTradeOrdersListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []tradeOrderDTO `json:"items"`
	}
}

type chatTradeOrderIDInput struct {
	ID string `path:"id" doc:"订单 id"`
}

type chatTradeOrderGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order tradeOrderDTO `json:"order"`
	}
}

type chatTradeOrderDeliveryOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OrderID        string          `json:"orderId"`
		DeliveryCipher json.RawMessage `json:"deliveryCipher"`
	}
}

type chatTradeOrderDeliverInput struct {
	ID   string `path:"id" doc:"订单 id"`
	Body struct {
		DeliveryCipher json.RawMessage `json:"deliveryCipher" doc:"发货密文信封 {v:2,alg:MLKEM768-HKDF-SHA3-AES256GCM,kemCt,iv,ct}（≤64KB）"`
		IdempotencyKey string          `json:"idempotencyKey,omitempty" doc:"幂等键（可选）"`
	}
}

type chatTradeOrderDeliverOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order tradeOrderDTO `json:"order"`
	}
}

// ---------------------------------------------------------------------------
// product helpers / handlers
// ---------------------------------------------------------------------------

func (a *api) tradeProductDTOFromRow(row sqlcgen.GetTradeProductByIDRow, sellerOnline bool) tradeProductDTO {
	schema := row.InputSchema
	if len(schema) == 0 {
		schema = json.RawMessage(`{}`)
	}
	return tradeProductDTO{
		ID:                row.ID,
		SellerAccountID:   row.SellerAccountID,
		SellerUsername:    row.SellerUsername,
		SellerDisplayName: row.SellerDisplayName,
		Name:              row.Name,
		Description:       row.Description,
		PriceCents:        int(row.PriceCents),
		InputSchema:       schema,
		PublicKeyEnc:      row.PublicKeyEnc,
		SellerOnline:      sellerOnline,
		Status:            row.Status,
		CreatedAt:         row.CreatedAt.Time,
	}
}

func (a *api) tradeProductDTOFromListRow(row sqlcgen.ListTradeProductsRow, sellerOnline bool) tradeProductDTO {
	schema := row.InputSchema
	if len(schema) == 0 {
		schema = json.RawMessage(`{}`)
	}
	return tradeProductDTO{
		ID:                row.ID,
		SellerAccountID:   row.SellerAccountID,
		SellerUsername:    row.SellerUsername,
		SellerDisplayName: row.SellerDisplayName,
		Name:              row.Name,
		Description:       row.Description,
		PriceCents:        int(row.PriceCents),
		InputSchema:       schema,
		PublicKeyEnc:      row.PublicKeyEnc,
		SellerOnline:      sellerOnline,
		Status:            row.Status,
		CreatedAt:         row.CreatedAt.Time,
	}
}

func (a *api) tradeProductDTOFromInsertRow(row sqlcgen.InsertTradeProductRow) tradeProductDTO {
	schema := row.InputSchema
	if len(schema) == 0 {
		schema = json.RawMessage(`{}`)
	}
	return tradeProductDTO{
		ID:              row.ID,
		SellerAccountID: row.SellerAccountID,
		Name:            row.Name,
		Description:     row.Description,
		PriceCents:      int(row.PriceCents),
		InputSchema:     schema,
		PublicKeyEnc:    row.PublicKeyEnc,
		SellerOnline:    false,
		Status:          row.Status,
		CreatedAt:       row.CreatedAt.Time,
	}
}

func (a *api) tradeProductDTOFromUpdateRow(row sqlcgen.UpdateTradeProductRow) tradeProductDTO {
	schema := row.InputSchema
	if len(schema) == 0 {
		schema = json.RawMessage(`{}`)
	}
	return tradeProductDTO{
		ID:              row.ID,
		SellerAccountID: row.SellerAccountID,
		Name:            row.Name,
		Description:     row.Description,
		PriceCents:      int(row.PriceCents),
		InputSchema:     schema,
		PublicKeyEnc:    row.PublicKeyEnc,
		Status:          row.Status,
		CreatedAt:       row.CreatedAt.Time,
	}
}

func (a *api) chatTradeProductsList(ctx context.Context, in *chatTradeProductsListInput) (*chatTradeProductsListOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	q := strings.TrimSpace(in.Q)
	if utf8.RuneCountInString(q) > 64 {
		return nil, tradeValidationError("q 最长 64 字", "query.q")
	}
	includeMine := in.IncludeMine == "1" || strings.EqualFold(strings.TrimSpace(in.IncludeMine), "true")
	rows, err := a.queries.ListTradeProducts(ctx, sqlcgen.ListTradeProductsParams{
		IncludeMine:     includeMine,
		ViewerAccountID: snap.AccountID,
		Q:               stringPtrIf(q),
	})
	if err != nil {
		return nil, internalError(a.logger, "trade list products", err)
	}
	// sellerOnline is per (product, seller); cache by product topic lookup
	// once per distinct seller+product.
	out := &chatTradeProductsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]tradeProductDTO, 0, len(rows))
	for _, row := range rows {
		online := a.tradeSellerOnline(ctx, row.ID, row.SellerAccountID)
		out.Body.Items = append(out.Body.Items, a.tradeProductDTOFromListRow(row, online))
	}
	return out, nil
}

func (a *api) chatTradeProductCreate(ctx context.Context, in *chatTradeProductCreateInput) (*chatTradeProductCreateOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	name := strings.TrimSpace(in.Body.Name)
	description := strings.TrimSpace(in.Body.Description)
	price := in.Body.PriceCents
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 80 {
		return nil, tradeValidationError("name 长度必须在 1 到 80 之间", "body.name")
	}
	if utf8.RuneCountInString(description) > 500 {
		return nil, tradeValidationError("description 最长 500 字", "body.description")
	}
	if price < 1 || price > tradeMaxAmountCents {
		return nil, tradeValidationError("priceCents 必须在 1 到 100000000 之间", "body.priceCents")
	}
	schema, schemaErr := tradeValidateInputSchema(in.Body.InputSchema, "body.inputSchema")
	if schemaErr != nil {
		return nil, schemaErr
	}
	// Seller must have a registered trade key; the product snapshots the
	// seller's own publicKeyEnc. A caller-supplied publicKeyEnc must equal the
	// seller's registered key (never accept another user's key).
	key, keyErr := a.chatTradeRequireKey(ctx, snap.AccountID)
	if keyErr != nil {
		return nil, keyErr
	}
	publicKeyEnc := key.PublicKeyEnc
	if requested := strings.TrimSpace(in.Body.PublicKeyEnc); requested != "" {
		if requested != key.PublicKeyEnc {
			return nil, tradeValidationError("publicKeyEnc 必须等于卖家本人已注册的交易公钥", "body.publicKeyEnc").
				WithDetails(apierr.Detail{Message: "publicKeyEnc 与卖家已注册公钥不一致", Location: "body.publicKeyEnc"})
		}
		publicKeyEnc = requested
	}
	row, err := a.queries.InsertTradeProduct(ctx, sqlcgen.InsertTradeProductParams{
		ID:              randomUUIDv4(),
		SellerAccountID: snap.AccountID,
		Name:            name,
		Description:     description,
		PriceCents:      int32(price),
		InputSchema:     schema,
		PublicKeyEnc:    publicKeyEnc,
		Status:          "active",
	})
	if err != nil {
		return nil, internalError(a.logger, "trade create product", err)
	}
	if err := a.tradeAudit(ctx, a.queries, buildTradeAudit(ctx, snap, "trade.product.create", row.ID, "上架商品", map[string]any{
		"productId":  row.ID,
		"priceCents": int(row.PriceCents),
		"status":     row.Status,
	})); err != nil {
		return nil, internalError(a.logger, "trade create product audit", err)
	}
	dto := a.tradeProductDTOFromInsertRow(row)
	dto.SellerUsername = snap.Account.Username
	dto.SellerDisplayName = snap.Account.DisplayName
	// Re-read for sellerOnline consistency.
	if full, getErr := a.queries.GetTradeProductByID(ctx, row.ID); getErr == nil {
		dto = a.tradeProductDTOFromRow(full, a.tradeSellerOnline(ctx, full.ID, full.SellerAccountID))
	}
	out := &chatTradeProductCreateOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Product = dto
	return out, nil
}

func (a *api) chatTradeProductUpdate(ctx context.Context, in *chatTradeProductUpdateInput) (*chatTradeProductOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	productID := strings.ToLower(strings.TrimSpace(in.ID))
	if !tradeIDPattern.MatchString(productID) {
		return nil, tradeNotFound("商品不存在")
	}
	existing, err := a.queries.GetTradeProductByID(ctx, productID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("商品不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade update product load", err)
	}
	if existing.SellerAccountID != snap.AccountID {
		// Only the seller can see/update; do not leak existence to others.
		return nil, tradeNotFound("商品不存在")
	}
	name := existing.Name
	description := existing.Description
	price := int(existing.PriceCents)
	schema := existing.InputSchema
	status := existing.Status
	if in.Body.Name != nil {
		name = strings.TrimSpace(*in.Body.Name)
		if n := utf8.RuneCountInString(name); n < 1 || n > 80 {
			return nil, tradeValidationError("name 长度必须在 1 到 80 之间", "body.name")
		}
	}
	if in.Body.Description != nil {
		description = strings.TrimSpace(*in.Body.Description)
		if utf8.RuneCountInString(description) > 500 {
			return nil, tradeValidationError("description 最长 500 字", "body.description")
		}
	}
	if in.Body.PriceCents != nil {
		price = *in.Body.PriceCents
		if price < 1 || price > tradeMaxAmountCents {
			return nil, tradeValidationError("priceCents 必须在 1 到 100000000 之间", "body.priceCents")
		}
	}
	if len(in.Body.InputSchema) > 0 {
		validated, schemaErr := tradeValidateInputSchema(in.Body.InputSchema, "body.inputSchema")
		if schemaErr != nil {
			return nil, schemaErr
		}
		schema = validated
	}
	if in.Body.Status != nil {
		status = strings.TrimSpace(*in.Body.Status)
		if status != "active" && status != "unlisted" {
			return nil, tradeValidationError("status 只能是 active 或 unlisted", "body.status")
		}
	}
	row, err := a.queries.UpdateTradeProduct(ctx, sqlcgen.UpdateTradeProductParams{
		Name:         name,
		Description:  description,
		PriceCents:   int32(price),
		InputSchema:  schema,
		PublicKeyEnc: existing.PublicKeyEnc,
		Status:       status,
		ID:           productID,
	})
	if err != nil {
		return nil, internalError(a.logger, "trade update product", err)
	}
	if err := a.tradeAudit(ctx, a.queries, buildTradeAudit(ctx, snap, "trade.product.update", productID, "修改商品", map[string]any{
		"productId":  productID,
		"priceCents": int(row.PriceCents),
		"status":     row.Status,
	})); err != nil {
		return nil, internalError(a.logger, "trade update product audit", err)
	}
	full, getErr := a.queries.GetTradeProductByID(ctx, productID)
	if getErr != nil {
		return nil, internalError(a.logger, "trade update product reload", getErr)
	}
	out := &chatTradeProductOutput{CacheControl: "no-store"}
	out.Body.Product = a.tradeProductDTOFromRow(full, a.tradeSellerOnline(ctx, full.ID, full.SellerAccountID))
	return out, nil
}

func (a *api) chatTradeProductGet(ctx context.Context, in *chatTradeProductIDInput) (*chatTradeProductOutput, error) {
	if _, apiErr := a.chatRequireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	productID := strings.ToLower(strings.TrimSpace(in.ID))
	if !tradeIDPattern.MatchString(productID) {
		return nil, tradeNotFound("商品不存在")
	}
	row, err := a.queries.GetTradeProductByID(ctx, productID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("商品不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade get product", err)
	}
	out := &chatTradeProductOutput{CacheControl: "no-store"}
	out.Body.Product = a.tradeProductDTOFromRow(row, a.tradeSellerOnline(ctx, row.ID, row.SellerAccountID))
	return out, nil
}

// ---------------------------------------------------------------------------
// orders
// ---------------------------------------------------------------------------

func (a *api) chatTradeOrderCreate(ctx context.Context, in *chatTradeOrderCreateInput) (*chatTradeOrderCreateOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	buyerID := snap.AccountID
	productID := strings.ToLower(strings.TrimSpace(in.Body.ProductID))
	idemKey := strings.TrimSpace(in.Body.IdempotencyKey)
	if !tradeIDPattern.MatchString(productID) {
		return nil, tradeValidationError("productId 必须是商品 id", "body.productId")
	}
	if idemKey == "" || utf8.RuneCountInString(idemKey) > 128 {
		return nil, tradeValidationError("idempotencyKey 必填且最长 128 字符", "body.idempotencyKey")
	}
	inputCipher, cipherErr := tradeValidateEnvelope(in.Body.BuyerInputCipher, "body.buyerInputCipher")
	if cipherErr != nil {
		return nil, cipherErr
	}

	// Idempotent retry: return the existing order + its payment intent.
	if existing, err := a.queries.GetTradeOrderByIdempotency(ctx, sqlcgen.GetTradeOrderByIdempotencyParams{
		BuyerAccountID: buyerID, IdempotencyKey: idemKey,
	}); err == nil {
		return a.tradeOrderCreateResponseForExisting(ctx, snap, existing)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, internalError(a.logger, "trade order idempotency lookup", err)
	}

	product, err := a.queries.GetTradeProductByID(ctx, productID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("商品不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade order load product", err)
	}
	if product.Status != "active" {
		return nil, tradeValidationError("商品已下架", "body.productId")
	}
	if product.SellerAccountID == buyerID {
		return nil, tradeValidationError("不能购买自己的商品", "body.productId")
	}
	// Seller online gate: subscription on product:<id>:orders + active SSE.
	if !a.tradeSellerOnline(ctx, product.ID, product.SellerAccountID) {
		return nil, apierr.New(http.StatusConflict, apierr.CodeSellerOffline, "卖家当前不在线或未订阅订单主题，无法下单").
			WithHint("商品订单主题 product:" + product.ID + ":orders 需要卖家订阅并保持事件流连接").
			WithAction("请稍后再试或联系卖家")
	}
	// Buyer must have a registered key and sufficient points.
	if _, requireErr := a.chatTradeRequireKey(ctx, buyerID); requireErr != nil {
		return nil, requireErr
	}
	buyerBinding, bindErr := a.queries.GetMagpieUserKeyDetailByAccount(ctx, buyerID)
	if errors.Is(bindErr, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeInsufficientPoints, "积分不足，无法下单").
			WithHint("当前账号尚未绑定积分账户（余额 0）").
			WithDetails(apierr.Detail{Message: "当前账号尚未绑定积分账户", Location: "body.productId"})
	}
	if bindErr != nil {
		return nil, internalError(a.logger, "trade order load buyer binding", bindErr)
	}
	if int(buyerBinding.BalanceCents) < int(product.PriceCents) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeInsufficientPoints, "积分不足，无法下单").
			WithHint("当前可用积分不足以支付商品价格").
			WithDetails(apierr.Detail{
				Message:  "balanceCents=" + itoa64(int64(buyerBinding.BalanceCents)) + " < priceCents=" + itoa64(int64(product.PriceCents)),
				Location: "body.productId",
			})
	}
	if pending, err := a.queries.GetPendingTradeIntentByFrom(ctx, buyerID); err == nil {
		if pending.ExpiresAt.Valid && !pending.ExpiresAt.Time.After(time.Now()) {
			if _, expErr := a.queries.ExpireStaleTradeIntentsForFrom(ctx, buyerID); expErr != nil {
				return nil, internalError(a.logger, "trade order expire stale intents", expErr)
			}
		} else {
			return nil, existingIntentError(a.tradeIntentDTOFromRow(pendingRowFromPending(pending)))
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, internalError(a.logger, "trade order pending lookup", err)
	}

	nonce, nonceErr := tradeRandomNonce()
	if nonceErr != nil {
		return nil, internalError(a.logger, "trade order nonce", nonceErr)
	}
	orderID := randomUUIDv4()
	intentID := randomUUIDv4()
	expiresAt := time.Now().Add(tradeIntentTTL)
	memo := "order:" + orderID

	// Create order + payment intent atomically.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "trade order begin tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	orderRow, err := qtx.InsertTradeOrder(ctx, sqlcgen.InsertTradeOrderParams{
		ID:               orderID,
		ProductID:        product.ID,
		SellerAccountID:  product.SellerAccountID,
		BuyerAccountID:   buyerID,
		PriceCents:       product.PriceCents,
		BuyerInputCipher: inputCipher,
		IdempotencyKey:   &idemKey,
	})
	if err != nil {
		if isUniqueViolation(err) {
			if existing, lookupErr := a.queries.GetTradeOrderByIdempotency(ctx, sqlcgen.GetTradeOrderByIdempotencyParams{
				BuyerAccountID: buyerID, IdempotencyKey: idemKey,
			}); lookupErr == nil {
				return a.tradeOrderCreateResponseForExisting(ctx, snap, existing)
			}
		}
		return nil, internalError(a.logger, "trade order insert", err)
	}
	_, err = qtx.InsertTradeIntent(ctx, sqlcgen.InsertTradeIntentParams{
		ID:             intentID,
		Kind:           "payment",
		FromAccountID:  buyerID,
		ToAccountID:    product.SellerAccountID,
		AmountCents:    product.PriceCents,
		Memo:           memo,
		RefOrderID:     &orderID,
		ConfirmNonce:   nonce,
		ExpiresAt:      pgtype.Timestamptz{Time: expiresAt, Valid: true},
		IdempotencyKey: &idemKey,
	})
	if err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			if pending, pendingErr := a.queries.GetPendingTradeIntentByFrom(ctx, buyerID); pendingErr == nil {
				return nil, existingIntentError(a.tradeIntentDTOFromRow(pendingRowFromPending(pending)))
			}
			return nil, tradeConflict("已有未完成交易", apierr.CodeTradeActivePending)
		}
		return nil, internalError(a.logger, "trade order insert intent", err)
	}
	if _, err := qtx.UpdateTradeOrderRefIntent(ctx, sqlcgen.UpdateTradeOrderRefIntentParams{
		RefIntentID: intentID, ID: orderID,
	}); err != nil {
		return nil, internalError(a.logger, "trade order link intent", err)
	}
	if err := a.tradeAudit(ctx, qtx, buildTradeAudit(ctx, snap, "trade.order.create", orderID, "创建订单与支付意图", map[string]any{
		"orderId":    orderID,
		"productId":  product.ID,
		"intentId":   intentID,
		"priceCents": int(product.PriceCents),
	})); err != nil {
		return nil, internalError(a.logger, "trade order audit", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "trade order commit", err)
	}

	// Build response from committed rows (order + intent + seller counterparty).
	intentFullRow, err := a.queries.GetTradeIntentByID(ctx, intentID)
	if err != nil {
		return nil, internalError(a.logger, "trade order reload intent", err)
	}
	sellerAccount, err := a.queries.GetAccountByID(ctx, product.SellerAccountID)
	if err != nil {
		return nil, internalError(a.logger, "trade order load seller", err)
	}
	sellerKey, err := a.queries.GetTradeKeyByAccount(ctx, product.SellerAccountID)
	if err != nil {
		return nil, internalError(a.logger, "trade order load seller key", err)
	}
	orderView, orderViewErr := a.queries.GetTradeOrderByID(ctx, orderID)
	if orderViewErr != nil {
		return nil, internalError(a.logger, "trade order reload", orderViewErr)
	}
	_ = orderRow
	out := &chatTradeOrderCreateOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Order = a.tradeOrderDTOFromRow(orderView, buyerID)
	out.Body.Intent = a.tradeIntentFullFromRow(intentFullRow)
	out.Body.Counterparty = tradeCounterpartyDTO{
		AccountID:      sellerAccount.ID,
		Username:       sellerAccount.Username,
		DisplayName:    sellerAccount.DisplayName,
		PublicKeyEnc:   sellerKey.PublicKeyEnc,
		PublicKeySign:  sellerKey.PublicKeySign,
		KeyFingerprint: sellerKey.KeyFingerprint,
	}
	out.Body.Payment.AmountCents = int(product.PriceCents)
	out.Body.Payment.ToAccountID = product.SellerAccountID
	out.Body.Payment.ToUsername = sellerAccount.Username
	return out, nil
}

func (a *api) tradeOrderCreateResponseForExisting(ctx context.Context, snap session.Snapshot, existing sqlcgen.GetTradeOrderByIdempotencyRow) (*chatTradeOrderCreateOutput, error) {
	// Existing idempotent order: return current order + payment intent (if any).
	out := &chatTradeOrderCreateOutput{Status: http.StatusOK, CacheControl: "no-store"}
	baseRow := orderIdemToIDRow(existing)
	out.Body.Order = a.tradeOrderDTOFromRow(baseRow, snap.AccountID)
	if existing.RefIntentID != "" {
		if intentRow, err := a.queries.GetTradeIntentByID(ctx, existing.RefIntentID); err == nil {
			out.Body.Intent = a.tradeIntentFullFromRow(intentRow)
			out.Body.Payment.AmountCents = int(intentRow.AmountCents)
			out.Body.Payment.ToAccountID = intentRow.ToAccountID
			out.Body.Payment.ToUsername = intentRow.ToUsername
		}
		if sellerKey, err := a.queries.GetTradeKeyByAccount(ctx, existing.SellerAccountID); err == nil {
			out.Body.Counterparty = tradeCounterpartyDTO{
				AccountID:      existing.SellerAccountID,
				Username:       existing.SellerUsername,
				DisplayName:    existing.SellerDisplayName,
				PublicKeyEnc:   sellerKey.PublicKeyEnc,
				PublicKeySign:  sellerKey.PublicKeySign,
				KeyFingerprint: sellerKey.KeyFingerprint,
			}
		}
	}
	return out, nil
}

func orderIdemToIDRow(row sqlcgen.GetTradeOrderByIdempotencyRow) sqlcgen.GetTradeOrderByIDRow {
	return sqlcgen.GetTradeOrderByIDRow{
		ID: row.ID, ProductID: row.ProductID, ProductName: row.ProductName,
		SellerAccountID: row.SellerAccountID, SellerUsername: row.SellerUsername, SellerDisplayName: row.SellerDisplayName,
		BuyerAccountID: row.BuyerAccountID, BuyerUsername: row.BuyerUsername, BuyerDisplayName: row.BuyerDisplayName,
		PriceCents: row.PriceCents, Status: row.Status, RefIntentID: row.RefIntentID,
		BuyerInputCipher: row.BuyerInputCipher, DeliveryCipher: row.DeliveryCipher,
		BuyerPublicKeyEnc: row.BuyerPublicKeyEnc, CreatedAt: row.CreatedAt, PaidAt: row.PaidAt, DeliveredAt: row.DeliveredAt,
	}
}

func orderListToIDRow(row sqlcgen.ListTradeOrdersForAccountRow) sqlcgen.GetTradeOrderByIDRow {
	return sqlcgen.GetTradeOrderByIDRow{
		ID: row.ID, ProductID: row.ProductID, ProductName: row.ProductName,
		SellerAccountID: row.SellerAccountID, SellerUsername: row.SellerUsername, SellerDisplayName: row.SellerDisplayName,
		BuyerAccountID: row.BuyerAccountID, BuyerUsername: row.BuyerUsername, BuyerDisplayName: row.BuyerDisplayName,
		PriceCents: row.PriceCents, Status: row.Status, RefIntentID: row.RefIntentID,
		BuyerInputCipher: row.BuyerInputCipher, DeliveryCipher: row.DeliveryCipher,
		BuyerPublicKeyEnc: row.BuyerPublicKeyEnc, CreatedAt: row.CreatedAt, PaidAt: row.PaidAt, DeliveredAt: row.DeliveredAt,
	}
}

func (a *api) chatTradeOrdersList(ctx context.Context, in *chatTradeOrdersListInput) (*chatTradeOrdersListOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	role := strings.ToLower(strings.TrimSpace(in.Role))
	if role == "" {
		role = "all"
	}
	switch role {
	case "all", "buyer", "seller":
	default:
		return nil, tradeValidationError("role 只能是 all/buyer/seller", "query.role")
	}
	rows, err := a.queries.ListTradeOrdersForAccount(ctx, sqlcgen.ListTradeOrdersForAccountParams{
		Role: role, AccountID: snap.AccountID,
	})
	if err != nil {
		return nil, internalError(a.logger, "trade list orders", err)
	}
	out := &chatTradeOrdersListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]tradeOrderDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, a.tradeOrderDTOFromRow(orderListToIDRow(row), snap.AccountID))
	}
	return out, nil
}

func (a *api) chatTradeOrderGet(ctx context.Context, in *chatTradeOrderIDInput) (*chatTradeOrderGetOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	orderID := strings.ToLower(strings.TrimSpace(in.ID))
	if !tradeIDPattern.MatchString(orderID) {
		return nil, tradeNotFound("订单不存在")
	}
	row, err := a.queries.GetTradeOrderByID(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("订单不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade get order", err)
	}
	if row.BuyerAccountID != snap.AccountID && row.SellerAccountID != snap.AccountID {
		return nil, tradeNotFound("订单不存在")
	}
	out := &chatTradeOrderGetOutput{CacheControl: "no-store"}
	out.Body.Order = a.tradeOrderDTOFromRow(row, snap.AccountID)
	return out, nil
}

func (a *api) chatTradeOrderDeliveryGet(ctx context.Context, in *chatTradeOrderIDInput) (*chatTradeOrderDeliveryOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	orderID := strings.ToLower(strings.TrimSpace(in.ID))
	if !tradeIDPattern.MatchString(orderID) {
		return nil, tradeNotFound("订单不存在")
	}
	row, err := a.queries.GetTradeOrderByID(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("订单不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade get order delivery", err)
	}
	if row.BuyerAccountID != snap.AccountID {
		// Only the buyer may read delivery ciphertext; others see 404.
		return nil, tradeNotFound("订单不存在")
	}
	if row.Status != "delivered" || len(row.DeliveryCipher) == 0 || string(row.DeliveryCipher) == "null" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeOrderInvalidState, "订单尚未交付").
			WithHint("订单状态为 " + row.Status + "，卖家发货后才可读取密文")
	}
	out := &chatTradeOrderDeliveryOutput{CacheControl: "no-store"}
	out.Body.OrderID = row.ID
	out.Body.DeliveryCipher = row.DeliveryCipher
	return out, nil
}

func (a *api) chatTradeOrderDeliver(ctx context.Context, in *chatTradeOrderDeliverInput) (*chatTradeOrderDeliverOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	orderID := strings.ToLower(strings.TrimSpace(in.ID))
	if !tradeIDPattern.MatchString(orderID) {
		return nil, tradeNotFound("订单不存在")
	}
	deliveryCipher, cipherErr := tradeValidateEnvelope(in.Body.DeliveryCipher, "body.deliveryCipher")
	if cipherErr != nil {
		return nil, cipherErr
	}
	idemKey := strings.TrimSpace(in.Body.IdempotencyKey)
	if utf8.RuneCountInString(idemKey) > 128 {
		return nil, tradeValidationError("idempotencyKey 最长 128 字符", "body.idempotencyKey")
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "trade deliver begin tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	row, err := qtx.GetTradeOrderByIDForUpdate(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("订单不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade deliver lock order", err)
	}
	if row.SellerAccountID != snap.AccountID {
		return nil, tradeNotFound("订单不存在")
	}
	if row.Status == "delivered" {
		// Idempotent repeat: return the already-delivered order.
		out := &chatTradeOrderDeliverOutput{CacheControl: "no-store"}
		out.Body.Order = a.tradeOrderDTOFromRows(row, snap.AccountID)
		return out, nil
	}
	if row.Status != "paid" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeOrderInvalidState, "订单当前状态不可发货").
			WithHint("仅 paid 状态的订单可以发货（当前 " + row.Status + "）")
	}
	delivered, err := qtx.MarkTradeOrderDelivered(ctx, sqlcgen.MarkTradeOrderDeliveredParams{
		DeliveryCipher: deliveryCipher, ID: orderID,
	})
	if err != nil {
		return nil, internalError(a.logger, "trade deliver mark order", err)
	}
	row.Status = delivered.Status
	row.DeliveryCipher = delivered.DeliveryCipher
	row.DeliveredAt = delivered.DeliveredAt

	// Event: order.delivered to order:<id>, buyer account, and product topic.
	deliveredAt := delivered.DeliveredAt.Time.UTC().Format(time.RFC3339Nano)
	orderPayload, _ := json.Marshal(map[string]any{
		"type":           "order.delivered",
		"orderId":        row.ID,
		"productId":      row.ProductID,
		"deliveryCipher": json.RawMessage(deliveryCipher),
		"deliveredAt":    deliveredAt,
	})
	productPayload, _ := json.Marshal(map[string]any{
		"type":        "order.delivered",
		"orderId":     row.ID,
		"productId":   row.ProductID,
		"deliveredAt": deliveredAt,
	})
	events := make([]tradeEventEnvelope, 0, 3)
	for _, spec := range []struct {
		topic string
		scope string
		data  json.RawMessage
	}{
		{"order:" + row.ID, "", orderPayload},
		{"account:" + row.BuyerAccountID, row.BuyerAccountID, orderPayload},
		{"product:" + row.ProductID + ":orders", "", productPayload},
	} {
		ev, evErr := tradeInsertEvent(ctx, qtx, spec.topic, spec.scope, spec.data)
		if evErr != nil {
			return nil, internalError(a.logger, "trade deliver event", evErr)
		}
		events = append(events, ev)
	}
	if err := a.tradeAudit(ctx, qtx, buildTradeAudit(ctx, snap, "trade.order.deliver", orderID, "订单发货", map[string]any{
		"orderId":           orderID,
		"productId":         row.ProductID,
		"deliveryCipherLen": len(deliveryCipher),
		"idempotencyKeySet": idemKey != "",
	})); err != nil {
		return nil, internalError(a.logger, "trade deliver audit", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "trade deliver commit", err)
	}
	a.tradeBroadcastEvents(ctx, events)

	out := &chatTradeOrderDeliverOutput{CacheControl: "no-store"}
	out.Body.Order = a.tradeOrderDTOFromRows(row, snap.AccountID)
	return out, nil
}
