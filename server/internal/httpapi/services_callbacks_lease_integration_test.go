package httpapi_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// seedCallbackDevice inserts a provider device for callback-only fixtures.
func seedCallbackDevice(t *testing.T, pool *pgxpool.Pool, accountID, name string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO service_devices(account_id,name,group_name,secret_hash)
		VALUES ($1,$2,'default',$3) RETURNING id::text`, accountID, name, sha256HexOf(name)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestServiceCallbackFifthClaimCrashFailsWithoutSixthAttempt(t *testing.T) {
	pool := requireSecurityDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	suffix := randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: "cbex" + suffix, Password: "cb exhausted " + suffix + " 123"})
	providerID := seedCallbackDevice(t, pool, accountID, "provider-"+suffix)

	var serviceID string
	if err := pool.QueryRow(ctx, `INSERT INTO private_services(account_id,group_name,provider_id,name,preset,allowed_devices)
		VALUES ($1,'default',$2,$3,'command',ARRAY[($2::uuid)::text]) RETURNING id::text`,
		accountID, providerID, "cbex-"+suffix).Scan(&serviceID); err != nil {
		t.Fatal(err)
	}
	var jobID string
	if err := pool.QueryRow(ctx, `INSERT INTO service_jobs(account_id,group_name,service_id,caller_id,input_present,input_bytes,input_hash,input_format,state,finished_at,
		callback_url,callback_kind,callback_status,callback_attempts,callback_next_attempt_at)
		VALUES ($1,'default',$2,$3,false,0,$4,'bin','failed',now(),'https://hooks.example.com/exhausted','webhook','pending',5,now()-interval '1 second')
		RETURNING id::text`, accountID, serviceID, providerID,
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855").Scan(&jobID); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	env, srv := newServerTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.ServiceCallbackHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
		})}
	})
	_ = env
	if n := srv.DispatchServiceCallbacksOnce(ctx); n != 0 {
		t.Fatalf("dispatched %d exhausted callbacks, want 0", n)
	}
	var status, lastError string
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT callback_status,callback_attempts,callback_last_error FROM service_jobs WHERE id=$1`, jobID).Scan(&status, &attempts, &lastError); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || attempts != 5 || !strings.Contains(lastError, "maximum attempts") {
		t.Fatalf("exhausted callback status=%q attempts=%d error=%q", status, attempts, lastError)
	}
	if calls.Load() != 0 {
		t.Fatalf("exhausted callback made %d HTTP calls", calls.Load())
	}
	if cnt := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.job.callback' AND target_id=$1`, jobID); cnt != 1 {
		t.Fatalf("exhausted callback audits = %d, want 1", cnt)
	}
}

func TestServiceCallbackStaleWorkerCannotOverwriteNewerAttempt(t *testing.T) {
	pool := requireSecurityDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	suffix := randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{Username: "cbrace" + suffix, Password: "cb race " + suffix + " 123"})
	providerID := seedCallbackDevice(t, pool, accountID, "provider-"+suffix)
	var serviceID string
	if err := pool.QueryRow(ctx, `INSERT INTO private_services(account_id,group_name,provider_id,name,preset,allowed_devices)
		VALUES ($1,'default',$2,$3,'command',ARRAY[($2::uuid)::text]) RETURNING id::text`,
		accountID, providerID, "cbrace-"+suffix).Scan(&serviceID); err != nil {
		t.Fatal(err)
	}
	var jobID string
	if err := pool.QueryRow(ctx, `INSERT INTO service_jobs(account_id,group_name,service_id,caller_id,input_present,input_bytes,input_hash,input_format,state,finished_at,
		callback_url,callback_kind,callback_status,callback_next_attempt_at)
		VALUES ($1,'default',$2,$3,false,0,$4,'bin','failed',now(),'https://hooks.example.com/race','webhook','pending',now())
		RETURNING id::text`, accountID, serviceID, providerID, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855").Scan(&jobID); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var once atomic.Bool
	envA, srvA := newServerTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.ServiceCallbackHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if once.CompareAndSwap(false, true) {
				close(started)
			}
			<-release
			return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
		})}
	})
	_ = envA
	done := make(chan int, 1)
	go func() { done <- srvA.DispatchServiceCallbacksOnce(ctx) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first callback worker never started")
	}

	// The slow worker still holds attempt 1. Expiring the lease lets a second
	// dispatcher claim attempt 2 and commit the terminal result first.
	if _, err := pool.Exec(ctx, `UPDATE service_jobs SET callback_next_attempt_at=now()-interval '1 second' WHERE id=$1`, jobID); err != nil {
		t.Fatal(err)
	}
	envB, srvB := newServerTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.ServiceCallbackHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
		})}
	})
	_ = envB
	if n := srvB.DispatchServiceCallbacksOnce(ctx); n != 1 {
		t.Fatalf("second dispatcher handled %d callbacks, want 1", n)
	}
	close(release)
	select {
	case n := <-done:
		if n != 1 {
			t.Fatalf("stale dispatcher handled %d callbacks, want 1", n)
		}
	case <-ctx.Done():
		t.Fatal("stale dispatcher did not return")
	}

	var status string
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT callback_status,callback_attempts FROM service_jobs WHERE id=$1`, jobID).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != "delivered" || attempts != 2 {
		t.Fatalf("callback after overlapping workers status=%q attempts=%d, want delivered/2", status, attempts)
	}
	if cnt := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.job.callback' AND target_id=$1 AND meta->>'status'='delivered'`, jobID); cnt != 1 {
		t.Fatalf("terminal callback audits = %d, want exactly 1", cnt)
	}
}
