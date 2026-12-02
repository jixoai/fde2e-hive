package httpapi

import (
	"fmt"
	"sort"
	"strings"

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
}

const (
	cliAudiencePublic  = "public"
	cliAudienceUser    = "user"
	cliAudienceAdmin   = "admin"
	cliAudienceBrowser = "browser"
)

// cliOperations maps operationId → CLI projection. Browser-only operations
// carry an empty name on purpose.
var cliOperations = map[string]cliOperation{
	// health
	"healthz": {Name: "hive health", Audience: cliAudiencePublic},
	"readyz":  {Name: "hive health", Audience: cliAudiencePublic},

	// auth (browser-session surface is intentionally CLI-excluded)
	"auth-me":                    {Name: "hive auth whoami", Audience: cliAudienceUser},
	"auth-login":                 {Audience: cliAudienceBrowser},
	"auth-logout":                {Name: "hive auth logout", Audience: cliAudienceUser},
	"auth-password-change":       {Audience: cliAudienceBrowser},
	"auth-register-invite":       {Audience: cliAudienceBrowser},
	"auth-register-open":         {Audience: cliAudienceBrowser},
	"auth-registration-policy":   {Audience: cliAudienceBrowser},
	"auth-username-availability": {Audience: cliAudienceBrowser},
	"auth-email-start":           {Audience: cliAudienceBrowser},
	"auth-email-verify":          {Audience: cliAudienceBrowser},
	"auth-password-email-start":  {Audience: cliAudienceBrowser},
	"auth-password-email-verify": {Audience: cliAudienceBrowser},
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

	// sub accounts
	"sub-accounts-list":  {Name: "hive subaccounts list", Audience: cliAudienceUser},
	"sub-account-create": {Name: "hive subaccounts create", Audience: cliAudienceUser, Destructive: true},

	// invites / settings (admin console)
	"security-admin-invites-list":      {Name: "hive invites list", Audience: cliAudienceAdmin},
	"security-admin-invites-create":    {Name: "hive invites create", Audience: cliAudienceAdmin},
	"security-admin-invites-revoke":    {Name: "hive invites revoke", Audience: cliAudienceAdmin, Destructive: true},
	"security-admin-settings-auth-get": {Name: "hive settings get", Audience: cliAudienceAdmin},
	"security-admin-settings-auth-put": {Name: "hive settings set", Audience: cliAudienceAdmin},

	// audit / personal tokens
	"security-audit-list":    {Name: "hive audit list", Audience: cliAudienceUser},
	"security-tokens-list":   {Name: "hive tokens list", Audience: cliAudienceUser},
	"security-tokens-create": {Name: "hive tokens create", Audience: cliAudienceUser},
	"security-tokens-revoke": {Name: "hive tokens revoke", Audience: cliAudienceUser, Destructive: true},

	// endpoints
	"endpoints-list":             {Name: "hive endpoints list", Audience: cliAudienceUser},
	"endpoints-options":          {Name: "hive endpoints options", Audience: cliAudienceUser},
	"endpoints-bandwidth-get":    {Name: "hive endpoints bandwidth", Audience: cliAudienceUser},
	"endpoints-bandwidth-update": {Name: "hive endpoints set-turn", Audience: cliAudienceUser, Destructive: true},
	"endpoints-get":              {Name: "hive endpoints get", Audience: cliAudienceUser},
	"endpoints-create":           {Name: "hive endpoints create", Audience: cliAudienceUser, Destructive: true},
	"endpoints-update":           {Name: "hive endpoints update", Audience: cliAudienceUser, Destructive: true},
	"endpoints-credentials":      {Name: "hive endpoints credentials", Audience: cliAudienceUser},
	"endpoints-revoke":           {Name: "hive endpoints revoke", Audience: cliAudienceUser, Destructive: true},
	"endpoints-release":          {Name: "hive endpoints release", Audience: cliAudienceUser, Destructive: true},
	"endpoints-rotate-token":     {Name: "hive endpoints rotate-token", Audience: cliAudienceUser, Destructive: true},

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

	// mail (console-first; CLI projection intentionally deferred)
	"mail-me-get":                    {Audience: cliAudienceBrowser},
	"mail-me-password-reset":         {Audience: cliAudienceBrowser},
	"admin-mailboxes-list":           {Audience: cliAudienceBrowser},
	"admin-mailboxes-create":         {Audience: cliAudienceBrowser},
	"admin-mailboxes-get":            {Audience: cliAudienceBrowser},
	"admin-mailboxes-update":         {Audience: cliAudienceBrowser},
	"admin-mailboxes-delete":         {Audience: cliAudienceBrowser},
	"admin-mailboxes-password-reset": {Audience: cliAudienceBrowser},
	"admin-mail-aliases-list":        {Audience: cliAudienceBrowser},
	"admin-mail-aliases-create":      {Audience: cliAudienceBrowser},
	"admin-mail-aliases-delete":      {Audience: cliAudienceBrowser},
	"admin-mail-reconcile":           {Audience: cliAudienceBrowser},
	"admin-mail-health":              {Audience: cliAudienceBrowser},
	"admin-mail-jobs-retry":          {Audience: cliAudienceBrowser},

	// webmail (browser-only: the browser session is the sole account authority)
	"webmail-session-get":        {Audience: cliAudienceBrowser},
	"webmail-mailboxes-list":     {Audience: cliAudienceBrowser},
	"webmail-emails-list":        {Audience: cliAudienceBrowser},
	"webmail-email-get":          {Audience: cliAudienceBrowser},
	"webmail-email-keywords":     {Audience: cliAudienceBrowser},
	"webmail-email-move":         {Audience: cliAudienceBrowser},
	"webmail-send":               {Audience: cliAudienceBrowser},
	"webmail-attachments-upload": {Audience: cliAudienceBrowser},
	"webmail-attachment-get":     {Audience: cliAudienceBrowser},
	"webmail-events":             {Audience: cliAudienceBrowser},
	"webmail-identities-list":    {Audience: cliAudienceBrowser},
}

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
			if op.Extensions == nil {
				op.Extensions = make(map[string]any, 3)
			}
			op.Extensions["x-hive-audience"] = meta.Audience
			op.Extensions["x-hive-destructive"] = meta.Destructive
			if meta.Name != "" {
				op.Extensions["x-hive-name"] = meta.Name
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
