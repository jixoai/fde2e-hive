package cmd

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Contact-hub commands (contact submissions / subscriptions / export).
// `hive contact submit` is the anonymous public form endpoint (no credential
// sent); the rest are admin-console operations (contact:* capabilities).
func newContactCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "contact",
		Short: "联系线索（公开表单提交、管理员线索列表/状态/导出/订阅）",
	}
	command.AddCommand(
		newContactSubmitCommand(a),
		newContactListCommand(a),
		newContactSetStatusCommand(a),
		newContactExportCommand(a),
		newContactSubscriptionsCommand(a),
	)
	return command
}

// ---------------------------------------------------------------------------
// public submit
// ---------------------------------------------------------------------------

func newContactSubmitCommand(a *App) *cobra.Command {
	var (
		company         string
		industry        string
		contact         string
		contactName     string
		scale           string
		topics          []string
		openA           string
		openB           string
		profileCompany  string
		profileRole     string
		profileIndustry string
		dataPath        string
	)
	command := &cobra.Command{
		Use:   "submit",
		Short: "提交联系表单（匿名，POST /api/contact）",
		Long: `官网 contact-us 表单入口（无需登录、不发送任何凭据）。
个人线索（industry=个人联系 或 openB 含 page=contact-personal）必须填写公司/联系方式/留言。
可用 --data @file.json 直接提供完整表单对象。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var body map[string]any
			if strings.TrimSpace(dataPath) != "" {
				raw, err := readJSONFlag(dataPath, "data")
				if err != nil {
					return err
				}
				body, _ = raw.(map[string]any)
			} else {
				body = map[string]any{}
			}
			setIf := func(key, value string) {
				if v := strings.TrimSpace(value); v != "" {
					body[key] = v
				}
			}
			setIf("company", company)
			setIf("industry", industry)
			setIf("contact", contact)
			setIf("contactName", contactName)
			setIf("scale", scale)
			setIf("openA", openA)
			setIf("openB", openB)
			setIf("profileCompany", profileCompany)
			setIf("profileRole", profileRole)
			setIf("profileIndustry", profileIndustry)
			if len(topics) > 0 {
				body["topics"] = topics
			}
			if len(body) == 0 {
				return newUsageError("至少提供一个表单字段（或 --data @file.json）")
			}
			r, err := a.resolve()
			if err != nil {
				return err
			}
			client := a.apiClient(r, "")
			value, err := a.callAPI(cmd.Context(), client, http.MethodPost, "/api/contact", body)
			if err != nil {
				return err
			}
			return a.renderValue(r, value, "table", func() error {
				return writeDetailTable(a.Out, tokenAPIRows(objectOf(value), "ok", "id"))
			})
		},
	}
	command.Flags().StringVar(&company, "company", "", "公司或昵称")
	command.Flags().StringVar(&industry, "industry", "", "行业（个人联系填写「个人联系」）")
	command.Flags().StringVar(&contact, "contact", "", "联系方式（电话/微信/邮箱）")
	command.Flags().StringVar(&contactName, "contact-name", "", "联系人")
	command.Flags().StringVar(&scale, "scale", "", "团队规模")
	command.Flags().StringArrayVar(&topics, "topic", nil, "关注主题（可重复）")
	command.Flags().StringVar(&openA, "open-a", "", "需求描述（留言）")
	command.Flags().StringVar(&openB, "open-b", "", "附加元数据（如 page=contact-personal）")
	command.Flags().StringVar(&profileCompany, "profile-company", "", "画像公司")
	command.Flags().StringVar(&profileRole, "profile-role", "", "画像职务")
	command.Flags().StringVar(&profileIndustry, "profile-industry", "", "画像行业")
	command.Flags().StringVar(&dataPath, "data", "", "完整表单 JSON 文件（@file 由参数直接给路径）")
	return command
}

// ---------------------------------------------------------------------------
// admin list / status / export
// ---------------------------------------------------------------------------

func newContactListCommand(a *App) *cobra.Command {
	var (
		status   string
		kind     string
		query    string
		page     int
		pageSize int
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "联系线索列表（管理员；GET /api/admin/contact/submissions）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > 100 {
				return newUsageError("--page-size 必须在 1-100 之间")
			}
			params := url.Values{}
			params.Set("page", strconv.Itoa(page))
			params.Set("pageSize", strconv.Itoa(pageSize))
			if v := strings.TrimSpace(status); v != "" {
				params.Set("status", v)
			}
			if v := strings.TrimSpace(kind); v != "" {
				params.Set("type", v)
			}
			if v := strings.TrimSpace(query); v != "" {
				params.Set("q", v)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet,
				apiclient.WithQuery("/api/admin/contact/submissions", params), nil)
			if err != nil {
				return err
			}
			response := objectOf(value)
			if total := optionalField(response, "total"); total != "" {
				a.info("共 %s 条线索（第 %s 页，每页 %s 条）。", total, optionalField(response, "page"), optionalField(response, "pageSize"))
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items, _ := response["items"].([]any)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					item := objectOf(raw)
					rows = append(rows, []string{
						output.Field(item, "id"), output.Field(item, "source"), output.Field(item, "company"),
						output.Field(item, "industry"), output.Field(item, "contactName"), output.Field(item, "contact"),
						output.Field(item, "status"), output.Field(item, "createdAt"),
					})
				}
				return output.Table(a.Out, []string{"ID", "SOURCE", "COMPANY", "INDUSTRY", "CONTACT-NAME", "CONTACT", "STATUS", "CREATED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&status, "status", "", "状态过滤：new|reached|won|archived")
	command.Flags().StringVar(&kind, "type", "", "类型过滤：personal|company")
	command.Flags().StringVar(&query, "q", "", "搜索公司/联系人/联系方式/摘要")
	command.Flags().IntVar(&page, "page", 1, "页码")
	command.Flags().IntVar(&pageSize, "page-size", 20, "每页数量（1-20 默认 20）")
	return command
}

func newContactSetStatusCommand(a *App) *cobra.Command {
	var status string
	var yes bool
	command := &cobra.Command{
		Use:   "set-status <id>",
		Short: "更新线索状态（管理员；PATCH /api/admin/contact/submissions/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := strings.TrimSpace(status)
			switch target {
			case "new", "reached", "won", "archived":
			default:
				return newUsageError("--status 只能是 new、reached、won 或 archived")
			}
			if err := a.confirmDestructive("将线索 "+args[0]+" 状态改为 "+target, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch,
				"/api/admin/contact/submissions/"+url.PathEscape(args[0]), map[string]any{"status": target})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"OK", tokenAPIField(objectOf(value), "ok")}})
			})
		},
	}
	command.Flags().StringVar(&status, "status", "", "目标状态：new|reached|won|archived")
	addYesFlag(command, &yes)
	_ = command.MarkFlagRequired("status")
	return command
}

func newContactExportCommand(a *App) *cobra.Command {
	var (
		format string
		status string
		kind   string
		query  string
		ids    string
		out    string
	)
	command := &cobra.Command{
		Use:   "export --out <path>",
		Short: "导出联系线索（管理员；GET /api/admin/contact/export）",
		Long: `导出线索为 csv / xlsx / html / pdf / png。
--out 必填：流式写盘（0600），完成后打印字节数与 sha256。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			targetFormat := strings.TrimSpace(format)
			if targetFormat == "" {
				targetFormat = "csv"
			}
			destination := strings.TrimSpace(out)
			if destination == "" {
				return newUsageError("需要 --out <path>：CLI 不会把导出文件打印到终端")
			}
			if err := validateSecretPath(destination); err != nil {
				return err
			}
			params := url.Values{}
			if targetFormat != "csv" {
				params.Set("format", targetFormat)
			}
			if v := strings.TrimSpace(status); v != "" {
				params.Set("status", v)
			}
			if v := strings.TrimSpace(kind); v != "" {
				params.Set("type", v)
			}
			if v := strings.TrimSpace(query); v != "" {
				params.Set("q", v)
			}
			if v := strings.TrimSpace(ids); v != "" {
				params.Set("ids", v)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := apiclient.WithQuery("/api/admin/contact/export", params)
			size, sum, err := a.streamDownloadToFile(cmd, auth, path, destination, downloadTarget{
				Capability: "联系线索读取权限（contact:read）",
				NotFound:   "检查过滤条件与线索 id",
				Label:      "线索导出",
			})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved,
				map[string]any{"path": destination, "size": size, "sha256": sum},
				"table", func() error {
					return writeDetailTable(a.Out, [][2]string{
						{"PATH", destination},
						{"BYTES", strconv.FormatInt(size, 10)},
						{"SHA256", sum},
					})
				})
		},
	}
	command.Flags().StringVar(&format, "format", "csv", "导出格式：csv|xlsx|html|pdf|png")
	command.Flags().StringVar(&status, "status", "", "状态过滤")
	command.Flags().StringVar(&kind, "type", "", "类型过滤：personal|company")
	command.Flags().StringVar(&query, "q", "", "搜索")
	command.Flags().StringVar(&ids, "ids", "", "逗号分隔的线索 id（最多 100 个）")
	command.Flags().StringVar(&out, "out", "", "导出目标路径（必填；0600）")
	return command
}

