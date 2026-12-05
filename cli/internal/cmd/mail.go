package cmd

// Mail surface: the self-service Webmail BFF and the admin mailbox control
// plane. Every command maps to exactly one OpenAPI operation; nothing here
// invents endpoints.
//
// Scopes (enforced server-side; the CLI only explains them):
//
//	mail:read    session, mailboxes, list/read, attachments, images, contacts
//	mail:write   drafts, labels, keywords, move, contacts, mailbox/identity edits
//	mail:send    submission (hive mail send)
//	mail:admin   admin mailbox/alias control plane (admin accounts only)
//
// A token always acts on the mailbox bound to its own account: the CLI never
// sends an accountId, and the server rejects one if supplied.

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
	"github.com/jixoai/fde2e-hive/cli/internal/pkce"
)

const (
	// maxMailPageSize mirrors the Webmail list contract (limit 1-100).
	maxMailPageSize = 100
	// maxSendSubjectLength mirrors the composer's subject bound.
	maxSendSubjectLength = 1000
)

func newMailCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "mail",
		Short: "工作邮箱（Webmail 自助面 + 管理面）",
		Long: `读写当前账号绑定的工作邮箱，并（管理员）管理邮箱控制面。

自助命令（命令行的账号就是令牌所属账号，不能指定他人邮箱）：
  hive mail inbox                 会话概览（地址、配额、发件身份）
  hive mail list                  邮件列表（可 --unread / --starred / --search）
  hive mail read <id>             读信（默认只给纯文本；--html 显示清洗后的 HTML）
  hive mail send                  发信（--yes 确认后提交）
  hive mail mailboxes ...         标签/文件夹
  hive mail draft save|delete     草稿
  hive mail mark <id>             已读/星标
  hive mail move <id>             移到文件夹
  hive mail label <id>            增删自定义标签
  hive mail contacts ...          通讯录
  hive mail attach <path>         上传附件（返回 blobId，供 send 使用）
  hive mail attachment <blobId>   下载附件（必填 --out）

管理命令（需管理员账号 + mail:read / mail:admin）：
  hive mail admin mailboxes list|get|create|update|delete|reset-password
  hive mail admin aliases list|create|delete
  hive mail admin health|reconcile|retry-jobs

安全：邮件只属于令牌绑定的账号；无对应 scope 的令牌返回 403。`,
		Example: `  hive mail inbox
  hive mail list --unread --limit 10
  hive mail read A3f9 -o json
  hive mail send --to alice@example.com --subject "周报" --text-file body.txt --yes
  hive mail attach ./report.pdf
  hive mail attachment b-123 --out ./report.pdf
  hive mail admin mailboxes list --status active`,
	}
	command.AddCommand(
		newMailInboxCommand(a),
		newMailMeCommand(a),
		newMailListCommand(a),
		newMailReadCommand(a),
		newMailSendCommand(a),
		newMailMailboxesCommand(a),
		newMailImageCommand(a),
		newMailDraftCommand(a),
		newMailMarkCommand(a),
		newMailMoveCommand(a),
		newMailLabelCommand(a),
		newMailContactsCommand(a),
		newMailAttachCommand(a),
		newMailAttachmentCommand(a),
		newMailIdentitiesCommand(a),
		newMailRecipientsCommand(a),
		newMailAdminCommand(a),
	)
	return command
}

// mailPath builds a Webmail BFF path from escaped segments.
func mailPath(segments ...string) string {
	escaped := make([]string, 0, len(segments))
	for _, segment := range segments {
		escaped = append(escaped, url.PathEscape(segment))
	}
	return "/api/mail/webmail/" + strings.Join(escaped, "/")
}

// ---------------------------------------------------------------------------
// Self-service reads
// ---------------------------------------------------------------------------

func newMailInboxCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "inbox",
		Short: "邮箱会话概览（GET /api/mail/webmail/session）",
		Long: `返回当前账号唯一工作邮箱的地址、配额、状态、发件身份与能力限制。

-o json 输出稳定 JSON，适合脚本解析。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, mailPath("session"), nil)
			if err != nil {
				return err
			}
			info := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := [][2]string{
					{"地址", output.Field(info, "address")},
					{"展示名", output.Field(info, "displayName")},
					{"状态", output.Field(info, "status")},
					{"跟随 Hive 密码", output.Field(info, "followsHive")},
					{"发件身份", output.Field(objectOf(info["identity"]), "email")},
				}
				if quota := objectOf(info["quota"]); len(quota) > 0 {
					rows = append(rows, [2]string{"已用/配额", output.Field(quota, "usedBytes") + " / " + output.Field(quota, "limitBytes")})
				}
				if sendQuota := objectOf(info["sendQuota"]); len(sendQuota) > 0 {
					rows = append(rows, [2]string{"今日发送", output.Field(sendQuota, "used") + " / " + output.Field(sendQuota, "limit")})
				}
				return writeDetailTable(a.Out, rows)
			})
		},
	}
}

func newMailMeCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "me",
		Short: "我的工作邮箱控制面信息（GET /api/mail/me）",
		Long: `返回当前账号的邮箱地址、状态、配额/用量、别名与 IMAP/SMTP 客户端参数。

