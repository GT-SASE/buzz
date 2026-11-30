//go:build windows

package main

import (
	"context"
	"os/exec"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// start runs cmd, and arranges that the whole tree it grows, not only the
// child, is ended when the context ends: taskkill follows the parent links of
// the processes alive at that moment. (A job object per command would race with
// the child's own first children, which are born before the child can be put in
// it.) The returned function does nothing: a process id is not safe to kill
// once the command has ended, because Windows reuses it.
func start(cmd *exec.Cmd) (func(), error) {
	cmd.Cancel = func() error { return killTree(cmd.Process.Pid) }
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {}, nil
}

func killTree(pid int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run() //nolint:gosec // a fixed program and a process id
}

// containDescendants puts this process in a job object that ends every process
// in it when the job closes, which is when this process ends, however it ends.
// The processes this server starts afterwards, and theirs, are born in the job,
// so none outlives the server. A server that cannot be put in a job (one that is
// already in a job that forbids it) runs without.
func containDescendants() {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil { //nolint:gosec // the structure the call documents
		_ = windows.CloseHandle(job)
		return
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		_ = windows.CloseHandle(job)
	}
	// The job's handle stays open for the life of the process: it is the lease.
}
