package httpapi

// Webmail BFF HTTP surface (change feat-hive-webmail-v2).
//
// The browser only talks to these endpoints; the BFF resolves the signed-in
// account to its control-plane mailbox and uses a master-user JMAP token
// scoped to that mailbox. Client-supplied account ids/mailbox addresses are
// never accepted.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/session"
	"github.com/jixoai/fde2e-hive/server/internal/webmail"
)

func init() { registerAPISlice("webmail", registerWebmail) }

func registerWebmail(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-session-get",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/session",
		Summary:     "Webmail 会话",
		Description: "返回当前账号唯一邮箱的地址、配额、状态、身份与能力限制。目标地址只由服务端控制面解析。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 502, 503},
	}, a.webmailSession)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-mailboxes-list",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/mailboxes",
		Summary:     "Webmail 邮箱列表",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 502, 503},
	}, a.webmailMailboxes)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-mailbox-create",
		Method:      http.MethodPost,
		Path:        "/api/mail/webmail/mailboxes",
		Summary:     "Webmail 新建标签/文件夹",
		Description: "创建自定义 mailbox（role 为空）；系统文件夹由引擎管理，不能经此创建。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailMailboxCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-mailbox-rename",
		Method:      http.MethodPatch,
		Path:        "/api/mail/webmail/mailboxes/{id}",
		Summary:     "Webmail 重命名标签/文件夹",
		Description: "只允许自定义 mailbox；系统文件夹拒绝。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailMailboxRename)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-mailbox-delete",
		Method:      http.MethodDelete,
		Path:        "/api/mail/webmail/mailboxes/{id}",
		Summary:     "Webmail 删除标签/文件夹",
		Description: "只允许自定义 mailbox；邮件仍保留在其它文件夹。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailMailboxDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-email-labels",
		Method:      http.MethodPost,
		Path:        "/api/mail/webmail/emails/{id}/mailboxes",
		Summary:     "Webmail 添加/移除邮件标签",
		Description: "只变更自定义 mailbox 成员关系，不把邮件移出收件箱；至少保留一个文件夹。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailEmailLabels)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-emails-list",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/emails",
		Summary:     "Webmail 邮件列表",
		Description: "按 mailbox/position/limit/search/thread/unread/starred 查询；mailbox 为空时跨邮箱返回全部邮件。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 429, 502, 503},
	}, a.webmailEmails)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-email-get",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/emails/{id}",
		Summary:     "Webmail 读信",
		Description: "返回 headers、sanitize 后的 HTML/纯文本与附件；HTML 已移除脚本/事件/样式，默认阻止远程图片，remoteImages=1 为显式放行。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailEmail)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-email-keywords",
		Method:      http.MethodPost,
		Path:        "/api/mail/webmail/emails/{id}/keywords",
		Summary:     "Webmail 标记已读/星标",
		Description: "只接受 $seen 与 $flagged 两个关键字。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailKeywords)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-email-move",
		Method:      http.MethodPost,
		Path:        "/api/mail/webmail/emails/{id}/move",
		Summary:     "Webmail 移动邮件",
		Description: "目标 mailbox 必须属于当前账号。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailMove)

	huma.Register(humaAPI, huma.Operation{
		OperationID:  "webmail-send",
		Method:       http.MethodPost,
		Path:         "/api/mail/webmail/send",
		Summary:      "Webmail 发送",
		Description:  "Email/set 草稿 → EmailSubmission/set → 显式写入 Sent。Idempotency-Key 或 requestId 保证重试不重复发送；响应透出 deliveryStatus.smtpReply。",
		Tags:         []string{"mail", "webmail"},
		Middlewares:  noStore,
		MaxBodyBytes: webmail.MaxRequestBytes,
		Errors:       []int{400, 401, 403, 404, 409, 413, 429, 502, 503},
	}, a.webmailSend)

	huma.Register(humaAPI, huma.Operation{
		OperationID:  "webmail-draft-save",
		Method:       http.MethodPost,
		Path:         "/api/mail/webmail/drafts",
		Summary:      "Webmail 保存草稿",
		Description:  "把写信快照写入草稿箱；带 draftId 时创建新快照再删除旧草稿（JMAP 正文不可变更）。收件人可为空。",
		Tags:         []string{"mail", "webmail"},
		Middlewares:  noStore,
		MaxBodyBytes: webmail.MaxRequestBytes,
		Errors:       []int{400, 401, 403, 404, 409, 413, 429, 502, 503},
	}, a.webmailDraftSave)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-draft-delete",
		Method:      http.MethodDelete,
		Path:        "/api/mail/webmail/drafts/{id}",
		Summary:     "Webmail 删除草稿",
		Description: "只删除草稿箱中的邮件；普通收件/已发送邮件会被拒绝。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailDraftDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-contacts-list",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/contacts",
		Summary:     "Webmail 通讯录",
		Description: "读取邮箱引擎默认通讯录的卡片（姓名 + 最多 5 个邮箱），供写信补全与设置页管理；最多 200 条。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 502, 503},
	}, a.webmailContacts)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-contact-create",
		Method:      http.MethodPost,
		Path:        "/api/mail/webmail/contacts",
		Summary:     "Webmail 新建联系人",
		Description: "写入默认通讯录；姓名可空（回退邮箱前缀）。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 502, 503},
	}, a.webmailContactCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-contact-delete",
		Method:      http.MethodDelete,
		Path:        "/api/mail/webmail/contacts/{id}",
		Summary:     "Webmail 删除联系人",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 502, 503},
	}, a.webmailContactDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID:  "webmail-attachments-upload",
		Method:       http.MethodPost,
		Path:         "/api/mail/webmail/attachments",
		Summary:      "Webmail 上传附件",
		Description:  "原始二进制流式上传到 JMAP blob，单附件上限 50 MB。?name= 文件名，?type= Content-Type。",
		Tags:         []string{"mail", "webmail"},
		Middlewares:  noStore,
		MaxBodyBytes: webmail.MaxUploadBytes,
		Errors:       []int{400, 401, 403, 404, 409, 413, 429, 502, 503},
	}, a.webmailUpload)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-attachment-get",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/attachments",
		Summary:     "Webmail 下载附件",
		Description: "流式代理 blob 下载；默认 attachment + octet-stream + nosniff。inline=1 仅对白名单图片返回原 MIME。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "附件字节流",
				Content: map[string]*huma.MediaType{
					"application/octet-stream": {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
				},
			},
		},
	}, a.webmailAttachment)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-image-proxy",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/images",
		Summary:     "Webmail 远程图片代理",
		Description: "用户显式加载远程图片后，由 BFF 以当前登录会话拉取并返回图片。只允许公网 http(s) 80/443、图片 MIME 白名单，限制 10s/10MiB；拒绝私网/环回/元数据地址与非法重定向。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 429, 502, 503},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "图片字节流",
				Content: map[string]*huma.MediaType{
					"image/*": {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
				},
			},
		},
	}, a.webmailImage)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-events",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/events",
		Summary:     "Webmail SSE 事件流",
		Description: "转发目标邮箱的 StateChange；首帧为 baseline（无游标）或 changes（带 emailState+mailboxState）。每 20s 心跳。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 502, 503},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "SSE 事件流（baseline/changes/state）",
				Content: map[string]*huma.MediaType{
					"text/event-stream": {Schema: &huma.Schema{Type: huma.TypeString}},
				},
			},
		},
	}, a.webmailEvents)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-identities-list",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/identities",
		Summary:     "Webmail 发件身份",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 502, 503},
	}, a.webmailIdentities)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-recipients-list",
		Method:      http.MethodGet,
		Path:        "/api/mail/webmail/recipients",
		Summary:     "最近收件人",
		Description: "从「已发送」最近 50 封中提取去重后的收件人/抄送地址，供写信补全；最多 50 条。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 502, 503},
	}, a.webmailRecipients)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webmail-identity-update",
		Method:      http.MethodPatch,
		Path:        "/api/mail/webmail/identities/{id}",
		Summary:     "更新发件身份签名",
		Description: "只允许改 textSignature（明文签名，最多 2000 字符）；身份本身由邮箱引擎管理。",
		Tags:        []string{"mail", "webmail"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 502, 503},
	}, a.webmailIdentityUpdate)
}

