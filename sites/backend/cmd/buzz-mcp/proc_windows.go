//go:build windows

package main

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// jobTree is a job object that holds one command and everything it starts.
type jobTree struct {
	mu  sync.Mutex
	job windows.Handle
}

// kill ends every process in the job and releases it. It may be called more than
// once, and from the context's goroutine and the caller's at the same time.
func (j *jobTree) kill() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.job != 0 {
		_ = windows.TerminateJobObject(j.job, 1)
		_ = windows.CloseHandle(j.job)
		j.job = 0
	}
}

// start runs cmd in a job object of its own, and returns the function that ends
// the job: the child and every process it started, however deep. The child is
// created suspended, put in the job, and only then resumed, so no process of its
// tree is born outside the job (taskkill /T would follow parent links that a
// process can break, and would miss one born between the walk and the kill).
// The job also ends when the handle closes, which it does when kill runs.
func start(cmd *exec.Cmd) (kill func(), err error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	j := &jobTree{job: job}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil { //nolint:gosec // the structure the call documents
		j.kill()
		return nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_SUSPENDED}
	cmd.Cancel = func() error { j.kill(); return nil }
	if err := cmd.Start(); err != nil {
		j.kill()
		return nil, err
	}
	if err := j.adopt(uint32(cmd.Process.Pid)); err != nil { //nolint:gosec // a process id is never negative
		// The child is still suspended, and in no job: end it now, not at the timeout.
		_ = cmd.Process.Kill()
		j.kill()
		_ = cmd.Wait()
		return nil, err
	}
	return j.kill, nil
}

var ntResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// adopt assigns the suspended process to the job, then resumes it, holding the
// lock that kill takes, so a cancel cannot end the job between the two and leave
// the process suspended outside it. It fails when the job was already ended. The
// process cannot exit, nor its id be reused, while it is suspended.
func (j *jobTree) adopt(pid uint32) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.job == 0 {
		return errors.New("the command was cancelled before it started")
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME, false, pid)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.AssignProcessToJobObject(j.job, h); err != nil {
		return err
	}
	if status, _, _ := ntResumeProcess.Call(uintptr(h)); int32(status) < 0 { //nolint:gosec // an NTSTATUS is signed
		return windows.NTStatus(status) //nolint:gosec // the status of the failed call
	}
	return nil
}

// containDescendants puts this process in a job object that ends every process
// in it when the job closes, which is when this process ends, however it ends.
// The processes this server starts afterwards, and theirs, are born in the job,
// so none outlives the server. A server that cannot be put in a job (one that is
// already in a job that forbids it) runs without. No breakaway is allowed: no
// tool this server runs needs to leave the job.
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
