package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows"
)

// nativeArch is the build for this PC: ARM PCs get the ARM build even when
// the x64 medic runs there.
func nativeArch() string {
	var process, native uint16
	const arm64 = 0xAA64 // IMAGE_FILE_MACHINE_ARM64
	if windows.IsWow64Process2(windows.CurrentProcess(), &process, &native) == nil && native == arm64 {
		return "arm64"
	}
	return runtime.GOARCH
}

// replaceCommand moves the running medic.exe away first: Windows can rename a
// running program but not overwrite it. It goes to the temp folder, or stays
// next to the new one when that is on another drive.
func replaceCommand(next, target string) error {
	old := filepath.Join(os.TempDir(), fmt.Sprintf("medic-old-%d.exe", os.Getpid()))
	if os.Rename(target, old) != nil {
		old = target + ".old"
		os.Remove(old)
		if err := os.Rename(target, old); err != nil {
			return err
		}
	}
	if err := os.Rename(next, target); err != nil {
		return errors.Join(err, os.Rename(old, target))
	}
	os.Remove(old) // fails while it runs
	return nil
}

// FindApp: the menu bar app is for Macs only.
func FindApp(string, string) (path, version string, only bool) { return "", "", false }

// StageApp is never called on Windows, FindApp finds nothing.
func (r *Release) StageApp(context.Context, string) (*Staged, error) {
	return nil, errors.ErrUnsupported
}
