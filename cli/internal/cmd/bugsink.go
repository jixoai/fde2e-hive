package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Bugsink surface (openspec/changes/hive-app-integrations §4.1, tags: apps,
// bugtracker). Every command is a thin call to the Hive BFF: no upstream host,
// token or field is invented here. Triage actions are non-idempotent upstream,
// so each one goes through the confirmation gate.

func newBugsinkCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "bugsink",
		Short: "错误监控（Bugsink BFF）",
		Long: `经 Hive BFF 读取错误追踪项目、issue、事件与时间线，并对 issue 做处置。

能力（服务端校验，CLI 只提示）：
  bugtracker:read    读取项目 / issue / 事件 / 时间线
  bugtracker:triage  处置（resolve/mute/unmute）、评论、批量处置
  bugtracker:manage  读取项目 DSN（setup）

处置与评论是写操作，必须显式 --yes；动作非幂等，CLI 不会自动重试。
列表用游标分页：还有更多时 CLI 在 stderr 打印 --cursor 提示（stdout 只放数据）。`,
		Example: `  hive bugsink projects
  hive bugsink issues --project omni-web --status open --sort last_seen
  hive bugsink issue OMNI-WEB-8 --stack
  hive bugsink events OMNI-WEB-8 --page-size 10
  hive bugsink event <eventId>
  hive bugsink history OMNI-WEB-8
  hive bugsink resolve OMNI-WEB-8 --yes
  hive bugsink mute OMNI-WEB-8 --period 1w --yes
  hive bugsink comment OMNI-WEB-8 --body "已在 v1.4.2 修复" --yes
  hive bugsink batch --action resolve --issue OMNI-WEB-8,OMNI-WEB-9 --yes`,
	}
	command.AddCommand(
		newBugsinkProjectsCommand(a),
		newBugsinkIssuesCommand(a),
		newBugsinkIssueCommand(a),
		newBugsinkEventsCommand(a),
		newBugsinkEventCommand(a),
		newBugsinkHistoryCommand(a),
		newBugsinkActionCommand(a, "resolve"),
		newBugsinkActionCommand(a, "resolve-next"),
		newBugsinkActionCommand(a, "resolve-latest"),
		newBugsinkActionCommand(a, "mute"),
		newBugsinkActionCommand(a, "unmute"),
		newBugsinkCommentCommand(a),
		newBugsinkBatchCommand(a),
		newBugsinkSetupCommand(a),
	)
	return command
}

// issueRef normalizes a user-supplied issue identifier (friendly id or UUID).
func issueRef(raw string) (string, error) {
	ref := strings.TrimSpace(raw)
	if ref == "" {
		return "", newUsageError("issue 标识不能为空（friendly id 或 UUID）")
	}
	return ref, nil
}

func issuePath(id, suffix string) string {
	return "/api/apps/bugsink/issues/" + url.PathEscape(id) + suffix
}

const bugtrackerIssueNotFound = "用 `hive bugsink issues --project <项目> --q <关键字>` 找到正确的 friendly id（或直接用 UUID）。"

func newBugsinkProjectsCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "projects",
		Short: "错误追踪项目列表（GET /api/apps/bugsink/projects）",
		Long: `列出 Bugsink 项目：ID / SLUG / NAME / VISIBILITY / EVENTS。
EVENTS 是归并后事件数（digestedEventCount）；实际落库数见 -o json 的 storedEventCount。
DSN 不在列表返回，只有管理员用 setup 命令读取。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       "/api/apps/bugsink/projects",
				Capability: capabilityBugtrackerRead,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			items, _ := response["items"].([]any)
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				project := objectOf(item)
				rows = append(rows, []string{
					numberCell(project, "id"),
					output.Field(project, "slug"),
					output.Field(project, "name"),
					output.Field(project, "visibility"),
					numberCell(project, "digestedEventCount"),
				})
			}
			return a.renderAppList(auth.Resolved, items,
				[]string{"ID", "SLUG", "NAME", "VISIBILITY", "EVENTS"}, rows,
				"暂无项目。请管理员先在 Bugsink 侧创建项目并完成 Hive 接入配置。")
		},
	}
}

func newBugsinkIssuesCommand(a *App) *cobra.Command {
	var (
		project  string
		status   string
		query    string
		sortBy   string
		order    string
		pageSize int
		cursor   string
	)
	command := &cobra.Command{
		Use:   "issues",
		Short: "错误 issue 列表（GET /api/apps/bugsink/issues）",
		Long: `按项目/状态/搜索/排序读取 issue。上游没有 total，用 hasMore + --cursor 翻页；
