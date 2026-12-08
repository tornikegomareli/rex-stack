// Package ide makes Rex the IDE that Claude Code connects to. Claude Code
// shows each edit it wants to make as a diff in a floating Rex pane, where the
// person accepts or rejects it.
//
// The protocol is the one Claude Code speaks to its VS Code and JetBrains
// plugins: MCP over a WebSocket on localhost, found through a lock file in
// ~/.claude/ide. github.com/coder/claudecode.nvim documents it in PROTOCOL.md.
package ide

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/tornikegomareli/rex-stack/internal/diffview"
	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// Version goes to Claude Code in the MCP handshake.
var Version = "dev"

// Where the review pane sits, as fractions of the window.
var bounds = [4]float64{0.05, 0.05, 0.9, 0.9}

type server struct {
	token  string
	cwd    string
	block  string // the pane Claude Code runs in
	place  rex.Place
	self   string
	editor string

	mu      sync.Mutex
	reviews map[string]*review // by tab_name
}

type review struct {
	dir    string
	block  string
	closed chan struct{}
	once   sync.Once
}

func (r *review) close() { r.once.Do(func() { close(r.closed) }) }

// Run starts Claude Code with args, connected to Rex. It returns Claude Code's
// exit code.
func Run(args []string) int {
	claude, err := findClaude()
	if err != nil {
		fmt.Fprintln(os.Stderr, "rexstack:", err)
		return 127
	}
	// With --review-all, Claude Code asks before every edit, even where the
	// person's settings allow edits, so every edit reaches the review pane.
	// An ask rule wins over an allow rule.
	if len(args) > 0 && args[0] == "--review-all" {
		args = append([]string{"--settings", `{"permissions":{"ask":["Edit","Write","MultiEdit","NotebookEdit"]}}`}, args[1:]...)
	}
	cmd := exec.Command(claude, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = os.Environ()

	s, stop, err := start()
	if err != nil {
		// Claude Code still works, only without the review pane.
		fmt.Fprintln(os.Stderr, "rexstack: no Rex review pane:", err)
	} else {
		defer stop()
		cmd.Env = append(cmd.Env, "CLAUDE_CODE_SSE_PORT="+strconv.Itoa(s), "ENABLE_IDE_INTEGRATION=true")
	}

	// The terminal sends Ctrl+C and Ctrl+\ to Claude Code too. Catching them,
	// not ignoring them, lets Claude Code keep its own handling.
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, os.Interrupt, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "rexstack:", err)
		return 127
	}
	go func() {
		for v := range sig {
			if v == syscall.SIGTERM || v == syscall.SIGHUP {
				cmd.Process.Signal(v)
			}
		}
	}()
	err = cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}

// findClaude finds the claude program on PATH that isn't this one.
func findClaude() (string, error) {
	if p := os.Getenv("REXSTACK_CLAUDE"); p != "" {
		return p, nil
	}
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(dir, "claude")
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		if real, _ := filepath.EvalSymlinks(p); real != self {
			return p, nil
		}
	}
	return "", errors.New("claude not found on PATH")
}

// start opens the WebSocket server and writes its lock file. It returns the
// port and a function that removes both.
func start() (int, func(), error) {
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return 0, nil, errors.New("not in a Rex terminal")
	}
	place, err := rex.Locate(block)
	if err != nil {
		return 0, nil, err
	}
	cwd, _ := os.Getwd()
	self, _ := os.Executable()
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return 0, nil, err
	}
	s := &server{
		token: hex.EncodeToString(buf), cwd: cwd, block: block, place: place,
		self: self, editor: findEditor(), reviews: map[string]*review{},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	lock, err := writeLock(port, s.token, cwd)
	if err != nil {
		ln.Close()
		return 0, nil, err
	}
	srv := &http.Server{Handler: s}
	go srv.Serve(ln)
	stop := func() {
		os.Remove(lock)
		srv.Close()
		s.mu.Lock()
		for _, r := range s.reviews {
			r.close()
		}
		s.mu.Unlock()
	}
	return port, stop, nil
}

func writeLock(port int, token, cwd string) (string, error) {
	base := os.Getenv("CLAUDE_CONFIG_DIR")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".claude")
	}
	dir := filepath.Join(base, "ide")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	folders := []string{cwd}
	if top, err := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output(); err == nil {
		if t := strings.TrimSpace(string(top)); t != cwd {
			folders = append(folders, t)
		}
	}
	body, _ := json.Marshal(map[string]any{
		"pid": os.Getpid(), "workspaceFolders": folders, "ideName": "Rex",
		"transport": "ws", "authToken": token,
	})
	path := filepath.Join(dir, strconv.Itoa(port)+".lock")
	return path, os.WriteFile(path, body, 0o600)
}

