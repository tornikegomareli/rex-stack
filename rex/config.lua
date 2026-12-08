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
