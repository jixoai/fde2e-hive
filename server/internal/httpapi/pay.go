package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type payAppDTO struct {
	ID                    string         `json:"id" doc:"应用行 id"`
	AppID                 string         `json:"appid" doc:"公开 appid（app_…）"`
	Name                  string         `json:"name" doc:"应用名称"`
	OwnerAccountID        string         `json:"ownerAccountId" doc:"归属账号 id"`
	Status                string         `json:"status" enum:"active,paused,disabled" doc:"应用状态"`
	APISecretPrefix       string         `json:"apiSecretPrefix" doc:"API 密钥掩码前缀"`
	APISecretFingerprint  string         `json:"apiSecretFingerprint" doc:"API 密钥指纹（sha256）"`
	WebhookKeyFingerprint string         `json:"webhookKeyFingerprint" doc:"通知签名密钥指纹"`
	NotificationOrigin    *string        `json:"notificationOrigin,omitempty" doc:"通知回调域"`
	ReturnOrigin          *string        `json:"returnOrigin,omitempty" doc:"回跳域"`
	EpayPid               *string        `json:"epayPid,omitempty" doc:"易支付商户号（pid）"`
	Brand                 map[string]any `json:"brand" doc:"品牌配置（非敏感）"`
	Revision              int            `json:"revision" doc:"修订号"`
	CreatedAt             time.Time      `json:"createdAt"`
	UpdatedAt             time.Time      `json:"updatedAt"`
	MyRole                string         `json:"myRole" doc:"当前账号在该应用的角色（owner/assignment；admin 为 manage）"`
}

func payAppDTOSync(app pay.App, acc payAccess) payAppDTO {
	role := "manage"
	if !acc.admin && !acc.hasGlobal(capPayAdmin) {
		if app.OwnerAccountID != acc.snap.AccountID {
			switch acc.assignments[app.ID] {
			case payAppRoleRank[pay.RoleManage]:
				role = pay.RoleManage
			case payAppRoleRank[pay.RoleOperate]:
				role = pay.RoleOperate
			case payAppRoleRank[pay.RoleRead]:
				role = pay.RoleRead
			default:
				role = ""
			}
		} else if !acc.scopeAllowed(capPayOperate) {
			// Owner resolves to manage, but writes still require the operate
			// scope (global pay:operate or an operate+ assignment): a read-only
			// owner is projected as read so the console does not offer writes
			// the server will refuse.
			role = pay.RoleRead
		}
	}
	return payAppDTO{
		ID: app.ID, AppID: app.AppID, Name: app.Name, OwnerAccountID: app.OwnerAccountID,
		Status: app.Status, APISecretPrefix: app.APISecretPrefix,
		APISecretFingerprint: app.APISecretFingerprint, WebhookKeyFingerprint: app.WebhookKeyFingerprint,
		NotificationOrigin: app.NotificationOrigin, ReturnOrigin: app.ReturnOrigin,
		EpayPid: app.EpayPid, Brand: app.Brand, Revision: app.Revision,
		CreatedAt: app.CreatedAt, UpdatedAt: app.UpdatedAt, MyRole: role,
	}
}

type payAppListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []payAppDTO `json:"items" doc:"交易应用列表"`
		Total int         `json:"total" doc:"总数"`
	}
}

type payAppOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		App payAppDTO `json:"app" doc:"交易应用"`
	}
}

type payAppCreatedOutput struct {
	CacheControl string `header:"Cache-Control"`
	Status       int
	Body         struct {
		App           payAppDTO `json:"app" doc:"交易应用"`
		APISecret     string    `json:"apiSecret" doc:"API 密钥明文（创建响应返回；之后可在详情页按 pay:secrets 按需查看）"`
		WebhookKeyID  string    `json:"webhookKeyId" doc:"通知签名密钥 key_id"`
		WebhookSecret string    `json:"webhookSecret" doc:"通知签名密钥明文（创建响应返回；之后可在详情页按 pay:secrets 按需查看）"`
	}
}

type payAppCreateInput struct {
	Body struct {
		Name               string         `json:"name" doc:"应用名称（1–80）"`
		NotificationOrigin string         `json:"notificationOrigin,omitempty" doc:"通知回调域（https，或 development 下 localhost）"`
		ReturnOrigin       string         `json:"returnOrigin,omitempty" doc:"回跳域"`
		Brand              map[string]any `json:"brand,omitempty" doc:"品牌配置（非敏感）"`
	}
}

type payAppIDInput struct {
	ID string `path:"id" doc:"应用 id"`
}

type payAppUpdateInput struct {
	ID   string `path:"id" doc:"应用 id"`
	Body struct {
		Name               *string           `json:"name,omitempty" doc:"新名称"`
		Status             *string           `json:"status,omitempty" enum:"active,paused,disabled" doc:"新状态"`
		NotificationOrigin *string           `json:"notificationOrigin,omitempty" doc:"新通知回调域（空串清除）"`
		ReturnOrigin       *string           `json:"returnOrigin,omitempty" doc:"新回跳域（空串清除）"`
		EpayPid            *string           `json:"epayPid,omitempty" doc:"易支付商户号（空串清除）"`
		EpayConfig         map[string]string `json:"epayConfig,omitempty" doc:"易支付凭据配置（只写；写入后密封存储）"`
		ClearEpayConfig    bool              `json:"clearEpayConfig,omitempty" doc:"true 清除已存易支付配置"`
		Brand              *map[string]any   `json:"brand,omitempty" doc:"新品牌配置"`
	}
}

type paySecretInput struct {
	ID   string `path:"id" doc:"应用 id"`
	Kind string `path:"kind" enum:"api,webhook,epay" doc:"密钥类型"`
}

type paySecretOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Kind             string `json:"kind" doc:"密钥类型"`
		Secret           string `json:"secret" doc:"明文（no-store；前端 60 秒后清除）"`
		KeyID            string `json:"keyId,omitempty" doc:"webhook 密钥的 key_id"`
		ExpiresInSeconds int    `json:"expiresInSeconds" doc:"建议前端展示时长（秒）"`
		Fingerprint      string `json:"fingerprint,omitempty" doc:"密钥指纹"`
	}
}

type payAppChannelDTO struct {
	AppID     string    `json:"appId"`
	ChannelID string    `json:"channelId"`
	Mode      string    `json:"mode" enum:"fixed,random,weighted"`
	Weight    int       `json:"weight"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
}

type payAppChannelListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []pay.AppChannel `json:"items" doc:"渠道绑定列表"`
	}
}

type payAppChannelPutInput struct {
	ID   string `path:"id" doc:"应用 id"`
	Body struct {
		Bindings []struct {
			ChannelID string `json:"channelId" doc:"渠道 id"`
			Mode      string `json:"mode,omitempty" enum:"fixed,random,weighted" doc:"分配模式（缺省 fixed）"`
			Weight    *int   `json:"weight,omitempty" doc:"权重（0–1000）"`
			Enabled   *bool  `json:"enabled,omitempty" doc:"是否启用（缺省 true）"`
		} `json:"bindings" doc:"完整绑定数组（未列出的绑定会被移除）"`
	}
}

type payAssignmentDTO struct {
	AppID     string    `json:"appId"`
	AccountID string    `json:"accountId"`
	Role      string    `json:"role" enum:"read,operate,manage"`
	GrantedBy *string   `json:"grantedBy,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

type payAssignmentListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []pay.Assignment `json:"items" doc:"应用分配列表"`
	}
}

type payAssignmentPutInput struct {
	ID   string `path:"id" doc:"应用 id"`
	Body struct {
		Assignments []struct {
			AccountID string `json:"accountId" doc:"账号 id"`
			Role      string `json:"role" enum:"read,operate,manage" doc:"角色"`
		} `json:"assignments" doc:"完整分配数组（未列出的分配会被撤销）"`
	}
}

type payChannelDTO struct {
	ID                  string         `json:"id"`
	OwnerAccountID      string         `json:"ownerAccountId"`
	Kind                string         `json:"kind" enum:"static_qr_alipay,alipay_merchant"`
	Label               string         `json:"label"`
	Status              string         `json:"status" enum:"active,paused,disabled"`
	ConfigMeta          map[string]any `json:"configMeta" doc:"非敏感配置摘要"`
	ScanIntervalSeconds int            `json:"scanIntervalSeconds"`
	CooldownMs          int64          `json:"cooldownMs"`
	PayWindowSeconds    int            `json:"payWindowSeconds"`
	Revision            int            `json:"revision"`
	LastScanAt          *time.Time     `json:"lastScanAt,omitempty"`
	LastScanOK          *bool          `json:"lastScanOk,omitempty"`
	LastScanError       *string        `json:"lastScanError,omitempty"`
	LastScanAttemptAt   *time.Time     `json:"lastScanAttemptAt,omitempty"`
	CreatedAt           time.Time      `json:"createdAt"`
	UpdatedAt           time.Time      `json:"updatedAt"`
}

func payChannelDTOSync(ch pay.Channel) payChannelDTO {
	return payChannelDTO{
		ID: ch.ID, OwnerAccountID: ch.OwnerAccountID, Kind: ch.Kind, Label: ch.Label,
		Status: ch.Status, ConfigMeta: ch.ConfigMeta, ScanIntervalSeconds: ch.ScanIntervalSeconds,
		CooldownMs: ch.CooldownMs, PayWindowSeconds: ch.PayWindowSeconds, Revision: ch.Revision,
		LastScanAt: ch.LastScanAt, LastScanOK: ch.LastScanOK, LastScanError: ch.LastScanError,
		LastScanAttemptAt: ch.LastScanAttemptAt, CreatedAt: ch.CreatedAt, UpdatedAt: ch.UpdatedAt,
	}
}

type payChannelListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []payChannelDTO `json:"items" doc:"渠道列表"`
		Total int             `json:"total" doc:"总数"`
	}
}

type payChannelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Channel payChannelDTO `json:"channel" doc:"交易渠道"`
	}
}

// payChannelConfigBody mirrors pay.ChannelConfig on the wire. It is a local
// type because huma derives OpenAPI schema names from Go type names and a
// second ChannelConfig (sms) already occupies that name in the document.
type payChannelConfigBody struct {
	AlipayAppID          string            `json:"alipayAppId" doc:"支付宝应用 ID"`
	PrivateKeyPEM        string            `json:"privateKeyPem" doc:"支付宝应用私钥（PEM；只写，密封存储）"`
	AlipayPublicKeyPEM   string            `json:"alipayPublicKeyPem" doc:"支付宝公钥（PEM；只写，密封存储）"`
	QRCodePayload        string            `json:"qrCodePayload" doc:"支付宝收款码内容（qr.alipay.com 链接或 alipays:// 启动 URL）"`
	AmountQRCodes        map[string]string `json:"amountQrCodes,omitempty" doc:"按金额收款码库（金额分十进制键 → 收款码内容；可选，最多 1000 条；只写，密封存储）"`
	Endpoint             string            `json:"endpoint,omitempty" doc:"支付宝网关地址（缺省官方生产地址）"`
	AppCertSN            string            `json:"appCertSn,omitempty" doc:"支付宝应用公钥证书 SN"`
	AlipayRootCertSN     string            `json:"alipayRootCertSn,omitempty" doc:"支付宝根证书 SN"`
	ExpectedAlipayCertSN string            `json:"expectedAlipayCertSn,omitempty" doc:"期望的支付宝公钥证书 SN"`
}

func (b *payChannelConfigBody) domain() pay.ChannelConfig {
	if b == nil {
		return pay.ChannelConfig{}
	}
	return pay.ChannelConfig{
		AlipayAppID: b.AlipayAppID, PrivateKeyPEM: b.PrivateKeyPEM,
		AlipayPublicKeyPEM: b.AlipayPublicKeyPEM, QRCodePayload: b.QRCodePayload,
		AmountQRCodes: b.AmountQRCodes,
		Endpoint:      b.Endpoint, AppCertSN: b.AppCertSN,
		AlipayRootCertSN: b.AlipayRootCertSN, ExpectedAlipayCertSN: b.ExpectedAlipayCertSN,
	}
}

// payChannelConfigPatchBody is the partial-update config body: every field is
// optional, empty/omitted fields preserve the stored sealed values (see
// pay.Store.UpdateChannel). Kept separate from payChannelConfigBody so create
// still documents the four required credentials.
type payChannelConfigPatchBody struct {
	AlipayAppID          string            `json:"alipayAppId,omitempty" doc:"支付宝应用 ID（留空保持已存值）"`
	PrivateKeyPEM        string            `json:"privateKeyPem,omitempty" doc:"支付宝应用私钥（PEM；留空保持已存值；只写，密封存储）"`
	AlipayPublicKeyPEM   string            `json:"alipayPublicKeyPem,omitempty" doc:"支付宝公钥（PEM；留空保持已存值；只写，密封存储）"`
	QRCodePayload        string            `json:"qrCodePayload,omitempty" doc:"支付宝收款码内容（留空保持已存值）"`
	AmountQRCodes        map[string]string `json:"amountQrCodes,omitempty" doc:"按金额收款码库（金额分十进制键 → 收款码内容；省略保持既有码库，{} 清空，最多 1000 条；只写，密封存储）"`
	Endpoint             string            `json:"endpoint,omitempty" doc:"支付宝网关地址（留空保持已存值）"`
	AppCertSN            string            `json:"appCertSn,omitempty" doc:"支付宝应用公钥证书 SN（留空保持已存值）"`
	AlipayRootCertSN     string            `json:"alipayRootCertSn,omitempty" doc:"支付宝根证书 SN（留空保持已存值）"`
	ExpectedAlipayCertSN string            `json:"expectedAlipayCertSn,omitempty" doc:"期望的支付宝公钥证书 SN（留空保持已存值）"`
}

func (b *payChannelConfigPatchBody) domain() pay.ChannelConfig {
	if b == nil {
		return pay.ChannelConfig{}
	}
	return pay.ChannelConfig{
		AlipayAppID: b.AlipayAppID, PrivateKeyPEM: b.PrivateKeyPEM,
		AlipayPublicKeyPEM: b.AlipayPublicKeyPEM, QRCodePayload: b.QRCodePayload,
		AmountQRCodes: b.AmountQRCodes,
		Endpoint:      b.Endpoint, AppCertSN: b.AppCertSN,
		AlipayRootCertSN: b.AlipayRootCertSN, ExpectedAlipayCertSN: b.ExpectedAlipayCertSN,
	}
}

type payChannelCreateInput struct {
	Body struct {
		Kind                string                `json:"kind" enum:"static_qr_alipay,alipay_merchant" doc:"渠道类型（首期仅 static_qr_alipay）"`
		Label               string                `json:"label" doc:"渠道名称（1–80）"`
		Config              *payChannelConfigBody `json:"config,omitempty" doc:"渠道配置（敏感字段只写；密封存储）"`
		ScanIntervalSeconds *int                  `json:"scanIntervalSeconds,omitempty" doc:"查账间隔秒（1–3600）"`
		CooldownMs          *int64                `json:"cooldownMs,omitempty" doc:"冷却毫秒"`
		PayWindowSeconds    *int                  `json:"payWindowSeconds,omitempty" doc:"支付时间窗秒"`
	}
}

type payChannelIDInput struct {
	ID string `path:"id" doc:"渠道 id"`
}

type payChannelUpdateInput struct {
	ID   string `path:"id" doc:"渠道 id"`
	Body struct {
		Label               *string                    `json:"label,omitempty"`
		Status              *string                    `json:"status,omitempty" enum:"active,paused,disabled"`
		Config              *payChannelConfigPatchBody `json:"config,omitempty" doc:"局部渠道配置（省略字段保持已存值；amountQrCodes 省略保持码库、{} 清空）"`
		ScanIntervalSeconds *int                       `json:"scanIntervalSeconds,omitempty"`
		CooldownMs          *int64                     `json:"cooldownMs,omitempty"`
		PayWindowSeconds    *int                       `json:"payWindowSeconds,omitempty"`
	}
}

type payChannelCheckOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Result pay.ChannelCheckResult `json:"result" doc:"连通性测试结果"`
	}
}

type payOrderListInput struct {
	AppID          string `query:"appId" doc:"应用 id 过滤"`
	ChannelID      string `query:"channelId" doc:"渠道 id 过滤"`
	Status         string `query:"status" doc:"支付状态过滤：UNPAID|CONFIRMED|DISPUTED"`
	CheckoutStatus string `query:"checkoutStatus" doc:"结算状态过滤：OPEN|EXPIRED|CLOSED"`
	Limit          string `query:"limit" doc:"每页条数（默认 50，≤200）"`
	Offset         string `query:"offset" doc:"偏移量"`
}

type payOrderListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items  []pay.Order `json:"items" doc:"订单列表"`
		Total  int         `json:"total" doc:"本页条数"`
		Limit  int         `json:"limit" doc:"每页条数"`
		Offset int         `json:"offset" doc:"偏移量"`
	}
}

type payOrderIDInput struct {
	ID string `path:"id" doc:"订单 id"`
}

type payOrderOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order pay.Order `json:"order" doc:"订单"`
	}
}

type payOrderCloseOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Order pay.Order `json:"order" doc:"关闭后的订单"`
	}
}

type payOrderReconcileInput struct {
	ID   string `path:"id" doc:"订单 id"`
	Body struct {
		EntryID         string `json:"entryId" doc:"确认关联的流水 id"`
		OperationID     string `json:"operationId" doc:"幂等操作号（≤128）"`
		ExpectedVersion int    `json:"expectedVersion" doc:"期望订单版本（必填乐观锁：订单当前 version）"`
		ReceivedCents   *int64 `json:"receivedCents,omitempty" doc:"实收金额（分；缺省取流水金额）"`
	}
}

type payOrderReconcileOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Result pay.ReconcileResult `json:"result" doc:"确认结果（order + reconciliation）"`
	}
}

type payOrderReverseInput struct {
	ID   string `path:"id" doc:"订单 id"`
	Body struct {
		Reason      string `json:"reason" doc:"撤销原因"`
		OperationID string `json:"operationId,omitempty" doc:"幂等操作号"`
	}
}

type payOrderReverseOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Result pay.ReconcileResult `json:"result" doc:"撤销结果"`
	}
}

type payEntryListInput struct {
	ChannelID string `query:"channelId" doc:"渠道 id 过滤"`
	State     string `query:"state" doc:"状态过滤：unassigned|candidate|allocated|conflict|ignored"`
	Limit     string `query:"limit" doc:"每页条数（默认 100，≤500）"`
}

type payEntryListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []pay.ChannelEntry `json:"items" doc:"渠道流水列表"`
	}
}

type payEventListInput struct {
	AppID   string `query:"appId" doc:"应用 id 过滤"`
	OrderID string `query:"orderId" doc:"订单 id 过滤"`
	Limit   string `query:"limit" doc:"每页条数（默认 50，≤200）"`
}

type payEventListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []pay.Event `json:"items" doc:"事件列表"`
	}
}

type payNotificationsListInput struct {
	AppID   string `query:"appId" doc:"应用 id 过滤"`
	EventID string `query:"eventId" doc:"事件 id 过滤"`
	Status  string `query:"status" doc:"状态过滤：queued|leased|succeeded|dead"`
	Limit   string `query:"limit" doc:"每页条数（默认 50，≤200）"`
}

type payNotificationsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []pay.Delivery `json:"items" doc:"通知投递列表"`
	}
}

type payNotificationIDInput struct {
	ID string `path:"id" doc:"投递 id"`
}

type payNotificationOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Delivery pay.Delivery `json:"delivery" doc:"通知投递"`
	}
}

type paySystemStatusOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Status  string         `json:"status" doc:"ok|degraded"`
		DB      string         `json:"db" doc:"ok|error"`
		Summary map[string]any `json:"summary" doc:"汇总计数"`
		Time    time.Time      `json:"time" doc:"服务器时间"`
	}
}

type payJobCreateInput struct {
	Body struct {
		Kind      string `json:"kind" enum:"scan_channel" doc:"任务类型（仅 scan_channel）"`
		ChannelID string `json:"channelId" doc:"渠道 id"`
	}
}

type payJobOutput struct {
	CacheControl string `header:"Cache-Control"`
	Status       int
	Body         struct {
		Job pay.Job `json:"job" doc:"手动任务"`
	}
}

type payJobIDInput struct {
	ID string `path:"id" doc:"任务 id"`
}

type payAuditListInput struct {
	Page     string `query:"page" doc:"页码"`
	PageSize string `query:"pageSize" doc:"每页条数"`
}

type payAuditListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         auditListResponse
}

// ---------------------------------------------------------------------------
// app handlers
// ---------------------------------------------------------------------------

func (a *api) payAppsList(ctx context.Context, _ *struct{}) (*payAppListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	var ownerFilter *string
	if !acc.admin && !acc.hasGlobal(capPayAdmin) {
		// Non admin sees owned apps plus apps assigned to them.
		ownerID := acc.snap.AccountID
		ownerFilter = &ownerID
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	var apps []pay.App
	if acc.admin || acc.hasGlobal(capPayAdmin) {
		list, err := a.pay.ListApps(actx, ownerFilter)
		if err != nil {
			return nil, payMapError(a, "list apps", err)
		}
		apps = list
	} else {
		// Owned apps.
		owned, err := a.pay.ListApps(actx, ownerFilter)
		if err != nil {
			return nil, payMapError(a, "list owned apps", err)
		}
		apps = owned
		// Plus assigned apps (dedup).
		seen := map[string]bool{}
		for _, app := range apps {
			seen[app.ID] = true
		}
		assignments, aerr := a.payAssignmentsFor(ctx, acc.snap.AccountID)
		if aerr != nil {
			return nil, aerr
		}
		for _, item := range assignments {
			if seen[item.AppID] {
				continue
			}
			app, gerr := a.pay.GetApp(actx, item.AppID)
			if gerr != nil {
				if pay.IsCode(gerr, pay.CodeNotFound) {
					continue
				}
				return nil, payMapError(a, "get assigned app", gerr)
			}
			seen[app.ID] = true
			apps = append(apps, app)
		}
	}
	out := &payAppListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]payAppDTO, 0, len(apps))
	for _, app := range apps {
		out.Body.Items = append(out.Body.Items, payAppDTOSync(app, acc))
	}
	out.Body.Total = len(out.Body.Items)
	return out, nil
}

func (a *api) payAppCreate(ctx context.Context, in *payAppCreateInput) (*payAppCreatedOutput, error) {
	acc, apiErr := a.requirePayGlobal(ctx, payScopeOperate, capPayOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	input := pay.AppCreateInput{
		Name:           in.Body.Name,
		OwnerAccountID: acc.snap.AccountID,
		Brand:          in.Body.Brand,
	}
	if v := strings.TrimSpace(in.Body.NotificationOrigin); v != "" {
		input.NotificationOrigin = &v
	}
	if v := strings.TrimSpace(in.Body.ReturnOrigin); v != "" {
		input.ReturnOrigin = &v
	}
	created, err := a.pay.CreateApp(actx, input, payActorFrom(ctx, acc.snap))
	if err != nil {
		if pe, ok := pay.AsError(err); ok && pe.Code == pay.CodeInvalid {
			a.recordPayFailureAudit(ctx, acc.snap, "pay.app.created", "创建交易应用失败", "pay_app", "", map[string]any{"reason": pe.Code})
		}
		return nil, payMapError(a, "create app", err)
	}
	out := &payAppCreatedOutput{CacheControl: "no-store", Status: http.StatusCreated}
	out.Body.App = payAppDTOSync(created.App, acc)
	out.Body.APISecret = created.APISecret
	out.Body.WebhookKeyID = created.WebhookKeyID
	out.Body.WebhookSecret = created.WebhookSecret
	return out, nil
}

func (a *api) payAppGet(ctx context.Context, in *payAppIDInput) (*payAppOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleRead); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	app, err := a.pay.GetApp(actx, in.ID)
	if err != nil {
		return nil, payMapError(a, "get app", err)
	}
	return &payAppOutput{CacheControl: "no-store", Body: struct {
		App payAppDTO `json:"app" doc:"交易应用"`
	}{App: payAppDTOSync(app, acc)}}, nil
}

func (a *api) payAppUpdate(ctx context.Context, in *payAppUpdateInput) (*payAppOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleManage); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	patch := pay.AppPatch{
		Name:               in.Body.Name,
		Status:             in.Body.Status,
		NotificationOrigin: in.Body.NotificationOrigin,
		ReturnOrigin:       in.Body.ReturnOrigin,
		EpayPid:            in.Body.EpayPid,
		Brand:              in.Body.Brand,
	}
	app, err := a.pay.UpdateApp(actx, in.ID, patch, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, payMapError(a, "update app", err)
	}
	// epay config is sealed separately (SetEpayConfig) when provided.
	if len(in.Body.EpayConfig) > 0 || in.Body.ClearEpayConfig || in.Body.EpayPid != nil {
		pid := ""
		if app.EpayPid != nil {
			pid = *app.EpayPid
		}
		if in.Body.ClearEpayConfig {
			if err := a.pay.SetEpayConfig(actx, in.ID, pid, nil, payActorFrom(ctx, acc.snap)); err != nil {
				return nil, payMapError(a, "clear epay config", err)
			}
		} else if len(in.Body.EpayConfig) > 0 {
			if err := a.pay.SetEpayConfig(actx, in.ID, pid, in.Body.EpayConfig, payActorFrom(ctx, acc.snap)); err != nil {
				return nil, payMapError(a, "set epay config", err)
			}
		}
		refreshed, rerr := a.pay.GetApp(actx, in.ID)
		if rerr == nil {
			app = refreshed
		}
	}
	return &payAppOutput{CacheControl: "no-store", Body: struct {
		App payAppDTO `json:"app" doc:"交易应用"`
	}{App: payAppDTOSync(app, acc)}}, nil
}

func (a *api) payAppDelete(ctx context.Context, in *payAppIDInput) (*smsOKOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleManage); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	if err := a.pay.DeleteApp(actx, in.ID, payActorFrom(ctx, acc.snap)); err != nil {
		return nil, payMapError(a, "delete app", err)
	}
	return &smsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

// payAppSecretView returns a short-lived plaintext secret. It always requires
// pay:secrets on top of the app manage/read relationship (per spec: secret
// plaintext is gated by pay:secrets, never implied by role).
func (a *api) payAppSecretView(ctx context.Context, in *paySecretInput) (*paySecretOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeSecrets)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	// Browser-only disclosure: the CLI projection marks this operation
	// browser(reason); machine credentials must not pull plaintext into shell
	// history or logs even when they carry pay:secrets.
	if acc.snap.Machine() {
		a.recordPayFailureAudit(ctx, acc.snap, "pay.app.secret.viewed", "查看交易应用密钥被拒绝", "pay_app", in.ID, map[string]any{
			"appId": in.ID, "secretKind": in.Kind, "reason": "machine_credential",
		})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "查看密钥明文只能在浏览器会话中完成").
			WithHint("机器凭据不得读取密钥明文").
			WithAction("请在浏览器打开交易应用详情页查看；轮换请使用 `hive pay apps rotate-secret`")
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleRead); apiErr != nil {
		return nil, apiErr
	}
	if !acc.admin && !acc.held[capPaySecrets] {
		// Spec: 持 pay:read 或应用 read 角色调用 view 返回 403 并记审计。
		a.recordPayFailureAudit(ctx, acc.snap, "pay.app.secret.viewed", "查看交易应用密钥被拒绝", "pay_app", in.ID, map[string]any{
			"appId": in.ID, "secretKind": in.Kind, "reason": pay.CodeSecretForbidden,
		})
		return nil, apierr.New(http.StatusForbidden, apierr.CodePaySecretForbidden, "无权查看密钥").
			WithHint("查看密钥明文需要 pay:secrets 能力").WithAction("请联系管理员授予 pay:secrets")
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	actor := payActorFrom(ctx, acc.snap)
	switch in.Kind {
	case "api", "webhook":
		secret, keyID, err := a.pay.ViewAppSecret(actx, in.ID, in.Kind, actor, true)
		if err != nil {
			return nil, payMapError(a, "view app secret", err)
		}
		out := &paySecretOutput{CacheControl: "no-store"}
		out.Body.Kind = in.Kind
		out.Body.Secret = secret
		out.Body.KeyID = keyID
		out.Body.ExpiresInSeconds = 60
		return out, nil
	case "epay":
		cfg, err := a.pay.ViewEpayConfig(actx, in.ID, actor, true)
		if err != nil {
			return nil, payMapError(a, "view epay config", err)
		}
		raw, merr := json.Marshal(cfg)
		if merr != nil {
			return nil, internalError(a.logger, "pay: marshal epay config", merr)
		}
		out := &paySecretOutput{CacheControl: "no-store"}
		out.Body.Kind = "epay"
		out.Body.Secret = string(raw)
		out.Body.ExpiresInSeconds = 60
		return out, nil
	default:
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：密钥类型无效").
			WithDetails(apierr.Detail{Message: "kind ∈ api|webhook|epay", Location: "path.kind"})
	}
}