// findEditor picks the editor for "edit, then accept", as a full path, because
// the review pane starts without this shell's PATH.
func findEditor() string {
	for _, name := range []string{os.Getenv("VISUAL"), os.Getenv("EDITOR"), "nvim", "vim", "vi"} {
		if f := strings.Fields(name); len(f) > 0 {
			if p, err := exec.LookPath(f[0]); err == nil {
				return p
			}
		}
	}
	return ""
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	got := r.Header.Get("x-claude-code-ide-authorization")
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"mcp"}})
	if err != nil {
		return
	}
	c.SetReadLimit(256 << 20) // openDiff carries whole files
	cn := &conn{c: c}
	ctx := r.Context()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		go s.handle(ctx, cn, m)
	}
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type conn struct {
	mu sync.Mutex
	c  *websocket.Conn
}

func (cn *conn) send(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	cn.mu.Lock()
	defer cn.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cn.c.Write(ctx, websocket.MessageText, data)
}

func (cn *conn) reply(id json.RawMessage, result any) {
	cn.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (cn *conn) fail(id json.RawMessage, code int, msg string) {
	cn.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
}

func text(parts ...string) map[string]any {
	content := make([]map[string]string, len(parts))
	for i, p := range parts {
		content[i] = map[string]string{"type": "text", "text": p}
	}
	return map[string]any{"content": content}
}

func jsonText(v any) map[string]any {
	b, _ := json.Marshal(v)
	return text(string(b))
}

func (s *server) handle(ctx context.Context, cn *conn, m message) {
	if len(m.ID) == 0 {
		return // a notification, such as ide_connected
	}
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(m.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-03-26"
		}
		cn.reply(m.ID, map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
			"serverInfo":      map[string]any{"name": "rex-stack", "version": Version},
		})
	case "ping":
		cn.reply(m.ID, map[string]any{})
	case "tools/list":
		cn.reply(m.ID, map[string]any{"tools": tools})
	case "prompts/list":
		cn.reply(m.ID, map[string]any{"prompts": []any{}})
	case "resources/list":
		cn.reply(m.ID, map[string]any{"resources": []any{}})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			cn.fail(m.ID, -32602, err.Error())
			return
		}
		res, err := s.call(ctx, p.Name, p.Arguments)
		if err != nil {
			cn.fail(m.ID, -32000, err.Error())
			return
		}
		cn.reply(m.ID, res)
	default:
		cn.fail(m.ID, -32601, "method not found: "+m.Method)
	}
}

func (s *server) call(ctx context.Context, name string, raw json.RawMessage) (any, error) {
	var a struct {
		FilePath        string `json:"filePath"`
		OldFilePath     string `json:"old_file_path"`
		NewFilePath     string `json:"new_file_path"`
		NewFileContents string `json:"new_file_contents"`
		TabName         string `json:"tab_name"`
	}
	json.Unmarshal(raw, &a)
	switch name {
	case "openDiff":
		return s.openDiff(ctx, a.OldFilePath, a.NewFilePath, a.NewFileContents, a.TabName)
	case "close_tab":
		s.closeReview(a.TabName)
		return text("TAB_CLOSED"), nil
	case "closeAllDiffTabs":
		s.mu.Lock()
		names := make([]string, 0, len(s.reviews))
		for n := range s.reviews {
			names = append(names, n)
		}
		s.mu.Unlock()
		for _, n := range names {
			s.closeReview(n)
		}
		return text(fmt.Sprintf("CLOSED_%d_DIFF_TABS", len(names))), nil
	case "openFile":
		return text("Opened file: " + a.FilePath), nil
	case "getDiagnostics":
		return text("[]"), nil
	case "getOpenEditors":
		return jsonText(map[string]any{"tabs": []any{}}), nil
	case "getWorkspaceFolders":
		return jsonText(map[string]any{
			"success": true, "rootPath": s.cwd,
			"folders": []any{map[string]any{"name": filepath.Base(s.cwd), "uri": "file://" + s.cwd, "path": s.cwd}},
		}), nil
	case "getCurrentSelection", "getLatestSelection":
		return jsonText(map[string]any{"success": false, "message": "No selection available"}), nil
	case "checkDocumentDirty", "saveDocument":
		return jsonText(map[string]any{"success": false, "message": "Document not open: " + a.FilePath}), nil
	}
	return nil, fmt.Errorf("unknown tool %s", name)
}

