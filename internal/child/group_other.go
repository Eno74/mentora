//go:build !unix

package child

import (
	"os"
	"syscall"
)

// Off Unix there are no process groups: only the program itself is killed.
// The services run on Linux; other systems only build the code.
func ownGroup() *syscall.SysProcAttr { return nil }

func killGroup(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
