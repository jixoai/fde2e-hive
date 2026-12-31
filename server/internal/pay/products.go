package pay

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	kitamount "github.com/jixoai/pay-kit/amount"
)

// Product statuses.
const (
	ProductStatusListed   = "listed"
	ProductStatusUnlisted = "unlisted"
)

// ProductTailRange is the signed tail range around a product's price:
// payable ∈ [price-10, price+10] cents (lucky red packet discount or fee).
const (
	ProductTailMinSlot = int64(kitamount.MinTailSlot) // -10
	ProductTailMaxSlot = int64(kitamount.MaxTailSlot) // +10
)

// Product is the projection of one pay_products row plus its dynamic QR pool
// counters (the pool is never stored on the product; it is filtered from the
// app's bound channels' unified amountQrCodes by [price-10, price+10]).
type Product struct {
	ID           string    `json:"id"`
	AppID        string    `json:"appId"`
	Category     string    `json:"category"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	ThumbnailURL *string   `json:"thumbnailUrl,omitempty"`
	PriceCents   int64     `json:"priceCents"`
	CreditsCents *int      `json:"creditsCents,omitempty"`
	Status       string    `json:"status"`
	SortOrder    int       `json:"sortOrder"`
	QRPoolCount  int       `json:"qrPoolCount"`
	QRPoolAvail  int       `json:"qrPoolAvailable"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// ProductInput describes a product create/update payload. Pool fields are
// intentionally absent: the pool is always derived.
type ProductInput struct {
	AppID        string
	Category     string
	Name         string
	Description  string
	ThumbnailURL *string
	PriceCents   int64
	CreditsCents *int
	Status       string
	SortOrder    int
}

// ProductPatch updates an existing product; nil fields keep their value.
type ProductPatch struct {
	Category     *string
	Name         *string
	Description  *string
	ThumbnailURL *string // empty string clears
	PriceCents   *int64
	CreditsCents *int // negative clears
	Status       *string
	SortOrder    *int
}

// ProductFilter filters ListProducts.
type ProductFilter struct {
	AppID    *string
	Category string
	Status   string
	Limit    int
	Offset   int
}

// ProductQRPool is the dynamic QR pool for one product price: the amount
// range [price+MinTail, price+MaxTail] intersect the app's bound active
// channels' amountQrCodes. Total is the configured code count in range,
// Available is the subset currently not occupied/cooling.
type ProductQRPool struct {
	Total     int
	Available int
	Amounts   map[int64]string
}

const productColumns = `p.id::text, p.app_id::text, p.category, p.name, p.description, p.thumbnail_url, p.price_cents,
	p.credits_cents, p.status, p.sort_order, p.created_at, p.updated_at`

func scanProduct(row pgx.Row) (Product, error) {
	var out Product
	var thumb pgtype.Text
	var credits pgtype.Int4
	if err := row.Scan(&out.ID, &out.AppID, &out.Category, &out.Name, &out.Description, &thumb, &out.PriceCents,
		&credits, &out.Status, &out.SortOrder, &out.CreatedAt, &out.UpdatedAt); err != nil {
		return Product{}, err
	}
	if thumb.Valid {
		v := thumb.String
		out.ThumbnailURL = &v
	}
	if credits.Valid {
		v := int(credits.Int32)
		out.CreditsCents = &v
	}
	return out, nil
}

// validateProductInput normalizes and validates a product payload.
func validateProductInput(in *ProductInput) error {
	if !isUUID(in.AppID) {
		return errNotFound("应用")
	}
	in.Category = strings.ToLower(strings.TrimSpace(in.Category))
	if !productCategoryRE.MatchString(in.Category) {
		return errInvalid("商品分类须为 1..40 位小写字母/数字/_/-")
	}
	in.Name = strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(in.Name); n < 1 || n > 80 || strings.ContainsAny(in.Name, "\r\n\t") {
		return errInvalid("商品名称须为 1..80 个字符且不含控制字符")
	}
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > 500 {
		return errInvalid("商品描述不能超过 500 字")
	}
	if in.ThumbnailURL != nil {
		v := strings.TrimSpace(*in.ThumbnailURL)
		if v == "" {
			in.ThumbnailURL = nil
		} else {
			if len(v) < 8 || len(v) > 500 || !strings.HasPrefix(v, "https://") || strings.ContainsAny(v, " \t\r\n") {
				return errInvalid("商品缩略图 URL 须为 https 地址（8..500 字符）")
			}
			in.ThumbnailURL = &v
		}
	}
	if in.PriceCents < 11 || in.PriceCents > kitamount.MaxCents {
		return errInvalid("商品价格须在 11 到 9999999998 分之间")
	}
	if in.CreditsCents != nil {
		if *in.CreditsCents < 1 || *in.CreditsCents > 100000000 {
			return errInvalid("到账积分须在 1 到 100000000 之间")
		}
	}
	in.Status = strings.TrimSpace(in.Status)
	if in.Status == "" {
		in.Status = ProductStatusListed
	}
	if in.Status != ProductStatusListed && in.Status != ProductStatusUnlisted {
		return errInvalid("商品状态无效")
	}
	if in.SortOrder < -1000000 || in.SortOrder > 1000000 {
		return errInvalid("商品排序超出范围")
	}
	return nil
}

// CreateProduct inserts one product and writes the audit event.
func (s *Store) CreateProduct(ctx context.Context, in ProductInput, actor Actor) (Product, error) {
	if err := validateProductInput(&in); err != nil {
		return Product{}, err
	}
	var out Product
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var appStatus string
		err := tx.QueryRow(ctx, `SELECT status FROM pay_apps WHERE id = $1::uuid`, in.AppID).Scan(&appStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("应用")
		}
		if err != nil {
			return errInternal("读取应用失败")
		}
		if appStatus == AppStatusDisabled {
			return errInvalid("应用已停用，不能创建商品")
		}
		var id string
		err = tx.QueryRow(ctx, `
			INSERT INTO pay_products (app_id, category, name, description, thumbnail_url, price_cents, credits_cents, status, sort_order)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING id::text`,
			in.AppID, in.Category, in.Name, in.Description, in.ThumbnailURL, in.PriceCents, in.CreditsCents, in.Status, in.SortOrder).Scan(&id)
		if err != nil {
			if isUniqueViolation(err) {
				return errConflict(CodeConflict, "同应用同分类下已有同名商品")
			}
			return errInternal("创建商品失败")
		}
		row := tx.QueryRow(ctx, `SELECT `+productColumns+` FROM pay_products p WHERE p.id = $1::uuid`, id)
		product, serr := scanProduct(row)
		if serr != nil {
			return errInternal("读取商品失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.product.created", "创建商品", "pay_product", product.ID, audit.SeverityInfo, map[string]any{
			"productId": product.ID, "appId": product.AppID, "category": product.Category, "name": product.Name,
			"priceCents": product.PriceCents, "creditsCents": creditsValue(product.CreditsCents), "status": product.Status,
		}); err != nil {
			return err
		}
		out = product
		return nil
	})
	if txErr != nil {
		return Product{}, txErr
	}
	return out, nil
}

