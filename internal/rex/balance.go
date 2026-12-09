package rex

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// The Rex app's Autobalance Splits setting evens out a tab's panes each time a
// pane opens. A side pane, such as the file tree, then opens wide and shrinks
// back to its width, which looks like a bounce. So rex-stack turns the setting
// off while it opens a pane, and on again after.
const balanceAction = "client.setting.interface.splits_focus.autobalance"

// PauseBalance turns Autobalance Splits off if it is on. Call the function it
// returns once the new pane exists. It starts a process that turns the setting
// on again a second later, after the app has placed the pane, even if this
// program ends first.
func PauseBalance() (resume func()) {
	out, err := exec.Command("/usr/bin/defaults", "read", "com.superlogical.rex", "Workspace.balancesSplitsOnCreation").Output()
	if err == nil && strings.TrimSpace(string(out)) == "0" {
		return func() {} // the person keeps it off
	}
	if Do(balanceAction, "value=false") != nil {
		return func() {}
	}
	return func() {
		self, err := os.Executable()
		if err != nil {
			Do(balanceAction, "value=true")
			return
		}
		cmd := exec.Command(self, "balance-on")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if cmd.Start() != nil {
			Do(balanceAction, "value=true")
			return
		}
		go cmd.Wait()
	}
}

// ResumeBalance turns Autobalance Splits on again, a second from now.
func ResumeBalance() error {
	time.Sleep(time.Second)
	return Do(balanceAction, "value=true")
}

// Do performs a Rex action, such as a client action of the Rex app.
func Do(action string, args ...string) error {
	bin, err := Bin()
	if err != nil {
		return err
	}
	return exec.Command(bin, append([]string{"do", action}, args...)...).Run()
}
