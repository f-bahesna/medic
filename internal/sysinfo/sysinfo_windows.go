package sysinfo

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	psapi                    = windows.NewLazySystemDLL("psapi.dll")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetPerformanceInfo   = psapi.NewProc("GetPerformanceInfo")
)

// ReadHost returns the computer name and Windows edition and version.
func ReadHost() Host {
	name, _ := os.Hostname()
	if env := os.Getenv("COMPUTERNAME"); env != "" {
		name = env
	}
	v := windows.RtlGetVersion()
	product := "Windows"
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		if s, _, err := k.GetStringValue("ProductName"); err == nil {
			product = s
		}
		k.Close()
	}
	// Windows 11 still says "Windows 10" in ProductName.
	if v.BuildNumber >= 22000 {
		product = strings.Replace(product, "Windows 10", "Windows 11", 1)
	}
	return Host{Name: name, OS: fmt.Sprintf("Microsoft %s %d.%d.%d", product, v.MajorVersion, v.MinorVersion, v.BuildNumber)}
}

// ReadDisks returns the fixed drives, sorted by letter.
func ReadDisks() []Disk {
	mask, _ := windows.GetLogicalDrives()
	system := strings.ToUpper(os.Getenv("SystemDrive"))
	var disks []Disk
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		name := string(rune('A'+i)) + ":"
		root, _ := windows.UTF16PtrFromString(name + `\`)
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		var avail, total, free uint64
		if windows.GetDiskFreeSpaceEx(root, &avail, &total, &free) != nil || total == 0 {
			continue
		}
		label := make([]uint16, windows.MAX_PATH+1)
		_ = windows.GetVolumeInformation(root, &label[0], uint32(len(label)), nil, nil, nil, nil, 0)
		disks = append(disks, Disk{
			Name:   name,
			Label:  windows.UTF16ToString(label),
			System: name == system,
			Total:  int64(total),
			Free:   int64(free),
			Used:   int64(total - free),
		})
	}
	return disks
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type performanceInformation struct {
	Size              uint32
	CommitTotal       uintptr
	CommitLimit       uintptr
	CommitPeak        uintptr
	PhysicalTotal     uintptr
	PhysicalAvailable uintptr
	SystemCache       uintptr
	KernelTotal       uintptr
	KernelPaged       uintptr
	KernelNonpaged    uintptr
	PageSize          uintptr
	HandleCount       uint32
	ProcessCount      uint32
	ThreadCount       uint32
}

type pageFileInformation struct {
	NextEntryOffset uint32
	TotalSize       uint32
	TotalInUse      uint32
	PeakUsage       uint32
	PageFileName    windows.NTUnicodeString
}

// ReadMemory reads RAM use the way Task Manager shows it.
func ReadMemory() Memory {
	ms := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	_, _, _ = procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	pi := performanceInformation{Size: uint32(unsafe.Sizeof(performanceInformation{}))}
	_, _, _ = procGetPerformanceInfo.Call(uintptr(unsafe.Pointer(&pi)), uintptr(pi.Size))
	page := int64(pi.PageSize)
	if page == 0 {
		page = 4096
	}

	m := Memory{
		Total:       int64(ms.TotalPhys),
		Free:        int64(ms.AvailPhys),
		Used:        int64(ms.TotalPhys - ms.AvailPhys),
		Cached:      int64(pi.SystemCache) * page,
		Committed:   int64(pi.CommitTotal) * page,
		CommitLimit: int64(pi.CommitLimit) * page,
	}
	m.SwapUsed, m.SwapTotal = readPageFile(page)
	m.AvailablePct = int(m.Free * 100 / max(m.Total, 1))
	commitPct := int(m.Committed * 100 / max(m.CommitLimit, 1))
	switch {
	case m.AvailablePct < 10 || commitPct >= 90:
		m.Pressure = "critical"
	case m.AvailablePct < 20 || commitPct >= 80:
		m.Pressure = "warning"
	default:
		m.Pressure = "normal"
	}
	m.TopApps, m.Compressed = readApps()
	return m
}

func readPageFile(page int64) (used, total int64) {
	for _, f := range pageFiles() {
		used += int64(f.inUse) * page
		total += int64(f.size) * page
	}
	return used, total
}

type pageFile struct {
	path        string
	size, inUse uint32 // in pages
}

// pageFiles lists the page files Windows uses, wherever they are: not always
// C:\pagefile.sys, cloud machines often keep it on a temporary drive.
func pageFiles() []pageFile {
	buf := make([]byte, 4096)
	var n uint32
	if windows.NtQuerySystemInformation(windows.SystemPageFileInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)), &n) != nil {
		return nil
	}
	var files []pageFile
	for off := uint32(0); off < n; {
		e := (*pageFileInformation)(unsafe.Pointer(&buf[off]))
		// Names look like \??\C:\pagefile.sys.
		path := strings.TrimPrefix(e.PageFileName.String(), `\??\`)
		files = append(files, pageFile{path: path, size: e.TotalSize, inUse: e.TotalInUse})
		if e.NextEntryOffset == 0 {
			break
		}
		off += e.NextEntryOffset
	}
	return files
}

// readApps keeps the 8 apps using the most memory. It also returns the
// working set of "Memory Compression".
func readApps() ([]App, int64) {
	sum, count, compressed := appMemory()
	if sum == nil {
		return nil, 0
	}
	return topApps(sum, count), compressed
}

// appMemory groups processes by name with their private working sets, Task
// Manager's "Memory" column. The full working set, which Get-Process shows,
// also counts DLLs and other memory shared with other processes, once for
// each of them.
func appMemory() (sum map[string]int64, count map[string]int, compressed int64) {
	ok := eachProcess(func(p *windows.SYSTEM_PROCESS_INFORMATION) {
		if sum == nil {
			sum, count = map[string]int64{}, map[string]int{}
		}
		name := strings.TrimSuffix(p.ImageName.String(), ".exe")
		if name == "Memory Compression" {
			compressed = int64(p.WorkingSetSize)
		}
		sum[name] += p.WorkingSetPrivateSize
		count[name]++
	})
	if !ok {
		return nil, nil, 0
	}
	return sum, count, compressed
}

// processes lists what runs now. Windows does not tell the arguments.
func processes() map[int]process {
	procs := map[int]process{}
	eachProcess(func(p *windows.SYSTEM_PROCESS_INFORMATION) {
		started := windows.Filetime{LowDateTime: uint32(p.CreateTime), HighDateTime: uint32(p.CreateTime >> 32)}
		procs[int(p.UniqueProcessID)] = process{parent: int(p.InheritedFromUniqueProcessID),
			started: time.Unix(0, started.Nanoseconds()), bytes: p.WorkingSetPrivateSize}
	})
	return procs
}

// eachProcess calls fn for every process, or returns false.
func eachProcess(fn func(*windows.SYSTEM_PROCESS_INFORMATION)) bool {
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
			return false
		}
		size = max(size*2, n+64<<10)
	}
	for off := uintptr(0); ; {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[off]))
		if p.UniqueProcessID != 0 {
			fn(p)
		}
		if p.NextEntryOffset == 0 {
			return true
		}
		off += uintptr(p.NextEntryOffset)
	}
}

// IsAdmin reports whether medic runs elevated ("Run as administrator").
func IsAdmin() bool { return windows.GetCurrentProcessToken().IsElevated() }

// SystemDrive is where cleaning frees space, like "C:".
func SystemDrive() string {
	if d := os.Getenv("SystemDrive"); d != "" {
		return strings.ToUpper(d)
	}
	return "C:"
}

// FreeBytes is the free space on the system drive.
func FreeBytes() int64 {
	for _, d := range ReadDisks() {
		if d.System {
			return d.Free
		}
	}
	return 0
}

// TimeMachineSnapshots is a macOS concept.
func TimeMachineSnapshots() int { return 0 }

// SystemFiles are the page files, and the hibernation and swap files on the
// system drive. A directory listing has their size even though they are
// locked.
func SystemFiles() []File {
	var paths []string
	for _, f := range pageFiles() {
		paths = append(paths, f.path)
	}
	root := SystemDrive() + `\`
	paths = append(paths, root+"hiberfil.sys", root+"swapfile.sys")
	var files []File
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[strings.ToLower(p)] {
			continue
		}
		seen[strings.ToLower(p)] = true
		if size, ok := listedSize(p); ok {
			files = append(files, File{Path: p, Bytes: size})
		}
	}
	return files
}

// listedSize reads a file's size from its folder's listing, which works for
// files Windows keeps locked.
func listedSize(path string) (int64, bool) {
	dir, name := filepath.Split(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, false
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			if info, err := e.Info(); err == nil {
				return info.Size(), true
			}
		}
	}
	return 0, false
}