// ---------------------------------------------------------------------------
// Inputs / outputs
// ---------------------------------------------------------------------------

type webmailSessionOutput struct {
	Body webmail.SessionInfo
}

type webmailMailboxesOutput struct {
	Body webmail.MailboxList
}

type webmailEmailsInput struct {
	Mailbox  string `query:"mailbox" maxLength:"256" doc:"JMAP mailbox id；为空时跨邮箱查询全部邮件"`
	Position int    `query:"position" default:"0" minimum:"0"`
	Limit    int    `query:"limit" default:"25" minimum:"1" maximum:"100"`
	Search   string `query:"search" maxLength:"500"`
	Thread   string `query:"thread" maxLength:"256"`
	Unread   bool   `query:"unread" doc:"只看未读（JMAP notKeyword:$seen）"`
	Starred  bool   `query:"starred" doc:"只看星标（JMAP hasKeyword:$flagged）"`
}

type webmailEmailsOutput struct {
	Body webmail.EmailList
}

type webmailEmailInput struct {
	ID           string `path:"id" maxLength:"256"`
	RemoteImages bool   `query:"remoteImages" doc:"用户显式同意后放行远程 http(s) 图片"`
}

type webmailEmailOutput struct {
	Body webmail.EmailDetail
}

type webmailKeywordsInput struct {
	ID   string `path:"id" maxLength:"256"`
	Body struct {
		Keywords map[string]bool `json:"keywords,omitempty" doc:"关键字白名单：$seen/$flagged"`
		Keyword  string          `json:"keyword,omitempty" maxLength:"32" doc:"单关键字形式"`
		Value    *bool           `json:"value,omitempty" doc:"单关键字形式的布尔值，缺省 true"`
	}
}

type webmailKeywordsOutput struct {
	Body struct {
		EmailID  string          `json:"emailId"`
		Keywords map[string]bool `json:"keywords"`
	}
}

type webmailMoveInput struct {
	ID   string `path:"id" maxLength:"256"`
	Body struct {
		MailboxID string `json:"mailboxId" maxLength:"256"`
	}
}

type webmailOKOutput struct {
	Body struct {
		OK      bool   `json:"ok"`
		EmailID string `json:"emailId,omitempty"`
	}
}

type webmailSendInput struct {
	IdempotencyKey string `header:"Idempotency-Key" maxLength:"128" doc:"幂等键；缺省时使用 body.requestId"`
	Body           webmail.SendRequest
}

type webmailSendOutput struct {
	Body webmail.SendResult
}

type webmailDraftInput struct {
	Body webmail.DraftRequest
}

type webmailDraftOutput struct {
	Body webmail.DraftResult
}

type webmailDraftDeleteInput struct {
	ID string `path:"id" maxLength:"256"`
}

type webmailContactsOutput struct {
	Body webmail.ContactList
}

type webmailMailboxCreateInput struct {
	Body webmail.MailboxInput
}

type webmailMailboxOutput struct {
	Body webmail.MailboxResult
}

type webmailMailboxRenameInput struct {
	ID   string `path:"id" maxLength:"256"`
	Body struct {
		Name string `json:"name" maxLength:"100"`
	}
}

type webmailMailboxDeleteInput struct {
	ID string `path:"id" maxLength:"256"`
}

type webmailEmailLabelsInput struct {
	ID   string `path:"id" maxLength:"256"`
	Body webmail.EmailMailboxInput
}

type webmailContactCreateInput struct {
	Body webmail.ContactInput
}

type webmailContactOutput struct {
	Body webmail.Contact
}

type webmailContactDeleteInput struct {
	ID string `path:"id" maxLength:"256"`
}

type webmailUploadInput struct {
	Name string `query:"name" maxLength:"255" doc:"附件文件名"`
	Type string `query:"type" maxLength:"200" doc:"附件 Content-Type"`
	// RawBody is documented for the OpenAPI contract. Runtime uploads are
	// intercepted by webmailUploadMiddleware before huma reads a body, so the
	// 50 MB stream is never buffered in memory.
	RawBody []byte `contentType:"application/octet-stream"`
}

type webmailUploadOutput struct {
	Body webmail.UploadResult
}

type webmailImageInput struct {
	URL string `query:"url" maxLength:"2048" doc:"远程图片绝对 http(s) URL；由服务端二次校验"`
}

