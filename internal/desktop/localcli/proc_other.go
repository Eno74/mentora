//go:build !windows

package localcli

import (
	"os/exec"
	"syscall"
)

// tree is a started program and everything it starts: a process group.
type tree struct{ pid int }

// start starts the program as the leader of a new process group.
func start(cmd *exec.Cmd) (*tree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &tree{pid: cmd.Process.Pid}, nil
}

// kill kills every process of the group.
func (t *tree) kill() { _ = syscall.Kill(-t.pid, syscall.SIGKILL) }

func (t *tree) close() {}

// openWindow: the desktop app runs on Windows. Elsewhere (a developer's
// machine) the user types the command in a terminal.
func openWindow(string, []string) error { return ErrNoWindow }
