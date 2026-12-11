-- rex-stack: a Claude Code IDE bridge, agent checkpoints, pane snapshots, a file tree,
-- an agent monitor and a pull request inbox.
-- Each part can be turned off, as in `rexd set tornikegomareli.rex-stack snapshot=false`.

local plugin = rexd.plugin
local opts = plugin.options or {}
local BIN = plugin.dir .. "/bin/rexstack"
local TERMINAL = "com.superlogical.terminal"
local SHELL = "com.superlogical.terminal.shell"

local function cwd_of(block)
  local p = rex.block.call(TERMINAL, "process", { block_id = block })
  return p and p.foreground and p.foreground.cwd
end

local function float(label, command, bounds, focus)
  return rex.session.new_layer{
    bounds = bounds or { 0.05, 0.05, 0.9, 0.9 },
    focus = focus,
    layout = rex.layout.block{ flavor = SHELL, label = label, options = { command = command, shell = "none" } },
  }
end

-- Each part has a key. With a leader, as in
-- `rexd set tornikegomareli.rex-stack leader=ctrl+p`, the key is the leader and
-- then one letter, like LazyVim's <leader>e.
local function bind(letter, chord, action)
  rex.bind(opts.leader and (opts.leader .. ">" .. letter) or chord, action)
end

local function run(argv)
  local r, err = rex.exec(argv)
  if not r then
    error("rex-stack: " .. err)
  end
  if not r.ok then
    error("rex-stack: " .. (r.stderr ~= "" and r.stderr or "failed"))
  end
  return r.stdout
end

