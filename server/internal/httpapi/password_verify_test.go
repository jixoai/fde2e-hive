package httpapi

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestPasswordVerifyGateSingleSlot pins change feat-hive-mail-hardening task
// 2.3: login (known and unknown identifiers) and the mail self-service reset
// share one argon2 gate with capacity 1. Holding the slot makes every waiter
// fail with the bounded busy error instead of running argon2.
func TestPasswordVerifyGateSingleSlot(t *testing.T) {
	a := &api{passwordVerify: make(chan struct{}, 1)}
	if got := cap(a.passwordVerify); got != 1 {
		t.Fatalf("passwordVerify capacity = %d, want 1", got)
	}
	if err := a.acquirePasswordVerify(context.Background()); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := a.acquirePasswordVerify(ctx); !errors.Is(err, errPasswordVerifyBusy) {
		t.Fatalf("second acquire error = %v, want errPasswordVerifyBusy", err)
	}
	<-a.passwordVerify
	if err := a.acquirePasswordVerify(context.Background()); err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	<-a.passwordVerify
}

// TestPasswordVerifyGateConcurrentWaiters proves a held slot turns concurrent
// callers into bounded busy errors; no argon2 work is performed because the
// gate is never acquired by the waiters.
func TestPasswordVerifyGateConcurrentWaiters(t *testing.T) {
	a := &api{passwordVerify: make(chan struct{}, 1)}
	if err := a.acquirePasswordVerify(context.Background()); err != nil {
		t.Fatalf("hold gate: %v", err)
	}
	defer func() { <-a.passwordVerify }()

	const callers = 16
	results := make(chan error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			waitCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			results <- a.acquirePasswordVerify(waitCtx)
		}()
	}
	wg.Wait()
	close(results)

	var busy int
	for err := range results {
		if errors.Is(err, errPasswordVerifyBusy) {
			busy++
		} else {
			t.Errorf("waiter error = %v, want errPasswordVerifyBusy", err)
		}
	}
	if busy != callers {
		t.Fatalf("busy waiters = %d, want %d", busy, callers)
	}
}

// TestPasswordVerifyGateSharedByLoginChecks proves verifyPassword and
// verifyDummyPassword contend for the same slot. A held gate returns busy
// before either function touches the stored or dummy hash.
func TestPasswordVerifyGateSharedByLoginChecks(t *testing.T) {
	a := &api{passwordVerify: make(chan struct{}, 1)}
	if err := a.acquirePasswordVerify(context.Background()); err != nil {
		t.Fatalf("hold gate: %v", err)
	}
	defer func() { <-a.passwordVerify }()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := a.verifyPassword(ctx, "not-a-real-password", "not-a-real-hash"); !errors.Is(err, errPasswordVerifyBusy) {
		t.Fatalf("verifyPassword error = %v, want errPasswordVerifyBusy", err)
	}
	if err := a.verifyDummyPassword(ctx, "not-a-real-password"); !errors.Is(err, errPasswordVerifyBusy) {
		t.Fatalf("verifyDummyPassword error = %v, want errPasswordVerifyBusy", err)
	}
}
