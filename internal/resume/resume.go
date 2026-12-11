// Package resume brings back the Claude Code sessions that ran in Rex panes
// when Rex stopped, such as at a restart of the computer.
//
// Claude Code's hooks record which session runs in which pane. Rex saves its
// panes and brings them back with the same ids, as plain shells. When Rex
// starts again, each pane that had a session runs claude --resume with it.
package resume

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// account is the variable the claude-accounts plugin sets to pick the
// account a session is logged in to.
const account = "CLAUDE_SECURESTORAGE_CONFIG_DIR"

// AccountVar names that variable for other parts.
const AccountVar = account

// Account is the account of the last Claude Code session recorded in a pane,
// or empty.
func Account(block string) string { return load().Panes[block].Account }

// pane is the session that ran in a Rex pane.
type pane struct {
	Session string    `json:"session"`
	Cwd     string    `json:"cwd"`
	Account string    `json:"account,omitempty"`
	Server  string    `json:"server"` // the Rex server it ran under
	At      time.Time `json:"at"`
}

type state struct {
	Panes map[string]pane `json:"panes"` // by block id
}

func statePath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "rex-stack", "resume.json")
}

func load() state {
	s := state{}
	if b, err := os.ReadFile(statePath()); err == nil {
		json.Unmarshal(b, &s)
	}
	if s.Panes == nil {
		s.Panes = map[string]pane{}
	}
	return s
}

// update changes the state under a lock, so the hooks of sessions that start
// at once keep each other's changes.
func update(f func(*state)) error {
	path := statePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	s := load()
	f(&s)
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// server is the id of the running Rex server. It changes each time the server
// starts, so a session recorded under another id has ended with its server.
func server() (string, error) {
	var res struct {
		ID string `json:"instance_id"`
	}
	err := rex.Call("", "server.status", nil, &res)
	return res.ID, err
}

type process struct {
	PID   int    `json:"pid"`
	Name  string `json:"name"`
	Argv0 string `json:"argv0"`
	Cwd   string `json:"cwd"`
}

// foreground is the program a pane runs now.
func foreground(session, block string) (process, error) {
	var res struct {
		Foreground process `json:"foreground"`
	}
	err := rex.Call(session, rex.Terminal+".process", map[string]any{"block_id": block}, &res)
	return res.Foreground, err
}

func (p process) shell() bool {
	name := filepath.Base(strings.TrimPrefix(p.Argv0, "-"))
	return slices.Contains([]string{"zsh", "bash", "fish", "sh", "dash", "ksh", "tcsh", "nu"}, name)
}

func (p process) claude() bool {
	return filepath.Base(p.Argv0) == "claude" || strings.Contains(p.Name, "claude")
}

// Hook takes a Claude Code hook's input. SessionStart records the session a
// pane runs; it runs again after /clear and /resume with the new session.
// SessionEnd forgets the session when the person ended it; a session that a
// signal ended, as when Rex stops, stays. Hook writes nothing to stdout,
// which Claude Code would add to the conversation.
func Hook(in io.Reader) error {
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return nil // not in Rex
	}
	var ev struct {
		Event   string `json:"hook_event_name"`
		Session string `json:"session_id"`
		Cwd     string `json:"cwd"`
		Reason  string `json:"reason"`
	}
	if err := json.NewDecoder(in).Decode(&ev); err != nil {
		return err
	}
	switch ev.Event {
	case "SessionStart":
		if ev.Session == "" {
			return nil
		}
		srv, err := server()
		if err != nil {
			return err
		}
		place, err := rex.Locate(block)
		if err != nil {
			return err
		}
		fg, err := foreground(place.Session, block)
		if err != nil {
			return err
		}
		// Only the program the pane runs counts, not a claude -p that a
		// script in it starts.
		if !above(fg.PID) || printing(fg.PID) {
			return nil
		}
		return update(func(s *state) {
			s.Panes[block] = pane{Session: ev.Session, Cwd: ev.Cwd, Account: os.Getenv(account), Server: srv, At: time.Now()}
		})
	case "SessionEnd":
		if ev.Reason != "prompt_input_exit" && ev.Reason != "logout" {
			return nil
		}
		return update(func(s *state) {
			if s.Panes[block].Session == ev.Session {
				delete(s.Panes, block)
			}
		})
	}
	return nil
}

