//go:build windows

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateSigningACLRestrictsDirectoryAndFileToCurrentUser(t *testing.T) {
	root, err := os.MkdirTemp("", "hive-private-acl-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	if err := protectPrivateDirectoryACL(root); err != nil {
		t.Fatalf("protect private directory: %v", err)
	}
	directoryInfo, err := os.Lstat(root)
	if err != nil || !privateDirectoryIsProtected(directoryInfo, root) {
		t.Fatalf("directory ACL verification failed: info=%v error=%v", directoryInfo, err)
	}
	directorySD, err := windows.GetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	userSID := user.User.Sid.String()
	directorySDDL := directorySD.String()
	if !strings.Contains(directorySDDL, "D:P") || !strings.Contains(directorySDDL, userSID) || strings.Contains(directorySDDL, "S-1-1-0") || strings.Contains(directorySDDL, "S-1-5-32-545") {
		t.Fatalf("directory ACL is not protected for only the current user: %s", directorySDDL)
	}
	privateFile := filepath.Join(root, "key.json")
	if err := os.WriteFile(privateFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := protectPrivateFileACL(privateFile); err != nil {
		t.Fatalf("protect private file: %v", err)
	}
	fileInfo, err := os.Lstat(privateFile)
	if err != nil || !privateFileIsProtected(fileInfo, privateFile) {
		t.Fatalf("file ACL verification failed: info=%v error=%v", fileInfo, err)
	}
	fileSD, err := windows.GetNamedSecurityInfo(privateFile, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	fileSDDL := fileSD.String()
	if !strings.Contains(fileSDDL, "D:P") || !strings.Contains(fileSDDL, userSID) || strings.Contains(fileSDDL, "S-1-1-0") || strings.Contains(fileSDDL, "S-1-5-32-545") {
		t.Fatalf("file ACL is not protected for only the current user: %s", fileSDDL)
	}
}