CLI 在 stderr 打印下一页游标，stdout 只输出本页数据。

表格列：FRIENDLY / TYPE / VALUE / COUNT / LAST SEEN / STATUS
STATUS 由 isMuted/isResolved* 归一为 open|muted|resolved|resolved-next。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if pageSize < 1 || pageSize > 100 {
				return newUsageError("--page-size 必须在 1-100 之间")
			}
			status = strings.TrimSpace(status)
			switch status {
			case "", "open", "unresolved", "resolved", "muted", "all":
			default:
				return newUsageError("--status 只能是 open、unresolved、resolved、muted 或 all")
			}
			sortBy = strings.TrimSpace(sortBy)
			switch sortBy {
			case "", "last_seen", "most_events", "digest_order":
			default:
				return newUsageError("--sort 只能是 last_seen、most_events 或 digest_order")
			}
			order = strings.TrimSpace(order)
			switch order {
			case "", "asc", "desc":
			default:
				return newUsageError("--order 只能是 asc 或 desc")
			}
			queryParams := url.Values{}
			queryParams.Set("pageSize", strconv.Itoa(pageSize))
			if trimmed := strings.TrimSpace(project); trimmed != "" {
				queryParams.Set("project", trimmed)
			}
			if status != "" {
				queryParams.Set("status", status)
			}
			if trimmed := strings.TrimSpace(query); trimmed != "" {
				queryParams.Set("q", trimmed)
			}
			if sortBy != "" {
				queryParams.Set("sort", sortBy)
			}
			if order != "" {
				queryParams.Set("order", order)
			}
			if trimmed := strings.TrimSpace(cursor); trimmed != "" {
				queryParams.Set("cursor", trimmed)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       apiclient.WithQuery("/api/apps/bugsink/issues", queryParams),
				Capability: capabilityBugtrackerRead,
			})
			if err != nil {
				return err
			}
			envelope := cursorEnvelopeOf(value)
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				issue := objectOf(item)
				rows = append(rows, []string{
					output.Field(issue, "friendlyId"),
					truncateCell(output.Field(issue, "type"), 28),
					truncateCell(output.Field(issue, "value"), 60),
					numberCell(issue, "digestedEventCount"),
					output.Field(issue, "lastSeen"),
					issueStatus(issue),
				})
			}
			return a.writeCursorList(auth.Resolved, envelope,
				[]string{"FRIENDLY", "TYPE", "VALUE", "COUNT", "LAST SEEN", "STATUS"}, rows,
				"暂无 issue。用 `hive bugsink projects` 确认项目，或放宽 --status / --q 过滤。")
		},
	}
	command.Flags().StringVar(&project, "project", "", "项目 id 或 slug")
	command.Flags().StringVar(&status, "status", "", "状态过滤：open|unresolved|resolved|muted|all")
	command.Flags().StringVar(&query, "q", "", "标题/标签搜索（上游语法）")
	command.Flags().StringVar(&sortBy, "sort", "", "排序：last_seen|most_events|digest_order")
	command.Flags().StringVar(&order, "order", "", "排序方向：asc|desc")
	command.Flags().IntVar(&pageSize, "page-size", 20, "每页条数（1-100）")
	command.Flags().StringVar(&cursor, "cursor", "", "下一页游标（来自上一次输出的 stderr 提示）")
	return command
}

