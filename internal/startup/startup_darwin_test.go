package startup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// List reads the real folders of this Mac, so only its shape is checked.
func TestListReal(t *testing.T) {
	list := List(t.TempDir())
	prevRunning := true
	for _, e := range list {
		if e.Name == "" || e.Source == "" || (e.Kind != "agent" && e.Kind != "daemon") || e.Disable == "" {
			t.Errorf("incomplete entry %+v", e)
		}
		if e.Running && !prevRunning {
			t.Errorf("running entry %q after an idle one", e.Name)
		}
		if !e.Running && (e.Bytes != 0 || e.Known || e.CPUKnown) {
			t.Errorf("idle entry %q has usage", e.Name)
		}
		prevRunning = e.Running
	}
}

// fakeMac points List at temp folders and answers plutil, launchctl, ps and
// top from the plists written to the folders.
func fakeMac(t *testing.T, agents, daemons map[string]string) {
	t.Helper()
	root := t.TempDir()
	write := func(sub string, plists map[string]string) string {
		dir := filepath.Join(root, sub)
		_ = os.MkdirAll(dir, 0o755)
		for name, json := range plists {
			_ = os.WriteFile(filepath.Join(dir, name+".plist"), []byte(json), 0o644)
		}
		return dir
	}
	agentDir, daemonDir := write("agents", agents), write("daemons", daemons)
	oldFolders, oldRun, oldUID := launchFolders, runCmd, uid
	t.Cleanup(func() { launchFolders, runCmd, uid = oldFolders, oldRun, oldUID })
	uid = func() int { return 501 }
	launchFolders = func(string) []folder {
		return []folder{{agentDir, "agent", false}, {daemonDir, "daemon", true}}
	}
	runCmd = func(name string, args ...string) ([]byte, error) {
		switch {
		case name == "plutil":
			data, err := os.ReadFile(args[len(args)-1])
			if strings.Contains(string(data), "BROKEN") {
				return nil, errors.New("plutil failed")
			}
			return data, err
		case name == "launchctl" && args[0] == "print-disabled":
			return []byte(`"off.agent" => disabled` + "\n"), nil
		case name == "launchctl" && args[0] == "print":
			switch args[1] {
			case "gui/501/run.agent":
				return []byte("state = running\n\tpid = 100\n"), nil
			case "system/run.daemon":
				return []byte("state = running\n\tpid = 200\n"), nil
			}
			return []byte("state = not running\n"), nil
		case name == "ps":
			return []byte("  100  2048\n"), nil // pid 200 is unknown: root's, unreadable
		case name == "top":
			return []byte("PID %CPU\n100 3.5\n200 1.0\n"), nil
		}
		return nil, errors.New("unexpected " + name)
	}
}

func TestListFake(t *testing.T) {
	self, _ := os.Executable()
	plist := func(label, program, extra string) string {
		return `{"Label":"` + label + `","ProgramArguments":["` + program + `"]` + extra + `}`
	}
	fakeMac(t,
		map[string]string{
			"run":     plist("run.agent", self, `,"RunAtLoad":true`),
			"off":     plist("off.agent", self, `,"RunAtLoad":true`),
			"gone":    plist("gone.agent", "/no/such/program", `,"RunAtLoad":true`),
			"apple":   plist("com.apple.thing", self, ""),
			"broken":  "BROKEN",
			"nolabel": `{"RunAtLoad":true}`,
			"dup":     plist("run.daemon", self, `,"KeepAlive":true`),
			"demand":  plist("demand.agent", self, `,"StartInterval":60`),
		},
		map[string]string{
			"daemon": plist("run.daemon", self, `,"KeepAlive":true`),
			"bare":   plist("bare.daemon", "sh", `,"RunAtLoad":true`),
		})
	list := List("")
	by := map[string][]Entry{}
	for _, e := range list {
		by[e.Name] = append(by[e.Name], e)
	}
	if len(list) != 7 {
		t.Fatalf("got %d entries: %+v", len(list), list)
	}
	if _, ok := by["com.apple.thing"]; ok {
		t.Error("Apple's own job must be left out")
	}

	run := by["run.agent"][0]
	if !run.Running || !run.Known || run.Bytes != 2048*1024 || !run.CPUKnown || run.CPU != 3.5 || !run.Auto {
		t.Errorf("run.agent = %+v", run)
	}
	if run.Disable != "launchctl disable gui/501/run.agent" {
		t.Errorf("disable = %q", run.Disable)
	}
	if off := by["off.agent"][0]; !off.Disabled || off.Running {
		t.Errorf("off.agent = %+v", off)
	}
	if gone := by["gone.agent"][0]; !gone.Missing || gone.Running {
		t.Errorf("gone.agent = %+v", gone)
	}
	if d := by["demand.agent"][0]; d.Auto || d.Running {
		t.Errorf("demand.agent = %+v", d)
	}
	if b := by["bare.daemon"][0]; b.Missing {
		t.Errorf("a program without a path cannot be checked, so it is not missing: %+v", b)
	}
	if len(by["run.daemon"]) != 2 {
		t.Fatalf("run.daemon entries: %+v", by["run.daemon"])
	}
	for _, e := range by["run.daemon"] {
		if !e.Dup {
			t.Errorf("run.daemon must be flagged duplicate: %+v", e)
		}
		if e.Kind == "daemon" {
			if !e.Running || e.Known || !e.CPUKnown || e.Disable != "sudo launchctl disable system/run.daemon" {
				t.Errorf("daemon = %+v", e)
			}
		}
	}
	if !list[0].Running {
		t.Errorf("running entries come first, got %q", list[0].Name)
	}
}
