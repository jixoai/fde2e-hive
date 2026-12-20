//go:build windows

package cmd

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var serviceProcessJobs = struct {
	sync.Mutex
	jobs map[int]windows.Handle
}{jobs: make(map[int]windows.Handle)}

func configureServiceProcessGroup(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_SUSPENDED}
}

func attachServiceProcessGroup(command *exec.Cmd) error {
	if command == nil || command.Process == nil {
		return fmt.Errorf("process handle is unavailable")
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("create Windows Job Object: %w", err)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(job)
		return fmt.Errorf("configure Windows Job Object: %w", err)
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(command.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return fmt.Errorf("open suspended service process: %w", err)
	}
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		_ = windows.CloseHandle(process)
		_ = windows.CloseHandle(job)
		return fmt.Errorf("assign service process to Windows Job Object: %w", err)
	}
	_ = windows.CloseHandle(process)
	serviceProcessJobs.Lock()
	serviceProcessJobs.jobs[command.Process.Pid] = job
	serviceProcessJobs.Unlock()
	if err := resumeServiceProcess(command.Process.Pid); err != nil {
		serviceProcessJobs.Lock()
		delete(serviceProcessJobs.jobs, command.Process.Pid)
		serviceProcessJobs.Unlock()
		_ = windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
		return fmt.Errorf("resume isolated service process: %w", err)
	}
	return nil
}

func resumeServiceProcess(processID int) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err := windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != uint32(processID) {
			continue
		}
		thread, openErr := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if openErr != nil {
			continue
		}
		_, resumeErr := windows.ResumeThread(thread)
		_ = windows.CloseHandle(thread)
		if resumeErr == nil {
			return nil
		}
	}
	return fmt.Errorf("suspended service process main thread was not found")
}

func killServiceProcessGroup(command *exec.Cmd) {
	if command == nil || command.Process == nil {
		return
	}
	serviceProcessJobs.Lock()
	job := serviceProcessJobs.jobs[command.Process.Pid]
	serviceProcessJobs.Unlock()
	if job != 0 {
		_ = windows.TerminateJobObject(job, 1)
	}
	_ = command.Process.Kill()
}

func releaseServiceProcessGroup(command *exec.Cmd) {
	if command == nil || command.Process == nil {
		return
	}
	serviceProcessJobs.Lock()
	job := serviceProcessJobs.jobs[command.Process.Pid]
	delete(serviceProcessJobs.jobs, command.Process.Pid)
	serviceProcessJobs.Unlock()
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
}