// ---------------------------------------------------------------------------
// subscriptions
// ---------------------------------------------------------------------------

func newContactSubscriptionsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "subscriptions",
		Short: "联系通知订阅邮箱（管理员）",
	}
	command.AddCommand(
		newContactSubscriptionsListCommand(a),
		newContactSubscriptionsAddCommand(a),
		newContactSubscriptionsRemoveCommand(a),
	)
	return command
}

func newContactSubscriptionsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出订阅邮箱（GET /api/admin/contact/subscriptions）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/admin/contact/subscriptions", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items, _ := objectOf(value)["items"].([]any)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					item := objectOf(raw)
					rows = append(rows, []string{
						output.Field(item, "id"), output.Field(item, "email"), output.Field(item, "active"),
						output.Field(item, "createdByName"), output.Field(item, "createdAt"),
					})
				}
				return output.Table(a.Out, []string{"ID", "EMAIL", "ACTIVE", "CREATED-BY", "CREATED"}, rows)
			})
		},
	}
}

func newContactSubscriptionsAddCommand(a *App) *cobra.Command {
	var email string
	command := &cobra.Command{
		Use:   "add",
		Short: "新增/恢复订阅邮箱（POST /api/admin/contact/subscriptions）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(email) == "" {
				return newUsageError("--email 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/contact/subscriptions",
				map[string]any{"email": strings.TrimSpace(email)})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, tokenAPIRows(objectOf(value), "id", "email", "active", "createdAt"))
			})
		},
	}
	command.Flags().StringVar(&email, "email", "", "订阅邮箱地址（必填）")
	_ = command.MarkFlagRequired("email")
	return command
}

func newContactSubscriptionsRemoveCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "remove <id>",
		Short: "停用订阅邮箱（DELETE /api/admin/contact/subscriptions/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("停用订阅邮箱 "+args[0]+"（软停用，仍保留记录）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete,
				"/api/admin/contact/subscriptions/"+url.PathEscape(args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"OK", tokenAPIField(objectOf(value), "ok")}})
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}
