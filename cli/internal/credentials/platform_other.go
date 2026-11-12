//go:build !darwin && !linux && !windows

package credentials

// newPlatformStore has no native backend on this platform; NewDefault (auto
// mode) falls back to the 0600 credential file, while HIVE_CREDENTIAL_STORE=
// keychain reports an error instead of falling back.
func newPlatformStore() Store {
	return nil
}
