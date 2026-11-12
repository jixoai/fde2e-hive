package credentials

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFileStoreRoundTripAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "creds.json")
	store := NewFileStore(path)

	if _, found, err := store.Get("default"); err != nil || found {
		t.Fatalf("Get on missing file = (found=%v, err=%v)", found, err)
	}

	cred := Credential{
		Token:     "hive_token_value",
		TokenID:   "token-1",
		Name:      "cli-test",
		Scopes:    []string{"account:read"},
		ExpiresAt: "2030-01-01T00:00:00Z",
		Origin:    "https://hive.example.com",
		CreatedAt: "2026-01-01T00:00:00Z",
	}
	if err := store.Set("default", cred); err != nil {
		t.Fatalf("Set: %v", err)
	}

	got, found, err := store.Get("default")
	if err != nil || !found {
		t.Fatalf("Get = (found=%v, err=%v)", found, err)
	}
	if got.Token != cred.Token || got.TokenID != "token-1" || got.Origin != cred.Origin {
		t.Fatalf("round trip mismatch: %#v", got)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("creds mode = %o, want 600", mode)
		}
		dirInfo, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatalf("stat dir: %v", err)
		}
		if mode := dirInfo.Mode().Perm(); mode != 0o700 {
			t.Fatalf("creds dir mode = %o, want 700", mode)
		}
	}
}

func TestFileStoreProfilesAreIsolated(t *testing.T) {
	store := NewFileStore(filepath.Join(t.TempDir(), "creds.json"))
	if err := store.Set("default", Credential{Token: "default-token"}); err != nil {
		t.Fatalf("Set default: %v", err)
	}
	if err := store.Set("acme", Credential{Token: "acme-token"}); err != nil {
		t.Fatalf("Set acme: %v", err)
	}
	defaultCred, _, _ := store.Get("default")
	acmeCred, _, _ := store.Get("acme")
	if defaultCred.Token != "default-token" || acmeCred.Token != "acme-token" {
		t.Fatalf("profiles leaked: default=%q acme=%q", defaultCred.Token, acmeCred.Token)
	}

	if err := store.Delete("default"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, found, _ := store.Get("default"); found {
		t.Fatal("default should be deleted")
	}
	if _, found, _ := store.Get("acme"); !found {
		t.Fatal("acme should survive")
	}
	if err := store.Delete("acme"); err != nil {
		t.Fatalf("Delete acme: %v", err)
	}
	if _, err := os.Stat(store.Path); !os.IsNotExist(err) {
		t.Fatalf("empty cred file should be removed, stat err=%v", err)
	}
}

func TestFileStoreRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "creds.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store := NewFileStore(path)
	if _, _, err := store.Get("default"); err == nil {
		t.Fatal("corrupt creds file should error")
	}
	if err := store.Set("default", Credential{Token: "x"}); err == nil {
		t.Fatal("Set on corrupt file should error instead of overwriting")
	}
}

type fakeStore struct {
	creds       map[string]Credential
	failSet     bool
	failGet     bool
	setCalls    int
	deleteCalls int
}

func newFakeStore() *fakeStore {
	return &fakeStore{creds: map[string]Credential{}}
}

func (s *fakeStore) Get(profile string) (Credential, bool, error) {
	if s.failGet {
		return Credential{}, false, errors.New("keychain locked")
	}
	cred, ok := s.creds[profile]
	return cred, ok, nil
}

func (s *fakeStore) Set(profile string, cred Credential) error {
	s.setCalls++
	if s.failSet {
		return errors.New("keychain unavailable")
	}
	s.creds[profile] = cred
	return nil
}

func (s *fakeStore) Delete(profile string) error {
	s.deleteCalls++
	delete(s.creds, profile)
	return nil
}

