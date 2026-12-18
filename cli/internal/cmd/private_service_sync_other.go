//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris

package cmd

// Some supported targets do not provide directory fsync through os.File.Sync.
// Critical file contents are still synced before the containing directory is
// atomically replaced.
func syncPrivateDirectory(string) error { return nil }