func (a *api) payAppSecretRotate(ctx context.Context, in *paySecretInput) (*paySecretOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeSecrets)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleManage); apiErr != nil {
		return nil, apiErr
	}
	if !acc.admin && !acc.held[capPaySecrets] {
		a.recordPayFailureAudit(ctx, acc.snap, "pay.app.secret.rotated", "轮换交易应用密钥被拒绝", "pay_app", in.ID, map[string]any{
			"appId": in.ID, "secretKind": in.Kind, "reason": pay.CodeSecretForbidden,
		})
		return nil, apierr.New(http.StatusForbidden, apierr.CodePaySecretForbidden, "无权轮换密钥").
			WithHint("轮换密钥需要 pay:secrets 能力").WithAction("请联系管理员授予 pay:secrets")
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	actor := payActorFrom(ctx, acc.snap)
	out := &paySecretOutput{CacheControl: "no-store"}
	out.Body.Kind = in.Kind
	out.Body.ExpiresInSeconds = 60
	switch in.Kind {
	case "api":
		secret, _, err := a.pay.RotateAPISecret(actx, in.ID, actor)
		if err != nil {
			return nil, payMapError(a, "rotate api secret", err)
		}
		out.Body.Secret = secret
		return out, nil
	case "webhook":
		key, display, err := a.pay.RotateWebhookKey(actx, in.ID, actor)
		if err != nil {
			return nil, payMapError(a, "rotate webhook key", err)
		}
		out.Body.Secret = display
		out.Body.KeyID = key.KeyID
		out.Body.Fingerprint = key.Fingerprint
		return out, nil
	default:
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：易支付配置不支持单独轮换，请通过应用更新写入").
			WithDetails(apierr.Detail{Message: "kind ∈ api|webhook", Location: "path.kind"})
	}
}

func (a *api) payAppChannelsList(ctx context.Context, in *payAppIDInput) (*payAppChannelListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleRead); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	bindings, err := a.pay.ListAppChannels(actx, in.ID)
	if err != nil {
		return nil, payMapError(a, "list app channels", err)
	}
	out := &payAppChannelListOutput{CacheControl: "no-store"}
	out.Body.Items = bindings
	if out.Body.Items == nil {
		out.Body.Items = []pay.AppChannel{}
	}
	return out, nil
}

func (a *api) payAppChannelsPut(ctx context.Context, in *payAppChannelPutInput) (*payAppChannelListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleManage); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	actor := payActorFrom(ctx, acc.snap)
	isAdminCaller := acc.admin || acc.hasGlobal(capPayAdmin)
	// Atomic replace: all validation happens inside one transaction before any
	// binding is removed, so a rejected request leaves the previous set intact.
	inputs := make([]pay.AppChannelBindingInput, 0, len(in.Body.Bindings))
	seenChannels := make(map[string]bool, len(in.Body.Bindings))
	for _, b := range in.Body.Bindings {
		if strings.TrimSpace(b.ChannelID) == "" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：channelId 不能为空").
				WithDetails(apierr.Detail{Message: "channelId 不能为空", Location: "body.bindings.channelId"})
		}
		if !payUUIDPattern(b.ChannelID) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：channelId 格式无效").
				WithDetails(apierr.Detail{Message: "channelId 须为 uuid", Location: "body.bindings.channelId"})
		}
		if seenChannels[b.ChannelID] {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：channelId 重复").
				WithDetails(apierr.Detail{Message: "重复的 channelId：" + b.ChannelID, Location: "body.bindings.channelId"})
		}
		seenChannels[b.ChannelID] = true
		mode := strings.TrimSpace(b.Mode)
		if mode == "" {
			mode = "fixed"
		}
		weight := 1
		if b.Weight != nil {
			weight = *b.Weight
		}
		enabled := true
		if b.Enabled != nil {
			enabled = *b.Enabled
		}
		inputs = append(inputs, pay.AppChannelBindingInput{ChannelID: b.ChannelID, Mode: mode, Weight: weight, Enabled: enabled})
	}
	bindings, err := a.pay.ReplaceAppChannels(actx, in.ID, inputs, actor, isAdminCaller)
	if err != nil {
		return nil, payMapError(a, "replace app channels", err)
	}
	out := &payAppChannelListOutput{CacheControl: "no-store"}
	out.Body.Items = bindings
	if out.Body.Items == nil {
		out.Body.Items = []pay.AppChannel{}
	}
	return out, nil
}

func (a *api) payAppAssignmentsList(ctx context.Context, in *payAppIDInput) (*payAssignmentListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleManage); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	assignments, err := a.pay.ListAssignments(actx, in.ID)
	if err != nil {
		return nil, payMapError(a, "list assignments", err)
	}
	out := &payAssignmentListOutput{CacheControl: "no-store"}
	out.Body.Items = assignments
	if out.Body.Items == nil {
		out.Body.Items = []pay.Assignment{}
	}
	return out, nil
}

func (a *api) payAppAssignmentsPut(ctx context.Context, in *payAssignmentPutInput) (*payAssignmentListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayAppRole(ctx, acc, in.ID, pay.RoleManage); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	actor := payActorFrom(ctx, acc.snap)
	// Atomic replace: validate the full set before removing anything.
	inputs := make([]pay.AppAssignmentInput, 0, len(in.Body.Assignments))
	seenAccounts := make(map[string]bool, len(in.Body.Assignments))
	for _, item := range in.Body.Assignments {
		if !payUUIDPattern(item.AccountID) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：accountId 格式无效").
				WithDetails(apierr.Detail{Message: "accountId 须为 uuid", Location: "body.assignments.accountId"})
		}
		if payAppRoleRank[item.Role] == 0 {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：角色须为 read|operate|manage").
				WithDetails(apierr.Detail{Message: "role ∈ read|operate|manage", Location: "body.assignments.role"})
		}
		if seenAccounts[item.AccountID] {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：accountId 重复").
				WithDetails(apierr.Detail{Message: "重复的 accountId：" + item.AccountID, Location: "body.assignments.accountId"})
		}
		seenAccounts[item.AccountID] = true
		inputs = append(inputs, pay.AppAssignmentInput{AccountID: item.AccountID, Role: item.Role})
	}
	assignments, err := a.pay.ReplaceAppAssignments(actx, in.ID, inputs, actor)
	if err != nil {
		return nil, payMapError(a, "replace app assignments", err)
	}
	out := &payAssignmentListOutput{CacheControl: "no-store"}
	out.Body.Items = assignments
	if out.Body.Items == nil {
		out.Body.Items = []pay.Assignment{}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// channel handlers
// ---------------------------------------------------------------------------

func (a *api) payChannelsList(ctx context.Context, _ *struct{}) (*payChannelListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	channels, err := a.payListVisibleChannels(actx, acc)
	if err != nil {
		return nil, payMapError(a, "list channels", err)
	}
	out := &payChannelListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]payChannelDTO, 0, len(channels))
	for _, ch := range channels {
		out.Body.Items = append(out.Body.Items, payChannelDTOSync(ch))
	}
	out.Body.Total = len(out.Body.Items)
	return out, nil
}

// payListVisibleChannels returns the channels the caller may read: global
// view (admin/pay:admin) sees all; others see their own channels plus the
// channels owned by owners of apps where they hold operate/manage assignments
// (so the binding picker and detail page resolve). Mutations stay owner-only.
func (a *api) payListVisibleChannels(ctx context.Context, acc payAccess) ([]pay.Channel, error) {
	if acc.admin || acc.hasGlobal(capPayAdmin) {
		return a.pay.ListChannels(ctx, nil)
	}
	channels, err := a.pay.ListChannels(ctx, &acc.snap.AccountID)
	if err != nil {
		return nil, err
	}
	ownedIDs := make(map[string]bool, len(channels))
	for _, ch := range channels {
		ownedIDs[ch.ID] = true
	}
	seenOwners := map[string]bool{}
	assignments, _ := a.payAssignmentsFor(ctx, acc.snap.AccountID)
	for _, item := range assignments {
		if payAppRoleRank[item.Role] < payAppRoleRank[pay.RoleOperate] {
			continue
		}
		app, gerr := a.pay.GetApp(ctx, item.AppID)
		if gerr != nil || app.OwnerAccountID == acc.snap.AccountID || seenOwners[app.OwnerAccountID] {
			continue
		}
		seenOwners[app.OwnerAccountID] = true
		ownerChannels, lerr := a.pay.ListChannels(ctx, &app.OwnerAccountID)
		if lerr != nil {
			continue
		}
		for _, ch := range ownerChannels {
			if ownedIDs[ch.ID] {
				continue
			}
			ownedIDs[ch.ID] = true
			channels = append(channels, ch)
		}
	}
	return channels, nil
}

