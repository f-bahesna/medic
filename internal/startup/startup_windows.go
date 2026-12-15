package startup

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runKey      = `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`
	approvedKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	servicesKey = `SYSTEM\CurrentControlSet\Services`
)

// List reads what Windows starts by itself: the Run registry keys, the
// Startup folders and the services set to start automatically. Task Scheduler
// is not read. Microsoft's own services are left out.
func List(string) []Entry {
	var list []Entry
	for _, src := range []struct {
		root     registry.Key
		access   uint32
		allUsers bool
	}{
		{registry.CURRENT_USER, 0, false},
		{registry.LOCAL_MACHINE, registry.WOW64_64KEY, true},
		{registry.LOCAL_MACHINE, registry.WOW64_32KEY, true},
	} {
		list = append(list, runEntries(src.root, src.access, src.allUsers)...)
	}
	list = append(list, folderEntries()...)
	list = append(list, serviceEntries()...)

	for i := range list {
		e := &list[i]
		if exe, err := registry.ExpandString(exePath(e.Command)); err == nil && filepath.IsAbs(exe) {
			_, err := os.Stat(exe)
			e.Missing = os.IsNotExist(err)
		}
	}

	before := processes()
	time.Sleep(sampleGap)
	after := processes()
	for i := range list {
		e := &list[i]
		exe := exeName(e.Command)
		p, ok := after[exe]
		if e.Disabled || e.Missing || exe == "" || !ok {
			continue
		}
		e.Running, e.Bytes, e.Known = true, p.bytes, true
		if b, ok := before[exe]; ok && p.cpuTime >= b.cpuTime {
			// CPU time is in 100 ns units; all cores together are 100%.
			e.CPU = float64(p.cpuTime-b.cpuTime) / float64(sampleGap/100) / float64(runtime.NumCPU()) * 100
			e.CPUKnown = true
		}
	}
	MarkDuplicates(list)
	Sort(list)
	return list
}

func runEntries(root registry.Key, access uint32, allUsers bool) []Entry {
	k, err := registry.OpenKey(root, runKey, registry.QUERY_VALUE|access)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadValueNames(-1)
	approved, _ := registry.OpenKey(root, approvedKey, registry.QUERY_VALUE|access)
	if approved != 0 {
		defer approved.Close()
	}
	var list []Entry
	for _, name := range names {
		cmd, _, err := k.GetStringValue(name)
		if err != nil {
			continue
		}
		e := Entry{Name: name, Kind: "run key", AllUsers: allUsers, Command: cmd, Source: runKey, Auto: true}
		if approved != 0 {
			if b, _, err := approved.GetBinaryValue(name); err == nil && len(b) > 0 {
				e.Disabled = b[0]&1 == 1 // 02 or 06 enabled, 03 disabled
			}
		}
		list = append(list, e)
	}
	return list
}

func folderEntries() []Entry {
	var list []Entry
	for _, f := range []struct {
		dir      string
		allUsers bool
	}{
		{filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Startup`), false},
		{filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs\StartUp`), true},
	} {
		files, _ := os.ReadDir(f.dir)
		for _, file := range files {
			if strings.EqualFold(file.Name(), "desktop.ini") {
				continue
			}
			name := strings.TrimSuffix(file.Name(), filepath.Ext(file.Name()))
			// A shortcut (.lnk) does not say which program it starts.
			list = append(list, Entry{Name: name, Kind: "startup folder", AllUsers: f.allUsers,
				Source: filepath.Join(f.dir, file.Name()), Auto: true})
		}
	}
	return list
}

func serviceEntries() []Entry {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	windir := strings.ToLower(os.Getenv("SystemRoot"))
	var list []Entry
	for _, name := range names {
		s, err := registry.OpenKey(k, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		start, _, _ := s.GetIntegerValue("Start")
		kind, _, _ := s.GetIntegerValue("Type")
		image, _, _ := s.GetStringValue("ImagePath")
		display, _, _ := s.GetStringValue("DisplayName")
		s.Close()
		// Automatic (2), and a program of its own (0x10) or shared (0x20), not a driver.
		if start != 2 || kind&0x30 == 0 || image == "" {
			continue
		}
		expanded, _ := registry.ExpandString(image)
		if windir != "" && strings.HasPrefix(strings.ToLower(strings.Trim(expanded, `"`)), windir) {
			continue
		}
		if display == "" || strings.HasPrefix(display, "@") {
			display = name
		}
		list = append(list, Entry{Name: display, Kind: "service", AllUsers: true, Command: expanded,
			Source: servicesKey + `\` + name, Auto: true, Disable: "sc config " + name + " start= demand"})
	}
	return list
}

// sampleGap is the time between the two process snapshots that CPU use is
// measured over.
const sampleGap = 500 * time.Millisecond

type process struct {
	bytes   int64 // private working set, Task Manager's "Memory" column
	cpuTime int64 // user and kernel time, in 100 ns units
}

// processes sums the processes of each program, by file name.
func processes() map[string]process {
	size := uint32(1 << 20)
	var buf []byte
	for {
		buf = make([]byte, size)
		var n uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), size, &n)
		if err == nil {
			break
		}
		if err != windows.STATUS_INFO_LENGTH_MISMATCH || size > 64<<20 {
			return nil
		}
		size = max(size*2, n+64<<10)
	}
	all := map[string]process{}
	for off := uintptr(0); ; {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[off]))
		if p.UniqueProcessID != 0 {
			name := strings.ToLower(p.ImageName.String())
			sum := all[name]
			sum.bytes += int64(p.WorkingSetPrivateSize)
			sum.cpuTime += p.UserTime + p.KernelTime
			all[name] = sum
		}
		if p.NextEntryOffset == 0 {
			break
		}
		off += uintptr(p.NextEntryOffset)
	}
	return all
}
