package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// `hive accounts org-requests …`: admin review queue for organization creation
// requests (change hive-account-domains delta: org creation is no longer
// self-service). Regular users submit requests from the accounts web console;
// the CLI only exposes the admin side.
//
// Wire contract (provided by the server slice):
//
//	GET  /api/admin/org-creation-requests?status&page&pageSize&search&limit&cursor
//	POST /api/admin/org-creation-requests/{id}/approve  body {seatLimit?}
//	POST /api/admin/org-creation-requests/{id}/reject   body {reason}

const adminOrgCreationRequestsPath = "/api/admin/org-creation-requests"

var orgCreationRequestStatuses = []string{"pending", "approved", "rejected", "withdrawn"}

func newAccountsOrgRequestsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "org-requests",
		Short: "组织创建申请审核（管理员）",
		Long: `组织创建申请审核（管理员）。

  list                      GET  /api/admin/org-creation-requests
  approve <id>              POST /api/admin/org-creation-requests/{id}/approve（body {seatLimit?}）
  reject <id> --reason …    POST /api/admin/org-creation-requests/{id}/reject（body {reason}）

用户端提交组织创建申请走 accounts 网页（浏览器会话），CLI 不提供 me-* 申请命令。`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newOrgRequestsListCommand(a),
		newOrgRequestsApproveCommand(a),
		newOrgRequestsRejectCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func newOrgRequestsListCommand(a *App) *cobra.Command {
	var (
		page     int
		pageSize int
		status   string
		search   string
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出组织创建申请（GET /api/admin/org-creation-requests）",
		Long: `列出组织创建申请（管理员）。

--status pending|approved|rejected|withdrawn；--search 按组织名/申请人/备注搜索；
--page --page-size 分页。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxListPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxListPageSize))
			}
			statusValue, err := validateEnum("status", status, true, orgCreationRequestStatuses...)
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			if statusValue != "" {
				query.Set("status", statusValue)
			}
			if v := strings.TrimSpace(search); v != "" {
				query.Set("search", v)
			}
			path := apiclient.WithQuery(adminOrgCreationRequestsPath, query)
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "组织创建申请列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				request := objectOf(item)
				rows = append(rows, []string{
					output.Field(request, "id"),
					output.Field(request, "name"),
					firstNonEmpty(output.Field(request, "requesterUsername"), output.Field(request, "requesterName")),
					output.Field(request, "status"),
					output.Field(request, "orgId"),
					firstNonEmpty(output.Field(request, "rejectReason"), output.Field(request, "note")),
					output.Field(request, "createdAt"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "NAME", "REQUESTER", "STATUS", "ORG-ID", "REASON/NOTE", "CREATED"}, rows)
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxListPageSize))
	command.Flags().StringVar(&status, "status", "", "按状态筛选：pending|approved|rejected|withdrawn")
	command.Flags().StringVar(&search, "search", "", "按组织名/申请人/备注搜索")
	return command
}

func newOrgRequestsApproveCommand(a *App) *cobra.Command {
	var (
		seatLimit int
		yes       bool
	)
	command := &cobra.Command{
		Use:   "approve <id>",
		Short: "批准组织创建申请（POST /api/admin/org-creation-requests/{id}/approve）",
		Long: `批准组织创建申请：服务端同事务建组织并把申请人设为 owner 成员。

--seat-limit 1-100（省略＝服务端默认 5）。未加 --yes 只打印计划。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("申请 id 不能为空")
			}
			body := map[string]any{}
			if cmd.Flags().Changed("seat-limit") {
				if seatLimit < 1 || seatLimit > 100 {
					return newUsageError("--seat-limit 必须在 1-100 之间")
				}
				body["seatLimit"] = seatLimit
			}
			plan := fmt.Sprintf("批准组织创建申请 %s（建组织 + 申请人成为 owner）", id)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				adminOrgCreationRequestsPath+"/"+url.PathEscape(id)+"/approve", body)
			if err != nil {
				return err
			}
			org := unwrapOrg(value)
			if len(org) > 1 {
				return a.renderValue(auth.Resolved, value, "table", func() error {
					return writeDetailTable(a.Out, orgDetailRows(org))
				})
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "申请 %s 已批准。\n", id)
				return nil
			})
		},
	}
	command.Flags().IntVar(&seatLimit, "seat-limit", 0, "新建组织的席位上限（1-100，省略＝服务端默认 5）")
	addYesFlag(command, &yes)
	return command
}

func newOrgRequestsRejectCommand(a *App) *cobra.Command {
	var (
		reason string
		yes    bool
	)
	command := &cobra.Command{
		Use:   "reject <id>",
		Short: "拒绝组织创建申请（POST /api/admin/org-creation-requests/{id}/reject）",
		Long: `拒绝组织创建申请：--reason 必填（≤500 字），会展示给申请人。

未加 --yes 只打印计划。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("申请 id 不能为空")
			}
			reasonValue := strings.TrimSpace(reason)
			if reasonValue == "" {
				return newUsageError("--reason 不能为空（拒绝原因会展示给申请人）")
			}
			if len([]rune(reasonValue)) > 500 {
				return newUsageError("--reason 最长 500 字符")
			}
			plan := fmt.Sprintf("拒绝组织创建申请 %s\n原因：%s", id, reasonValue)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				adminOrgCreationRequestsPath+"/"+url.PathEscape(id)+"/reject", map[string]any{"reason": reasonValue})
			if err != nil {
				return err
			}
			request := objectOf(value)
			if inner, ok := request["request"].(map[string]any); ok && len(inner) > 0 {
				request = inner
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", output.Field(request, "id")},
					{"NAME", output.Field(request, "name")},
					{"STATUS", output.Field(request, "status")},
					{"REJECT-REASON", output.Field(request, "rejectReason")},
					{"REVIEWED-AT", output.Field(request, "reviewedAt")},
				})
			})
		},
	}
	command.Flags().StringVar(&reason, "reason", "", "拒绝原因（必填，≤500 字）")
	addYesFlag(command, &yes)
	return command
}
