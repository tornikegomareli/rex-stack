-- Claude Code with Rex as its IDE. Each edit opens as a diff in a floating
-- pane, where y accepts it and n rejects it.
local util = require("rexstack.util")

return function(plugin)
  local opts = plugin.options or {}
  local BIN = util.bin(plugin)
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
          flavor = util.SHELL,
          label = "claude",
          -- interactive reads ~/.zshrc, so claude is on PATH.
          options = { command = command, interactive = true, cwd = util.cwd_of(ctx.block_id) },
        },
      }
    end,
  }
  util.binder(opts)("a", "ctrl+alt+shift+i", "rexstack_claude")
end
