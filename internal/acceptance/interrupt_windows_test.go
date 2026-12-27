package acceptance

import (
	"os/exec"
	"syscall"
)

// A group of its own can be interrupted without interrupting the test.
func grouped(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// interrupt is Ctrl-Break, which Go programs receive as os.Interrupt.
func interrupt(cmd *exec.Cmd) error {
	ok, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent").Call(1, uintptr(cmd.Process.Pid))
	if ok == 0 {
		return err
	}
	return nil
}
