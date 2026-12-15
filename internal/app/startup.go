package app

import (
	"fmt"

	"github.com/f-bahesna/medic/internal/startup"
)

type jsonStartupEntry struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	AllUsers bool   `json:"all_users"`
	Command  string `json:"command"`
	Source   string `json:"source"`
	Auto     bool   `json:"auto"`
	Disabled bool   `json:"disabled"`
	Running  bool   `json:"running"`
	Bytes    int64  `json:"bytes"`
	// Added in a later version; fields are only ever added.
	CPUPercent *float64 `json:"cpu_percent"`
	Missing    bool     `json:"program_missing"`
	Duplicate  bool     `json:"duplicate"`
	Disable    string   `json:"disable_command"`
}

type jsonStartup struct {
	Version string             `json:"version"`
	OS      string             `json:"os"`
	Command string             `json:"command"`
	Running int                `json:"running"`
	Bytes   int64              `json:"bytes"`
	Entries []jsonStartupEntry `json:"entries"`
}

// startupState is the words for when an entry starts, and whether it runs.
func startupState(e startup.Entry) string {
	switch {
	case e.Disabled:
		return "disabled"
	case e.Auto:
		return "automatic"
	}
	return "on demand"
}

// listStartup is medic startup: what starts by itself, and what it uses now.
// Read-only.
func (c *cmd) listStartup() error {
	c.progress.Show("startup items")
	list := startup.List(c.home)
	c.progress.Done()
	return c.renderStartup(list)
}

func (c *cmd) renderStartup(list []startup.Entry) error {
	total, running := startup.Total(list)

	if c.o.JSON {
		out := jsonStartup{Version: c.version, OS: c.report.OS, Command: "startup", Running: running, Bytes: total,
			Entries: []jsonStartupEntry{}}
		for _, e := range list {
			je := jsonStartupEntry{Name: e.Name, Kind: e.Kind, AllUsers: e.AllUsers, Command: e.Command, Source: e.Source,
				Auto: e.Auto, Disabled: e.Disabled, Running: e.Running, Bytes: e.Bytes,
				Missing: e.Missing, Duplicate: e.Dup, Disable: e.Disable}
			if e.CPUKnown {
				cpu := e.CPU
				je.CPUPercent = &cpu
			}
			out.Entries = append(out.Entries, je)
		}
		return c.writeJSON(out)
	}

	p, r := c.p, c.report
	p.Section("Startup items")
	if len(list) == 0 {
		p.Printf("  Nothing starts by itself.\n")
		return nil
	}
	p.Printf("  %s\n", p.G(fmt.Sprintf("%-9s %-7s %-10s %-15s %s", "MEMORY", "CPU", "STARTS", "TYPE", "NAME")))
	var cleanup []startup.Entry
	for _, e := range list {
		mem, cpu := "-", "-"
		switch {
		case e.Running && e.Known:
			mem = r.size(e.Bytes)
		case e.Running:
			mem = "n/a"
		}
		switch {
		case e.Running && e.CPUKnown:
			cpu = fmt.Sprintf("%.1f%%", e.CPU)
		case e.Running:
			cpu = "n/a"
		}
		kind := e.Kind
		if !e.AllUsers {
			kind += " (you)"
		}
		name := e.Name
		switch {
		case e.Missing:
			name += p.G("  program missing")
		case !e.Running && e.Auto && !e.Disabled:
			name += p.G("  not running")
		}
		if e.Dup {
			name += p.G("  duplicate")
		}
		if (e.Missing || e.Dup) && !e.Disabled && e.Disable != "" {
			cleanup = append(cleanup, e)
		}
		p.Printf("  %-9s %-7s %-10s %-15s %s\n", mem, cpu, startupState(e), kind, name)
	}
	p.Printf("\n  %d items, %d running, using %s.\n", len(list), running, p.B(r.size(total)))
	if len(cleanup) > 0 {
		p.Section("Turn off")
		p.Printf("  These items point to a program that is gone, or appear twice. Run the command to stop one:\n")
		for _, e := range cleanup {
			p.Printf("    %s\n", e.Disable)
		}
		p.Printf("\n")
	}
	if r.mac() {
		p.Note("Memory is the resident size of each item's own process, so it is lower than Activity Monitor shows.")
		p.Note("Apple's own items and Login Items are not listed.")
	} else {
		p.Note("Memory is the private working set of the program with the same file name.")
		p.Note("Microsoft's own services and Task Scheduler are not listed.")
	}
	if r.mac() {
		p.Note("medic only lists, it never turns anything off. --json has the command for every item. To undo, use enable instead of disable.")
	} else {
		p.Note("medic only lists, it never turns anything off. Run keys and Startup folders: use Task Manager > Startup apps.")
	}
	return nil
}
