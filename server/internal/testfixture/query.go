package testfixture

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

// RunAccountDetail is one non-secret account view of a run (GET detail).
type RunAccountDetail struct {
	Key         string `json:"key"`
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Realm       string `json:"realm"`
	ActorKind   string `json:"actorKind"`
	Role        string `json:"role"`
}

// RunTokenDetail is one non-secret token view of a run: only the display
// prefix, never plaintext or hash.
type RunTokenDetail struct {
	Label      string `json:"label"`
	ID         string `json:"id"`
	Prefix     string `json:"prefix"`
	AccountKey string `json:"accountKey"`
	Kind       string `json:"kind"`
}

// RunDetail is GET /api/admin/test-fixtures/runs/{id}: run ledger + non-secret
// metadata (never passwords or token plaintexts).
type RunDetail struct {
	Run
	Accounts    []RunAccountDetail `json:"accounts"`
	Tokens      []RunTokenDetail   `json:"tokens"`
	Mailboxes   []RunMailboxDetail `json:"mailboxes"`
	Attachments []RunMetaAttach    `json:"attachments"`
}

// RunMailboxDetail is one mailbox metadata row (address/status never secret).
type RunMailboxDetail struct {
	Label      string `json:"label"`
	ID         string `json:"id"`
	AccountKey string `json:"accountKey"`
	Address    string `json:"address"`
}

// RunMetaAttach is one attachment metadata row.
type RunMetaAttach struct {
	Label     string `json:"label,omitempty"`
	ID        string `json:"id"`
	AgentKey  string `json:"agentKey"`
	MentorKey string `json:"mentorKey"`
}

// RunSummary is one row of GET /api/admin/test-fixtures/runs.
type RunSummary struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	State        string     `json:"state"`
	AccountCount int        `json:"accountCount"`
	AutoCleanup  bool       `json:"autoCleanup"`
	CreatedAt    time.Time  `json:"createdAt"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	CleanedAt    *time.Time `json:"cleanedAt,omitempty"`
	Error        string     `json:"error,omitempty"`
}

// ListRuns returns the latest runs (newest first, at most limit).
func ListRuns(ctx context.Context, pool *pgxpool.Pool, limit int) ([]RunSummary, *apierr.Error) {
	if pool == nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "数据库未配置")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := pool.Query(ctx, `
		SELECT r.id::text, r.name, r.state, r.auto_cleanup, r.created_at, r.expires_at, r.cleaned_at, r.error,
		       (SELECT count(*) FROM test_fixture_accounts fa WHERE fa.run_id = r.id)::int AS account_count
		FROM test_fixture_runs r
		ORDER BY r.created_at DESC, r.id DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	items := make([]RunSummary, 0, 16)
	for rows.Next() {
		var item RunSummary
		if scanErr := rows.Scan(&item.ID, &item.Name, &item.State, &item.AutoCleanup, &item.CreatedAt, &item.ExpiresAt, &item.CleanedAt, &item.Error, &item.AccountCount); scanErr != nil {
			return nil, databaseError(scanErr)
		}
		items = append(items, item)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, databaseError(rowsErr)
	}
	return items, nil
}

// GetRun returns the non-secret detail of one run (404 when missing).
func GetRun(ctx context.Context, pool *pgxpool.Pool, runID string) (*RunDetail, *apierr.Error) {
	if pool == nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "数据库未配置")
	}
	if !uuidLike(runID) {
		return nil, runNotFound()
	}
	var detail RunDetail
	var metaRaw json.RawMessage
	err := pool.QueryRow(ctx, `
		SELECT id::text, name, state, auto_cleanup, created_at, expires_at, cleaned_at, error, meta
		FROM test_fixture_runs WHERE id = $1::uuid`, runID).
		Scan(&detail.ID, &detail.Name, &detail.State, &detail.AutoCleanup, &detail.CreatedAt, &detail.ExpiresAt, &detail.CleanedAt, &detail.Error, &metaRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, runNotFound()
	}
	if err != nil {
		return nil, databaseError(err)
	}
	meta := parseRunMeta(metaRaw)
	detail.Accounts = make([]RunAccountDetail, 0, len(meta.Accounts))
	for _, acc := range meta.Accounts {
		detail.Accounts = append(detail.Accounts, RunAccountDetail{
			Key: acc.Key, ID: acc.ID, Username: acc.Username, DisplayName: acc.DisplayName,
			Realm: acc.Realm, ActorKind: acc.ActorKind, Role: acc.Role,
		})
	}
	detail.Tokens = make([]RunTokenDetail, 0, len(meta.Tokens))
	for _, tok := range meta.Tokens {
		detail.Tokens = append(detail.Tokens, RunTokenDetail{
			Label: tok.Label, ID: tok.ID, Prefix: tok.Prefix, AccountKey: tok.AccountKey, Kind: tok.Kind,
		})
	}
	detail.Mailboxes = make([]RunMailboxDetail, 0, len(meta.Mailboxes))
	for _, box := range meta.Mailboxes {
		detail.Mailboxes = append(detail.Mailboxes, RunMailboxDetail{
			Label: box.Key, ID: box.ID, AccountKey: box.AccountKey, Address: box.Address,
		})
	}
	detail.Attachments = make([]RunMetaAttach, 0, len(meta.Attachments))
	for _, att := range meta.Attachments {
		detail.Attachments = append(detail.Attachments, RunMetaAttach{
			Label: att.Label, ID: att.ID, AgentKey: att.AgentKey, MentorKey: att.MentorKey,
		})
	}
	return &detail, nil
}

func runNotFound() *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "夹具运行不存在").
		WithHint("run 可能从未创建，或已被清理后 id 不再存在")
}
