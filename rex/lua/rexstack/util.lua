-- What rex-stack's parts share. Each part is a module that takes rexd.plugin,
-- which is the whole stack, or the part when it is installed alone.

local M = {}

M.TERMINAL = "com.superlogical.terminal"
M.SHELL = "com.superlogical.terminal.shell"

-- bin is the helper program, which every part builds into its own folder.
function M.bin(plugin)
  return plugin.dir .. "/bin/rexstack"
end

function M.cwd_of(block)
  local p = rex.block.call(M.TERMINAL, "process", { block_id = block })
  return p and p.foreground and p.foreground.cwd
end

function M.float(label, command, bounds, focus)
  return rex.session.new_layer{
    bounds = bounds or { 0.05, 0.05, 0.9, 0.9 },
    focus = focus,
    layout = rex.layout.block{ flavor = M.SHELL, label = label, options = { command = command, shell = "none" } },
  }
end

-- Each part has a key. With a leader, as in
-- `rexd set tornikegomareli.rex-stack leader=ctrl+p`, the key is the leader and
-- then one letter, like LazyVim's <leader>e.
function M.binder(opts)
  return function(letter, chord, action)
    rex.bind(opts.leader and (opts.leader .. ">" .. letter) or chord, action)
  end
end

function M.run(argv)
  local r, err = rex.exec(argv)
  if not r then
    error("rex-stack: " .. err)
  end
  if not r.ok then
    error("rex-stack: " .. (r.stderr ~= "" and r.stderr or "failed"))
  end
  return r.stdout
end

-- The part of the window's width that cols columns take, measured from block.
local function width_share(layout, block, cols)
  local function find(n)
    if n.block_id == block then
      return n
    end
    if n.split then
      return find(n.split.before) or find(n.split.after)
    end
  end
  local node = find(layout)
  local size = rex.block.call(M.TERMINAL, "size", { block_id = block })
  -- Without an owner, no window shows the pane and its size is not real.
  if not (node and size and size.owner and size.columns > 0 and node.rect[3] > 0) then
    return 0.5
  end
  return math.min(0.5, cols / (size.columns / node.rect[3]))
end

-- A pane cols wide across the whole height of the window, on one side,
-- labeled label. The key focuses the pane, and closes it when it has the focus.
function M.side_pane(bin, ctx, label, side, cols, command)
  local view = rex.session.view{ session_id = ctx.session_id }
  for _, w in ipairs(view and view.windows or {}) do
    local tiled, here, pane
    for _, layer in ipairs(w.layers) do
      if layer.kind == "tiled" then
        tiled = layer
      end
      for _, b in ipairs(layer.blocks) do
        if b.block_id == ctx.block_id then
          here = true
        end
        if b.label == label and layer.kind == "tiled" then
          pane = b.block_id
        end
      end
    end
    if here and tiled then
      if pane == ctx.block_id then
        return rex.call("block.close", { session_id = ctx.session_id, block_id = pane })
      elseif pane then
        return rex.session.focus_block{ session_id = ctx.session_id, block_id = pane }
      end
      -- The pane opens at its width, and the app neither evens out the panes
      -- nor animates it for the next second.
      local share = width_share(tiled.layout, ctx.block_id, cols)
      M.run{ bin, "pause" }
      local root = tiled.layout
      return rex.session.new_split{
        anchor_id = root.block_id or root.split.split_id,
        direction = "horizontal",
        side = side,
        ratio = side == "before" and share or 1 - share,
        focus = true,
        layout = rex.layout.block{ flavor = M.SHELL, label = label, options = { command = command, shell = "none" } },
      }
    end
  end
end

return M
