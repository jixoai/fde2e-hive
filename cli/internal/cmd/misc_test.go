package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVersionCommand(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	code, stdout, stderr := runCLI(t, app, "", "version")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "hive test") || !strings.Contains(stdout, "go:") {
		t.Fatalf("version output = %s", stdout)
	}

	code, stdout, _ = runCLI(t, app, "", "version", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d", code)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatalf("version json: %v\n%s", err, stdout)
	}
	if payload["version"] != "test" {
		t.Fatalf("version = %#v", payload)
	}
}

func TestCompletionCommand(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	code, stdout, stderr := runCLI(t, app, "", "completion", "bash")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "hive") {
		t.Fatalf("bash completion output looks wrong:\n%s", stdout)
	}

	for _, args := range [][]string{{"completion"}, {"completion", "tcsh"}} {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	code, _, stderr := runCLI(t, app, "", "nope")
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(stderr, "unknown command") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestUnknownFlagIsUsageError(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	code, _, stderr := runCLI(t, app, "", "--no-such-flag")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stderr, "unknown flag") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestHelpExitsZero(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	code, stdout, stderr := runCLI(t, app, "", "--help")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "FDE2E Hive") {
		t.Fatalf("help = %s", stdout)
	}
}
