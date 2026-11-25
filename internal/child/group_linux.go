package child

import (
	"errors"
	"os"
	"syscall"
)

// ownGroup starts the program as the leader of a new process group, so that
// it and its descendants can be killed as one, and has the kernel kill it if
// this process dies before it.
func ownGroup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// killGroup kills every process of the group led by pid.
func killGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
