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

// `hive accounts agent-attachments …`: AI employee attachment admin commands
// (change feat-agent-attachment-token-login, E line).
//
// Wire contract:
//
//	GET    /api/admin/agent-attachments?page&pageSize&agentAccountId&mentorAccountId
//	POST   /api/admin/agent-attachments {agentAccountId, mentorAccountId, expiresAt?}
//	DELETE /api/admin/agent-attachments/{id}
//	POST   /api/admin/agent-attachments/{id}/token {scopes?, expiresInDays?}
//	POST   /api/admin/agent-attachments/{id}/token/rotate {scopes?, expiresInDays?}
//	DELETE /api/admin/agent-attachments/{id}/token
//
// Attachment tokens are one-time plaintext secrets: stdout keeps metadata only,
// the plaintext goes to stderr (or a 0600 file via --token-out) and is never
// persisted otherwise.

const adminAgentAttachmentsPath = "/api/admin/agent-attachments"

func newAccountsAgentAttachmentsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "agent-attachments",
		Short: "AI 员工挂靠（管理员）",
		Long: `AI 员工挂靠管理（管理员）：把缺少人权的 AI 员工挂靠给 internal 账号（human 或 AI 员工），
受托方因此获得该 AI 员工的访问令牌（可快速登录/调用 API）。

  list [--agent-account-id] [--mentor-account-id]   GET    /api/admin/agent-attachments
  create --agent-account-id … --mentor-account-id … POST   /api/admin/agent-attachments
  revoke <id> --yes                                 DELETE /api/admin/agent-attachments/{id}
  token-issue <id> [--scopes …] [--expires-in-days] POST   /api/admin/agent-attachments/{id}/token
  token-rotate <id> [--scopes …] [--expires-in-days] POST  /api/admin/agent-attachments/{id}/token/rotate
  token-revoke <id> --yes                           DELETE /api/admin/agent-attachments/{id}/token

令牌明文只出现一次：默认打印到 stderr，或 --token-out 写入 0600 文件。`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newAgentAttachmentsListCommand(a),
		newAgentAttachmentsCreateCommand(a),
		newAgentAttachmentsRevokeCommand(a),
		newAgentAttachmentsTokenIssueCommand(a),
		newAgentAttachmentsTokenRotateCommand(a),
		newAgentAttachmentsTokenRevokeCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func agentAttachmentPath(id, suffix string) string {
	return adminAgentAttachmentsPath + "/" + url.PathEscape(id) + suffix
}

