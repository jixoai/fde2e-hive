package cmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	serviceLocalArtifactRetention = 14 * 24 * time.Hour
	serviceLocalGCBatchSize       = 64
)

type serviceArtifactCleaner struct {
	workDir string
	dir     *os.File
}

func newServiceArtifactCleaner(app *App, profile string) (*serviceArtifactCleaner, error) {
	workDir, err := privateServiceDir(app, profile, "jobs")
	if err != nil {
		return nil, err
	}
	return &serviceArtifactCleaner{workDir: workDir}, nil
}

func (g *serviceArtifactCleaner) close() error {
	if g == nil || g.dir == nil {
		return nil
	}
	err := g.dir.Close()
	g.dir = nil
	return err
}

// cleanBatch scans at most limit directory entries and removes only recognized
// job artifacts older than the task retention period. Keeping an open directory
// cursor lets repeated batches make progress without loading an unbounded
// directory listing into memory.
func (g *serviceArtifactCleaner) cleanBatch(now time.Time, limit int) (int, error) {
	if g == nil || limit < 1 {
		return 0, nil
	}
	info, err := os.Lstat(g.workDir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || !privateDirectoryIsProtected(info, g.workDir) {
		return 0, errors.New("service job directory is unsafe")
	}
	resolvedWorkDir, err := filepath.EvalSymlinks(g.workDir)
	if err != nil {
		return 0, err
	}
	g.workDir = resolvedWorkDir
	if err := validateServiceWorkingDirectoryPath(g.workDir); err != nil {
		return 0, errors.New("service job directory path is unsafe")
	}
	if g.dir == nil {
		g.dir, err = os.Open(g.workDir)
		if err != nil {
			return 0, err
		}
	}
	entries, readErr := g.dir.ReadDir(limit)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return 0, readErr
	}
	removed := 0
	cutoff := now.Add(-serviceLocalArtifactRetention)
	for _, entry := range entries {
		if !isPrivateServiceJobArtifactName(entry.Name()) {
			continue
		}
		path := filepath.Join(g.workDir, entry.Name())
		fileInfo, statErr := os.Lstat(path)
		if errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return removed, statErr
		}
		if !fileInfo.Mode().IsRegular() && fileInfo.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if fileInfo.Mode()&os.ModeSymlink == 0 && (fileInfo.ModTime().After(cutoff) || fileInfo.ModTime().Equal(cutoff)) {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		removed++
	}
	if errors.Is(readErr, io.EOF) {
		if err := g.close(); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func isPrivateServiceJobArtifactName(name string) bool {
	suffixes := []string{
		".output.manifest.json",
		".notary-state.json.artifact.dmg",
		".notary-state.json.artifact.pkg",
		".output.tmp.apk",
		".output.tmp.dmg",
		".output.tmp.pkg",
		".output.tmp.zip",
		".notary-state.json",
		".output.tmp",
		".input",
		".output",
	}
	for _, suffix := range suffixes {
		if strings.HasSuffix(name, suffix) && signingKeyIDPattern.MatchString(strings.TrimSuffix(name, suffix)) {
			return true
		}
	}
	return false
}
