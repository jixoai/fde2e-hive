//go:build darwin

package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

type recordedCall struct {
	name  string
	args  []string
	stdin []byte
}

type fakeRunner struct {
	calls   []recordedCall
	results []runResult
}

func (f *fakeRunner) Run(name string, args []string, stdin []byte) runResult {
	f.calls = append(f.calls, recordedCall{name: name, args: append([]string(nil), args...), stdin: stdin})
	if len(f.results) == 0 {
		return runResult{}
	}
	result := f.results[0]
	f.results = f.results[1:]
	return result
}

// exitError produces a real *exec.ExitError with the requested status.
func exitError(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	if err == nil {
		t.Fatalf("command exit %d unexpectedly succeeded", code)
	}
	return err
}

func TestSecurityStoreGet(t *testing.T) {
	payload, _ := json.Marshal(Credential{Token: "keychain-token", TokenID: "id-1"})
	runner := &fakeRunner{results: []runResult{{stdout: payload}}}
	store := &securityStore{runner: runner, service: ServiceName}

	cred, found, err := store.Get("default")
	if err != nil || !found || cred.Token != "keychain-token" {
		t.Fatalf("Get = (%#v, %v, %v)", cred, found, err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(runner.calls))
	}
	invocation := runner.calls[0]
	if invocation.name != "security" {
		t.Fatalf("command = %q", invocation.name)
	}
	joined := strings.Join(invocation.args, " ")
	for _, want := range []string{"find-generic-password", "-s " + ServiceName, "-a default", "-w"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q missing %q", joined, want)
		}
	}
}

func TestSecurityStoreNotFound(t *testing.T) {
	runner := &fakeRunner{results: []runResult{{err: exitError(t, 44)}}}
	store := &securityStore{runner: runner, service: ServiceName}
	_, found, err := store.Get("default")
	if err != nil || found {
		t.Fatalf("Get = (found=%v, err=%v), want not found", found, err)
	}
}

func TestSecurityStoreSetAndDelete(t *testing.T) {
	runner := &fakeRunner{results: []runResult{{}, {err: exitError(t, 44)}}}
	store := &securityStore{runner: runner, service: ServiceName}

	if err := store.Set("acme", Credential{Token: "stored-token"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	setCall := runner.calls[0]
	if !strings.Contains(strings.Join(setCall.args, " "), "add-generic-password") {
		t.Fatalf("unexpected set args: %v", setCall.args)
	}
	var stored Credential
	if err := json.Unmarshal([]byte(setCall.args[len(setCall.args)-1]), &stored); err != nil {
		t.Fatalf("stored payload is not JSON: %v", err)
	}
	if stored.Token != "stored-token" {
		t.Fatalf("stored token = %q", stored.Token)
	}

	if err := store.Delete("acme"); err != nil {
		t.Fatalf("Delete not-found should be nil: %v", err)
	}
}

func TestSecurityStoreErrorsAreSanitized(t *testing.T) {
	runner := &fakeRunner{results: []runResult{{err: exitError(t, 51)}}}
	store := &securityStore{runner: runner, service: ServiceName}
	_, _, err := store.Get("default")
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "stored-token") {
		t.Fatalf("error leaked secret material: %v", err)
	}
}

func TestExitCodeOf(t *testing.T) {
	if code := exitCodeOf(nil); code != 0 {
		t.Fatalf("nil exit code = %d", code)
	}
	if code := exitCodeOf(errors.New("start failure")); code != -1 {
		t.Fatalf("start failure exit code = %d", code)
	}
	if code := exitCodeOf(exitError(t, 44)); code != 44 {
		t.Fatalf("exit code = %d, want 44", code)
	}
}
