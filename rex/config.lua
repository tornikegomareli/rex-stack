-- rex-stack: every part together. Each part can be turned off, as in
-- `rexd set tornikegomareli.rex-stack snapshot=false`, or installed alone, as in
-- `rexd install tornikegomareli/rex-stack/monitor`.

local plugin = rexd.plugin
local opts = plugin.options or {}

for _, part in ipairs({ "ide", "checkpoints", "files", "monitor", "github", "snapshot", "tui", "undo", "skills", "anatomy" }) do
  if opts[part] ~= false then
    require("rexstack." .. part)(plugin)
  end
end
