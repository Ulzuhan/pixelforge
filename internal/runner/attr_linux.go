package runner

import "syscall"

// procAttr puts the child in its own process group, and kills it if the
// server dies first.
func procAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
