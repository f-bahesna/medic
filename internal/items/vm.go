package items

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/f-bahesna/medic/internal/ui"
)

// Podman, Docker Desktop and Colima run containers in a virtual machine. This
// is what medic can clean inside it besides volumes, and the memory it uses.

const (
	imagesID          = "unused_images"
	builderID         = "docker_build_cache"
	vmLogsID          = "vm_logs"
	podmanDownloadsID = "podman_downloads"

	journalKeep = 200 << 20 // bytes of system logs kept in a machine
)

// podmanDownloadDirs hold the machine images Podman downloaded, one folder per
// kind of virtual machine. The machines themselves are next to them.
func podmanDownloadDirs(home string) []string {
	var dirs []string
	for _, provider := range []string{"applehv", "libkrun", "qemu"} {
		dirs = append(dirs, filepath.Join(home, ".local/share/containers/podman/machine", provider, "cache"))
	}
	return dirs
}

// machine is a running virtual machine medic can run commands in. Docker
// Desktop's has no way in, so it is not one.
type machine struct {
	inside string   // ID of the item that is its disk
	label  string   // "Podman machine dev"
	ssh    []string // runs a command in it, with the command behind it
	trim   []string // gives freed space back to the Mac, in the machine
	resize string   // changes its memory, with %d for the size in MB
	inGB   bool     // resize takes GB instead
}

func (m machine) command(args ...string) []string { return slices.Concat(m.ssh, args) }

// machines lists the Podman and Colima machines that run now.
func machines(has func(string) bool, read runTool) []machine {
	var podman, colima []machine
	var wg sync.WaitGroup
	if has("podman") {
		wg.Go(func() { podman = podmanMachines(read) })
	}
	if has("colima") {
		wg.Go(func() { colima = colimaMachines(read) })
	}
	wg.Wait()
	return append(podman, colima...)
}

func podmanMachines(read runTool) []machine {
	out, err := read("podman", "machine", "list", "--format", "json")
	var list []struct {
		Name, VMType string
		Running      bool
	}
	if err != nil || json.Unmarshal(out, &list) != nil {
		return nil
	}
	var found []machine
	for _, m := range list {
		// A WSL machine shares its memory and logs with Windows: not counted.
		if m.Running && m.VMType != "wsl" && safeName.MatchString(m.Name) {
			found = append(found, machine{inside: "podman", label: "Podman machine " + m.Name,
				ssh: []string{"podman", "machine", "ssh", m.Name}, trim: []string{"sudo", "fstrim", "-v", "/var"},
				resize: "podman machine stop " + m.Name + " && podman machine set --memory %d " + m.Name + " && podman machine start " + m.Name})
		}
	}
	return found
}

func colimaMachines(read runTool) []machine {
	out, err := read("colima", "list", "--json")
	if err != nil {
		return nil
	}
	var found []machine
	for _, line := range strings.Split(string(out), "\n") { // one object per line
		var m struct{ Name, Status string }
		if json.Unmarshal([]byte(line), &m) == nil && m.Status == "Running" && safeName.MatchString(m.Name) {
			profile := "colima --profile " + m.Name
			found = append(found, machine{inside: "colima", label: "Colima " + m.Name,
				ssh: []string{"colima", "--profile", m.Name, "ssh", "--"}, trim: []string{"sudo", "fstrim", "-a", "-v"},
				resize: profile + " stop && " + profile + " start --memory %d", inGB: true})
		}
	}
	return found
}

// dockerEngine is the engine the docker command talks to: Docker Desktop or
// Colima. Any other is Podman again, or a server that is not on this computer.
func dockerEngine(has func(string) bool, read runTool) (engine, bool) {
	e := engine{"docker", "Docker", "docker"}
	if !has("docker") {
		return e, false
	}
	out, err := read("docker", "info", "--format", "{{.OperatingSystem}}|{{.Name}}")
	system, host, _ := strings.Cut(strings.TrimSpace(string(out)), "|")
	switch {
	case err != nil:
		return e, false
	case strings.HasPrefix(system, "Docker Desktop"):
		return e, true
	case host == "colima" || strings.HasPrefix(host, "colima-"):
		e.inside = "colima"
		return e, true
	}
	return e, false
}

