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
	reasonAuthBrowser    = "浏览器安全面：登录/注册/改密/邮箱验证码必须由用户在网页交互完成，CLI 不得代持网页登录态"
	reasonMailBrowser    = "邮件控制台当前仅开放网页会话；CLI 邮件命令列入 L5 对等阶段，需先设计参数与权限边界"
	reasonWebmailBrowser = "Webmail 仅接受浏览器会话与 CSRF 防护；CLI token 等价授权尚未实现，L5 对等阶段再暴露"
	reasonWebmailSSE     = "SSE 是浏览器实时通道，CLI 无长期连接交互；邮件状态改用列表命令轮询，L5 再评估事件命令"
	reasonOAuthConsent   = "OAuth 授权同意是用户本人在浏览器中的安全决定，机器凭据不得代签用户授权"
	// Email identity administration is part of the same console surface as the
	// mail control plane: the CLI commands and their argument/权限边界 are
	// designed in the L5 parity phase, together with mailbox administration.
	reasonAccountEmailBrowser = "账号邮箱身份是管理员控制台面：写操作直接改变登录标识，CLI 命令与权限边界随邮件控制台 L5 对等阶段统一设计"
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
	"security-cli-token":         {Name: "hive auth login", Audience: cliAudiencePublic},

	// overview / capabilities catalog
	"overview-get":           {Name: "hive overview", Audience: cliAudienceUser},
	"capability-catalog-get": {Name: "hive capabilities catalog", Audience: cliAudienceUser},

	// accounts (admin)
	"admin-accounts-list":                  {Name: "hive accounts list", Audience: cliAudienceAdmin},
	"admin-accounts-create":                {Name: "hive accounts create", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-ban":                    {Name: "hive accounts set-status", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-unban":                  {Name: "hive accounts set-status", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-reset-initial-password": {Name: "hive accounts reset-password", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-capabilities-get":       {Name: "hive accounts capabilities", Audience: cliAudienceAdmin},
	"admin-account-capability-grant":       {Name: "hive accounts grant", Audience: cliAudienceAdmin},
	"admin-account-capabilities-put":       {Name: "hive accounts set-capabilities", Audience: cliAudienceAdmin, Destructive: true},
	"admin-account-capability-revoke":      {Name: "hive accounts revoke-capability", Audience: cliAudienceAdmin, Destructive: true},

	// account email identities (admin console; CLI parity deferred with mail)
	"admin-account-emails-list":  browser(reasonAccountEmailBrowser),
	"admin-account-email-add":    browser(reasonAccountEmailBrowser),
	"admin-account-email-update": browser(reasonAccountEmailBrowser),

	// sub accounts
	"sub-accounts-list":  {Name: "hive subaccounts list", Audience: cliAudienceUser},
	"sub-account-create": {Name: "hive subaccounts create", Audience: cliAudienceUser, Destructive: true},

	// invite registrations / settings (admin console)
	"security-admin-invite-registrations-list":   {Name: "hive invite-registrations list", Audience: cliAudienceAdmin},
	"security-admin-invite-registrations-create": {Name: "hive invite-registrations create", Audience: cliAudienceAdmin},
	"security-admin-invite-registrations-revoke": {Name: "hive invite-registrations revoke", Audience: cliAudienceAdmin, Destructive: true},
	"security-admin-settings-auth-get":           {Name: "hive settings get", Audience: cliAudienceAdmin},
	"security-admin-settings-auth-put":           {Name: "hive settings set", Audience: cliAudienceAdmin},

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

	// mail (console-first; CLI projection intentionally deferred)
	"mail-me-get":                    browser(reasonMailBrowser),
	"mail-me-password-reset":         browser(reasonMailBrowser),
	"admin-mailboxes-list":           browser(reasonMailBrowser),
	"admin-mailboxes-create":         browser(reasonMailBrowser),
	"admin-mailboxes-get":            browser(reasonMailBrowser),
	"admin-mailboxes-update":         browser(reasonMailBrowser),
	"admin-mailboxes-delete":         browser(reasonMailBrowser),
	"admin-mailboxes-password-reset": browser(reasonMailBrowser),
	"admin-mail-aliases-list":        browser(reasonMailBrowser),
	"admin-mail-aliases-create":      browser(reasonMailBrowser),
	"admin-mail-aliases-delete":      browser(reasonMailBrowser),
	"admin-mail-reconcile":           browser(reasonMailBrowser),
	"admin-mail-health":              browser(reasonMailBrowser),
	"admin-mail-jobs-retry":          browser(reasonMailBrowser),

	// webmail (browser-only: the browser session is the sole account authority)
	"webmail-session-get":        browser(reasonWebmailBrowser),
	"webmail-mailboxes-list":     browser(reasonWebmailBrowser),
	"webmail-mailbox-create":     browser(reasonWebmailBrowser),
	"webmail-mailbox-rename":     browser(reasonWebmailBrowser),
	"webmail-mailbox-delete":     browser(reasonWebmailBrowser),
	"webmail-email-labels":       browser(reasonWebmailBrowser),
	"webmail-emails-list":        browser(reasonWebmailBrowser),
	"webmail-email-get":          browser(reasonWebmailBrowser),
	"webmail-email-keywords":     browser(reasonWebmailBrowser),
	"webmail-email-move":         browser(reasonWebmailBrowser),
	"webmail-send":               browser(reasonWebmailBrowser),
	"webmail-draft-save":         browser(reasonWebmailBrowser),
	"webmail-draft-delete":       browser(reasonWebmailBrowser),
	"webmail-contacts-list":      browser(reasonWebmailBrowser),
	"webmail-contact-create":     browser(reasonWebmailBrowser),
	"webmail-contact-delete":     browser(reasonWebmailBrowser),
	"webmail-attachments-upload": browser(reasonWebmailBrowser),
	"webmail-attachment-get":     browser(reasonWebmailBrowser),
	"webmail-events":             browser(reasonWebmailSSE),
	"webmail-image-proxy":        browser(reasonWebmailBrowser),
	"webmail-identities-list":    browser(reasonWebmailBrowser),
	"webmail-recipients-list":    browser(reasonWebmailBrowser),
	"webmail-identity-update":    browser(reasonWebmailBrowser),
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
