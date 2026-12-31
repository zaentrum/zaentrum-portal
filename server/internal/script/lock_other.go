//go:build !linux

package script

import (
	"errors"
	"os"
	"runtime"
	"syscall"
)

// No other system has the locks, and no script runs there: but in a test that is
// built with the tag scriptsunlocked, never by a setting.

func self() (path, none string) {
	if !unlocked {
		return "", "lock: none on " + runtime.GOOS
	}
	path, err := os.Executable()
	if err != nil {
		none = "process: this program is not found"
	}
	return path, none
}

func lock() error {
	if !unlocked {
		return errors.New("none on " + runtime.GOOS)
	}
	return nil
}

func locked(int) error { return lock() }

func overfull(int) string { return "" }

func attributes() *syscall.SysProcAttr { return nil }