与 ` + "`hive mail inbox`" + ` 的区别：me 读 Hive 控制面（含客户端参数），
inbox 读 Webmail 会话（含发件身份与发送额度）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/mail/me", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, mailboxDetailRows(objectOf(value)))
			})
		},
	}
}

func newMailListCommand(a *App) *cobra.Command {
	var (
		mailbox  string
		position int
		limit    int
		search   string
		unread   bool
		starred  bool
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "邮件列表（GET /api/mail/webmail/emails）",
		Long: `按文件夹/位置/搜索列出邮件（headers only，不含正文）。

不传 --mailbox 时跨全部文件夹返回最近邮件。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 || limit > maxMailPageSize {
				return newUsageError(fmt.Sprintf("--limit 必须在 1-%d 之间", maxMailPageSize))
			}
			if position < 0 {
				return newUsageError("--position 必须 >= 0")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(mailbox) != "" {
				query.Set("mailbox", strings.TrimSpace(mailbox))
			}
			query.Set("position", strconv.Itoa(position))
			query.Set("limit", strconv.Itoa(limit))
			if strings.TrimSpace(search) != "" {
				query.Set("search", strings.TrimSpace(search))
			}
			if unread {
				query.Set("unread", "1")
			}
			if starred {
				query.Set("starred", "1")
			}
			path := mailPath("emails") + "?" + query.Encode()
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "邮件列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				email := objectOf(item)
				rows = append(rows, []string{
					output.Field(email, "id"),
					output.Field(email, "receivedAt"),
					output.Field(email, "subject"),
					addressList(email["from"]),
					statusFlags(email),
					output.Field(email, "preview"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "RECEIVED", "SUBJECT", "FROM", "FLAGS", "PREVIEW"}, rows)
		},
	}
	command.Flags().StringVar(&mailbox, "mailbox", "", "文件夹 id（缺省＝全部文件夹）")
	command.Flags().IntVar(&position, "position", 0, "起始位置（从 0 开始）")
	command.Flags().IntVar(&limit, "limit", 25, fmt.Sprintf("每页条数（1-%d）", maxMailPageSize))
	command.Flags().StringVar(&search, "search", "", "全文搜索关键字")
	command.Flags().BoolVar(&unread, "unread", false, "只看未读")
	command.Flags().BoolVar(&starred, "starred", false, "只看星标")
	return command
}

func newMailReadCommand(a *App) *cobra.Command {
	var (
		html        bool
		remoteImage bool
		out         string
	)
	command := &cobra.Command{
		Use:   "read <id>",
		Short: "读信（GET /api/mail/webmail/emails/{id}）",
		Long: `读取一封邮件。默认表格展示 headers + 纯文本正文。

--html         额外打印服务端已清洗的 HTML（脚本/事件/样式已移除）
--remote-image 放行远程图片（默认阻止，属显式同意）
--out <path>   把正文写入 0600 文件（纯文本优先，缺省用 HTML）`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邮件 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := mailPath("emails", id)
			if remoteImage {
				path += "?remoteImages=1"
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			email := objectOf(value)
			body, _ := email["text"].(string)
			if body == "" {
				body, _ = email["html"].(string)
			}
			if strings.TrimSpace(out) != "" {
				if err := validateSecretPath(out); err != nil {
					return err
				}
				if err := a.writeContentFile(out, body); err != nil {
					return err
				}
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := [][2]string{
					{"ID", output.Field(email, "id")},
					{"主题", output.Field(email, "subject")},
					{"发件人", addressList(email["from"])},
					{"收件人", addressList(email["to"])},
					{"抄送", addressList(email["cc"])},
					{"时间", firstNonEmpty(output.Field(email, "receivedAt"), output.Field(email, "sentAt"))},
					{"附件数", output.Field(email, "hasAttachment")},
					{"远程图片", output.Field(objectOf(email["remoteImages"]), "blockedCount")},
				}
				if err := writeDetailTable(a.Out, rows); err != nil {
					return err
				}
				// --out mode keeps the body out of stdout: the file is the artifact
				// and the table stays scriptable.
				if strings.TrimSpace(out) != "" {
					return nil
				}
				if html {
					content, _ := email["html"].(string)
					fmt.Fprintln(a.Out, "\n--- HTML ---")
					fmt.Fprintln(a.Out, content)
				}
				fmt.Fprintln(a.Out, "\n--- 正文 ---")
				fmt.Fprintln(a.Out, body)
				return nil
			})
		},
	}
	command.Flags().BoolVar(&html, "html", false, "同时打印服务端清洗后的 HTML")
	command.Flags().BoolVar(&remoteImage, "remote-image", false, "显式放行远程图片")
	command.Flags().StringVar(&out, "out", "", "把正文写入该文件（0600）")
	return command
}

// ---------------------------------------------------------------------------
// Send
// ---------------------------------------------------------------------------

func newMailSendCommand(a *App) *cobra.Command {
	var (
		to          []string
		cc          []string
		bcc         []string
		subject     string
		text        string
		textFile    string
		htmlFile    string
		attachment  []string
		draftID     string
		identityID  string
		inReplyTo   string
		requestID   string
		idempotency string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "send",
		Short: "发信（POST /api/mail/webmail/send；需 mail:send）",
		Long: `提交一封邮件。草稿 → EmailSubmission → 写入已发送，幂等键避免重试重复发送。

幂等键（服务端要求必须带 requestId 或 Idempotency-Key 之一）：
  缺省时 CLI 自动生成一个随机 requestId 写入请求体；
  重试同一次发送要复用同一 key，请显式传 --request-id（或 --idempotency-key）。

正文来源（二选一，可都不填）：
  --text "..."       直接给纯文本
  --text-file <path> 从文件读取纯文本
  --html-file <path> 从文件读取 HTML（同时带纯文本更佳）

附件先用 ` + "`hive mail attach <path>`" + ` 上传，拿到的 blobId 传给 --attachment
（格式：--attachment blobId:name:type，name/type 可省略）。

未加 --yes 时只打印计划；非交互环境必须显式 --yes。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			recipients, err := mailRecipients(to, cc, bcc)
			if err != nil {
				return err
			}
			if len(recipients.to) == 0 && len(recipients.cc) == 0 && len(recipients.bcc) == 0 {
				return newUsageError("至少需要一个 --to / --cc / --bcc")
			}
			if len([]rune(subject)) > maxSendSubjectLength {
				return newUsageError(fmt.Sprintf("--subject 最多 %d 个字符", maxSendSubjectLength))
			}
			textBody, err := mailTextBody(text, textFile)
			if err != nil {
				return err
			}
			htmlBody, err := readOptionalFile(htmlFile, "--html-file")
			if err != nil {
				return err
			}
			attachments, err := parseAttachmentFlags(attachment)
			if err != nil {
				return err
			}
			body := map[string]any{}
			if len(recipients.to) > 0 {
				body["to"] = recipients.to
			}
			if len(recipients.cc) > 0 {
				body["cc"] = recipients.cc
			}
			if len(recipients.bcc) > 0 {
				body["bcc"] = recipients.bcc
			}
			if subject != "" {
				body["subject"] = subject
			}
			if textBody != "" {
				body["text"] = textBody
			}
			if htmlBody != "" {
				body["html"] = htmlBody
			}
			if len(attachments) > 0 {
				body["attachments"] = attachments
			}
			if strings.TrimSpace(draftID) != "" {
				body["draftId"] = strings.TrimSpace(draftID)
			}
			if strings.TrimSpace(identityID) != "" {
				body["identityId"] = strings.TrimSpace(identityID)
			}
			if strings.TrimSpace(inReplyTo) != "" {
				body["inReplyTo"] = []string{strings.TrimSpace(inReplyTo)}
			}
			// The server rejects a send without an idempotency key (400
			// E_WEBMAIL_INVALID). An explicit --request-id always wins; when
			// neither flag is set the CLI generates one so a bare
			// `hive mail send` works. A retry must reuse the same key, which
			// means passing --request-id/--idempotency-key explicitly.
			if value := strings.TrimSpace(requestID); value != "" {
				body["requestId"] = value
			} else if strings.TrimSpace(idempotency) == "" {
				key, err := a.mailSendRequestID()
				if err != nil {
					return err
				}
				body["requestId"] = key
			}
			plan := "发送邮件到 " + strings.Join(mailRecipientEmails(recipients), ", ")
			if subject != "" {
				plan += "\n主题：" + subject
			}
			if len(attachments) > 0 {
				plan += fmt.Sprintf("\n附件：%d 个", len(attachments))
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			request := apiclient.Request{Method: http.MethodPost, Path: mailPath("send"), Body: mustJSONBody(a, body)}
			if key := strings.TrimSpace(idempotency); key != "" {
				request.Headers = http.Header{"Idempotency-Key": {key}}
			}
			response, err := auth.Client.Do(cmd.Context(), request)
			if err != nil {
				return err
			}
			result, err := output.DecodeAny(response.Body)
			if err != nil {
				return newCLIError("解析发信响应失败：" + err.Error())
			}
			summary := objectOf(result)
			return a.renderValue(auth.Resolved, result, "table", func() error {
				rows := [][2]string{
					{"已发送", output.Field(summary, "sent")},
					{"邮件 id", output.Field(summary, "emailId")},
					{"提交 id", output.Field(summary, "submissionId")},
				}
				if value := output.Field(summary, "sentError"); value != "" && value != "-" {
					rows = append(rows, [2]string{"写入已发送失败", value})
				}
				return writeDetailTable(a.Out, rows)
			})
		},
	}
	command.Flags().StringSliceVar(&to, "to", nil, "收件人（可重复或逗号分隔）")
	command.Flags().StringSliceVar(&cc, "cc", nil, "抄送")
	command.Flags().StringSliceVar(&bcc, "bcc", nil, "密送")
	command.Flags().StringVar(&subject, "subject", "", "主题")
	command.Flags().StringVar(&text, "text", "", "纯文本正文")
	command.Flags().StringVar(&textFile, "text-file", "", "从文件读取纯文本正文")
	command.Flags().StringVar(&htmlFile, "html-file", "", "从文件读取 HTML 正文")
	command.Flags().StringArrayVar(&attachment, "attachment", nil, "附件：blobId[:name[:type]]（可重复）")
	command.Flags().StringVar(&draftID, "draft-id", "", "复用已保存的草稿（发送成功后删除）")
	command.Flags().StringVar(&identityID, "identity-id", "", "发件身份 id（缺省用账号默认身份）")
	command.Flags().StringVar(&inReplyTo, "in-reply-to", "", "回复的 Message-ID")
	command.Flags().StringVar(&requestID, "request-id", "", "幂等键；缺省由 CLI 自动生成随机值（重试请显式复用同一 key）")
	command.Flags().StringVar(&idempotency, "idempotency-key", "", "Idempotency-Key 请求头（服务端优先于 --request-id）")
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// Mailboxes, drafts, flags
// ---------------------------------------------------------------------------

func newMailMailboxesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "mailboxes",
		Short: "标签/文件夹（Webmail mailboxes）",
	}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出文件夹与未读数（GET /api/mail/webmail/mailboxes）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, mailPath("mailboxes"), nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "文件夹列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				box := objectOf(item)
				rows = append(rows, []string{
					output.Field(box, "id"),
					output.Field(box, "name"),
					firstNonEmpty(output.Field(box, "role"), "-"),
					output.Field(box, "totalEmails"),
					output.Field(box, "unreadEmails"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "NAME", "ROLE", "TOTAL", "UNREAD"}, rows)
		},
	})
	var (
		createName   string
		createParent string
	)
	create := &cobra.Command{
		Use:   "create",
		Short: "新建标签/文件夹（POST /api/mail/webmail/mailboxes）",
		Long:  `创建自定义 mailbox（role 为空）；系统文件夹由引擎管理，不能经此创建。`,
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(createName) == "" {
				return newUsageError("--name 必填")
			}
			body := map[string]any{"name": strings.TrimSpace(createName)}
			if strings.TrimSpace(createParent) != "" {
				body["parentId"] = strings.TrimSpace(createParent)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, mailPath("mailboxes"), body)
			if err != nil {
				return err
			}
			created := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", output.Field(created, "id")},
					{"名称", output.Field(created, "name")},
					{"父文件夹", output.Field(created, "parentId")},
				})
			})
		},
	}
	create.Flags().StringVar(&createName, "name", "", "文件夹名称（必填，≤100 字）")
	create.Flags().StringVar(&createParent, "parent", "", "父文件夹 id")
	command.AddCommand(create)

	var renameName string
	rename := &cobra.Command{
		Use:   "rename <id>",
		Short: "重命名标签/文件夹（PATCH /api/mail/webmail/mailboxes/{id}）",
		Long:  `只允许自定义 mailbox；系统文件夹会被拒绝。`,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("文件夹 id 不能为空")
			}
			if strings.TrimSpace(renameName) == "" {
				return newUsageError("--name 必填")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, mailPath("mailboxes", id),
				map[string]any{"name": strings.TrimSpace(renameName)})
			if err != nil {
				return err
			}
			updated := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", output.Field(updated, "id")},
					{"名称", output.Field(updated, "name")},
				})
			})
		},
	}
	rename.Flags().StringVar(&renameName, "name", "", "新名称（必填，≤100 字）")
	command.AddCommand(rename)

	deleteYes := false
	remove := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除标签/文件夹（DELETE /api/mail/webmail/mailboxes/{id}）",
		Long:  `只允许自定义 mailbox；邮件仍保留在其它文件夹。`,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("文件夹 id 不能为空")
			}
			if err := a.confirmDestructive("删除文件夹 "+id+"（邮件仍保留在其它文件夹）", deleteYes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, mailPath("mailboxes", id), nil); err != nil {
				return err
			}
			a.info("已删除文件夹 %s\n", id)
			return nil
		},
	}
	addYesFlag(remove, &deleteYes)
	command.AddCommand(remove)
	return command
}

