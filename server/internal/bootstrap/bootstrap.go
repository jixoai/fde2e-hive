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
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/oidc"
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
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status,
		                      must_change_password, initial_password_expires_at,
		                      created_via, created_by)
		VALUES ($1, $2, 'internal', 'human', 'admin', 'active', false, NULL, 'internal', NULL)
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
		var role, realm, actorKind string
		if err := tx.QueryRow(ctx,
			`SELECT id::text, role, realm, actor_kind FROM accounts WHERE username = $1`, username,
		).Scan(&result.AccountID, &role, &realm, &actorKind); err != nil {
			return Result{}, fmt.Errorf("load existing account: %w", err)
		}
		result.Username = username
		if role != "admin" {
			if realm != "internal" || actorKind != "human" {
				return Result{}, fmt.Errorf("bootstrap: account %q must be realm=internal actor_kind=human to be promoted to admin (got realm=%s actor_kind=%s)", username, realm, actorKind)
			}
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

// SyncAdminInput is the administrator identity synced by `hive admin set-password`.
type SyncAdminInput struct {
	Username    string
	Password    string
	DisplayName string // optional; defaults to the username
}

// SyncAdminResult describes what SyncAdmin changed.
type SyncAdminResult struct {
	AccountID          string
	Username           string
	Created            bool
	Promoted           bool
	PasswordReset      bool
	DisplayNameUpdated bool
	SessionsRevoked    int64
	APITokensRevoked   int64
	OIDCTokensRevoked  int64
	Status             string
}

// SyncAdmin creates, promotes or resets the administrator in a single
// transaction. Unlike EnsureAdmin it treats the supplied password as the
// source of truth: when the stored hash does not verify (or no password
// credential exists) the credential is rotated, every live session and
// personal API token is revoked, and an audit fact is written. When the
// password already matches, repeated runs are a no-op (no hash churn).
func SyncAdmin(ctx context.Context, pool *pgxpool.Pool, in SyncAdminInput) (SyncAdminResult, error) {
	var result SyncAdminResult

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
	// milliseconds. The hash is only stored when a rotation is actually needed.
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
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status,
		                      must_change_password, initial_password_expires_at,
		                      created_via, created_by)
		VALUES ($1, $2, 'internal', 'human', 'admin', 'active', false, NULL, 'internal', NULL)
		ON CONFLICT (username) DO NOTHING
		RETURNING id::text`, username, displayName).Scan(&result.AccountID)

	switch {
	case err == nil:
		// New account: store the credential and the audit fact.
		result.Created = true
		result.Status = "active"
		if _, err := tx.Exec(ctx, `
			INSERT INTO credentials (account_id, provider, password_hash)
			VALUES ($1::uuid, 'password', $2)`, result.AccountID, passwordHash); err != nil {
			return SyncAdminResult{}, fmt.Errorf("insert admin credential: %w", err)
		}
		if err := writeAdminAudit(ctx, tx, result.AccountID, "account.bootstrap_admin",
			"创建管理员（admin set-password）", username, "info", map[string]any{
				"source": "admin_set_password",
			}); err != nil {
			return SyncAdminResult{}, err
		}

	case errors.Is(err, pgx.ErrNoRows):
		// Username already exists: lock the row and reconcile role, display name
		// and credential.
		var role, status, currentDisplay, realm, actorKind string
		if err := tx.QueryRow(ctx, `
			SELECT id::text, role, status, display_name, realm, actor_kind
			FROM accounts WHERE username = $1
			FOR UPDATE`, username,
		).Scan(&result.AccountID, &role, &status, &currentDisplay, &realm, &actorKind); err != nil {
			return SyncAdminResult{}, fmt.Errorf("load existing account: %w", err)
		}
		result.Status = status

		if role != "admin" {
			if realm != "internal" || actorKind != "human" {
				return SyncAdminResult{}, fmt.Errorf("bootstrap: account %q must be realm=internal actor_kind=human to be promoted to admin (got realm=%s actor_kind=%s)", username, realm, actorKind)
			}
			if _, err := tx.Exec(ctx,
				`UPDATE accounts SET role = 'admin', updated_at = now() WHERE id = $1::uuid`,
				result.AccountID); err != nil {
				return SyncAdminResult{}, fmt.Errorf("promote account to admin: %w", err)
			}
			result.Promoted = true
			if err := writeAdminAudit(ctx, tx, result.AccountID, "account.bootstrap_promote",
				"将已有账号提升为管理员（admin set-password）", username, "info", map[string]any{
					"source": "admin_set_password",
				}); err != nil {
				return SyncAdminResult{}, err
			}
		}

		if displayName != currentDisplay {
			if _, err := tx.Exec(ctx,
				`UPDATE accounts SET display_name = $2, updated_at = now() WHERE id = $1::uuid`,
				result.AccountID, displayName); err != nil {
				return SyncAdminResult{}, fmt.Errorf("update admin display name: %w", err)
			}
			result.DisplayNameUpdated = true
		}

		var storedHash string
		credErr := tx.QueryRow(ctx, `
			SELECT password_hash FROM credentials
			WHERE account_id = $1::uuid AND provider = 'password'`, result.AccountID).Scan(&storedHash)

		needsReset := false
		switch {
		case credErr == nil:
			ok, verifyErr := auth.VerifyPassword(storedHash, in.Password)
			// A malformed stored hash cannot match any password; treat it as a
			// required rotation instead of failing the deploy.
			needsReset = verifyErr != nil || !ok
		case errors.Is(credErr, pgx.ErrNoRows):
			needsReset = true
		default:
			return SyncAdminResult{}, fmt.Errorf("load admin credential: %w", credErr)
		}

		if needsReset {
			if _, err := tx.Exec(ctx, `
				INSERT INTO credentials (account_id, provider, password_hash, expires_at)
				VALUES ($1::uuid, 'password', $2, NULL)
				ON CONFLICT (account_id, provider) DO UPDATE
				SET password_hash = EXCLUDED.password_hash,
				    expires_at = NULL,
				    updated_at = now()`, result.AccountID, passwordHash); err != nil {
				return SyncAdminResult{}, fmt.Errorf("upsert admin credential: %w", err)
			}
			// The env value is the operator-known credential: leave the forced
			// initial-password flow so the next login is not gated.
			if _, err := tx.Exec(ctx, `
				UPDATE accounts
				SET must_change_password = false,
				    initial_password_expires_at = NULL,
				    updated_at = now()
				WHERE id = $1::uuid`, result.AccountID); err != nil {
				return SyncAdminResult{}, fmt.Errorf("clear initial password flags: %w", err)
			}
			// Credential rotation invalidates every live browser session and
			// every personal access token issued to the account.
			sessionsTag, err := tx.Exec(ctx,
				`DELETE FROM sessions WHERE account_id = $1::uuid`, result.AccountID)
			if err != nil {
				return SyncAdminResult{}, fmt.Errorf("revoke admin sessions: %w", err)
			}
			result.SessionsRevoked = sessionsTag.RowsAffected()
			tokensTag, err := tx.Exec(ctx, `
				UPDATE api_tokens SET revoked_at = now()
				WHERE account_id = $1::uuid AND revoked_at IS NULL`, result.AccountID)
			if err != nil {
				return SyncAdminResult{}, fmt.Errorf("revoke admin API tokens: %w", err)
			}
			result.APITokensRevoked = tokensTag.RowsAffected()
			// OIDC access/refresh tokens are credentials issued under the old
			// password; revoke them in the same transaction.
			result.OIDCTokensRevoked, err = oidc.RevokeAccountTokens(ctx, sqlcgen.New(tx), result.AccountID, "password_reset")
			if err != nil {
				return SyncAdminResult{}, fmt.Errorf("revoke admin OIDC tokens: %w", err)
			}
			// Pending email OTPs are credentials too.
			if _, err := tx.Exec(ctx, `
				UPDATE email_login_codes
				SET consumed_at = now()
				WHERE consumed_at IS NULL
				  AND (
				    account_id = $1::uuid
				    OR (account_id IS NULL AND address IN (
				      SELECT address FROM account_emails WHERE account_id = $1::uuid
				    ))
				  )`, result.AccountID); err != nil {
				return SyncAdminResult{}, fmt.Errorf("invalidate admin email codes: %w", err)
			}
			result.PasswordReset = true

			if err := writeAdminAudit(ctx, tx, result.AccountID, "password.reset",
				"重置管理员密码（admin set-password）", username, "warning", map[string]any{
					"source":             "admin_set_password",
					"revokedSessions":    result.SessionsRevoked,
					"revokedApiTokens":   result.APITokensRevoked,
					"revokedOidcTokens":  result.OIDCTokensRevoked,
					"displayNameUpdated": result.DisplayNameUpdated,
				}); err != nil {
				return SyncAdminResult{}, err
			}
		} else if result.DisplayNameUpdated {
			if err := writeAdminAudit(ctx, tx, result.AccountID, "account.admin_sync",
				"同步管理员资料（admin set-password）", username, "info", map[string]any{
					"source": "admin_set_password",
				}); err != nil {
				return SyncAdminResult{}, err
			}
		}

	default:
		return SyncAdminResult{}, fmt.Errorf("insert admin account: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return SyncAdminResult{}, fmt.Errorf("commit admin sync transaction: %w", err)
	}
	result.Username = username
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

// writeAdminAudit appends an admin sync/reset audit event inside the caller's
// transaction. meta must never contain a password or credential hash.
func writeAdminAudit(ctx context.Context, tx pgx.Tx, accountID, eventType, summary, username, severity string, meta map[string]any) error {
	payload := make(map[string]any, len(meta)+2)
	for k, v := range meta {
		payload[k] = v
	}
	payload["username"] = username
	payload["role"] = "admin"
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode admin audit meta: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (account_id, actor_name, event_type, target_kind,
		                          target_id, summary, severity, meta)
		VALUES ($1::uuid, 'admin-cli', $2, 'account', $1, $3, $4, $5::jsonb)`,
		accountID, eventType, summary, severity, string(raw)); err != nil {
		return fmt.Errorf("write admin audit event: %w", err)
	}
	return nil
}
