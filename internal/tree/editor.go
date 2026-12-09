package tree

import (
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/neovim/go-client/nvim"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// editor is the nvim that the tree opens files in, in a pane of the same window.
type editor struct {
	block string
	v     *nvim.Nvim
}

// Messages from nvim.
type (
	bufMsg   string // nvim shows this file
	wroteMsg string // nvim saved this file
)

// setupLua tells the tree which file nvim shows and when it saves one. The
// autocommands remove themselves once the tree is gone.
const setupLua = `
local chan = ...
local group = vim.api.nvim_create_augroup("rexstack_tree_" .. chan, { clear = true })
local function send(event, buf)
  if vim.bo[buf].buftype ~= "" then return end
  local name = vim.api.nvim_buf_get_name(buf)
  if name == "" then return end
  if not pcall(vim.rpcnotify, chan, event, name) then
    pcall(vim.api.nvim_del_augroup_by_id, group)
  end
end
vim.api.nvim_create_autocmd("BufEnter", { group = group, callback = function(ev) send("rexstack_buf", ev.buf) end })
vim.api.nvim_create_autocmd("BufWritePost", { group = group, callback = function(ev) send("rexstack_wrote", ev.buf) end })
local buf = vim.api.nvim_get_current_buf()
if vim.bo[buf].buftype ~= "" then return "" end
return vim.api.nvim_buf_get_name(buf)
`

// openLua opens a file in a normal window, not in a float or a plugin's window.
const openLua = `
local path, how = ...
local function usable(win, strict)
  if vim.api.nvim_win_get_config(win).relative ~= "" then return false end
  return not strict or vim.bo[vim.api.nvim_win_get_buf(win)].buftype == ""
end
local function pick()
  for _, strict in ipairs({ true, false }) do
    for _, win in ipairs(vim.api.nvim_tabpage_list_wins(0)) do
      if usable(win, strict) then return win end
    end
  end
end
if not usable(vim.api.nvim_get_current_win(), true) then
  local win = pick()
  if win then vim.api.nvim_set_current_win(win) end
end
vim.cmd("stopinsert")
local cmd = ({ vsplit = "vsplit", split = "split", tab = "tabedit" })[how] or "edit"
local ok, err = pcall(vim.cmd, cmd .. " " .. vim.fn.fnameescape(path))
return ok and "" or tostring(err)
`

// renameLua moves the buffers of a renamed file or folder to the new path, as
// neo-tree does. Unsaved changes move with them.
const renameLua = `
local from, to = ...
for _, buf in ipairs(vim.api.nvim_list_bufs()) do
  local name = vim.api.nvim_buf_get_name(buf)
  local new
  if name == from then
    new = to
  elseif name:sub(1, #from + 1) == from .. "/" then
    new = to .. name:sub(#from + 1)
  end
  if new and vim.api.nvim_buf_is_loaded(buf) and vim.bo[buf].buftype == "" then
    local nb = vim.fn.bufadd(new)
    vim.fn.bufload(nb)
    vim.bo[nb].buflisted = true
    if vim.bo[buf].modified then
      vim.api.nvim_buf_set_lines(nb, 0, -1, false, vim.api.nvim_buf_get_lines(buf, 0, -1, false))
    end
    for _, win in ipairs(vim.fn.win_findbuf(buf)) do
      vim.api.nvim_win_set_buf(win, nb)
    end
    pcall(vim.api.nvim_buf_delete, buf, { force = true })
  end
end
`

// trashLua closes the unchanged buffers of a file or folder that went to the Trash.
const trashLua = `
local path = ...
for _, buf in ipairs(vim.api.nvim_list_bufs()) do
  local name = vim.api.nvim_buf_get_name(buf)
  if (name == path or name:sub(1, #path + 1) == path .. "/") and not vim.bo[buf].modified then
    if _G.Snacks and Snacks.bufdelete then
      pcall(Snacks.bufdelete, buf)
    else
      pcall(vim.api.nvim_buf_delete, buf, {})
    end
  end
end
`

// lua runs code in nvim. nvim can wait for a key, as at a "Press ENTER" prompt,
// and then a call does not return.
func (e *editor) lua(code string, result any, args ...any) error {
	done := make(chan error, 1)
	go func() { done <- e.v.ExecLua(code, result, args...) }()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		return errors.New("nvim did not answer, it may be waiting for a key")
	}
}