// newMailImageCommand proxies a remote image referenced by a message so an
// agent can fetch a blocked inline image without a browser.
func newMailImageCommand(a *App) *cobra.Command {
	var out string
	command := &cobra.Command{
		Use:   "image <url>",
		Short: "代理远程图片（GET /api/mail/webmail/images）",
		Long: `只拉取公网 http(s) 80/443 图片（服务端限制 10s/10 MiB，拒绝私网地址）。
--out 必填：以 0600 写入该文件；CLI 不把图片二进制打印到终端。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := strings.TrimSpace(args[0])
			if raw == "" {
				return newUsageError("图片 URL 不能为空")
			}
			destination := strings.TrimSpace(out)
			if destination == "" {
				return newUsageError("--out 必填：CLI 不把图片二进制打印到终端")
			}
			if err := validateSecretPath(destination); err != nil {
				return err
			}
			query := url.Values{}
			query.Set("url", raw)
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := mailPath("images") + "?" + query.Encode()
			size, sum, err := a.streamDownloadToFile(cmd, auth, path, destination, mailDownloadTarget("图片"))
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
	command.Flags().StringVar(&out, "out", "", "图片写入路径（必填，0600）")
	return command
}

func newMailDraftCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "draft",
		Short: "草稿（Webmail drafts）",
	}
	var (
		to         []string
		subject    string
		text       string
		textFile   string
		draftID    string
		identityID string
	)
	save := &cobra.Command{
		Use:   "save",
		Short: "保存草稿（POST /api/mail/webmail/drafts）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			recipients, err := mailRecipients(to, nil, nil)
			if err != nil {
				return err
			}
			textBody, err := mailTextBody(text, textFile)
			if err != nil {
				return err
			}
			body := map[string]any{}
			if len(recipients.to) > 0 {
				body["to"] = recipients.to
			}
			if subject != "" {
				body["subject"] = subject
			}
			if textBody != "" {
				body["text"] = textBody
			}
			if strings.TrimSpace(draftID) != "" {
				body["draftId"] = strings.TrimSpace(draftID)
			}
			if strings.TrimSpace(identityID) != "" {
				body["identityId"] = strings.TrimSpace(identityID)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, mailPath("drafts"), body)
			if err != nil {
				return err
			}
			draft := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"草稿 id", output.Field(draft, "id")},
					{"保存时间", output.Field(draft, "savedAt")},
				})
			})
		},
	}
	save.Flags().StringSliceVar(&to, "to", nil, "收件人（可留空）")
	save.Flags().StringVar(&subject, "subject", "", "主题")
	save.Flags().StringVar(&text, "text", "", "纯文本正文")
	save.Flags().StringVar(&textFile, "text-file", "", "从文件读取正文")
	save.Flags().StringVar(&draftID, "draft-id", "", "替换该草稿（旧快照删除）")
	save.Flags().StringVar(&identityID, "identity-id", "", "发件身份 id")
	command.AddCommand(save)

	var deleteYes bool
	remove := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除草稿（DELETE /api/mail/webmail/drafts/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("草稿 id 不能为空")
			}
			if err := a.confirmDestructive("删除草稿 "+id, deleteYes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, mailPath("drafts", id), nil); err != nil {
				return err
			}
			a.info("已删除草稿 %s\n", id)
			return nil
		},
	}
	addYesFlag(remove, &deleteYes)
	command.AddCommand(remove)
	return command
}

func newMailMarkCommand(a *App) *cobra.Command {
	var (
		seen    bool
		unseen  bool
		flagged bool
		clear   bool
	)
	command := &cobra.Command{
		Use:   "mark <id>",
		Short: "标记已读/星标（POST /api/mail/webmail/emails/{id}/keywords）",
		Long:  `只接受 $seen 与 $flagged 两个关键字；--clear 表示清除对应标记。`,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邮件 id 不能为空")
			}
			if !seen && !unseen && !flagged {
				return newUsageError("至少选择 --seen / --unseen / --flagged 之一")
			}
			changes := map[string]bool{}
			value := !clear
			if seen {
				changes["$seen"] = value
			}
			if unseen {
				changes["$seen"] = !value
			}
			if flagged {
				changes["$flagged"] = value
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			valueResult, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, mailPath("emails", id, "keywords"),
				map[string]any{"keywords": changes})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, valueResult, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"邮件 id", id}, {"关键字", joinBoolMap(changes)}})
			})
		},
	}
	command.Flags().BoolVar(&seen, "seen", false, "标记已读")
	command.Flags().BoolVar(&unseen, "unseen", false, "标记未读")
	command.Flags().BoolVar(&flagged, "flagged", false, "标记星标")
	command.Flags().BoolVar(&clear, "clear", false, "清除所选标记（对 --unseen 无意义）")
	return command
}

func newMailMoveCommand(a *App) *cobra.Command {
	var mailbox string
	command := &cobra.Command{
		Use:   "move <id>",
		Short: "移动邮件到文件夹（POST /api/mail/webmail/emails/{id}/move）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邮件 id 不能为空")
			}
			target := strings.TrimSpace(mailbox)
			if target == "" {
				return newUsageError("--mailbox 必填（目标文件夹 id）")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, mailPath("emails", id, "move"),
				map[string]any{"mailboxId": target}); err != nil {
				return err
			}
			a.info("已移动邮件 %s 到文件夹 %s\n", id, target)
			return nil
		},
	}
	command.Flags().StringVar(&mailbox, "mailbox", "", "目标文件夹 id（必填）")
	return command
}

func newMailLabelCommand(a *App) *cobra.Command {
	var (
		add    []string
		remove []string
	)
	command := &cobra.Command{
		Use:   "label <id>",
		Short: "增删自定义标签（POST /api/mail/webmail/emails/{id}/mailboxes）",
		Long: `只变更自定义文件夹成员关系，不把邮件移出收件箱；至少保留一个文件夹。

  --add <mailboxId>     增加标签（可重复）
  --remove <mailboxId>  移除标签（可重复）`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邮件 id 不能为空")
			}
			if len(add) == 0 && len(remove) == 0 {
				return newUsageError("至少需要一个 --add 或 --remove")
			}
			body := map[string]any{}
			if len(add) > 0 {
				body["add"] = add
			}
			if len(remove) > 0 {
				body["remove"] = remove
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, mailPath("emails", id, "mailboxes"), body); err != nil {
				return err
			}
			a.info("已更新邮件 %s 的标签\n", id)
			return nil
		},
	}
	command.Flags().StringSliceVar(&add, "add", nil, "增加标签的 mailbox id")
	command.Flags().StringSliceVar(&remove, "remove", nil, "移除标签的 mailbox id")
	return command
}

// ---------------------------------------------------------------------------
// Contacts
// ---------------------------------------------------------------------------

func newMailContactsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "contacts",
		Short: "通讯录（Webmail contacts）",
	}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出联系人（GET /api/mail/webmail/contacts）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, mailPath("contacts"), nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "通讯录")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				contact := objectOf(item)
				rows = append(rows, []string{
					output.Field(contact, "id"),
					output.Field(contact, "name"),
					addressList(contact["emails"]),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items, []string{"ID", "NAME", "EMAILS"}, rows)
		},
	})
	var (
		name  string
		email string
	)
	create := &cobra.Command{
		Use:   "create",
		Short: "新建联系人（POST /api/mail/webmail/contacts）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(email) == "" {
				return newUsageError("--email 必填")
			}
			body := map[string]any{"email": strings.TrimSpace(email)}
			if strings.TrimSpace(name) != "" {
				body["name"] = strings.TrimSpace(name)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, mailPath("contacts"), body)
			if err != nil {
				return err
			}
			contact := objectOf(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"联系人 id", output.Field(contact, "id")},
					{"姓名", output.Field(contact, "name")},
					{"邮箱", addressList(contact["emails"])},
				})
			})
		},
	}
	create.Flags().StringVar(&name, "name", "", "姓名（可空，缺省用邮箱前缀）")
	create.Flags().StringVar(&email, "email", "", "邮箱地址（必填）")
	command.AddCommand(create)

	var deleteYes bool
	remove := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除联系人（DELETE /api/mail/webmail/contacts/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("联系人 id 不能为空")
			}
			if err := a.confirmDestructive("删除联系人 "+id, deleteYes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, mailPath("contacts", id), nil); err != nil {
				return err
			}
			a.info("已删除联系人 %s\n", id)
			return nil
		},
	}
	addYesFlag(remove, &deleteYes)
	command.AddCommand(remove)
	return command
}

// ---------------------------------------------------------------------------
// Attachments
// ---------------------------------------------------------------------------

func newMailAttachCommand(a *App) *cobra.Command {
	var contentType string
	command := &cobra.Command{
		Use:   "attach <path>",
		Short: "上传附件（POST /api/mail/webmail/attachments；需 mail:write）",
		Long: `以原始二进制上传单个附件（上限 50 MB），返回 blobId。

把 blobId 传给 ` + "`hive mail send --attachment`" + `。--type 缺省按扩展名推断。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := strings.TrimSpace(args[0])
			if path == "" {
				return newUsageError("文件路径不能为空")
			}
			info, err := os.Stat(path)
			if err != nil {
				return newCLIError("读取附件失败：" + err.Error())
			}
			if info.IsDir() {
				return newUsageError("附件必须是文件，不能是目录：" + path)
			}
			payload, err := os.ReadFile(path)
			if err != nil {
				return newCLIError("读取附件失败：" + err.Error())
			}
			mediaType := strings.TrimSpace(contentType)
			if mediaType == "" {
				mediaType = mime.TypeByExtension(filepath.Ext(path))
			}
			if mediaType == "" {
				mediaType = "application/octet-stream"
			}
			name := filepath.Base(path)
			query := url.Values{}
			query.Set("name", name)
			query.Set("type", mediaType)
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{
				Method:      http.MethodPost,
				Path:        mailPath("attachments") + "?" + query.Encode(),
				Body:        payload,
				ContentType: mediaType,
			})
			if err != nil {
				return err
			}
			result, err := output.DecodeAny(response.Body)
			if err != nil {
				return newCLIError("解析上传响应失败：" + err.Error())
			}
			upload := objectOf(result)
			return a.renderValue(auth.Resolved, result, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"blobId", output.Field(upload, "blobId")},
					{"文件名", output.Field(upload, "name")},
					{"类型", output.Field(upload, "type")},
					{"大小", output.Field(upload, "size")},
				})
			})
		},
	}
	command.Flags().StringVar(&contentType, "type", "", "Content-Type（缺省按扩展名推断）")
	return command
}

