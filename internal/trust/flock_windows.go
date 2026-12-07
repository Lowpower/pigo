//go:build windows

package trust

import "os"

func lockExclusive(*os.File) error { return nil }

func unlockFile(*os.File) error { return nil }
