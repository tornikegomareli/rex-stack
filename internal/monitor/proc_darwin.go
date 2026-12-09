package monitor

/*
#include <libproc.h>
#include <mach/mach.h>
#include <mach/mach_time.h>
#include <sys/resource.h>

static mach_port_t host;

static int usage(int pid, uint64_t *cpu, uint64_t *mem, uint64_t *rd, uint64_t *wr) {
	struct rusage_info_v4 ri;
	if (proc_pid_rusage(pid, RUSAGE_INFO_V4, (rusage_info_t *)&ri) != 0) return -1;
	*cpu = ri.ri_user_time + ri.ri_system_time;
	*mem = ri.ri_phys_footprint;
	*rd = ri.ri_diskio_bytesread;
	*wr = ri.ri_diskio_byteswritten;
	return 0;
}

static int host_cpu(uint64_t *busy, uint64_t *total) {
	if (!host) host = mach_host_self();
	host_cpu_load_info_data_t info;
	mach_msg_type_number_t count = HOST_CPU_LOAD_INFO_COUNT;
	if (host_statistics(host, HOST_CPU_LOAD_INFO, (host_info_t)&info, &count) != KERN_SUCCESS) return -1;
	*busy = (uint64_t)info.cpu_ticks[CPU_STATE_USER] + info.cpu_ticks[CPU_STATE_SYSTEM] + info.cpu_ticks[CPU_STATE_NICE];
	*total = *busy + info.cpu_ticks[CPU_STATE_IDLE];
	return 0;
}

// Memory used, as Activity Monitor counts it: app memory, wired and compressed.
static int host_mem(uint64_t *used) {
	if (!host) host = mach_host_self();
	vm_statistics64_data_t vm;
	mach_msg_type_number_t count = HOST_VM_INFO64_COUNT;
	if (host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&vm, &count) != KERN_SUCCESS) return -1;
	*used = ((uint64_t)vm.internal_page_count - vm.purgeable_count + vm.wire_count + vm.compressor_page_count) * vm_kernel_page_size;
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
}

func readUsage(pid int) (usage, bool) {
	var cpu, mem, rd, wr C.uint64_t
	if C.usage(C.int(pid), &cpu, &mem, &rd, &wr) != 0 {
		return usage{}, false
	}
	return usage{cpu: float64(cpu) * tickNs, mem: uint64(mem), read: uint64(rd), write: uint64(wr)}, true
}

func hostCPU() (busy, total uint64) {
	var b, t C.uint64_t
	C.host_cpu(&b, &t)
	return uint64(b), uint64(t)
}

func hostMemory() (used, total uint64) {
	var u C.uint64_t
	C.host_mem(&u)
	total, _ = unix.SysctlUint64("hw.memsize")
	return uint64(u), total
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