type webmailAttachmentInput struct {
	BlobID string `query:"blobId" required:"true" maxLength:"256"`
	Name   string `query:"name" maxLength:"255"`
	Type   string `query:"type" maxLength:"200"`
	Inline bool   `query:"inline" doc:"内联图片白名单（png/jpeg/gif/webp）"`
}

type webmailEventsInput struct {
	EmailState   string `query:"emailState" maxLength:"256" doc:"上次 Email state；与 mailboxState 同时提供时走 changes"`
	MailboxState string `query:"mailboxState" maxLength:"256" doc:"上次 Mailbox state"`
}

type webmailIdentitiesOutput struct {
	Body struct {
		Items []webmail.Identity `json:"items"`
	}
}

type webmailRecipientsInput struct {
	Limit int `query:"limit" default:"20" minimum:"1" maximum:"50"`
}

type webmailRecipientsOutput struct {
	Body struct {
		Items []webmail.EmailAddress `json:"items"`
	}
}

type webmailIdentityUpdateInput struct {
	ID   string `path:"id" maxLength:"128" doc:"JMAP Identity id"`
	Body struct {
		TextSignature string `json:"textSignature" maxLength:"2000" doc:"纯文本签名；空字符串清除"`
	}
}

type webmailIdentityUpdateOutput struct {
	Body struct {
		OK bool `json:"ok"`
	}
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

func (a *api) webmailSession(ctx context.Context, _ *struct{}) (*webmailSessionOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	info, err := a.webmail.SessionInfo(ctx, mb)
	if err != nil {
		return nil, a.webmailError("webmail session", err)
	}
	// One audit row per impersonated session, not per request: the frontend
	// calls session once on entry.
	if meta := requestMetaFrom(ctx); meta.WebmailMailboxID != "" {
		snap, _ := requireSession(ctx)

		if auditErr := audit.Insert(ctx, a.queries, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "mail.webmail.open",
			TargetKind: "mailbox",
			TargetID:   &mb.ID,
			Summary:    audit.Summary("mail.webmail.open", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"mailboxId": mb.ID,
				"address":   mb.Address,
				"ownerType": mb.OwnerType,
			},
		}); auditErr != nil {
			a.logger.Warn("audit write failed for admin mailbox read", "error", auditErr, "mailbox_id", mb.ID)
		}
	}
	return &webmailSessionOutput{Body: *info}, nil
}

func (a *api) webmailMailboxes(ctx context.Context, _ *struct{}) (*webmailMailboxesOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	list, err := a.webmail.Mailboxes(ctx, mb)
	if err != nil {
		return nil, a.webmailError("webmail mailboxes", err)
	}
	return &webmailMailboxesOutput{Body: *list}, nil
}

func (a *api) webmailMailboxCreate(ctx context.Context, in *webmailMailboxCreateInput) (*webmailMailboxOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	result, err := a.webmail.CreateMailbox(ctx, mb, in.Body)
	if err != nil {
		return nil, a.webmailError("webmail mailbox create", err)
	}
	return &webmailMailboxOutput{Body: *result}, nil
}

func (a *api) webmailMailboxRename(ctx context.Context, in *webmailMailboxRenameInput) (*webmailMailboxOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	result, err := a.webmail.RenameMailbox(ctx, mb, in.ID, in.Body.Name)
	if err != nil {
		return nil, a.webmailError("webmail mailbox rename", err)
	}
	return &webmailMailboxOutput{Body: *result}, nil
}

func (a *api) webmailMailboxDelete(ctx context.Context, in *webmailMailboxDeleteInput) (*webmailOKOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.webmail.DeleteMailbox(ctx, mb, in.ID); err != nil {
		return nil, a.webmailError("webmail mailbox delete", err)
	}
	return &webmailOKOutput{Body: struct {
		OK      bool   `json:"ok"`
		EmailID string `json:"emailId,omitempty"`
	}{OK: true}}, nil
}

func (a *api) webmailEmailLabels(ctx context.Context, in *webmailEmailLabelsInput) (*webmailOKOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.webmail.UpdateEmailLabels(ctx, mb, in.ID, in.Body); err != nil {
		return nil, a.webmailError("webmail email labels", err)
	}
	return &webmailOKOutput{Body: struct {
		OK      bool   `json:"ok"`
		EmailID string `json:"emailId,omitempty"`
	}{OK: true, EmailID: in.ID}}, nil
}

func (a *api) webmailEmails(ctx context.Context, in *webmailEmailsInput) (*webmailEmailsOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	list, err := a.webmail.Emails(ctx, mb, webmail.EmailQuery{
		MailboxID: in.Mailbox,
		Position:  in.Position,
		Limit:     in.Limit,
		Search:    in.Search,
		ThreadID:  in.Thread,
		Unread:    in.Unread,
		Starred:   in.Starred,
	})
	if err != nil {
		return nil, a.webmailError("webmail emails", err)
	}
	return &webmailEmailsOutput{Body: *list}, nil
}

func (a *api) webmailEmail(ctx context.Context, in *webmailEmailInput) (*webmailEmailOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	detail, err := a.webmail.Email(ctx, mb, in.ID, in.RemoteImages)
	if err != nil {
		return nil, a.webmailError("webmail email", err)
	}
	// Server-side image rewrites cannot know the admin scope. Add it here so
	// <img src> requests keep pointing at the impersonated mailbox.
	if scope := requestMetaFrom(ctx).WebmailMailboxID; scope != "" {
		detail.HTML = strings.ReplaceAll(
			detail.HTML,
			"/api/mail/webmail/images?url=",
			"/api/mail/webmail/images?mailboxId="+url.QueryEscape(scope)+"&url=",
		)
	}
	// URL-token identities: <img src> / <a href> resource requests inside the
	// sanitized mail HTML cannot set X-Hive-Token, so the same-origin proxy and
	// attachment URLs carry the token query param. The token only reaches the
	// page that already holds it in its own URL; the response is no-store.
	if rawToken := requestURLTokenFrom(ctx); rawToken != "" {
		detail.HTML = appendURLTokenToMailResources(detail.HTML, rawToken)
	}
	return &webmailEmailOutput{Body: *detail}, nil
}

