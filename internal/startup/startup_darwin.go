package startup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type folder struct {
	dir      string
	kind     string
	allUsers bool
}

// folders are where launchd jobs live, besides Apple's own in /System.
func folders(home string) []folder {
	return []folder{
		{filepath.Join(home, "Library", "LaunchAgents"), "agent", false},
		{"/Library/LaunchAgents", "agent", true},
		{"/Library/LaunchDaemons", "daemon", true},
	}
}

// Tests replace these to run without the real system.
var (
	launchFolders = folders
	runCmd        = func(name string, args ...string) ([]byte, error) { return exec.Command(name, args...).Output() }
	uid           = os.Getuid
)

func output(name string, args ...string) string {
	out, _ := runCmd(name, args...)
	return string(out)
}

// disableCommand is what the person can run to stop a job from starting. A
// daemon belongs to the system, so it needs sudo.
func disableCommand(domain, label string) string {
	if domain == "system" {
		return "sudo launchctl disable system/" + label
	}
	return "launchctl disable " + domain + "/" + label
}

// List reads the launchd jobs apps installed: agents start when the person
// logs in, daemons when the Mac boots. It leaves out Apple's own.
func List(home string) []Entry {
	user := fmt.Sprintf("gui/%d", uid())
	off := map[string]map[string]bool{} // by domain
	var list []Entry
	var domains []string // the launchd domain of each entry
	for _, f := range launchFolders(home) {
		domain := user
		if f.kind == "daemon" {
			domain = "system"
		}
		files, _ := filepath.Glob(filepath.Join(f.dir, "*.plist"))
		for _, file := range files {
			data, err := runCmd("plutil", "-convert", "json", "-o", "-", file)
			if err != nil {
				continue
			}
			j, ok := parsePlist(data)
			if !ok || strings.HasPrefix(j.Label, "com.apple.") {
				continue
			}
			if off[domain] == nil {
				off[domain] = parseDisabled(output("launchctl", "print-disabled", domain))
			}
			e := Entry{Name: j.Label, Kind: f.kind, AllUsers: f.allUsers, Command: j.command(),
				Source: file, Auto: j.auto(), Disabled: j.Disabled || off[domain][j.Label],
				Disable: disableCommand(domain, j.Label)}
			if exe := j.exe(); filepath.IsAbs(exe) {
				_, err := os.Stat(exe)
				e.Missing = os.IsNotExist(err)
			}
			list = append(list, e)
			domains = append(domains, domain)
		}
	}

	var mem map[int]int64
	var cpu map[int]float64
	for i := range list {
		e := &list[i]
		if e.Disabled || e.Missing {
			continue
		}
		pid, running := parseService(output("launchctl", "print", domains[i]+"/"+e.Name))
		if !running {
			continue
		}
		if mem == nil {
			mem = parseResident(output("ps", "-axo", "pid=,rss="))
			// Two samples a second apart: the first one is the average since boot.
			cpu = parseCPU(output("top", "-l", "2", "-s", "1", "-stats", "pid,cpu"))
		}
		e.Running = true
		e.Bytes, e.Known = mem[pid]
		e.CPU, e.CPUKnown = cpu[pid]
	}
	MarkDuplicates(list)
	Sort(list)
	return list
}
