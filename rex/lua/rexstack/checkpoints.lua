-- Checkpoints: the event script saves one each time an agent ends a turn.
-- This browses them.
local util = require("rexstack.util")

return function(plugin)
  local opts = plugin.options or {}
  local BIN = util.bin(plugin)

  local function checkpoint_items(dir)
    local r = rex.exec{ BIN, "checkpoint", "list", "--dir", dir }
    if not (r and r.ok) then
      -- Most often the pane's folder is not in a git repository.
      local why = r and r.stderr:gsub("^rexstack: ", ""):gsub("%s+$", "") or "rexstack did not run"
      local home = os.getenv("HOME") or ""
      local shown = dir:sub(1, #home) == home and "~" .. dir:sub(#home + 1) or dir
      return { { id = "none", title = "No checkpoints here", subtitle = shown .. ": " .. why } }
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
      items[1] = { id = "none", title = "No checkpoints yet", subtitle = "One appears when an agent ends a turn in this repository" }
    end
    return items
  end

  local function pick_checkpoint(dir)
    return rex.ui.pick{ title = "Checkpoints", placeholder = "Filter by note, file or agent", items = checkpoint_items(dir) }
  end

  rex.action{
    name = "rexstack_checkpoints",
    title = "Checkpoints: Browse…",
    description = "Review an agent's turn, compare it with now, or restore its files.",
    category = "rex-stack",
    keywords = "checkpoint undo rewind restore history diff agent turn",
    -- A script can pass both and skip the questions.
    args = { commit = "string?", action = "string?" },
    run = function(ctx, args)
      local dir = util.cwd_of(ctx.block_id)
      if not dir then
        return
      end
      local commit, action = args.commit, args.action
      if commit == nil then
        commit = pick_checkpoint(dir)
      end
      -- Rex needs an id on every item, so the items that only explain are "none".
      if commit == nil or commit == "" or commit == "none" then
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
        util.float("checkpoint " .. short, { BIN, "checkpoint", "show", "--dir", dir, commit }, nil, true)
      elseif action == "now" then
        util.float("since " .. short, { BIN, "checkpoint", "show", "--dir", dir, "--now", commit }, nil, true)
      elseif action == "restore" then
        util.run{ BIN, "checkpoint", "restore", "--dir", dir, commit }
      end
    end,
  }
  util.binder(opts)("c", "ctrl+alt+shift+z", "rexstack_checkpoints")
end