// mailResourceURLPattern matches the same-origin resource URLs the Webmail
// sanitizer emits inside message HTML (proxied remote images and cid inline
// attachments). Attribute values are HTML-escaped by the sanitizer, so the
// query separator inside the attribute is "&amp;".
var mailResourceURLPattern = regexp.MustCompile(`((?:src|href)=")(/api/mail/webmail/(?:images|attachments)\?[^"]*)(")`)

// appendURLTokenToMailResources appends token=<escaped> to every same-origin
// Webmail resource URL in sanitized HTML so resource loads authenticate with
// the URL token. Existing query parameters (e.g. mailboxId) are preserved.
func appendURLTokenToMailResources(html, rawToken string) string {
	tokenParam := url.QueryEscape(rawToken)
	return mailResourceURLPattern.ReplaceAllStringFunc(html, func(match string) string {
		parts := mailResourceURLPattern.FindStringSubmatch(match)
		if len(parts) != 4 {
			return match
		}
		prefix, target, suffix := parts[1], parts[2], parts[3]
		if strings.Contains(target, "token=") {
			return match
		}
		separator := "&amp;"
		if !strings.Contains(target, "?") {
			separator = "?"
		}
		return prefix + target + separator + "token=" + tokenParam + suffix
	})
}

func (a *api) webmailImage(ctx context.Context, in *webmailImageInput) (*huma.StreamResponse, error) {
	if _, apiErr := a.webmailMailbox(ctx); apiErr != nil {
		return nil, apiErr
	}
	if apiErr, wait := a.webmailRateLimit(ctx, a.webmailImageLimiter, "加载远程图片"); apiErr != nil {
		return nil, huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {strconv.Itoa(int(wait.Seconds()))}})
	}
	if a.webmailImageSem != nil {
		select {
		case a.webmailImageSem <- struct{}{}:
			defer func() { <-a.webmailImageSem }()
		case <-ctx.Done():
			return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "图片代理繁忙，请稍后重试")
		}
	}
	image, err := webmail.FetchRemoteImage(ctx, in.URL)
	if err != nil {
		if errors.Is(err, webmail.ErrRemoteImageRejected) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeWebmailInvalid, "图片地址不被允许或无法安全加载").
				WithHint("仅支持公网 http(s) 图片，单张不超过 10 MiB").
				WithAction("请检查图片地址后重试")
		}
		return nil, internalError(a.logger, "webmail image proxy", err)
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", image.ContentType)
		hctx.SetHeader("Content-Length", strconv.Itoa(len(image.Data)))
		hctx.SetHeader("Cache-Control", "private, max-age=300")
		hctx.SetHeader("X-Content-Type-Options", "nosniff")
		hctx.SetHeader("Referrer-Policy", "no-referrer")
		hctx.SetHeader("Content-Security-Policy", "default-src 'none'; sandbox")
		hctx.SetHeader("Cross-Origin-Resource-Policy", "same-origin")
		_, _ = hctx.BodyWriter().Write(image.Data)
	}}, nil
}

func (a *api) webmailKeywords(ctx context.Context, in *webmailKeywordsInput) (*webmailKeywordsOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	changes := map[string]bool{}
	for keyword, value := range in.Body.Keywords {
		changes[keyword] = value
	}
	if in.Body.Keyword != "" {
		if len(changes) > 0 {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeWebmailInvalid, "keywords 与 keyword 只能二选一").
				WithDetails(apierr.Detail{Message: "请使用 keywords 映射或单个 keyword", Location: "body"})
		}
		value := true
		if in.Body.Value != nil {
			value = *in.Body.Value
		}
		changes[in.Body.Keyword] = value
	}
	if len(changes) == 0 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeWebmailInvalid, "至少提供一个关键字").
			WithDetails(apierr.Detail{Message: "支持 $seen/$flagged", Location: "body.keywords"})
	}
	if _, err := a.webmail.SetKeywords(ctx, mb, in.ID, changes); err != nil {
		return nil, a.webmailError("webmail keywords", err)
	}
	var out webmailKeywordsOutput
	out.Body.EmailID = in.ID
	out.Body.Keywords = changes
	return &out, nil
}

func (a *api) webmailMove(ctx context.Context, in *webmailMoveInput) (*webmailOKOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if strings.TrimSpace(in.Body.MailboxID) == "" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeWebmailInvalid, "mailboxId 必填").
			WithDetails(apierr.Detail{Message: "目标邮箱不能为空", Location: "body.mailboxId"})
	}
	if err := a.webmail.Move(ctx, mb, in.ID, in.Body.MailboxID); err != nil {
		return nil, a.webmailError("webmail move", err)
	}
	return &webmailOKOutput{Body: struct {
		OK      bool   `json:"ok"`
		EmailID string `json:"emailId,omitempty"`
	}{OK: true, EmailID: in.ID}}, nil
}

func (a *api) webmailSend(ctx context.Context, in *webmailSendInput) (*webmailSendOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr, wait := a.webmailRateLimit(ctx, a.webmailSendLimiter, "发送邮件"); apiErr != nil {
		return nil, huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {strconv.Itoa(int(wait.Seconds()))}})
	}
	snap, _ := requireSession(ctx)
	result, err := a.webmail.Send(ctx, mb, in.Body, in.IdempotencyKey, actorFrom(ctx, snap))
	if err != nil {
		return nil, a.webmailError("webmail send", err)
	}
	return &webmailSendOutput{Body: *result}, nil
}

func (a *api) webmailDraftSave(ctx context.Context, in *webmailDraftInput) (*webmailDraftOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr, wait := a.webmailRateLimit(ctx, a.webmailDraftLimiter, "保存草稿"); apiErr != nil {
		return nil, huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {strconv.Itoa(int(wait.Seconds()))}})
	}
	result, err := a.webmail.SaveDraft(ctx, mb, in.Body)
	if err != nil {
		return nil, a.webmailError("webmail draft save", err)
	}
	return &webmailDraftOutput{Body: *result}, nil
}

func (a *api) webmailDraftDelete(ctx context.Context, in *webmailDraftDeleteInput) (*webmailOKOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.webmail.DeleteDraft(ctx, mb, in.ID); err != nil {
		return nil, a.webmailError("webmail draft delete", err)
	}
	return &webmailOKOutput{Body: struct {
		OK      bool   `json:"ok"`
		EmailID string `json:"emailId,omitempty"`
	}{OK: true, EmailID: in.ID}}, nil
}