// ContainerItems lists what is inside the container tools that run now. Each
// may take a while to answer, so they are asked at the same time.
func ContainerItems() []*Item {
	var volumes, others []*Item
	var wg sync.WaitGroup
	wg.Go(func() { volumes = VolumeItems() })
	wg.Go(func() { others = vmItems(has, readTool) })
	wg.Wait()
	return append(volumes, others...)
}

// vmItems lists the unused images, build cache and system logs.
func vmItems(has func(string) bool, read runTool) []*Item {
	var podman, docker, logs []*Item
	var wg sync.WaitGroup
	if has("podman") {
		wg.Go(func() { podman = unusedItems(engine{"podman", "Podman", "podman"}, read) })
	}
	wg.Go(func() {
		if e, ok := dockerEngine(has, read); ok {
			docker = unusedItems(e, read)
		}
	})
	wg.Go(func() {
		for _, m := range machines(has, read) {
			if it := machineLogs(m, read); it != nil {
				logs = append(logs, it)
			}
		}
	})
	wg.Wait()
	list := slices.Concat(podman, docker, logs)
	for _, it := range list {
		it.Cleanable, it.Measured = true, true
		for _, c := range it.run {
			it.Commands = append(it.Commands, strings.Join(c, " "))
		}
	}
	return list
}

func unusedItems(e engine, read runTool) []*Item {
	out, err := read(e.tool, "system", "df", "--format", "{{.Type}}|{{.Reclaimable}}")
	if err != nil {
		return nil
	}
	var list []*Item
	for _, line := range strings.Split(string(out), "\n") {
		kind, size, _ := strings.Cut(strings.TrimSpace(line), "|")
		size, _, _ = strings.Cut(size, " ") // "1.709GB (60%)"
		bytes, ok := parseSize(size)
		if !ok || bytes == 0 {
			continue
		}
		switch kind {
		case "Images":
			list = append(list, &Item{ID: imagesID, Safety: Caution, Label: "Unused images (" + e.name + ")", Bytes: bytes, Inside: e.inside,
				Note: "Images no container uses. They are downloaded again when needed, but ones you built yourself have to be built again.",
				run:  [][]string{{e.tool, "image", "prune", "--all", "--force"}}})
		case "Build Cache":
			list = append(list, &Item{ID: builderID, Safety: Safe, Label: "Build cache (" + e.name + ")", Bytes: bytes, Inside: e.inside,
				Note: "Layers of earlier builds. The next build is slower.",
				run:  [][]string{{e.tool, "builder", "prune", "--all", "--force"}}})
		}
	}
	return list
}

func machineLogs(m machine, read runTool) *Item {
	out, err := read(m.command("sudo", "du", "-sB1", "/var/log/journal")...)
	f := strings.Fields(string(out))
	if err != nil || len(f) == 0 {
		return nil
	}
	size, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil || size <= journalKeep {
		return nil
	}
	return &Item{ID: vmLogsID, Safety: Safe, Label: "System logs (" + m.label + ")", Bytes: size - journalKeep, Inside: m.inside,
		Note: "Logs of the virtual machine itself. The newest 200 MB are kept.",
		run:  [][]string{m.command("sudo", "journalctl", "--rotate", "--vacuum-size=200M")}}
}

func runAll(it *Item, dry bool, p *ui.Printer) bool {
	for _, c := range it.run {
		if !run(p, dry, c...) {
			return false
		}
	}
	return len(it.run) > 0
}

// Trim gives the space freed inside a virtual machine back to the Mac. Call it
// after cleaning. Docker Desktop does this by itself.
func Trim(cleaned []*Item, dry bool, p *ui.Printer) { trim(cleaned, dry, p, has, readTool) }