-- Claude Code with Rex as its IDE. Each edit opens as a diff in a floating
-- pane, where y accepts it and n rejects it.
if opts.ide ~= false then
  rex.action{
    name = "rexstack_claude",
    title = "Claude Code: Start With Rex Review",
    description = "Start Claude Code in a split. Each edit opens as a diff to accept or reject.",
    category = "rex-stack",
    keywords = "claude agent ide diff review edit accept reject",
    run = function(ctx)
      local command = { BIN, "claude" }
      -- Ask before every edit, even where Claude Code's settings allow edits.
      if opts.review_all ~= false then
        command[#command + 1] = "--review-all"
      end
      return rex.session.new_split{
        anchor_id = ctx.block_id,
        direction = "horizontal",
        side = "after",
        focus = true,
        layout = rex.layout.block{
          flavor = SHELL,
          label = "claude",
          -- interactive reads ~/.zshrc, so claude is on PATH.
          options = { command = command, interactive = true, cwd = cwd_of(ctx.block_id) },
        },
      }
    end,
  }
  bind("a", "ctrl+alt+shift+i", "rexstack_claude")
end

-- Checkpoints: the event script saves one each time an agent ends a turn.
local function checkpoint_items(dir)
  local r = rex.exec{ BIN, "checkpoint", "list", "--dir", dir }
  if not (r and r.ok) then
    -- Most often the pane's folder is not in a git repository.
    local why = r and r.stderr:gsub("^rexstack: ", ""):gsub("%s+$", "") or "rexstack did not run"
    local home = os.getenv("HOME") or ""
    local shown = dir:sub(1, #home) == home and "~" .. dir:sub(#home + 1) or dir
    return { { id = "", title = "No checkpoints here", subtitle = shown .. ": " .. why } }
  end
  local items = {}
  for _, e in ipairs(rex.json.decode(r.stdout)) do
    local stat = string.format("+%d −%d · %d %s", e.adds, e.dels, e.files, e.files == 1 and "file" or "files")
    items[#items + 1] = {
      id = e.commit,
      title = e.note,
      subtitle = stat .. " · " .. e.names,
      detail = e.ago .. " · " .. (e.agent ~= "" and e.agent or "agent"),
      icon = "clock",
    }
  end
  if #items == 0 then
    items[1] = { id = "", title = "No checkpoints yet", subtitle = "One appears when an agent ends a turn in this repository" }
  end
  return items
end

local function pick_checkpoint(dir)
  return rex.ui.pick{ title = "Checkpoints", placeholder = "Filter by note, file or agent", items = checkpoint_items(dir) }
end

if opts.checkpoints ~= false then
  rex.action{
    name = "rexstack_checkpoints",
    title = "Checkpoints: Browse…",
    description = "Review an agent's turn, compare it with now, or restore its files.",
    category = "rex-stack",
    keywords = "checkpoint undo rewind restore history diff agent turn",
    -- A script can pass both and skip the questions.
    args = { commit = "string?", action = "string?" },
    run = function(ctx, args)
      local dir = cwd_of(ctx.block_id)
      if not dir then
        return
      end
      local commit, action = args.commit, args.action
      if commit == nil then
        commit = pick_checkpoint(dir)
      end
      if commit == nil or commit == "" then
        return
      end
      local short = commit:sub(1, 7)
      action = action or rex.ui.pick{
        title = "Checkpoint " .. short,
        items = {
          { id = "show", title = "Review this turn", subtitle = "What changed in this turn", icon = "document" },
          { id = "now", title = "Compare with now", subtitle = "Everything that changed since", icon = "branch" },
          { id = "restore", title = "Restore files", subtitle = "The current files are saved as a checkpoint first", icon = "clock" },
        },
      }
      if action == "show" then
        float("checkpoint " .. short, { BIN, "checkpoint", "show", "--dir", dir, commit }, nil, true)
      elseif action == "now" then
        float("since " .. short, { BIN, "checkpoint", "show", "--dir", dir, "--now", commit }, nil, true)
      elseif action == "restore" then
        run{ BIN, "checkpoint", "restore", "--dir", dir, commit }
      end
    end,
  }
  bind("c", "ctrl+alt+shift+z", "rexstack_checkpoints")
end

-- The part of the window's width that cols columns take, measured from block.
local function width_share(layout, block, cols)
  local function find(n)
    if n.block_id == block then
      return n
    end
    if n.split then
      return find(n.split.before) or find(n.split.after)
    end
  end
  local node = find(layout)
  local size = rex.block.call(TERMINAL, "size", { block_id = block })
  -- Without an owner, no window shows the pane and its size is not real.
  if not (node and size and size.owner and size.columns > 0 and node.rect[3] > 0) then
    return 0.5
  end
  return math.min(0.5, cols / (size.columns / node.rect[3]))
end

-- A pane cols wide across the whole height of the window, on one side,
-- labeled label. The key focuses the pane, and closes it when it has the focus.
local function side_pane(ctx, label, side, cols, command)
  local view = rex.session.view{ session_id = ctx.session_id }
  for _, w in ipairs(view and view.windows or {}) do
    local tiled, here, pane
    for _, layer in ipairs(w.layers) do
      if layer.kind == "tiled" then
        tiled = layer
      end
      for _, b in ipairs(layer.blocks) do
        if b.block_id == ctx.block_id then
          here = true
        end
        if b.label == label and layer.kind == "tiled" then
          pane = b.block_id
        end
      end
    end
    if here and tiled then
      if pane == ctx.block_id then
        return rex.call("block.close", { session_id = ctx.session_id, block_id = pane })
      elseif pane then
        return rex.session.focus_block{ session_id = ctx.session_id, block_id = pane }
      end
      -- The pane opens at its width, and the app neither evens out the panes
      -- nor animates it for the next second.
      local share = width_share(tiled.layout, ctx.block_id, cols)
      run{ BIN, "pause" }
      local root = tiled.layout
      return rex.session.new_split{
        anchor_id = root.block_id or root.split.split_id,
        direction = "horizontal",
        side = side,
        ratio = side == "before" and share or 1 - share,
        focus = true,
        layout = rex.layout.block{ flavor = SHELL, label = label, options = { command = command, shell = "none" } },
      }
    end
  end
end

-- Files: the project's files in a pane on the left, like neo-tree. Files open in
-- an nvim beside the tree.
if opts.files ~= false then
  rex.action{
    name = "rexstack_files",
    title = "Files: Toggle Tree",
    description = "Show the project's files on the left, like neo-tree. Files open in nvim beside the tree.",
    category = "rex-stack",
    keywords = "files tree explorer neo-tree sidebar project folder open browse",
    run = function(ctx)
      return side_pane(ctx, "files", "before", 40, { BIN, "tree", "--dir", cwd_of(ctx.block_id) or os.getenv("HOME") })
    end,
  }
  bind("e", "ctrl+alt+shift+e", "rexstack_files")
end

-- Monitor: what each agent in Rex uses of the machine, in a pane on the right.
if opts.monitor ~= false then
  rex.action{
    name = "rexstack_monitor",
    title = "Monitor: Toggle Agent Resources",
    description = "Show the CPU, memory, power, network, disk and ports of each agent and the processes it starts, and end them.",
    category = "rex-stack",
    keywords = "monitor resources cpu memory ram power energy watts disk network ports processes kill agent usage top btop",
    run = function(ctx)
      local command = { BIN, "monitor", "--pane", ctx.block_id }
      if opts.prs ~= false then
        command[#command + 1] = "--prs" -- pull requests' checks and reviews show in the events
      end
      return side_pane(ctx, "monitor", "after", 72, command)
    end,
  }
  bind("m", "ctrl+alt+shift+m", "rexstack_monitor")
end

-- Pull requests and issues of the focused pane's repository, with the pane
-- whose agent works on each branch, in a pane on the right. A pull request's
-- review comments and failing checks, or an issue, go to an agent with one key.
if opts.prs ~= false then
  rex.action{
    name = "rexstack_prs",
    title = "Pull Requests: Toggle Inbox",
    description = "Show your pull requests with the agent that works on each, open their diffs, and send their reviews and failing checks to that agent.",
    category = "rex-stack",
    keywords = "pull requests pr github review comments checks ci actions failing inbox octo gh diff agent feedback",
    run = function(ctx)
      -- The inbox shows the repository of the pane the key was pressed in,
      -- also when it is open already.
      rex.exec{ BIN, "prs", "scope", ctx.block_id }
      return side_pane(ctx, "prs", "after", 72, { BIN, "prs" })
    end,
  }
  bind("o", "ctrl+alt+shift+o", "rexstack_prs")
end

-- Snapshots: the focused pane as a PNG, with emails and tokens masked.
if opts.snapshot ~= false then
  rex.action{
    name = "rexstack_snapshot",
    title = "Snapshot: Save Pane as Picture",
    description = "Save the focused pane as a PNG, with emails and tokens masked, and copy it.",
    category = "rex-stack",
    keywords = "snapshot screenshot picture image png capture copy share",
    run = function(ctx)
      local block = ctx.block_id
      local name
      local status = rex.block.call(TERMINAL, "program_status", { block_id = block })
      if status and status.records and status.records[1] then
        name = status.records[1].app
      end
      local p = rex.block.call(TERMINAL, "process", { block_id = block })
      local fg = p and p.foreground
      name = name or (fg and fg.name) or "terminal"
      local dir = fg and fg.cwd
      local title = dir and (name .. " · " .. dir:match("([^/]+)/?$")) or name
      local command = { BIN, "snapshot", "--block", block, "--title", title }
      -- More patterns to mask, separated by spaces.
      for mask in tostring(opts.snapshot_mask or ""):gmatch("%S+") do
        command[#command + 1] = "--mask"
        command[#command + 1] = mask
      end
      if opts.snapshot_dir then
        command[#command + 1] = "--out"
        command[#command + 1] = opts.snapshot_dir
      end
      if opts.snapshot_copy == false then
        command[#command + 1] = "--no-copy"
      end
      -- A small pane in the corner draws the picture and says where it went.
      float("snapshot", command, { 0.62, 0.8, 0.36, 0.16 }, false)
    end,
  }
  bind("i", "ctrl+alt+shift+s", "rexstack_snapshot")
end
