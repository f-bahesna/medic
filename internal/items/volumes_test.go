package items

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/f-bahesna/medic/internal/ui"
)

const anon = "e0537cb57d7f4b29681eeba43060cf58a77010e9512b26e1c06dc3e6293ba097"

const usageTable = `Images space usage:

REPOSITORY  TAG  IMAGE ID  SIZE
a           b    c         1GB

Local Volumes space usage:

VOLUME NAME                    LINKS       SIZE
buildx_buildkit_default_state  1           8.431GB
buildx_buildkit_gone_state     0           176.2MB
` + anon + `  1  11.85GB
live_a  1  5kB
live_b  1  7B
odd     2  1GB
plugin  0  N/A

Build cache usage: 0B

live_a  1  9GB
`

const containersJSON = `[
{"Id":"1","Name":"/buildx_buildkit_default","Config":{"Image":"moby/buildkit:buildx-stable-1"},
 "State":{"Status":"exited","FinishedAt":"2026-10-29T22:28:47.1+07:00"},"Mounts":[{"Type":"volume","Name":"buildx_buildkit_default_state"}]},
{"Id":"2","Name":"pg","Config":{"Image":"postgres"},"State":{"Status":"created","FinishedAt":"0001-01-01T00:00:00Z"},
 "Mounts":[{"Type":"volume","Name":"` + anon + `"},{"Type":"bind","Name":""}]},
{"Id":"3","Name":"web1","State":{"Status":"running"},"Mounts":[{"Type":"volume","Name":"live_a"},{"Type":"volume","Name":"live_a"}]},
{"Id":"4","Name":"web2","State":{"Status":"paused"},"Mounts":[{"Type":"volume","Name":"live_b"}]}]`

// fake answers like podman or docker; answers replaces or, with "!", fails some.
func fake(answers map[string]string) runTool {
	all := map[string]string{
		"volume":  "buildx_buildkit_default_state|/a\nbuildx_buildkit_gone_state|/b\n" + anon + "|/c\nlive_a|/d\nlive_b|/e\nodd|/f\nplugin|/g\nbad name; rm|/h\n",
		"system":  usageTable,
		"ps":      "1\n2\n3\n4\n",
		"inspect": containersJSON,
		"info":    "docker-desktop\n",
	}
	for k, v := range answers {
		all[k] = v
	}
	return func(args ...string) ([]byte, error) {
		if all[args[1]] == "!" {
			return nil, errors.New("failed")
		}
		return []byte(all[args[1]]), nil
	}
}

func only(tools ...string) func(string) bool {
	return func(t string) bool { return contains(tools, t) }
}

func TestVolumeItems(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	got := map[string]*Item{}
	for _, it := range volumeItems(collectVolumes(only("podman"), fake(nil)), now) {
		got[it.Label] = it
	}
	for _, w := range []struct {
		label, id, safety string
		bytes             int64
		note              string
	}{
		{"Build cache buildx_buildkit_default_state (Podman)", buildCacheID, Safe, 8431000000, "buildx_buildkit_default (stopped 57 days ago)"},
		{"Build cache buildx_buildkit_gone_state (Podman)", buildCacheID, Safe, 176200000, "not used by any container"},
		{"Volume e0537cb57d7f (Podman)", volumeID, Review, 11850000000, "pg (never started). May hold a database. If you do not need it: 'podman rm pg', then 'podman volume rm " + anon + "'"},
		{"Volumes in use (Podman)", volumeID, Review, 5007, "web1, web2"},
		{"Volume odd (Podman)", volumeID, Review, 1000000000, "cannot tell"},
		{"Volume plugin (Podman)", volumeID, Review, 0, "cannot tell"},
	} {
		it := got[w.label]
		if it == nil {
			t.Errorf("%s is not listed", w.label)
			continue
		}
		if it.ID != w.id || it.Safety != w.safety || it.Bytes != w.bytes || it.Inside != "podman" || !strings.Contains(it.Note, w.note) {
			t.Errorf("%s: got %+v", w.label, it)
		}
		if it.CanClean() != (w.safety == Safe) {
			t.Errorf("%s: CanClean is %v", w.label, it.CanClean())
		}
	}
	if len(got) != 6 {
		t.Errorf("got %d items, want 6", len(got))
	}
}

func TestVolumesNeedEveryAnswer(t *testing.T) {
	for _, cmd := range []string{"volume", "system", "ps", "inspect"} {
		if v := collectVolumes(only("podman"), fake(map[string]string{cmd: "!"})); len(v) != 0 {
			t.Errorf("without '%s' got %d volumes, want none", cmd, len(v))
		}
	}
	if v := collectVolumes(only("podman"), fake(map[string]string{"inspect": "not json"})); len(v) != 0 {
		t.Error("listed volumes without knowing their containers")
	}
	if v := collectVolumes(only("podman"), fake(map[string]string{"volume": ""})); len(v) != 0 {
		t.Error("listed volumes when there are none")
	}
}

func TestVolumesOfTwoEngines(t *testing.T) {
	// docker connected to Podman answers with the same volumes.
	if v := collectVolumes(only("podman", "docker"), fake(nil)); len(v) != 7 || v[0].engine.tool != "podman" {
		t.Errorf("got %d volumes, want 7 from podman", len(v))
	}
	if v := collectVolumes(only("docker"), fake(nil)); v[0].engine.inside != "docker" {
		t.Errorf("Docker Desktop volumes are inside %q", v[0].engine.inside)
	}
	if v := collectVolumes(only("docker"), fake(map[string]string{"info": "colima\n"})); v[0].engine.inside != "colima" {
		t.Errorf("Colima volumes are inside %q", v[0].engine.inside)
	}
}

