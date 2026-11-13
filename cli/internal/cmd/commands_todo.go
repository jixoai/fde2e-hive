package cmd

// Command coverage backlog. Implemented in this slice:
//
//	endpoints list|get|create|update|revoke|release|rotate-token|credentials|bandwidth|options
//	accounts  list|set-status|capabilities|grant|revoke-capability|set-capabilities
//	invites   list|create|revoke
//	tokens    list|create|revoke
//	settings  get|set
//	audit     list
//	auth      login|logout|whoami
//	bugsink   projects|issues|issue|events|event|history
//	          resolve|resolve-next|resolve-latest|mute|unmute|comment|batch|setup
//	skills    catalog|show|content|files|download|inbox|activity|network
//
// Still planned (blocked on OpenAPI routes or later slices; do not invent
// endpoints client-side):
//
//	accounts create           POST   /api/admin/accounts (内部开号；一次性初始密码)
//	accounts reset-password   POST   /api/admin/accounts/{id}/reset-initial-password
//	subaccounts list          GET    /api/accounts/sub
//	subaccounts create        POST   /api/accounts/sub
//	capabilities catalog      GET    /api/capabilities/catalog
//	overview get              GET    /api/overview
//	webrtc ice                GET    /api/webrtc/ice
//	webrtc usage              GET    /api/webrtc/usage
//	auth token (PAT 转发)     —      见 design §1
//	bugsink mute-for|mute-until —     单条命令只暴露 mute --period；其它周期/音量阈值走 `hive api`
//	skills publish|deprecate|revoke — 治理写操作未开放（BFF 只读）
//
// Known API gaps recorded by the endpoints/admin slice:
//
//   - No batch invite creation (InvitesCreateInputBody has no count/ttl);
//     `invites create --count` loops over the single-create operation.
//   - No generic account status endpoint; `accounts set-status` maps
//     active→POST unban / suspended→POST ban.
//   - No account detail route (`GET /api/admin/accounts/{id}`); use
//     `accounts list --search` or `accounts capabilities <id>`.
//
// Known gaps recorded by the app integration slice (hive-app-integrations):
//
//   - Bugsink BFF has no project create/patch/delete and no team/member/token
//     management; the CLI therefore only reads and triages issues.
//   - Skills governance is read-only: publish/deprecate/revoke and key/policy
//     management stay out of the CLI until the upstream truth is settled.
//   - Bugsink lists have no total (upstream cursor only), so the CLI prints the
//     next cursor on stderr instead of a total row.
//   - mute period units (day/week/month) are passed through to upstream and are
//     not validated by the BFF; unusual values fail upstream, not client-side.
//
// Dangerous commands must use the confirmation gate (`--yes`, non-TTY refusal,
// TTY prompt) before they are added here (design §4).
