-- rex-stack: a Claude Code IDE bridge, agent checkpoints and pane snapshots.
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
  rex.bind("ctrl+alt+shift+i", "rexstack_claude")
end

-- Checkpoints: the event script saves one each time an agent ends a turn.
local function pick_checkpoint(dir)
  local list = rex.json.decode(run{ BIN, "checkpoint", "list", "--dir", dir })
  local items = {}
  for _, e in ipairs(list) do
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
  return rex.ui.pick{ title = "Checkpoints", placeholder = "Filter by note, file or agent", items = items }
end

if opts.checkpoints ~= false then
  rex.action{
    name = "rexstack_checkpoints",
    title = "Checkpoints: Browse…",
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
  rex.bind("ctrl+alt+shift+z", "rexstack_checkpoints")
end
