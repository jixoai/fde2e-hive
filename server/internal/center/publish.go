package center

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrPublishUnconfigured is returned when CENTER_PUBLISH_DIR is empty: the
// admin console still manages registry rows, but publishing answers 503 with
// a readable hint.
var ErrPublishUnconfigured = errors.New("center: publish directory not configured")

// Publisher writes the additive static bundle into a mounted center root.
//
// Layout (all additive; CI-generated api/v1/manifest and icons index entries
// for catalog apps are merged, never dropped):
//
//	api/v1/app-public/<key>.json
//	api/v1/app-public/index.json
//	icons/<key>/<size>.png          (name route, no-cache)
//	icons/<sha256>/<size>.png       (content-addressed, immutable)
//	icons/index.json                (merged with existing entries)
type Publisher struct {
	dir string
	now func() time.Time
}

// NewPublisher builds a publisher for dir ("" = unconfigured).
func NewPublisher(dir string) *Publisher {
	return &Publisher{dir: strings.TrimSpace(dir), now: func() time.Time { return time.Now().UTC() }}
}

// Configured reports whether a publish directory is available.
func (p *Publisher) Configured() bool { return p != nil && p.dir != "" }

// Dir returns the configured root ("" when unconfigured).
func (p *Publisher) Dir() string {
	if p == nil {
		return ""
	}
	return p.dir
}

// NormalizeRoot cleans and validates the publish root; it refuses paths that
// do not exist (mount point must be prepared by ops) so a typo cannot create
// an unrelated directory tree.
func (p *Publisher) checkRoot() error {
	if !p.Configured() {
		return ErrPublishUnconfigured
	}
	info, err := os.Stat(p.dir)
	if err != nil {
		return fmt.Errorf("center publish dir unavailable: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("center publish dir is not a directory")
	}
	return nil
}

// PublishedApp is the outcome of PublishApp.
type PublishedApp struct {
	Key       string `json:"key"`
	Path      string `json:"path"` // relative to the center root
	Bytes     int    `json:"bytes"`
	UpdatedAt string `json:"updatedAt"`
}

// PublishApp writes api/v1/app-public/<key>.json and refreshes the index.
func (p *Publisher) PublishApp(doc PublicAppDocument) (*PublishedApp, error) {
	if err := p.checkRoot(); err != nil {
		return nil, err
	}
	if err := ValidateAppKey(doc.Key); err != nil {
		return nil, err
	}
	doc = doc.normalized()
	if doc.Version == 0 {
		doc.Version = 1
	}
	if doc.UpdatedAt.IsZero() {
		doc.UpdatedAt = p.now()
	}
	payload, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')
	rel := filepath.ToSlash(filepath.Join("api", "v1", "app-public", doc.Key+".json"))
	if err := writeFileAtomic(filepath.Join(p.dir, filepath.FromSlash(rel)), payload, 0o644); err != nil {
		return nil, err
	}
	if err := p.rebuildPublicIndex(); err != nil {
		return nil, err
	}
	return &PublishedApp{Key: doc.Key, Path: "/" + rel, Bytes: len(payload), UpdatedAt: doc.UpdatedAt.Format(time.RFC3339)}, nil
}

// PublishIcon writes the name-route ladder, the content-addressed ladder, and
// merges the key into icons/index.json. Generated is the output of ProcessIcon.
func (p *Publisher) PublishIcon(key, name string, generated *GeneratedIcon) (*PublishedApp, error) {
	if err := p.checkRoot(); err != nil {
		return nil, err
	}
	if err := ValidateAppKey(key); err != nil {
		return nil, err
	}
	if err := ValidateIconName(name); err != nil {
		return nil, err
	}
	if generated == nil || len(generated.Sizes) != len(Sizes) || generated.IconSha256 == "" {
		return nil, errors.New("center: generated icon is incomplete")
	}
	// Write content-addressed ladder first (immutable), then the stable name
	// route so readers never observe a name route pointing at missing bytes.
	for _, size := range Sizes {
		data := generated.Sizes[size]
		if len(data) == 0 {
			return nil, fmt.Errorf("center: missing %d px icon", size)
		}
		hashPath := filepath.Join(p.dir, "icons", generated.IconSha256, fmt.Sprintf("%d.png", size))
		if err := writeFileAtomic(hashPath, data, 0o644); err != nil {
			return nil, err
		}
	}
	total := 0
	for _, size := range Sizes {
		data := generated.Sizes[size]
		namePath := filepath.Join(p.dir, "icons", key, fmt.Sprintf("%d.png", size))
		if err := writeFileAtomic(namePath, data, 0o644); err != nil {
			return nil, err
		}
		total += len(data)
	}
	if err := p.mergeIconIndex(key, IconEntry{
		Name:         strings.TrimSpace(name),
		Sha256:       generated.IconSha256,
		MasterSha256: generated.MasterSha256,
		Sizes:        append([]int(nil), Sizes...),
	}); err != nil {
		return nil, err
	}
	return &PublishedApp{
		Key:       key,
		Path:      fmt.Sprintf("/icons/%s/{16..1024}.png (%s)", key, generated.IconSha256[:12]),
		Bytes:     total,
		UpdatedAt: p.now().Format(time.RFC3339),
	}, nil
}

// rebuildPublicIndex reads every app-public JSON into a sorted index.
func (p *Publisher) rebuildPublicIndex() error {
	dir := filepath.Join(p.dir, "api", "v1", "app-public")
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	apps := make([]PublicAppDocument, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || entry.Name() == "index.json" {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(dir, entry.Name()))
		if readErr != nil {
			return readErr
		}
		var doc PublicAppDocument
		if jsonErr := json.Unmarshal(raw, &doc); jsonErr != nil {
			return fmt.Errorf("center: invalid app-public json %s: %w", entry.Name(), jsonErr)
		}
		apps = append(apps, doc.normalized())
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Key < apps[j].Key })
	index := PublicAppIndex{Version: 1, GeneratedAt: p.now(), Apps: apps}
	payload, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return writeFileAtomic(filepath.Join(dir, "index.json"), payload, 0o644)
}

// mergeIconIndex merges one entry into the existing icons/index.json (keeping
// every CI-generated and previously published entry) and writes it atomically.
func (p *Publisher) mergeIconIndex(key string, entry IconEntry) error {
	path := filepath.Join(p.dir, "icons", "index.json")
	index := IconIndex{Version: 1, Sizes: append([]int(nil), Sizes...), Apps: map[string]IconEntry{}}
	if raw, err := os.ReadFile(path); err == nil {
		var existing IconIndex
		if jsonErr := json.Unmarshal(raw, &existing); jsonErr == nil && existing.Apps != nil {
			index.Apps = existing.Apps
			if len(existing.Sizes) > 0 {
				index.Sizes = existing.Sizes
			}
			if existing.Version > 0 {
				index.Version = existing.Version
			}
		}
	}
	index.Apps[key] = entry
	// Ensure the content-addressed hash entry used by /icons/<sha>/<size>.png
	// is discoverable too? The index maps app keys only (catalog contract);
	// the hash route does not need an index entry.
	payload, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return writeFileAtomic(path, payload, 0o644)
}

// IconSetHash computes the canonical IconSet hash from a size->PNG map (test helper).
func IconSetHash(sizes map[int][]byte) string {
	hash := sha256.New()
	for _, size := range Sizes {
		hash.Write(filterPNGForHash(sizes[size]))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// writeFileAtomic writes via a same-directory temp file + rename so a reader
// never sees partial JSON/PNG bytes.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
