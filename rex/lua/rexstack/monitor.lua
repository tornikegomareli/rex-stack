-- Monitor: what each agent in Rex uses of the machine, in a pane on the right.
local util = require("rexstack.util")

return function(plugin)
  local opts = plugin.options or {}
  local BIN = util.bin(plugin)
  rex.action{
    name = "rexstack_monitor",
    title = "Monitor: Toggle Agent Resources",
    description = "Show the CPU, memory, power, network, disk and ports of each agent and the processes it starts, and end them.",
    category = "rex-stack",
    keywords = "monitor resources cpu memory ram power energy watts disk network ports processes kill agent usage top btop",
    run = function(ctx)
      return util.side_pane(BIN, ctx, "monitor", "after", 72, { BIN, "monitor", "--pane", ctx.block_id })
    end,
  }
  util.binder(opts)("m", "ctrl+alt+shift+m", "rexstack_monitor")
end
