package cmd

// Command coverage backlog. Implemented in this slice:
//
//	endpoints list|get|create|update|revoke|release|rotate-token|credentials|bandwidth|options
//	accounts  list|set-status|capabilities|grant|revoke-capability|set-capabilities
//	invite-registrations list|create|revoke
//	tokens    list|create|revoke
//	settings  get|set
//	audit     list
//	auth      login|logout|whoami
//	bugsink   projects|issues|issue|events|event|history
//	          resolve|resolve-next|resolve-latest|mute|unmute|comment|batch|setup
//	skills    catalog|show|content|files|download|inbox|activity|network
//
// Phase 2 (2026-11-14) added the management surface below; the operation set is
// now 58/65 with the browser-session-only endpoints intentionally excluded:
//
//	accounts create           POST   /api/admin/accounts (一次性初始密码)
//	accounts reset-password   POST   /api/admin/accounts/{id}/reset-initial-password
//	subaccounts list|create   GET/POST /api/accounts/sub
//	capabilities catalog      GET    /api/capabilities/catalog
//	overview                  GET    /api/overview
//	webrtc ice|usage|revoke   GET/POST /api/webrtc/*
//	health                    GET    /healthz (+ /v1/healthz)
//
// Deliberately not exposed (browser-session only; the server rejects tokens):
//
//	auth login|logout|password, register/*, registration-policy,
//	username-available — use the web console; `hive auth login` covers the CLI
//	grant flow via POST /api/cli/token.
//
// Still blocked on server-side work (do not invent endpoints client-side):
//
//	bugsink mute-for|mute-until — 单条命令只暴露 mute --period；其它周期/音量阈值走 `hive api`
//	skills publish|deprecate|revoke — 治理写操作未开放（BFF 只读）
//
// Known API gaps recorded by the endpoints/admin slice:
//
//   - No batch invite registration creation (InviteRegistrationsCreateInputBody has no count/ttl);
//     `invite-registrations create --count` loops over the single-create operation.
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
