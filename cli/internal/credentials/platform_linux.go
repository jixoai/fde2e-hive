//go:build linux

package credentials

import (
	"fmt"
	"os/exec"
)

// newPlatformStore returns the Linux secret-service backend (secret-tool), or
// nil when the tool is not installed.
func newPlatformStore() Store {
	if _, err := exec.LookPath("secret-tool"); err != nil {
		return nil
	}
	return &secretToolStore{runner: execRunner{}, service: ServiceName}
}

type secretToolStore struct {
	runner  runner
	service string
}

func (s *secretToolStore) Get(profile string) (Credential, bool, error) {
	result := s.runner.Run("secret-tool", []string{
		"lookup", "service", s.service, "account", profile,
	}, nil)
	if result.err != nil {
		if exitCodeOf(result.err) == 1 {
			return Credential{}, false, nil
		}
		return Credential{}, false, fmt.Errorf("系统密钥环读取失败（secret-tool 退出码 %d）", exitCodeOf(result.err))
	}
	return decodeCredential(result.stdout)
}

func (s *secretToolStore) Set(profile string, credential Credential) error {
	payload, err := encodeCredential(credential)
	if err != nil {
		return err
	}
	result := s.runner.Run("secret-tool", []string{
		"store", "--label", "Hive CLI (" + profile + ")",
		"service", s.service, "account", profile,
	}, payload)
	if result.err != nil {
		return fmt.Errorf("系统密钥环写入失败（secret-tool 退出码 %d）", exitCodeOf(result.err))
	}
	return nil
}

func (s *secretToolStore) Delete(profile string) error {
	result := s.runner.Run("secret-tool", []string{
		"clear", "service", s.service, "account", profile,
	}, nil)
	if result.err != nil {
		if exitCodeOf(result.err) == 1 {
			return nil
		}
		return fmt.Errorf("系统密钥环删除失败（secret-tool 退出码 %d）", exitCodeOf(result.err))
	}
	return nil
}
