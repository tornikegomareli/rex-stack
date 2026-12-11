-- Agent-made TUIs: Claude Code writes a json-render spec, and it opens in a
-- pane beside the agent. This sets up Claude Code's side once.
local util = require("rexstack.util")

return function(plugin)
  local BIN = util.bin(plugin)
  rex.action{
    name = "rexstack_tui_setup",
    title = "TUIs: Set Up Claude Code",
    description = "Add the rex-tui MCP server and skill to Claude Code, so it can open TUIs it writes beside its pane.",
    category = "rex-stack",
    keywords = "tui json-render mcp skill claude setup generative ui",
    run = function()
      util.float("tui setup", { "/bin/sh", "-c", "'" .. BIN .. "' tui setup; echo; echo 'Press enter to close.'; read _" }, { 0.2, 0.3, 0.6, 0.3 }, true)
    end,
  }
end
