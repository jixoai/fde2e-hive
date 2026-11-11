//go:build darwin

package credentials

import (
	"fmt"
	"os/exec"
	"strings"
)

// newPlatformStore returns the macOS Keychain backend (generic password items
// managed through the /usr/bin/security CLI), or nil when unavailable.
func newPlatformStore() Store {
	if _, err := exec.LookPath("security"); err != nil {
		return nil
	}
	return &securityStore{runner: execRunner{}, service: ServiceName}
}

type securityStore struct {
	runner  runner
	service string
}

func (s *securityStore) Get(profile string) (Credential, bool, error) {
	result := s.runner.Run("security", []string{
		"find-generic-password", "-s", s.service, "-a", profile, "-w",
	}, nil)
	if result.err != nil {
		if exitCodeOf(result.err) == 44 || strings.Contains(string(result.stderr), "could not be found") {
			return Credential{}, false, nil
		}
		return Credential{}, false, fmt.Errorf("系统钥匙串读取失败（security 退出码 %d）", exitCodeOf(result.err))
	}
	return decodeCredential(result.stdout)
}

func (s *securityStore) Set(profile string, credential Credential) error {
	payload, err := encodeCredential(credential)
	if err != nil {
		return err
	}
	result := s.runner.Run("security", []string{
		"add-generic-password", "-U", "-s", s.service, "-a", profile, "-w", string(payload),
	}, nil)
	if result.err != nil {
		return fmt.Errorf("系统钥匙串写入失败（security 退出码 %d）", exitCodeOf(result.err))
	}
	return nil
}

func (s *securityStore) Delete(profile string) error {
	result := s.runner.Run("security", []string{
		"delete-generic-password", "-s", s.service, "-a", profile,
	}, nil)
	if result.err != nil {
		if exitCodeOf(result.err) == 44 || strings.Contains(string(result.stderr), "could not be found") {
			return nil
		}
		return fmt.Errorf("系统钥匙串删除失败（security 退出码 %d）", exitCodeOf(result.err))
	}
	return nil
}