// UpdateProduct applies a patch and audits the change.
func (s *Store) UpdateProduct(ctx context.Context, id string, patch ProductPatch, actor Actor) (Product, error) {
	if !isUUID(id) {
		return Product{}, errNotFound("商品")
	}
	var out Product
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		current, err := scanProduct(tx.QueryRow(ctx, `SELECT `+productColumns+` FROM pay_products p WHERE p.id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("商品")
		}
		if err != nil {
			return errInternal("读取商品失败")
		}
		in := ProductInput{
			AppID:        current.AppID,
			Category:     current.Category,
			Name:         current.Name,
			Description:  current.Description,
			ThumbnailURL: current.ThumbnailURL,
			PriceCents:   current.PriceCents,
			CreditsCents: current.CreditsCents,
			Status:       current.Status,
			SortOrder:    current.SortOrder,
		}
		if patch.Category != nil {
			in.Category = *patch.Category
		}
		if patch.Name != nil {
			in.Name = *patch.Name
		}
		if patch.Description != nil {
			in.Description = *patch.Description
		}
		if patch.ThumbnailURL != nil {
			v := strings.TrimSpace(*patch.ThumbnailURL)
			if v == "" {
				in.ThumbnailURL = nil
			} else {
				in.ThumbnailURL = &v
			}
		}
		if patch.PriceCents != nil {
			in.PriceCents = *patch.PriceCents
		}
		if patch.CreditsCents != nil {
			if *patch.CreditsCents < 0 {
				in.CreditsCents = nil
			} else {
				v := *patch.CreditsCents
				in.CreditsCents = &v
			}
		}
		if patch.Status != nil {
			in.Status = *patch.Status
		}
		if patch.SortOrder != nil {
			in.SortOrder = *patch.SortOrder
		}
		if err := validateProductInput(&in); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE pay_products
			   SET category = $2, name = $3, description = $4, thumbnail_url = $5, price_cents = $6,
			       credits_cents = $7, status = $8, sort_order = $9, updated_at = now()
			 WHERE id = $1::uuid`,
			id, in.Category, in.Name, in.Description, in.ThumbnailURL, in.PriceCents, in.CreditsCents, in.Status, in.SortOrder); err != nil {
			if isUniqueViolation(err) {
				return errConflict(CodeConflict, "同应用同分类下已有同名商品")
			}
			return errInternal("更新商品失败")
		}
		updated, serr := scanProduct(tx.QueryRow(ctx, `SELECT `+productColumns+` FROM pay_products p WHERE p.id = $1::uuid`, id))
		if serr != nil {
			return errInternal("读取商品失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.product.updated", "更新商品", "pay_product", id, audit.SeverityInfo, map[string]any{
			"productId": updated.ID, "appId": updated.AppID, "category": updated.Category, "name": updated.Name,
			"priceCents": updated.PriceCents, "creditsCents": creditsValue(updated.CreditsCents), "status": updated.Status,
		}); err != nil {
			return err
		}
		out = updated
		return nil
	})
	if txErr != nil {
		return Product{}, txErr
	}
	return out, nil
}

