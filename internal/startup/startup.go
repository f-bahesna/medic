// Package startup lists what starts on its own when the computer boots or
// the person logs in, and what each of those items uses right now.
//
// It only reads: nothing is changed, disabled or removed.
package startup

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Entry is one thing that starts on its own.
type Entry struct {
	Name     string // the label or display name
	Kind     string // "agent", "daemon", "run key", "startup folder" or "service"
	AllUsers bool   // installed for every user, not only this one
	Command  string // the program it starts, as written by the app
	Source   string // the file or registry key that holds it
	Auto     bool   // starts by itself; false means only when something asks for it
	Disabled bool   // the system is told not to start it
	Running  bool
	Bytes    int64 // memory in use now, when Running and known
	Known    bool  // Bytes is a real number
	CPU      float64
	CPUKnown bool   // CPU is a real number
	Missing  bool   // the program it starts is no longer there
	Dup      bool   // another entry has the same name
	Disable  string // the command that stops it from starting, for the person to run
}

// Sort puts what uses the most memory first, then what is running, then the
// rest by name.
func Sort(list []Entry) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Running != b.Running {
			return a.Running
		}
		if a.Bytes != b.Bytes {
			return a.Bytes > b.Bytes
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
}

// MarkDuplicates flags entries that share a name, like the same Homebrew
// service installed as both an agent and a daemon.
func MarkDuplicates(list []Entry) {
	seen := map[string]int{}
	for _, e := range list {
		seen[strings.ToLower(e.Name)]++
	}
	for i := range list {
		list[i].Dup = seen[strings.ToLower(list[i].Name)] > 1
	}
}

// Total is the memory the running entries use, and how many are running.
func Total(list []Entry) (bytes int64, running int) {
	for _, e := range list {
		if e.Running {
			running++
			bytes += e.Bytes
		}
	}
	return bytes, running
}

// job is what a launchd property list says, as far as medic needs it.
type job struct {
	Label            string
	Program          string
	ProgramArguments []string
	RunAtLoad        bool
	KeepAlive        json.RawMessage
	Disabled         bool
}

// parsePlist reads a launchd property list that plutil converted to JSON.
func parsePlist(data []byte) (job, bool) {
	var j job
	if err := json.Unmarshal(data, &j); err != nil {
		return job{}, false
	}
	return j, j.Label != ""
}

// command is the program the job starts, with its arguments.
func (j job) command() string {
	if len(j.ProgramArguments) > 0 {
		return strings.Join(j.ProgramArguments, " ")
	}
	return j.Program
}

// exe is the program the job starts.
func (j job) exe() string {
	if j.Program != "" {
		return j.Program
	}
	if len(j.ProgramArguments) > 0 {
		return j.ProgramArguments[0]
	}
	return ""
}

// auto reports whether launchd starts the job by itself: at load, or kept
// alive. A job with only sockets, watched paths or a timer starts on demand.
func (j job) auto() bool {
	if j.RunAtLoad {
		return true
	}
	switch k := strings.TrimSpace(string(j.KeepAlive)); k {
	case "", "false", "null", "{}":
		return false
	}
	return true
}

var (
	pidLine   = regexp.MustCompile(`(?m)^\s*pid = (\d+)\s*$`)
	stateLine = regexp.MustCompile(`(?m)^\s*state = (\w+)\s*$`)
)

// parseService reads "launchctl print DOMAIN/LABEL": whether the job runs
// and its process id.
func parseService(out string) (pid int, running bool) {
	if m := stateLine.FindStringSubmatch(out); m != nil && m[1] != "running" {
		return 0, false
	}
	if m := pidLine.FindStringSubmatch(out); m != nil {
		pid, _ = strconv.Atoi(m[1])
		return pid, pid > 0
	}
	return 0, false
}

var disabledLine = regexp.MustCompile(`^\s*"([^"]+)"\s*=>\s*(\w+)\s*$`)

// parseDisabled reads "launchctl print-disabled DOMAIN": the labels that are
// switched off.
func parseDisabled(out string) map[string]bool {
	off := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if m := disabledLine.FindStringSubmatch(line); m != nil && (m[2] == "disabled" || m[2] == "true") {
			off[m[1]] = true
		}
	}
	return off
}

var psLine = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s*$`)

// parseResident reads "ps -axo pid=,rss=" into bytes per process id.
func parseResident(out string) map[int]int64 {
	mem := map[int]int64{}
	for _, line := range strings.Split(out, "\n") {
		if m := psLine.FindStringSubmatch(line); m != nil {
			pid, _ := strconv.Atoi(m[1])
			kb, _ := strconv.ParseInt(m[2], 10, 64)
			mem[pid] = kb * 1024
		}
	}
	return mem
}

// exePath is the program in a command line like
// `"C:\Program Files\App\app.exe" --tray`, or "" if there is none.
func exePath(command string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return ""
	}
	if command[0] == '"' {
		end := strings.IndexByte(command[1:], '"')
		if end < 0 {
			return ""
		}
		return command[1 : end+1]
	}
	// Paths with spaces are often not quoted: take up to the first ".exe".
	if i := strings.Index(strings.ToLower(command), ".exe"); i >= 0 {
		return command[:i+4]
	}
	exe, _, _ := strings.Cut(command, " ")
	return exe
}

// exeName is the lowercase file name of that program.
func exeName(command string) string {
	exe := exePath(command)
	if exe == "" {
		return ""
	}
	return strings.ToLower(filepath.Base(strings.ReplaceAll(exe, `\`, "/")))
}

var cpuLine = regexp.MustCompile(`^\s*(\d+)\s+(\d+(?:\.\d+)?)\s*$`)

// parseCPU reads "top -l 2 -stats pid,cpu". top prints every process twice;
// the first sample is the average since boot, so the last line of a process
// is the one that counts.
func parseCPU(out string) map[int]float64 {
	cpu := map[int]float64{}
	for _, line := range strings.Split(out, "\n") {
		if m := cpuLine.FindStringSubmatch(line); m != nil {
			pid, _ := strconv.Atoi(m[1])
			cpu[pid], _ = strconv.ParseFloat(m[2], 64)
		}
	}
	return cpu
}
