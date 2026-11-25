//go:build unix && !linux

package child

import (
	"errors"
	"os"
	"syscall"
)

// ownGroup starts the program as the leader of a new process group, so that
// it and its descendants can be killed as one.
func ownGroup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// killGroup kills every process of the group led by pid.
func killGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