func newBugsinkIssueCommand(a *App) *cobra.Command {
	var showStack bool
	command := &cobra.Command{
		Use:   "issue <friendlyId>",
		Short: "issue 详情（GET /api/apps/bugsink/issues/{issueID}）",
		Long: `读取一个 issue 的归一化字段、标签聚合与最近事件堆栈。

默认只打印摘要表；--stack 追加服务端渲染的 stacktraceMd。
-o json 始终包含完整字段（含 stacktraceMd），适合脚本处理。
堆栈/标签读取失败会降级并在 stderr 说明（不影响其余字段）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := issueRef(args[0])
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       issuePath(id, ""),
				Capability: capabilityBugtrackerRead,
				NotFound:   bugtrackerIssueNotFound,
			})
			if err != nil {
				return err
			}
			detail := objectOf(value)
			issue := objectOf(detail["issue"])
			stack := stringValue(detail, "stacktraceMd")
			tags, _ := detail["tags"].([]any)
			tagCells := make([]string, 0, len(tags))
			for _, item := range tags {
				tag := objectOf(item)
				tagCells = append(tagCells, output.Field(tag, "key")+"="+output.Field(tag, "value"))
			}
			tagText := strings.Join(tagCells, ", ")
			if tagText == "" {
				tagText = "-"
			}
			if boolField(detail, "tagsDegraded") {
				a.warn("标签聚合读取降级（上游暂时不可用），下面显示的不是完整标签。")
			}
			if boolField(detail, "stacktraceDegraded") {
				a.warn("堆栈读取降级（上游暂时不可用），--stack 可能只显示占位内容。")
			}
			rows := [][2]string{
				{"FRIENDLY", output.Field(issue, "friendlyId")},
				{"ID", output.Field(issue, "id")},
				{"PROJECT", numberCell(issue, "projectId")},
				{"STATUS", issueStatus(issue)},
				{"TYPE", output.Field(issue, "type")},
				{"VALUE", truncateCell(output.Field(issue, "value"), 200)},
				{"TRANSACTION", output.Field(issue, "transaction")},
				{"EVENTS", numberCell(issue, "digestedEventCount")},
				{"STORED", numberCell(issue, "storedEventCount")},
				{"FIRST SEEN", output.Field(issue, "firstSeen")},
				{"LAST SEEN", output.Field(issue, "lastSeen")},
				{"UNMUTE AFTER", output.Field(issue, "unmuteAfter")},
				{"FIXED AT", output.JoinScopes(issue["fixedAt"])},
				{"EVENTS AT", output.JoinScopes(issue["eventsAt"])},
				{"TAGS", truncateCell(tagText, 200)},
			}
			return a.renderValue(auth.Resolved, detail, "table", func() error {
				if err := writeDetailTable(a.Out, rows); err != nil {
					return err
				}
				if !showStack {
					return nil
				}
				fmt.Fprintln(a.Out)
				fmt.Fprintln(a.Out, "堆栈（stacktraceMd）：")
				if strings.TrimSpace(stack) == "" {
					fmt.Fprintln(a.Out, "（上游未返回堆栈）")
					return nil
				}
				_, err := fmt.Fprintln(a.Out, strings.TrimRight(stack, "\n"))
				return err
			})
		},
	}
	command.Flags().BoolVar(&showStack, "stack", false, "追加打印 stacktraceMd（默认只打印摘要）")
	return command
}

func newBugsinkEventsCommand(a *App) *cobra.Command {
	return newBugtrackerCursorListCommand(a, bugtrackerCursorList{
		use:     "events <friendlyId>",
		short:   "issue 的事件列表（GET /api/apps/bugsink/issues/{issueID}/events）",
		long:    "列出 issue 下的事件（游标分页）。事件 id 用于 `hive bugsink event <eventId>`。",
		suffix:  "/events",
		headers: []string{"ID", "EVENT ID", "TIMESTAMP", "INGESTED", "GROUPING"},
		row: func(event map[string]any) []string {
			return []string{
				output.Field(event, "id"),
				output.Field(event, "eventId"),
				output.Field(event, "timestamp"),
				output.Field(event, "ingestedAt"),
				numberCell(event, "grouping"),
			}
		},
		emptyHint: "该 issue 暂无事件（可能已被上游驱逐）。",
	})
}

func newBugsinkHistoryCommand(a *App) *cobra.Command {
	return newBugtrackerCursorListCommand(a, bugtrackerCursorList{
		use:     "history <friendlyId>",
		short:   "issue 时间线（GET /api/apps/bugsink/issues/{issueID}/history）",
		long:    "状态变更与评论的时间线（游标分页）。service token 写入的记录操作者为空，CLI 标注「系统」。",
		suffix:  "/history",
		headers: []string{"TIME", "KIND", "USER", "COMMENT"},
		row: func(entry map[string]any) []string {
			user := optionalField(entry, "userDisplayName")
			if user == "" {
				user = "系统"
			}
			return []string{
				output.Field(entry, "timestamp"),
				output.Field(entry, "kind"),
				user,
				truncateCell(output.Field(entry, "comment"), 120),
			}
		},
		emptyHint: "该 issue 暂无时间线记录。",
	})
}

// bugtrackerCursorList describes one of the cursor-paginated issue sub-lists
// (events, history) so they share flag, paging and error plumbing.
type bugtrackerCursorList struct {
	use       string
	short     string
	long      string
	suffix    string
	headers   []string
	row       func(map[string]any) []string
	emptyHint string
}

func newBugtrackerCursorListCommand(a *App, spec bugtrackerCursorList) *cobra.Command {
	var (
		pageSize int
		cursor   string
	)
	command := &cobra.Command{
		Use:   spec.use,
		Short: spec.short,
		Long:  spec.long,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := issueRef(args[0])
			if err != nil {
				return err
			}
			if pageSize < 1 || pageSize > 100 {
				return newUsageError("--page-size 必须在 1-100 之间")
			}
			queryParams := url.Values{}
			queryParams.Set("pageSize", strconv.Itoa(pageSize))
			if trimmed := strings.TrimSpace(cursor); trimmed != "" {
				queryParams.Set("cursor", trimmed)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       apiclient.WithQuery(issuePath(id, spec.suffix), queryParams),
				Capability: capabilityBugtrackerRead,
				NotFound:   bugtrackerIssueNotFound,
			})
			if err != nil {
				return err
			}
			envelope := cursorEnvelopeOf(value)
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				rows = append(rows, spec.row(objectOf(item)))
			}
			return a.writeCursorList(auth.Resolved, envelope, spec.headers, rows, spec.emptyHint)
		},
	}
	command.Flags().IntVar(&pageSize, "page-size", 20, "每页条数（1-100）")
	command.Flags().StringVar(&cursor, "cursor", "", "下一页游标（来自上一次输出的 stderr 提示）")
	return command
}

func newBugsinkEventCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "event <eventId>",
		Short: "事件详情（GET /api/apps/bugsink/events/{eventID}）",
		Long: `读取单个事件：摘要字段、脱敏后的 Sentry data 片段与服务端渲染堆栈。
敏感字段（remote_addr、授权头、URL 查询串）在上游已被 BFF 脱敏。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			eventID := strings.TrimSpace(args[0])
			if eventID == "" {
				return newUsageError("事件 id 不能为空（Bugsink 事件 UUID）")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       "/api/apps/bugsink/events/" + url.PathEscape(eventID),
				Capability: capabilityBugtrackerRead,
				NotFound:   "用 `hive bugsink events <friendlyId>` 列出事件确认 eventId。",
			})
			if err != nil {
				return err
			}
			detail := objectOf(value)
			data := objectOf(detail["data"])
			rows := [][2]string{
				{"ID", output.Field(detail, "id")},
				{"EVENT ID", output.Field(detail, "eventId")},
				{"ISSUE", output.Field(detail, "issueId")},
				{"PROJECT", numberCell(detail, "projectId")},
				{"TIMESTAMP", output.Field(detail, "timestamp")},
				{"INGESTED", output.Field(detail, "ingestedAt")},
				{"GROUPING", numberCell(detail, "grouping")},
			}
			for _, field := range []struct{ label, key string }{
				{"MESSAGE", "message"},
				{"LEVEL", "level"},
				{"PLATFORM", "platform"},
				{"ENVIRONMENT", "environment"},
				{"RELEASE", "release"},
				{"TRANSACTION", "transaction"},
				{"LOGGER", "logger"},
				{"SERVER", "server_name"},
			} {
				if cell := truncateCell(output.Field(data, field.key), 120); cell != "-" {
					rows = append(rows, [2]string{field.label, cell})
				}
			}
			stack := stringValue(detail, "stacktraceMd")
			return a.renderValue(auth.Resolved, detail, "table", func() error {
				if err := writeDetailTable(a.Out, rows); err != nil {
					return err
				}
				fmt.Fprintln(a.Out)
				fmt.Fprintln(a.Out, "堆栈（stacktraceMd）：")
				if strings.TrimSpace(stack) == "" {
					fmt.Fprintln(a.Out, "（上游未返回堆栈）")
					return nil
				}
				_, err := fmt.Fprintln(a.Out, strings.TrimRight(stack, "\n"))
				return err
			})
		},
	}
}

