package testfixture

import (
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

// ApplyError is the typed failure returned by Apply: an *apierr.Error alias so
// the HTTP layer can return it unchanged. Apply failures never commit the run.
type ApplyError = apierr.Error

// Run states persisted in test_fixture_runs.state.
const (
	StateActive   = "active"
	StateCleaning = "cleaning"
	StateCleaned  = "cleaned"
	StateFailed   = "failed"
)

// Audit event types written by the fixture harness.
const (
	AuditRunCreate      = "test_fixture.run.create"
	AuditRunCleanup     = "test_fixture.run.cleanup"
	AuditRunCleanupFail = "test_fixture.run.cleanup.fail"
)

// Run is the persisted ledger row returned by Apply and the HTTP API.
type Run struct {
	ID          string     `json:"id" doc:"夹具运行 id（uuid）"`
	Name        string     `json:"name" doc:"夹具运行名称"`
	State       string     `json:"state" enum:"active,cleaning,cleaned,failed" doc:"运行状态"`
	AutoCleanup bool       `json:"autoCleanup" doc:"是否由 TTL janitor 自动清理"`
	CreatedAt   time.Time  `json:"createdAt" doc:"创建时间"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty" doc:"自动清理到期时间（null＝无到期）"`
	CleanedAt   *time.Time `json:"cleanedAt,omitempty" doc:"清理完成时间"`
	Error       string     `json:"error,omitempty" doc:"最近一次清理失败原因"`
}

// AccountHandle is one generated account. Password is the one-time plaintext
// returned only by Apply/HTTP create; it is never persisted or logged.
type AccountHandle struct {
	Key         string `json:"key" doc:"场景内的账号 key"`
	ID          string `json:"id" doc:"账号 id"`
	Username    string `json:"username" doc:"用户名"`
	DisplayName string `json:"displayName" doc:"展示名"`
	Realm       string `json:"realm" enum:"internal,external" doc:"账号 realm"`
	ActorKind   string `json:"actorKind" enum:"human,agent" doc:"主体类型"`
	Role        string `json:"role" enum:"user,admin" doc:"角色"`
	Status      string `json:"status" enum:"active,banned" doc:"状态"`
	Password    string `json:"password,omitempty" doc:"一次性初始密码明文（仅创建响应出现一次）"`
}

// TokenHandle is one issued API token (personal or attachment). Plaintext is
// returned once; Prefix/ID are non-secret metadata.
type TokenHandle struct {
	Label      string     `json:"label,omitempty" doc:"令牌句柄 label"`
	Plaintext  string     `json:"plaintext" doc:"一次性令牌明文（仅创建响应出现一次）"`
	Prefix     string     `json:"prefix" doc:"可辨识前缀（非凭据）"`
	ID         string     `json:"id" doc:"令牌 id"`
	AccountKey string     `json:"accountKey" doc:"属主账号 key（挂靠令牌为 AI 员工 key）"`
	Kind       string     `json:"kind" enum:"api,attachment" doc:"令牌类型"`
	Scopes     []string   `json:"scopes,omitempty" doc:"令牌作用域"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty" doc:"过期时间"`
}

// AttachmentHandle is one agent_attachments row plus its attachment token.
type AttachmentHandle struct {
	Label     string       `json:"label,omitempty" doc:"挂靠句柄 label"`
	ID        string       `json:"id" doc:"挂靠 id"`
	AgentKey  string       `json:"agentKey" doc:"AI 员工账号 key"`
	MentorKey string       `json:"mentorKey" doc:"受托方账号 key"`
	ExpiresAt *time.Time   `json:"expiresAt,omitempty" doc:"到期时间"`
	Token     *TokenHandle `json:"token,omitempty" doc:"挂靠令牌（签发后出现）"`
}

// MailboxHandle is one mailboxes row created by the run (pending until the
// mail reconciler provisions it).
type MailboxHandle struct {
	Label      string `json:"label,omitempty" doc:"邮箱句柄 label"`
	ID         string `json:"id" doc:"邮箱 id"`
	AccountKey string `json:"accountKey" doc:"属主账号 key"`
	Address    string `json:"address" doc:"邮箱地址"`
	Status     string `json:"status" doc:"邮箱状态"`
}

// Handles is the one-time secret-bearing response of Apply. Persisted run
// metadata keeps only the non-secret subset (keys, ids, usernames, prefixes).
type Handles struct {
	Accounts    map[string]AccountHandle    `json:"accounts"`
	Tokens      map[string]TokenHandle      `json:"tokens"`
	Attachments map[string]AttachmentHandle `json:"attachments"`
	Mailboxes   map[string]MailboxHandle    `json:"mailboxes"`
}

// CleanupResult summarises one cleanup call.
type CleanupResult struct {
	RunID            string `json:"runId"`
	State            string `json:"state" enum:"active,cleaning,cleaned,failed"`
	AccountsDeleted  int    `json:"accountsDeleted"`
	MailboxesDeleted int    `json:"mailboxesDeleted"`
	AuditRowsRemoved int    `json:"auditRowsRemoved"`
}

// ExpiredResult summarises one CleanupExpired sweep.
type ExpiredResult struct {
	Scanned int      `json:"scanned"`
	Cleaned int      `json:"cleaned"`
	Failed  int      `json:"failed"`
	Errors  []string `json:"errors,omitempty"`
}

// runMeta is the non-secret metadata persisted in test_fixture_runs.meta. It
// never contains passwords, token plaintexts or token hashes.
type runMeta struct {
	Accounts    []runMetaAccount    `json:"accounts,omitempty"`
	Mailboxes   []runMetaMailbox    `json:"mailboxes,omitempty"`
	Tokens      []runMetaToken      `json:"tokens,omitempty"`
	Attachments []runMetaAttachment `json:"attachments,omitempty"`
	// CleaningSince marks when an in-flight cleanup claimed the run (stale
	// cleaning recovery); Cleanup stores the final counts for idempotent
	// re-reads.
	CleaningSince *time.Time    `json:"cleaningSince,omitempty"`
	Cleanup       *runMetaClean `json:"cleanup,omitempty"`
	// Retryable marks a 'failed' run whose failure is transient (mail engine
	// not drained / mail service disabled / reconcile timeout) and therefore
	// safe for the TTL janitor to retry automatically. Terminal failures
	// (e.g. FK RESTRICT references) leave it false: the janitor never retries
	// them; only an explicit DELETE (after the operator clears the reference)
	// does.
	Retryable bool `json:"retryable,omitempty"`
	// Terminal marks a terminal (non-retryable) failure.
	Terminal bool `json:"terminal,omitempty"`
	// LastAttemptAt / Attempts record cleanup attempts for observability and
	// to guarantee one cleanup.fail audit per run.
	LastAttemptAt *time.Time `json:"lastAttemptAt,omitempty"`
	Attempts      int        `json:"attempts,omitempty"`
}

type runMetaAccount struct {
	Key         string `json:"key"`
	ID          string `json:"id"`
	Username    string `json:"username"`
	Realm       string `json:"realm"`
	ActorKind   string `json:"actorKind"`
	Role        string `json:"role"`
	DisplayName string `json:"displayName"`
}

type runMetaMailbox struct {
	Key        string `json:"key"`
	ID         string `json:"id"`
	AccountKey string `json:"accountKey"`
	Address    string `json:"address"`
}

type runMetaToken struct {
	Label      string `json:"label"`
	ID         string `json:"id"`
	Prefix     string `json:"prefix"`
	AccountKey string `json:"accountKey"`
	Kind       string `json:"kind"`
}

type runMetaAttachment struct {
	Label     string `json:"label,omitempty"`
	ID        string `json:"id"`
	AgentKey  string `json:"agentKey"`
	MentorKey string `json:"mentorKey"`
}

type runMetaClean struct {
	AccountsDeleted  int `json:"accountsDeleted"`
	MailboxesDeleted int `json:"mailboxesDeleted"`
	AuditRowsRemoved int `json:"auditRowsRemoved"`
}
