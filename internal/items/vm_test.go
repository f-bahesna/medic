package items

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/f-bahesna/medic/internal/ui"
)

const meminfo = "MemTotal:        5008628 kB\nMemFree:          701844 kB\nMemAvailable:    2575028 kB\n"

// vmAnswers are a Podman machine and a Colima that both run, with the docker
// command connected to the engine that "docker info" names.
func vmAnswers(changes map[string]string) runTool {
	all := map[string]string{
		"podman machine list":                       `[{"Name":"off","VMType":"applehv"},{"Name":"dev","Running":true,"VMType":"applehv"}]`,
		"podman system df":                          "Images|1.709GB (60%)\nContainers|25.37kB (0%)\nLocal Volumes|0B (0%)\n",
		"podman machine ssh dev sudo du":            "4187593113\t/var/log/journal\n",
		"podman machine ssh dev cat":                meminfo,
		"colima list":                               `{"name":"default","status":"Running"}` + "\n" + `{"name":"old","status":"Stopped"}` + "\n",
		"colima --profile default ssh -- sudo du":   "1000\n",
		"colima --profile default ssh -- cat":       meminfo,
		"docker info --format {{.OperatingSystem}}": "Docker Desktop|docker-desktop\n",
		"docker info --format {{.MemTotal}}":        "8589934592\n",
		"docker stats":                              "1.5GiB / 8GiB\n512MiB / 8GiB\n",
		"docker system df":                          "Images|2GB (50%)\nBuild Cache|3GB\n",
	}
	for k, v := range changes {
		all[k] = v
	}
	return func(args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")
		for prefix, out := range all {
			if strings.HasPrefix(cmd, prefix) && out != "!" {
				return []byte(out), nil
			}
		}
		return nil, errors.New("failed: " + cmd)
	}
}

