package cmd

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Hive PAY 商品货架：上架商品（名称/分类/描述/缩略图/价格/可选到账积分/状态/排序）。
// 商品不含二维码池字段：池由应用绑定渠道的统一按金额收款码（amountQrCodes）按
// 价格 ±0.10 元动态过滤，DTO 只回计数 qrPoolCount / qrPoolAvailable。

func payProductHeader() []string {
	return []string{"ID", "APPID", "CATEGORY", "NAME", "PRICE", "CREDITS", "STATUS", "SORT", "QRPOOL", "QRPOOLAVAIL"}
}

func payProductRow(item map[string]any) []string {
	credits := ""
	if v, ok := item["creditsCents"].(float64); ok {
		credits = strconv.FormatInt(int64(v), 10)
	}
	return []string{
		payString(item["id"]),
		payString(item["appId"]),
		payString(item["category"]),
		payString(item["name"]),
		payString(item["priceCents"]),
		credits,
		payString(item["status"]),
		payString(item["sortOrder"]),
		payString(item["qrPoolCount"]),
		payString(item["qrPoolAvailable"]),
	}
}

func newPayProductsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "products", Short: "商品货架（上架商品 / 动态二维码池计数）"}
	command.AddCommand(
		newPayProductsListCommand(a),
		newPayProductsGetCommand(a),
		newPayProductsCreateCommand(a),
		newPayProductsUpdateCommand(a),
		newPayProductsDeleteCommand(a),
	)
	return command
}

func newPayProductsListCommand(a *App) *cobra.Command {
	var (
		appID    string
		category string
		status   string
		limit    int
		offset   int
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出商品（GET /api/pay/products）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := []string{}
			if appID != "" {
				query = append(query, "appId="+strings.TrimSpace(appID))
			}
			if category != "" {
				query = append(query, "category="+strings.TrimSpace(category))
			}
			if status != "" {
				query = append(query, "status="+strings.TrimSpace(status))
			}
			if limit > 0 {
				query = append(query, "limit="+strconv.Itoa(limit))
			}
			if offset > 0 {
				query = append(query, "offset="+strconv.Itoa(offset))
			}
			path := "/api/pay/products"
			if len(query) > 0 {
				path += "?" + strings.Join(query, "&")
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			items, _ := objectOf(value)["items"].([]any)
			rows := make([][]string, 0, len(items))
			for _, raw := range items {
				rows = append(rows, payProductRow(objectOf(raw)))
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.Table(a.Out, payProductHeader(), rows)
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&appID, "app-id", "", "应用 id 过滤")
	flags.StringVar(&category, "category", "", "分类过滤（如 chat-points）")
	flags.StringVar(&status, "status", "", "状态过滤：listed|unlisted")
	flags.IntVar(&limit, "limit", 0, "每页条数（默认 50，≤200）")
	flags.IntVar(&offset, "offset", 0, "偏移量")
	return command
}

func newPayProductsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <productId>",
		Short: "读取商品（GET /api/pay/products/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, payPath("products", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, payProductDetailRows(objectOf(value)["product"]))
			})
		},
	}
}

func payProductDetailRows(value any) [][2]string {
	item := objectOf(value)
	return [][2]string{
		{"ID", payString(item["id"])},
		{"APPID", payString(item["appId"])},
		{"APPNAME", payString(item["appName"])},
		{"CATEGORY", payString(item["category"])},
		{"NAME", payString(item["name"])},
		{"DESCRIPTION", payString(item["description"])},
		{"THUMBNAILURL", payString(item["thumbnailUrl"])},
		{"PRICECENTS", payString(item["priceCents"])},
		{"CREDITSCENTS", payString(item["creditsCents"])},
		{"STATUS", payString(item["status"])},
		{"SORTORDER", payString(item["sortOrder"])},
		{"QRPOOLCOUNT", payString(item["qrPoolCount"])},
		{"QRPOOLAVAILABLE", payString(item["qrPoolAvailable"])},
	}
}

