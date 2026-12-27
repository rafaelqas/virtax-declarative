//go:build !windows

package acceptance

import (
	"os/exec"
	"syscall"
)

func grouped(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// interrupt reaches the CLI and its plugins together, as Ctrl-C in a terminal does.
func interrupt(cmd *exec.Cmd) error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGINT) }
