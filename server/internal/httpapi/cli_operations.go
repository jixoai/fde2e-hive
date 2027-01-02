package httpapi

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
)

// CLI projection metadata for every API operation.
//
// The server registration is the single source of truth for how an operation
// appears to the CLI: whether it is exposed at all, which command path owns it,
// which auth audience may call it and whether the command is confirmation-gated
// (--yes). The values are stamped onto the OpenAPI document as x-hive-*
// extensions, and the CLI's generated operation table is derived from those
// extensions, so a new route cannot silently bypass the CLI contract:
// `hive spec check` (and the CLI `gen --check`) fail until the table is updated.
//
// Audience vocabulary:
//   - public:  no session required (health, CLI token exchange)
//   - user:    any authenticated account (browser session or personal token)
//   - admin:   admin console operations (admin session or admin's CLI token)
//   - browser: browser-session-only; the CLI must not expose it
//
// Destructive means the CLI gates the operation behind an explicit --yes
// (non-interactive callers are refused without it), not that it deletes rows.
type cliOperation struct {
	Name        string
	Audience    string
	Destructive bool
	// Reason is required for browser-only operations and is stamped onto the
	// OpenAPI document as x-hive-reason. It must mirror the adjacent
	// `// hive-cli:ignore: ...` comment (checked by cli_operations_test.go).
	Reason string
}

const (
	cliAudiencePublic  = "public"
	cliAudienceUser    = "user"
	cliAudienceAdmin   = "admin"
	cliAudienceBrowser = "browser"
)

// Browser-only reasons are the enforced `hive-cli:ignore` annotations. They
// are stamped onto OpenAPI as x-hive-reason and surfaced by `hive spec lint-cli`.
const (
	reasonAuthBrowser         = "浏览器安全面：登录/注册/改密/邮箱验证码必须由用户在网页交互完成，CLI 不得代持网页登录态"
	reasonWebmailSSE          = "SSE 是浏览器实时通道，CLI 无长期连接交互；邮件状态改用列表命令轮询，L5 再评估事件命令"
	reasonContactSSE          = "SSE 是浏览器实时通道，CLI 无长期连接交互；联系线索状态改用 list/get 命令轮询"
	reasonPaySSE              = "SSE 是浏览器实时通道，CLI 无长期连接交互；交易数据变化改用 list/get 命令轮询"
	reasonOAuthConsent        = "OAuth 授权同意是用户本人在浏览器中的安全决定，机器凭据不得代签用户授权"
	reasonAccountEmailBrowser = "账号邮箱身份是管理员控制台面：写操作直接改变登录标识，CLI 命令与权限边界随邮件控制台 L5 对等阶段统一设计"
	// Resetting the caller's own mailbox password verifies the current Hive
	// password inside the same request; a machine credential cannot prove
	// possession of that password, so this stays a browser-only operation.
	reasonMailPasswordBrowser = "自助重置邮箱密码需要提交并校验当前 Hive 密码，机器凭据不得代持这一证明；管理员重置仍由 `hive mail admin mailboxes reset-password` 覆盖"
	// Member login verifies the member's Hive password and returns a 30-day
	// device token; a machine credential must not carry member passwords.
	reasonTokenAPIMemberLogin = "桌面客户端成员密码登录换取设备令牌，CLI 使用 hive auth login 密码/设备流程不得代持成员密码"
	reasonChatSiteAuth        = "chat.fde2e.com 浏览器站点的登录令牌与本人专属 Key 下发面，只能由浏览器站点会话使用；CLI 登录走 hive auth login"
	reasonChatOIDCExchange    = "chat.fde2e.com 浏览器站点的 OIDC access token 兑换 chat Bearer 会话面，只供浏览器静态站点在完成 OAuth 授权后调用；CLI 登录走 hive auth login"
	reasonChatPublicConfig    = "chat.fde2e.com 匿名公共配置面只供浏览器静态站点读取，CLI 管理员使用 hive chat config 管理配置"
	reasonChatRuntimeConfig   = "chat.fde2e.com 登录会话的运行时模型/提示词与本人专属 Key 状态面，只能由 chat 浏览器站点会话读取；CLI 管理员使用 hive chat config"
	// PAY secret plaintext viewing is a browser-only short-lived disclosure:
	// the console clears the value after 60 seconds and on tab hide; a machine
	// credential must not print API secrets into shell history/logs.
	reasonPaySecretView     = "交易应用密钥明文只允许在浏览器会话中按需短时展示（60 秒后前端清除）；CLI 机器凭据不得打印密钥明文，轮换请用 hive pay apps rotate-secret"
	reasonSSOConsent        = "授权确认是用户在浏览器中的显式安全决定（选择账户并点击允许后才签发一次性 sso_code），CLI 机器凭据不得代签用户授权"
	reasonSSOConsentDeny    = "授权确认页的取消动作是用户在浏览器中的显式拒绝（写 sso.consent.deny 审计、不签发 sso_code），CLI 不得代持网页授权流程"
	reasonAccountsList      = "已挂载 accounts 账户列表只存在于 accounts 浏览器会话的 hive_accounts Cookie 中，CLI 无多账户浏览器挂载等价面"
	reasonAccountSwitch     = "切换当前活跃 accounts 账户依赖浏览器 hive_accounts Cookie 与 hive_session Cookie 的联动，CLI 登录态用 hive auth login 管理单一账号"
	reasonSSOExchange       = "SSO code 兑换 hive 管理会话必须由 hive 浏览器站点匿名调用并写 host-only cookie，CLI 无浏览器 cookie 等价面（CLI 用 hive auth login）"
	reasonOrgSelfService    = "组织自助面只接受 accounts 浏览器会话，requireAccountsHuman 拒 API 令牌/PAT，CLI 无等价面"
	reasonAppCatalogConsole = "应用目录的 beta 名单与应用授权是控制台应用目录页维护面，CLI 仅提供应用列表/show/set-status 与 beta 单主体维护，不暴露名单与授权全量面"
	reasonCenterConsole     = "应用中心管理面是控制台图像与表单交互：图标为 PNG 原始上传与预览、公开信息为控制台编辑表单，CLI 无等价图像处理与预览面"
	reasonMyAppsBrowser     = "用户端我的应用页数据面按应用状态×realm 动态裁剪，CLI 走各自产品应用命令（dive/chat/token-api）"
	// 账号属性是 accounts 用户端个人数据面（trade_password verifier 等），由
	// account.fde2e.com 浏览器会话或 chat 站点 Bearer 读写；CLI 机器凭据不得代持
	// 或读取交易密码校验材料。
	reasonAccountAttributes = "账号属性是 account.fde2e.com 用户端个人数据面，含 chat 交易密码 verifier；CLI 机器凭据不得代持或读取交易密码校验材料"
	reasonOrgGrantSet       = "PUT 整套替换组织能力是控制台企业管理页的批量治理动作，CLI 提供 grants grant/revoke/apply-template 等价命令"
	// Chat points recharge orders belong to the chat browser session and end in
	// a PAY checkout redirect; a machine credential must not stand in for it.
	reasonChatPointsBrowser   = "chat.fde2e.com 浏览器站点的积分账本（转账/确认/流水）：交易密码与本地确认口令只在浏览器持有，CLI 不得代持确认"
	reasonChatChannelBrowser  = "chat.fde2e.com 浏览器站点的签名频道消息（ML-DSA-65 验签/订阅流）：频道私钥与订阅连接只在浏览器本地持有，CLI 不得代签或消费长连接"
	reasonChatRechargeBrowser = "chat.fde2e.com 浏览器站点的积分充值下单面：订单归属与 PAY 收银台跳转绑定 chat Bearer 会话，CLI 不得代持站点会话或代替用户付款"
	reasonChatRechargeOrder   = "chat.fde2e.com 浏览器站点的积分充值订单面（查询/取消/队列）：订单归属绑定 chat Bearer 会话与收银台二维码，CLI 不得代持站点会话"
	reasonChatProductsBrowser = "chat.fde2e.com 浏览器的充值商品面：商品列表与二维码池计数供站点选品，登录者会话绑定 chat Bearer，CLI 管理商品走 hive pay products"
	// accounts 用户端订单自助面只接受浏览器会话（requireMeOrdersSession 拒机器
	// 凭据），收银台跳转需用户本人浏览器完成，CLI 无等价面。
	reasonMeOrdersBrowser = "accounts 用户端订单自助面只接受浏览器会话（requireMeOrdersSession 拒机器凭据），checkoutUrl 收银台跳转需用户本人浏览器完成，CLI 不得代持站点会话或代替用户付款"
	// URL token quick-login: the token stays in the browser page URL and is
	// validated via X-Hive-Token header (never a DB session/cookie). A CLI
	// already has `hive auth login` for browser-approved credentials.
	reasonTokenLoginBrowser = "令牌快速登录是浏览器入口（令牌常留地址栏，浏览器经 X-Hive-Token 头或 GET query token 校验身份），CLI 凭据走 hive auth login 与 Bearer 令牌"
	// AI employee attachment mentor self-service: mutations are browser-session
	// only and return one-time plaintext AI employee tokens; a machine
	// credential must not print those or extend its own authority.
	// 测试夹具管理面（change feat-test-fixture-harness）是一次性测试数据
	// 生成/清理的 QA 管理面，会回显一次性密码/令牌明文或驱动邮件引擎等待，
	// CLI 机器凭据不得代持或打印这些明文。
	reasonTestFixturesCreate        = "测试夹具管理面按声明式场景生成一次性测试账号与凭据并回显一次性明文密码/令牌，CLI 机器凭据不得代持或打印这些明文"
	reasonTestFixturesRead          = "测试夹具运行账本与详情只服务于 QA/验收管理面查看（含一次性 run 元数据），CLI 机器凭据不代持测试数据生成面"
	reasonTestFixturesCleanup       = "测试夹具两阶段清理依赖管理会话并驱动邮件 reconciler 等待引擎账号销毁，CLI 机器凭据不得代持清理动作"
	reasonAgentAttachmentSelfRead   = "受托人挂靠自助列表按浏览器/URL 令牌身份读取本人挂靠关系，CLI 管理员应使用 hive accounts agent-attachments 管理面"
	reasonAgentAttachmentSelfMutate = "受托人挂靠自助的签发/轮换/撤销/放弃挂靠仅限受托方浏览器会话并一次性回显 AI 员工明文令牌，CLI 机器凭据不得代持"
	// AI 员工直达返回可推导的挂靠令牌明文（快速登录链接），仅限受托方浏览器会话。
	reasonAgentQuickAccess = "AI 员工直达返回可推导的挂靠令牌明文（快速登录链接），仅限受托方浏览器会话（令牌会话与机器凭据 403）；CLI 不得打印 AI 员工明文令牌，管理面用 hive accounts agent-attachments"
	// 云资源（UCloud）盘点与生命周期动作是管理员控制台的交互式云主机操作：
	// 盘点跨地域有界并发、动作需管理员显式 confirm 并写审计；机器凭据不得代持。
	reasonCloudConsole = "云资源（UCloud）盘点与 start/stop/reboot 是管理员控制台的交互式云主机操作，需管理员在页面显式确认并写审计；CLI 机器令牌不得代持云主机生命周期操作"
)

