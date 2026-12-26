package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	bundleID  = "io.github.f-bahesna.medic"
	helperDir = "/Contents/Helpers/"
	mainFile  = "Contents/MacOS/Medic"
)

// nativeArch is the build for this Mac: Apple silicon gets the arm64 build
// even when the Intel medic runs there under Rosetta.
func nativeArch() string {
	if v, err := unix.SysctlUint32("hw.optional.arm64"); err == nil && v == 1 {
		return "arm64"
	}
	return runtime.GOARCH
}

// replaceCommand renames, so a running medic is never half-written.
func replaceCommand(next, target string) error { return os.Rename(next, target) }

// FindApp returns the installed Medic.app and its version. When exe, the
// running medic, is the one inside an app, that is the app, and only is true:
// replacing the app replaces the command too. Otherwise it is the one in the
// user's own Applications folder, or else the one in /Applications.
func FindApp(exe, home string) (path, version string, only bool) {
	if app, _, ok := strings.Cut(exe, helperDir); ok && strings.HasSuffix(app, ".app") {
		return app, plist(app, "CFBundleShortVersionString"), true
	}
	for _, dir := range []string{filepath.Join(home, "Applications"), "/Applications"} {
		app := filepath.Join(dir, "Medic.app")
		if plist(app, "CFBundleIdentifier") == bundleID {
			return app, plist(app, "CFBundleShortVersionString"), false
		}
	}
	return "", "", false
}

func plist(app, key string) string {
	out, err := exec.Command("/usr/libexec/PlistBuddy", "-c", "Print :"+key, filepath.Join(app, "Contents/Info.plist")).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// StageApp puts the new Medic.app in a hidden folder next to the installed
// one, copied out of the release's Medic.dmg.
func (r *Release) StageApp(ctx context.Context, target string) (*Staged, error) {
	dmg, err := r.download(ctx, "Medic.dmg")
	if err != nil {
		return nil, err
	}
	mount := filepath.Join(r.work, "dmg")
	// -noverify: download already compared all of it with SHA256SUMS.
	if err := tool(ctx, "hdiutil", "attach", "-quiet", "-noverify", "-nobrowse", "-readonly", "-mountpoint", mount, dmg); err != nil {
		return nil, fmt.Errorf("cannot open Medic.dmg: %w", err)
	}
	// Not with ctx: it must be detached even after a timeout.
	defer func() { _ = tool(context.Background(), "hdiutil", "detach", "-quiet", "-force", mount) }()

	dir, err := os.MkdirTemp(filepath.Dir(target), ".medic-update-")
	if err != nil {
		return nil, fmt.Errorf("cannot write next to %s: %w", target, err)
	}
	s := &Staged{Discard: func() { os.RemoveAll(dir) }}
	next := filepath.Join(dir, "Medic.app")
	if err := r.checkApp(ctx, filepath.Join(mount, "Medic.app"), next); err != nil {
		s.Discard()
		return nil, err
	}
	s.Apply = func() error { return replaceApp(next, target, filepath.Join(dir, "old.app")) }
	return s, nil
}

// checkApp copies the app out of the DMG and checks the copy.
func (r *Release) checkApp(ctx context.Context, src, next string) error {
	// Without Finder attributes, which a disk image may add and codesign refuses.
	if err := tool(ctx, "ditto", "--norsrc", "--noextattr", src, next); err != nil {
		return fmt.Errorf("cannot copy Medic.app: %w", err)
	}
	if err := tool(ctx, "codesign", "--verify", "--strict", "--deep", next); err != nil {
		return fmt.Errorf("the signature of the downloaded Medic.app is broken: %w", err)
	}
	return r.verify(ctx, next+helperDir+"medic")
}

// replaceApp swaps the apps by renaming, puts the old one back when that
// fails, and starts Medic again if it was running.
func replaceApp(next, target, old string) error {
	pids := running(target)
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	for i := 0; i < 50 && len(running(target)) > 0; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	err := os.Rename(target, old)
	if err == nil {
		if err = os.Rename(next, target); err != nil {
			err = errors.Join(err, os.Rename(old, target))
		}
	}
	if errors.Is(err, os.ErrPermission) {
		err = fmt.Errorf("%w\n    Allow your terminal in System Settings > Privacy & Security > App Management, or install Medic.dmg by hand", err)
	}
	if len(pids) > 0 {
		if openErr := openApp(target); openErr != nil && err == nil {
			err = fmt.Errorf("updated, but could not start it again: %w", openErr)
		}
	}
	return err
}

// openApp starts the app in the background. -n, because macOS may still list
// the one that just quit.
var openApp = func(app string) error { return tool(context.Background(), "open", "-n", "-g", app) }

// running returns this user's processes of the app at path, not of a copy
// somewhere else.
func running(app string) []int {
	out, _ := exec.Command("ps", "-x", "-o", "pid=,comm=").Output()
	var pids []int
	for _, line := range strings.Split(string(out), "\n") {
		pid, comm, _ := strings.Cut(strings.TrimSpace(line), " ")
		if n, err := strconv.Atoi(pid); err == nil && strings.TrimSpace(comm) == filepath.Join(app, mainFile) {
			pids = append(pids, n)
		}
	}
	return pids
}

func tool(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}
