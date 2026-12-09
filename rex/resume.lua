-- Resumes the Claude Code sessions that ran in Rex panes when Rex stopped,
-- such as at a restart of the computer. Rex brings its panes back as plain
-- shells, and each pane that had a session runs claude --resume with it.
-- "rexstack sessions setup" adds the Claude Code hooks that record them.

local BIN = os.getenv("REXD_PLUGIN_DIR") .. "/bin/rexstack"

if rex.args.resume == false then
  print("resume is off")
else
  local r = rex.exec({ BIN, "sessions", "restore" }, { timeout = 120 })
  if r and r.stdout ~= "" then
    print(r.stdout)
  end
  if r and not r.ok then
    print("restore failed: " .. (r.stderr or ""))
  end
end

-- rexd starts a script again when it ends, so this one waits.
while true do
  rex.sleep(86400)
end
