package update

import "testing"

func TestManager(t *testing.T) {
	for exe, want := range map[string]string{
		"/opt/homebrew/Cellar/medic/0.9.0/bin/medic": "Homebrew",
		"/usr/local/Cellar/medic/0.9.0/bin/medic":    "Homebrew",
		`C:\Users\Alex\AppData\Local\Microsoft\WinGet\Packages\f-bahesna.medic_Microsoft.Winget.Source_8wekyb3d8bbwe\medic.exe`: "winget",
		`C:\Program Files\WinGet\Packages\f-bahesna.medic_Microsoft.Winget.Source_8wekyb3d8bbwe\medic.exe`:                      "winget",
		"/Users/alex/.local/bin/medic":                             "",
		"/Applications/Medic.app/Contents/Helpers/medic":           "",
		"/opt/homebrew/Cellar/other/1.0/bin/medic":                 "",
		`C:\Users\Alex\AppData\Local\Programs\medic\bin\medic.exe`: "",
	} {
		name, command := Manager(exe)
		if name != want || (command == "") != (want == "") {
			t.Errorf("%s: got %q, %q, want %q", exe, name, command, want)
		}
	}
}