func (e *editor) close() {
	if e != nil && e.v != nil {
		e.v.Close()
	}
}

// connect opens an RPC channel to nvim and follows the file it shows.
func connect(block, sock string, send func(tea.Msg)) (*editor, error) {
	v, err := nvim.Dial(sock, nvim.DialLogf(func(string, ...any) {}))
	if err != nil {
		return nil, err
	}
	v.RegisterHandler("rexstack_buf", func(path string) { send(bufMsg(path)) })
	v.RegisterHandler("rexstack_wrote", func(path string) { send(wroteMsg(path)) })
	e := &editor{block: block, v: v}
	var cur string
	if err := e.lua(setupLua, &cur, v.ChannelID()); err != nil {
		v.Close()
		return nil, err
	}
	if cur != "" {
		send(bufMsg(cur))
	}
	return e, nil
}

// Layout of a Rex window, as session.view gives it.
type layoutNode struct {
	Rect    [4]float64 `json:"rect"`
	BlockID string     `json:"block_id"`
	Split   *struct {
		SplitID   string      `json:"split_id"`
		Direction string      `json:"direction"`
		Ratio     float64     `json:"ratio"`
		Before    *layoutNode `json:"before"`
		After     *layoutNode `json:"after"`
	} `json:"split"`
}

func (n *layoutNode) id() string {
	if n.Split != nil {
		return n.Split.SplitID
	}
	return n.BlockID
}

// blocks lists the blocks in layout order, left to right and top to bottom.
func (n *layoutNode) blocks(out []string) []string {
	if n == nil {
		return out
	}
	if n.Split != nil {
		return n.Split.After.blocks(n.Split.Before.blocks(out))
	}
	return append(out, n.BlockID)
}

// find returns the node of a block.
func (n *layoutNode) find(block string) *layoutNode {
	if n == nil {
		return nil
	}
	if n.BlockID == block {
		return n
	}
	if n.Split == nil {
		return nil
	}
	if f := n.Split.Before.find(block); f != nil {
		return f
	}
	return n.Split.After.find(block)
}

// edge returns the first block of a node, or its last block.
func (n *layoutNode) edge(last bool) string {
	for n.Split != nil {
		if last {
			n = n.Split.After
		} else {
			n = n.Split.Before
		}
	}
	return n.BlockID
}

// parent returns the split that holds block directly, if there is one.
func (n *layoutNode) parent(block string) *layoutNode {
	if n == nil || n.Split == nil {
		return nil
	}
	if n.Split.Before.BlockID == block || n.Split.After.BlockID == block {
		return n
	}
	if p := n.Split.Before.parent(block); p != nil {
		return p
	}
	return n.Split.After.parent(block)
}

// tiled returns the tiled layout of the window that holds block.
func tiled(block string) (rex.Place, *layoutNode, error) {
	place, err := rex.Locate(block)
	if err != nil {
		return place, nil, err
	}
	var view struct {
		Windows []struct {
			WindowID string `json:"window_id"`
			Layers   []struct {
				Kind   string      `json:"kind"`
				Layout *layoutNode `json:"layout"`
			} `json:"layers"`
		} `json:"windows"`
	}
	if err := rex.Call(place.Session, "session.view", map[string]any{"session_id": place.Session}, &view); err != nil {
		return place, nil, err
	}
	for _, w := range view.Windows {
		if w.WindowID != place.Window {
			continue
		}
		for _, l := range w.Layers {
			if l.Kind == "tiled" {
				return place, l.Layout, nil
			}
		}
	}
	return place, nil, errors.New("the tree's window has no tiled layout")
}

