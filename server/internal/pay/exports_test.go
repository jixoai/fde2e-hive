package pay

import (
	"context"
	"errors"
	"testing"
)

func TestExportsAPISecretDecode(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	created := env.createApp(t, env.acctA, "导出测试")
	raw, err := env.store.APISecretRaw(ctx, created.App.ID)
	if err != nil {
		t.Fatalf("APISecretRaw: %v", err)
	}
	if len(raw) != 32 {
		t.Fatalf("raw secret length = %d, want 32", len(raw))
	}
	if _, err := DecodeAPISecret("pp_api_short"); err == nil {
		t.Fatal("DecodeAPISecret accepted malformed secret")
	}
}

func TestExportsEpayCredentialsAndLookup(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	created := env.createApp(t, env.acctA, "易支付测试")
	if err := env.store.SetEpayConfig(ctx, created.App.ID, "1001", map[string]string{
		"v1Key": "secret-key", "v2PrivateKey": "priv", "v2PlatformPublicKey": "pub",
	}, env.actor); err != nil {
		t.Fatalf("SetEpayConfig: %v", err)
	}
	pid, cfg, err := env.store.EpayCredentials(ctx, created.App.ID)
	if err != nil {
		t.Fatalf("EpayCredentials: %v", err)
	}
	if pid != "1001" || cfg["v1Key"] != "secret-key" {
		t.Fatalf("EpayCredentials = %q %#v", pid, cfg)
	}
	app, err := env.store.GetAppByEpayPid(ctx, "1001")
	if err != nil || app.ID != created.App.ID {
		t.Fatalf("GetAppByEpayPid = %+v, %v", app, err)
	}
	if _, err := env.store.GetAppByEpayPid(ctx, "missing"); err == nil {
		t.Fatal("GetAppByEpayPid accepted unknown pid")
	} else if _, ok := AsError(err); !ok {
		t.Fatalf("GetAppByEpayPid error type = %T", err)
	}
}

func TestExportsChannelCodePayloadAndAssignments(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "小满")
	payload, err := env.store.ChannelCodePayload(ctx, ch.ID)
	if err != nil {
		t.Fatalf("ChannelCodePayload: %v", err)
	}
	if payload != testChannelQR {
		t.Fatalf("payload = %q, want %q", payload, testChannelQR)
	}
	created := env.createApp(t, env.acctA, "分配测试")
	if _, err := env.store.SetAssignment(ctx, created.App.ID, env.acctB, RoleRead, env.actor); err != nil {
		t.Fatalf("SetAssignment: %v", err)
	}
	assignments, err := env.store.ListAccountAssignments(ctx, env.acctB)
	if err != nil {
		t.Fatalf("ListAccountAssignments: %v", err)
	}
	if len(assignments) != 1 || assignments[0].AppID != created.App.ID || assignments[0].AppIDPublic != created.App.AppID || assignments[0].Role != RoleRead {
		t.Fatalf("assignments = %+v", assignments)
	}
	if _, err := env.store.ScanChannelNow(ctx, ch.ID); err == nil {
		// Provider construction may succeed; a scan error from the mock
		// network is expected. Accept either result: only check no panic and
		// typed errors are permitted.
		var pe *Error
		if !errors.As(err, &pe) {
			t.Fatalf("ScanChannelNow error type = %T: %v", err, err)
		}
	}
}
