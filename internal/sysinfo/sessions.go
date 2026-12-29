package sysinfo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Session is a Claude Code session that runs now.
type Session struct {
	PID       int
	Folder    string
	Status    string        // working, idle, background or unknown
	For       time.Duration // since the status last changed
	Bytes     int64         // memory of the session and everything it started
	Commands  int           // commands it runs now, -1 when they cannot be seen
	OldestFor time.Duration // how long the oldest of them runs
}

// quiet is how long a working session may go without any sign of progress.
const quiet = time.Hour

// MaybeStuck reports whether the session says it works, but its status has not
// changed for an hour and no command explains why. That is a guess: medic
// cannot see what it waits for.
func (s Session) MaybeStuck() bool {
	return s.Status == "working" && s.Commands == 0 && s.For >= quiet
}

// IdleLong reports whether nobody used the session for an hour.
func (s Session) IdleLong() bool { return s.Status == "idle" && s.For >= quiet }

type process struct {
	parent  int
	started time.Time
	command string // with arguments; empty on Windows
	bytes   int64
}

// sessionStatus translates Claude Code's words. It says shell when it is done
// but a command it left in the background still runs.
var sessionStatus = map[string]string{"busy": "working", "idle": "idle", "shell": "background"}

// ReadSessions lists the Claude Code sessions, the biggest first. Claude Code
// keeps a small file per session in its config folder, ~/.claude unless set
// otherwise. They are not a documented format, so anything unexpected in them
// is left out or unknown. Conversations are never read.
func ReadSessions(home string) []Session {
	files, _ := filepath.Glob(filepath.Join(home, ".claude*", "sessions", "*.json"))
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		more, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
		files = append(files, more...)
	}
	if len(files) == 0 {
		return nil
	}
	return readSessions(files, processes(), time.Now())
}

func readSessions(files []string, procs map[int]process, now time.Time) []Session {
	children := map[int][]int{}
	for pid, p := range procs {
		children[p.parent] = append(children[p.parent], pid)
	}
	seen := map[int]bool{}
	var list []Session
	for _, file := range files {
		var f struct {
			PID             int
			Cwd, Status     string
			StartedAt       int64
			StatusUpdatedAt int64
		}
		raw, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(raw, &f) != nil || f.PID <= 0 || seen[f.PID] {
			continue
		}
		p, ok := procs[f.PID]
		// The file of a session that crashed stays, and another program may
		// have its process number now: one that started later.
		if !ok || p.started.After(time.UnixMilli(f.StartedAt).Add(2*time.Minute)) {
			continue
		}
		seen[f.PID] = true
		s := Session{PID: f.PID, Folder: f.Cwd, Status: "unknown"}
		if word, ok := sessionStatus[f.Status]; ok && f.StatusUpdatedAt > 0 {
			s.Status, s.For = word, max(now.Sub(time.UnixMilli(f.StatusUpdatedAt)), 0)
		}
		if p.command == "" {
			s.Commands = -1
		}
		for _, pid := range children[f.PID] {
			// Claude Code loads a snapshot of your shell for each command.
			// Its other children are helpers, like MCP servers.
			if c := procs[pid]; s.Commands >= 0 && strings.Contains(c.command, "/shell-snapshots/") {
				s.Commands++
				s.OldestFor = max(s.OldestFor, now.Sub(c.started))
			}
		}
		s.Bytes = treeBytes(f.PID, procs, children, map[int]bool{})
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Bytes != list[j].Bytes {
			return list[i].Bytes > list[j].Bytes
		}
		return list[i].PID < list[j].PID
	})
	return list
}

// treeBytes is the memory of a process and everything below it.
func treeBytes(pid int, procs map[int]process, children map[int][]int, done map[int]bool) int64 {
	if done[pid] {
		return 0 // Windows reuses process numbers, so parents can form a loop
	}
	done[pid] = true
	total := procs[pid].bytes
	for _, child := range children[pid] {
		total += treeBytes(child, procs, children, done)
	}
	return total
}

// parseProcesses reads "ps -axo pid=,ppid=,etime=,args=".
func parseProcesses(out string, now time.Time) map[int]process {
	procs := map[int]process{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		parent, err2 := strconv.Atoi(f[1])
		age, ok := parseElapsed(f[2])
		if err1 == nil && err2 == nil && ok {
			procs[pid] = process{parent: parent, started: now.Add(-age), command: strings.Join(f[3:], " ")}
		}
	}
	return procs
}

// parseElapsed reads how long a process runs, as ps prints it: [[days-]hours:]minutes:seconds.
func parseElapsed(s string) (time.Duration, bool) {
	days, clock, ok := strings.Cut(s, "-")
	if !ok {
		days, clock = "0", s
	}
	total, err := strconv.Atoi(days)
	parts := strings.Split(clock, ":")
	if err != nil || len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	if len(parts) == 2 {
		parts = append([]string{"0"}, parts...)
	}
	for i, size := range []int{24, 60, 60} {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return 0, false
		}
		total = total*size + n
	}
	return time.Duration(total) * time.Second, true
}