func newMailAttachmentCommand(a *App) *cobra.Command {
	var (
		out  string
		name string
		kind string
		inl  bool
	)
	command := &cobra.Command{
		Use:   "attachment <blobId>",
		Short: "下载附件（GET /api/mail/webmail/attachments）",
		Long: `流式下载一个附件到 --out（0600，失败不留半截文件）。默认 attachment 下载；
--inline 只对白名单图片返回原 MIME。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			blobID := strings.TrimSpace(args[0])
			if blobID == "" {
				return newUsageError("blobId 不能为空")
			}
			destination := strings.TrimSpace(out)
			if destination == "" {
				return newUsageError("--out 必填（下载目标路径）")
			}
			if err := validateSecretPath(destination); err != nil {
				return err
			}
			query := url.Values{}
			query.Set("blobId", blobID)
			if strings.TrimSpace(name) != "" {
				query.Set("name", strings.TrimSpace(name))
			}
			if strings.TrimSpace(kind) != "" {
				query.Set("type", strings.TrimSpace(kind))
			}
			if inl {
				query.Set("inline", "1")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			size, sum, err := a.streamDownloadToFile(cmd, auth, mailPath("attachments")+"?"+query.Encode(), destination, mailDownloadTarget("附件"))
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
	command.Flags().StringVar(&out, "out", "", "下载到该文件（必填，0600）")
	command.Flags().StringVar(&name, "name", "", "文件名（用于 Content-Disposition）")
	command.Flags().StringVar(&kind, "type", "", "期望的 Content-Type")
	command.Flags().BoolVar(&inl, "inline", false, "内联模式（仅白名单图片）")
	return command
}

// ---------------------------------------------------------------------------
// Identities / recipients
// ---------------------------------------------------------------------------

func newMailIdentitiesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "identities",
		Short: "发件身份（Webmail identities）",
	}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出发件身份（GET /api/mail/webmail/identities）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, mailPath("identities"), nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "发件身份")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				identity := objectOf(item)
				rows = append(rows, []string{
					output.Field(identity, "id"),
					output.Field(identity, "name"),
					output.Field(identity, "email"),
					output.Field(identity, "textSignature"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items, []string{"ID", "NAME", "EMAIL", "SIGNATURE"}, rows)
		},
	})
	var signature string
	update := &cobra.Command{
		Use:   "update <id>",
		Short: "更新发件身份签名（PATCH /api/mail/webmail/identities/{id}）",
		Long:  "只允许改纯文本签名（最多 2000 字符）；空字符串清除。",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("身份 id 不能为空")
			}
			if len([]rune(signature)) > 2000 {
				return newUsageError("--signature 最多 2000 个字符")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if _, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, mailPath("identities", id),
				map[string]any{"textSignature": signature}); err != nil {
				return err
			}
			a.info("已更新身份 %s 的签名\n", id)
			return nil
		},
	}
	update.Flags().StringVar(&signature, "signature", "", "纯文本签名（空字符串清除）")
	command.AddCommand(update)
	return command
}

func newMailRecipientsCommand(a *App) *cobra.Command {
	var limit int
	command := &cobra.Command{
		Use:   "recipients",
		Short: "最近收件人（GET /api/mail/webmail/recipients）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 || limit > 50 {
				return newUsageError("--limit 必须在 1-50 之间")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			query.Set("limit", strconv.Itoa(limit))
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, mailPath("recipients")+"?"+query.Encode(), nil)
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems([]byte(mustJSONValue(a, value)), "最近收件人")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				address := objectOf(item)
				rows = append(rows, []string{output.Field(address, "name"), output.Field(address, "email")})
			}
			return a.writeList(auth.Resolved, envelope.Items, []string{"NAME", "EMAIL"}, rows)
		},
	}
	command.Flags().IntVar(&limit, "limit", 20, "返回条数（1-50）")
	return command
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

type mailRecipientSet struct {
	to  []map[string]any
	cc  []map[string]any
	bcc []map[string]any
}

// mailRecipients parses "Name <addr>" / "addr" strings into JMAP address objects.
func mailRecipients(to, cc, bcc []string) (mailRecipientSet, error) {
	convert := func(values []string) ([]map[string]any, error) {
		out := make([]map[string]any, 0, len(values))
		for _, raw := range values {
			entry := strings.TrimSpace(raw)
			if entry == "" {
				continue
			}
			name, address := splitAddress(entry)
			if address == "" || !strings.Contains(address, "@") {
				return nil, fmt.Errorf("邮箱地址不合法：%q", entry)
			}
			item := map[string]any{"email": address}
			if name != "" {
				item["name"] = name
			}
			out = append(out, item)
		}
		return out, nil
	}
	var set mailRecipientSet
	var err error
	if set.to, err = convert(to); err != nil {
		return set, newUsageError(err.Error())
	}
	if set.cc, err = convert(cc); err != nil {
		return set, newUsageError(err.Error())
	}
	if set.bcc, err = convert(bcc); err != nil {
		return set, newUsageError(err.Error())
	}
	return set, nil
}

// splitAddress accepts "addr" and "Name <addr>".
func splitAddress(raw string) (name, address string) {
	raw = strings.TrimSpace(raw)
	if open := strings.LastIndex(raw, "<"); open >= 0 && strings.HasSuffix(raw, ">") {
		name = strings.TrimSpace(strings.Trim(raw[:open], `"`))
		address = strings.TrimSpace(strings.TrimSuffix(raw[open+1:], ">"))
		return name, address
	}
	return "", raw
}

