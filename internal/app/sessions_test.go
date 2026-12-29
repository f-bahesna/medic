package app

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/f-bahesna/medic/internal/sysinfo"
	"github.com/f-bahesna/medic/internal/ui"
)

func TestAISessions(t *testing.T) {
	r := &Report{OS: "macos", Memory: &sysinfo.Memory{}, Sessions: []sysinfo.Session{
		{PID: 1, Folder: "/dev/shop", Status: "working", For: 90 * time.Minute, Bytes: 412 << 20},
		{PID: 2, Folder: "/dev/api", Status: "background", Commands: 2, OldestFor: 17 * time.Hour},
		{PID: 3, Folder: "/dev/notes", Status: "idle", For: 72 * time.Hour},
		{PID: 4, Folder: "/dev/new", Status: "idle", For: time.Minute},
		{PID: 5, Folder: "/dev/odd", Status: "unknown", Commands: -1},
	}}
	var out bytes.Buffer
	RenderMemory(ui.NewPrinter(&out, false), r)
	for _, want := range []string{
		"412 MB     shop                 working, but no change for 1 hour: may be stuck",
		"api                  done, but left commands running in the background, oldest command runs for 17 hours",
		"notes                idle for 3 days", "new                  idle\n", "odd                  status unknown\n",
		"1 session(s) idle for an hour or more",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing in:\n%s", want, out.String())
		}
	}
	got := jsonFromReport(r, false, false).Memory.AISessions
	if len(got) != 5 || !got[0].MaybeStuck || got[0].StatusSeconds != 5400 || *got[1].Commands != 2 || got[1].OldestSeconds != 61200 || got[4].Commands != nil {
		t.Errorf("got %+v", got)
	}
	r.Sessions = nil
	out.Reset()
	RenderMemory(ui.NewPrinter(&out, false), r)
	if strings.Contains(out.String(), "AI sessions") {
		t.Error("shows AI sessions when there are none")
	}
}

func TestAgo(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Minute: "1 minute", 59 * time.Minute: "59 minutes", 47 * time.Hour: "47 hours", 48 * time.Hour: "2 days"} {
		if got := ago(d); got != want {
			t.Errorf("%s: got %s, want %s", d, got, want)
		}
	}
}
