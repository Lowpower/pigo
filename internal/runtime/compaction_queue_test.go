package runtime

import (
	"context"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
)

func TestCompactionQueueHandsOffBeforeFlagDrops(t *testing.T) {
	e := &Engine{Opts: Options{Config: config.Config{Model: "test", KeepRecentTokens: 1}}}
	e.beginRunStart()
	var during bool
	var steerDuring, followDuring []string
	e.Stream = func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		if !e.EnqueueCompaction("steer-me", nil, false) || !e.EnqueueCompaction("follow-me", nil, true) {
			t.Fatal("enqueue during compaction failed")
		}
		during = e.Compacting()
		steerDuring, followDuring = e.queueTexts()
		return scriptedAssistant(ai.StopStop, "", "## Goal\nKept.")(ctx, req, opts)
	}
	if _, _, err := e.CompactNow(context.Background(), compactableMsgs(), ""); err != nil {
		t.Fatal(err)
	}
	if !during {
		t.Fatal("Compacting() was false while the summarizer was running")
	}
	if len(steerDuring) != 0 || len(followDuring) != 0 {
		t.Fatalf("queue handed off before compaction returned: steer=%v follow=%v", steerDuring, followDuring)
	}
	if e.Compacting() {
		t.Fatal("Compacting() still true after compaction returned")
	}
	steer, follow := e.queueTexts()
	if len(steer) != 1 || steer[0] != "steer-me" || len(follow) != 1 || follow[0] != "follow-me" {
		t.Fatalf("steer=%v follow=%v", steer, follow)
	}
	if ready := e.TakeCompactionReady(); len(ready) != 0 {
		t.Fatalf("running turn also left an idle queue: %+v", ready)
	}
}

func TestCompactionAfterAgentEndStaysReady(t *testing.T) {
	e := &Engine{Opts: Options{Config: config.Config{Model: "test", KeepRecentTokens: 1}}}
	e.BeginUserRun()
	e.Stream = func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		if !e.EnqueueCompaction("after", nil, false) {
			t.Fatal("enqueue failed")
		}
		return scriptedAssistant(ai.StopStop, "", "## Goal\nKept.")(ctx, req, opts)
	}
	if _, _, err := e.CompactNow(context.Background(), compactableMsgs(), ""); err != nil {
		t.Fatal(err)
	}
	steer, follow := e.queueTexts()
	if len(steer) != 0 || len(follow) != 0 {
		t.Fatalf("post-agent compaction wrote live queues: steer=%v follow=%v", steer, follow)
	}
	ready := e.TakeCompactionReady()
	if len(ready) != 1 || ready[0].Text != "after" {
		t.Fatalf("ready=%+v", ready)
	}
}

func TestIdleCompactionKeepsQueueForCaller(t *testing.T) {
	e := &Engine{Opts: Options{Config: config.Config{Model: "test", KeepRecentTokens: 1}}}
	e.Stream = func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		if !e.EnqueueCompaction("first", []ai.ImageContent{{MimeType: "image/png", Data: "a"}}, false) {
			t.Fatal("enqueue steer failed")
		}
		if !e.EnqueueCompaction("second", nil, true) {
			t.Fatal("enqueue follow failed")
		}
		return scriptedAssistant(ai.StopStop, "", "## Goal\nKept.")(ctx, req, opts)
	}
	if _, _, err := e.CompactNow(context.Background(), compactableMsgs(), ""); err != nil {
		t.Fatal(err)
	}
	if e.Compacting() {
		t.Fatal("Compacting() still true")
	}
	steer, follow := e.queueTexts()
	if len(steer) != 0 || len(follow) != 0 {
		t.Fatalf("idle compaction wrote the live queues: steer=%v follow=%v", steer, follow)
	}
	ready := e.TakeCompactionReady()
	if len(ready) != 2 || ready[0].Text != "first" || ready[0].Follow || len(ready[0].Images) != 1 || ready[1].Text != "second" || !ready[1].Follow {
		t.Fatalf("ready=%+v", ready)
	}
	if again := e.TakeCompactionReady(); len(again) != 0 {
		t.Fatalf("second take = %+v", again)
	}
}