func (a *api) webmailContacts(ctx context.Context, _ *struct{}) (*webmailContactsOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	list, err := a.webmail.Contacts(ctx, mb)
	if err != nil {
		return nil, a.webmailError("webmail contacts", err)
	}
	return &webmailContactsOutput{Body: *list}, nil
}

func (a *api) webmailContactCreate(ctx context.Context, in *webmailContactCreateInput) (*webmailContactOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	contact, err := a.webmail.CreateContact(ctx, mb, in.Body)
	if err != nil {
		return nil, a.webmailError("webmail contact create", err)
	}
	return &webmailContactOutput{Body: *contact}, nil
}

func (a *api) webmailContactDelete(ctx context.Context, in *webmailContactDeleteInput) (*webmailOKOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.webmail.DeleteContact(ctx, mb, in.ID); err != nil {
		return nil, a.webmailError("webmail contact delete", err)
	}
	return &webmailOKOutput{Body: struct {
		OK      bool   `json:"ok"`
		EmailID string `json:"emailId,omitempty"`
	}{OK: true}}, nil
}

func (a *api) webmailRecipients(ctx context.Context, in *webmailRecipientsInput) (*webmailRecipientsOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	items, err := a.webmail.RecentRecipients(ctx, mb, in.Limit)
	if err != nil {
		return nil, a.webmailError("webmail recipients", err)
	}
	return &webmailRecipientsOutput{Body: struct {
		Items []webmail.EmailAddress `json:"items"`
	}{Items: items}}, nil
}

func (a *api) webmailIdentityUpdate(ctx context.Context, in *webmailIdentityUpdateInput) (*webmailIdentityUpdateOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if err := a.webmail.UpdateIdentitySignature(ctx, mb, in.ID, in.Body.TextSignature); err != nil {
		return nil, a.webmailError("webmail identity update", err)
	}
	return &webmailIdentityUpdateOutput{Body: struct {
		OK bool `json:"ok"`
	}{OK: true}}, nil
}

func (a *api) webmailUpload(ctx context.Context, in *webmailUploadInput) (*webmailUploadOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	result, err := a.webmail.Upload(ctx, mb, bytes.NewReader(in.RawBody), in.Type, in.Name, int64(len(in.RawBody)))
	if err != nil {
		return nil, a.webmailError("webmail upload", err)
	}
	return &webmailUploadOutput{Body: *result}, nil
}

func (a *api) webmailAttachment(ctx context.Context, in *webmailAttachmentInput) (*huma.StreamResponse, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	accept := "application/octet-stream"
	if in.Type != "" {
		accept = in.Type
	}
	resp, err := a.webmail.OpenAttachment(ctx, mb, in.BlobID, in.Name, accept)
	if err != nil {
		return nil, a.webmailError("webmail attachment", err)
	}
	contentType, disposition := attachmentHeaders(in.Inline, resp.Header.Get("Content-Type"), in.Type)
	fileName := safeAttachmentName(in.Name)
	contentLength := resp.ContentLength
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer resp.Body.Close()
		hctx.SetHeader("Content-Type", contentType)
		hctx.SetHeader("Content-Disposition", contentDisposition(disposition, fileName))
		hctx.SetHeader("X-Content-Type-Options", "nosniff")
		hctx.SetHeader("Cache-Control", "no-store")
		hctx.SetHeader("Referrer-Policy", "no-referrer")
		hctx.SetHeader("Content-Security-Policy", "default-src 'none'; sandbox")
		if contentLength >= 0 {
			hctx.SetHeader("Content-Length", strconv.FormatInt(contentLength, 10))
		}
		_, _ = io.Copy(hctx.BodyWriter(), resp.Body)
	}}, nil
}

func (a *api) webmailEvents(ctx context.Context, in *webmailEventsInput) (*huma.StreamResponse, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	catchup, subscription, err := a.webmail.Subscribe(ctx, mb, in.EmailState, in.MailboxState)
	if err != nil {
		return nil, a.webmailError("webmail events", err)
	}
	snap, _ := SessionFromContext(ctx)
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer subscription.Close()
		hctx.SetHeader("Content-Type", "text/event-stream; charset=utf-8")
		hctx.SetHeader("Cache-Control", "no-store")
		hctx.SetHeader("X-Accel-Buffering", "no")
		hctx.SetHeader("Referrer-Policy", "no-referrer")
		writer := hctx.BodyWriter()
		if _, err := io.WriteString(writer, "retry: 3000\n\n"); err != nil {
			return
		}
		if err := writeSSE(writer, catchup.Event, catchup.Data); err != nil {
			return
		}
		flushWriter(writer)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		// Long-lived streams must not outlive the credential: re-check
		// revocation/expiry every 30s (test override) and close as soon as it is
		// gone. URL-token identities re-validate the token, not a session row.
		sessionCheck := time.NewTicker(webmailEventsRecheckInterval)
		defer sessionCheck.Stop()
		for {
			select {
			case <-hctx.Context().Done():
				return
			case frame, ok := <-subscription.Events:
				if !ok {
					return
				}
				if err := writeSSE(writer, frame.Name, frame.Data); err != nil {
					return
				}
				flushWriter(writer)
			case <-ticker.C:
				if _, err := io.WriteString(writer, ": ping\n\n"); err != nil {
					return
				}
				flushWriter(writer)
			case <-sessionCheck.C:
				if !a.webmailStreamStillValid(hctx.Context(), snap) {
					return
				}
			}
		}
	}}, nil
}

// webmailEventsRecheckInterval bounds how long a Webmail SSE stream can outlive
// its revoked/expired credential. Tests may lower it.
var webmailEventsRecheckInterval = 30 * time.Second

// webmailStreamStillValid re-checks the identity backing a long-lived Webmail
// stream. Cookie sessions are looked up in the sessions table (revocation /
// expiry); URL-token identities have no session row and are re-validated
// against their api_tokens row (revoked/rotated/expired/attachment off/banned
// -> stream closes).
func (a *api) webmailStreamStillValid(ctx context.Context, snap session.Snapshot) bool {
	if snap.TokenHash == "" {
		return false
	}
	if snap.TokenSession() {
		if snap.OriginTokenID == "" {
			return false
		}
		candidate, err := a.queries.GetTokenLoginCandidate(ctx, snap.TokenHash)
		if err != nil {
			return false
		}
		if tokenLoginFailureReason(candidate) != "" {
			return false
		}
		return candidate.ID == snap.OriginTokenID && candidate.AccountID == snap.AccountID
	}
	fresh, lookupErr := a.sessions.LookupByHash(ctx, snap.TokenHash)
	return lookupErr == nil && fresh.AccountID == snap.AccountID && !fresh.Account.Banned()
}