var bugtrackerActions = map[string]string{
	"resolve":        "标记已解决（无条件）",
	"resolve-next":   "标记「下个版本解决」",
	"resolve-latest": "标记「已发布版本解决」",
	"mute":           "静默（默认手动解除，可用 --period 定时解除）",
	"unmute":         "解除静默",
}

func newBugsinkActionCommand(a *App, action string) *cobra.Command {
	var (
		yes    bool
		period string
	)
	command := &cobra.Command{
		Use:   action + " <friendlyId>",
		Short: bugtrackerActions[action] + "（POST /api/apps/bugsink/issues/{issueID}/actions/" + action + "）",
		Long: `对 issue 执行「` + bugtrackerActions[action] + `」。

动作在上游非幂等，CLI 不自动重试；先打印计划，加 --yes 才真正执行。
需要 bugtracker:triage 能力，服务端会写一条 Hive 审计。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := issueRef(args[0])
			if err != nil {
				return err
			}
			upstreamAction := action
			var body any
			planExtra := []string{}
			if action == "mute" {
				raw := strings.TrimSpace(period)
				if raw == "" {
					planExtra = append(planExtra, "静默时长：手动解除（未指定 --period）")
				} else {
					mapped, mapErr := parseMutePeriod(raw)
					if mapErr != nil {
						return mapErr
					}
					upstreamAction = "mute-for"
					body = map[string]any{"periodName": mapped.unit, "nrOfPeriods": mapped.count}
					planExtra = append(planExtra, "静默时长："+mapped.label)
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := []string{
				fmt.Sprintf("对 issue %s 执行「%s」", id, bugtrackerActions[action]),
			}
			plan = append(plan, planExtra...)
			plan = append(plan, "上游动作非幂等：重复执行会重复写时间线/审计。")
			if err := a.confirmDestructive(strings.Join(plan, "\n"), yes); err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodPost,
				Path:       issuePath(id, "/actions/"+upstreamAction),
				Body:       body,
				Capability: capabilityBugtrackerTriage,
				NotFound:   bugtrackerIssueNotFound,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			ok := boolField(response, "ok")
			friendly := firstNonEmpty(output.Field(response, "friendlyId"), id)
			executed := "已执行"
			if !ok {
				executed = "未执行（服务端返回 ok=false）"
			}
			if err := a.renderAppObject(auth.Resolved, response, [][2]string{
				{"FRIENDLY", friendly},
				{"ACTION", firstNonEmpty(output.Field(response, "action"), upstreamAction)},
				{"RESULT", executed},
			}); err != nil {
				return err
			}
			if !ok {
				return newCLIError("服务端未执行该动作：" + friendly).
					withHint("issue 可能已被他人处置或上游拒绝；用 `hive bugsink history <friendlyId>` 核对当前状态。")
			}
			return nil
		},
	}
	if action == "mute" {
		command.Flags().StringVar(&period, "period", "", "静默周期：1d|1w|1m|3m（缺省＝静默到手动解除）")
	}
	addYesFlag(command, &yes)
	return command
}

// mutePeriod maps the CLI's compact periods onto the BFF's mute-for parameters
// (periodName + nrOfPeriods). Upstream accepts singular unit names.
type mutePeriod struct {
	unit  string
	count int
	label string
}

func parseMutePeriod(raw string) (mutePeriod, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1d":
		return mutePeriod{unit: "day", count: 1, label: "1 天"}, nil
	case "1w":
		return mutePeriod{unit: "week", count: 1, label: "1 周"}, nil
	case "1m":
		return mutePeriod{unit: "month", count: 1, label: "1 个月"}, nil
	case "3m":
		return mutePeriod{unit: "month", count: 3, label: "3 个月"}, nil
	default:
		return mutePeriod{}, newUsageError(fmt.Sprintf("--period 只能是 1d、1w、1m 或 3m：%q", raw)).
			withHint("其它周期（小时/年）或 mute-until 音量阈值请用 `hive api POST /api/apps/bugsink/issues/<id>/actions/mute-for` 直接调用。")
	}
}

func newBugsinkCommentCommand(a *App) *cobra.Command {
	var (
		body     string
		bodyFile string
		yes      bool
	)
	command := &cobra.Command{
		Use:   "comment <friendlyId>",
		Short: "发表 issue 评论（POST /api/apps/bugsink/issues/{issueID}/comments）",
		Long: `向 issue 写一条评论。BFF 会在正文前加 [Hive/<账号>] 前缀，并在 Hive 审计里记录
长度与 sha256（不记录正文）。

正文来源：--body <text> 或 --body-file <path>（二选一，1-4000 字符）。
评论正文不会打印到终端（计划与结果里只有长度），避免把长文刷进日志。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := issueRef(args[0])
			if err != nil {
				return err
			}
			text := body
			file := strings.TrimSpace(bodyFile)
			if strings.TrimSpace(body) != "" && file != "" {
				return newUsageError("--body 与 --body-file 只能选一个")
			}
			if file != "" {
				payload, readErr := os.ReadFile(file)
				if readErr != nil {
					return newCLIError("读取评论文件失败：" + readErr.Error()).
						withHint("确认 --body-file 路径存在且当前用户可读（也接受 - 从 stdin 读取的约定不适用）。")
				}
				text = string(payload)
			}
			text = strings.TrimSpace(text)
			if text == "" {
				return newUsageError("评论正文不能为空：用 --body <text> 或 --body-file <path> 提供").
					withHint("正文 1-4000 字符；BFF 会自动加 [Hive/<账号>] 前缀。")
			}
			length := utf8.RuneCountInString(text)
			if length > 4000 {
				return newUsageError(fmt.Sprintf("评论正文不能超过 4000 字符（当前 %d）", length))
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := fmt.Sprintf("对 issue %s 发表评论\n正文长度：%d 字符（不打印全文）\nBFF 会加 [Hive/<账号>] 前缀并写 Hive 审计（只记长度与 sha256）。", id, length)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodPost,
				Path:       issuePath(id, "/comments"),
				Body:       map[string]any{"comment": text},
				Capability: capabilityBugtrackerTriage,
				NotFound:   bugtrackerIssueNotFound,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			ok := boolField(response, "ok")
			friendly := firstNonEmpty(output.Field(response, "friendlyId"), id)
			result := "已提交"
			if !ok {
				result = "未提交（服务端返回 ok=false）"
			}
			if err := a.renderAppObject(auth.Resolved, response, [][2]string{
				{"FRIENDLY", friendly},
				{"COMMENT LENGTH", strconv.Itoa(length) + " 字符（正文不打印）"},
				{"RESULT", result},
			}); err != nil {
				return err
			}
			if !ok {
				return newCLIError("评论未提交：" + friendly).
					withHint("用 `hive bugsink history <friendlyId>` 确认时间线是否已有该评论，避免重复提交。")
			}
			return nil
		},
	}
	command.Flags().StringVar(&body, "body", "", "评论正文（1-4000 字符）")
	command.Flags().StringVar(&bodyFile, "body-file", "", "从文件读取评论正文（与 --body 互斥）")
	addYesFlag(command, &yes)
	return command
}

