-- Snapshots: the focused pane as a PNG, with emails and tokens masked.
local util = require("rexstack.util")

return function(plugin)
  local opts = plugin.options or {}
  local BIN = util.bin(plugin)
  rex.action{
    name = "rexstack_snapshot",
    title = "Snapshot: Save Pane as Picture",
    description = "Save the focused pane as a PNG, with emails and tokens masked, and copy it.",
    category = "rex-stack",
    keywords = "snapshot screenshot picture image png capture copy share",
    run = function(ctx)
      local block = ctx.block_id
      local name
      local status = rex.block.call(util.TERMINAL, "program_status", { block_id = block })
      if status and status.records and status.records[1] then
        name = status.records[1].app
      end
      local p = rex.block.call(util.TERMINAL, "process", { block_id = block })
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
      util.float("snapshot", command, { 0.62, 0.8, 0.36, 0.16 }, false)
    end,
  }
  util.binder(opts)("i", "ctrl+alt+shift+s", "rexstack_snapshot")
end