func TestVMItems(t *testing.T) {
	type row struct {
		id, safety, inside string
		bytes              int64
		command            string
	}
	podman := []row{{imagesID, Caution, "podman", 1709e6, "podman image prune --all --force"}}
	logs := row{vmLogsID, Safe, "podman", 4187593113 - journalKeep, "podman machine ssh dev sudo journalctl --rotate --vacuum-size=200M"}
	docker := func(inside string) []row {
		return []row{{imagesID, Caution, inside, 2e9, "docker image prune --all --force"}, {builderID, Safe, inside, 3e9, "docker builder prune --all --force"}}
	}
	info := "docker info --format {{.OperatingSystem}}"
	for name, tc := range map[string]struct {
		has     []string
		changes map[string]string
		want    []row
	}{
		"podman":           {[]string{"podman"}, nil, append(podman, logs)},
		"docker desktop":   {[]string{"docker"}, nil, docker("docker")},
		"docker on colima": {[]string{"docker", "colima"}, map[string]string{info: "Ubuntu 24.04|colima\n"}, docker("colima")},
		"colima profile":   {[]string{"docker"}, map[string]string{info: "Ubuntu 24.04|colima-work\n"}, docker("colima")},
		"docker on podman": {[]string{"podman", "docker"}, map[string]string{info: "fedora|localhost\n"}, append(podman, logs)},
		"docker off":       {[]string{"docker"}, map[string]string{info: "!"}, nil},
		"nothing":          {nil, nil, nil},
		"no answers":       {[]string{"podman", "colima"}, map[string]string{"podman machine list": "!", "podman system df": "!", "colima list": "!"}, nil},
		"bad answers":      {[]string{"podman", "colima"}, map[string]string{"podman machine list": "no json", "podman system df": "Images|N/A", "colima list": "no json"}, nil},
		"wsl":              {[]string{"podman"}, map[string]string{"podman machine list": `[{"Name":"w","Running":true,"VMType":"wsl"}]`}, podman},
		"no logs":          {[]string{"podman"}, map[string]string{"podman machine ssh dev sudo du": "!"}, podman},
		"odd logs":         {[]string{"podman"}, map[string]string{"podman machine ssh dev sudo du": "what"}, podman},
	} {
		list := vmItems(only(tc.has...), vmAnswers(tc.changes))
		DescribeMac(list, "/Users/alex", func(string) bool { return true })
		var got []row
		for _, it := range list {
			got = append(got, row{it.ID, it.Safety, it.Inside, it.Bytes, strings.Join(it.Commands, "; ")})
			if !it.CanClean() || !it.Measured {
				t.Errorf("%s: %s cannot be cleaned", name, it.Label)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got\n%v\nwant\n%v", name, got, tc.want)
		}
	}
}

func TestRunAll(t *testing.T) {
	var out bytes.Buffer
	p := ui.NewPrinter(&out, false)
	if !runAll(&Item{run: [][]string{{"docker", "image", "prune"}}}, true, p) || !strings.Contains(out.String(), "would run: docker image prune") {
		t.Error(out.String())
	}
	if runAll(&Item{run: [][]string{{"medic-no-such-tool"}}}, false, p) || runAll(&Item{}, false, p) {
		t.Error("reported success for nothing or a failure")
	}
}

func TestTrim(t *testing.T) {
	podman, colima := "podman machine ssh dev sudo fstrim -v /var", "colima --profile default ssh -- sudo fstrim -a -v"
	for name, tc := range map[string]struct {
		id, inside     string
		podman, colima bool
	}{
		"podman":         {imagesID, "podman", true, false},
		"colima":         {builderID, "colima", false, true},
		"docker desktop": {imagesID, "docker", false, false},
		"downloads":      {podmanDownloadsID, "podman", false, false},
		"other":          {"npm", "", false, false},
	} {
		var out bytes.Buffer
		trim([]*Item{{ID: tc.id, Inside: tc.inside}}, true, ui.NewPrinter(&out, false), only("podman", "colima"), vmAnswers(nil))
		if strings.Contains(out.String(), podman) != tc.podman || strings.Contains(out.String(), colima) != tc.colima {
			t.Errorf("%s: printed %q", name, out.String())
		}
	}
}

func TestReadVMs(t *testing.T) {
	all := only("podman", "colima", "docker")
	vms := readVMs("darwin", all, vmAnswers(nil))
	if len(vms) != 3 {
		t.Fatalf("got %+v", vms)
	}
	for i, want := range []struct {
		name            string
		used, suggested int64
		resize          string
	}{
		{"Podman machine dev", 2433600 << 10, 3584 << 20, "podman machine stop dev && podman machine set --memory 3584 dev && podman machine start dev"},
		{"Colima default", 2433600 << 10, 4 << 30, "colima --profile default stop && colima --profile default start --memory 4"},
		{"Docker Desktop", 2 << 30, 4 << 30, "Docker Desktop > Settings > Resources > Memory limit"},
	} {
		vm := vms[i]
		if vm.Name != want.name || vm.Used != want.used || vm.Suggested() != want.suggested || vm.Resize() != want.resize {
			t.Errorf("got %+v, %d, %s", vm, vm.Suggested(), vm.Resize())
		}
	}
	if vms := readVMs("windows", only("docker"), vmAnswers(nil)); len(vms) != 0 {
		t.Errorf("on Windows got %+v", vms)
	}
	for cmd, bad := range map[string]string{"docker info --format {{.MemTotal}}": "x", "docker stats": "-- / --"} {
		for _, out := range []string{bad, "!"} {
			if vms := readVMs("darwin", only("docker"), vmAnswers(map[string]string{cmd: out})); len(vms) != 0 {
				t.Errorf("%s says %q: got %+v", cmd, out, vms)
			}
		}
	}
	if vms := readVMs("darwin", only("docker"), vmAnswers(map[string]string{"docker stats": "\n"})); len(vms) != 1 || vms[0].Used != 0 {
		t.Errorf("without containers got %+v", vms)
	}
	if vms := readVMs("darwin", only("podman"), vmAnswers(map[string]string{"podman machine ssh dev cat": "MemTotal: 5 kB"})); len(vms) != 0 {
		t.Errorf("without MemAvailable got %+v", vms)
	}
}

func TestSuggested(t *testing.T) {
	const gb = 1 << 30
	for _, tc := range []struct{ total, used, want int64 }{
		{8 * gb, 1 << 20, 2 * gb}, // never below 2 GB
		{8 * gb, 2 * gb, 3 * gb},
		{4 * gb, 5 * gb / 2, 0},  // needs what it has
		{9 * gb / 4, 1 << 20, 0}, // saves too little
	} {
		if got := (VM{Total: tc.total, Used: tc.used}).Suggested(); got != tc.want {
			t.Errorf("%d of %d in use: got %d, want %d", tc.used, tc.total, got, tc.want)
		}
	}
}

func TestStoppedContainer(t *testing.T) {
	now := time.Now()
	pg := container{name: "pg", stopped: true, finished: now.Add(-8 * 24 * time.Hour), volumes: 1}
	with := func(change func(*volume, *container)) volume {
		c := pg
		v := volume{engine: engine{"podman", "Podman", "podman"}, name: anon, mountpoint: "/c", links: 1, bytes: 302e6}
		change(&v, &c)
		v.containers = []container{c}
		return v
	}
	it := volumeItems([]volume{with(func(*volume, *container) {})}, now)[0]
	if it.ID != stoppedID || it.Safety != Caution || !it.CanClean() || !it.NeedsNaming() || !strings.Contains(it.Note, "stopped 8 days ago") {
		t.Errorf("got %+v", it)
	}
	if got := strings.Join(it.Commands, "; "); got != "podman rm pg; podman volume rm "+anon {
		t.Error(got)
	}
	for name, change := range map[string]func(*volume, *container){
		"stopped yesterday": func(_ *volume, c *container) { c.finished = now.Add(-22 * time.Hour) },
		"never started":     func(_ *volume, c *container) { c.finished = time.Time{} },
		"running":           func(_ *volume, c *container) { c.stopped = false },
		"more volumes":      func(_ *volume, c *container) { c.volumes = 2 },
		"named volume":      func(v *volume, _ *container) { v.name = "db" },
		"unknown user":      func(v *volume, _ *container) { v.links = 2 },
	} {
		if it := volumeItems([]volume{with(change)}, now)[0]; it.CanClean() {
			t.Errorf("%s: medic would delete it", name)
		}
	}
}

func TestCleanStoppedContainerLooksAgain(t *testing.T) {
	stopped := strings.Replace(containersJSON, `"created","FinishedAt":"0001-01-01`, `"exited","FinishedAt":"2024-01-01`, 1)
	var it *Item
	for _, i := range volumeItems(collectVolumes(only("podman"), fake(map[string]string{"inspect": stopped})), time.Now()) {
		if i.ID == stoppedID {
			it = i
		}
	}
	if it == nil {
		t.Fatal("the stopped container is not listed")
	}
	var out bytes.Buffer
	p := ui.NewPrinter(&out, false)
	if !cleanVolume(it, true, p, fake(map[string]string{"inspect": stopped})) || !strings.Contains(out.String(), "would run: podman volume rm "+anon) {
		t.Error(out.String())
	}
	started := strings.Replace(stopped, `"exited","FinishedAt":"2024`, `"running","FinishedAt":"2024`, 1)
	if cleanVolume(it, true, p, fake(map[string]string{"inspect": started})) {
		t.Error("cleaned a container that started after the scan")
	}
}
