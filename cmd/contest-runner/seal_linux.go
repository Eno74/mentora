package main

import "syscall"

// seal makes this process's environment and memory unreadable to other
// processes of the same user. The Claude CLI runs as that user; without this
// it could read the dashboard token and the API key out of
// /proc/<pid>/environ, although neither is ever passed to it.
func seal() error {
	const prSetDumpable = 4
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0); errno != 0 {
		return errno
	}
	return nil
}
