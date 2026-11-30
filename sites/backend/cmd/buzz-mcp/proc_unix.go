//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// start runs cmd in a process group of its own, and returns the function that
// kills the whole group: the child and every process it started that has not
// left the group. The group is also killed when the context ends, which a bare
// Kill of the child would not do for a grandchild that keeps the output open.
// kill may be called more than once; a group with no member left is no error.
func start(cmd *exec.Cmd) (kill func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	killGroup := func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	cmd.Cancel = func() error { killGroup(); return nil }
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return killGroup, nil
}

// containDescendants does nothing here: a group is ended by its own kill, and a
// server that dies leaves what it started, as the TypeScript server did.
func containDescendants() {}
