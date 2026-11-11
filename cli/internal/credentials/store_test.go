package credentials

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
