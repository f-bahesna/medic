package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/f-bahesna/medic/internal/ui"
)

// The whole update, with real release files, runs in tests/*-update.*.
func TestUpdateRefusesBadSource(t *testing.T) {
	var out bytes.Buffer
	c := &cmd{o: Options{Command: "update", Yes: true, From: t.TempDir()}, version: "0.7.0", p: ui.NewPrinter(&out, false),
		home: t.TempDir(), report: &Report{OS: osName()}}
	if err := c.run(); err == nil || errors.Is(err, errFailed) || !strings.Contains(err.Error(), "SHA256SUMS") {
		t.Errorf("got %v", err)
	}
	exe := filepath.Join(t.TempDir(), "medic")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := c.updateAt(exe); err == nil {
		t.Error("updated from an empty folder")
	}
	if got, _ := os.ReadFile(exe); string(got) != "old" {
		t.Error("a failed update changed medic on " + runtime.GOOS)
	}
}
