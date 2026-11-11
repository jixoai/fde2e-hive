//go:build windows

package credentials

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	credentialTypeGeneric              = 1
	credentialPersistLocalMachine      = 2
	windowsErrorNotFound          uint = 1168
)

// winFiletime mirrors FILETIME. It is defined locally so the struct layout is
// independent of syscall build details.
type winFiletime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

// winCredential mirrors the Windows CREDENTIAL structure (wincred.h). Field
// order and pointer alignment must not change.
type winCredential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        winFiletime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

var (
	advapi32DLL    = syscall.NewLazyDLL("advapi32.dll")
	procCredReadW  = advapi32DLL.NewProc("CredReadW")
	procCredWriteW = advapi32DLL.NewProc("CredWriteW")
	procCredDelete = advapi32DLL.NewProc("CredDeleteW")
	procCredFree   = advapi32DLL.NewProc("CredFree")
)

// newPlatformStore returns the Windows Credential Manager backend. cmdkey
// cannot read passwords back, so the native CredRead/CredWrite API is used
// instead; the storage location is the same Windows Credential Manager.
func newPlatformStore() Store {
	return &windowsStore{service: ServiceName}
}

type windowsStore struct {
	service string
}

func (s *windowsStore) target(profile string) string {
	return s.service + ":" + profile
}

func (s *windowsStore) Get(profile string) (Credential, bool, error) {
	target, err := syscall.UTF16PtrFromString(s.target(profile))
	if err != nil {
		return Credential{}, false, fmt.Errorf("凭据目标名无效")
	}
	var credential *winCredential
	ok, _, callErr := procCredReadW.Call(
		uintptr(unsafe.Pointer(target)),
		credentialTypeGeneric,
		0,
		uintptr(unsafe.Pointer(&credential)),
	)
	if ok == 0 {
		if errno, isErrno := callErr.(syscall.Errno); isErrno && uint(errno) == windowsErrorNotFound {
			return Credential{}, false, nil
		}
		return Credential{}, false, fmt.Errorf("Windows 凭据管理器读取失败（错误码 %v）", callErr)
	}
	if credential == nil {
		return Credential{}, false, nil
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(credential)))
	if credential.CredentialBlobSize == 0 || credential.CredentialBlob == nil {
		return Credential{}, false, nil
	}
	blob := unsafe.Slice(credential.CredentialBlob, credential.CredentialBlobSize)
	return decodeCredential(blob)
}

func (s *windowsStore) Set(profile string, credential Credential) error {
	payload, err := encodeCredential(credential)
	if err != nil {
		return err
	}
	target, err := syscall.UTF16PtrFromString(s.target(profile))
	if err != nil {
		return fmt.Errorf("凭据目标名无效")
	}
	userName, err := syscall.UTF16PtrFromString("hive-cli")
	if err != nil {
		return fmt.Errorf("凭据用户名无效")
	}
	blob := make([]byte, len(payload))
	copy(blob, payload)
	var blobPtr *byte
	if len(blob) > 0 {
		blobPtr = &blob[0]
	}
	stored := winCredential{
		Type:               credentialTypeGeneric,
		TargetName:         target,
		CredentialBlobSize: uint32(len(blob)),
		CredentialBlob:     blobPtr,
		Persist:            credentialPersistLocalMachine,
		UserName:           userName,
	}
	ok, _, callErr := procCredWriteW.Call(uintptr(unsafe.Pointer(&stored)), 0)
	if ok == 0 {
		return fmt.Errorf("Windows 凭据管理器写入失败（错误码 %v）", callErr)
	}
	return nil
}

func (s *windowsStore) Delete(profile string) error {
	target, err := syscall.UTF16PtrFromString(s.target(profile))
	if err != nil {
		return fmt.Errorf("凭据目标名无效")
	}
	ok, _, callErr := procCredDelete.Call(
		uintptr(unsafe.Pointer(target)),
		credentialTypeGeneric,
		0,
	)
	if ok == 0 {
		if errno, isErrno := callErr.(syscall.Errno); isErrno && uint(errno) == windowsErrorNotFound {
			return nil
		}
		return fmt.Errorf("Windows 凭据管理器删除失败（错误码 %v）", callErr)
	}
	return nil
}
