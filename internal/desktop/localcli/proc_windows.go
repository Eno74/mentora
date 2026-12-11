package localcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// tree is a started program and everything it starts: a Windows job object.
// The job is set to kill its processes when its last handle closes, so they
// also end when this process dies.
type tree struct {
	cmd *exec.Cmd
	job windows.Handle // 0 when no job could be made: only the program is killed
}

// start starts the program suspended, without a console window, puts it in a
// new job before it runs a single instruction (so nothing it starts escapes
// the job), and lets it run.
func start(cmd *exec.Cmd) (*tree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_SUSPENDED,
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	t := &tree{cmd: cmd}
	pid := uint32(cmd.Process.Pid)
	if job, err := newJob(pid); err == nil {
		t.job = job
	}
	if err := resume(pid); err != nil {
		t.kill()
		_ = cmd.Wait()
		t.close()
		return nil, err
	}
	return t, nil
}

func newJob(pid uint32) (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// resume lets every thread of a process started suspended run (there is one).
func resume(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	resumed := 0
	for err = windows.Thread32First(snap, &entry); err == nil; err = windows.Thread32Next(snap, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(thread)
		windows.CloseHandle(thread)
		if err != nil {
			return err
		}
		resumed++
	}
	if resumed == 0 {
		return windows.ERROR_NOT_FOUND
	}
	return nil
}

// kill ends every process of the job.
func (t *tree) kill() {
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
		return
	}
	_ = t.cmd.Process.Kill()
}

func (t *tree) close() {
	if t.job != 0 {
		windows.CloseHandle(t.job)
		t.job = 0
	}
}

// openWindow runs the program in a console window of its own, which stays
// open when the program ends so its last words can be read. It returns as
// soon as the window is up.
func openWindow(path string, args []string) error {
	// cmd.exe reads this line: a path with its special characters is not
	// put there. args are fixed words of this package.
	if strings.ContainsAny(path, "\"%^&|<>!\r\n") {
		return ErrNoWindow
	}
	line := `"` + path + `"`
	for _, a := range args {
		line += " " + a
	}
	comspec := os.Getenv("ComSpec")
	if !filepath.IsAbs(comspec) {
		comspec = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	}
	cmd := exec.Command(comspec)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `cmd.exe /d /k "` + line + `"`,
		CreationFlags: windows.CREATE_NEW_CONSOLE,
	}
	cmd.Env = environment()
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
