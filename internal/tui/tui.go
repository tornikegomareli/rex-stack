// Package tui opens a TUI that an agent wrote as a json-render spec, in a Rex
// pane beside the agent, and serves it to that agent over MCP. The drawing
// and the MCP server are in tui/app.ts, which runs on Node.js.
package tui

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// server is the MCP server's name in Claude Code.
const server = "rex-tui"

//go:embed SKILL.md
var skill string

// node returns the command that runs app.ts. With every part of rex-stack,
// app.ts is in the tui folder beside the bin folder of rexstack; with the TUI
// part alone, it is beside the bin folder.
func node(args ...string) (*exec.Cmd, error) {
	bin, err := exec.LookPath("node")
	if err != nil {
		return nil, errors.New("rexstack tui needs Node.js 24 or later")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return nil, err
	}
	plugin := filepath.Dir(filepath.Dir(exe))
	dir := filepath.Join(plugin, "tui")
	if _, err := os.Stat(filepath.Join(dir, "app.ts")); err != nil {
		dir = plugin
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules")); err != nil {
		return nil, fmt.Errorf("run npm ci in %s", dir)
	}
	return exec.Command(bin, append([]string{filepath.Join(dir, "app.ts")}, args...)...), nil
}

// name is the TUI's name for MCP. It comes from the agent's pane, so an agent
// reaches only the TUI it opened.
func name(block string) string {
	return server + "-" + block
}

// Open checks a spec, opens it in a pane to the right of the agent's pane,
// and writes the outcome when the TUI closes.
func Open(spec string, out io.Writer) error {
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return errors.New("run it in a Rex pane")
	}
	spec, err := filepath.Abs(spec)
	if err != nil {
		return err
	}
	check, err := node("check", spec)
	if err != nil {
		return err
	}
	check.Stderr = os.Stderr
	if err := check.Run(); err != nil {
		return errors.New("the spec has the problems above")
	}
	place, err := rex.Locate(block)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "rex-tui-*.json")
	if err != nil {
		return err
	}
	result := f.Name()
	f.Close()
	defer os.Remove(result)
	show, err := node("show", name(block), spec, result)
	if err != nil {
		return err
	}
	pane, err := rex.Split(place.Session, block, "tui", show.Args, true)
	if err != nil {
		return err
	}
	// The TUI writes its outcome, then exits, and Rex closes its pane.
	for {
		time.Sleep(300 * time.Millisecond)
		_, gone := rex.Locate(pane)
		if b, _ := os.ReadFile(result); len(b) > 0 {
			_, err := fmt.Fprintln(out, string(b))
			return err
		}
		if errors.Is(gone, rex.ErrNoBlock) {
			return errors.New("the pane closed with no outcome")
		}
	}
}

// MCP runs the MCP server for the TUI that this agent's pane opened. Claude
// Code starts it, and it has the agent's REX_BLOCK.
func MCP() error {
	cmd, err := node("mcp", name(os.Getenv("REX_BLOCK")))
	if err != nil {
		return err
	}
	return syscall.Exec(cmd.Path, cmd.Args, os.Environ())
}

// Prompt writes how to write a spec.
func Prompt() error {
	cmd, err := node("prompt")
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// Setup adds the MCP server to Claude Code for every project, and the skill
// that says how to use it.
func Setup(bin string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	var lines []string
	if has, err := hasServer(filepath.Join(home, ".claude.json")); err != nil {
		return nil, err
	} else if has {
		lines = append(lines, "Claude Code has the "+server+" MCP server")
	} else {
		add := exec.Command("claude", "mcp", "add", "--scope", "user", server, "--", bin, "tui", "mcp")
		if b, err := add.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("claude mcp add: %s", strings.TrimSpace(string(b)))
		}
		lines = append(lines, "added the "+server+" MCP server to Claude Code")
	}
	dir := filepath.Join(home, ".claude", "skills", server)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(skill, "REXSTACK", "'"+bin+"'")
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o644); err != nil {
		return nil, err
	}
	return append(lines, "wrote the skill "+filepath.Join(dir, "SKILL.md")), nil
}

func hasServer(config string) (bool, error) {
	b, err := os.ReadFile(config)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var c struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return false, err
	}
	_, ok := c.MCPServers[server]
	return ok, nil
}