// openDiff shows the edit in a floating pane and waits for the answer.
func (s *server) openDiff(ctx context.Context, oldPath, newPath, contents, tab string) (any, error) {
	s.closeReview(tab) // a new call with the same tab replaces the diff

	dir, err := os.MkdirTemp("", "rexstack-review-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	status := "edit"
	old, err := os.ReadFile(oldPath)
	if errors.Is(err, os.ErrNotExist) {
		status = "new file"
	} else if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "old"), old, 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "new"), []byte(contents), 0o600); err != nil {
		return nil, err
	}
	rel := newPath
	if r, err := filepath.Rel(s.cwd, newPath); err == nil && !strings.HasPrefix(r, "..") {
		rel = r
	}
	man, _ := json.Marshal(diffview.Manifest{
		Mode: "review", Subtitle: "claude · " + status, Editor: s.editor, GraceMS: 400,
		Files: []diffview.FileSpec{{Path: rel, Status: status, Old: "old", New: "new"}},
	})
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), man, 0o600); err != nil {
		return nil, err
	}

	focus := rex.IsFocused(s.place.Session, s.block)
	block, err := rex.Float(s.place, bounds, "review · "+filepath.Base(newPath), []string{s.self, "diff", dir}, focus)
	if err != nil {
		return nil, err
	}
	r := &review{dir: dir, block: block, closed: make(chan struct{})}
	s.mu.Lock()
	s.reviews[tab] = r
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.reviews[tab] == r {
			delete(s.reviews, tab)
		}
		s.mu.Unlock()
		rex.Close(s.place.Session, block)
	}()

	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-r.closed:
			return text("DIFF_REJECTED", tab), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
		res, err := os.ReadFile(filepath.Join(dir, "result"))
		if err != nil {
			continue
		}
		if string(res) != diffview.Accepted {
			return text("DIFF_REJECTED", tab), nil
		}
		final, err := os.ReadFile(filepath.Join(dir, "new"))
		if err != nil {
			return nil, err
		}
		return text("FILE_SAVED", string(final)), nil
	}
}

func (s *server) closeReview(tab string) {
	s.mu.Lock()
	r := s.reviews[tab]
	delete(s.reviews, tab)
	s.mu.Unlock()
	if r != nil {
		r.close()
	}
}

func schema(props map[string]string, required ...string) map[string]any {
	p := map[string]any{}
	for k, t := range props {
		p[k] = map[string]string{"type": t}
	}
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": p, "required": required}
}

var tools = []map[string]any{
	{"name": "openDiff", "description": "Open a diff of a file for the user to accept or reject. Blocks until they answer.",
		"inputSchema": schema(map[string]string{"old_file_path": "string", "new_file_path": "string", "new_file_contents": "string", "tab_name": "string"},
			"old_file_path", "new_file_path", "new_file_contents", "tab_name")},
	{"name": "close_tab", "description": "Close a diff by its tab name.", "inputSchema": schema(map[string]string{"tab_name": "string"}, "tab_name")},
	{"name": "closeAllDiffTabs", "description": "Close every diff.", "inputSchema": schema(nil)},
	{"name": "openFile", "description": "Open a file.", "inputSchema": schema(map[string]string{"filePath": "string", "preview": "boolean", "startText": "string", "endText": "string", "selectToEndOfLine": "boolean", "makeFrontmost": "boolean"}, "filePath")},
	{"name": "getDiagnostics", "description": "Get diagnostics.", "inputSchema": schema(map[string]string{"uri": "string"})},
	{"name": "getOpenEditors", "description": "List open editors.", "inputSchema": schema(nil)},
	{"name": "getWorkspaceFolders", "description": "List workspace folders.", "inputSchema": schema(nil)},
	{"name": "getCurrentSelection", "description": "Get the current selection.", "inputSchema": schema(nil)},
	{"name": "getLatestSelection", "description": "Get the latest selection.", "inputSchema": schema(nil)},
	{"name": "checkDocumentDirty", "description": "Check whether a document has unsaved changes.", "inputSchema": schema(map[string]string{"filePath": "string"}, "filePath")},
	{"name": "saveDocument", "description": "Save a document.", "inputSchema": schema(map[string]string{"filePath": "string"}, "filePath")},
}