var batchActions = map[string]bool{
	"resolve":        true,
	"resolve-next":   true,
	"resolve-latest": true,
	"mute":           true,
	"unmute":         true,
}

func newBugsinkBatchCommand(a *App) *cobra.Command {
	var (
		action string
		issues []string
		yes    bool
	)
	command := &cobra.Command{
		Use:   "batch --action <action> --issue <id>[,<id>...]",
		Short: "批量 issue 处置（POST /api/apps/bugsink/issues/batch）",
		Long: `把同一个动作批量应用到多个 issue（最多 50 条）。

逐条执行、部分失败不回滚：成功与失败都会打印，任一条失败时退出码为 1。
--issue 可重复，也可用逗号分隔；重复 id 会自动去重。
需要 bugtracker:triage 能力，服务端写一条批量审计。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			action = strings.TrimSpace(action)
			if action == "" {
				return newUsageError("缺少 --action（resolve|resolve-next|resolve-latest|mute|unmute）")
			}
			if !batchActions[action] {
				return newUsageError("--action 只能是 resolve、resolve-next、resolve-latest、mute 或 unmute").
					withHint("需要定时静默请单条执行 `hive bugsink mute <friendlyId> --period 1w --yes`。")
			}
			ids := make([]string, 0, len(issues))
			seen := make(map[string]bool, len(issues))
			for _, raw := range issues {
				for _, part := range strings.Split(raw, ",") {
					id := strings.TrimSpace(part)
					if id == "" {
						continue
					}
					if seen[id] {
						continue
					}
					seen[id] = true
					ids = append(ids, id)
				}
			}
			switch {
			case len(ids) == 0:
				return newUsageError("缺少 --issue（至少一个 friendly id 或 UUID）")
			case len(ids) > 50:
				return newUsageError(fmt.Sprintf("批量处置最多 50 条（当前 %d 条）", len(ids)))
			}
			items := make([]any, 0, len(ids))
			plan := []string{fmt.Sprintf("批量处置 %d 个 issue，动作「%s」", len(ids), bugtrackerActions[action])}
			for _, id := range ids {
				items = append(items, map[string]any{"issueId": id, "action": action})
				plan = append(plan, "  "+id)
			}
			plan = append(plan, "逐条执行、部分失败不回滚；任一条失败时退出码为 1。")
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive(strings.Join(plan, "\n"), yes); err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodPost,
				Path:       "/api/apps/bugsink/issues/batch",
				Body:       map[string]any{"items": items},
				Capability: capabilityBugtrackerTriage,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			results, _ := response["items"].([]any)
			okCount := numberCell(response, "okCount")
			failedCount := numberCell(response, "failedCount")
			rows := make([][]string, 0, len(results))
			for _, item := range results {
				result := objectOf(item)
				ok := boolField(result, "ok")
				outcome := "成功"
				if !ok {
					outcome = firstNonEmpty(output.Field(result, "errorCode"), "失败")
				}
				rows = append(rows, []string{
					numberCell(result, "index"),
					output.Field(result, "issueId"),
					output.Field(result, "friendlyId"),
					output.Field(result, "action"),
					outcome,
					truncateCell(output.Field(result, "message"), 80),
				})
			}
			if err := a.renderValue(auth.Resolved, response, "table", func() error {
				if err := output.Table(a.Out, []string{"#", "ISSUE", "FRIENDLY", "ACTION", "RESULT", "MESSAGE"}, rows); err != nil {
					return err
				}
				fmt.Fprintf(a.Out, "\n成功 %s 条，失败 %s 条。\n", okCount, failedCount)
				return nil
			}); err != nil {
				return err
			}
			failed := 0
			if parsed, convErr := strconv.Atoi(failedCount); convErr == nil {
				failed = parsed
			}
			if failed > 0 {
				return newCLIError(fmt.Sprintf("批量处置有 %d 条失败（成功 %s 条）", failed, okCount)).
					withHint("逐条失败原因见上表；可对失败的 id 单独执行 `hive bugsink <action> <friendlyId> --yes` 复查原因。")
			}
			return nil
		},
	}
	command.Flags().StringVar(&action, "action", "", "批量动作：resolve|resolve-next|resolve-latest|mute|unmute")
	command.Flags().StringSliceVar(&issues, "issue", nil, "issue friendly id 或 UUID（可重复，或逗号分隔；最多 50 条）")
	addYesFlag(command, &yes)
	return command
}

func newBugsinkSetupCommand(a *App) *cobra.Command {
	var (
		dsnOut  string
		showDSN bool
	)
	command := &cobra.Command{
		Use:   "setup <project>",
		Short: "项目接入信息 / DSN（GET /api/apps/bugsink/setup/{project}）",
		Long: `读取项目的上报 DSN（需要管理员 + bugtracker:manage）。

DSN 含项目上报密钥：默认不打印。--dsn-out <path> 写入 0600 文件（只回显路径）；
确需查看时显式加 --show-dsn。` + "`-o json` 也只输出 slug 与写入路径（除非 --show-dsn）。",
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project := strings.TrimSpace(args[0])
			if project == "" {
				return newUsageError("项目 slug 或 id 不能为空")
			}
			segments, err := escapedSegments(project)
			if err != nil {
				return err
			}
			out := strings.TrimSpace(dsnOut)
			if out != "" {
				if validateErr := validateSecretPath(out); validateErr != nil {
					return validateErr
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       "/api/apps/bugsink/setup/" + segments,
				Capability: capabilityBugtrackerManage,
				NotFound:   "用 `hive bugsink projects` 确认项目 slug。",
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			slug := output.Field(response, "slug")
			dsn := stringValue(response, "dsn")
			if strings.TrimSpace(dsn) == "" {
				return newCLIError("接入信息缺少 DSN").
					withHint("确认 Bugsink 项目已启用上报；也可用 `hive api GET /api/apps/bugsink/setup/<project>` 排查。")
			}
			payload := map[string]any{"slug": slug}
			dsnCell := "已隐藏（加 --dsn-out <path> 落盘，或 --show-dsn 显式打印）"
			if out != "" {
				if writeErr := writeSecretFile(out, ensureTrailingNewline(dsn)); writeErr != nil {
					return writeErr
				}
				payload["dsnOut"] = out
				dsnCell = "已写入 " + out + "（0600，内容不打印）"
				a.info("DSN 已写入 %s（权限 0600；内容不打印）。", out)
			}
			if showDSN {
				payload["dsn"] = dsn
				dsnCell = dsn
				a.warn("DSN 含项目上报密钥，仅显示这一次；不要粘进工单、聊天或公开日志。")
			}
			return a.renderAppObject(auth.Resolved, payload, [][2]string{
				{"SLUG", slug},
				{"DSN", dsnCell},
			})
		},
	}
	command.Flags().StringVar(&dsnOut, "dsn-out", "", "把 DSN 写入该路径（0600，不打印内容）")
	command.Flags().BoolVar(&showDSN, "show-dsn", false, "显式在输出中打印 DSN（默认隐藏）")
	return command
}