func mailRecipientEmails(set mailRecipientSet) []string {
	emails := make([]string, 0, len(set.to)+len(set.cc)+len(set.bcc))
	for _, group := range [][]map[string]any{set.to, set.cc, set.bcc} {
		for _, item := range group {
			if email, ok := item["email"].(string); ok {
				emails = append(emails, email)
			}
		}
	}
	return emails
}

// parseAttachmentFlags turns blobId[:name[:type]] strings into JMAP attachment
// references. Windows drive letters are not a concern: blob ids are opaque.
func parseAttachmentFlags(values []string) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(values))
	for _, raw := range values {
		parts := strings.SplitN(strings.TrimSpace(raw), ":", 3)
		blobID := strings.TrimSpace(parts[0])
		if blobID == "" {
			return nil, newUsageError("--attachment 缺少 blobId")
		}
		item := map[string]any{"blobId": blobID}
		if len(parts) > 1 && strings.TrimSpace(parts[1]) != "" {
			item["name"] = strings.TrimSpace(parts[1])
		}
		if len(parts) > 2 && strings.TrimSpace(parts[2]) != "" {
			item["type"] = strings.TrimSpace(parts[2])
		}
		out = append(out, item)
	}
	return out, nil
}

// mailSendRequestID generates the default idempotency key for `mail send`.
// It reuses the PKCE nonce helper (16 random bytes from a.Rand, hex encoded →
// 32 visible-ASCII characters), which satisfies the server's key rules
// (non-empty, ≤128 bytes, printable ASCII only) and keeps the randomness
// injectable in tests. The value is unique per command invocation, so a retry
// call gets a NEW key unless the user passes --request-id/--idempotency-key.
func (a *App) mailSendRequestID() (string, error) {
	random := a.Rand
	if random == nil {
		random = rand.Reader
	}
	key, err := pkce.NewState(random)
	if err != nil {
		return "", newCLIError("生成幂等键失败：" + err.Error())
	}
	return key, nil
}

