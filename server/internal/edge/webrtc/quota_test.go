package webrtc

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeQuotaResolver struct {
	account    Account
	accountErr error
	usage      Usage
	usageErr   error
}

func (r *fakeQuotaResolver) Account(context.Context, string) (Account, error) {
	return r.account, r.accountErr
}

func (r *fakeQuotaResolver) Usage(context.Context, string) (Usage, error) {
	return r.usage, r.usageErr
}

func TestIssueNormal(t *testing.T) {
	now := time.Unix(1_760_000_000, 0)
	resolver := &fakeQuotaResolver{
		account: Account{ID: "u_demo", Status: AccountStatusActive},
		usage:   Usage{ConcurrentUsed: 2, DailyUsed: 5, NearestExpiry: now.Add(time.Hour)},
	}
	issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 8, Daily: 200}, resolver)
	issuer.SetClock(func() time.Time { return now })

	credential, usage, err := issuer.Issue(context.Background(), IssueRequest{AccountID: "u_demo"})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if credential.Username != "1760003600:u_demo" {
		t.Fatalf("username = %q", credential.Username)
	}
	if credential.Password != Password(nodeTestTurnSecret, credential.Username) {
		t.Fatalf("credential does not match the independent HMAC")
	}
	if credential.TTLSeconds != DefaultTTLSeconds {
		t.Fatalf("ttl = %d", credential.TTLSeconds)
	}
	if usage.ConcurrentUsed != 3 || usage.DailyUsed != 6 {
		t.Fatalf("post-issue usage = %+v", usage)
	}
}

func TestIssueCustomSubAndTTL(t *testing.T) {
	now := time.Unix(1_760_000_000, 0)
	issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 8, Daily: 200}, &fakeQuotaResolver{
		account: Account{Status: AccountStatusActive},
	})
	issuer.SetClock(func() time.Time { return now })

	credential, _, err := issuer.Issue(context.Background(), IssueRequest{
		AccountID: "u_acct", Sub: "sub_01", TTLSeconds: 600,
	})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if credential.Username != "1760000600:sub_01" {
		t.Fatalf("username = %q", credential.Username)
	}
}

// The "expired" group: expired concurrent leases are excluded by the resolver,
// so an account whose only leases are expired can still get a credential.
func TestIssueIgnoresExpiredLeases(t *testing.T) {
	now := time.Unix(1_760_000_000, 0)
	issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 1, Daily: 200}, &fakeQuotaResolver{
		account: Account{Status: AccountStatusActive},
		// Usage counts only active leases: previously expired credentials are
		// not part of ConcurrentUsed (see PgResolver.Usage).
		usage: Usage{ConcurrentUsed: 0, DailyUsed: 1},
	})
	issuer.SetClock(func() time.Time { return now })

	if _, _, err := issuer.Issue(context.Background(), IssueRequest{AccountID: "u_expired"}); err != nil {
		t.Fatalf("Issue with only expired leases: %v", err)
	}
}

// The "unknown account" group: the read-only issuer denies accounts it cannot
// find instead of auto-provisioning a quota row (the Node worker used to
// INSERT one; that write now belongs to the control plane).
func TestIssueUnknownAccount(t *testing.T) {
	issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 8, Daily: 200}, &fakeQuotaResolver{
		accountErr: ErrAccountNotFound,
	})
	_, _, err := issuer.Issue(context.Background(), IssueRequest{AccountID: "00000000-0000-4000-8000-000000000000"})
	if !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("err = %v, want ErrAccountNotFound", err)
	}
}

func TestIssueDenials(t *testing.T) {
	now := time.Unix(1_760_000_000, 0)

	t.Run("banned account", func(t *testing.T) {
		issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 8, Daily: 200}, &fakeQuotaResolver{
			account: Account{Status: AccountStatusBanned},
		})
		_, _, err := issuer.Issue(context.Background(), IssueRequest{AccountID: "u_ban"})
		var denied *DeniedError
		if !errors.As(err, &denied) || denied.Code != CodeTurnBanned || denied.Status != 403 {
			t.Fatalf("err = %#v", err)
		}
	})

	t.Run("concurrent quota", func(t *testing.T) {
		nearest := now.Add(90 * time.Second)
		issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 2, Daily: 200}, &fakeQuotaResolver{
			account: Account{Status: AccountStatusActive},
			usage:   Usage{ConcurrentUsed: 2, NearestExpiry: nearest},
		})
		issuer.SetClock(func() time.Time { return now })
		_, _, err := issuer.Issue(context.Background(), IssueRequest{AccountID: "u_quota"})
		var denied *DeniedError
		if !errors.As(err, &denied) || denied.Code != CodeTurnConcurrentQuota || denied.Status != 429 {
			t.Fatalf("err = %#v", err)
		}
		if denied.RetryAfter != 90*time.Second {
			t.Fatalf("retry-after = %v, want 90s", denied.RetryAfter)
		}
	})

	t.Run("daily quota", func(t *testing.T) {
		reset := now.Add(5 * time.Hour)
		issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 8, Daily: 200}, &fakeQuotaResolver{
			account: Account{Status: AccountStatusActive},
			usage:   Usage{DailyUsed: 200, DailyResetAt: reset},
		})
		issuer.SetClock(func() time.Time { return now })
		_, _, err := issuer.Issue(context.Background(), IssueRequest{AccountID: "u_daily"})
		var denied *DeniedError
		if !errors.As(err, &denied) || denied.Code != CodeTurnDailyQuota || denied.Status != 429 {
			t.Fatalf("err = %#v", err)
		}
		if denied.RetryAfter != 5*time.Hour {
			t.Fatalf("retry-after = %v, want 5h", denied.RetryAfter)
		}
	})

	t.Run("invalid ttl propagates after quota checks", func(t *testing.T) {
		issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 8, Daily: 200}, &fakeQuotaResolver{
			account: Account{Status: AccountStatusActive},
		})
		_, _, err := issuer.Issue(context.Background(), IssueRequest{AccountID: "u_demo", TTLSeconds: 299})
		if !errors.Is(err, ErrInvalidTTL) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("limits can be overridden per request", func(t *testing.T) {
		issuer := NewIssuer(nodeTestTurnSecret, Limits{Concurrent: 8, Daily: 200}, &fakeQuotaResolver{
			account: Account{Status: AccountStatusActive},
			usage:   Usage{ConcurrentUsed: 2},
		})
		_, _, err := issuer.Issue(context.Background(), IssueRequest{
			AccountID: "u_demo", Limits: Limits{Concurrent: 2},
		})
		var denied *DeniedError
		if !errors.As(err, &denied) || denied.Code != CodeTurnConcurrentQuota {
			t.Fatalf("err = %#v", err)
		}
	})

	t.Run("zero limits mean unlimited (control-plane policy decides)", func(t *testing.T) {
		issuer := NewIssuer(nodeTestTurnSecret, Limits{}, &fakeQuotaResolver{
			account: Account{Status: AccountStatusActive},
			usage:   Usage{ConcurrentUsed: 1_000, DailyUsed: 1_000},
		})
		if _, _, err := issuer.Issue(context.Background(), IssueRequest{AccountID: "u_demo"}); err != nil {
			t.Fatalf("unlimited issuer rejected: %v", err)
		}
	})
}
