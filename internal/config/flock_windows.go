//go:build windows

package config

import "os"

func lockExclusiveNonblock(*os.File) error { return nil }

func unlockFile(*os.File) error { return nil }

func isLockBusy(error) bool { return false }
