package app

import (
	"bytes"
	"strings"
	"testing"

	"github.com/f-bahesna/medic/internal/items"
	"github.com/f-bahesna/medic/internal/sysinfo"
	"github.com/f-bahesna/medic/internal/ui"
)

func TestVMMemory(t *testing.T) {
	r := &Report{OS: "macos", Memory: &sysinfo.Memory{Total: 8 << 30}, VMs: []items.VM{
		{Name: "Docker Desktop", Total: 8 << 30, Used: 2 << 30, ContainersOnly: true}, {Name: "small", Total: 2 << 30, Used: 1 << 30}}}
	var out bytes.Buffer
	RenderMemory(ui.NewPrinter(&out, false), r)
	for _, want := range []string{"in use by its containers now, of 8.0 GB it can use", "4.0 GB is enough", "Settings > Resources", "in use inside it now, of 2.0 GB"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing in:\n%s", want, out.String())
		}
	}
	if vms := jsonFromReport(r, false, false).Memory.ContainerVMs; len(vms) != 2 || vms[0] != (jsonVM{"Docker Desktop", 8 << 30, 2 << 30, 4 << 30}) {
		t.Errorf("got %+v", vms)
	}
}

func TestYesLeavesDataAlone(t *testing.T) {
	it := &items.Item{ID: "stopped_container", Safety: items.Caution}
	for _, tc := range []struct {
		yes  bool
		only []string
		want bool
	}{{false, nil, true}, {true, nil, false}, {true, []string{"caution"}, false}, {true, []string{"stopped_container"}, true}} {
		if got := (&cmd{o: Options{Yes: tc.yes, Only: tc.only}}).onlyMatches(it); got != tc.want {
			t.Errorf("--yes %v --only %v: got %v", tc.yes, tc.only, got)
		}
	}
}