func mailTextBody(text, textFile string) (string, error) {
	if strings.TrimSpace(textFile) != "" {
		if strings.TrimSpace(text) != "" {
			return "", newUsageError("--text 与 --text-file 只能二选一")
		}
		payload, err := os.ReadFile(textFile)
		if err != nil {
			return "", newCLIError("读取正文文件失败：" + err.Error())
		}
		return string(payload), nil
	}
	return text, nil
}

func readOptionalFile(path, flag string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		return "", newCLIError("读取 " + flag + " 失败：" + err.Error())
	}
	return string(payload), nil
}

func addressList(value any) string {
	switch typed := value.(type) {
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			switch address := item.(type) {
			case map[string]any:
				email := output.Field(address, "email")
				if name := output.Field(address, "name"); name != "" && name != "-" {
					parts = append(parts, name+" <"+email+">")
				} else {
					parts = append(parts, email)
				}
			default:
				parts = append(parts, output.Cell(item))
			}
		}
		if len(parts) == 0 {
			return "-"
		}
		return strings.Join(parts, ", ")
	default:
		return output.Cell(value)
	}
}

func statusFlags(email map[string]any) string {
	flags := make([]string, 0, 2)
	if keywords := objectOf(email["keywords"]); len(keywords) > 0 {
		if _, ok := keywords["$seen"]; ok {
			flags = append(flags, "已读")
		} else {
			flags = append(flags, "未读")
		}
		if _, ok := keywords["$flagged"]; ok {
			flags = append(flags, "星标")
		}
	}
	if len(flags) == 0 {
		return "-"
	}
	return strings.Join(flags, ",")
}