func newPayProductsCreateCommand(a *App) *cobra.Command {
	var (
		appID        string
		category     string
		name         string
		description  string
		thumbnailURL string
		priceCents   int64
		creditsCents int
		status       string
		sortOrder    int
		yes          bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "创建商品（POST /api/pay/products）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(appID) == "" || strings.TrimSpace(category) == "" || strings.TrimSpace(name) == "" || priceCents <= 0 {
				return newUsageError("需要 --app-id、--category、--name 与 --price-cents")
			}
			if err := a.confirmDestructive("创建商品", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{
				"appId":      strings.TrimSpace(appID),
				"category":   strings.TrimSpace(category),
				"name":       strings.TrimSpace(name),
				"priceCents": priceCents,
			}
			if description != "" {
				body["description"] = description
			}
			if strings.TrimSpace(thumbnailURL) != "" {
				body["thumbnailUrl"] = strings.TrimSpace(thumbnailURL)
			}
			if cmd.Flags().Changed("credits-cents") {
				body["creditsCents"] = creditsCents
			}
			if status != "" {
				body["status"] = status
			}
			if cmd.Flags().Changed("sort-order") {
				body["sortOrder"] = sortOrder
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/pay/products", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, payProductDetailRows(objectOf(value)["product"]))
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&appID, "app-id", "", "归属交易应用行 id（必填）")
	flags.StringVar(&category, "category", "", "分类（如 chat-points；必填）")
	flags.StringVar(&name, "name", "", "商品名称（1..80 字；必填）")
	flags.StringVar(&description, "description", "", "描述（≤500 字）")
	flags.StringVar(&thumbnailURL, "thumbnail-url", "", "缩略图 https URL（8..500 字符）")
	flags.Int64Var(&priceCents, "price-cents", 0, "原价（人民币分，11..9999999998；必填）")
	flags.IntVar(&creditsCents, "credits-cents", 0, "到账积分（可选，1..100000000）")
	flags.StringVar(&status, "status", "", "状态 listed|unlisted（默认 listed）")
	flags.IntVar(&sortOrder, "sort-order", 0, "排序（默认 0）")
	addYesFlag(command, &yes)
	return command
}

func newPayProductsUpdateCommand(a *App) *cobra.Command {
	var (
		category     string
		name         string
		description  string
		thumbnailURL string
		priceCents   int64
		creditsCents int
		status       string
		sortOrder    int
		clearCredits bool
		clearThumb   bool
		yes          bool
	)
	command := &cobra.Command{
		Use:   "update <productId>",
		Short: "更新商品（PUT /api/pay/products/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			if !flags.Changed("category") && !flags.Changed("name") && !flags.Changed("description") &&
				!flags.Changed("thumbnail-url") && !flags.Changed("price-cents") && !flags.Changed("credits-cents") &&
				!flags.Changed("status") && !flags.Changed("sort-order") && !clearCredits && !clearThumb {
				return newUsageError("至少提供一个要修改的字段")
			}
			if err := a.confirmDestructive("更新商品", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{}
			if flags.Changed("category") {
				body["category"] = strings.TrimSpace(category)
			}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("description") {
				body["description"] = description
			}
			if flags.Changed("thumbnail-url") {
				body["thumbnailUrl"] = strings.TrimSpace(thumbnailURL)
			}
			if clearThumb {
				body["thumbnailUrl"] = ""
			}
			if flags.Changed("price-cents") {
				body["priceCents"] = priceCents
			}
			if flags.Changed("credits-cents") {
				body["creditsCents"] = creditsCents
			}
			if clearCredits {
				body["creditsCents"] = -1
			}
			if flags.Changed("status") {
				body["status"] = status
			}
			if flags.Changed("sort-order") {
				body["sortOrder"] = sortOrder
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, payPath("products", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, payProductDetailRows(objectOf(value)["product"]))
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&category, "category", "", "分类")
	flags.StringVar(&name, "name", "", "商品名称")
	flags.StringVar(&description, "description", "", "描述")
	flags.StringVar(&thumbnailURL, "thumbnail-url", "", "缩略图 https URL；传空字符串清除")
	flags.Int64Var(&priceCents, "price-cents", 0, "原价（分）")
	flags.IntVar(&creditsCents, "credits-cents", 0, "到账积分（-1 清除）")
	flags.StringVar(&status, "status", "", "状态 listed|unlisted")
	flags.IntVar(&sortOrder, "sort-order", 0, "排序")
	flags.BoolVar(&clearCredits, "clear-credits", false, "清除到账积分")
	flags.BoolVar(&clearThumb, "clear-thumbnail", false, "清除缩略图")
	addYesFlag(command, &yes)
	return command
}

func newPayProductsDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <productId>",
		Short: "删除商品（DELETE /api/pay/products/{id}；被充值订单引用时 409，可改为下架）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("删除商品", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, payPath("products", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"OK", payString(objectOf(value)["ok"])}})
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

var _ = json.Valid
