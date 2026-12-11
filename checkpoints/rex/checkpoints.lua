-- Saves a checkpoint of a repository each time a coding agent in it ends a
-- turn. Agents such as Claude Code report "working" to Rex while they work,
-- with OSC 7501. When the report changes from working to anything else, the
-- turn has ended.

local BIN = os.getenv("REXD_PLUGIN_DIR") .. "/bin/rexstack"
local enabled = rex.args.checkpoints ~= false
local working = {} -- block id -> the app that is working there
local said = {} -- block id -> the last thing the agent said it was doing

rex.on("terminal.program_status_changed", function(ctx, ev)
  if not enabled or ev.id ~= "" or not ev.record then
    return
  end
  local block, rec = ctx.block_id, ev.record
  if rec.msg and rec.msg ~= "" then
    said[block] = rec.msg
  end
  if rec.state == "working" then
    working[block] = rec.app or "agent"
    return
  end
  local app = working[block]
  working[block] = nil
  if not app then
    return
  end
  local p = rex.block.call("com.superlogical.terminal", "process", { block_id = block })
  local dir = p and p.foreground and p.foreground.cwd
  if not dir then
    return
  end
  local r = rex.exec({ BIN, "checkpoint", "save", "--dir", dir, "--agent", app, "--pane", block, "--note", said[block] or "" },
    { timeout = 60 })
  if r and r.ok and r.stdout ~= "" then
    print("checkpoint " .. r.stdout:sub(1, 7) .. " in " .. dir)
  end
end)

rex.on("block_closed", function(ctx, ev)
  working[ev.block_id] = nil
  said[ev.block_id] = nil
end)

print(enabled and "saving checkpoints" or "checkpoints are off")