func (a *api) webmailIdentities(ctx context.Context, _ *struct{}) (*webmailIdentitiesOutput, error) {
	mb, apiErr := a.webmailMailbox(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	identities, err := a.webmail.Identities(ctx, mb)
	if err != nil {
		return nil, a.webmailError("webmail identities", err)
	}
	var out webmailIdentitiesOutput
	out.Body.Items = identities
	return &out, nil
}

// ---------------------------------------------------------------------------
// Upload streaming middleware
// ---------------------------------------------------------------------------

// webmailUploadMiddleware intercepts POST /api/mail/webmail/attachments before
// huma's JSON/body pipeline so a 50 MB attachment is streamed straight to JMAP
// instead of being buffered (the api container is memory-capped). The huma
// operation still exists for OpenAPI, session protection and CLI metadata.
func (a *api) webmailUploadMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/mail/webmail/attachments" {
			next.ServeHTTP(w, r)
			return
		}
		a.handleWebmailUpload(w, r)
	})
}

// webmailAccountParamGuard is the router-level token boundary for the whole
// Webmail surface. Browser sessions are unchanged (cookie + CSRF origin guard
// stay the authority). Machine credentials are allowed only when the PAT was
// issued the exact scope the operation needs, so a leaked token cannot read,
// modify or send mail beyond its grant. A client-supplied accountId is rejected
// because the BFF resolves the account from the credential only, which keeps
// PATs pinned to their own mailbox.
func (a *api) webmailAccountParamGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/mail/webmail/") {
			if r.URL.Query().Get("accountId") != "" {
				apierr.Write(w, apierr.New(http.StatusBadRequest, apierr.CodeWebmailInvalid, "不接受客户端指定账号").
					WithHint("账号由登录会话绑定，Webmail 只访问当前账号的邮箱"))
				return
			}
			if snap, ok := SessionFromContext(r.Context()); ok && snap.Scoped() {
				scope, known := webmailTokenScope(r.Method, r.URL.Path)
				if !known {
					// Fail closed: a route added without a scope decision must not
					// silently become token-accessible.
					apierr.Write(w, webmailTokenRouteUnmapped())
					return
				}
				if scope == "" {
					// Browser-only route (e.g. Webmail SSE): URL-token identities are
					// browser sessions of a tab, so the stream is allowed when the
					// token carries mail:read; machine credentials stay refused.
					if !snap.TokenSession() || !snap.HasScope(mailScopeRead) {
						apierr.Write(w, webmailBrowserOnly("该邮箱操作依赖浏览器实时通道，机器凭据不适用"))
						return
					}
				} else if !snap.HasScope(scope) {
					apierr.Write(w, webmailTokenScopeDenied(scope))
					return
				}
				// Mutating calls leave an audit fact naming the account and the
				// credential shape (token, issuance source, scope). Reads rely on
				// api_tokens.last_used_at instead of writing a row per poll.
				if scope != mailScopeRead {
					a.auditWebmailTokenWrite(r, snap, scope)
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// auditWebmailTokenWrite records one machine-credential Webmail mutation. It is
// best effort: an audit outage must not fail a request the caller was authorized
// to make, and the actor is always the token's own account.
func (a *api) auditWebmailTokenWrite(r *http.Request, snap session.Snapshot, scope string) {
	if a.queries == nil {
		return
	}
	meta := requestMetaFrom(r.Context())
	actor := snap.Account.Username
	if actor == "" {
		actor = snap.AccountID
	}
	accountID := snap.AccountID
	// The path is logged without query values: mailbox/email ids are opaque and
	// the query may carry attachment names, which are user content.
	event := audit.Event{
		AccountID:  &accountID,
		ActorName:  actor,
		EventType:  "mail.webmail.token.write",
		TargetKind: "mailbox",
		Summary:    "机器凭据调用邮箱写操作",
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"method":     r.Method,
			"path":       r.URL.Path,
			"scope":      scope,
			"credential": "token",
			"issuedVia":  snap.TokenIssuedVia,
		},
	}
	if err := audit.Insert(r.Context(), a.queries, event); err != nil && a.logger != nil {
		a.logger.Warn("webmail: token write audit failed", "error", err, "account_id", accountID)
	}
}

// webmailScopeRule maps one Webmail route shape to the token scope it needs.
// An empty scope means the route is browser-only (no token equivalent yet).
type webmailScopeRule struct {
	Method  string
	Pattern string
	Scope   string
}

// webmailScopeRules is the single source for "what may a PAT do in Webmail".
// Keep in step with registerWebmail: an unknown route fails closed for tokens.
var webmailScopeRules = []webmailScopeRule{
	{http.MethodGet, "session", mailScopeRead},
	{http.MethodGet, "mailboxes", mailScopeRead},
	{http.MethodPost, "mailboxes", mailScopeWrite},
	{http.MethodPatch, "mailboxes/{id}", mailScopeWrite},
	{http.MethodDelete, "mailboxes/{id}", mailScopeWrite},
	{http.MethodPost, "emails/{id}/mailboxes", mailScopeWrite},
	{http.MethodGet, "emails", mailScopeRead},
	{http.MethodGet, "emails/{id}", mailScopeRead},
	{http.MethodPost, "emails/{id}/keywords", mailScopeWrite},
	{http.MethodPost, "emails/{id}/move", mailScopeWrite},
	{http.MethodPost, "send", mailScopeSend},
	{http.MethodPost, "drafts", mailScopeWrite},
	{http.MethodDelete, "drafts/{id}", mailScopeWrite},
	{http.MethodGet, "contacts", mailScopeRead},
	{http.MethodPost, "contacts", mailScopeWrite},
	{http.MethodDelete, "contacts/{id}", mailScopeWrite},
	{http.MethodPost, "attachments", mailScopeWrite},
	{http.MethodGet, "attachments", mailScopeRead},
	{http.MethodGet, "images", mailScopeRead},
	// SSE is a browser channel; the CLI polls the list command instead.
	{http.MethodGet, "events", ""},
	{http.MethodGet, "identities", mailScopeRead},
	{http.MethodGet, "recipients", mailScopeRead},
	{http.MethodPatch, "identities/{id}", mailScopeWrite},
}

// webmailTokenScope resolves the required scope for a concrete request path.
// known=false means no rule covers the route (the token must be refused).
func webmailTokenScope(method, requestPath string) (string, bool) {
	relative := strings.TrimPrefix(requestPath, "/api/mail/webmail/")
	relative = strings.Trim(relative, "/")
	segments := strings.Split(relative, "/")
	if relative == "" {
		segments = nil
	}
	for _, rule := range webmailScopeRules {
		if rule.Method != method {
			continue
		}
		if matchWebmailRule(rule.Pattern, segments) {
			return rule.Scope, true
		}
	}
	return "", false
}

func matchWebmailRule(pattern string, segments []string) bool {
	if pattern == "" {
		return len(segments) == 0
	}
	want := strings.Split(pattern, "/")
	if len(want) != len(segments) {
		return false
	}
	for i, part := range want {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			if segments[i] == "" {
				return false
			}
			continue
		}
		if part != segments[i] {
			return false
		}
	}
	return true
}

