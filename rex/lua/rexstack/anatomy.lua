-- Anatomy: how the code of the repository in a pane is built, drawn as a
-- living picture beside it, with what an agent changes as it works.
local util = require("rexstack.util")

return function(plugin)
  local opts = plugin.options or {}
  local BIN = util.bin(plugin)
  rex.action{
    name = "rexstack_anatomy",
    title = "Anatomy: See How This Code Works",
    description = "Draw the architecture of the repository in this pane: its modules in layers, the calls between them, a path through them, its weak spots, and what an agent changes live.",
    category = "rex-stack",
    keywords = "anatomy architecture graph dependencies modules calls flow impact hotspots complexity coupling health live agent diagram x-ray",
    run = function(ctx)
      return util.side_pane(BIN, ctx, "anatomy", "after", 110, { BIN, "anatomy", ctx.block_id })
    end,
  }
  util.binder(opts)("x", "ctrl+alt+shift+x", "rexstack_anatomy")
end