func trim(cleaned []*Item, dry bool, p *ui.Printer, has func(string) bool, read runTool) {
	var inside []string
	for _, it := range cleaned {
		if (it.Inside == "podman" || it.Inside == "colima") && it.ID != podmanDownloadsID {
			inside = append(inside, it.Inside)
		}
	}
	if len(inside) == 0 {
		return
	}
	for _, m := range machines(has, read) {
		if slices.Contains(inside, m.inside) {
			p.Printf("  %s\n", p.B("Give the freed space back to the Mac ("+m.label+")"))
			run(p, dry, m.command(m.trim...)...)
		}
	}
}

// VM is the memory of a running virtual machine for containers, in bytes.
type VM struct {
	Name           string
	Total          int64 // the most it can use
	Used           int64 // in use now, without caches it can drop
	ContainersOnly bool  // Docker Desktop: Used leaves out the machine's own system

	machine machine
}

// ReadVMs reads the virtual machines that run now.
func ReadVMs() []VM { return readVMs(runtime.GOOS, has, readTool) }

func readVMs(goos string, has func(string) bool, read runTool) []VM {
	var vms []VM
	for _, m := range machines(has, read) {
		if out, err := read(m.command("cat", "/proc/meminfo")...); err == nil {
			if total, used, ok := parseMeminfo(string(out)); ok {
				vms = append(vms, VM{Name: m.label, Total: total, Used: used, machine: m})
			}
		}
	}
	// On Windows, Docker Desktop shares the memory of WSL.
	if goos == "darwin" {
		if e, ok := dockerEngine(has, read); ok && e.inside == "docker" {
			if vm, ok := dockerDesktop(read); ok {
				vms = append(vms, vm)
			}
		}
	}
	return vms
}

func parseMeminfo(out string) (total, used int64, ok bool) {
	kb := map[string]int64{}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) >= 2 {
			kb[f[0]], _ = strconv.ParseInt(f[1], 10, 64)
		}
	}
	total, available := kb["MemTotal:"], kb["MemAvailable:"]
	return total << 10, (total - available) << 10, available > 0 && total > available
}

func dockerDesktop(read runTool) (VM, bool) {
	vm := VM{Name: "Docker Desktop", ContainersOnly: true}
	out, err := read("docker", "info", "--format", "{{.MemTotal}}")
	if err != nil {
		return vm, false
	}
	if vm.Total, err = strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err != nil || vm.Total <= 0 {
		return vm, false
	}
	if out, err = read("docker", "stats", "--no-stream", "--format", "{{.MemUsage}}"); err != nil {
		return vm, false
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue // no container runs
		}
		used, _, _ := strings.Cut(line, " / ")
		bytes, ok := parseSize(strings.TrimSpace(used))
		if !ok {
			return vm, false // a sum with a part missing would suggest too little
		}
		vm.Used += bytes
	}
	return vm, true
}

// Suggested is a smaller memory size that fits what the machine uses now with
// half as much on top, or 0 when that would save less than 512 MB.
func (vm VM) Suggested() int64 {
	step := int64(512 << 20)
	if vm.machine.inGB {
		step = 1 << 30
	}
	need := vm.Used * 3 / 2
	if vm.ContainersOnly {
		need += 1 << 30 // for the machine's own system
	}
	want := max((need+step-1)/step*step, 2<<30)
	if vm.Total-want < 512<<20 {
		return 0
	}
	return want
}

// Resize says how to give the machine the suggested memory. It restarts it.
func (vm VM) Resize() string {
	switch {
	case vm.machine.resize == "":
		return "Docker Desktop > Settings > Resources > Memory limit"
	case vm.machine.inGB:
		return fmt.Sprintf(vm.machine.resize, vm.Suggested()>>30)
	}
	return fmt.Sprintf(vm.machine.resize, vm.Suggested()>>20)
}
