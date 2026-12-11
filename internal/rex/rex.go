// Package rex calls the Rex server through the rex command.
package rex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The rex command inside the Mac app, for programs that Rex did not start.
const macBin = "Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"

const (
	Terminal = "com.superlogical.terminal"
	Shell    = "com.superlogical.terminal.shell"
)

// Bin finds the rex command.
func Bin() (string, error) {
	if dir := os.Getenv("REX_BIN_DIR"); dir != "" {
		if p := filepath.Join(dir, "rex"); isFile(p) {
			return p, nil
		}
	}
	if p, err := exec.LookPath("rex"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		if p := filepath.Join(home, macBin); isFile(p) {
			return p, nil
		}
	}
	return "", errors.New("rex command not found")
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// Call runs one API method. session may be empty for methods that need none.
func Call(session, method string, args, out any) error {
	bin, err := Bin()
	if err != nil {
		return err
	}
	if args == nil {
		args = map[string]any{}
	}
	body, err := json.Marshal(args)
	if err != nil {
		return err
	}
	argv := []string{"api", "call"}
	if session != "" {
		argv = append(argv, "-s", session)
	}
	argv = append(argv, method, string(body))
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(bin, argv...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %s", method, strings.TrimSpace(stderr.String()))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(stdout.Bytes(), out)
}

// ErrNoBlock means Rex has no block with the id.
var ErrNoBlock = errors.New("no such block")

// Place says where a block is.
type Place struct {
	Session string
	Window  string
}

// Locate finds the session and window that hold a block.
func Locate(block string) (Place, error) {
	var res struct {
		Results []struct {
			Status string `json:"status"`
			Target struct {
				SessionID string `json:"session_id"`
				WindowID  string `json:"window_id"`
			} `json:"target"`
		} `json:"results"`
	}
	err := Call("", "target.resolve", map[string]any{"kinds": []string{"block"}, "queries": []string{block}}, &res)
	if err != nil {
		return Place{}, err
	}
	if len(res.Results) == 0 || res.Results[0].Status != "resolved" {
		return Place{}, fmt.Errorf("%w: %s", ErrNoBlock, block)
	}
	t := res.Results[0].Target
	return Place{Session: t.SessionID, Window: t.WindowID}, nil
}

// IsFocused says whether the person is looking at the block: it is the focused
// block of its session's active window.
func IsFocused(session, block string) bool {
	var view struct {
		ActiveWindowID string `json:"active_window_id"`
		Windows        []struct {
			WindowID       string `json:"window_id"`
			FocusedBlockID string `json:"focused_block_id"`
		} `json:"windows"`
	}
	if Call(session, "session.view", nil, &view) != nil {
		return false
	}
	for _, w := range view.Windows {
		if w.WindowID == view.ActiveWindowID {
			return w.FocusedBlockID == block
		}
	}
	return false
}

// Float opens a command in a floating layer and returns the new block.
func Float(p Place, bounds [4]float64, label string, command []string, focus bool) (string, error) {
	var res struct {
		BlockIDs []string `json:"block_ids"`
	}
	err := Call(p.Session, "session.new_layer", map[string]any{
		"session_id": p.Session,
		"window_id":  p.Window,
		"bounds":     bounds,
		"focus":      focus,
		"layout": map[string]any{"block": map[string]any{
			"flavor":  Shell,
			"label":   label,
			"options": map[string]any{"command": command, "shell": "none"},
		}},
	}, &res)
	if err != nil {
		return "", err
	}
	if len(res.BlockIDs) == 0 {
		return "", errors.New("session.new_layer made no block")
	}
	return res.BlockIDs[0], nil
}

// Split opens a command in a new pane to the right of a block, and returns
// the new block.
func Split(session, anchor, label string, command []string, focus bool) (string, error) {
	var res struct {
		BlockIDs []string `json:"block_ids"`
	}
	err := Call(session, "session.new_split", map[string]any{
		"session_id": session,
		"anchor_id":  anchor,
		"direction":  "horizontal",
		"side":       "after",
		"ratio":      0.5,
		"focus":      focus,
		"layout": map[string]any{"block": map[string]any{
			"flavor":  Shell,
			"label":   label,
			"options": map[string]any{"command": command, "shell": "none"},
		}},
	}, &res)
	if err != nil {
		return "", err
	}
	if len(res.BlockIDs) == 0 {
		return "", errors.New("session.new_split made no block")
	}
	return res.BlockIDs[0], nil
}

// Close closes a block. It is not an error if the block is already gone.
func Close(session, block string) {
	_ = Call(session, "block.close", map[string]any{"session_id": session, "block_id": block}, nil)
}

// SplitShell opens a pane to the right of a block, in the folder dir, and
// returns the new block. The command runs as the person's terminals run it:
// through their shell, with its startup files. With no command, the pane
// runs their shell.
func SplitShell(session, anchor, label, dir string, command []string, focus bool) (string, error) {
	return splitShell(session, anchor, label, dir, command, focus, "horizontal", 0.5)
}

// SplitShellBelow is SplitShell for a pane below the block, 40% of its height.
func SplitShellBelow(session, anchor, label, dir string, command []string, focus bool) (string, error) {
	return splitShell(session, anchor, label, dir, command, focus, "vertical", 0.6)
}

func splitShell(session, anchor, label, dir string, command []string, focus bool, direction string, ratio float64) (string, error) {
	options := map[string]any{"cwd": dir}
	if command != nil {
		// Without a command, the pane runs the shell, which reads its files.
		options["command"], options["interactive"] = command, true
	}
	var res struct {
		BlockIDs []string `json:"block_ids"`
	}
	err := Call(session, "session.new_split", map[string]any{
		"session_id": session,
		"anchor_id":  anchor,
		"direction":  direction,
		"side":       "after",
		"ratio":      ratio,
		"focus":      focus,
		"layout": map[string]any{"block": map[string]any{
			"flavor":  Shell,
			"label":   label,
			"options": options,
		}},
	}, &res)
	if err != nil {
		return "", err
	}
	if len(res.BlockIDs) == 0 {
		return "", errors.New("session.new_split made no block")
	}
	return res.BlockIDs[0], nil
}

// Focus focuses a block, and makes its window the active one.
func Focus(session, block string) error {
	return Call(session, "session.focus_block", map[string]any{"session_id": session, "block_id": block}, nil)
}

// Part is one piece of input for a terminal: text typed as is, a paste, or a
// key such as enter.
type Part struct {
	Text  string `json:"text,omitempty"`
	Paste string `json:"paste,omitempty"`
	Key   string `json:"key,omitempty"`
}

// Input sends parts to a terminal in one write, so nothing the person types
// lands between them. A paste followed by enter submits the text.
func Input(session, block string, parts ...Part) error {
	return Call(session, Terminal+".input", map[string]any{"block_id": block, "args": map[string]any{"parts": parts}}, nil)
}
