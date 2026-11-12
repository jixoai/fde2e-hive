// Package credentials stores per-profile CLI tokens.
//
// The preferred backend is the operating system credential store:
// macOS Keychain (security), Linux secret-service (secret-tool) and Windows
// Credential Manager (CredRead/CredWrite). When no backend is available, or a
// backend operation fails, credentials fall back to
// ~/.hive/credentials.json with mode 0600.
//
// Token material is never printed by this package; errors only mention the
// failing operation and the backend name.
//
// HIVE_CREDENTIAL_STORE selects the backend: "auto" (default) prefers the OS
// store and falls back to the 0600 file, "file" forces the 0600 file without
// ever touching the OS store (CI, no TTY, sandboxed agents where a Keychain
// prompt would hang), and "keychain" forces the OS store and fails on a
// platform without one instead of silently falling back.
package credentials

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DirName is the per-user CLI state directory.
	DirName = ".hive"
	// FileName is the fallback credential file inside DirName.
	FileName = "credentials.json"
	// SchemaVersion is the credential file schema.
	SchemaVersion = 1
	// ServiceName is the OS keychain service identifier.
	ServiceName = "com.fde2e.hive.cli"
	// EnvStore selects the credential backend: auto (default), file, keychain.
	EnvStore = "HIVE_CREDENTIAL_STORE"
)

// Mode is the backend selection carried by HIVE_CREDENTIAL_STORE.
type Mode string

const (
	// ModeAuto prefers the OS credential store and falls back to the 0600 file.
	ModeAuto Mode = "auto"
	// ModeFile forces the 0600 file and never touches the OS credential store.
	ModeFile Mode = "file"
	// ModeKeychain forces the OS credential store and never falls back.
	ModeKeychain Mode = "keychain"
)

// ParseMode normalizes a raw HIVE_CREDENTIAL_STORE value. An empty value means
// ModeAuto; anything else must be auto, file or keychain (case-insensitive,
// surrounding space ignored). Unknown values are rejected instead of silently
// selecting the platform backend: a typo must not reintroduce the Keychain
// prompt that the variable exists to avoid.
func ParseMode(raw string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(ModeAuto):
		return ModeAuto, nil
	case string(ModeFile):
		return ModeFile, nil
	case string(ModeKeychain):
		return ModeKeychain, nil
	default:
		return "", fmt.Errorf("%s 取值无效：%q（可用：auto、file、keychain）", EnvStore, raw)
	}
}

// Credential is the stored material for one profile. Token is the only
// secret; every other field is advisory metadata used by `auth whoami` and
// `auth logout`.
type Credential struct {
	Token     string   `json:"token"`
	TokenID   string   `json:"tokenId,omitempty"`
	Name      string   `json:"name,omitempty"`
	Scopes    []string `json:"scopes,omitempty"`
	ExpiresAt string   `json:"expiresAt,omitempty"`
	Origin    string   `json:"origin,omitempty"`
	CreatedAt string   `json:"createdAt,omitempty"`
}

// Expired reports whether the stored credential has a parseable expiry in the
// past. An empty or malformed expiry is treated as non-expiring (the server
// remains the authority).
func (c Credential) Expired(now time.Time) bool {
	if c.ExpiresAt == "" {
		return false
	}
	parsed, err := time.Parse(time.RFC3339, c.ExpiresAt)
	if err != nil {
		return false
	}
	return !parsed.After(now)
}

// Store is the profile-isolated credential interface.
type Store interface {
	Get(profile string) (Credential, bool, error)
	Set(profile string, credential Credential) error
	Delete(profile string) error
}

// DefaultPath returns the fallback credential file for a home directory.
func DefaultPath(home string) string {
	return filepath.Join(home, DirName, FileName)
}

// platformStoreFactory builds the OS credential backend for the current
// platform (nil when unavailable). Tests replace it to assert which modes touch
// the platform store at all.
var platformStoreFactory = newPlatformStore

// NewDefault builds the hybrid store: platform backend first, 0600 file as
// fallback. home supplies the fallback file location.
func NewDefault(home string) Store {
	file := &FileStore{Path: DefaultPath(home)}
	primary := platformStoreFactory()
	if primary == nil {
		return file
	}
	return &Hybrid{Primary: primary, File: file}
}

// New builds the store for an explicit mode. ModeAuto never fails; ModeKeychain
// fails when this platform has no backend, and ModeFile never constructs the
// platform backend at all.
func New(home string, mode Mode) (Store, error) {
	switch mode {
	case "", ModeAuto:
		return NewDefault(home), nil
	case ModeFile:
		return NewFileStore(DefaultPath(home)), nil
	case ModeKeychain:
		primary := platformStoreFactory()
		if primary == nil {
			return nil, fmt.Errorf("%s=keychain 需要系统凭据后端，但当前平台不可用；请改用 %s=file 或 auto", EnvStore, EnvStore)
		}
		return primary, nil
	default:
		return nil, fmt.Errorf("%s 取值无效：%q（可用：auto、file、keychain）", EnvStore, mode)
	}
}

