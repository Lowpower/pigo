package config

import (
	"errors"
	"io"
	"os"
	"time"
)

const (
	settingsLockAttempts = 10
	settingsLockDelay    = 20 * time.Millisecond
)

// errSettingsBusy is returned when settings.json stays locked for every attempt.
var errSettingsBusy = errors.New("settings.json lock is busy")

func lockSettings(f *os.File) error {
	for attempt := 1; attempt <= settingsLockAttempts; attempt++ {
		err := lockExclusiveNonblock(f)
		if err == nil {
			return nil
		}
		if !isLockBusy(err) {
			return err
		}
		if attempt == settingsLockAttempts {
			return errSettingsBusy
		}
		time.Sleep(settingsLockDelay)
	}
	return errSettingsBusy
}

// readSettingsLocked reads path while holding the settings lock.
// A missing file returns the os.IsNotExist error and does not create it.
func readSettingsLocked(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if err := lockSettings(f); err != nil {
		return nil, err
	}
	defer func() { _ = unlockFile(f) }()
	return io.ReadAll(f)
}

// modifySettingsLocked creates path if needed and holds the settings lock
// across read, fn, and write.
func modifySettingsLocked(path string, fn func(current []byte) ([]byte, error)) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := lockSettings(f); err != nil {
		return err
	}
	defer func() { _ = unlockFile(f) }()
	current, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	next, err := fn(current)
	if err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = f.Write(next)
	return err
}