func process(session, block string) (pid int, name string) {
	var p struct {
		Foreground struct {
			Pid  int    `json:"pid"`
			Name string `json:"name"`
		} `json:"foreground"`
	}
	if rex.Call(session, rex.Terminal+".process", map[string]any{"block_id": block}, &p) != nil {
		return 0, ""
	}
	return p.Foreground.Pid, p.Foreground.Name
}

// socket finds the RPC socket that nvim makes for itself at start. Since nvim
// 0.10 the terminal UI runs the editor as a child process, which owns the socket.
func socket(pid int) string {
	dir := os.Getenv("TMPDIR")
	if dir == "" {
		if out, err := exec.Command("getconf", "DARWIN_USER_TEMP_DIR").Output(); err == nil {
			dir = strings.TrimSpace(string(out))
		}
	}
	pids := []string{strconv.Itoa(pid)}
	if out, err := exec.Command("pgrep", "-P", strconv.Itoa(pid)).Output(); err == nil {
		pids = append(pids, strings.Fields(string(out))...)
	}
	for _, p := range pids {
		if found, _ := filepath.Glob(filepath.Join(dir, "nvim.*", "*", "nvim."+p+".0")); len(found) > 0 {
			return found[0]
		}
	}
	return ""
}

// opener opens files for the tree. It runs off the UI, so it holds copies.
type opener struct {
	self  string // the tree's block
	root  string
	width int // the tree's width in columns
	send  func(tea.Msg)
}

type openedMsg struct {
	ed  *editor
	err error
}

// open opens a file in the window's nvim. With no nvim, it starts one beside
// the tree. It then moves the focus to nvim, as neo-tree does.
func (o opener) open(ed *editor, path, how string) openedMsg {
	if o.self == "" {
		return openedMsg{err: errors.New("the tree is not in a Rex pane")}
	}
	if ed != nil {
		var x int
		if ed.lua("return 1", &x) != nil {
			ed.close()
			ed = nil
		}
	}
	place, layout, err := tiled(o.self)
	if err != nil {
		return openedMsg{ed: ed, err: err}
	}
	if ed == nil {
		for _, b := range layout.blocks(nil) {
			if b == o.self {
				continue
			}
			if pid, name := process(place.Session, b); name == "nvim" {
				if sock := socket(pid); sock != "" {
					if ed, err = connect(b, sock, o.send); err == nil {
						break
					}
				}
			}
		}
	}
	if ed == nil {
		return o.start(place, layout, path)
	}
	var problem string
	if err := ed.lua(openLua, &problem, path, how); err != nil {
		return openedMsg{ed: ed, err: err}
	}
	if problem != "" {
		return openedMsg{ed: ed, err: errors.New(problem)}
	}
	focus(place.Session, ed.block)
	return openedMsg{ed: ed}
}

// treeWidth is the tree's width in columns, as neo-tree has.
const treeWidth = 40

// start opens nvim with the file in a split beside the tree, then waits for it.
func (o opener) start(place rex.Place, layout *layoutNode, path string) openedMsg {
	// nvim goes between the tree and the rest of the window, and the tree keeps
	// its width. With nothing else in the window, the tree gives nvim most of it.
	anchor, side, keep, ratio := o.self, "after", treeWidth, 0.5
	if share := share(place.Session, layout, o.self, treeWidth); share > 0 {
		ratio = share
	}
	if p := layout.parent(o.self); p != nil && p.Split.Direction == "horizontal" {
		keep = o.width
		if p.Split.Before.BlockID == o.self {
			anchor, side = p.Split.After.id(), "before"
		} else {
			anchor, side = p.Split.Before.id(), "after"
		}
	}
	var res struct {
		BlockIDs []string `json:"block_ids"`
	}
	resume := rex.PauseBalance()
	err := rex.Call(place.Session, "session.new_split", map[string]any{
		"session_id": place.Session,
		"anchor_id":  anchor,
		"direction":  "horizontal",
		"side":       side,
		"ratio":      ratio,
		"focus":      true,
		"layout": map[string]any{"block": map[string]any{
			"flavor": rex.Shell,
			"label":  "nvim",
			// Through the person's shell, so nvim and its tools find what they need.
			"options": map[string]any{"command": []string{"nvim", path}, "interactive": true, "cwd": o.root},
		}},
	}, &res)
	resume()
	if err != nil {
		return openedMsg{err: err}
	}
	if len(res.BlockIDs) == 0 {
		return openedMsg{err: errors.New("Rex made no pane for nvim")}
	}
	block := res.BlockIDs[0]
	go HoldWidth(o.self, keep)
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
		if pid, name := process(place.Session, block); name == "nvim" {
			if sock := socket(pid); sock != "" {
				ed, err := connect(block, sock, o.send)
				return openedMsg{ed: ed, err: err}
			}
		}
	}
	return openedMsg{err: errors.New("nvim did not start")}
}

