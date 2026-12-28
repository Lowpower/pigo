package ai

import (
	"errors"
	"fmt"
	"sync"
)

// SessionResourceCleanup releases process-local provider state for one session.
// An empty sessionID means every session.
type SessionResourceCleanup func(sessionID string)

var (
	sessionResourceMu       sync.Mutex
	sessionResourceCleanups []SessionResourceCleanup
)

// RegisterSessionResourceCleanup adds cleanup to the process-wide session
// resource list. The returned function removes that registration.
func RegisterSessionResourceCleanup(cleanup SessionResourceCleanup) func() {
	if cleanup == nil {
		return func() {}
	}
	sessionResourceMu.Lock()
	sessionResourceCleanups = append(sessionResourceCleanups, cleanup)
	idx := len(sessionResourceCleanups) - 1
	sessionResourceMu.Unlock()
	return func() {
		sessionResourceMu.Lock()
		defer sessionResourceMu.Unlock()
		if idx < 0 || idx >= len(sessionResourceCleanups) {
			return
		}
		sessionResourceCleanups[idx] = nil
	}
}

// CleanupSessionResources runs every registered cleanup for sessionID.
// An empty sessionID asks each cleanup to release all of its sessions.
// One cleanup failing does not skip the rest; the combined error is returned.
func CleanupSessionResources(sessionID string) error {
	sessionResourceMu.Lock()
	cleanups := append([]SessionResourceCleanup(nil), sessionResourceCleanups...)
	sessionResourceMu.Unlock()

	var errs []error
	for _, cleanup := range cleanups {
		if cleanup == nil {
			continue
		}
		if err := runSessionResourceCleanup(cleanup, sessionID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func runSessionResourceCleanup(cleanup SessionResourceCleanup, sessionID string) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("session resource cleanup panic: %v", rec)
		}
	}()
	cleanup(sessionID)
	return nil
}
