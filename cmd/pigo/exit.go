package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

// exitError is a finished command whose process status is not cobra's default 1.
// Quiet means the command already printed its result, so cobra must not add "Error:".
type exitError struct {
	Code  int
	Err   error
	Quiet bool
}

func (e *exitError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit %d", e.Code)
}

func (e *exitError) Unwrap() error { return e.Err }

// exitStatus is the process status main uses for an Execute error.
// A coded error keeps its code. Any other error, including code 0, is 1.
func exitStatus(err error) int {
	if err == nil {
		return 0
	}
	var coded *exitError
	if errors.As(err, &coded) && coded.Code != 0 {
		return coded.Code
	}
	return 1
}

func exitQuiet(code int) error {
	return &exitError{Code: code, Quiet: true, Err: fmt.Errorf("exit %d", code)}
}

func exitCoded(code int, err error) error {
	if err == nil {
		err = fmt.Errorf("exit %d", code)
	}
	return &exitError{Code: code, Err: err}
}

// finishCoded silences cobra's error printer when the command already printed.
func finishCoded(cmd *cobra.Command, err error) error {
	var coded *exitError
	if err != nil && errors.As(err, &coded) && coded.Quiet {
		cmd.SilenceErrors = true
	}
	return err
}
