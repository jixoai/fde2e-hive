package credentials

import (
	"bytes"
	"errors"
	"os/exec"
)

// runResult is the outcome of one external credential-store command. Stderr is
// kept for classification only; callers must never include it verbatim in
// user-facing errors (it could echo environment details).
type runResult struct {
	stdout []byte
	stderr []byte
	err    error
}

type runner interface {
	Run(name string, args []string, stdin []byte) runResult
}

type execRunner struct{}

func (execRunner) Run(name string, args []string, stdin []byte) runResult {
	command := exec.Command(name, args...)
	if stdin != nil {
		command.Stdin = bytes.NewReader(stdin)
	}
	stdout, err := command.Output()
	result := runResult{stdout: stdout, err: err}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.stderr = exitErr.Stderr
	}
	return result
}

// exitCodeOf returns the process exit code, or -1 when the command did not
// start or was killed by a signal.
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}
