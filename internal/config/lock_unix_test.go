//go:build unix

package config

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSettingsLockBusy(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, `{"theme":"dark"}`)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := lockExclusiveNonblock(f); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = unlockFile(f)
		_ = f.Close()
	}()

	if _, err := Load(dir); !errors.Is(err, errSettingsBusy) {
		t.Fatalf("load err=%v", err)
	}
	if err := Save(dir, Config{Theme: "dark"}); !errors.Is(err, errSettingsBusy) {
		t.Fatalf("save err=%v", err)
	}

	cwd := t.TempDir()
	proj := ProjectDir(cwd)
	if err := os.Mkdir(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	projPath := filepath.Join(proj, "settings.json")
	if err := os.WriteFile(projPath, []byte(`{"theme":"light"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	pf, err := os.Open(projPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := lockExclusiveNonblock(pf); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = unlockFile(pf)
		_ = pf.Close()
	}()
	if _, err := ApplyProject(Config{}, cwd, true); !errors.Is(err, errSettingsBusy) {
		t.Fatalf("project err=%v", err)
	}
}

func TestSaveRetriesAfterLockReleased(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, `{"keepMe":true,"theme":"dark"}`)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := lockExclusiveNonblock(f); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = unlockFile(f)
		_ = f.Close()
	}()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "dark" {
		t.Fatalf("theme=%q", cfg.Theme)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	if doc["keepMe"] != true || doc["theme"] != "dark" {
		t.Fatalf("saved=%v", doc)
	}
}

func TestSaveConcurrentPreservesUnknownKey(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, `{"keepMe":true,"queueMode":"all","theme":"dark"}`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SteeringMode != "all" {
		t.Fatalf("steeringMode=%q", cfg.SteeringMode)
	}
	const n = 4
	var wg sync.WaitGroup
	errCh := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			next := cfg
			next.Theme = "light"
			errCh <- Save(dir, next)
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	doc := settingsDoc(t, dir)
	if doc["keepMe"] != true || doc["theme"] != "light" || doc["steeringMode"] != "all" {
		t.Fatalf("saved=%v", doc)
	}
	if _, ok := doc["queueMode"]; ok {
		t.Fatalf("queueMode kept: %#v", doc["queueMode"])
	}
}
