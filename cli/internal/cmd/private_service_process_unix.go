//go:build aix || darwin || dragonfly || freebsd || illumos || ios || linux || netbsd || openbsd || solaris

package cmd

import (
	"os/exec"
	"syscall"
)

func attachServiceProcessGroup(*exec.Cmd) error { return nil }

func releaseServiceProcessGroup(*exec.Cmd) {}

func configureServiceProcessGroup(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killServiceProcessGroup(command *exec.Cmd) {
	if command.Process == nil {
		return
	}
	if err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL); err != nil {
		_ = command.Process.Kill()
	}
}
