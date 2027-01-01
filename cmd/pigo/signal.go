package main

import (
	"context"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
)

// watchShutdownSignals cancels ctx on the first SIGINT, SIGTERM, or SIGHUP.
// A second signal exits immediately so a stuck cleanup cannot hang the process.
func watchShutdownSignals(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, shutdownSignals()...)
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case sig := <-ch:
			signalCode.Store(int32(signalExitCode(sig)))
			cancel()
		}
		select {
		case <-done:
			return
		case sig := <-ch:
			os.Exit(signalExitCode(sig))
		}
	}()
	return ctx, func() {
		signal.Stop(ch)
		close(done)
		cancel()
	}
}

func finishSignalExit(_ context.Context, err error) error {
	if code := int(signalCode.Load()); code != 0 {
		return exitQuiet(code)
	}
	return err
}

func signalExitCode(sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok && s > 0 {
		return 128 + int(s)
	}
	return 1
}

var signalCode atomic.Int32