// above says whether pid is a parent of this process, at any depth.
func above(pid int) bool {
	for p := os.Getppid(); p > 1; {
		if p == pid {
			return true
		}
		k, err := unix.SysctlKinfoProc("kern.proc.pid", p)
		if err != nil {
			return false
		}
		p = int(k.Eproc.Ppid)
	}
	return false
}

func printing(pid int) bool {
	argv, _ := procArgs(pid)
	return slices.Contains(argv, "-p") || slices.Contains(argv, "--print")
}

// Restore resumes each recorded session whose Rex server has stopped since,
// in its own pane, once the pane is back and shows a shell. It forgets panes
// that are gone, and returns a line for each pane it acted on.
func Restore() ([]string, error) {
	srv, err := server()
	if err != nil {
		return nil, err
	}
	s := load()
	var out []string
	gone, done := map[string]bool{}, map[string]string{}
	for block, p := range s.Panes {
		if p.Server == srv {
			continue // it runs, or ended, under this server
		}
		place, err := rex.Locate(block)
		if errors.Is(err, rex.ErrNoBlock) {
			gone[block] = true
			continue
		}
		if err != nil {
			out = append(out, "skipped "+p.Cwd+": "+err.Error())
			continue
		}
		fg, err := waitForShell(place.Session, block)
		switch {
		case err != nil:
			out = append(out, "skipped "+p.Cwd+": "+err.Error())
			continue
		case fg.claude():
			done[block] = p.Session // the person started Claude there already
			continue
		case !fg.shell():
			out = append(out, "skipped "+p.Cwd+": the pane runs "+fg.Argv0)
			continue
		}
		data := command(p, fg.Cwd) + "\r"
		if err := rex.Call(place.Session, rex.Terminal+".write", map[string]any{"block_id": block, "args": map[string]any{"data": data}}, nil); err != nil {
			out = append(out, "skipped "+p.Cwd+": "+err.Error())
			continue
		}
		done[block] = p.Session
		out = append(out, "resumed "+p.Session+" in "+p.Cwd)
	}
	err = update(func(st *state) {
		for b := range gone {
			delete(st.Panes, b)
		}
		for b, session := range done {
			if q, ok := st.Panes[b]; ok && q.Session == session {
				q.Server = srv
				st.Panes[b] = q
			}
		}
	})
	return out, err
}

// waitForShell waits a few seconds for a pane that is still starting.
func waitForShell(session, block string) (process, error) {
	var fg process
	var err error
	for range 10 {
		fg, err = foreground(session, block)
		if err == nil && (fg.shell() || fg.claude()) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fg, err
}

// command is what a pane types to resume its session: in the session's
// folder, logged in to the same account.
func command(p pane, cwd string) string {
	cmd := "claude --resume " + p.Session
	if p.Account != "" {
		cmd = account + "=" + quote(p.Account) + " " + cmd
	}
	if cwd != p.Cwd {
		cmd = "cd " + quote(p.Cwd) + " && " + cmd
	}
	return cmd
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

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

func lookup(env []string, key string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// seed records the sessions that run now, which started before the hooks
// did. Claude Code keeps a file for each running process with its session,
// ~/.claude/sessions/PID.json. The file has no documentation, so this is
// best effort.
func seed(srv string) (int, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return 0, err
	}
	files, _ := filepath.Glob(filepath.Join(home, ".claude", "sessions", "*.json"))
	n := 0
	err = update(func(s *state) {
		for _, f := range files {
			var d struct {
				PID     int    `json:"pid"`
				Session string `json:"sessionId"`
				Cwd     string `json:"cwd"`
				Kind    string `json:"kind"`
			}
			b, err := os.ReadFile(f)
			if err != nil || json.Unmarshal(b, &d) != nil || d.Kind != "interactive" || d.Session == "" {
				continue
			}
			argv, env := procArgs(d.PID)
			block := lookup(env, "REX_BLOCK")
			if block == "" || slices.Contains(argv, "-p") || slices.Contains(argv, "--print") {
				continue
			}
			if old, ok := s.Panes[block]; ok && old.Server == srv {
				continue // a hook recorded it
			}
			s.Panes[block] = pane{Session: d.Session, Cwd: d.Cwd, Account: lookup(env, account), Server: srv, At: time.Now()}
			n++
		}
	})
	return n, err
}

// Setup adds the hooks to Claude Code's user settings, after saving a copy of
// the file, and records the sessions that run now.
func Setup(bin string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, ".claude", "settings.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		raw, err = []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	next, added, err := addHooks(raw, quote(bin)+" sessions hook")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if added {
		mode := os.FileMode(0o600)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		if err := os.WriteFile(path+".rex-stack.bak", raw, mode); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path+".tmp", next, mode); err != nil {
			return nil, err
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			return nil, err
		}
		out = append(out, "added the hooks to "+path+" (the old file is "+path+".rex-stack.bak)")
	} else {
		out = append(out, "the hooks are in "+path+" already")
	}
	srv, err := server()
	if err != nil {
		return out, err
	}
	n, err := seed(srv)
	out = append(out, fmt.Sprintf("recorded %d running %s", n, map[bool]string{true: "session", false: "sessions"}[n == 1]))
	return out, err
}

