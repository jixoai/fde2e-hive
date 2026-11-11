// Package bootstrap creates the first administrator account.
//
// Semantics are inherited from apps/api/src/cli/bootstrap-admin.ts:
//   - one-shot input via ADMIN_USERNAME / ADMIN_PASSWORD / ADMIN_DISPLAY_NAME;
//   - idempotent: an existing admin is a no-op, an existing non-admin account is
//     promoted to admin (its password is never rewritten);
//   - a new account is created with role=admin, created_via=internal,
//     mustChangePassword=false and no credential expiry;
//   - the credential is an argon2id PHC hash; the plaintext is never logged.
package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/auth"
)

// AdminInput is the requested administrator identity.
type AdminInput struct {
	Username    string
	Password    string
	DisplayName string // optional; defaults to the username
}

// Result describes what EnsureAdmin did.
type Result struct {
	AccountID string
	Username  string
	// Created is true when a new account row was inserted.
	Created bool
	// Promoted is true when an existing non-admin account was promoted.
	Promoted bool
}

// EnsureAdmin creates or promotes the administrator in a single transaction.
// The audit event is written in the same transaction, so a failed audit write
// fails the whole bootstrap (fail-closed).
func EnsureAdmin(ctx context.Context, pool *pgxpool.Pool, in AdminInput) (Result, error) {
	var result Result

	username, err := auth.ValidateUsername(in.Username)
	if err != nil {
		return result, err
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		displayName = username
	}
	if err := validateDisplayName(displayName); err != nil {
		return result, err
	}
	if err := auth.ValidatePasswordPolicy(in.Password); err != nil {
		return result, err
	}

	// Hash before opening the transaction: argon2id spends ~19 MiB and tens of
	// milliseconds, which must not hold a database connection.
	passwordHash, err := auth.HashPassword(in.Password)
	if err != nil {
		return result, fmt.Errorf("hash admin password: %w", err)
	}

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return result, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	err = tx.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, kind, role, status,
		                      must_change_password, initial_password_expires_at,
		                      created_via, created_by)
		VALUES ($1, $2, 'personal', 'admin', 'active', false, NULL, 'internal', NULL)
		ON CONFLICT (username) DO NOTHING
		RETURNING id::text`, username, displayName).Scan(&result.AccountID)

	switch {
	case err == nil:
		// New account: store the credential and the audit fact.
		result.Created = true
		result.Username = username
		if _, err := tx.Exec(ctx, `
			INSERT INTO credentials (account_id, provider, password_hash)
			VALUES ($1::uuid, 'password', $2)`, result.AccountID, passwordHash); err != nil {
			return Result{}, fmt.Errorf("insert admin credential: %w", err)
		}
		if err := writeAudit(ctx, tx, result.AccountID, "account.bootstrap_admin",
			"创建首个管理员（bootstrap）", username); err != nil {
			return Result{}, err
		}

	case errors.Is(err, pgx.ErrNoRows):
		// Username already exists (idempotent rerun or a pre-existing account).
		var role string
		if err := tx.QueryRow(ctx,
			`SELECT id::text, role FROM accounts WHERE username = $1`, username,
		).Scan(&result.AccountID, &role); err != nil {
			return Result{}, fmt.Errorf("load existing account: %w", err)
		}
		result.Username = username
		if role != "admin" {
			if _, err := tx.Exec(ctx,
				`UPDATE accounts SET role = 'admin', updated_at = now() WHERE id = $1::uuid`,
				result.AccountID); err != nil {
				return Result{}, fmt.Errorf("promote account to admin: %w", err)
			}
			result.Promoted = true
			if err := writeAudit(ctx, tx, result.AccountID, "account.bootstrap_promote",
				"将已有账号提升为管理员（bootstrap）", username); err != nil {
				return Result{}, err
			}
		}

	default:
		return Result{}, fmt.Errorf("insert admin account: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("commit bootstrap transaction: %w", err)
	}
	return result, nil
}

func validateDisplayName(name string) error {
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return fmt.Errorf("bootstrap: display name must be 1-64 characters, got %d", n)
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("bootstrap: display name must not contain control characters")
	}
	return nil
}

// writeAudit appends the bootstrap audit event inside the caller's transaction.
func writeAudit(ctx context.Context, tx pgx.Tx, accountID, eventType, summary, actorName string) error {
	meta, err := json.Marshal(map[string]string{
		"username": actorName,
		"role":     "admin",
	})
	if err != nil {
		return fmt.Errorf("encode audit meta: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (account_id, actor_name, event_type, target_kind,
		                          target_id, summary, severity, meta)
		VALUES ($1::uuid, 'bootstrap', $2, 'account', $1, $3, 'info', $4::jsonb)`,
		accountID, eventType, summary, string(meta)); err != nil {
		return fmt.Errorf("write bootstrap audit event: %w", err)
	}
	return nil
}
