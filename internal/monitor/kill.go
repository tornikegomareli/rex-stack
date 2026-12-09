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
		if !killable(q) {
			refused++
			continue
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

// killable says whether the monitor may end q. It never ends launchd, itself
// or the process that started it, and a pid must still name the process that
// was read: a pid that a new process took is left alone.
func killable(q *proc) bool {
	if q.pid <= 1 || q.pid == os.Getpid() || q.pid == os.Getppid() {
		return false
	}
	k, err := unix.SysctlKinfoProc("kern.proc.pid", q.pid)
	if err != nil {
		return false
	}
	st := k.Proc.P_starttime
	return int64(st.Sec)*1e6+int64(st.Usec) == q.start
}
