package items

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/f-bahesna/medic/internal/ui"
)

// Podman and Docker volumes. They live inside a virtual machine's disk, so
// they are read by asking the tool, which only answers while its machine runs.
//
// Only the state of a docker buildx builder is a cache for certain. The unnamed
// volume of a container that stopped days ago goes with that container, when
// you pick it. Any other volume may hold a database, even one no container
// uses, so it is REVIEW.

const (
	buildCacheID = "buildkit_cache"
	volumeID     = "volume"
	stoppedID    = "stopped_container"

	idleDays = 7 // a container stopped this long counts as no longer used
)

// engine is a container tool and the item whose disk holds its volumes.
type engine struct{ tool, name, inside string }

type container struct {
	id, name, image string
	stopped         bool
	finished        time.Time // zero when it never ran
	volumes         int       // how many it uses
}

type volume struct {
	engine     engine
	name       string
	mountpoint string
	bytes      int64
	links      int // containers using it according to the tool, -1 if unknown
	containers []container
}

// runTool runs a tool's read-only command and returns what it prints.
type runTool func(args ...string) ([]byte, error)

func readTool(args ...string) ([]byte, error) {
	limit := 30 * time.Second
	if len(args) > 2 && args[1] == "system" && args[2] == "df" {
		limit = 2 * time.Minute // it measures every image and volume
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

// VolumeItems lists the volumes of the container tools that are running now.
func VolumeItems() []*Item { return volumeItems(collectVolumes(has, readTool), time.Now()) }

func collectVolumes(has func(string) bool, run runTool) []volume {
	engines := []engine{{"podman", "Podman", "podman"}, {"docker", "Docker", "docker"}}
	found := make([][]volume, len(engines))
	var wg sync.WaitGroup
	for i, e := range engines {
		if has(e.tool) {
			wg.Go(func() { found[i] = readVolumes(e, run) })
		}
	}
	wg.Wait()
	// The docker command can be connected to Podman: list those volumes once.
	seen := map[string]bool{}
	var out []volume
	for _, v := range append(found[0], found[1]...) {
		if key := v.name + "\n" + v.mountpoint; !seen[key] {
			seen[key] = true
			out = append(out, v)
		}
	}
	return out
}

// readVolumes returns an engine's volumes, or none when any answer is missing:
// without the containers a volume in use would look unused.
func readVolumes(e engine, run runTool) []volume {
	list, err := run(e.tool, "volume", "ls", "--format", "{{.Name}}|{{.Mountpoint}}")
	if err != nil {
		return nil
	}
	var vols []volume
	for _, line := range strings.Split(string(list), "\n") {
		if name, mount, ok := strings.Cut(strings.TrimSpace(line), "|"); ok && safeName.MatchString(name) {
			vols = append(vols, volume{engine: e, name: name, mountpoint: mount, links: -1})
		}
	}
	if len(vols) == 0 {
		return nil
	}

	var usage []byte
	var usageErr error
	inside := e.inside
	var wg sync.WaitGroup
	wg.Go(func() { usage, usageErr = run(e.tool, "system", "df", "-v") })
	if e.tool == "docker" {
		wg.Go(func() {
			if host, err := run("docker", "info", "--format", "{{.Name}}"); err == nil && strings.Contains(string(host), "colima") {
				inside = "colima"
			}
		})
	}
	users, usersErr := readContainers(e, run)
	wg.Wait()
	if usageErr != nil || usersErr != nil {
		return nil
	}
	e.inside = inside
	sizes := parseVolumeUsage(string(usage))
	for i := range vols {
		v := &vols[i]
		v.engine, v.containers = e, users[v.name]
		if s, ok := sizes[v.name]; ok {
			v.bytes, v.links = s.bytes, s.links
		}
	}
	return vols
}

// readContainers returns the containers, running or not, by volume name.
func readContainers(e engine, run runTool) (map[string][]container, error) {
	ids, err := run(e.tool, "ps", "--all", "--quiet", "--no-trunc")
	if err != nil || len(strings.Fields(string(ids))) == 0 {
		return nil, err
	}
	out, err := run(append([]string{e.tool, "inspect", "--type", "container"}, strings.Fields(string(ids))...)...)
	if err != nil {
		return nil, err
	}
	var list []struct {
		ID     string `json:"Id"`
		Name   string
		Config struct{ Image string }
		State  struct{ Status, FinishedAt string }
		Mounts []struct{ Type, Name string }
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, err
	}
	users := map[string][]container{}
	for _, c := range list {
		u := container{id: c.ID, name: strings.TrimPrefix(c.Name, "/"), image: c.Config.Image}
		switch c.State.Status {
		case "exited", "stopped", "dead", "created", "configured":
			u.stopped = true
		}
		if t, err := time.Parse(time.RFC3339Nano, c.State.FinishedAt); err == nil && t.Year() > 1970 {
			u.finished = t
		}
		added := map[string]bool{}
		for _, m := range c.Mounts {
			if m.Type == "volume" {
				added[m.Name] = true
			}
		}
		u.volumes = len(added)
		for name := range added {
			users[name] = append(users[name], u)
		}
	}
	return users, nil
}

type volumeUsage struct {
	bytes int64
	links int
}

// parseVolumeUsage reads the volume table of 'system df -v', which Podman and
// Docker print alike: a name, the number of containers and the size.
func parseVolumeUsage(out string) map[string]volumeUsage {
	sizes := map[string]volumeUsage{}
	inside := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		f := strings.Fields(line)
		switch {
		case strings.HasPrefix(line, "Local Volumes space usage"):
			inside = true
		case strings.Contains(line, " usage:"):
			inside = false
		case inside && len(f) == 3:
			links, err := strconv.Atoi(f[1])
			if bytes, ok := parseSize(f[2]); ok && err == nil {
				sizes[f[0]] = volumeUsage{bytes, links}
			}
		}
	}
	return sizes
}

var sizePattern = regexp.MustCompile(`^([0-9.]+(?:e\+?[0-9]+)?)([kKMGT]?)(i?)B$`)

// parseSize reads a size as the tools print it: 1.5GB is decimal, 1.5GiB is not.
func parseSize(s string) (int64, bool) {
	m := sizePattern.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(m[1], 64)
	base := 1000.0
	if m[3] != "" {
		base = 1024
	}
	power := map[string]float64{"": 0, "k": 1, "K": 1, "M": 2, "G": 3, "T": 4}[m[2]]
	return int64(math.Round(n * math.Pow(base, power))), err == nil
}

var (
	safeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	// docker buildx names a builder's container buildx_buildkit_NAME, and its
	// volume the same with _state behind it.
	builderVolume = regexp.MustCompile(`^(buildx_buildkit_.+)_state$`)
	anonymousName = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func (v *volume) running() bool {
	for _, c := range v.containers {
		if !c.stopped {
			return true
		}
	}
	return false
}

// isIdleBuildCache reports whether the volume is a buildx build cache used by
// nothing but its own stopped builder, the only kind medic deletes.
func (v *volume) isIdleBuildCache() bool {
	m := builderVolume.FindStringSubmatch(v.name)
	if m == nil || v.links != len(v.containers) || len(v.containers) > 1 {
		return false
	}
	for _, c := range v.containers {
		if !c.stopped || c.name != m[1] || !strings.Contains(c.image, "buildkit") {
			return false
		}
	}
	return true
}

// isAbandoned reports whether the volume is unnamed and belongs to one
// container that stopped at least idleDays ago and uses no other volume.
func (v *volume) isAbandoned(now time.Time) bool {
	if !anonymousName.MatchString(v.name) || v.links != 1 || len(v.containers) != 1 {
		return false
	}
	c := v.containers[0]
	return c.stopped && c.volumes == 1 && !c.finished.IsZero() && now.Sub(c.finished) >= idleDays*24*time.Hour
}

// removeCommands are the commands that delete the volume, and first the
// stopped containers that hold it. Without --force they fail when a container
// was started in the meantime.
func (v *volume) removeCommands() [][]string {
	var cmds [][]string
	for _, c := range v.containers {
		cmds = append(cmds, []string{v.engine.tool, "rm", c.name})
	}
	return append(cmds, []string{v.engine.tool, "volume", "rm", v.name})
}

func volumeItems(vols []volume, now time.Time) []*Item {
	var list []*Item
	inUse := map[engine]*Item{}
	users := map[engine][]string{}
	for i := range vols {
		v := &vols[i]
		e := v.engine
		short := v.name
		if anonymousName.MatchString(short) {
			short = short[:12]
		}
		it := Item{ID: volumeID, Safety: Review, Label: fmt.Sprintf("Volume %s (%s)", short, e.name),
			Bytes: v.bytes, Measured: true, Inside: e.inside}
		switch {
		case v.isIdleBuildCache():
			it.ID, it.Safety, it.Cleanable, it.volume = buildCacheID, Safe, true, v
			it.Label = fmt.Sprintf("Build cache %s (%s)", short, e.name)
			it.Note = "Image layers of docker buildx, " + v.lastUse(now) + ". The next build is slower."
			for _, c := range v.removeCommands() {
				it.Commands = append(it.Commands, strings.Join(c, " "))
			}
		case v.isAbandoned(now):
			it.ID, it.Safety, it.Cleanable, it.volume = stoppedID, Caution, true, v
			it.Label = fmt.Sprintf("Stopped container %s and its data (%s)", v.containers[0].name, e.name)
			it.Note = "The data is " + v.lastUse(now) + ". Clean deletes both for good, also a database in it."
			for _, c := range v.removeCommands() {
				it.Commands = append(it.Commands, strings.Join(c, " "))
			}
		case v.running():
			// One line for all of them: there is nothing to do about these.
			group := inUse[e]
			if group == nil {
				it.Label = fmt.Sprintf("Volumes in use (%s)", e.name)
				it.Bytes = 0
				group = &it
				inUse[e] = group
				list = append(list, group)
			}
			group.Bytes += v.bytes
			for _, c := range v.containers {
				if !c.stopped && !contains(users[e], c.name) {
					users[e] = append(users[e], c.name)
				}
			}
			names := users[e]
			if len(names) > 3 {
				names = append(append([]string{}, names[:3]...), fmt.Sprintf("%d more", len(names)-3))
			}
			group.Note = "Keep these, running containers use them: " + strings.Join(names, ", ") + "."
			continue
		case len(v.containers) == 0 && v.links != 0:
			it.Note = "Medic cannot tell what uses it. Check with '" + e.tool + " volume inspect " + v.name + "'."
		default:
			var cmds []string
			for _, c := range v.removeCommands() {
				cmds = append(cmds, "'"+strings.Join(c, " ")+"'")
			}
			use := v.lastUse(now)
			it.Note = strings.ToUpper(use[:1]) + use[1:] + ". May hold a database. If you do not need it: " + strings.Join(cmds, ", then ") + "."
		}
		list = append(list, &it)
	}
	return list
}

// lastUse says which stopped containers use the volume, and since when.
func (v *volume) lastUse(now time.Time) string {
	if len(v.containers) == 0 {
		return "not used by any container"
	}
	var parts []string
	for _, c := range v.containers {
		since := "never started"
		if !c.finished.IsZero() {
			switch days := int(now.Sub(c.finished).Hours() / 24); {
			case days < 1:
				since = "stopped today"
			case days == 1:
				since = "stopped 1 day ago"
			default:
				since = fmt.Sprintf("stopped %d days ago", days)
			}
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", c.name, since))
	}
	return "used only by " + strings.Join(parts, ", ")
}

// cleanVolume deletes a build cache or an abandoned volume, and first its
// stopped container. It looks again before that: the container may have
// started since the list was made.
func cleanVolume(it *Item, dry bool, p *ui.Printer, read runTool) bool {
	if it.volume == nil {
		return false
	}
	for _, v := range readVolumes(it.volume.engine, read) {
		if v.name != it.volume.name || v.mountpoint != it.volume.mountpoint {
			continue
		}
		if !v.isIdleBuildCache() && !(it.ID == stoppedID && v.isAbandoned(time.Now())) {
			break
		}
		for _, c := range v.removeCommands() {
			if !run(p, dry, c...) {
				return false
			}
		}
		if !dry && v.engine.inside == "docker" { // Trim follows for the others
			p.Note("The space is free inside %s now; its disk file may take longer to shrink.", v.engine.name)
		}
		return true
	}
	p.Warn("skipped %s: it is in use, gone, or %s stopped", it.volume.name, it.volume.engine.name)
	return false
}