// field is a key of a JSON object and its value, as written.
type field struct {
	key string
	val json.RawMessage
}

// fields reads a JSON object's keys in order, so a rewrite keeps the order.
func fields(raw []byte) ([]field, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var out []field
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, field{t.(string), v})
	}
	return out, nil
}

func get(fs []field, key string) json.RawMessage {
	for _, f := range fs {
		if f.key == key {
			return f.val
		}
	}
	return nil
}

func set(fs []field, key string, val json.RawMessage) []field {
	for i := range fs {
		if fs[i].key == key {
			fs[i].val = val
			return fs
		}
	}
	return append(fs, field{key, val})
}

func encode(fs []field) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fs {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(f.val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// addHooks adds the command as a SessionStart and a SessionEnd hook, after the
// hooks there are. It keeps the rest of the settings as they are.
func addHooks(raw []byte, command string) ([]byte, bool, error) {
	top, err := fields(raw)
	if err != nil {
		return nil, false, err
	}
	hooksRaw := get(top, "hooks")
	if hooksRaw == nil {
		hooksRaw = json.RawMessage("{}")
	}
	hooks, err := fields(hooksRaw)
	if err != nil {
		return nil, false, fmt.Errorf("hooks: %w", err)
	}
	cmd, _ := json.Marshal(command)
	entry := json.RawMessage(`{"hooks":[{"type":"command","command":` + string(cmd) + `,"timeout":10}]}`)
	added := false
	for _, ev := range []string{"SessionStart", "SessionEnd"} {
		var list []json.RawMessage
		if v := get(hooks, ev); v != nil {
			if err := json.Unmarshal(v, &list); err != nil {
				return nil, false, fmt.Errorf("hooks.%s: %w", ev, err)
			}
		}
		if hasCommand(list, command) {
			continue
		}
		list = append(list, entry)
		hooks = set(hooks, ev, array(list))
		added = true
	}
	if !added {
		return raw, false, nil
	}
	top = set(top, "hooks", encode(hooks))
	var out bytes.Buffer
	if err := json.Indent(&out, encode(top), "", "  "); err != nil {
		return nil, false, err
	}
	out.WriteByte('\n')
	return out.Bytes(), true, nil
}

// array writes the values as they are. json.Marshal would rewrite them, such
// as & as \u0026.
func array(list []json.RawMessage) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, v := range list {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(v)
	}
	b.WriteByte(']')
	return b.Bytes()
}

func hasCommand(list []json.RawMessage, command string) bool {
	for _, e := range list {
		var m struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		}
		json.Unmarshal(e, &m)
		for _, h := range m.Hooks {
			if h.Command == command {
				return true
			}
		}
	}
	return false
}
