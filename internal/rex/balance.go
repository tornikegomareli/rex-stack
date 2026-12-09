package rex

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The Rex app moves a pane after it opens: Autobalance Splits evens out the
// tab's panes, and the snappy animation style grows the pane past its width
// and springs it back. A side pane such as the file tree should appear at its
// width and stay still. So rex-stack turns both off while it opens one, and
// back on a second later.
const (
	balanceAction = "client.setting.interface.splits_focus.autobalance"
	styleAction   = "client.setting.interface.animation.style"
)

// PauseMotion turns off what would move a new pane. Call the function it
// returns once the pane exists. It starts a process that restores the settings
// a second later, even if this program ends first.
func PauseMotion() (resume func()) {
	var balance, style string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); balance = pref("Workspace.balancesSplitsOnCreation") }()
	go func() { defer wg.Done(); style = pref("Workspace.animationStyle") }()
	wg.Wait()

	// Each action with the value that restores it.
	var restore []string
	var mu sync.Mutex
	set := func(action, off, on string) {
		defer wg.Done()
		if Do(action, "value="+off) == nil {
			mu.Lock()
			restore = append(restore, action, "value="+on)
			mu.Unlock()
		}
	}
	// A missing key is the app's default, which is on for Autobalance Splits.
	if balance != "0" {
		wg.Add(1)
		go set(balanceAction, "false", "true")
	}
	// The default animation style is not known, so only a style the person
	// chose is turned off.
	if style != "" && style != "off" {
		wg.Add(1)
		go set(styleAction, "off", style)
	}
	wg.Wait()
	if len(restore) == 0 {
		return func() {}
	}
	return func() {
		self, err := os.Executable()
		if err == nil {
			cmd := exec.Command(self, append([]string{"resume"}, restore...)...)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if cmd.Start() == nil {
				go cmd.Wait()
				return
			}
		}
		Resume(restore, 0)
	}
}

// Resume performs each action with its value, after a wait.
func Resume(pairs []string, wait time.Duration) {
	time.Sleep(wait)
	for i := 0; i+1 < len(pairs); i += 2 {
		Do(pairs[i], pairs[i+1])
	}
}

// pref reads one of the Rex app's settings, or "" when it is not set.
func pref(key string) string {
	out, err := exec.Command("/usr/bin/defaults", "read", "com.superlogical.rex", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Do performs a Rex action, such as a client action of the Rex app.
func Do(action string, args ...string) error {
	bin, err := Bin()
	if err != nil {
		return err
	}
	return exec.Command(bin, append([]string{"do", action}, args...)...).Run()
}
