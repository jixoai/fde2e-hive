//go:build !darwin && !linux && !windows

package credentials

// newPlatformStore has no native backend on this platform; NewDefault falls
// back to the 0600 credential file.
func newPlatformStore() Store {
	return nil
}