func (a *api) payChannelCreate(ctx context.Context, in *payChannelCreateInput) (*payChannelOutput, error) {
	acc, apiErr := a.requirePayGlobal(ctx, payScopeOperate, capPayOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	ch, err := a.pay.CreateChannel(actx, pay.ChannelCreateInput{
		OwnerAccountID:      acc.snap.AccountID,
		Kind:                in.Body.Kind,
		Label:               in.Body.Label,
		Config:              in.Body.Config.domain(),
		ScanIntervalSeconds: in.Body.ScanIntervalSeconds,
		CooldownMs:          in.Body.CooldownMs,
		PayWindowSeconds:    in.Body.PayWindowSeconds,
	}, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, withPayRetryAfter(payMapError(a, "create channel", err))
	}
	return &payChannelOutput{CacheControl: "no-store", Body: struct {
		Channel payChannelDTO `json:"channel" doc:"交易渠道"`
	}{Channel: payChannelDTOSync(ch)}}, nil
}

func (a *api) payChannelGet(ctx context.Context, in *payChannelIDInput) (*payChannelOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	ch, apiErr := a.requirePayChannelRole(ctx, acc, in.ID, pay.RoleRead)
	if apiErr != nil {
		return nil, apiErr
	}
	return &payChannelOutput{CacheControl: "no-store", Body: struct {
		Channel payChannelDTO `json:"channel" doc:"交易渠道"`
	}{Channel: payChannelDTOSync(ch)}}, nil
}

func (a *api) payChannelUpdate(ctx context.Context, in *payChannelUpdateInput) (*payChannelOutput, error) {
	acc, apiErr := a.requirePayGlobal(ctx, payScopeOperate, capPayOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayChannelRole(ctx, acc, in.ID, pay.RoleOperate); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	var configPatch *pay.ChannelConfig
	if in.Body.Config != nil {
		v := in.Body.Config.domain()
		configPatch = &v
	}
	updated, err := a.pay.UpdateChannel(actx, in.ID, pay.ChannelPatch{
		Label:               in.Body.Label,
		Status:              in.Body.Status,
		Config:              configPatch,
		ScanIntervalSeconds: in.Body.ScanIntervalSeconds,
		CooldownMs:          in.Body.CooldownMs,
		PayWindowSeconds:    in.Body.PayWindowSeconds,
	}, payActorFrom(ctx, acc.snap))
	if err != nil {
		if pe, ok := pay.AsError(err); ok && (pe.Code == pay.CodeInvalid || pe.Code == pay.CodeChannelKindUnimplemented) {
			a.recordPayFailureAudit(ctx, acc.snap, "pay.channel.updated", "更新交易渠道失败", "pay_channel", in.ID, map[string]any{"channelId": in.ID, "reason": pe.Code})
		}
		return nil, withPayRetryAfter(payMapError(a, "update channel", err))
	}
	return &payChannelOutput{CacheControl: "no-store", Body: struct {
		Channel payChannelDTO `json:"channel" doc:"交易渠道"`
	}{Channel: payChannelDTOSync(updated)}}, nil
}

func (a *api) payChannelDelete(ctx context.Context, in *payChannelIDInput) (*smsOKOutput, error) {
	acc, apiErr := a.requirePayGlobal(ctx, payScopeOperate, capPayOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayChannelRole(ctx, acc, in.ID, pay.RoleOperate); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	if err := a.pay.DeleteChannel(actx, in.ID, payActorFrom(ctx, acc.snap)); err != nil {
		return nil, payMapError(a, "delete channel", err)
	}
	return &smsOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

func (a *api) payChannelCheck(ctx context.Context, in *payChannelIDInput) (*payChannelCheckOutput, error) {
	acc, apiErr := a.requirePayGlobal(ctx, payScopeOperate, capPayOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if _, apiErr := a.requirePayChannelRole(ctx, acc, in.ID, pay.RoleOperate); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	result, err := a.pay.CheckChannel(actx, in.ID, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, payMapError(a, "check channel", err)
	}
	return &payChannelCheckOutput{CacheControl: "no-store", Body: struct {
		Result pay.ChannelCheckResult `json:"result" doc:"连通性测试结果"`
	}{Result: result}}, nil
}

// ---------------------------------------------------------------------------
// order handlers
// ---------------------------------------------------------------------------

func (a *api) payOrdersList(ctx context.Context, in *payOrderListInput) (*payOrderListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	limit := payParseLimit(in.Limit, 50, 200)
	offset := payParseOffset(in.Offset)
	filter := pay.OrderFilter{
		Limit:  limit,
		Offset: offset,
	}
	// Non-admin callers are scoped to apps they own or are assigned to.
	var visibleApps []string
	globalView := acc.admin || acc.hasGlobal(capPayAdmin)
	if !globalView {
		apps, err := a.pay.ListApps(actx, &acc.snap.AccountID)
		if err != nil {
			return nil, payMapError(a, "list owned apps", err)
		}
		for _, app := range apps {
			visibleApps = append(visibleApps, app.ID)
		}
		assignments, aerr := a.payAssignmentsFor(ctx, acc.snap.AccountID)
		if aerr != nil {
			return nil, aerr
		}
		for _, item := range assignments {
			visibleApps = append(visibleApps, item.AppID)
		}
	}
	appFilter := strings.TrimSpace(in.AppID)
	if appFilter != "" && !payUUIDPattern(appFilter) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：appId 须为 uuid").
			WithDetails(apierr.Detail{Message: "appId 须为 uuid", Location: "query.appId"})
	}
	if appFilter != "" {
		if !globalView {
			allowed := false
			for _, id := range visibleApps {
				if id == appFilter {
					allowed = true
					break
				}
			}
			if !allowed {
				// Non-owner gets 404 (no existence oracle).
				return nil, payNotFound("应用")
			}
		}
		filter.AppID = &appFilter
	}
	if in.ChannelID != "" {
		if !payUUIDPattern(in.ChannelID) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：channelId 须为 uuid").
				WithDetails(apierr.Detail{Message: "channelId 须为 uuid", Location: "query.channelId"})
		}
		cid := in.ChannelID
		filter.ChannelID = &cid
	}
	if s := strings.TrimSpace(in.Status); s != "" {
		up := strings.ToUpper(s)
		filter.PaymentStatus = &up
	}
	if s := strings.TrimSpace(in.CheckoutStatus); s != "" {
		up := strings.ToUpper(s)
		filter.CheckoutStatus = &up
	}
	// Ownership scoping: if the caller is not global, query per visible app
	// (the domain ListOrders takes one app filter).
	var orders []pay.Order
	if !globalView {
		if len(visibleApps) == 0 {
			out := &payOrderListOutput{CacheControl: "no-store"}
			out.Body.Items = []pay.Order{}
			out.Body.Limit = limit
			out.Body.Offset = offset
			return out, nil
		}
		if filter.AppID != nil {
			list, err := a.pay.ListOrders(actx, filter)
			if err != nil {
				return nil, payMapError(a, "list orders", err)
			}
			orders = list
		} else {
			for _, appID := range visibleApps {
				f := filter
				id := appID
				f.AppID = &id
				list, err := a.pay.ListOrders(actx, f)
				if err != nil {
					return nil, payMapError(a, "list orders", err)
				}
				orders = append(orders, list...)
			}
			// Deterministic newest-first ordering across merged app lists.
			sortOrdersNewestFirst(orders)
			if len(orders) > limit {
				orders = orders[:limit]
			}
		}
	} else {
		list, err := a.pay.ListOrders(actx, filter)
		if err != nil {
			return nil, payMapError(a, "list orders", err)
		}
		orders = list
	}
	out := &payOrderListOutput{CacheControl: "no-store"}
	out.Body.Items = orders
	if out.Body.Items == nil {
		out.Body.Items = []pay.Order{}
	}
	out.Body.Total = len(out.Body.Items)
	out.Body.Limit = limit
	out.Body.Offset = offset
	return out, nil
}

func sortOrdersNewestFirst(orders []pay.Order) {
	// simple insertion sort (lists are bounded by limit <= 200).
	for i := 1; i < len(orders); i++ {
		for j := i; j > 0; j-- {
			a, b := orders[j-1], orders[j]
			if a.CreatedAt.After(b.CreatedAt) || (a.CreatedAt.Equal(b.CreatedAt) && a.ID >= b.ID) {
				break
			}
			orders[j-1], orders[j] = b, a
		}
	}
}

// payOrderAccess resolves an order + enforces the app role (read+ or the
// required role). Returns 404 for non-owner without assignment.
func (a *api) payOrderAccess(ctx context.Context, acc payAccess, orderID, requiredRole string) (pay.Order, *apierr.Error) {
	if a.pay == nil {
		return pay.Order{}, payUnconfigured()
	}
	if !payUUIDPattern(orderID) {
		return pay.Order{}, payNotFound("订单")
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	order, err := a.pay.GetOrder(actx, orderID)
	if err != nil {
		if pay.IsCode(err, pay.CodeNotFound) {
			return pay.Order{}, payNotFound("订单")
		}
		return pay.Order{}, payMapError(a, "get order", err)
	}
	if _, roleErr := a.requirePayAppRole(ctx, acc, order.AppID, requiredRole); roleErr != nil {
		if roleErr.Status() == http.StatusNotFound {
			return pay.Order{}, payNotFound("订单")
		}
		return pay.Order{}, roleErr
	}
	return order, nil
}

func (a *api) payOrderGet(ctx context.Context, in *payOrderIDInput) (*payOrderOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	order, apiErr := a.payOrderAccess(ctx, acc, in.ID, pay.RoleRead)
	if apiErr != nil {
		return nil, apiErr
	}
	return &payOrderOutput{CacheControl: "no-store", Body: struct {
		Order pay.Order `json:"order" doc:"订单"`
	}{Order: order}}, nil
}

func (a *api) payOrderClose(ctx context.Context, in *payOrderIDInput) (*payOrderCloseOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := a.payOrderAccess(ctx, acc, in.ID, pay.RoleOperate); apiErr != nil {
		return nil, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	updated, err := a.pay.CloseOrder(actx, in.ID, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, withPayRetryAfter(payMapError(a, "close order", err))
	}
	return &payOrderCloseOutput{CacheControl: "no-store", Body: struct {
		Order pay.Order `json:"order" doc:"关闭后的订单"`
	}{Order: updated}}, nil
}

func (a *api) payOrderReconcile(ctx context.Context, in *payOrderReconcileInput) (*payOrderReconcileOutput, error) {
	// Reconcile requires pay:reconcile (with pay:operate / pay:admin) globally,
	// OR an app assignment of operate+? Design: "人工对账额外要求 pay:reconcile".
	// The pay:reconcile capability is explicit and requires pay:operate; a
	// non-admin without pay:reconcile is refused 403.
	acc, apiErr := a.requirePayEntry(ctx, payScopeReconcile)
	if apiErr != nil {
		return nil, apiErr
	}
	if !acc.admin && !acc.hasGlobal(capPayReconcile) {
		a.recordPayFailureAudit(ctx, acc.snap, "pay.order.reconciled", "人工认款越权拒绝", "pay_order", in.ID, map[string]any{
			"orderId": in.ID, "reason": "missing_pay_reconcile",
		})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "人工认款需要 pay:reconcile 能力").
			WithHint("人工对账需要显式授予 pay:reconcile（与 pay:operate 同持）").WithAction("请联系管理员授予 pay:reconcile")
	}
	if _, apiErr := a.payOrderAccess(ctx, acc, in.ID, pay.RoleOperate); apiErr != nil {
		return nil, apiErr
	}
	if strings.TrimSpace(in.Body.EntryID) == "" || strings.TrimSpace(in.Body.OperationID) == "" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：entryId 与 operationId 必填").
			WithDetails(apierr.Detail{Message: "entryId/operationId 不能为空", Location: "body"})
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	expected := in.Body.ExpectedVersion
	result, err := a.pay.ReconcileOrder(actx, pay.ReconcileInput{
		OrderID:         in.ID,
		EntryID:         in.Body.EntryID,
		OperationID:     in.Body.OperationID,
		ExpectedVersion: expected,
		ReceivedCents:   in.Body.ReceivedCents,
		Actor:           payActorFrom(ctx, acc.snap),
	})
	if err != nil {
		return nil, payMapError(a, "reconcile order", err)
	}
	return &payOrderReconcileOutput{CacheControl: "no-store", Body: struct {
		Result pay.ReconcileResult `json:"result" doc:"确认结果（order + reconciliation）"`
	}{Result: result}}, nil
}

func (a *api) payOrderReverse(ctx context.Context, in *payOrderReverseInput) (*payOrderReverseOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeReconcile)
	if apiErr != nil {
		return nil, apiErr
	}
	if !acc.admin && !acc.hasGlobal(capPayReconcile) {
		a.recordPayFailureAudit(ctx, acc.snap, "pay.order.reversed", "撤销确认越权拒绝", "pay_order", in.ID, map[string]any{
			"orderId": in.ID, "reason": "missing_pay_reconcile",
		})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "撤销确认需要 pay:reconcile 能力").
			WithHint("人工对账需要显式授予 pay:reconcile（与 pay:operate 同持）").WithAction("请联系管理员授予 pay:reconcile")
	}
	if _, apiErr := a.payOrderAccess(ctx, acc, in.ID, pay.RoleOperate); apiErr != nil {
		return nil, apiErr
	}
	if strings.TrimSpace(in.Body.Reason) == "" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：撤销原因必填").
			WithDetails(apierr.Detail{Message: "reason 不能为空", Location: "body.reason"})
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	result, err := a.pay.ReverseOrder(actx, pay.ReverseInput{
		OrderID:     in.ID,
		Reason:      in.Body.Reason,
		OperationID: in.Body.OperationID,
		Actor:       payActorFrom(ctx, acc.snap),
	})
	if err != nil {
		return nil, payMapError(a, "reverse order", err)
	}
	return &payOrderReverseOutput{CacheControl: "no-store", Body: struct {
		Result pay.ReconcileResult `json:"result" doc:"撤销结果"`
	}{Result: result}}, nil
}

// payOrdersExport streams a CSV of orders within the caller's visibility.
func (a *api) payOrdersExport(ctx context.Context, in *payOrderListInput) (*huma.StreamResponse, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	globalView := acc.admin || acc.hasGlobal(capPayAdmin)
	var visibleApps []string
	if !globalView {
		apps, err := a.pay.ListApps(actx, &acc.snap.AccountID)
		if err != nil {
			return nil, payMapError(a, "list owned apps", err)
		}
		for _, app := range apps {
			visibleApps = append(visibleApps, app.ID)
		}
		assignments, aerr := a.payAssignmentsFor(ctx, acc.snap.AccountID)
		if aerr != nil {
			return nil, aerr
		}
		for _, item := range assignments {
			visibleApps = append(visibleApps, item.AppID)
		}
	}
	limit := payParseLimit(in.Limit, 200, 200)
	filter := pay.OrderFilter{Limit: limit}
	if appFilter := strings.TrimSpace(in.AppID); appFilter != "" {
		if !payUUIDPattern(appFilter) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：appId 须为 uuid")
		}
		if !globalView {
			allowed := false
			for _, id := range visibleApps {
				if id == appFilter {
					allowed = true
					break
				}
			}
			if !allowed {
				return nil, payNotFound("应用")
			}
		}
		filter.AppID = &appFilter
	}
	if in.ChannelID != "" {
		if !payUUIDPattern(in.ChannelID) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：channelId 须为 uuid")
		}
		cid := in.ChannelID
		filter.ChannelID = &cid
	}
	if s := strings.TrimSpace(in.Status); s != "" {
		up := strings.ToUpper(s)
		filter.PaymentStatus = &up
	}
	if s := strings.TrimSpace(in.CheckoutStatus); s != "" {
		up := strings.ToUpper(s)
		filter.CheckoutStatus = &up
	}
	var orders []pay.Order
	if globalView {
		list, err := a.pay.ListOrders(actx, filter)
		if err != nil {
			return nil, payMapError(a, "list orders for export", err)
		}
		orders = list
	} else if filter.AppID != nil {
		list, err := a.pay.ListOrders(actx, filter)
		if err != nil {
			return nil, payMapError(a, "list orders for export", err)
		}
		orders = list
	} else {
		for _, appID := range visibleApps {
			f := filter
			id := appID
			f.AppID = &id
			list, err := a.pay.ListOrders(actx, f)
			if err != nil {
				return nil, payMapError(a, "list orders for export", err)
			}
			orders = append(orders, list...)
		}
		sortOrdersNewestFirst(orders)
		if len(orders) > limit {
			orders = orders[:limit]
		}
	}
	rows := [][]string{{
		"order_id", "app_id", "channel_id", "merchant_order_no", "product_name", "note",
		"payment_status", "checkout_status", "source",
		"requested_cents", "payable_cents", "received_cents",
		"requested_amount", "payable_amount", "received_amount",
		"version", "created_at", "expires_at", "paid_at", "closed_at",
	}}
	for _, o := range orders {
		received := ""
		receivedAmt := ""
		if o.ReceivedCents != nil {
			received = strconv.FormatInt(*o.ReceivedCents, 10)
			receivedAmt = formatCents(*o.ReceivedCents)
		}
		source := o.Basis
		product := ""
		if o.ProductName != nil {
			product = *o.ProductName
		}
		note := ""
		if o.Note != nil {
			note = *o.Note
		}
		rows = append(rows, []string{
			o.ID, o.AppID, o.ChannelID, o.MerchantOrderNo, product, note,
			o.PaymentStatus, o.CheckoutStatus, source,
			strconv.FormatInt(o.RequestedCents, 10), strconv.FormatInt(o.PayableCents, 10), received,
			formatCents(o.RequestedCents), formatCents(o.PayableCents), receivedAmt,
			strconv.Itoa(o.Version), o.CreatedAt.UTC().Format(time.RFC3339), o.ExpiresAt.UTC().Format(time.RFC3339),
			formatTimePtr(o.PaidAt), formatTimePtr(o.ClosedAt),
		})
	}
	payload, csvErr := payWriteCSV(rows)
	if csvErr != nil {
		return nil, internalError(a.logger, "pay: write orders csv", csvErr)
	}
	filename := "hive-pay-orders-" + payClock().Format("20060102-150405") + ".csv"
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", "text/csv; charset=utf-8")
		hctx.SetHeader("Content-Disposition", `attachment; filename="`+filename+`"`)
		hctx.SetHeader("Cache-Control", "no-store")
		_, _ = hctx.BodyWriter().Write(payload)
	}}, nil
}