// OpenSide opens a pane cols wide on one side of the window that holds block,
// across its whole height, and runs command in it.
func OpenSide(block, label, side string, cols int, command []string) error {
	place, layout, err := tiled(block)
	if err != nil {
		return err
	}
	ratio := 0.5
	if share := share(place.Session, layout, block, cols); share > 0 {
		ratio = share
		if side == "after" {
			ratio = 1 - share
		}
	}
	resume := rex.PauseBalance()
	defer resume()
	return rex.Call(place.Session, "session.new_split", map[string]any{
		"session_id": place.Session,
		"anchor_id":  layout.id(),
		"direction":  "horizontal",
		"side":       side,
		"ratio":      ratio,
		"focus":      true,
		"layout": map[string]any{"block": map[string]any{
			"flavor":  rex.Shell,
			"label":   label,
			"options": map[string]any{"command": command, "shell": "none"},
		}},
	}, nil)
}

// share is the part of the window's width that cols columns take, measured
// from block's size. It is 0 when no window shows block.
func share(session string, layout *layoutNode, block string, cols int) float64 {
	n := layout.find(block)
	if n == nil || n.Rect[2] <= 0 {
		return 0
	}
	var size struct {
		Columns int     `json:"columns"`
		Owner   *string `json:"owner"`
	}
	if rex.Call(session, rex.Terminal+".size", map[string]any{"block_id": block}, &size) != nil || size.Columns == 0 || size.Owner == nil {
		return 0
	}
	window := float64(size.Columns) / n.Rect[2]
	return min(0.5, float64(cols)/window)
}

// HoldWidth keeps a pane cols wide while a new layout settles. With
// Autobalance Splits on, the Rex app shares the width evenly after a pane
// opens, and this sets it back.
func HoldWidth(self string, cols int) {
	if self == "" || cols <= 0 {
		return
	}
	for range 15 {
		setWidth(self, cols)
		time.Sleep(100 * time.Millisecond)
	}
}

func setWidth(self string, cols int) {
	place, layout, err := tiled(self)
	if err != nil {
		return
	}
	p, tree := layout.parent(self), layout.find(self)
	if p == nil || tree == nil || p.Split.Direction != "horizontal" || p.Rect[2] <= 0 || tree.Rect[2] <= 0 {
		return
	}
	var size struct {
		Columns int     `json:"columns"`
		Owner   *string `json:"owner"`
	}
	// Without an owner, no window shows the pane and its size is not real.
	if rex.Call(place.Session, rex.Terminal+".size", map[string]any{"block_id": self}, &size) != nil || size.Columns == 0 || size.Owner == nil {
		return
	}
	window := float64(size.Columns) / tree.Rect[2]
	share := min(0.5, float64(cols)/(window*p.Rect[2]))
	before, after, ratio := self, p.Split.After.edge(false), share
	if p.Split.After.BlockID == self {
		before, after, ratio = p.Split.Before.edge(true), self, 1-share
	}
	if math.Abs(p.Split.Ratio-ratio) < 0.01 {
		return
	}
	rex.Call(place.Session, "session.resize_pane", map[string]any{
		"session_id":      place.Session,
		"direction":       "horizontal",
		"before_block_id": before,
		"after_block_id":  after,
		"ratio":           ratio,
	}, nil)
}

func focus(session, block string) {
	rex.Call(session, "session.focus_block", map[string]any{"session_id": session, "block_id": block}, nil)
}