// NewFromEnv builds the store selected by HIVE_CREDENTIAL_STORE. getenv is
// injected so callers control the lookup (the CLI passes its App environment).
func NewFromEnv(home string, getenv func(string) string) (Store, error) {
	raw := ""
	if getenv != nil {
		raw = getenv(EnvStore)
	}
	mode, err := ParseMode(raw)
	if err != nil {
		return nil, err
	}
	return New(home, mode)
}

// FileStore is the 0600 JSON fallback backend.
type FileStore struct {
	Path string
}

// NewFileStore builds a fallback store at path.
func NewFileStore(path string) *FileStore {
	return &FileStore{Path: path}
}

type fileDocument struct {
	SchemaVersion int                    `json:"schemaVersion"`
	Profiles      map[string]*Credential `json:"profiles"`
}

// Get implements Store.
func (s *FileStore) Get(profile string) (Credential, bool, error) {
	doc, err := s.read()
	if err != nil {
		return Credential{}, false, err
	}
	credential, ok := doc.Profiles[profile]
	if !ok || credential == nil {
		return Credential{}, false, nil
	}
	return *credential, true, nil
}

// Set implements Store.
func (s *FileStore) Set(profile string, credential Credential) error {
	if credential.Token == "" {
		return fmt.Errorf("拒绝写入空令牌")
	}
	doc, err := s.read()
	if err != nil {
		return err
	}
	if doc.Profiles == nil {
		doc.Profiles = map[string]*Credential{}
	}
	stored := credential
	doc.Profiles[profile] = &stored
	doc.SchemaVersion = SchemaVersion
	return s.write(doc)
}

// Delete implements Store. Deleting a missing profile is not an error.
func (s *FileStore) Delete(profile string) error {
	doc, err := s.read()
	if err != nil {
		return err
	}
	if _, ok := doc.Profiles[profile]; !ok {
		return nil
	}
	delete(doc.Profiles, profile)
	if len(doc.Profiles) == 0 {
		if err := os.Remove(s.Path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除凭据文件失败：%w", err)
		}
		return nil
	}
	return s.write(doc)
}

func (s *FileStore) read() (fileDocument, error) {
	doc := fileDocument{SchemaVersion: SchemaVersion, Profiles: map[string]*Credential{}}
	data, err := os.ReadFile(s.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return doc, nil
		}
		return doc, fmt.Errorf("读取凭据文件失败（%s）：%w", s.Path, err)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, fmt.Errorf("凭据文件无效（%s）：不是合法 JSON，请重新运行 hive auth login", s.Path)
	}
	if doc.SchemaVersion != SchemaVersion {
		return doc, fmt.Errorf("凭据文件版本不受支持（%s，schemaVersion=%d）", s.Path, doc.SchemaVersion)
	}
	if doc.Profiles == nil {
		doc.Profiles = map[string]*Credential{}
	}
	for profile, credential := range doc.Profiles {
		if credential == nil || credential.Token == "" {
			delete(doc.Profiles, profile)
		}
	}
	return doc, nil
}

func (s *FileStore) write(doc fileDocument) error {
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建凭据目录失败（%s）：%w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil && !os.IsPermission(err) {
		return fmt.Errorf("设置凭据目录权限失败（%s）：%w", dir, err)
	}
	payload, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("编码凭据失败：%w", err)
	}
	payload = append(payload, '\n')

	tmp, err := os.CreateTemp(dir, ".credentials-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时凭据文件失败：%w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置凭据权限失败：%w", err)
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入凭据失败：%w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步凭据失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时凭据失败：%w", err)
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		return fmt.Errorf("替换凭据文件失败（%s）：%w", s.Path, err)
	}
	return nil
}

// Hybrid prefers the OS credential store and falls back to the 0600 file.
// Reads also consult the file when the primary backend has no entry, which
// keeps credentials reachable after a desktop session loses its keyring.
type Hybrid struct {
	Primary Store
	File    *FileStore
}

// Get implements Store.
func (h *Hybrid) Get(profile string) (Credential, bool, error) {
	var primaryErr error
	if h.Primary != nil {
		credential, ok, err := h.Primary.Get(profile)
		if err == nil && ok {
			return credential, true, nil
		}
		primaryErr = err
	}
	credential, ok, err := h.File.Get(profile)
	if err != nil {
		return Credential{}, false, err
	}
	if ok {
		return credential, true, nil
	}
	if primaryErr != nil {
		return Credential{}, false, primaryErr
	}
	return Credential{}, false, nil
}

// Set implements Store. It removes any stale fallback copy after a successful
// primary write, and deletes a stale primary entry when falling back.
func (h *Hybrid) Set(profile string, credential Credential) error {
	if h.Primary != nil {
		if err := h.Primary.Set(profile, credential); err == nil {
			_ = h.File.Delete(profile)
			return nil
		}
		// Best effort: a stale keychain entry must not shadow the fresh file
		// copy on the next read.
		_ = h.Primary.Delete(profile)
	}
	return h.File.Set(profile, credential)
}

// Delete implements Store and clears both backends.
func (h *Hybrid) Delete(profile string) error {
	var firstErr error
	if h.Primary != nil {
		if err := h.Primary.Delete(profile); err != nil {
			firstErr = err
		}
	}
	if err := h.File.Delete(profile); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}