func TestIsIdleBuildCache(t *testing.T) {
	builder := container{name: "buildx_buildkit_x", image: "moby/buildkit", stopped: true}
	with := func(change func(*container)) []container { c := builder; change(&c); return []container{c} }
	for name, tc := range map[string]struct {
		v    volume
		want bool
	}{
		"idle":            {volume{name: "buildx_buildkit_x_state", links: 1, containers: []container{builder}}, true},
		"builder removed": {volume{name: "buildx_buildkit_x_state"}, true},
		"running":         {volume{name: "buildx_buildkit_x_state", links: 1, containers: with(func(c *container) { c.stopped = false })}, false},
		"other image":     {volume{name: "buildx_buildkit_x_state", links: 1, containers: with(func(c *container) { c.image = "postgres" })}, false},
		"other container": {volume{name: "buildx_buildkit_x_state", links: 1, containers: with(func(c *container) { c.name = "db" })}, false},
		"unknown user":    {volume{name: "buildx_buildkit_x_state", links: 1}, false},
		"unknown links":   {volume{name: "buildx_buildkit_x_state", links: -1}, false},
		"other name":      {volume{name: "my_state"}, false},
	} {
		if got := tc.v.isIdleBuildCache(); got != tc.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestLastUseAndLongLists(t *testing.T) {
	now := time.Now()
	v := volume{containers: []container{{name: "a", finished: now}, {name: "b", finished: now.Add(-25 * time.Hour)}}}
	if got := v.lastUse(now); got != "used only by a (stopped today), b (stopped 1 day ago)" {
		t.Error(got)
	}
	v = volume{name: "v", containers: []container{{name: "a"}, {name: "b"}, {name: "c"}, {name: "d"}, {name: "e"}}}
	if note := volumeItems([]volume{v}, now)[0].Note; !strings.HasSuffix(note, "a, b, c, 2 more.") {
		t.Error(note)
	}
}

func TestTotalsCountVolumesOnce(t *testing.T) {
	list := []*Item{{ID: "podman", Safety: Review, Bytes: 36e9}, {ID: volumeID, Safety: Review, Bytes: 12e9, Inside: "podman"},
		{ID: buildCacheID, Safety: Safe, Bytes: 8e9, Inside: "podman"}}
	if got := Totals(list); got[Safe] != 8e9 || got[Review] != 28e9 {
		t.Errorf("got %v", got)
	}
}

func TestDescribeKeepsVolumeCommands(t *testing.T) {
	list := volumeItems(collectVolumes(only("podman"), fake(nil)), time.Now())
	DescribeMac(list, "/Users/alex", func(string) bool { return true })
	DescribeWindows(list, Env{}, func(string) bool { return true }, func(string) bool { return true }, func(p []string) []string { return p })
	if got := strings.Join(list[0].Commands, "; "); got != "podman rm buildx_buildkit_default; podman volume rm buildx_buildkit_default_state" {
		t.Error(got)
	}
}

func TestCleanBuildCache(t *testing.T) {
	var out bytes.Buffer
	p := ui.NewPrinter(&out, false)
	it := volumeItems(collectVolumes(only("podman"), fake(nil)), time.Now())[0]

	if !cleanBuildCache(it, true, p, fake(nil)) || !strings.Contains(out.String(), "would run: podman volume rm buildx_buildkit_default_state") {
		t.Errorf("dry run printed %q", out.String())
	}
	started := strings.Replace(containersJSON, `"exited"`, `"running"`, 1)
	if cleanBuildCache(it, false, p, fake(map[string]string{"inspect": started})) {
		t.Error("cleaned the cache of a builder that started after the scan")
	}
	if cleanBuildCache(it, false, p, fake(map[string]string{"volume": "!"})) {
		t.Error("cleaned while podman does not answer")
	}
	if cleanBuildCache(&Item{ID: buildCacheID}, false, p, fake(nil)) {
		t.Error("cleaned an item without a volume")
	}

	if runtime.GOOS == "windows" {
		return // the stand-in podman below is a shell script
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	script := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "podman"), []byte("#!/bin/sh\n"+s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(dir, "log")
	script(`echo "$*" >>"` + log + `"; exit 1`)
	if cleanBuildCache(it, false, p, fake(nil)) {
		t.Error("reported success when podman rm failed")
	}
	script(`echo "$*" >>"` + log + `"`)
	if !cleanBuildCache(it, false, p, fake(nil)) {
		t.Error("reported failure")
	}
	got, _ := os.ReadFile(log)
	want := "rm buildx_buildkit_default\nrm buildx_buildkit_default\nvolume rm buildx_buildkit_default_state\n"
	if string(got) != want {
		t.Errorf("ran %q, want %q", got, want)
	}
}

func TestReadTool(t *testing.T) {
	if out, err := readTool("go", "version"); err != nil || !strings.HasPrefix(string(out), "go version") {
		t.Errorf("got %q, %v", out, err)
	}
	if _, err := readTool("medic-no-such-tool"); err == nil {
		t.Error("no error for a missing tool")
	}
}
