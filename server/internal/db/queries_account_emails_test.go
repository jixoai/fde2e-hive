package db_test

// Query-level tests for the account email identity administration queries
// (change feat-hive-email-identity, task 3.3): insert uniqueness, the
// one-primary invariant, the last-active guard, the clear-then-set primary
// switch and the address-any-status / mail_addresses occupancy lookups behind
// the management conflict messages.

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func TestAccountEmailAdminQueries(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	ownerID := seedQueryAccount(t, pool, queryTestUsername(suffix, "qa"), "user", "active", "personal", nil)
	otherID := seedQueryAccount(t, pool, queryTestUsername(suffix, "qb"), "user", "active", "personal", nil)

	primaryAddress := queryTestUsername(suffix, "pm") + "@fde2e.com"
	secondaryAddress := queryTestUsername(suffix, "sc") + "@fde2e.com"

	// Insert: the first row of an account may be primary; a second primary
	// trips the partial unique index.
	primaryID, err := q.InsertAccountEmailReturning(ctx, sqlcgen.InsertAccountEmailReturningParams{
		AccountID: ownerID, Address: primaryAddress, Source: "manual", IsPrimary: true,
		VerifiedAt: pgtype.Timestamptz{},
	})
	if err != nil {
		t.Fatalf("insert primary identity: %v", err)
	}
	// Insert: an active address is globally unique (any account).
	if _, err := q.InsertAccountEmailReturning(ctx, sqlcgen.InsertAccountEmailReturningParams{
		AccountID: otherID, Address: primaryAddress, Source: "manual", IsPrimary: true,
		VerifiedAt: pgtype.Timestamptz{},
	}); !isUniqueViolation(err) {
		t.Fatalf("cross-account duplicate error = %v, want unique violation", err)
	}

	secondID, err := q.InsertAccountEmailReturning(ctx, sqlcgen.InsertAccountEmailReturningParams{
		AccountID: ownerID, Address: secondaryAddress, Source: "manual", IsPrimary: false,
		VerifiedAt: pgtype.Timestamptz{},
	})
	if err != nil {
		t.Fatalf("insert second identity: %v", err)
	}
	if _, err := q.InsertAccountEmailReturning(ctx, sqlcgen.InsertAccountEmailReturningParams{
		AccountID: ownerID, Address: secondaryAddress, Source: "manual", IsPrimary: true,
		VerifiedAt: pgtype.Timestamptz{},
	}); !isUniqueViolation(err) {
		t.Fatalf("second primary error = %v, want unique violation", err)
	}

	// Primary switch: clear-then-set leaves exactly one active primary and
	// moves the flag to the requested row.
	if changed, err := q.ClearAccountPrimaryEmails(ctx, ownerID); err != nil || changed != 1 {
		t.Fatalf("clear primaries = (%d, %v), want (1, nil)", changed, err)
	}
	if err := q.SetAccountEmailPrimary(ctx, sqlcgen.SetAccountEmailPrimaryParams{
		ID: secondID, AccountID: ownerID,
	}); err != nil {
		t.Fatalf("set primary: %v", err)
	}
	rows, err := q.ListAccountEmailsAll(ctx, ownerID)
	if err != nil {
		t.Fatalf("ListAccountEmailsAll: %v", err)
	}
	primaries := 0
	for _, row := range rows {
		if row.ID == secondID && !row.IsPrimary {
			t.Errorf("requested primary is not primary: %+v", row)
		}
		if row.ID == primaryID && row.IsPrimary {
			t.Errorf("old primary still primary: %+v", row)
		}
		if row.IsPrimary && row.Status == "active" {
			primaries++
		}
	}
	if primaries != 1 {
		t.Fatalf("active primaries = %d, want 1", primaries)
	}

	// A disabled identity keeps its history row, so the address lookup sees it.
	if changed, err := q.DisableAccountEmailIfNotLast(ctx, sqlcgen.DisableAccountEmailIfNotLastParams{
		ID: primaryID, AccountID: ownerID,
	}); err != nil || changed != 1 {
		t.Fatalf("disable with two active rows = (%d, %v), want (1, nil)", changed, err)
	}
	if status, primaryFlag := accountEmailStatusRow(t, q, primaryID); status != "disabled" || primaryFlag {
		t.Fatalf("disabled row = (%s %v), want disabled non-primary", status, primaryFlag)
	}
	history, err := q.ListAccountEmailsByAddressAnyStatus(ctx, primaryAddress)
	if err != nil {
		t.Fatalf("ListAccountEmailsByAddressAnyStatus: %v", err)
	}
	if len(history) != 1 || history[0].AccountID != ownerID || history[0].Status != "disabled" {
		t.Fatalf("history = %+v, want one disabled row owned by %s", history, ownerID)
	}

	// The last active identity cannot be disabled (zero rows changed, row
	// stays active).
	if changed, err := q.DisableAccountEmailIfNotLast(ctx, sqlcgen.DisableAccountEmailIfNotLastParams{
		ID: secondID, AccountID: ownerID,
	}); err != nil || changed != 0 {
		t.Fatalf("disable last active = (%d, %v), want (0, nil)", changed, err)
	}
	if status, _ := accountEmailStatusRow(t, q, secondID); status != "active" {
		t.Fatalf("last active status = %q, want active", status)
	}

	// Re-enabling a disabled identity restores login; a repeat is a no-op.
	if changed, err := q.ActivateAccountEmail(ctx, sqlcgen.ActivateAccountEmailParams{
		ID: primaryID, AccountID: ownerID,
	}); err != nil || changed != 1 {
		t.Fatalf("activate = (%d, %v), want (1, nil)", changed, err)
	}
	if changed, err := q.ActivateAccountEmail(ctx, sqlcgen.ActivateAccountEmailParams{
		ID: primaryID, AccountID: ownerID,
	}); err != nil || changed != 0 {
		t.Fatalf("re-activate = (%d, %v), want (0, nil)", changed, err)
	}
	// The disabled window freed the address; it is active again now, so a
	// cross-account insert must conflict once more.
	if _, err := q.InsertAccountEmailReturning(ctx, sqlcgen.InsertAccountEmailReturningParams{
		AccountID: otherID, Address: primaryAddress, Source: "manual", IsPrimary: true,
		VerifiedAt: pgtype.Timestamptz{},
	}); !isUniqueViolation(err) {
		t.Fatalf("re-activated address duplicate error = %v, want unique violation", err)
	}

	// mail_addresses occupancy blocks a new identity in the handler; the count
	// query is the primitive that answers it. mail_addresses.owner_id has no FK
	// (it points at a mailbox or alias), so the fixture inserts directly.
	occupied := queryTestUsername(suffix, "oc") + "@fde2e.com"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM mail_addresses WHERE address = $1`, occupied)
	})
	if _, err := pool.Exec(ctx, `
		INSERT INTO mail_addresses (address, owner_kind, owner_id)
		VALUES ($1, 'mailbox', gen_random_uuid())`, occupied); err != nil {
		t.Fatalf("seed mail_addresses occupancy: %v", err)
	}
	if n, err := q.CountActiveMailAddressesByAddress(ctx, occupied); err != nil || n != 1 {
		t.Fatalf("active mail address count = (%d, %v), want (1, nil)", n, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE mail_addresses SET status = 'deleted' WHERE address = $1`, occupied); err != nil {
		t.Fatalf("soft-delete mail_addresses row: %v", err)
	}
	if n, err := q.CountActiveMailAddressesByAddress(ctx, occupied); err != nil || n != 0 {
		t.Fatalf("deleted mail address count = (%d, %v), want (0, nil)", n, err)
	}
}

func accountEmailStatusRow(t *testing.T, q *sqlcgen.Queries, id string) (string, bool) {
	t.Helper()
	row, err := q.GetAccountEmailByID(context.Background(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("account email %s disappeared", id)
	}
	if err != nil {
		t.Fatalf("GetAccountEmailByID(%s): %v", id, err)
	}
	return row.Status, row.IsPrimary
}