func joinBoolMap(values map[string]bool) string {
	parts := make([]string, 0, len(values))
	for key, value := range values {
		parts = append(parts, key+"="+strconv.FormatBool(value))
	}
	if len(parts) == 0 {
		return "-"
	}
	// Stable order for reproducible output.
	for i := 1; i < len(parts); i++ {
		for j := i; j > 0 && parts[j] < parts[j-1]; j-- {
			parts[j], parts[j-1] = parts[j-1], parts[j]
		}
	}
	return strings.Join(parts, ",")
}

// mustJSONValue re-encodes an already decoded response so list commands can
// reuse decodeItems (which takes the raw body). It never fails: the value came
// from JSON, so encoding it back is lossless for the types involved.
func mustJSONValue(a *App, value any) string {
	if value == nil {
		return "{}"
	}
	payload, err := json.Marshal(value)
	if err != nil {
		a.warn("列表响应无法重新编码：%v", err)
		return "{}"
	}
	return string(payload)
}

// mustJSONBody encodes a request body, surfacing the (practically impossible)
// error through the CLI error type.
func mustJSONBody(a *App, body any) []byte {
	payload, err := json.Marshal(body)
	if err != nil {
		a.warn("请求体编码失败：%v", err)
		return nil
	}
	return payload
}

// mailDownloadTarget describes one Webmail binary download. A 403 for these
// commands is a token-scope problem, so the hint names the mail scopes rather
// than the skills ability.
func mailDownloadTarget(label string) downloadTarget {
	return downloadTarget{
		Capability: "邮件读取权限（mail:read）",
		NotFound:   "先用 `hive mail list` 找到有效的邮件/附件 id",
		Label:      label,
	}
}

// writeContentFile writes text to path with 0600 permissions via a temp file,
// so a failed write never truncates a previous copy.
func (a *App) writeContentFile(path, content string) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".hive-mail-*")
	if err != nil {
		return newCLIError("创建正文临时文件失败：" + err.Error())
	}
	tempName := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}
	if err := temp.Chmod(0o600); err != nil {
		cleanup()
		return newCLIError("设置正文文件权限失败：" + err.Error())
	}
	if _, err := temp.WriteString(content); err != nil {
		cleanup()
		return newCLIError("写入正文失败：" + err.Error())
	}
	if err := temp.Close(); err != nil {
		cleanup()
		return newCLIError("关闭正文文件失败：" + err.Error())
	}
	if err := os.Rename(tempName, path); err != nil {
		_ = os.Remove(path)
		if retryErr := os.Rename(tempName, path); retryErr != nil {
			_ = os.Remove(tempName)
			return newCLIError("写入正文文件失败：" + retryErr.Error())
		}
	}
	a.info("正文已写入 %s（0600；内容不打印）。\n", path)
	return nil
}
