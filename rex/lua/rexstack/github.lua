-- GitHub: the pull requests and issues of the focused pane's repository, with
-- the pane whose agent works on each branch, in a pane on the right. Review
-- comments, failing checks, conflicts and issues go to an agent with one key.
local util = require("rexstack.util")

return function(plugin)
  local opts = plugin.options or {}
  local BIN = util.bin(plugin)
  rex.action{
    name = "rexstack_github",
    title = "GitHub: Toggle Pull Requests and Issues",
    description = "Show the focused pane's repository: its pull requests and issues, with the agent that works on each. Send reviews, failing checks and issues to agents, review, merge and clean up.",
    category = "rex-stack",
    keywords = "github pull requests pr issues review comments checks ci actions failing inbox octo gh diff agent feedback merge worktree",
    run = function(ctx)
      -- The pane shows the repository of the pane the key was pressed in,
      -- also when it is open already.
      rex.exec{ BIN, "github", "scope", ctx.block_id }
      return util.side_pane(BIN, ctx, "github", "after", 72, { BIN, "github" })
    end,
  }
  util.binder(opts)("o", "ctrl+alt+shift+o", "rexstack_github")
end
