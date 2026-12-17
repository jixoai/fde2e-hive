//go:build windows

package cmd

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

const privateWindowsFileAllAccess = 0x001F01FF

func protectPrivateDirectoryACL(path string) error {
	return protectWindowsPrivatePath(path, true)
}

func protectPrivateFileACL(path string) error {
	return protectWindowsPrivatePath(path, false)
}

func protectWindowsPrivatePath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || directory && !info.IsDir() || !directory && !info.Mode().IsRegular() {
		return fmt.Errorf("private signing path must be a real %s", map[bool]string{true: "directory", false: "file"}[directory])
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("resolve current Windows user SID: %w", err)
	}
	inheritance := uint32(0)
	if directory {
		inheritance = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	entries := []windows.EXPLICIT_ACCESS{{
		AccessPermissions: privateWindowsFileAllAccess,
		AccessMode:        windows.SET_ACCESS,
		Inheritance:       inheritance,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid),
		},
	}}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return fmt.Errorf("build private Windows ACL: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION,
		user.User.Sid,
		nil,
		acl,
		nil,
	); err != nil {
		return fmt.Errorf("apply current-user-only Windows ACL: %w", err)
	}
	return nil
}

func privateDirectoryIsProtected(info os.FileInfo, path string) bool {
	return info.IsDir() && info.Mode()&os.ModeSymlink == 0 && windowsPrivatePathACLIsCurrentUserOnly(path, true)
}

func privateFileIsProtected(info os.FileInfo, path string) bool {
	return info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 && windowsPrivatePathACLIsCurrentUserOnly(path, false)
}

func windowsPrivatePathACLIsCurrentUserOnly(path string, directory bool) bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return false
	}
	control, _, err := descriptor.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return false
	}
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		return false
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil || ace == nil {
		return false
	}
	expectedFlags := uint8(0)
	if directory {
		expectedFlags = windows.CONTAINER_INHERIT_ACE | windows.OBJECT_INHERIT_ACE
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != expectedFlags || ace.Mask != privateWindowsFileAllAccess {
		return false
	}
	aceSID := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	return aceSID.Equals(user.User.Sid)
}
