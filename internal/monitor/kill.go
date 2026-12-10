package monitor

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// signalTree sends sig to p and every process under it, the deepest first, so
// a parent can't start again a child that it sees end. It returns how many
// processes got the signal and how many it could not send to.
func signalTree(p *proc, sig syscall.Signal) (sent, refused int) {
	var order []*proc
	var visit func(q *proc)
	visit = func(q *proc) {
		for _, k := range q.kids {
			visit(k)
		}
		order = append(order, q)
	}
	visit(p)
	for _, q := range order {
		if protected(q) {
			refused++
			continue
		}
		if !alive(q) {
			continue // it has ended, or its pid names a new process
		}
		switch err := syscall.Kill(q.pid, sig); err {
		case nil:
			sent++
		case syscall.ESRCH: // it has ended already
		default:
			refused++
		}
	}
	return sent, refused
}

// protected says whether the monitor must leave q alone: launchd, the
// monitor itself and the process that started it.
func protected(q *proc) bool {
	return q.pid <= 1 || q.pid == os.Getpid() || q.pid == os.Getppid()
}

// alive says whether q still runs: its pid must still name the process that
// was read, so a pid that a new process took is left alone.
func alive(q *proc) bool {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", q.pid)
	if err != nil {
		return false
	}
	st := k.Proc.P_starttime
	return int64(st.Sec)*1e6+int64(st.Usec) == q.start
}
