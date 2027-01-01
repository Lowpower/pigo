package main

import (
	"syscall"
	"testing"
)

func TestSignalExitCode(t *testing.T) {
	if got := signalExitCode(syscall.SIGTERM); got != 128+int(syscall.SIGTERM) {
		t.Fatalf("SIGTERM exit = %d", got)
	}
	if got := signalExitCode(syscall.SIGINT); got != 128+int(syscall.SIGINT) {
		t.Fatalf("SIGINT exit = %d", got)
	}
}
