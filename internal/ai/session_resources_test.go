package ai

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCleanupSessionResourcesRunsAllAndJoinsErrors(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	unregisterOK := RegisterSessionResourceCleanup(func(sessionID string) {
		mu.Lock()
		seen = append(seen, "ok:"+sessionID)
		mu.Unlock()
	})
	t.Cleanup(unregisterOK)
	unregisterPanic := RegisterSessionResourceCleanup(func(sessionID string) {
		panic("boom " + sessionID)
	})
	t.Cleanup(unregisterPanic)
	unregisterAfter := RegisterSessionResourceCleanup(func(sessionID string) {
		mu.Lock()
		seen = append(seen, "after:"+sessionID)
		mu.Unlock()
	})
	t.Cleanup(unregisterAfter)

	err := CleanupSessionResources("sess-a")
	if err == nil {
		t.Fatal("expected joined cleanup error")
	}
	if !strings.Contains(err.Error(), "boom sess-a") {
		t.Fatalf("err = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != "ok:sess-a" || seen[1] != "after:sess-a" {
		t.Fatalf("seen = %#v", seen)
	}
}

func TestCleanupSessionResourcesRepeatAndEmptyID(t *testing.T) {
	var calls atomic.Int32
	unregister := RegisterSessionResourceCleanup(func(sessionID string) {
		calls.Add(1)
		if sessionID != "" && sessionID != "sess-repeat" {
			t.Errorf("sessionID = %q", sessionID)
		}
	})
	t.Cleanup(unregister)

	if err := CleanupSessionResources("sess-repeat"); err != nil {
		t.Fatal(err)
	}
	if err := CleanupSessionResources("sess-repeat"); err != nil {
		t.Fatal(err)
	}
	if err := CleanupSessionResources(""); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

func TestCleanupSessionResourcesConcurrent(t *testing.T) {
	var mu sync.Mutex
	got := map[string]int{}
	unregister := RegisterSessionResourceCleanup(func(sessionID string) {
		mu.Lock()
		got[sessionID]++
		mu.Unlock()
	})
	t.Cleanup(unregister)

	var wg sync.WaitGroup
	for _, id := range []string{"sess-a", "sess-b", "sess-a", "sess-b"} {
		wg.Add(1)
		go func(sessionID string) {
			defer wg.Done()
			if err := CleanupSessionResources(sessionID); err != nil {
				t.Errorf("cleanup %s: %v", sessionID, err)
			}
		}(id)
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if got["sess-a"] != 2 || got["sess-b"] != 2 {
		t.Fatalf("got = %#v", got)
	}
}
