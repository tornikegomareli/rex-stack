---
name: rex-tui
description: Opens a terminal UI that you write as a json-render spec, in a Rex pane beside yours, and reads and uses it with the rex-tui MCP tools. Use it when the person asks for a TUI, or when a pane with buttons, a list, a form, a table or a chart works better than text, such as approving a deploy, picking items, filling in values or looking at numbers.
---

# Rex TUI

1. Run `REXSTACK tui prompt` once. It prints the components, their props, the actions and the spec format.
2. Write the spec to a file: JSON patches one a line, as the prompt shows, or one JSON object with `root`, `elements` and `state`.
3. Run `REXSTACK tui open FILE` in the background. It checks the spec first. If it prints problems, fix the file and run it again. Then it opens the TUI in a pane to the right of yours, and waits for it to close.
4. While the TUI is open, `snapshot` (rex-tui MCP) shows its screen, components and state. `act` focuses, types and presses. Use `act` only when the person asks you to use the TUI.
5. When the TUI closes, the command prints the outcome as JSON: `exitCode`, `result` and `state`. Continue from it.

Give each button that ends the TUI an `exit` action, with a `result` that says what the person chose. If the person closes the pane, the command prints no outcome and says so.