// DeleteProduct removes a product row. Products referenced by recharge orders
// (ON DELETE RESTRICT) cannot be deleted; callers unlist them instead.
func (s *Store) DeleteProduct(ctx context.Context, id string, actor Actor) error {
	if !isUUID(id) {
		return errNotFound("商品")
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		product, err := scanProduct(tx.QueryRow(ctx, `SELECT `+productColumns+` FROM pay_products p WHERE p.id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("商品")
		}
		if err != nil {
			return errInternal("读取商品失败")
		}
		var referenced bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM chat_recharge_orders WHERE product_id = $1::uuid)`, id).Scan(&referenced); err != nil {
			return errInternal("检查商品引用失败")
		}
		if referenced {
			return errConflict(CodeConflict, "商品已被充值订单引用，不能删除（可下架）")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM pay_products WHERE id = $1::uuid`, id); err != nil {
			return errInternal("删除商品失败")
		}
		return s.auditTx(ctx, tx, actor, "pay.product.deleted", "删除商品", "pay_product", id, audit.SeverityInfo, map[string]any{
			"productId": product.ID, "appId": product.AppID, "category": product.Category, "name": product.Name,
		})
	})
}

// GetProduct reads one product by id (without pool counters).
func (s *Store) GetProduct(ctx context.Context, id string) (Product, error) {
	if !isUUID(id) {
		return Product{}, errNotFound("商品")
	}
	product, err := scanProduct(s.pool.QueryRow(ctx, `SELECT `+productColumns+` FROM pay_products p WHERE p.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Product{}, errNotFound("商品")
	}
	if err != nil {
		return Product{}, errInternal("读取商品失败")
	}
	return product, nil
}

// ListProducts returns products matching the filter (without pool counters).
func (s *Store) ListProducts(ctx context.Context, filter ProductFilter) ([]Product, error) {
	where := []string{"TRUE"}
	args := []any{}
	add := func(clause string, value any) {
		args = append(args, value)
		where = append(where, strings.ReplaceAll(clause, "?", "$"+itoa64(int64(len(args)))))
	}
	if filter.AppID != nil && strings.TrimSpace(*filter.AppID) != "" {
		if !isUUID(*filter.AppID) {
			return []Product{}, nil
		}
		add("p.app_id = ?::uuid", strings.TrimSpace(*filter.AppID))
	}
	if c := strings.ToLower(strings.TrimSpace(filter.Category)); c != "" {
		add("p.category = ?", c)
	}
	if st := strings.TrimSpace(filter.Status); st != "" {
		if st != ProductStatusListed && st != ProductStatusUnlisted {
			return nil, errInvalid("商品状态无效")
		}
		add("p.status = ?", st)
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	query := `SELECT ` + productColumns + ` FROM pay_products p WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY p.sort_order DESC, p.created_at DESC, p.id LIMIT $` + itoa64(int64(len(args)-1)) + ` OFFSET $` + itoa64(int64(len(args)))
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, errInternal("读取商品列表失败")
	}
	defer rows.Close()
	out := make([]Product, 0)
	for rows.Next() {
		product, serr := scanProduct(rows)
		if serr != nil {
			return nil, errInternal("读取商品列表失败")
		}
		out = append(out, product)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取商品列表失败")
	}
	return out, nil
}

// ProductQRAmounts returns the sorted candidate payable amounts (price signed
// tail range [-10..+10], negative first) that have a per-amount QR code in
// any of the app's enabled active channels' unified amountQrCodes library.
// Channels are considered in binding order; the first payload wins for a
// duplicate amount.
func (s *Store) ProductQRAmounts(ctx context.Context, appID string, priceCents int64) ([]int64, map[int64]string, error) {
	channelIDs, err := s.AppEnabledChannelIDs(ctx, appID)
	if err != nil {
		return nil, nil, err
	}
	codes := map[int64]string{}
	low := priceCents + ProductTailMinSlot
	if low < 1 {
		low = 1
	}
	high := priceCents + ProductTailMaxSlot
	for _, channelID := range channelIDs {
		lib, cerr := s.ChannelAmountQRCodes(ctx, channelID)
		if cerr != nil {
			return nil, nil, cerr
		}
		for cents, payload := range lib {
			if cents < low || cents > high {
				continue
			}
			if _, exists := codes[cents]; !exists {
				codes[cents] = payload
			}
		}
	}
	if len(codes) == 0 {
		return nil, codes, nil
	}
	amounts := make([]int64, 0, len(codes))
	// Ordered by signed offset: -1..-10 (largest discount first), 0, +1..+10.
	for mag := int64(1); mag <= -ProductTailMinSlot; mag++ {
		if _, ok := codes[priceCents-mag]; ok {
			amounts = append(amounts, priceCents-mag)
		}
	}
	if _, ok := codes[priceCents]; ok {
		amounts = append(amounts, priceCents)
	}
	for mag := int64(1); mag <= ProductTailMaxSlot; mag++ {
		if _, ok := codes[priceCents+mag]; ok {
			amounts = append(amounts, priceCents+mag)
		}
	}
	return amounts, codes, nil
}

// CountProductQRPool computes the dynamic pool counters for (appID, priceCents
// relative to the channels) at the current time: configured codes in range and
// how many are currently free (no active slot and no cooldown).
func (s *Store) CountProductQRPool(ctx context.Context, appID string, priceCents int64, now time.Time) (total int, available int, err error) {
	if now.IsZero() {
		now = s.now()
	}
	channelIDs, cerr := s.AppEnabledChannelIDs(ctx, appID)
	if cerr != nil {
		return 0, 0, cerr
	}
	low := priceCents + ProductTailMinSlot
	if low < 1 {
		low = 1
	}
	high := priceCents + ProductTailMaxSlot
	seen := map[int64]bool{}
	for _, channelID := range channelIDs {
		lib, lerr := s.ChannelAmountQRCodes(ctx, channelID)
		if lerr != nil {
			return 0, 0, lerr
		}
		for cents := range lib {
			if cents >= low && cents <= high {
				seen[cents] = true
			}
		}
	}
	total = len(seen)
	for cents := range seen {
		busy := false
		for _, channelID := range channelIDs {
			b, berr := s.ChannelAmountBusy(ctx, channelID, cents, now)
			if berr != nil {
				return 0, 0, berr
			}
			if !b {
				busy = false
				// Free on at least one channel is enough to allocate there.
				break
			}
			busy = true
		}
		if !busy {
			available++
		}
	}
	return total, available, nil
}

// AttachProductPool fills the dynamic pool counters on one product.
func (s *Store) AttachProductPool(ctx context.Context, product Product, now time.Time) Product {
	total, avail, err := s.CountProductQRPool(ctx, product.AppID, product.PriceCents, now)
	if err != nil {
		// Pool counters are display-only; a count failure degrades to zero.
		product.QRPoolCount = 0
		product.QRPoolAvail = 0
		return product
	}
	product.QRPoolCount = total
	product.QRPoolAvail = avail
	return product
}

var productCategoryRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

func creditsValue(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

// ProductQRCandidate is one concrete (channel, payable amount) that can be
// allocated for a product QR-pool order.
type ProductQRCandidate struct {
	ChannelID   string
	AmountCents int64
}

// ProductQRCandidates returns the ordered allocatable (channel, amount)
// candidates for a product: amounts in signed tail order (-1..-10, 0, +1..+10)
// that exist in at least one enabled active channel's amountQrCodes, each
// paired with the channels that configure that code in binding order.
func (s *Store) ProductQRCandidates(ctx context.Context, appID string, priceCents int64) ([]ProductQRCandidate, error) {
	channelIDs, err := s.AppEnabledChannelIDs(ctx, appID)
	if err != nil {
		return nil, err
	}
	libs := make([]map[int64]string, len(channelIDs))
	for i, channelID := range channelIDs {
		lib, cerr := s.ChannelAmountQRCodes(ctx, channelID)
		if cerr != nil {
			return nil, cerr
		}
		libs[i] = lib
	}
	low := priceCents + ProductTailMinSlot
	if low < 1 {
		low = 1
	}
	high := priceCents + ProductTailMaxSlot
	present := map[int64]bool{}
	for _, lib := range libs {
		for cents := range lib {
			if cents >= low && cents <= high {
				present[cents] = true
			}
		}
	}
	ordered := make([]int64, 0, len(present))
	for mag := int64(1); mag <= -ProductTailMinSlot; mag++ {
		if present[priceCents-mag] {
			ordered = append(ordered, priceCents-mag)
		}
	}
	if present[priceCents] {
		ordered = append(ordered, priceCents)
	}
	for mag := int64(1); mag <= ProductTailMaxSlot; mag++ {
		if present[priceCents+mag] {
			ordered = append(ordered, priceCents+mag)
		}
	}
	out := make([]ProductQRCandidate, 0, len(ordered)*len(channelIDs))
	for _, amount := range ordered {
		for i, channelID := range channelIDs {
			if _, ok := libs[i][amount]; ok {
				out = append(out, ProductQRCandidate{ChannelID: channelID, AmountCents: amount})
			}
		}
	}
	return out, nil
}
