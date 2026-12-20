//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris && !windows

package cmd

import "os/exec"

func configureServiceProcessGroup(*exec.Cmd) {}

func attachServiceProcessGroup(*exec.Cmd) error { return nil }

func releaseServiceProcessGroup(*exec.Cmd) {}

func killServiceProcessGroup(command *exec.Cmd) {
	if command.Process != nil {
		_ = command.Process.Kill()
	}
}