func newAgentAttachmentsListCommand(a *App) *cobra.Command {
	var (
		page            int
		pageSize        int
		agentAccountID  string
		mentorAccountID string
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出 AI 员工挂靠（GET /api/admin/agent-attachments）",
		Long: `列出挂靠关系与令牌元数据（前缀/作用域/状态/到期/最近使用；不含明文）。
可按 --agent-account-id / --mentor-account-id 过滤，--page / --page-size 分页。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxListPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxListPageSize))
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			if v := strings.TrimSpace(agentAccountID); v != "" {
				query.Set("agentAccountId", v)
			}
			if v := strings.TrimSpace(mentorAccountID); v != "" {
				query.Set("mentorAccountId", v)
			}
			path := apiclient.WithQuery(adminAgentAttachmentsPath, query)
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			response := objectOf(value)
			items, _ := response["items"].([]any)
			rows := make([][]string, 0, len(items))
			for _, raw := range items {
				att := objectOf(raw)
				token := objectOf(att["token"])
				rows = append(rows, []string{
					output.Field(att, "id"),
					firstNonEmpty(output.Field(att, "agentUsername"), output.Field(att, "agentAccountId")),
					firstNonEmpty(output.Field(att, "mentorUsername"), output.Field(att, "mentorAccountId")),
					output.Field(att, "statusLabel"),
					output.Field(att, "expiresAt"),
					output.Field(token, "prefix"),
					output.Field(token, "statusLabel"),
					output.Field(token, "lastUsedAt"),
				})
			}
			return a.writeList(auth.Resolved, items,
				[]string{"ID", "AI-EMPLOYEE", "MENTOR", "STATUS", "EXPIRES", "TOKEN-PREFIX", "TOKEN-STATUS", "LAST-USED"}, rows)
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxListPageSize))
	command.Flags().StringVar(&agentAccountID, "agent-account-id", "", "按被挂靠 AI 员工账号 id 过滤")
	command.Flags().StringVar(&mentorAccountID, "mentor-account-id", "", "按受托方账号 id 过滤")
	return command
}

func newAgentAttachmentsCreateCommand(a *App) *cobra.Command {
	var (
		agentAccountID  string
		mentorAccountID string
		expiresAt       string
		yes             bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "创建 AI 员工挂靠（POST /api/admin/agent-attachments）",
		Long: `把 AI 员工挂靠给另一个 internal 账号（human 或 AI 员工）。

  --agent-account-id   被挂靠 AI 员工账号 id（internal、actor_kind=agent、active，必填）
  --mentor-account-id  受托方账号 id（internal、active，必填；不能与 AI 员工相同）
  --expires-at         可选到期时间（RFC3339，必须是将来的时间）
  --yes                跳过确认直接执行`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := strings.TrimSpace(agentAccountID)
			mentorID := strings.TrimSpace(mentorAccountID)
			if agentID == "" || mentorID == "" {
				return newUsageError("--agent-account-id 与 --mentor-account-id 必填")
			}
			if agentID == mentorID {
				return newUsageError("--agent-account-id 与 --mentor-account-id 不能相同")
			}
			body := map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}
			if v := strings.TrimSpace(expiresAt); v != "" {
				body["expiresAt"] = v
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := fmt.Sprintf("创建 AI 员工挂靠：AI 员工 %s → 受托方 %s\n受托方将获得控制该 AI 员工（签发/轮换/吊销访问令牌与快速登录链接）的能力。", agentID, mentorID)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, adminAgentAttachmentsPath, body)
			if err != nil {
				return err
			}
			att, err := unwrapObject(value, "attachment", "创建挂靠")
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, att, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", output.Field(att, "id")},
					{"AI-EMPLOYEE", output.Field(att, "agentUsername")},
					{"MENTOR", output.Field(att, "mentorUsername")},
					{"STATUS", output.Field(att, "statusLabel")},
					{"EXPIRES", output.Field(att, "expiresAt")},
					{"CREATED", output.Field(att, "createdAt")},
				})
			})
		},
	}
	command.Flags().StringVar(&agentAccountID, "agent-account-id", "", "被挂靠 AI 员工账号 id（必填）")
	command.Flags().StringVar(&mentorAccountID, "mentor-account-id", "", "受托方账号 id（必填）")
	command.Flags().StringVar(&expiresAt, "expires-at", "", "到期时间（RFC3339，可选）")
	addYesFlag(command, &yes)
	return command
}

func newAgentAttachmentsRevokeCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "revoke <id>",
		Short: "撤销 AI 员工挂靠（DELETE /api/admin/agent-attachments/{id}）",
		Long:  `撤销挂靠并吊销其关联访问令牌；URL 令牌登录身份立即失效。`,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("挂靠 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("撤销 AI 员工挂靠 "+id+"\n关联访问令牌将立即吊销，URL 令牌登录身份立即失效。", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, agentAttachmentPath(id, ""), nil)
			if err != nil {
				return err
			}
			response := objectOf(value)
			revoked, _ := response["revoked"].(bool)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				if revoked {
					fmt.Fprintf(a.Out, "挂靠 %s 已撤销，关联令牌已吊销。\n", id)
				} else {
					fmt.Fprintf(a.Out, "挂靠 %s 此前已撤销（幂等，无额外变更）。\n", id)
				}
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newAgentAttachmentsTokenIssueCommand(a *App) *cobra.Command {
	return newAgentAttachmentTokenCommand(a, false)
}

func newAgentAttachmentsTokenRotateCommand(a *App) *cobra.Command {
	return newAgentAttachmentTokenCommand(a, true)
}

func newAgentAttachmentTokenCommand(a *App, rotate bool) *cobra.Command {
	var (
		scopes        []string
		expiresInDays int
		tokenOut      string
		yes           bool
	)
	use := "token-issue <id>"
	short := "为挂靠签发 AI 员工访问令牌（POST /api/admin/agent-attachments/{id}/token）"
	pathSuffix := "/token"
	planPrefix := "为挂靠 %s 签发 AI 员工访问令牌"
	if rotate {
		use = "token-rotate <id>"
		short = "轮换挂靠访问令牌（POST /api/admin/agent-attachments/{id}/token/rotate）"
		pathSuffix = "/token/rotate"
		planPrefix = "轮换挂靠 %s 的访问令牌（旧令牌立即失效）"
	}
	command := &cobra.Command{
		Use:   use,
		Short: short,
		Long: `为挂靠的 AI 员工签发/轮换一枚 issued_via=attachment 的访问令牌。

  --scopes            作用域，可重复（缺省＝AI 员工当前能力内全部可用 scope；不得超出白名单或 AI 员工当前能力）
  --expires-in-days   有效天数（1-90，缺省 30；不晚于挂靠到期）
  --token-out         把明文令牌写入该路径（0600，不打印内容）
  --yes               跳过确认直接执行

令牌明文只出现一次：默认打印到 stderr，或写入 --token-out 文件。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("挂靠 id 不能为空")
			}
			cleaned := make([]string, 0, len(scopes))
			for _, raw := range scopes {
				scope := strings.TrimSpace(raw)
				if scope == "" {
					return newUsageError("--scopes 不能包含空值")
				}
				cleaned = append(cleaned, scope)
			}
			if cmd.Flags().Changed("expires-in-days") && (expiresInDays < 1 || expiresInDays > 90) {
				return newUsageError("--expires-in-days 必须在 1-90 之间")
			}
			body := map[string]any{}
			if len(cleaned) > 0 {
				body["scopes"] = cleaned
			}
			if cmd.Flags().Changed("expires-in-days") {
				body["expiresInDays"] = expiresInDays
			}
			if strings.TrimSpace(tokenOut) != "" {
				if err := validateSecretPath(tokenOut); err != nil {
					return err
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive(fmt.Sprintf(planPrefix, id)+"\n明文令牌只显示一次，请立即交付受托方并妥善保存。", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, agentAttachmentPath(id, pathSuffix), body)
			if err != nil {
				return err
			}
			response := objectOf(value)
			token := stringValue(response, "token")
			if strings.TrimSpace(token) == "" {
				return newCLIError("挂靠令牌响应缺少一次性明文").
					withHint("先检查 `hive accounts agent-attachments list` 确认挂靠状态，不要重复执行。")
			}
			att, err := unwrapObject(value, "attachment", "挂靠令牌")
			if err != nil {
				return err
			}
			tokenMeta := objectOf(att["token"])
			if err := a.renderValue(auth.Resolved, att, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ATTACHMENT", output.Field(att, "id")},
					{"AI-EMPLOYEE", output.Field(att, "agentUsername")},
					{"TOKEN-ID", output.Field(tokenMeta, "id")},
					{"PREFIX", output.Field(tokenMeta, "prefix")},
					{"SCOPES", output.JoinScopes(tokenMeta["scopes"])},
					{"EXPIRES", output.Field(tokenMeta, "expiresAt")},
				})
			}); err != nil {
				return err
			}
			a.warn("一次性令牌只显示这一次，离开本屏后无法再取回，请立即保存。")
			if strings.TrimSpace(tokenOut) != "" {
				if err := writeSecretFile(tokenOut, ensureTrailingNewline(token)); err != nil {
					return err
				}
				fmt.Fprintf(a.Err, "令牌已写入 %s（权限 0600；内容不打印）。\n", tokenOut)
				return nil
			}
			fmt.Fprintf(a.Err, "令牌：%s\n", token)
			return nil
		},
	}
	command.Flags().StringSliceVar(&scopes, "scopes", nil, "作用域（可重复或逗号分隔；缺省＝AI 员工当前能力内全部可用 scope）")
	command.Flags().IntVar(&expiresInDays, "expires-in-days", 0, "有效天数（1-90，缺省 30）")
	command.Flags().StringVar(&tokenOut, "token-out", "", "把明文令牌写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newAgentAttachmentsTokenRevokeCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "token-revoke <id>",
		Short: "吊销挂靠访问令牌（DELETE /api/admin/agent-attachments/{id}/token）",
		Long:  `吊销该挂靠的未吊销访问令牌；URL 令牌登录身份立即失效。`,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("挂靠 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("吊销挂靠 "+id+" 的访问令牌\nURL 令牌登录身份立即失效。", yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, agentAttachmentPath(id, "/token"), nil)
			if err != nil {
				return err
			}
			response := objectOf(value)
			revoked, _ := response["revoked"].(bool)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				if revoked {
					fmt.Fprintf(a.Out, "挂靠 %s 的访问令牌已吊销。\n", id)
				} else {
					fmt.Fprintf(a.Out, "挂靠 %s 当前没有有效访问令牌（幂等，无额外变更）。\n", id)
				}
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}