func formatCents(cents int64) string {
	neg := cents < 0
	if neg {
		cents = -cents
	}
	whole := cents / 100
	frac := cents % 100
	if neg {
		return "-" + strconv.FormatInt(whole, 10) + "." + twoDigits(frac)
	}
	return strconv.FormatInt(whole, 10) + "." + twoDigits(frac)
}

func twoDigits(v int64) string {
	if v < 10 {
		return "0" + strconv.FormatInt(v, 10)
	}
	return strconv.FormatInt(v, 10)
}

func formatTimePtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// ---------------------------------------------------------------------------
// entries / events / reconciliation
// ---------------------------------------------------------------------------

func (a *api) payEntriesList(ctx context.Context, in *payEntryListInput) (*payEntryListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	limit := payParseLimit(in.Limit, 100, 500)
	var channelFilter *string
	// Non admin: scope to owned channels; an explicit channelId must belong to
	// the caller (404 otherwise).
	globalView := acc.admin || acc.hasGlobal(capPayAdmin)
	if in.ChannelID != "" {
		if !payUUIDPattern(in.ChannelID) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：channelId 须为 uuid")
		}
		cid := in.ChannelID
		channelFilter = &cid
	}
	var stateFilter *string
	if s := strings.TrimSpace(in.State); s != "" {
		stateFilter = &s
	}
	if globalView {
		entries, err := a.pay.ListChannelEntries(actx, channelFilter, stateFilter, limit)
		if err != nil {
			return nil, payMapError(a, "list entries", err)
		}
		return &payEntryListOutput{CacheControl: "no-store", Body: struct {
			Items []pay.ChannelEntry `json:"items" doc:"渠道流水列表"`
		}{Items: entries}}, nil
	}
	channels, err := a.payListVisibleChannels(actx, acc)
	if err != nil {
		return nil, payMapError(a, "list channels", err)
	}
	if channelFilter != nil {
		visible := false
		for _, ch := range channels {
			if ch.ID == *channelFilter {
				visible = true
				break
			}
		}
		if !visible {
			return nil, payNotFound("渠道")
		}
		entries, lerr := a.pay.ListChannelEntries(actx, channelFilter, stateFilter, limit)
		if lerr != nil {
			return nil, payMapError(a, "list entries", lerr)
		}
		out := &payEntryListOutput{CacheControl: "no-store"}
		out.Body.Items = entries
		if out.Body.Items == nil {
			out.Body.Items = []pay.ChannelEntry{}
		}
		return out, nil
	}
	if channelFilter == nil {
		out := &payEntryListOutput{CacheControl: "no-store"}
		out.Body.Items = []pay.ChannelEntry{}
		for _, ch := range channels {
			cid := ch.ID
			entries, lerr := a.pay.ListChannelEntries(actx, &cid, stateFilter, limit)
			if lerr != nil {
				return nil, payMapError(a, "list entries", lerr)
			}
			out.Body.Items = append(out.Body.Items, entries...)
		}
		sortEntriesNewestFirst(out.Body.Items)
		if len(out.Body.Items) > limit {
			out.Body.Items = out.Body.Items[:limit]
		}
		return out, nil
	}
	entries, err := a.pay.ListChannelEntries(actx, channelFilter, stateFilter, limit)
	if err != nil {
		return nil, payMapError(a, "list entries", err)
	}
	return &payEntryListOutput{CacheControl: "no-store", Body: struct {
		Items []pay.ChannelEntry `json:"items" doc:"渠道流水列表"`
	}{Items: entries}}, nil
}

