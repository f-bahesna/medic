package update

import "strings"

// Manager returns the package manager that installed the medic at exe, with
// links resolved, and the command that updates it there. Both are empty when
// medic was installed another way. A package manager keeps its own record of
// the version, so medic must not replace the file behind its back.
func Manager(exe string) (name, command string) {
	path := strings.ToLower(strings.ReplaceAll(exe, `\`, "/"))
	switch {
	case strings.Contains(path, "/cellar/medic/"):
		return "Homebrew", "brew upgrade medic"
	case strings.Contains(path, "/winget/packages/f-bahesna.medic_"):
		return "winget", "winget upgrade --id f-bahesna.medic --exact"
	}
	return "", ""
}
