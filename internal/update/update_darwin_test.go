package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// makeApp makes a small Medic.app from the test binary, see TestMain.
func makeApp(t *testing.T, path, version string) {
	t.Helper()
	put(t, filepath.Join(path, "Contents/Info.plist"), []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>%s</string><key>CFBundleExecutable</key><string>Medic</string>
<key>CFBundlePackageType</key><string>APPL</string><key>CFBundleShortVersionString</key><string>%s</string></dict></plist>`, bundleID, version)))
	put(t, filepath.Join(path, mainFile), self(t))
	put(t, path+helperDir+"medic", self(t))
	must(t, "codesign", "--force", "--sign", "-", path+helperDir+"medic")
	must(t, "codesign", "--force", "--sign", "-", path)
}

func must(t *testing.T, args ...string) {
	t.Helper()
	if err := tool(context.Background(), args[0], args[1:]...); err != nil {
		t.Fatal(err)
	}
}

func makeDMG(t *testing.T, dir, content string) {
	t.Helper()
	must(t, "hdiutil", "makehybrid", "-quiet", "-ov", "-hfs", "-o", filepath.Join(dir, "Medic.dmg"), content)
	sum(t, dir)
}

func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir()) // ps shows /private/var
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFindApp(t *testing.T) {
	home := realTemp(t)
	app := filepath.Join(home, "Applications/Medic.app")
	makeApp(t, app, "0.7.0")
	if path, version, only := FindApp("/x/medic", home); path != app || version != "0.7.0" || only {
		t.Errorf("got %s %s %v", path, version, only)
	}
	if path, version, only := FindApp(app+helperDir+"medic", "/nowhere"); path != app || version != "0.7.0" || !only {
		t.Errorf("from inside the app: got %s %s %v", path, version, only)
	}
	// Another app that is called Medic is left alone.
	must(t, "/usr/libexec/PlistBuddy", "-c", "Set :CFBundleIdentifier com.example.medic", filepath.Join(app, "Contents/Info.plist"))
	if path, _, _ := FindApp("/x/medic", home); path == app {
		t.Error("found an unrelated Medic.app")
	}
}

func TestStageApp(t *testing.T) {
	ctx := context.Background()
	files, src := dist(t, "1.2.3"), t.TempDir()
	makeApp(t, filepath.Join(src, "Medic.app"), "1.2.3")
	makeDMG(t, files, src)
	r, err := From(ctx, files, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	home := realTemp(t)
	target := filepath.Join(home, "Medic.app")
	makeApp(t, target, "0.7.0")
	running1 := exec.Command(filepath.Join(target, mainFile))
	if err := running1.Start(); err != nil {
		t.Fatal(err)
	}
	quit := make(chan struct{})
	go func() { _ = running1.Wait(); close(quit) }()
	for i := 0; i < 50 && len(running(target)) == 0; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	opened := ""
	real := openApp
	openApp = func(app string) error { opened = app; return nil }
	defer func() { openApp = real }()

	s, err := r.StageApp(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if v := plist(target, "CFBundleShortVersionString"); v != "0.7.0" || len(running(target)) != 1 {
		t.Errorf("staging already changed the app: %s", v)
	}
	if err := s.Apply(); err != nil {
		t.Fatal(err)
	}
	s.Discard()
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		t.Error("the old app still runs")
	}
	if v := plist(target, "CFBundleShortVersionString"); v != "1.2.3" {
		t.Errorf("the app is %s", v)
	}
	if opened != target {
		t.Errorf("opened %q", opened)
	}
	if left, _ := os.ReadDir(home); len(left) != 1 {
		t.Errorf("left files behind: %v", left)
	}

	if _, err := r.StageApp(ctx, filepath.Join(home, "missing/Medic.app")); err == nil {
		t.Error("staged into a folder that does not exist")
	}
	// The signature no longer matches the content.
	put(t, filepath.Join(src, "Medic.app/Contents/Resources/extra"), []byte("pwned"))
	makeDMG(t, files, src)
	r, _ = From(ctx, files, t.TempDir())
	_, err = r.StageApp(ctx, target)
	wantError(t, err, "signature")
	put(t, filepath.Join(files, "Medic.dmg"), []byte("no disk image"))
	sum(t, files)
	r, _ = From(ctx, files, t.TempDir())
	_, err = r.StageApp(ctx, target)
	wantError(t, err, "cannot open Medic.dmg")
	os.Remove(filepath.Join(files, "Medic.dmg"))
	_, err = r.StageApp(ctx, target)
	wantError(t, err, "cannot download")
	if left, _ := os.ReadDir(home); len(left) != 1 {
		t.Errorf("a failed update left files behind: %v", left)
	}
}

func TestReplaceAppPutsTheOldOneBack(t *testing.T) {
	dir := realTemp(t)
	target := filepath.Join(dir, "Medic.app")
	put(t, filepath.Join(target, "old"), nil)
	if err := replaceApp(filepath.Join(dir, "missing.app"), target, filepath.Join(dir, "old.app")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "old")); err != nil {
		t.Error("the old app is gone")
	}

	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	wantError(t, replaceApp(filepath.Join(dir, "missing.app"), target, filepath.Join(dir, "old.app")), "App Management")
}
