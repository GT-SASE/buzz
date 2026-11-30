//go:build windows

package main

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

// A job that was ended (a cancel before the child was adopted) is not adopted
// into: the caller then kills the child, which would otherwise stay suspended.
func TestAdoptRefusesAnEndedJob(t *testing.T) {
	t.Parallel()
	j := &jobTree{}
	if err := j.adopt(uint32(os.Getpid())); err == nil { //nolint:gosec // a process id is never negative
		t.Error("an ended job adopted a process")
	}
	j.kill() // ending an ended job is not an error
}

// A process that cannot be opened is an error, not a hang.
func TestAdoptReportsAProcessItCannotOpen(t *testing.T) {
	t.Parallel()
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	j := &jobTree{job: job}
	defer j.kill()
	if err := j.adopt(0xFFFFFFF0); err == nil {
		t.Error("a process that does not exist was adopted")
	}
}
