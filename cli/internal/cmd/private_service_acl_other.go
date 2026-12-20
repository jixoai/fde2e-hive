//go:build !windows

package cmd

import (
	"os"
)

func protectPrivateDirectoryACL(string) error { return nil }

func protectPrivateFileACL(string) error { return nil }

func privateDirectoryIsProtected(info os.FileInfo, _ string) bool {
	return info.IsDir() && info.Mode().Perm() == 0o700
}

func privateFileIsProtected(info os.FileInfo, _ string) bool {
	return info.Mode().IsRegular() && info.Mode().Perm() == 0o600
}