func sortEntriesNewestFirst(entries []pay.ChannelEntry) {
	for i := 1; i < len(entries); i++ {
		for j := i; j > 0; j-- {
			a, b := entries[j-1], entries[j]
			if a.OccurredAt.After(b.OccurredAt) || (a.OccurredAt.Equal(b.OccurredAt) && a.ID >= b.ID) {
				break
			}
			entries[j-1], entries[j] = b, a
		}
	}
}

func (a *api) payEventsList(ctx context.Context, in *payEventListInput) (*payEventListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	limit := payParseLimit(in.Limit, 50, 200)
	globalView := acc.admin || acc.hasGlobal(capPayAdmin)
	filter := pay.EventFilter{Limit: limit}
	if in.OrderID != "" {
		if !payUUIDPattern(in.OrderID) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：orderId 须为 uuid")
		}
		oid := in.OrderID
		filter.OrderID = &oid
	}
	if globalView {
		if in.AppID != "" {
			if !payUUIDPattern(in.AppID) {
				return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：appId 须为 uuid")
			}
			aid := in.AppID
			filter.AppID = &aid
		}
		events, err := a.pay.ListEventsFilter(actx, filter)
		if err != nil {
			return nil, payMapError(a, "list events", err)
		}
		out := &payEventListOutput{CacheControl: "no-store"}
		out.Body.Items = events
		if out.Body.Items == nil {
			out.Body.Items = []pay.Event{}
		}
		return out, nil
	}
	// Non-admin: only events belonging to visible apps.
	apps, err := a.pay.ListApps(actx, &acc.snap.AccountID)
	if err != nil {
		return nil, payMapError(a, "list owned apps", err)
	}
	visible := map[string]bool{}
	for _, app := range apps {
		visible[app.ID] = true
	}
	assignments, aerr := a.payAssignmentsFor(ctx, acc.snap.AccountID)
	if aerr != nil {
		return nil, aerr
	}
	for _, item := range assignments {
		visible[item.AppID] = true
	}
	if in.AppID != "" {
		if !visible[in.AppID] {
			return nil, payNotFound("应用")
		}
		aid := in.AppID
		filter.AppID = &aid
		events, lerr := a.pay.ListEventsFilter(actx, filter)
		if lerr != nil {
			return nil, payMapError(a, "list events", lerr)
		}
		out := &payEventListOutput{CacheControl: "no-store"}
		out.Body.Items = events
		if out.Body.Items == nil {
			out.Body.Items = []pay.Event{}
		}
		return out, nil
	}
	collected := []pay.Event{}
	for appID := range visible {
		f := filter
		id := appID
		f.AppID = &id
		events, lerr := a.pay.ListEventsFilter(actx, f)
		if lerr != nil {
			return nil, payMapError(a, "list events", lerr)
		}
		collected = append(collected, events...)
	}
	sortEventsNewestFirst(collected)
	if len(collected) > limit {
		collected = collected[:limit]
	}
	out := &payEventListOutput{CacheControl: "no-store", Body: struct {
		Items []pay.Event `json:"items" doc:"事件列表"`
	}{Items: collected}}
	return out, nil
}

func sortEventsNewestFirst(events []pay.Event) {
	for i := 1; i < len(events); i++ {
		for j := i; j > 0; j-- {
			a, b := events[j-1], events[j]
			if a.OccurredAt.After(b.OccurredAt) || (a.OccurredAt.Equal(b.OccurredAt) && a.ID >= b.ID) {
				break
			}
			events[j-1], events[j] = b, a
		}
	}
}

func (a *api) payReconciliationCandidates(ctx context.Context, _ *struct{}) (*payEntryListOutput, error) {
	return a.payReconciliationEntries(ctx, []string{pay.EntryStateCandidate, pay.EntryStateUnassigned, pay.EntryStateConflict})
}

func (a *api) payReconciliationExceptions(ctx context.Context, _ *struct{}) (*payEntryListOutput, error) {
	return a.payReconciliationEntries(ctx, []string{pay.EntryStateConflict})
}

func (a *api) payReconciliationEntries(ctx context.Context, states []string) (*payEntryListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeReconcile)
	if apiErr != nil {
		return nil, apiErr
	}
	if !acc.admin && !acc.hasGlobal(capPayReconcile) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "对账队列需要 pay:reconcile 能力").
			WithHint("人工对账需要显式授予 pay:reconcile").WithAction("请联系管理员授予 pay:reconcile")
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	globalView := acc.admin || acc.hasGlobal(capPayAdmin)
	if globalView {
		out := &payEntryListOutput{CacheControl: "no-store"}
		out.Body.Items = []pay.ChannelEntry{}
		for _, state := range states {
			st := state
			entries, err := a.pay.ListChannelEntries(actx, nil, &st, 200)
			if err != nil {
				return nil, payMapError(a, "list entries", err)
			}
			out.Body.Items = append(out.Body.Items, entries...)
		}
		sortEntriesNewestFirst(out.Body.Items)
		return out, nil
	}
	// Non-global callers see the same channels as /api/pay/entries: owned plus
	// owners' channels reachable through an operate+ app assignment.
	channels, err := a.payListVisibleChannels(actx, acc)
	if err != nil {
		return nil, payMapError(a, "list channels", err)
	}
	out := &payEntryListOutput{CacheControl: "no-store"}
	out.Body.Items = []pay.ChannelEntry{}
	for _, state := range states {
		st := state
		for _, ch := range channels {
			cid := ch.ID
			entries, lerr := a.pay.ListChannelEntries(actx, &cid, &st, 200)
			if lerr != nil {
				return nil, payMapError(a, "list entries", lerr)
			}
			out.Body.Items = append(out.Body.Items, entries...)
		}
	}
	sortEntriesNewestFirst(out.Body.Items)
	if len(out.Body.Items) > 200 {
		out.Body.Items = out.Body.Items[:200]
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// notifications
// ---------------------------------------------------------------------------

func (a *api) payNotificationsList(ctx context.Context, in *payNotificationsListInput) (*payNotificationsListOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	limit := payParseLimit(in.Limit, 50, 200)
	globalView := acc.admin || acc.hasGlobal(capPayAdmin)
	filter := pay.DeliveryFilter{Limit: limit}
	if in.EventID != "" {
		if !payUUIDPattern(in.EventID) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：eventId 须为 uuid")
		}
		eid := in.EventID
		filter.EventID = &eid
	}
	if s := strings.TrimSpace(in.Status); s != "" {
		filter.Status = &s
	}
	if globalView {
		if in.AppID != "" {
			if !payUUIDPattern(in.AppID) {
				return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：appId 须为 uuid")
			}
			aid := in.AppID
			filter.AppID = &aid
		}
		items, err := a.pay.ListDeliveriesFilter(actx, filter)
		if err != nil {
			return nil, payMapError(a, "list deliveries", err)
		}
		out := &payNotificationsListOutput{CacheControl: "no-store"}
		out.Body.Items = items
		if out.Body.Items == nil {
			out.Body.Items = []pay.Delivery{}
		}
		return out, nil
	}
	visible := map[string]bool{}
	apps, err := a.pay.ListApps(actx, &acc.snap.AccountID)
	if err != nil {
		return nil, payMapError(a, "list owned apps", err)
	}
	for _, app := range apps {
		visible[app.ID] = true
	}
	assignments, aerr := a.payAssignmentsFor(ctx, acc.snap.AccountID)
	if aerr != nil {
		return nil, aerr
	}
	for _, item := range assignments {
		visible[item.AppID] = true
	}
	if in.AppID != "" {
		if !visible[in.AppID] {
			return nil, payNotFound("应用")
		}
		aid := in.AppID
		filter.AppID = &aid
		items, lerr := a.pay.ListDeliveriesFilter(actx, filter)
		if lerr != nil {
			return nil, payMapError(a, "list deliveries", lerr)
		}
		out := &payNotificationsListOutput{CacheControl: "no-store"}
		out.Body.Items = items
		if out.Body.Items == nil {
			out.Body.Items = []pay.Delivery{}
		}
		return out, nil
	}
	collected := []pay.Delivery{}
	for appID := range visible {
		f := filter
		id := appID
		f.AppID = &id
		items, lerr := a.pay.ListDeliveriesFilter(actx, f)
		if lerr != nil {
			return nil, payMapError(a, "list deliveries", lerr)
		}
		collected = append(collected, items...)
	}
	sortDeliveriesNewestFirst(collected)
	if len(collected) > limit {
		collected = collected[:limit]
	}
	out := &payNotificationsListOutput{CacheControl: "no-store"}
	out.Body.Items = collected
	if out.Body.Items == nil {
		out.Body.Items = []pay.Delivery{}
	}
	return out, nil
}

