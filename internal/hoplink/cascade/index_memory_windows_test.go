package cascade

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"testing"
	"unsafe"
)

// Run in a fresh test process per source, to avoid measuring an earlier source's
// allocator high-water mark. Working set includes the Go runtime and test binary.
func TestSourceProcessMemory(t *testing.T) {
	name := os.Getenv("HOPLINK_BENCH_SOURCE")
	if name == "" {
		t.Skip("set HOPLINK_BENCH_SOURCE for isolated Windows RAM measurement")
	}
	var rules []string
	names := []string{name}
	if name == "combined" {
		names = []string{"amnezia.json", "ru-all.json", "geosite.dat"}
	}
	for _, file := range names {
		data, err := os.ReadFile(filepath.Join(os.Getenv("HOPLINK_BENCH_DATA"), file))
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := ParseSourceRules(data)
		if err != nil {
			t.Fatal(err)
		}
		rules = append(rules, parsed...)
	}
	m, err := compilePatterns(rules)
	if err != nil {
		t.Fatal(err)
	}
	rules = nil
	runtime.GC()
	debug.FreeOSMemory()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	type counters struct {
		Size, PageFaults                                                                             uint32
		PeakWorkingSet, WorkingSet, PeakPaged, Paged, PeakNonPaged, NonPaged, Pagefile, PeakPagefile uintptr
	}
	c := counters{}
	c.Size = uint32(unsafe.Sizeof(c))
	get := syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	process, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentProcess").Call()
	ok, _, callErr := get.Call(process, uintptr(unsafe.Pointer(&c)), uintptr(c.Size))
	if ok == 0 {
		t.Fatal(callErr)
	}
	t.Logf("PROCESS %s heap_bytes=%d working_set_bytes=%d peak_working_set_bytes=%d", name, mem.HeapAlloc, c.WorkingSet, c.PeakWorkingSet)
	runtime.KeepAlive(m)
}