func TestHybridPrefersPrimary(t *testing.T) {
	primary := newFakeStore()
	file := NewFileStore(filepath.Join(t.TempDir(), "creds.json"))
	hybrid := &Hybrid{Primary: primary, File: file}

	if err := hybrid.Set("default", Credential{Token: "primary-token"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if _, found, _ := file.Get("default"); found {
		t.Fatal("file fallback should not retain a copy after a primary write")
	}
	cred, found, err := hybrid.Get("default")
	if err != nil || !found || cred.Token != "primary-token" {
		t.Fatalf("Get = (%#v, %v, %v)", cred, found, err)
	}
}

func TestHybridFallsBackToFile(t *testing.T) {
	primary := newFakeStore()
	primary.failSet = true
	file := NewFileStore(filepath.Join(t.TempDir(), "creds.json"))
	hybrid := &Hybrid{Primary: primary, File: file}

	if err := hybrid.Set("default", Credential{Token: "file-token"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	cred, found, err := hybrid.Get("default")
	if err != nil || !found || cred.Token != "file-token" {
		t.Fatalf("Get = (%#v, %v, %v)", cred, found, err)
	}
	if primary.setCalls != 1 || primary.deleteCalls != 1 {
		t.Fatalf("primary calls = set:%d delete:%d, want 1/1", primary.setCalls, primary.deleteCalls)
	}
}

func TestHybridReadsFileWhenPrimaryHasNoEntry(t *testing.T) {
	primary := newFakeStore()
	file := NewFileStore(filepath.Join(t.TempDir(), "creds.json"))
	if err := file.Set("default", Credential{Token: "legacy-file-token"}); err != nil {
		t.Fatalf("file Set: %v", err)
	}
	hybrid := &Hybrid{Primary: primary, File: file}
	cred, found, err := hybrid.Get("default")
	if err != nil || !found || cred.Token != "legacy-file-token" {
		t.Fatalf("Get = (%#v, %v, %v)", cred, found, err)
	}
}

func TestHybridSurfacesPrimaryErrorWhenNoFallback(t *testing.T) {
	primary := newFakeStore()
	primary.failGet = true
	file := NewFileStore(filepath.Join(t.TempDir(), "creds.json"))
	hybrid := &Hybrid{Primary: primary, File: file}
	if _, _, err := hybrid.Get("default"); err == nil {
		t.Fatal("expected the primary keychain error to surface")
	}
}

func TestCredentialExpired(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if (Credential{}).Expired(now) {
		t.Fatal("empty expiry must not be treated as expired")
	}
	if (Credential{ExpiresAt: "2025-12-31T23:59:59Z"}).Expired(now) != true {
		t.Fatal("past expiry should be expired")
	}
	if (Credential{ExpiresAt: "2026-01-02T00:00:00Z"}).Expired(now) {
		t.Fatal("future expiry should not be expired")
	}
	if (Credential{ExpiresAt: "not-a-time"}).Expired(now) {
		t.Fatal("malformed expiry must not be treated as expired")
	}
}

func TestParseMode(t *testing.T) {
	cases := []struct {
		raw     string
		want    Mode
		wantErr bool
	}{
		{"", ModeAuto, false},
		{"auto", ModeAuto, false},
		{" AUTO ", ModeAuto, false},
		{"file", ModeFile, false},
		{" File\n", ModeFile, false},
		{"keychain", ModeKeychain, false},
		{"KEYCHAIN", ModeKeychain, false},
		{"keyring", "", true},
		{"flie", "", true},
	}
	for _, testCase := range cases {
		got, err := ParseMode(testCase.raw)
		if testCase.wantErr {
			if err == nil {
				t.Errorf("ParseMode(%q) error = nil, want an error", testCase.raw)
				continue
			}
			if !strings.Contains(err.Error(), EnvStore) || !strings.Contains(err.Error(), "file") {
				t.Errorf("ParseMode(%q) error %q should name %s and the valid values", testCase.raw, err, EnvStore)
			}
			continue
		}
		if err != nil || got != testCase.want {
			t.Errorf("ParseMode(%q) = (%q, %v), want %q", testCase.raw, got, err, testCase.want)
		}
	}
}

// stubPlatformStore swaps the OS backend constructor for one test and counts
// how often it runs.
func stubPlatformStore(t *testing.T, store Store) *int {
	t.Helper()
	calls := 0
	original := platformStoreFactory
	platformStoreFactory = func() Store {
		calls++
		return store
	}
	t.Cleanup(func() { platformStoreFactory = original })
	return &calls
}

// assertFileOnly checks that store is the 0600 file backend and that neither
// construction nor use reached the injected platform backend.
func assertFileOnly(t *testing.T, store Store, home string, primary *fakeStore, calls *int) {
	t.Helper()
	file, ok := store.(*FileStore)
	if !ok {
		t.Fatalf("store type = %T, want *FileStore", store)
	}
	if file.Path != DefaultPath(home) {
		t.Fatalf("file path = %q, want %q", file.Path, DefaultPath(home))
	}
	if *calls != 0 {
		t.Fatalf("platform backend constructed %d times in file mode, want 0", *calls)
	}
	if err := store.Set("default", Credential{Token: "file-token"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if *calls != 0 || primary.setCalls != 0 || primary.deleteCalls != 0 {
		t.Fatalf("file mode touched the platform backend (factory=%d set=%d delete=%d)",
			*calls, primary.setCalls, primary.deleteCalls)
	}
	cred, found, err := store.Get("default")
	if err != nil || !found || cred.Token != "file-token" {
		t.Fatalf("Get = (%#v, %v, %v)", cred, found, err)
	}
	if err := store.Delete("default"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(file.Path); !os.IsNotExist(err) {
		t.Fatalf("file mode should remove the credential file after the last delete, stat err=%v", err)
	}
}

func TestFileModeNeverTouchesPlatformStore(t *testing.T) {
	primary := newFakeStore()
	calls := stubPlatformStore(t, primary)
	home := t.TempDir()

	store, err := New(home, ModeFile)
	if err != nil {
		t.Fatalf("New(file): %v", err)
	}
	assertFileOnly(t, store, home, primary, calls)
}

func TestNewFromEnvFileModeNeverTouchesPlatformStore(t *testing.T) {
	primary := newFakeStore()
	calls := stubPlatformStore(t, primary)
	home := t.TempDir()

	store, err := NewFromEnv(home, func(key string) string {
		if key == EnvStore {
			return "file"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("NewFromEnv(file): %v", err)
	}
	assertFileOnly(t, store, home, primary, calls)
}

func TestAutoModeKeepsHybridBehavior(t *testing.T) {
	primary := newFakeStore()
	stubPlatformStore(t, primary)
	home := t.TempDir()

	store, err := New(home, ModeAuto)
	if err != nil {
		t.Fatalf("New(auto): %v", err)
	}
	hybrid, ok := store.(*Hybrid)
	if !ok || hybrid.Primary != primary {
		t.Fatalf("auto store = %#v, want a Hybrid over the injected platform backend", store)
	}
	if _, ok := NewDefault(home).(*Hybrid); !ok {
		t.Fatalf("NewDefault = %T, want *Hybrid when a platform backend exists", NewDefault(home))
	}

	// No platform backend: auto degrades to the file store (previous behavior).
	stubPlatformStore(t, nil)
	store, err = New(home, ModeAuto)
	if err != nil {
		t.Fatalf("New(auto without platform): %v", err)
	}
	if _, ok := store.(*FileStore); !ok {
		t.Fatalf("auto store without a platform backend = %T, want *FileStore", store)
	}
	if _, ok := NewDefault(home).(*FileStore); !ok {
		t.Fatalf("NewDefault without a platform backend = %T, want *FileStore", NewDefault(home))
	}
}

func TestNewFromEnvDefaultsToAutoMode(t *testing.T) {
	primary := newFakeStore()
	calls := stubPlatformStore(t, primary)
	home := t.TempDir()

	lookups := map[string]func(string) string{
		"unset": func(string) string { return "" },
		"nil":   nil,
		"auto": func(key string) string {
			if key == EnvStore {
				return "auto"
			}
			return ""
		},
	}
	for name, getenv := range lookups {
		store, err := NewFromEnv(home, getenv)
		if err != nil {
			t.Fatalf("%s: NewFromEnv: %v", name, err)
		}
		if _, ok := store.(*Hybrid); !ok {
			t.Fatalf("%s: store = %T, want *Hybrid", name, store)
		}
	}
	if *calls != len(lookups) {
		t.Fatalf("platform backend constructed %d times, want %d", *calls, len(lookups))
	}
}

func TestNewFromEnvRejectsUnknownMode(t *testing.T) {
	calls := stubPlatformStore(t, newFakeStore())

	_, err := NewFromEnv(t.TempDir(), func(key string) string {
		if key == EnvStore {
			return "flie"
		}
		return ""
	})
	if err == nil {
		t.Fatal("unknown HIVE_CREDENTIAL_STORE value must be rejected")
	}
	if !strings.Contains(err.Error(), EnvStore) || !strings.Contains(err.Error(), "flie") {
		t.Fatalf("error = %v, want the variable name and the rejected value", err)
	}
	if *calls != 0 {
		t.Fatalf("unknown mode constructed the platform backend %d times, want 0", *calls)
	}
}

func TestNewRejectsUnknownMode(t *testing.T) {
	calls := stubPlatformStore(t, newFakeStore())
	if _, err := New(t.TempDir(), Mode("keyring")); err == nil {
		t.Fatal("New with an unknown mode must fail")
	}
	if *calls != 0 {
		t.Fatalf("unknown mode constructed the platform backend %d times, want 0", *calls)
	}
}

func TestKeychainModeForcesPlatformBackend(t *testing.T) {
	primary := newFakeStore()
	calls := stubPlatformStore(t, primary)
	home := t.TempDir()

	store, err := New(home, ModeKeychain)
	if err != nil {
		t.Fatalf("New(keychain): %v", err)
	}
	if *calls != 1 {
		t.Fatalf("platform backend constructed %d times, want 1", *calls)
	}
	if store != Store(primary) {
		t.Fatalf("keychain store = %T, want the platform backend itself (no file fallback)", store)
	}
	if err := store.Set("default", Credential{Token: "os-token"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if primary.setCalls != 1 || primary.creds["default"].Token != "os-token" {
		t.Fatalf("platform writes = %d, creds = %#v", primary.setCalls, primary.creds)
	}
	if _, err := os.Stat(DefaultPath(home)); !os.IsNotExist(err) {
		t.Fatalf("keychain mode must not write the fallback file, stat err=%v", err)
	}
}

func TestKeychainModeFailsWithoutPlatformBackend(t *testing.T) {
	calls := stubPlatformStore(t, nil)
	home := t.TempDir()

	if _, err := New(home, ModeKeychain); err == nil {
		t.Fatal("New(keychain) without a platform backend must fail instead of falling back")
	}
	if _, err := NewFromEnv(home, func(key string) string {
		if key == EnvStore {
			return "keychain"
		}
		return ""
	}); err == nil {
		t.Fatal("HIVE_CREDENTIAL_STORE=keychain without a platform backend must fail")
	}
	if *calls != 2 {
		t.Fatalf("platform backend constructed %d times, want 2", *calls)
	}
}
