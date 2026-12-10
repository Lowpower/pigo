package main

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Lowpower/pigo/internal/runtime"
)

func TestFinishPrintStatusNil(t *testing.T) {
	cmd := &cobra.Command{}
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	if err := finishPrintStatus(cmd, nil); err != nil {
		t.Fatal(err)
	}
	if stderr.Len() != 0 || cmd.SilenceErrors {
		t.Fatalf("stderr=%q silence=%v", stderr.String(), cmd.SilenceErrors)
	}
}

func TestFinishPrintStatusSkipsCobraPrefix(t *testing.T) {
	cmd := &cobra.Command{
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return finishPrintStatus(cmd, runtime.ErrOutputLimit)
		},
	}
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if !errors.Is(err, runtime.ErrOutputLimit) {
		t.Fatalf("err=%v", err)
	}
	want := "Response was truncated: the model reached its output token limit.\n"
	if stderr.String() != want {
		t.Fatalf("stderr=%q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout=%q", stdout.String())
	}
	if !cmd.SilenceErrors {
		t.Fatal("SilenceErrors was not set")
	}
}

func TestFinishPrintStatusPlainError(t *testing.T) {
	cmd := &cobra.Command{
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return finishPrintStatus(cmd, errors.New("boom"))
		},
	}
	cmd.SetOut(io.Discard)
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	err := cmd.Execute()
	if err == nil || err.Error() != "boom" {
		t.Fatalf("err=%v", err)
	}
	if stderr.String() != "boom\n" {
		t.Fatalf("stderr=%q", stderr.String())
	}
	if !cmd.SilenceErrors {
		t.Fatal("SilenceErrors was not set")
	}
}
