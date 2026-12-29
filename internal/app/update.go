package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/f-bahesna/medic/internal/update"
)

// update is medic update: replace the medic that runs now, and Medic.app when
// it is installed, with the latest release. The only command that goes online. A medic from Homebrew
// or winget is left to them.
func (c *cmd) update() error {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return fmt.Errorf("cannot find the installed medic: %w", err)
	}
	return c.updateAt(exe)
}

func (c *cmd) updateAt(exe string) error {
	p := c.p
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	work, err := os.MkdirTemp("", "medic-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	var release *update.Release
	if c.o.From != "" {
		release, err = update.From(ctx, c.o.From, work)
	} else {
		release, err = update.Latest(ctx, work)
	}
	if err != nil {
		return err
	}

	type part struct {
		name, path, version string
		stage               func(context.Context, string) (*update.Staged, error)
	}
	var parts []part
	app, appVersion, only := update.FindApp(exe, c.home)
	if !only {
		parts = append(parts, part{"medic", exe, c.version, release.StageCommand})
	}
	if app != "" {
		parts = append(parts, part{"Medic.app", app, appVersion, release.StageApp})
	}

	p.Section("Update")
	var old []part
	manager, upgrade := update.Manager(exe)
	managed := false // medic itself is old, and the package manager has to update it
	for _, x := range parts {
		change := x.version + ", up to date"
		if update.Needed(x.version, release.Version) {
			change = x.version + " -> " + p.B(release.Version)
			if x.path == exe && manager != "" {
				managed = true
			} else {
				old = append(old, x)
			}
		}
		p.Printf("  %-10s %s  %s\n", x.name, change, p.G(c.report.tilde(x.path)))
	}
	if managed {
		p.Note("%s installed this medic. Update it with: %s", manager, upgrade)
		if len(old) == 0 {
			return errFailed
		}
	}
	if len(old) == 0 {
		p.Note("The latest version is %s.", release.Version)
		return nil
	}
	if c.o.From == "" {
		p.Note("What is new: %s", update.NotesURL(release.Version))
	}
	if !only && !managed && !update.IsRelease(c.version) {
		p.Note("This medic is a local build; the release replaces it.")
	}
	if c.o.Check {
		p.Note("Run 'medic update' to install it.")
		return errFailed
	}
	if !c.o.Yes {
		ask, err := c.asker("update")
		if err != nil {
			return err
		}
		if !ask.Confirm(fmt.Sprintf("Update to %s?", release.Version)) {
			p.Note("Nothing changed.")
			return nil
		}
	}

	// Prepare every part before changing the first one.
	var staged []*update.Staged
	for _, x := range old {
		p.Note("Downloading and checking %s ...", x.name)
		s, err := x.stage(ctx, x.path)
		if err != nil {
			return fmt.Errorf("nothing changed: %w", err)
		}
		defer s.Discard()
		staged = append(staged, s)
	}
	failed := false
	for i, x := range old {
		if err := staged[i].Apply(); err != nil {
			p.Warn("%s: %v", x.name, err)
			failed = true
			continue
		}
		p.Printf("  Updated %s to %s.\n", x.name, p.B(release.Version))
	}
	if failed || managed {
		return errFailed
	}
	return nil
}
