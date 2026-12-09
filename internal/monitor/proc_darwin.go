package monitor

/*
#include <libproc.h>
#include <mach/mach.h>
#include <mach/mach_time.h>
#include <sys/resource.h>

static mach_port_t host;

static int usage(int pid, uint64_t *cpu, uint64_t *mem, uint64_t *rd, uint64_t *wr, uint64_t *nj) {
	struct rusage_info_v6 ri;
	if (proc_pid_rusage(pid, RUSAGE_INFO_V6, (rusage_info_t *)&ri) != 0) return -1;
	*cpu = ri.ri_user_time + ri.ri_system_time;
	*mem = ri.ri_phys_footprint;
	*rd = ri.ri_diskio_bytesread;
	*wr = ri.ri_diskio_byteswritten;
	*nj = ri.ri_energy_nj;
	return 0;
}

static int threads(int pid) {
	struct proc_taskinfo ti;
	if (proc_pidinfo(pid, PROC_PIDTASKINFO, 0, &ti, sizeof ti) != sizeof ti) return -1;
	return ti.pti_threadnum;
}

static int exe_path(int pid, char *buf, int n) { return proc_pidpath(pid, buf, n); }

// Each core's busy and total ticks; returns the number of cores.
static int cores(uint64_t *busy, uint64_t *total, int most) {
	if (!host) host = mach_host_self();
	natural_t n;
	processor_info_array_t a;
	mach_msg_type_number_t count;
	if (host_processor_info(host, PROCESSOR_CPU_LOAD_INFO, &n, &a, &count) != KERN_SUCCESS) return -1;
	for (natural_t k = 0; k < n && k < (natural_t)most; k++) {
		unsigned int *t = (unsigned int *)&a[k * CPU_STATE_MAX];
		busy[k] = (uint64_t)t[CPU_STATE_USER] + t[CPU_STATE_SYSTEM] + t[CPU_STATE_NICE];
		total[k] = busy[k] + t[CPU_STATE_IDLE];
	}
	vm_deallocate(mach_task_self(), (vm_address_t)a, count * sizeof(integer_t));
	return n;
}

// Memory as Activity Monitor splits it.
static int mem_parts(uint64_t *app, uint64_t *wired, uint64_t *compressed, uint64_t *cached) {
	if (!host) host = mach_host_self();
	vm_statistics64_data_t vm;
	mach_msg_type_number_t count = HOST_VM_INFO64_COUNT;
	if (host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&vm, &count) != KERN_SUCCESS) return -1;
	*app = ((uint64_t)vm.internal_page_count - vm.purgeable_count) * vm_kernel_page_size;
	*wired = (uint64_t)vm.wire_count * vm_kernel_page_size;
	*compressed = (uint64_t)vm.compressor_page_count * vm_kernel_page_size;
	*cached = ((uint64_t)vm.external_page_count + vm.purgeable_count) * vm_kernel_page_size;
	return 0;
}

static double tick_ns(void) {
	mach_timebase_info_data_t tb;
	mach_timebase_info(&tb);
	return (double)tb.numer / tb.denom;
}
*/
import "C"

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// CPU times from proc_pid_rusage are in Mach ticks, which are not nanoseconds
// on Apple silicon.
var tickNs = float64(C.tick_ns())

// usage is what one process has used since it started.
type usage struct {
	cpu         float64 // nanoseconds
	mem         uint64  // bytes of physical footprint
	read, write uint64  // bytes
	energy      uint64  // nanojoules
}

func readUsage(pid int) (usage, bool) {
	var cpu, mem, rd, wr, nj C.uint64_t
	if C.usage(C.int(pid), &cpu, &mem, &rd, &wr, &nj) != 0 {
		return usage{}, false
	}
	return usage{cpu: float64(cpu) * tickNs, mem: uint64(mem), read: uint64(rd), write: uint64(wr), energy: uint64(nj)}, true
}

func threadCount(pid int) int { return int(C.threads(C.int(pid))) }

func exePath(pid int) string {
	buf := make([]byte, 4096)
	n := C.exe_path(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	if n <= 0 {
		return ""
	}
	return string(buf[:n])
}

// coreTicks reads each core's busy and total ticks.
func coreTicks() (busy, total []uint64) {
	const most = 128
	b, t := make([]C.uint64_t, most), make([]C.uint64_t, most)
	n := int(C.cores(&b[0], &t[0], most))
	for i := 0; i < n && i < most; i++ {
		busy, total = append(busy, uint64(b[i])), append(total, uint64(t[i]))
	}
	return busy, total
}

// memory is the machine's memory, split as Activity Monitor splits it.
type memory struct {
	app, wired, compressed, cached, total uint64
	swap                                  uint64
	pressure                              int // 1 normal, 2 warning, 4 critical
}

func (m memory) used() uint64 { return m.app + m.wired + m.compressed }

func readMemory() memory {
	var app, wired, comp, cached C.uint64_t
	C.mem_parts(&app, &wired, &comp, &cached)
	m := memory{app: uint64(app), wired: uint64(wired), compressed: uint64(comp), cached: uint64(cached)}
	m.total, _ = unix.SysctlUint64("hw.memsize")
	if p, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level"); err == nil {
		m.pressure = int(p)
	}
	// struct xsw_usage: total, available, used.
	if raw, err := unix.SysctlRaw("vm.swapusage"); err == nil && len(raw) >= 24 {
		m.swap = binary.LittleEndian.Uint64(raw[16:24])
	}
	return m
}

// ident names a process. A pid with another start time is another process.
type ident struct {
	pid   int
	start int64 // microseconds
}

type entry struct {
	id   ident
	ppid int
}

// table lists every process with its parent.
func table() ([]entry, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	out := make([]entry, 0, len(procs))
	for _, p := range procs {
		st := p.Proc.P_starttime
		out = append(out, entry{
			id:   ident{pid: int(p.Proc.P_pid), start: int64(st.Sec)*1e6 + int64(st.Usec)},
			ppid: int(p.Eproc.Ppid),
		})
	}
	return out, nil
}

// procName names a process by its argv[0]. For an interpreter such as node, it
// adds the script's file name, as in "node server.js". It shows no other
// arguments, because they can hold secrets.
func procName(pid int) string {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return ""
	}
	return parseArgs(raw)
}

func parseArgs(raw []byte) string {
	if len(raw) < 4 {
		return ""
	}
	argc := int(binary.LittleEndian.Uint32(raw))
	rest := raw[4:]
	// The executable's path, then NUL padding, then argv.
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		return ""
	}
	rest = bytes.TrimLeft(rest[i:], "\x00")
	var args []string
	for len(args) < argc && len(args) < 8 && len(rest) > 0 {
		j := bytes.IndexByte(rest, 0)
		if j < 0 {
			j = len(rest)
		}
		args = append(args, string(rest[:j]))
		rest = rest[min(j+1, len(rest)):]
	}
	if len(args) == 0 {
		return ""
	}
	name := filepath.Base(strings.TrimPrefix(args[0], "-"))
	if interpreter(name) {
		for _, a := range args[1:] {
			if a != "" && !strings.HasPrefix(a, "-") && strings.ContainsAny(a, "/.") {
				return name + " " + filepath.Base(a)
			}
		}
	}
	return name
}

func interpreter(name string) bool {
	for _, p := range []string{"node", "python", "Python", "bun", "deno", "ruby", "perl"} {
		if name == p || strings.HasPrefix(name, p+"3") {
			return true
		}
	}
	return false
}
