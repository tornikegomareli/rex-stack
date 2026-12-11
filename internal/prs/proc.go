package prs

import (
	"bytes"
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// procArgs reads a process's arguments and environment from the kernel.
func procArgs(pid int) (argv, env []string) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return nil, nil
	}
	argc := int(binary.LittleEndian.Uint32(raw))
	rest := raw[4:]
	// The executable's path, NUL padding, argv, then the environment.
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		return nil, nil
	}
	rest = bytes.TrimLeft(rest[i:], "\x00")
	for len(rest) > 0 {
		j := bytes.IndexByte(rest, 0)
		if j <= 0 {
			break
		}
		if len(argv) < argc {
			argv = append(argv, string(rest[:j]))
		} else {
			env = append(env, string(rest[:j]))
		}
		rest = rest[j+1:]
	}
	return argv, env
}
