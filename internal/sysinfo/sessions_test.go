package sysinfo

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadSessionFiles(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	dir := t.TempDir()
	var files []string
	add := func(content string) {
		f := filepath.Join(dir, fmt.Sprintf("%d.json", len(files)))
		if err := os.WriteFile(f, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	session := func(pid int, status string, started, changed time.Duration) {
		add(fmt.Sprintf(`{"pid":%d,"cwd":"/dev/%d","status":%q,"startedAt":%d,"statusUpdatedAt":%d}`,
			pid, pid, status, ago(started).UnixMilli(), ago(changed).UnixMilli()))
	}
	session(10, "busy", 20*time.Hour, 3*time.Hour)
	session(10, "idle", 20*time.Hour, time.Hour) // the same session twice
	session(20, "idle", 5*time.Hour, 2*time.Hour)
	session(30, "shell", 20*time.Hour, 2*time.Hour)
	session(40, "dancing", time.Hour, time.Minute)
	session(50, "busy", 48*time.Hour, time.Hour) // crashed, 50 is another program now
	session(60, "busy", time.Hour, time.Hour)    // gone
	add("not json")
	files = append(files, filepath.Join(dir, "missing.json"))

	const shell = "/bin/zsh -c source /Users/alex/.claude/shell-snapshots/snapshot-zsh-1.sh"
	list := readSessions(files, map[int]process{
		10: {parent: 1, started: ago(20 * time.Hour), command: "claude", bytes: 100},
		11: {parent: 10, started: ago(20 * time.Hour), command: "node mcp-server", bytes: 50},
		20: {parent: 1, started: ago(5 * time.Hour), command: "claude", bytes: 90},
		30: {parent: 1, started: ago(20 * time.Hour), command: "claude", bytes: 10},
		31: {parent: 30, started: ago(17 * time.Hour), command: shell, bytes: 1},
		32: {parent: 31, started: ago(17 * time.Hour), command: "npm run dev", bytes: 500},
		33: {parent: 30, started: ago(time.Minute), command: shell, bytes: 1},
		40: {parent: 40, started: ago(time.Hour), bytes: 5}, // its own parent, and no command as on Windows
		50: {parent: 1, started: ago(time.Hour), command: "vim", bytes: 7},
	}, now)
	want := []Session{
		{30, "/dev/30", "background", 2 * time.Hour, 512, 2, 17 * time.Hour},
		{10, "/dev/10", "working", 3 * time.Hour, 150, 0, 0},
		{20, "/dev/20", "idle", 2 * time.Hour, 90, 0, 0},
		{40, "/dev/40", "unknown", 0, 5, -1, 0},
	}
	if len(list) != len(want) {
		t.Fatalf("got %+v", list)
	}
	for i, w := range want {
		got := list[i]
		got.For, got.OldestFor = got.For.Round(time.Second), got.OldestFor.Round(time.Second)
		if got != w {
			t.Errorf("got %+v, want %+v", got, w)
		}
	}
	if !list[1].MaybeStuck() || list[0].MaybeStuck() || !list[2].IdleLong() || list[0].IdleLong() {
		t.Error("wrong session is stuck or idle")
	}
	if (Session{Status: "working", For: 3 * time.Hour, Commands: 1}).MaybeStuck() {
		t.Error("a session with a running command is not stuck")
	}
}

func TestReadSessions(t *testing.T) {
	home, config := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	if list := ReadSessions(home); list != nil {
		t.Errorf("without sessions got %+v", list)
	}
	if err := os.Mkdir(filepath.Join(config, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	me := fmt.Sprintf(`{"pid":%d,"cwd":"/dev/me","status":"busy","startedAt":%d,"statusUpdatedAt":1}`, os.Getpid(), time.Now().UnixMilli())
	if err := os.WriteFile(filepath.Join(config, "sessions", "me.json"), []byte(me), 0o600); err != nil {
		t.Fatal(err)
	}
	if list := ReadSessions(home); len(list) != 1 || list[0].PID != os.Getpid() || list[0].Bytes <= 0 {
		t.Errorf("got %+v, want this test", list)
	}
}

func TestParseProcesses(t *testing.T) {
	now := time.Now()
	got := parseProcesses("  12  1 07-11:21:52 claude --resume x\n 13 12 03:05 /bin/zsh\nx 1 03:05 a\n14 1 soon a\n15 1\n", now)
	if len(got) != 2 || got[12].command != "claude --resume x" || got[13].parent != 12 {
		t.Fatalf("got %+v", got)
	}
	if age := now.Sub(got[12].started); age != 7*24*time.Hour+11*time.Hour+21*time.Minute+52*time.Second {
		t.Errorf("got age %s", age)
	}
	for _, bad := range []string{"", "5", "x-01:00", "1:2:3:4", "a:10"} {
		if _, ok := parseElapsed(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
