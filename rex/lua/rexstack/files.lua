-- Files: the project's files in a pane on the left, like neo-tree. Files open in
-- an nvim beside the tree.
local util = require("rexstack.util")

return function(plugin)
  local opts = plugin.options or {}
  local BIN = util.bin(plugin)
  rex.action{
    name = "rexstack_files",
    title = "Files: Toggle Tree",
    description = "Show the project's files on the left, like neo-tree. Files open in nvim beside the tree.",
    category = "rex-stack",
    keywords = "files tree explorer neo-tree sidebar project folder open browse",
    run = function(ctx)
      return util.side_pane(BIN, ctx, "files", "before", 40, { BIN, "tree", "--dir", util.cwd_of(ctx.block_id) or os.getenv("HOME") })
    end,
  }
  util.binder(opts)("e", "ctrl+alt+shift+e", "rexstack_files")
end
