package app

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/f-bahesna/medic/internal/startup"
	"github.com/f-bahesna/medic/internal/ui"
)

var sample = []startup.Entry{
	{Name: "homebrew.mxcl.mariadb", Kind: "daemon", AllUsers: true, Auto: true, Running: true, Known: true, Bytes: 412 << 20,
		CPU: 2.5, CPUKnown: true, Dup: true, Disable: "sudo launchctl disable system/homebrew.mxcl.mariadb"},
	{Name: "com.dropbox.updater", Kind: "agent", Auto: false},
	{Name: "com.adobe.cc", Kind: "agent", AllUsers: true, Auto: true, Missing: true, Disable: "launchctl disable gui/501/com.adobe.cc"},
	{Name: "gone.disabled", Kind: "agent", Auto: true, Missing: true, Disabled: true, Disable: "launchctl disable gui/501/gone.disabled"},
	{Name: "idle.auto", Kind: "agent", Auto: true},
	{Name: "no.command", Kind: "agent", Auto: true, Missing: true},
	{Name: "old", Kind: "agent", Auto: true, Disabled: true},
	{Name: "nomem", Kind: "daemon", Auto: true, Running: true},
}

func startupCmd(t *testing.T, os string, json bool) (*cmd, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	return &cmd{o: Options{JSON: json}, version: "dev", p: ui.NewPrinter(&buf, false), stdout: &buf,
		report: &Report{OS: os}}, &buf
}

func TestRenderStartupText(t *testing.T) {
	for _, os := range []string{"macos", "windows"} {
		c, buf := startupCmd(t, os, false)
		if err := c.renderStartup(sample); err != nil {
			t.Fatal(err)
		}
		out := buf.String()
		for _, want := range []string{"homebrew.mxcl.mariadb", "automatic", "on demand", "disabled", "agent (you)",
			"com.adobe.cc  program missing", "idle.auto  not running", "mariadb  duplicate", "2.5%", "Turn off", "launchctl disable gui/501/com.adobe.cc", "sudo launchctl disable system/homebrew.mxcl.mariadb", "n/a", "8 items, 2 running", "medic only lists"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: output lacks %q:\n%s", os, want, out)
			}
		}
	}
}

func TestRenderStartupEmpty(t *testing.T) {
	c, buf := startupCmd(t, "macos", false)
	if err := c.renderStartup(nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Nothing starts by itself") {
		t.Errorf("got %q", buf.String())
	}
}

func TestRenderStartupJSON(t *testing.T) {
	c, buf := startupCmd(t, "macos", true)
	if err := c.renderStartup(sample); err != nil {
		t.Fatal(err)
	}
	var out jsonStartup
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Command != "startup" || out.Running != 2 || out.Bytes != 412<<20 || len(out.Entries) != 8 {
		t.Errorf("got %+v", out)
	}
	if e := out.Entries[0]; e.CPUPercent == nil || *e.CPUPercent != 2.5 || !e.Duplicate || e.Disable == "" {
		t.Errorf("first entry = %+v", e)
	}
	if e := out.Entries[2]; e.CPUPercent != nil || !e.Missing {
		t.Errorf("second entry = %+v", e)
	}
	c, buf = startupCmd(t, "macos", true)
	_ = c.renderStartup(nil)
	if !strings.Contains(buf.String(), `"entries":[]`) {
		t.Errorf("empty list must be [], got %q", buf.String())
	}
}

func TestListStartupReal(t *testing.T) {
	c, _ := startupCmd(t, "macos", true)
	c.progress = newProgress(os.Stderr)
	c.home = t.TempDir()
	if err := c.listStartup(); err != nil {
		t.Fatal(err)
	}
}