func sortDeliveriesNewestFirst(items []pay.Delivery) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			a, b := items[j-1], items[j]
			if a.CreatedAt.After(b.CreatedAt) || (a.CreatedAt.Equal(b.CreatedAt) && a.ID >= b.ID) {
				break
			}
			items[j-1], items[j] = b, a
		}
	}
}

func (a *api) payNotificationRetry(ctx context.Context, in *payNotificationIDInput) (*payNotificationOutput, error) {
	delivery, apiErr := a.payNotificationAccess(ctx, in.ID, pay.RoleOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	acc, _ := a.requirePayEntry(ctx, payScopeOperate)
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	updated, err := a.pay.RetryDelivery(actx, delivery.ID, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, withPayRetryAfter(payMapError(a, "retry delivery", err))
	}
	return &payNotificationOutput{CacheControl: "no-store", Body: struct {
		Delivery pay.Delivery `json:"delivery" doc:"通知投递"`
	}{Delivery: updated}}, nil
}

func (a *api) payNotificationResend(ctx context.Context, in *payNotificationIDInput) (*payNotificationOutput, error) {
	delivery, apiErr := a.payNotificationAccess(ctx, in.ID, pay.RoleOperate)
	if apiErr != nil {
		return nil, apiErr
	}
	acc, _ := a.requirePayEntry(ctx, payScopeOperate)
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	created, err := a.pay.ResendDelivery(actx, delivery.ID, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, withPayRetryAfter(payMapError(a, "resend delivery", err))
	}
	return &payNotificationOutput{CacheControl: "no-store", Body: struct {
		Delivery pay.Delivery `json:"delivery" doc:"通知投递"`
	}{Delivery: created}}, nil
}

func (a *api) payNotificationAccess(ctx context.Context, id, requiredRole string) (pay.Delivery, *apierr.Error) {
	if a.pay == nil {
		return pay.Delivery{}, payUnconfigured()
	}
	if !payUUIDPattern(id) {
		return pay.Delivery{}, payNotFound("通知投递")
	}
	acc, apiErr := a.requirePayEntry(ctx, payScopeOperate)
	if apiErr != nil {
		return pay.Delivery{}, apiErr
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	delivery, err := a.pay.GetDelivery(actx, id)
	if err != nil {
		if pay.IsCode(err, pay.CodeNotFound) {
			return pay.Delivery{}, payNotFound("通知投递")
		}
		return pay.Delivery{}, payMapError(a, "get delivery", err)
	}
	if _, roleErr := a.requirePayAppRole(ctx, acc, delivery.AppID, requiredRole); roleErr != nil {
		if roleErr.Status() == http.StatusNotFound {
			return pay.Delivery{}, payNotFound("通知投递")
		}
		return pay.Delivery{}, roleErr
	}
	return delivery, nil
}

// ---------------------------------------------------------------------------
// system handlers
// ---------------------------------------------------------------------------

func (a *api) paySystemStatus(ctx context.Context, _ *struct{}) (*paySystemStatusOutput, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	dbStatus := "ok"
	if err := a.pay.Ping(actx); err != nil {
		dbStatus = "error"
	}
	summary := map[string]any{}
	globalView := acc.admin || acc.hasGlobal(capPayAdmin)
	visibleAppIDs := map[string]bool{}
	if globalView {
		if apps, err := a.pay.ListApps(actx, nil); err == nil {
			summary["apps"] = len(apps)
			for _, app := range apps {
				visibleAppIDs[app.ID] = true
			}
		}
		if channels, err := a.pay.ListChannels(actx, nil); err == nil {
			summary["channels"] = len(channels)
		}
	} else {
		owned, err := a.pay.ListApps(actx, &acc.snap.AccountID)
		if err == nil {
			for _, app := range owned {
				visibleAppIDs[app.ID] = true
			}
			summary["apps"] = len(visibleAppIDs)
		}
		if channels, err := a.payListVisibleChannels(actx, acc); err == nil {
			summary["channels"] = len(channels)
		}
		assignments, _ := a.payAssignmentsFor(ctx, acc.snap.AccountID)
		assignedCount := 0
		for _, item := range assignments {
			if !visibleAppIDs[item.AppID] {
				assignedCount++
			}
		}
		for _, item := range assignments {
			if visibleAppIDs[item.AppID] {
				continue
			}
			if _, gerr := a.pay.GetApp(actx, item.AppID); gerr == nil {
				visibleAppIDs[item.AppID] = true
			}
		}
		summary["apps"] = len(visibleAppIDs)
		summary["assignedApps"] = assignedCount
	}
	var openOrders []pay.Order
	var err error
	if globalView {
		openOrders, err = a.pay.ListOrders(actx, pay.OrderFilter{PaymentStatus: ptrString("UNPAID"), Limit: 1})
		if err == nil {
			summary["openOrdersSampled"] = len(openOrders)
		}
	} else {
		hasOpen := 0
		for appID := range visibleAppIDs {
			id := appID
			list, lerr := a.pay.ListOrders(actx, pay.OrderFilter{PaymentStatus: ptrString("UNPAID"), AppID: &id, Limit: 1})
			if lerr == nil && len(list) > 0 {
				hasOpen = 1
				break
			}
		}
		summary["openOrdersSampled"] = hasOpen
	}
	out := &paySystemStatusOutput{CacheControl: "no-store"}
	out.Body.Status = "ok"
	if dbStatus != "ok" {
		out.Body.Status = "degraded"
	}
	out.Body.DB = dbStatus
	out.Body.Summary = summary
	out.Body.Time = payClock()
	return out, nil
}

func ptrString(v string) *string { return &v }

func (a *api) payJobCreate(ctx context.Context, in *payJobCreateInput) (*payJobOutput, error) {
	acc, apiErr := a.requirePayGlobal(ctx, payScopeAdmin, capPayAdmin)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	if strings.TrimSpace(in.Body.ChannelID) == "" || !payUUIDPattern(in.Body.ChannelID) {
		return nil, apierr.New(http.StatusUnprocessableEntity, apierr.CodeValidation, "参数校验失败：channelId 必须是合法 uuid").
			WithDetails(apierr.Detail{Message: "channelId 须为 uuid", Location: "body.channelId"})
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	channelID := in.Body.ChannelID
	job, err := a.pay.RequestJob(actx, in.Body.Kind, &channelID, payActorFrom(ctx, acc.snap))
	if err != nil {
		return nil, payMapError(a, "request job", err)
	}
	out := &payJobOutput{CacheControl: "no-store", Status: http.StatusCreated}
	out.Body.Job = job
	return out, nil
}

func (a *api) payJobGet(ctx context.Context, in *payJobIDInput) (*payJobOutput, error) {
	_, apiErr := a.requirePayGlobal(ctx, payScopeAdmin, capPayAdmin)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pay == nil {
		return nil, payUnconfigured()
	}
	actx, cancel := payContextTimeout(ctx)
	defer cancel()
	job, err := a.pay.GetJob(actx, in.ID)
	if err != nil {
		return nil, payMapError(a, "get job", err)
	}
	out := &payJobOutput{CacheControl: "no-store", Status: http.StatusOK}
	out.Body.Job = job
	return out, nil
}

func (a *api) payAuditList(ctx context.Context, in *payAuditListInput) (*payAuditListOutput, error) {
	_, apiErr := a.requirePayGlobal(ctx, payScopeAdmin, capPayAdmin)
	if apiErr != nil {
		return nil, apiErr
	}
	page := payParseLimit(in.Page, 1, 100000)
	pageSize := payParseLimit(in.PageSize, 20, 100)
	offset := (page - 1) * pageSize
	ctx2, cancel := payContextTimeout(ctx)
	defer cancel()
	var total int64
	if err := a.pool.QueryRow(ctx2, `SELECT count(*)::bigint FROM audit_events e WHERE starts_with(e.event_type, 'pay.')`).Scan(&total); err != nil {
		return nil, internalError(a.logger, "pay: count audit", err)
	}
	rows, err := a.pool.Query(ctx2, `
		SELECT e.id, (COALESCE(e.account_id::text, ''))::text, e.event_type, e.meta, COALESCE(e.ip::text, '')::text,
		       e.created_at, COALESCE(ac.username, '')::text
		  FROM audit_events e LEFT JOIN accounts ac ON ac.id = e.account_id
		 WHERE starts_with(e.event_type, 'pay.')
		 ORDER BY e.created_at DESC, e.id DESC LIMIT $1::int OFFSET $2::int`, pageSize, offset)
	if err != nil {
		return nil, internalError(a.logger, "pay: list audit", err)
	}
	defer rows.Close()
	items := make([]auditEventDTO, 0)
	for rows.Next() {
		var (
			id        int64
			accountID string
			eventType string
			meta      json.RawMessage
			ip        string
			createdAt time.Time
			username  string
		)
		if scanErr := rows.Scan(&id, &accountID, &eventType, &meta, &ip, &createdAt, &username); scanErr != nil {
			return nil, internalError(a.logger, "pay: scan audit", scanErr)
		}
		item := auditEventDTO{
			ID:        strconv.FormatInt(id, 10),
			Type:      eventType,
			IP:        stringPtrOrNil(ip),
			Meta:      sanitizeAuditMeta(meta),
			CreatedAt: createdAt,
		}
		if accountID != "" {
			item.Actor = &auditActorDTO{ID: accountID, Username: stringPtrOrNil(username)}
		}
		items = append(items, item)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "pay: iterate audit", rowsErr)
	}
	out := &payAuditListOutput{CacheControl: "no-store"}
	out.Body = auditListResponse{Total: total, Items: items}
	return out, nil
}