func browser(reason string) cliOperation {
	return cliOperation{Audience: cliAudienceBrowser, Reason: reason}
}

// cliOperations maps operationId → CLI projection. Browser-only operations
// carry an empty name on purpose.
var cliOperations = map[string]cliOperation{
	// health
	"healthz": {Name: "hive health", Audience: cliAudiencePublic},
	"readyz":  {Name: "hive health", Audience: cliAudiencePublic},

	// auth (browser-session surface is intentionally CLI-excluded)
	"auth-me":                    {Name: "hive auth whoami", Audience: cliAudienceUser},
	"auth-token-validate":        browser(reasonTokenLoginBrowser),
	"auth-login":                 browser(reasonAuthBrowser),
	"auth-logout":                {Name: "hive auth logout", Audience: cliAudienceUser},
	"auth-password-change":       browser(reasonAuthBrowser),
	"auth-register-invite":       browser(reasonAuthBrowser),
	"auth-register-open":         browser(reasonAuthBrowser),
	"auth-registration-policy":   browser(reasonAuthBrowser),
	"auth-username-availability": browser(reasonAuthBrowser),
	"auth-email-start":           browser(reasonAuthBrowser),
	"auth-email-verify":          browser(reasonAuthBrowser),
	"auth-password-email-start":  browser(reasonAuthBrowser),
	"auth-password-email-verify": browser(reasonAuthBrowser),
	// Passkey (WebAuthn) login and credential management are browser security
	// surfaces: ceremonies are bound to the browser origin and the user's
	// authenticator, and credential management is self-service from the
	// account security page.
	"auth-webauthn-login-begin":       browser("浏览器安全面：Passkey 登录 ceremony 必须由用户在浏览器中通过认证器完成，CLI 不得代持"),
	"auth-webauthn-login-finish":      browser("浏览器安全面：Passkey 断言与挑战绑定浏览器源，CLI 不得代持网页登录态"),
	"auth-webauthn-credentials-list":  browser("浏览器安全面：账号安全页的 Passkey 凭据管理，CLI 不得读取网页凭据管理面"),
	"auth-webauthn-register-begin":    browser("浏览器安全面：Passkey 注册 ceremony 需要浏览器认证器交互，CLI 无等价交互面"),
	"auth-webauthn-register-finish":   browser("浏览器安全面：Passkey 注册证明绑定浏览器源与认证器，CLI 不得代签"),
	"auth-webauthn-credential-rename": browser("浏览器安全面：账号安全页的 Passkey 凭据命名管理，CLI 不得改写网页凭据元数据"),
	"auth-webauthn-credential-remove": browser("浏览器安全面：删除 Passkey 凭据属于账号安全页自服务操作，CLI 不得代为删除"),
	"security-cli-token":              {Name: "hive auth login", Audience: cliAudiencePublic},

	// dive: remote config sync (profiles / devices / long-poll)
	"dive-profiles-list":          {Name: "hive dive profiles list", Audience: cliAudienceUser},
	"dive-profiles-create":        {Name: "hive dive profiles create", Audience: cliAudienceUser, Destructive: true},
	"dive-profiles-get":           {Name: "hive dive profiles get", Audience: cliAudienceUser},
	"dive-profiles-update":        {Name: "hive dive profiles update", Audience: cliAudienceUser, Destructive: true},
	"dive-profiles-delete":        {Name: "hive dive profiles delete", Audience: cliAudienceUser, Destructive: true},
	"dive-profiles-copy":          {Name: "hive dive profiles copy", Audience: cliAudienceUser, Destructive: true},
	"dive-devices-register":       {Name: "hive dive devices register", Audience: cliAudienceUser},
	"dive-devices-list":           {Name: "hive dive devices list", Audience: cliAudienceUser},
	"dive-devices-select-profile": {Name: "hive dive devices select-profile", Audience: cliAudienceUser, Destructive: true},
	"dive-devices-heartbeat":      {Name: "hive dive devices heartbeat", Audience: cliAudienceUser},
	"dive-devices-sync":           {Name: "hive dive devices sync", Audience: cliAudienceUser},
	"dive-devices-save-profile":   {Name: "hive dive devices save-profile", Audience: cliAudienceUser, Destructive: true},
	"dive-devices-offline":        {Name: "hive dive devices offline", Audience: cliAudienceUser},

	// models: app-neutral model manager (Keel-normalized profiles / devices / sync)
	"models-profiles-list":          {Name: "hive models profiles list", Audience: cliAudienceUser},
	"models-profiles-create":        {Name: "hive models profiles create", Audience: cliAudienceUser, Destructive: true},
	"models-profiles-get":           {Name: "hive models profiles get", Audience: cliAudienceUser},
	"models-profiles-update":        {Name: "hive models profiles update", Audience: cliAudienceUser, Destructive: true},
	"models-profiles-delete":        {Name: "hive models profiles delete", Audience: cliAudienceUser, Destructive: true},
	"models-profiles-copy":          {Name: "hive models profiles copy", Audience: cliAudienceUser, Destructive: true},
	"models-devices-register":       {Name: "hive models devices register", Audience: cliAudienceUser},
	"models-devices-list":           {Name: "hive models devices list", Audience: cliAudienceUser},
	"models-devices-select-profile": {Name: "hive models devices select-profile", Audience: cliAudienceUser, Destructive: true},
	"models-devices-heartbeat":      {Name: "hive models devices heartbeat", Audience: cliAudienceUser},
	"models-devices-sync":           {Name: "hive models devices sync", Audience: cliAudienceUser},
	"models-devices-offline":        {Name: "hive models devices offline", Audience: cliAudienceUser},

	// Chat app runtime config (chat.fde2e.com gateway model / prompt)
	"apps-chat-config-get":  {Name: "hive chat config get", Audience: cliAudienceAdmin},
	"apps-chat-config-put":  {Name: "hive chat config set", Audience: cliAudienceAdmin, Destructive: true},
	"apps-chat-config-test": {Name: "hive chat config test", Audience: cliAudienceAdmin},
	// Chat 站点登录与专属 Key：浏览器站点面
	"chat-auth-oidc-exchange": browser(reasonChatOIDCExchange),
	"chat-auth-me":            browser(reasonChatSiteAuth),
	"chat-auth-logout":        browser(reasonChatSiteAuth),
	"chat-runtime-config":     browser(reasonChatRuntimeConfig),
	"chat-key-ensure":         browser(reasonChatSiteAuth),
	// 零存储通讯（chat 站点面）：积分账本、用户查询、频道消息与 WS 中继
	// 都绑定 chat Bearer 会话；CLI 不代持站点会话或加密载荷。
	"chat-points-me":               browser(reasonChatPointsBrowser),
	"chat-points-refresh":          browser(reasonChatPointsBrowser),
	"chat-users-search":            browser(reasonChatPointsBrowser),
	"chat-points-transfer-create":  browser(reasonChatPointsBrowser),
	"chat-points-transfer-confirm": browser(reasonChatPointsBrowser),
	"chat-points-transfer-cancel":  browser(reasonChatPointsBrowser),
	"chat-points-intents-list":     browser(reasonChatPointsBrowser),
	"chat-points-ledger-list":      browser(reasonChatPointsBrowser),
	"chat-channel-publish":         browser(reasonChatChannelBrowser),
	"chat-channel-subscribe":       browser(reasonChatChannelBrowser),
	// Chat 积分充值（PAY 联动）：管理配置走管理员命令行；充值与 PAY 回调为站点面
	"apps-chat-recharge-config-get": {Name: "hive chat recharge get", Audience: cliAudienceAdmin},
	"apps-chat-recharge-config-put": {Name: "hive chat recharge set", Audience: cliAudienceAdmin, Destructive: true},
	"chat-recharge-order-create":    browser(reasonChatRechargeBrowser),
	"chat-recharge-order-current":   browser(reasonChatRechargeOrder),
	"chat-recharge-orders-list":     browser(reasonChatRechargeOrder),
	"chat-recharge-order-cancel":    browser(reasonChatRechargeOrder),
	"chat-products-categories":      browser(reasonChatProductsBrowser),
	"chat-products-list":            browser(reasonChatProductsBrowser),

	// Hive Magpie 服务管理（实例 / 分组 / 绑定 / 余额分发）
	"apps-magpie-services-list":   {Name: "hive magpie services list", Audience: cliAudienceAdmin},
	"apps-magpie-services-create": {Name: "hive magpie services create", Audience: cliAudienceAdmin, Destructive: true},
	"apps-magpie-services-update": {Name: "hive magpie services update", Audience: cliAudienceAdmin, Destructive: true},
	"apps-magpie-services-delete": {Name: "hive magpie services delete", Audience: cliAudienceAdmin, Destructive: true},
	"apps-magpie-services-test":   {Name: "hive magpie services test", Audience: cliAudienceAdmin},
	"apps-magpie-groups-list":     {Name: "hive magpie groups list", Audience: cliAudienceAdmin},
	"apps-magpie-groups-update":   {Name: "hive magpie groups update", Audience: cliAudienceAdmin, Destructive: true},
	"apps-magpie-bindings-list":   {Name: "hive magpie bindings list", Audience: cliAudienceAdmin},
	"apps-magpie-accounts-list":   {Name: "hive magpie accounts list", Audience: cliAudienceAdmin},
	"apps-magpie-bindings-update": {Name: "hive magpie bindings update", Audience: cliAudienceAdmin, Destructive: true},
	"apps-magpie-balances-grant":  {Name: "hive magpie balances grant", Audience: cliAudienceAdmin, Destructive: true},

	// Hive 积分管理（管理员：账户积分 / 交易记录 / 统计）
	"apps-points-accounts-list":     {Name: "hive points accounts list", Audience: cliAudienceAdmin},
	"apps-points-transactions-list": {Name: "hive points transactions list", Audience: cliAudienceAdmin},
	"apps-points-stats":             {Name: "hive points stats", Audience: cliAudienceAdmin},

	// Token API app service (templates / codes / devices / Magpie usage)
	"tokenapi-templates-list":         {Name: "hive token-api templates list", Audience: cliAudienceUser},
	"tokenapi-templates-create":       {Name: "hive token-api templates create", Audience: cliAudienceUser},
	"tokenapi-templates-get":          {Name: "hive token-api templates get", Audience: cliAudienceUser},
	"tokenapi-templates-update":       {Name: "hive token-api templates update", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-templates-delete":       {Name: "hive token-api templates delete", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-templates-apply":        {Name: "hive token-api templates apply", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-codes-list":             {Name: "hive token-api codes list", Audience: cliAudienceUser},
	"tokenapi-codes-create":           {Name: "hive token-api codes create", Audience: cliAudienceUser},
	"tokenapi-codes-get":              {Name: "hive token-api codes get", Audience: cliAudienceUser},
	"tokenapi-codes-update":           {Name: "hive token-api codes update", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-codes-revoke":           {Name: "hive token-api codes revoke", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-codes-restore":          {Name: "hive token-api codes restore", Audience: cliAudienceUser},
	"tokenapi-codes-reveal":           {Name: "hive token-api codes reveal", Audience: cliAudienceUser},
	"tokenapi-codes-delete":           {Name: "hive token-api codes delete", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-codes-template-detach":  {Name: "hive token-api codes detach-template", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-devices-delete":         {Name: "hive token-api devices delete", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-magpie-usage":           {Name: "hive token-api usage", Audience: cliAudienceUser},
	"tokenapi-magpie-me":              {Name: "hive token-api me", Audience: cliAudienceUser},
	"tokenapi-members-list":           {Name: "hive token-api members list", Audience: cliAudienceUser},
	"tokenapi-members-create":         {Name: "hive token-api members create", Audience: cliAudienceUser},
	"tokenapi-members-get":            {Name: "hive token-api members get", Audience: cliAudienceUser},
	"tokenapi-members-update":         {Name: "hive token-api members update", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-members-revoke":         {Name: "hive token-api members revoke", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-members-restore":        {Name: "hive token-api members restore", Audience: cliAudienceUser},
	"tokenapi-members-delete":         {Name: "hive token-api members delete", Audience: cliAudienceUser, Destructive: true},
	"tokenapi-members-devices-delete": {Name: "hive token-api members devices-delete", Audience: cliAudienceUser, Destructive: true},
	// Member login exchanges a member's Hive password for a device token; the
	// CLI must not hold member passwords (it uses its own device/PKCE flow).
	"tokenapi-member-login": browser(reasonTokenAPIMemberLogin),

	// overview / capabilities catalog
	"overview-get":           {Name: "hive overview", Audience: cliAudienceUser},
	"capability-catalog-get": {Name: "hive capabilities catalog", Audience: cliAudienceUser},

	// accounts (admin)
	"admin-accounts-list":                  {Name: "hive accounts list", Audience: cliAudienceAdmin},
	"admin-accounts-create":                {Name: "hive accounts create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-ban":                    {Name: "hive accounts set-status", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-unban":                  {Name: "hive accounts set-status", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-reset-initial-password": {Name: "hive accounts reset-password", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-capabilities-get":       {Name: "hive accounts grants get", Audience: cliAudienceAdmin},
	"admin-account-capability-grant":       {Name: "hive accounts grants grant", Audience: cliAudienceAdmin},
	"admin-account-capabilities-put":       {Name: "hive accounts grants set", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-capability-revoke":      {Name: "hive accounts grants revoke", Audience: cliAudienceAdmin, Destructive: true},

	// account email identities (admin console; CLI parity deferred with mail)
	"admin-account-emails-list":  browser(reasonAccountEmailBrowser),
	"admin-account-email-add":    browser(reasonAccountEmailBrowser),
	"admin-account-email-update": browser(reasonAccountEmailBrowser),

	// 账号头像（change feat-account-avatar-upload）：上传/移除是 accounts 浏览器
	// 自服务面，读取是登录浏览器图像面；三者都不暴露 CLI。
	"me-avatar-put":    browser(reasonAvatarUpload),
	"me-avatar-delete": browser(reasonAvatarRemove),
	"avatar-get":       browser(reasonAvatarGet),

	// account domains: accounts host sees user self-service (me-*); hive host
	// sees admin console; loginType/realm split removed, sessions are scoped by
	// audience.
	"auth-sso-consent":                      browser(reasonSSOConsent),
	"auth-sso-consent-deny":                 browser(reasonSSOConsentDeny),
	"auth-sso-exchange":                     browser(reasonSSOExchange),
	"auth-accounts-list":                    browser(reasonAccountsList),
	"auth-account-switch":                   browser(reasonAccountSwitch),
	"me-apps-list":                          browser(reasonMyAppsBrowser),
	"me-orders-list":                        browser(reasonMeOrdersBrowser),
	"me-order-cancel":                       browser(reasonMeOrdersBrowser),
	"me-attributes-list":                    browser(reasonAccountAttributes),
	"me-attribute-get":                      browser(reasonAccountAttributes),
	"me-attribute-put":                      browser(reasonAccountAttributes),
	"me-attribute-delete":                   browser(reasonAccountAttributes),
	"me-orgs-list":                          browser(reasonOrgSelfService),
	"me-org-get":                            browser(reasonOrgSelfService),
	"me-org-rename":                         browser(reasonOrgSelfService),
	"me-org-dissolve":                       browser(reasonOrgSelfService),
	"me-org-owner-transfer":                 browser(reasonOrgSelfService),
	"me-org-leave":                          browser(reasonOrgSelfService),
	"me-org-members-list":                   browser(reasonOrgSelfService),
	"me-org-member-set-role":                browser(reasonOrgSelfService),
	"me-org-member-set-role-patch":          browser(reasonOrgSelfService),
	"me-org-member-remove":                  browser(reasonOrgSelfService),
	"me-org-invitations-list":               browser(reasonOrgSelfService),
	"me-org-invitation-create":              browser(reasonOrgSelfService),
	"me-org-invitation-revoke":              browser(reasonOrgSelfService),
	"me-org-invitation-accept":              browser(reasonOrgSelfService),
	"me-org-apps-list":                      browser(reasonOrgSelfService),
	"me-org-app-grant":                      browser(reasonOrgSelfService),
	"me-org-app-revoke":                     browser(reasonOrgSelfService),
	"me-org-creation-requests-list":         browser(reasonOrgSelfService),
	"me-org-creation-request-create":        browser(reasonOrgSelfService),
	"me-org-creation-request-withdraw":      browser(reasonOrgSelfService),
	"admin-org-creation-requests-list":      {Name: "hive accounts org-requests list", Audience: cliAudienceAdmin},
	"admin-org-creation-request-approve":    {Name: "hive accounts org-requests approve", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-creation-request-reject":     {Name: "hive accounts org-requests reject", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-create":                      {Name: "hive accounts orgs create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-orgs-list":                       {Name: "hive accounts orgs list", Audience: cliAudienceAdmin},
	"admin-org-get":                         {Name: "hive accounts orgs show", Audience: cliAudienceAdmin},
	"admin-org-update":                      {Name: "hive accounts orgs set-status", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-member-add":                  {Name: "hive accounts orgs members create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-member-role":                 {Name: "hive accounts orgs members role", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-member-role-patch":           {Name: "hive accounts orgs members role", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-member-remove":               {Name: "hive accounts orgs members remove", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-grants-get":                  {Name: "hive accounts orgs grants list", Audience: cliAudienceAdmin},
	"admin-org-grant-set":                   browser(reasonOrgGrantSet),
	"admin-org-grant-add":                   {Name: "hive accounts orgs grants grant", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-grant-remove":                {Name: "hive accounts orgs grants revoke", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-grant-apply-template":        {Name: "hive accounts orgs grants apply-template", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-invitations-list":            {Name: "hive accounts orgs invitations list", Audience: cliAudienceAdmin},
	"admin-org-invitation-create":           {Name: "hive accounts orgs invitations create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-org-invitation-revoke":           {Name: "hive accounts orgs invitations revoke", Audience: cliAudienceAdmin, Destructive: true},
	"admin-customers-list":                  {Name: "hive accounts customers list", Audience: cliAudienceAdmin},
	"admin-customer-get":                    {Name: "hive accounts customers show", Audience: cliAudienceAdmin},
	"admin-customer-template-apply":         {Name: "hive accounts customers apply-template", Audience: cliAudienceAdmin, Destructive: true},
	"admin-customer-lead-convert":           {Name: "hive accounts customers convert-lead", Audience: cliAudienceAdmin, Destructive: true},
	"admin-apps-list":                       {Name: "hive accounts apps list", Audience: cliAudienceAdmin},
	"admin-app-get":                         {Name: "hive accounts apps show", Audience: cliAudienceAdmin},
	"admin-app-state-set":                   {Name: "hive accounts apps set-status", Audience: cliAudienceAdmin, Destructive: true},
	"admin-app-beta-subjects-list":          browser(reasonAppCatalogConsole),
	"admin-app-beta-subject-add":            {Name: "hive accounts apps beta-add", Audience: cliAudienceAdmin, Destructive: true},
	"admin-app-beta-subject-remove":         {Name: "hive accounts apps beta-remove", Audience: cliAudienceAdmin, Destructive: true},
	"admin-app-authorizations-list":         browser(reasonAppCatalogConsole),
	"admin-app-authorization-grant":         browser(reasonAppCatalogConsole),
	"admin-app-authorization-revoke":        browser(reasonAppCatalogConsole),
	"admin-center-apps-list":                browser(reasonCenterConsole),
	"admin-center-icons-list":               browser(reasonCenterConsole),
	"admin-center-app-put":                  browser(reasonCenterConsole),
	"admin-center-app-publish":              browser(reasonCenterConsole),
	"admin-center-icon-upload":              browser(reasonCenterConsole),
	"admin-center-icon-publish":             browser(reasonCenterConsole),
	"admin-center-icon-preview":             browser(reasonCenterConsole),
	"admin-permission-templates-list":       {Name: "hive accounts templates list", Audience: cliAudienceAdmin},
	"admin-permission-template-get":         {Name: "hive accounts templates show", Audience: cliAudienceAdmin},
	"admin-permission-template-create":      {Name: "hive accounts templates create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-permission-template-update":      {Name: "hive accounts templates update", Audience: cliAudienceAdmin, Destructive: true},
	"admin-permission-template-delete":      {Name: "hive accounts templates delete", Audience: cliAudienceAdmin, Destructive: true},
	"admin-permission-template-apply":       {Name: "hive accounts templates apply", Audience: cliAudienceAdmin, Destructive: true},
	"admin-permission-template-batch-apply": {Name: "hive accounts templates batch-apply", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-get":                     {Name: "hive accounts show", Audience: cliAudienceAdmin},
	"admin-account-role-set":                {Name: "hive accounts set-role", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-role-put":                {Name: "hive accounts set-role", Audience: cliAudienceAdmin, Destructive: true},

	// invite registrations / settings (admin console)
	"security-admin-invite-registrations-list":   {Name: "hive invite-registrations list", Audience: cliAudienceAdmin},
	"security-admin-invite-registrations-create": {Name: "hive invite-registrations create", Audience: cliAudienceAdmin},
	"security-admin-invite-registrations-revoke": {Name: "hive invite-registrations revoke", Audience: cliAudienceAdmin, Destructive: true},
	"security-admin-settings-auth-get":           {Name: "hive settings get", Audience: cliAudienceAdmin},
	"security-admin-settings-auth-put":           {Name: "hive settings set", Audience: cliAudienceAdmin},

	// AI employee attachments (agent-alignment): admin console operations are
	// CLI-visible; mentor self-service stays browser-only (reasons above).
	"admin-agent-attachments-list":        {Name: "hive accounts agent-attachments list", Audience: cliAudienceAdmin},
	"admin-agent-attachment-create":       {Name: "hive accounts agent-attachments create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-agent-attachment-revoke":       {Name: "hive accounts agent-attachments revoke", Audience: cliAudienceAdmin, Destructive: true},
	"admin-agent-attachment-token-issue":  {Name: "hive accounts agent-attachments token-issue", Audience: cliAudienceAdmin, Destructive: true},
	"admin-agent-attachment-token-rotate": {Name: "hive accounts agent-attachments token-rotate", Audience: cliAudienceAdmin, Destructive: true},
	"admin-agent-attachment-token-revoke": {Name: "hive accounts agent-attachments token-revoke", Audience: cliAudienceAdmin, Destructive: true},
	"agent-attachments-self-list":         browser(reasonAgentAttachmentSelfRead),
	"agent-attachments-self-token-issue":  browser(reasonAgentAttachmentSelfMutate),
	"agent-attachments-self-token-rotate": browser(reasonAgentAttachmentSelfMutate),
	"agent-attachments-self-token-revoke": browser(reasonAgentAttachmentSelfMutate),
	"agent-attachments-self-revoke":       browser(reasonAgentAttachmentSelfMutate),
	"agent-quick-access-list":             browser(reasonAgentQuickAccess),

	// audit / personal tokens
	"security-audit-list":    {Name: "hive audit list", Audience: cliAudienceUser},
	"security-tokens-list":   {Name: "hive tokens list", Audience: cliAudienceUser},
	"security-tokens-create": {Name: "hive tokens create", Audience: cliAudienceUser},
	"security-tokens-revoke": {Name: "hive tokens revoke", Audience: cliAudienceUser, Destructive: true},

	// tunnels
	"tunnels-list":             {Name: "hive tunnels list", Audience: cliAudienceUser},
	"tunnels-options":          {Name: "hive tunnels options", Audience: cliAudienceUser},
	"tunnels-bandwidth-get":    {Name: "hive tunnels bandwidth", Audience: cliAudienceUser},
	"tunnels-bandwidth-update": {Name: "hive tunnels set-turn", Audience: cliAudienceUser, Destructive: true},
	"tunnels-get":              {Name: "hive tunnels get", Audience: cliAudienceUser},
	"tunnels-create":           {Name: "hive tunnels create", Audience: cliAudienceUser, Destructive: true},
	"tunnels-update":           {Name: "hive tunnels update", Audience: cliAudienceUser, Destructive: true},
	"tunnels-credentials":      {Name: "hive tunnels credentials", Audience: cliAudienceUser},
	"tunnels-revoke":           {Name: "hive tunnels revoke", Audience: cliAudienceUser, Destructive: true},
	"tunnels-release":          {Name: "hive tunnels release", Audience: cliAudienceUser, Destructive: true},
	"tunnels-rotate-token":     {Name: "hive tunnels rotate-token", Audience: cliAudienceUser, Destructive: true},

	// webrtc
	"webrtc-ice":                {Name: "hive webrtc ice", Audience: cliAudienceUser},
	"webrtc-usage":              {Name: "hive webrtc usage", Audience: cliAudienceUser},
	"webrtc-credentials-revoke": {Name: "hive webrtc revoke", Audience: cliAudienceUser, Destructive: true},

	// apps: bugsink
	"apps-bugsink-projects":      {Name: "hive bugsink projects", Audience: cliAudienceUser},
	"apps-bugsink-issues":        {Name: "hive bugsink issues", Audience: cliAudienceUser},
	"apps-bugsink-issue-get":     {Name: "hive bugsink issue", Audience: cliAudienceUser},
	"apps-bugsink-issue-events":  {Name: "hive bugsink events", Audience: cliAudienceUser},
	"apps-bugsink-issue-history": {Name: "hive bugsink history", Audience: cliAudienceUser},
	"apps-bugsink-issue-action":  {Name: "hive bugsink resolve|hive bugsink mute|hive bugsink unmute", Audience: cliAudienceUser, Destructive: true},
	"apps-bugsink-issue-comment": {Name: "hive bugsink comment", Audience: cliAudienceUser, Destructive: true},
	"apps-bugsink-issue-batch":   {Name: "hive bugsink batch", Audience: cliAudienceUser, Destructive: true},
	"apps-bugsink-event-get":     {Name: "hive bugsink event", Audience: cliAudienceUser},
	"apps-bugsink-setup":         {Name: "hive bugsink setup", Audience: cliAudienceUser},

	// apps: skills
	"apps-skills-catalog":  {Name: "hive skills catalog", Audience: cliAudienceUser},
	"apps-skills-detail":   {Name: "hive skills show", Audience: cliAudienceUser},
	"apps-skills-content":  {Name: "hive skills content", Audience: cliAudienceUser},
	"apps-skills-files":    {Name: "hive skills files", Audience: cliAudienceUser},
	"apps-skills-download": {Name: "hive skills download", Audience: cliAudienceUser},
	"apps-skills-inbox":    {Name: "hive skills inbox", Audience: cliAudienceUser},
	"apps-skills-activity": {Name: "hive skills activity", Audience: cliAudienceUser},
	"apps-skills-network":  {Name: "hive skills network", Audience: cliAudienceUser},

	// OIDC clients (admin, CLI-parity by default)
	"admin-oauth-clients-list":         {Name: "hive oauth clients list", Audience: cliAudienceAdmin},
	"admin-oauth-client-get":           {Name: "hive oauth clients get", Audience: cliAudienceAdmin},
	"admin-oauth-client-create":        {Name: "hive oauth clients create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-oauth-client-update":        {Name: "hive oauth clients update", Audience: cliAudienceAdmin, Destructive: true},
	"admin-oauth-client-disable":       {Name: "hive oauth clients disable", Audience: cliAudienceAdmin, Destructive: true},
	"admin-oauth-client-rotate-secret": {Name: "hive oauth clients rotate-secret", Audience: cliAudienceAdmin, Destructive: true},
	// OIDC consent: // hive-cli:ignore: browser-only. Approving an OAuth
	// authorization is a user consent that must be given in the browser; a
	// machine credential (CLI/PAT) must never mint a user's grant.
	"oauth-consent-get":    browser(reasonOAuthConsent),
	"oauth-consent-decide": browser(reasonOAuthConsent),
	"oauth-consents-list":  {Name: "hive oauth consents list", Audience: cliAudienceUser},
	"oauth-consent-revoke": {Name: "hive oauth consents revoke", Audience: cliAudienceUser, Destructive: true},

	// mail: self-service control plane (user) and mailbox administration (admin).
	// Self-service reads need mail:read; mailbox/alias writes need mail:admin.
	// mail-me-password-reset stays browser-only: it verifies the caller's Hive
	// password, which a machine credential must not stand in for.
	"mail-me-get":            {Name: "hive mail me", Audience: cliAudienceUser},
	"mail-me-password-reset": browser(reasonMailPasswordBrowser),
	"admin-mailboxes-list":   {Name: "hive mail admin mailboxes list", Audience: cliAudienceAdmin},
	"admin-mailboxes-create": {Name: "hive mail admin mailboxes create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-mailboxes-get":    {Name: "hive mail admin mailboxes get", Audience: cliAudienceAdmin},
	"admin-mailboxes-update": {Name: "hive mail admin mailboxes update", Audience: cliAudienceAdmin, Destructive: true},
	"admin-mailboxes-delete": {Name: "hive mail admin mailboxes delete", Audience: cliAudienceAdmin, Destructive: true},
	// Resetting a mailbox password prints a one-time plaintext secret; the CLI
	// treats it like any other destructive command (plan + --yes).
	"admin-mailboxes-password-reset": {Name: "hive mail admin mailboxes reset-password", Audience: cliAudienceAdmin, Destructive: true},
	"admin-mail-aliases-list":        {Name: "hive mail admin aliases list", Audience: cliAudienceAdmin},
	"admin-mail-aliases-create":      {Name: "hive mail admin aliases create", Audience: cliAudienceAdmin},
	"admin-mail-aliases-delete":      {Name: "hive mail admin aliases delete", Audience: cliAudienceAdmin, Destructive: true},
	"admin-mail-reconcile":           {Name: "hive mail admin reconcile", Audience: cliAudienceAdmin},
	"admin-mail-health":              {Name: "hive mail admin health", Audience: cliAudienceAdmin},
	"admin-mail-jobs-retry":          {Name: "hive mail admin retry-jobs", Audience: cliAudienceAdmin},

	// aliyun-ram: admin-console credential vault for Aliyun RAM accounts
	// (secrets are write-only and never echoed; only masks are returned).
	"aliyun-ram-accounts-list":   {Name: "hive aliyun-ram accounts list", Audience: cliAudienceAdmin},
	"aliyun-ram-accounts-get":    {Name: "hive aliyun-ram accounts get", Audience: cliAudienceAdmin},
	"aliyun-ram-accounts-create": {Name: "hive aliyun-ram accounts create", Audience: cliAudienceAdmin, Destructive: true},
	"aliyun-ram-accounts-update": {Name: "hive aliyun-ram accounts update", Audience: cliAudienceAdmin, Destructive: true},
	"aliyun-ram-accounts-delete": {Name: "hive aliyun-ram accounts delete", Audience: cliAudienceAdmin, Destructive: true},
	"aliyun-ram-accounts-test":   {Name: "hive aliyun-ram accounts test", Audience: cliAudienceAdmin},

	// domains: DNS channel management (AliDNS) + live domain/record operations.
	"domains-ram-accounts-list": {Name: "hive domains ram-accounts list", Audience: cliAudienceUser},
	"domains-channels-list":     {Name: "hive domains channels list", Audience: cliAudienceUser},
	"domains-channels-get":      {Name: "hive domains channels get", Audience: cliAudienceUser},
	"domains-channels-create":   {Name: "hive domains channels create", Audience: cliAudienceUser, Destructive: true},
	"domains-channels-update":   {Name: "hive domains channels update", Audience: cliAudienceUser, Destructive: true},
	"domains-channels-delete":   {Name: "hive domains channels delete", Audience: cliAudienceUser, Destructive: true},
	"domains-channels-test":     {Name: "hive domains channels test", Audience: cliAudienceUser},
	"domains-list":              {Name: "hive domains list", Audience: cliAudienceUser},
	"domains-records-list":      {Name: "hive domains records list", Audience: cliAudienceUser},
	"domains-records-create":    {Name: "hive domains records create", Audience: cliAudienceUser, Destructive: true},
	"domains-records-update":    {Name: "hive domains records update", Audience: cliAudienceUser, Destructive: true},
	"domains-records-delete":    {Name: "hive domains records delete", Audience: cliAudienceUser, Destructive: true},

	// SMS standard service (groups/channels/signatures/templates/send/messages)
	"sms-ram-accounts-list":      {Name: "hive sms ram-accounts list", Audience: cliAudienceUser},
	"sms-groups-list":            {Name: "hive sms groups list", Audience: cliAudienceUser},
	"sms-groups-create":          {Name: "hive sms groups create", Audience: cliAudienceUser, Destructive: true},
	"sms-groups-get":             {Name: "hive sms groups get", Audience: cliAudienceUser},
	"sms-groups-update":          {Name: "hive sms groups update", Audience: cliAudienceUser, Destructive: true},
	"sms-groups-delete":          {Name: "hive sms groups delete", Audience: cliAudienceUser, Destructive: true},
	"sms-channels-list":          {Name: "hive sms channels list", Audience: cliAudienceUser},
	"sms-channels-create":        {Name: "hive sms channels create", Audience: cliAudienceUser, Destructive: true},
	"sms-channels-get":           {Name: "hive sms channels get", Audience: cliAudienceUser},
	"sms-channels-update":        {Name: "hive sms channels update", Audience: cliAudienceUser, Destructive: true},
	"sms-channels-delete":        {Name: "hive sms channels delete", Audience: cliAudienceUser, Destructive: true},
	"sms-channels-test":          {Name: "hive sms channels test", Audience: cliAudienceUser},
	"sms-signatures-list":        {Name: "hive sms signatures list", Audience: cliAudienceUser},
	"sms-signatures-create":      {Name: "hive sms signatures create", Audience: cliAudienceUser, Destructive: true},
	"sms-signatures-update":      {Name: "hive sms signatures update", Audience: cliAudienceUser, Destructive: true},
	"sms-signatures-delete":      {Name: "hive sms signatures delete", Audience: cliAudienceUser, Destructive: true},
	"sms-signatures-submit":      {Name: "hive sms signatures submit", Audience: cliAudienceUser, Destructive: true},
	"sms-signatures-sync":        {Name: "hive sms signatures sync", Audience: cliAudienceUser},
	"sms-signatures-sync-remote": {Name: "hive sms signatures sync-remote", Audience: cliAudienceUser, Destructive: true},
	"sms-templates-list":         {Name: "hive sms templates list", Audience: cliAudienceUser},
	"sms-templates-get":          {Name: "hive sms templates get", Audience: cliAudienceUser},
	"sms-templates-create":       {Name: "hive sms templates create", Audience: cliAudienceUser, Destructive: true},
	"sms-templates-update":       {Name: "hive sms templates update", Audience: cliAudienceUser, Destructive: true},
	"sms-templates-delete":       {Name: "hive sms templates delete", Audience: cliAudienceUser, Destructive: true},
	"sms-templates-submit":       {Name: "hive sms templates submit", Audience: cliAudienceUser, Destructive: true},
	"sms-templates-sync":         {Name: "hive sms templates sync", Audience: cliAudienceUser},
	"sms-templates-sync-remote":  {Name: "hive sms templates sync-remote", Audience: cliAudienceUser, Destructive: true},
	"sms-send":                   {Name: "hive sms send", Audience: cliAudienceUser, Destructive: true},
	"sms-messages-list":          {Name: "hive sms messages list", Audience: cliAudienceUser},
	"sms-messages-get":           {Name: "hive sms messages get", Audience: cliAudienceUser},
	"sms-messages-sync":          {Name: "hive sms messages sync", Audience: cliAudienceUser},
	"sms-usage":                  {Name: "hive sms usage", Audience: cliAudienceUser},

	// contact hub: the anonymous form is a public operation; the console
	// surface is admin-console work (the capability gate mirrors the audience).
	"contact-submit":                    {Name: "hive contact submit", Audience: cliAudiencePublic},
	"admin-contact-submissions-list":    {Name: "hive contact list", Audience: cliAudienceAdmin},
	"admin-contact-events":              browser(reasonContactSSE),
	"admin-contact-submission-update":   {Name: "hive contact set-status", Audience: cliAudienceAdmin, Destructive: true},
	"admin-contact-export":              {Name: "hive contact export", Audience: cliAudienceAdmin},
	"admin-contact-subscriptions-list":  {Name: "hive contact subscriptions list", Audience: cliAudienceAdmin},
	"admin-contact-subscription-add":    {Name: "hive contact subscriptions add", Audience: cliAudienceAdmin},
	"admin-contact-subscription-remove": {Name: "hive contact subscriptions remove", Audience: cliAudienceAdmin, Destructive: true},

	// PAY (交易) control plane. Writes that gate on --yes are Destructive.
	// Secret plaintext viewing stays browser-only: the console shows it for 60s
	// and clears it; a CLI machine credential must not print API secrets.
	"pay-products-list":             {Name: "hive pay products list", Audience: cliAudienceUser},
	"pay-products-create":           {Name: "hive pay products create", Audience: cliAudienceUser, Destructive: true},
	"pay-products-get":              {Name: "hive pay products get", Audience: cliAudienceUser},
	"pay-products-update":           {Name: "hive pay products update", Audience: cliAudienceUser, Destructive: true},
	"pay-products-delete":           {Name: "hive pay products delete", Audience: cliAudienceUser, Destructive: true},
	"pay-apps-list":                 {Name: "hive pay apps list", Audience: cliAudienceUser},
	"pay-apps-create":               {Name: "hive pay apps create", Audience: cliAudienceUser, Destructive: true},
	"pay-apps-get":                  {Name: "hive pay apps get", Audience: cliAudienceUser},
	"pay-apps-update":               {Name: "hive pay apps update", Audience: cliAudienceUser, Destructive: true},
	"pay-apps-delete":               {Name: "hive pay apps delete", Audience: cliAudienceUser, Destructive: true},
	"pay-app-secret-view":           browser(reasonPaySecretView),
	"pay-app-secret-rotate":         {Name: "hive pay apps rotate-secret", Audience: cliAudienceUser, Destructive: true},
	"pay-app-channels-list":         {Name: "hive pay apps channels list", Audience: cliAudienceUser},
	"pay-app-channels-put":          {Name: "hive pay apps channels set", Audience: cliAudienceUser, Destructive: true},
	"pay-app-assignments-list":      {Name: "hive pay apps assignments list", Audience: cliAudienceUser},
	"pay-app-assignments-put":       {Name: "hive pay apps assignments set", Audience: cliAudienceUser, Destructive: true},
	"pay-channels-list":             {Name: "hive pay channels list", Audience: cliAudienceUser},
	"pay-channels-create":           {Name: "hive pay channels create", Audience: cliAudienceUser, Destructive: true},
	"pay-channels-get":              {Name: "hive pay channels get", Audience: cliAudienceUser},
	"pay-channels-update":           {Name: "hive pay channels update", Audience: cliAudienceUser, Destructive: true},
	"pay-channels-delete":           {Name: "hive pay channels delete", Audience: cliAudienceUser, Destructive: true},
	"pay-channels-check":            {Name: "hive pay channels check", Audience: cliAudienceUser},
	"pay-orders-list":               {Name: "hive pay orders list", Audience: cliAudienceUser},
	"pay-orders-stats":              {Name: "hive pay stats", Audience: cliAudienceUser},
	"pay-orders-export":             {Name: "hive pay orders export", Audience: cliAudienceUser},
	"pay-orders-get":                {Name: "hive pay orders get", Audience: cliAudienceUser},
	"pay-orders-close":              {Name: "hive pay orders close", Audience: cliAudienceUser, Destructive: true},
	"pay-orders-reconcile":          {Name: "hive pay orders reconcile", Audience: cliAudienceUser, Destructive: true},
	"pay-orders-reverse":            {Name: "hive pay orders reverse", Audience: cliAudienceUser, Destructive: true},
	"pay-entries-list":              {Name: "hive pay entries list", Audience: cliAudienceUser},
	"pay-events-list":               {Name: "hive pay events list", Audience: cliAudienceUser},
	"pay-reconciliation-candidates": {Name: "hive pay reconciliation candidates", Audience: cliAudienceUser},
	"pay-reconciliation-exceptions": {Name: "hive pay reconciliation exceptions", Audience: cliAudienceUser},
	"pay-notifications-list":        {Name: "hive pay notifications list", Audience: cliAudienceUser},
	"pay-notifications-retry":       {Name: "hive pay notifications retry", Audience: cliAudienceUser, Destructive: true},
	"pay-notifications-resend":      {Name: "hive pay notifications resend", Audience: cliAudienceUser, Destructive: true},
	"pay-system-status":             {Name: "hive pay system status", Audience: cliAudienceUser},
	"pay-jobs-create":               {Name: "hive pay jobs create", Audience: cliAudienceAdmin, Destructive: true},
	"pay-jobs-get":                  {Name: "hive pay jobs get", Audience: cliAudienceAdmin},
	"pay-audit-list":                {Name: "hive pay audit list", Audience: cliAudienceAdmin},
	"pay-events-stream":             browser(reasonPaySSE),

	// webmail: self-service mailbox data for the account bound to the credential.
	// Reads need mail:read; drafts/labels/contacts/attachments need mail:write;
	// submission needs mail:send. A PAT never addresses another account.
	"webmail-session-get":        {Name: "hive mail inbox", Audience: cliAudienceUser},
	"webmail-mailboxes-list":     {Name: "hive mail mailboxes list", Audience: cliAudienceUser},
	"webmail-mailbox-create":     {Name: "hive mail mailboxes create", Audience: cliAudienceUser},
	"webmail-mailbox-rename":     {Name: "hive mail mailboxes rename", Audience: cliAudienceUser},
	"webmail-mailbox-delete":     {Name: "hive mail mailboxes delete", Audience: cliAudienceUser, Destructive: true},
	"webmail-email-labels":       {Name: "hive mail label", Audience: cliAudienceUser},
	"webmail-emails-list":        {Name: "hive mail list", Audience: cliAudienceUser},
	"webmail-email-get":          {Name: "hive mail read", Audience: cliAudienceUser},
	"webmail-email-keywords":     {Name: "hive mail mark", Audience: cliAudienceUser},
	"webmail-email-move":         {Name: "hive mail move", Audience: cliAudienceUser},
	"webmail-send":               {Name: "hive mail send", Audience: cliAudienceUser, Destructive: true},
	"webmail-draft-save":         {Name: "hive mail draft save", Audience: cliAudienceUser},
	"webmail-draft-delete":       {Name: "hive mail draft delete", Audience: cliAudienceUser, Destructive: true},
	"webmail-contacts-list":      {Name: "hive mail contacts list", Audience: cliAudienceUser},
	"webmail-contact-create":     {Name: "hive mail contacts create", Audience: cliAudienceUser},
	"webmail-contact-delete":     {Name: "hive mail contacts delete", Audience: cliAudienceUser, Destructive: true},
	"webmail-attachments-upload": {Name: "hive mail attach", Audience: cliAudienceUser},
	"webmail-attachment-get":     {Name: "hive mail attachment", Audience: cliAudienceUser},
	"webmail-events":             browser(reasonWebmailSSE),
	"webmail-image-proxy":        {Name: "hive mail image", Audience: cliAudienceUser},
	"webmail-identities-list":    {Name: "hive mail identities list", Audience: cliAudienceUser},
	"webmail-recipients-list":    {Name: "hive mail recipients", Audience: cliAudienceUser},
	"webmail-identity-update":    {Name: "hive mail identities update", Audience: cliAudienceUser},

	// 云资源（UCloud V1；change feat-cloud-resource-ucloud）：控制台交互面，CLI 不暴露
	"cloud-providers-list":  browser(reasonCloudConsole),
	"cloud-instances-list":  browser(reasonCloudConsole),
	"cloud-instance-action": browser(reasonCloudConsole),

	// 测试夹具管理面（/api/admin/test-fixtures/*；change feat-test-fixture-harness）
	"admin-test-fixtures-run-create":      browser(reasonTestFixturesCreate),
	"admin-test-fixtures-run-list":        browser(reasonTestFixturesRead),
	"admin-test-fixtures-run-get":         browser(reasonTestFixturesRead),
	"admin-test-fixtures-run-cleanup":     browser(reasonTestFixturesCleanup),
	"admin-test-fixtures-cleanup-expired": browser(reasonTestFixturesCleanup),
}

// validateCLIReason enforces that a browser-only exception is a real,
// reviewable explanation rather than a placeholder.
func validateCLIReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "browser-only operation needs a reason"
	}
	if utf8.RuneCountInString(reason) < 20 {
		return "reason is shorter than 20 characters"
	}
	switch strings.ToLower(reason) {
	case "browser", "ui only", "ui-only", "todo", "later", "仅浏览器", "控制台优先":
		return "reason is a placeholder; explain why the CLI cannot or should not expose it"
	}
	return ""
}

// ValidateCLIReason exposes the browser-exception rule to the spec lint
// command without duplicating its wording.
func ValidateCLIReason(reason string) string { return validateCLIReason(reason) }

// applyCLIOperations stamps x-hive-* extensions onto every registered
// operation. It fails when the document and the table disagree in either
// direction, so adding/removing a route forces a matching CLI decision.
func applyCLIOperations(doc *huma.OpenAPI) error {
	if doc == nil {
		return fmt.Errorf("CLI metadata: nil OpenAPI document")
	}
	seen := make(map[string]bool, len(cliOperations))
	var problems []string
	for path, item := range doc.Paths {
		if item == nil {
			continue
		}
		for method, op := range map[string]*huma.Operation{
			"GET": item.Get, "POST": item.Post, "PUT": item.Put, "PATCH": item.Patch,
			"DELETE": item.Delete, "OPTIONS": item.Options, "HEAD": item.Head,
		} {
			if op == nil {
				continue
			}
			meta, ok := cliOperations[op.OperationID]
			if !ok {
				problems = append(problems, fmt.Sprintf("%s %s (%s) has no CLI metadata", method, path, op.OperationID))
				continue
			}
			seen[op.OperationID] = true
			if meta.Audience != cliAudienceBrowser && meta.Name == "" {
				problems = append(problems, fmt.Sprintf("%s: CLI-visible operation needs x-hive-name", op.OperationID))
			}
			if meta.Audience == cliAudienceBrowser && meta.Name != "" {
				problems = append(problems, fmt.Sprintf("%s: browser-only operation must not expose a CLI name", op.OperationID))
			}
			if meta.Audience == cliAudienceBrowser {
				if problem := validateCLIReason(meta.Reason); problem != "" {
					problems = append(problems, fmt.Sprintf("%s: %s (add `// hive-cli:ignore: <reason>`; default is to expose the CLI)", op.OperationID, problem))
				}
			} else if meta.Reason != "" {
				problems = append(problems, fmt.Sprintf("%s: x-hive-reason is only valid for browser-only operations", op.OperationID))
			}
			if op.Extensions == nil {
				op.Extensions = make(map[string]any, 4)
			}
			op.Extensions["x-hive-audience"] = meta.Audience
			op.Extensions["x-hive-destructive"] = meta.Destructive
			if meta.Name != "" {
				op.Extensions["x-hive-name"] = meta.Name
			}
			if meta.Reason != "" {
				op.Extensions["x-hive-reason"] = meta.Reason
			}
		}
	}
	for id := range cliOperations {
		if !seen[id] {
			problems = append(problems, fmt.Sprintf("CLI metadata references unknown operation %s", id))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("CLI metadata drift:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}