func (a *api) handleWebmailUpload(w http.ResponseWriter, r *http.Request) {
	snap, ok := SessionFromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录"))
		return
	}
	// The router guard already enforced mail:write; this repeats the check
	// because the raw upload path bypasses huma and must not depend on middleware
	// ordering alone.
	if snap.Scoped() && !snap.HasScope(mailScopeWrite) {
		apierr.Write(w, webmailTokenScopeDenied(mailScopeWrite))
		return
	}
	if apiErr, wait := a.webmailRateLimit(r.Context(), a.webmailUploadLimiter, "上传附件"); apiErr != nil {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
		apierr.Write(w, apiErr)
		return
	}
	if a.webmail == nil || !a.webmail.Enabled() {
		apierr.Write(w, webmailUnavailable())
		return
	}
	mb, err := a.webmail.Resolve(r.Context(), snap.AccountID)
	if err != nil {
		apierr.Write(w, a.webmailError("webmail upload resolve", err))
		return
	}
	if r.ContentLength > webmail.MaxUploadBytes {
		apierr.Write(w, apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeWebmailTooLarge, "附件超过 50 MB"))
		return
	}
	name := r.URL.Query().Get("name")
	contentType := r.URL.Query().Get("type")
	if contentType == "" {
		contentType = r.Header.Get("Content-Type")
	}
	body := http.MaxBytesReader(w, r.Body, webmail.MaxUploadBytes+1)
	result, err := a.webmail.Upload(r.Context(), mb, body, contentType, name, r.ContentLength)
	if err != nil {
		apierr.Write(w, a.webmailError("webmail upload", err))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(result)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// webmailRateLimit applies the per-account write budget. It is a no-op when the
// limiter is not configured (OpenAPI generation) or the request has no session
// (the auth gate answers first).
func (a *api) webmailRateLimit(ctx context.Context, limiter *oidcRateLimiter, action string) (*apierr.Error, time.Duration) {
	if limiter == nil {
		return nil, 0
	}
	snap, ok := SessionFromContext(ctx)
	if !ok {
		return nil, 0
	}
	allowed, wait := limiter.allow(snap.AccountID)
	if allowed {
		return nil, 0
	}
	seconds := int(wait.Round(time.Second) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return apierr.New(http.StatusTooManyRequests, apierr.CodeWebmailRateLimited, action+"过于频繁，请稍后再试").
		WithHint(fmt.Sprintf("单账号请求已触发保护阈值；请等待 %d 秒", seconds)).
		WithAction("请稍后重试"), time.Duration(seconds) * time.Second
}

func (a *api) webmailMailbox(ctx context.Context) (*mail.Mailbox, *apierr.Error) {
	if a.webmail == nil || !a.webmail.Enabled() {
		return nil, webmailUnavailable()
	}
	if _, apiErr := requireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	// Admin "open mailbox" scope: the id comes from ?mailboxId= (SSE, links and
	// remote images cannot send custom headers). Authorization happens here so
	// every Webmail route shares one gate. Token-login sessions NEVER get the
	// impersonation path (requireAdminConsole refuses token sessions as well).
	if id := requestMetaFrom(ctx).WebmailMailboxID; id != "" {
		if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
			return nil, apiErr
		}
		if apiErr := requireScope(ctx, mailScopeAdmin); apiErr != nil {
			return nil, apiErr
		}
		// The store casts to uuid; reject malformed ids before the query so the
		// client gets a readable 400 instead of a 500.
		if apiErr := validateMailID(id, "mailboxId"); apiErr != nil {
			return nil, apiErr
		}
		mb, err := a.webmail.ResolveMailbox(ctx, id)
		if err != nil {
			if errors.Is(err, webmail.ErrNoMailbox) {
				return nil, apierr.New(http.StatusNotFound, apierr.CodeMailNotFound, "目标邮箱不存在或已删除").
					WithHint("管理员代读只接受未删除的邮箱")
			}
			return nil, a.webmailError("webmail resolve mailbox", err)
		}
		return mb, nil
	}
	// Machine credentials were scope-checked by webmailAccountParamGuard at the
	// router boundary; reaching here means the operation's scope was granted.
	// The mailbox still resolves from the credential's own account, so a PAT can
	// never address another person's mailbox.
	snap, _ := requireSession(ctx)
	mb, err := a.webmail.Resolve(ctx, snap.AccountID)
	if err != nil {
		return nil, a.webmailError("webmail resolve", err)
	}
	return mb, nil
}

// webmailTokenScopeDenied is the readable 403 for a token that lacks the
// operation's mail scope.
func webmailTokenScopeDenied(scope string) *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此令牌没有该邮箱操作的权限").
		WithHint("机器凭据访问 Webmail 需要显式邮件 scope").
		WithAction("请新建包含 " + scope + " 的令牌，或使用浏览器登录 Hive Webmail")
}

// webmailTokenRouteUnmapped is the fail-closed 403 for a Webmail route with no
// token scope decision (a new endpoint the table does not cover yet).
func webmailTokenRouteUnmapped() *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该邮箱操作未开放给机器凭据").
		WithHint("该端点尚未设计 token 等价授权").
		WithAction("请在浏览器登录 Hive Webmail")
}

