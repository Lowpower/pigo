package main

import (
	"errors"
	"testing"
)

func TestExitStatus(t *testing.T) {
	if exitStatus(nil) != 0 {
		t.Fatal("nil error should exit 0")
	}
	if exitStatus(errors.New("plain")) != 1 {
		t.Fatal("plain error should exit 1")
	}
	if exitStatus(&exitError{Code: 2, Err: errors.New("bad")}) != 2 {
		t.Fatal("coded error should keep its code")
	}
	if exitStatus(&exitError{Code: 0, Err: errors.New("bad")}) != 1 {
		t.Fatal("code 0 on an error should exit 1")
	}
}

func cmdExitCode(err error) int {
	return exitStatus(err)
}
