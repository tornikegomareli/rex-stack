package monitor

import (
	"os/exec"
	"strconv"
	"strings"
)

// netTotals reads how many bytes each process has received and sent since it
// started. One run of nettop takes about 20 ms. nettop's own repeat mode
// keeps more than one core busy, so the monitor runs it once a sample.
func netTotals() map[int][2]float64 {
	out, err := exec.Command("/usr/bin/nettop", "-n", "-P", "-L", "1", "-x", "-J", "bytes_in,bytes_out").Output()
	if err != nil {
		return nil
	}
	totals := map[int][2]float64{}
	for _, line := range strings.Split(string(out), "\n") {
		if pid, in, out, ok := parseNet(line); ok {
			t := totals[pid]
			totals[pid] = [2]float64{t[0] + in, t[1] + out}
		}
	}
	return totals
}

// parseNet reads a line such as "node.4242,1200,300,".
func parseNet(line string) (pid int, in, out float64, ok bool) {
	f := strings.Split(line, ",")
	if len(f) < 3 {
		return
	}
	dot := strings.LastIndexByte(f[0], '.')
	if dot < 0 {
		return
	}
	var err error
	if pid, err = strconv.Atoi(f[0][dot+1:]); err != nil {
		return
	}
	in, err1 := strconv.ParseFloat(f[1], 64)
	out, err2 := strconv.ParseFloat(f[2], 64)
	return pid, in, out, err1 == nil && err2 == nil
}