func webmailBrowserOnly(reason string) *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该邮箱操作仅支持网页会话").
		WithHint(reason).
		WithAction("请在浏览器登录 Hive Webmail")
}

func webmailUnavailable() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeWebmailUnavailable, "Webmail 服务未配置或暂不可用").
		WithHint("MAIL_ENGINE_URL / MAIL_ADMIN_PASSWORD 未配置，或邮件引擎未启动").
		WithAction("请检查邮件服务部署")
}

func (a *api) webmailError(op string, err error) *apierr.Error {
	var validation *webmail.ValidationError
	if errors.As(err, &validation) {
		return apierr.New(http.StatusBadRequest, apierr.CodeWebmailInvalid, "Webmail 请求参数不合法").
			WithDetails(apierr.Detail{Message: validation.Message, Location: validation.Field})
	}
	switch {
	case errors.Is(err, webmail.ErrDisabled):
		return webmailUnavailable()
	case errors.Is(err, webmail.ErrNoMailbox):
		return apierr.New(http.StatusNotFound, apierr.CodeWebmailMailboxMissing, "当前账号还没有工作邮箱").
			WithHint("管理员开通后会自动出现").WithAction("请联系管理员开通")
	case errors.Is(err, webmail.ErrMailboxPending):
		return apierr.New(http.StatusConflict, apierr.CodeWebmailMailboxPending, "邮箱正在开通中，请稍后再试")
	case errors.Is(err, webmail.ErrMailboxSuspended):
		return apierr.New(http.StatusConflict, apierr.CodeWebmailMailboxPending, "邮箱已停用").
			WithAction("请联系管理员恢复")
	case errors.Is(err, webmail.ErrMailboxRoleMissing):
		return apierr.New(http.StatusConflict, apierr.CodeWebmailMailboxMissing, "邮箱缺少必要的系统文件夹").
			WithHint("草稿箱或已发送文件夹不存在")
	case errors.Is(err, webmail.ErrForbidden):
		return apierr.New(http.StatusForbidden, apierr.CodeWebmailForbidden, "工作邮箱能力未开通").
			WithHint("账号缺少 mail.basic 能力").WithAction("请联系管理员")
	case errors.Is(err, webmail.ErrAccountInvalid):
		return apierr.New(http.StatusConflict, apierr.CodeWebmailAccountInvalid, "邮箱地址无法用于 Webmail").
			WithHint("控制面邮箱地址不满足安全校验，请联系管理员")
	case errors.Is(err, webmail.ErrNotFound):
		return apierr.New(http.StatusNotFound, apierr.CodeWebmailNotFound, "邮件或邮箱不存在")
	case errors.Is(err, webmail.ErrInvalid):
		return apierr.New(http.StatusBadRequest, apierr.CodeWebmailInvalid, "Webmail 请求参数不合法")
	case errors.Is(err, webmail.ErrTooLarge):
		return apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeWebmailTooLarge, "内容超过允许大小").
			WithHint("单附件/单封附件合计上限 50 MB")
	case errors.Is(err, webmail.ErrRateLimited):
		return apierr.New(http.StatusTooManyRequests, apierr.CodeWebmailRateLimited, "邮件引擎繁忙，请稍后重试")
	case errors.Is(err, webmail.ErrAuth):
		return apierr.New(http.StatusBadGateway, apierr.CodeWebmailAuth, "邮件引擎鉴权失败").
			WithHint("MAIL_ADMIN_USER / MAIL_ADMIN_PASSWORD 或 Impersonate 权限可能已变更").
			WithAction("请联系管理员检查邮件引擎配置")
	case errors.Is(err, webmail.ErrSendFailed):
		return apierr.New(http.StatusBadGateway, apierr.CodeWebmailSendFailed, "邮件提交失败，请稍后重试")
	case errors.Is(err, webmail.ErrDailySendLimit):
		return apierr.New(http.StatusTooManyRequests, apierr.CodeWebmailSendLimit, "今日发送额度已用完").
			WithHint("每邮箱每日出站限额，UTC 00:00 重置").
			WithAction("请明天再试或联系管理员调整额度")
	case errors.Is(err, webmail.ErrDraftFailed):
		return apierr.New(http.StatusBadGateway, apierr.CodeWebmailUpstream, "草稿保存失败，请稍后重试")
	case errors.Is(err, webmail.ErrUpstream):
		return apierr.New(http.StatusBadGateway, apierr.CodeWebmailUpstream, "邮件引擎暂时不可用，请稍后重试")
	default:
		if a != nil && a.logger != nil {
			a.logger.Error("webmail: "+op, "error", err)
		}
		return apierr.New(http.StatusInternalServerError, apierr.CodeWebmailUpstream, "邮箱服务暂时不可用，请稍后重试")
	}
}

func writeSSE(w io.Writer, event string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if event != "" {
		if _, err := fmt.Fprintf(w, "event: %s\n", event); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", payload)
	return err
}

func flushWriter(w io.Writer) {
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func attachmentHeaders(inline bool, upstreamType, requestedType string) (contentType, disposition string) {
	if inline {
		for _, candidate := range []string{requestedType, upstreamType} {
			mediaType, _, err := mime.ParseMediaType(candidate)
			if err != nil {
				continue
			}
			switch strings.ToLower(mediaType) {
			case "image/png", "image/jpeg", "image/gif", "image/webp":
				return mediaType, "inline"
			}
		}
	}
	return "application/octet-stream", "attachment"
}

func safeAttachmentName(name string) string {
	name = webmail.StripFilenameControls(name)
	name = strings.ReplaceAll(name, "\x00", "")
	name = strings.ReplaceAll(name, "\r", "")
	name = strings.ReplaceAll(name, "\n", "")
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "attachment"
	}
	runes := []rune(name)
	if len(runes) > 180 {
		name = string(runes[:180])
	}
	return name
}

func contentDisposition(disposition, name string) string {
	fallback := strings.Map(func(r rune) rune {
		if r >= 0x20 && r < 0x7f && r != '"' && r != '\\' {
			return r
		}
		return '_'
	}, name)
	encoded := url.PathEscape(name)
	encoded = strings.ReplaceAll(encoded, "'", "%27")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, fallback, encoded)
}
