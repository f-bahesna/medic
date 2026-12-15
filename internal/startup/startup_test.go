package startup

import (
	"reflect"
	"testing"
)

func TestParsePlist(t *testing.T) {
	j, ok := parsePlist([]byte(`{"Label":"homebrew.mxcl.mariadb","ProgramArguments":["/opt/homebrew/bin/mariadbd-safe","--datadir=/x"],"KeepAlive":true,"RunAtLoad":true}`))
	if !ok || j.Label != "homebrew.mxcl.mariadb" || !j.auto() {
		t.Fatalf("got %+v ok=%v", j, ok)
	}
	if got := j.command(); got != "/opt/homebrew/bin/mariadbd-safe --datadir=/x" {
		t.Errorf("command = %q", got)
	}
	if j, _ := parsePlist([]byte(`{"Label":"a","Program":"/usr/bin/a"}`)); j.command() != "/usr/bin/a" {
		t.Errorf("Program not used: %q", j.command())
	}
	for _, bad := range []string{`{}`, `not json`, `{"Label":5}`} {
		if _, ok := parsePlist([]byte(bad)); ok {
			t.Errorf("parsePlist(%q) should fail", bad)
		}
	}
}

func TestAuto(t *testing.T) {
	tests := []struct {
		plist string
		want  bool
	}{
		{`{"Label":"a","RunAtLoad":true}`, true},
		{`{"Label":"a","KeepAlive":true}`, true},
		{`{"Label":"a","KeepAlive":{"SuccessfulExit":false}}`, true},
		{`{"Label":"a","KeepAlive":false}`, false},
		{`{"Label":"a","KeepAlive":{}}`, false},
		{`{"Label":"a","KeepAlive":null}`, false},
		{`{"Label":"a","StartInterval":3600}`, false},
		{`{"Label":"a","WatchPaths":["/x"]}`, false},
	}
	for _, tt := range tests {
		j, _ := parsePlist([]byte(tt.plist))
		if j.auto() != tt.want {
			t.Errorf("auto(%s) = %v, want %v", tt.plist, j.auto(), tt.want)
		}
	}
}

func TestParseService(t *testing.T) {
	running := "system/x = {\n\tactive count = 1\n\tstate = running\n\tpid = 412\n}"
	if pid, ok := parseService(running); !ok || pid != 412 {
		t.Errorf("running: pid=%d ok=%v", pid, ok)
	}
	if _, ok := parseService("system/x = {\n\tstate = not running\n}"); ok {
		t.Error("not running must not count")
	}
	if _, ok := parseService("system/x = {\n\tstate = waiting\n\tpid = 7\n}"); ok {
		t.Error("a waiting job is not running")
	}
	if _, ok := parseService(""); ok {
		t.Error("empty output must not count")
	}
}

func TestParseDisabled(t *testing.T) {
	out := "disabled services = {\n\t\"com.a\" => disabled\n\t\"com.b\" => enabled\n\t\"com.c\" => true\n}"
	want := map[string]bool{"com.a": true, "com.c": true}
	if got := parseDisabled(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestParseResident(t *testing.T) {
	got := parseResident("    1  16896\n  348  16432\nbad line\n")
	if got[1] != 16896*1024 || got[348] != 16432*1024 || len(got) != 2 {
		t.Errorf("got %v", got)
	}
}

func TestExeName(t *testing.T) {
	tests := map[string]string{
		`"C:\Program Files\Dropbox\Client\Dropbox.exe" /systemstartup`: "dropbox.exe",
		`C:\Program Files\Zoom\bin\Zoom.EXE --silent`:                  "zoom.exe",
		`C:\Windows\system32\notepad.exe`:                              "notepad.exe",
		`app.exe -x`:                                                   "app.exe",
		`/usr/bin/tool --flag`:                                         "tool",
		`"unterminated`:                                                "",
		``:                                                             "",
	}
	for in, want := range tests {
		if got := exeName(in); got != want {
			t.Errorf("exeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSortAndTotal(t *testing.T) {
	list := []Entry{
		{Name: "b-idle"},
		{Name: "small", Running: true, Bytes: 10},
		{Name: "a-idle"},
		{Name: "big", Running: true, Bytes: 500},
	}
	Sort(list)
	var names []string
	for _, e := range list {
		names = append(names, e.Name)
	}
	if want := []string{"big", "small", "a-idle", "b-idle"}; !reflect.DeepEqual(names, want) {
		t.Errorf("order = %v, want %v", names, want)
	}
	if bytes, running := Total(list); bytes != 510 || running != 2 {
		t.Errorf("Total = %d, %d", bytes, running)
	}
}

func TestMarkDuplicates(t *testing.T) {
	list := []Entry{{Name: "Homebrew.mariadb"}, {Name: "other"}, {Name: "homebrew.MARIADB"}}
	MarkDuplicates(list)
	if !list[0].Dup || list[1].Dup || !list[2].Dup {
		t.Errorf("got %+v", list)
	}
}

func TestParseCPU(t *testing.T) {
	// top prints each process twice: the later sample wins.
	out := "PID    %CPU\n362   9.5 \n363   0.0 \nPID    %CPU\n362   1.2 \n363   0.0 \ngarbage\n"
	got := parseCPU(out)
	if got[362] != 1.2 || got[363] != 0 || len(got) != 2 {
		t.Errorf("got %v", got)
	}
}

func TestExePathAndJobExe(t *testing.T) {
	if got := exePath(`"C:\Apps\a b\x.exe" -y`); got != `C:\Apps\a b\x.exe` {
		t.Errorf("quoted: %q", got)
	}
	if got := exePath(`C:\Apps\a b\x.exe -y`); got != `C:\Apps\a b\x.exe` {
		t.Errorf("unquoted: %q", got)
	}
	if got := exePath(`tool --x`); got != "tool" {
		t.Errorf("bare: %q", got)
	}
	if got := exePath(`"broken`); got != "" {
		t.Errorf("unterminated: %q", got)
	}
	if got := (job{Program: "/a", ProgramArguments: []string{"/b"}}).exe(); got != "/a" {
		t.Errorf("Program wins: %q", got)
	}
	if got := (job{ProgramArguments: []string{"/b", "x"}}).exe(); got != "/b" {
		t.Errorf("first argument: %q", got)
	}
	if got := (job{}).exe(); got != "" {
		t.Errorf("empty: %q", got)
	}
}
