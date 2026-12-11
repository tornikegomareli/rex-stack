# rex-stack

Review Claude Code's edits, save a checkpoint after every agent turn, save panes as pictures, browse files in a tree, see what each agent uses of the machine, send pull request reviews and issues to your agents, resume Claude Code sessions after a restart, and let Claude open TUIs it writes. One plugin for [Rex](https://www.superlogical.com/rex/docs).

<p align="center">
  <img src=".github/assets/review.png" width="100%" alt="A floating Rex pane shows Claude Code's edit to LoginService.swift as a diff, with line numbers, folded unchanged lines and a status line that reads REVIEW, +4 −3, hunk 1/3" />
</p>

## Install

```sh
rexd install tornikegomareli/rex-stack
```

[rexd](https://github.com/tornikegomareli/rexd) builds a small Go helper, so you need Go and the Xcode command line tools. The pull request inbox needs the [GitHub CLI](https://cli.github.com), logged in with `gh auth login`. Agent-made TUIs also need Node.js 24 or later.

## Keys

Each part has a key. With a leader key, as in LazyVim, each key is the leader and then one letter:

```sh
rexd set tornikegomareli.rex-stack leader=ctrl+p
```

| Part | Key | With a leader |
| --- | --- | --- |
| Review Claude Code's edits | `ctrl+alt+shift+i` | leader `a` |
| Checkpoints | `ctrl+alt+shift+z` | leader `c` |
| Browse files | `ctrl+alt+shift+e` | leader `e` |
| Snapshots | `ctrl+alt+shift+s` | leader `i` |
| Agent monitor | `ctrl+alt+shift+m` | leader `m` |
| Pull requests and issues | `ctrl+alt+shift+o` | leader `o` |

Programs in Rex panes no longer get the leader key. Each part is also in [rexlauncher](https://github.com/tornikegomareli/rexlauncher) under `rex-stack`: search for "diff", "undo", "screenshot", "files", "monitor" or "pull requests".

## Review Claude Code's edits

`ctrl+alt+shift+i` starts Claude Code in a new pane, with Rex as its IDE. Each edit that Claude Code wants to make opens as a diff in a floating pane.

| | Vim | Emacs |
| --- | --- | --- |
| Accept | `y` `:w` | `C-c C-c` |
| Reject | `n` `:q` | `C-c C-k` |
| Edit the change, then accept | `e` | |
| Next and previous change | `]c` `[c` | `M-n` `M-p` |
| Open and close a fold | `za` `zo` `zc` | `TAB` |

`?` shows every key. Closing the pane rejects the edit.

In this pane, Claude Code asks before every edit, even if your settings allow edits, so that every edit reaches the review. To keep your settings, run `rexd set tornikegomareli.rex-stack review_all=false`.

To review edits from any terminal in Rex, start Claude Code through the helper:

```sh
alias claude="$HOME/.local/share/rexd/plugins/tornikegomareli.rex-stack/bin/rexstack claude --review-all"
```

## Checkpoints

When an agent ends a turn, rex-stack saves the files of its repository as a git commit on a ref of its own. Your index, HEAD and branches stay as they are. It works with agents that report their status to Rex, such as Claude Code.

`ctrl+alt+shift+z` lists the checkpoints of the focused pane's repository. Pick one to review its turn, to compare it with your files now, or to restore it. A restore saves your current files as a checkpoint first, so you can undo it.

<p align="center">
  <img src=".github/assets/checkpoint.png" width="100%" alt="A checkpoint in the diff view: an agent's turn added an extension to Greeter.swift and a new main.swift" />
</p>

## Snapshots

`ctrl+alt+shift+s` saves the focused pane as a PNG, in your Rex theme and font, and copies it to the clipboard. Emails and API tokens are masked. Both pictures in this README are snapshots.

## Browse files

`ctrl+alt+shift+e` shows the files of the focused pane's folder in a pane on the left, like neo-tree. Enter opens a file in nvim beside the tree. The first file starts nvim, and later files open in the same nvim. If nvim already runs in the window, the tree uses it.

The tree shows git status. It follows the file that nvim shows, and it updates when files change, for example when an agent writes them.

| | Keys |
| --- | --- |
| Open a file, or open and close a folder | `l` `enter`, or a click |
| Close the folder | `h` |
| Open in a vertical split, a split, a tab | `s` `S` `t` |
| Add a file, a folder | `a` `A` |
| Rename, move, copy | `r` `m` `c` |
| Move to the Trash | `d` |
| Filter by name | `/` |
| Show dotfiles and ignored files | `H` |

`?` shows every key. A rename or a move also moves the file's buffer in nvim. The same key focuses the tree, and closes it when it has the focus.

## Agent monitor

`ctrl+alt+shift+m` opens a live dashboard of every agent in Rex, from every session, in a pane on the right. For each agent, it adds up the CPU, memory, power, network and disk of every process the agent started, such as its MCP servers, builds and dev servers, and shows the ports they listen on. Power is in watts, from the energy macOS counts for each process.

From the top:

- **Totals.** The agents' CPU, memory, power, network and disk added up, each with a dotted line of the last seconds.
- **CPU and memory bars.** The whole machine as one bar each: every agent's share in its own color, the rest of the machine in gray, and the free part as a dotted track that is hatched where use is high.
- **The list.** Agents or processes, ranked by one metric. Each row has a bar of its share, the number, a dotted line of the last seconds, and the change over the last ten seconds.
- **The selected row.** All its numbers, and a chart of the last minute with a dashed line where the metric is high.
- **Events.** Agents that start, end, finish a turn or wait for you, ports that open or close, CPU and memory spikes, and the processes you end. Your pull requests' checks that fail or pass, reviews, new comments and merges show here too, named by the agent that works on the branch.

The title shows the most urgent state at the right: memory pressure, agents that wait for you, high CPU, or how many agents work.

| | Keys |
| --- | --- |
| Show or hide an agent's processes | `enter` `l` `h` |
| Agents, or every process the agents started | `tab` `1` `2` |
| End a process and everything under it | `x` |
| On an agent: stop everything it started, and keep the agent | `x` |
| Force: SIGKILL at once | `X` |
| Filter by name, folder or pid | `/` |
| Sort by CPU, memory, power, network or disk | `s`, or click a total |

`x` asks first and sends SIGTERM, so the process can clean up. If it still runs after 3 seconds, the monitor says so, and `X` forces it. Before each signal, the monitor checks that the pid still names the same process, so a pid that a new process took is never ended.

The monitor reads the agents' processes 10 times a second and shows each rate as an average over the last second, so the numbers flow instead of jumping. An agent passes another only when it is clearly ahead, and rows slide into place. It takes the background and text color from your Rex theme, and its own hues for the rest: one for each total, and one for each of the six busiest agents, so a theme in one hue still shows them apart. It writes only the cells that change, in one synchronized update a frame.

## Pull requests and issues

`ctrl+alt+shift+o` opens, in a pane on the right, the repository of the pane you pressed it in: its open pull requests, the newest first, as GitHub lists them. `tab` switches to its open issues, and to your pull requests in every repository. Press the key in another pane, and the open inbox switches to that pane's repository. A pane outside a clone shows only your pull requests.

| Tab | Filters, with `f` | |
| --- | --- | --- |
| Pull requests | All, Yours, Assigned to you, Review requested | All open in the repository |
| Issues | All, Yours, Assigned to you | All open in the repository |
| All repos | Yours, Review requested | Every repository on GitHub |

Each pull request shows its checks, who opened it, its review, its open review threads and the pane that works on its branch: a pane whose folder is a clone of the repository on that branch, with the agent that runs there.

| | Keys |
| --- | --- |
| Next tab, or click it | `tab` |
| Next filter, or click it | `f` |
| Open the diff | `enter` `d` |
| Send to an agent | `s` |
| Go to the pane on the branch, or check it out in a new one | `c` |
| An agent reviews it, then shows what it found | `R` |
| Merge, or turn auto-merge on or off | `m` |
| Clean up what merged pull requests left | `x` |
| Open on GitHub | `o`, and `enter` on an issue |
| Search by title, branch, author, label or number | `/` |
| Read GitHub now | `r` |
| All keys | `?` |

`s` collects what the pull request asks to fix: a conflict with its base, the checks that failed, with the end of each GitHub Actions log, the review threads not resolved, the reviews that request changes, and the comments since the last commit. It shows all of it, and where it goes, before anything is sent. `n` adds a note of your own, and `enter` sends it.

- **An agent runs in the pane.** The feedback goes in as a paste. An agent that is busy gets it when its turn ends. An agent that waits for your answer, such as a permission, gets nothing until you answer it.
- **The pane shows a shell.** Claude Code starts there with the feedback. If a Claude Code session in that folder ended on the branch, it resumes that session.

`s` on an issue sends its description and comments to an agent in a clone of its repository: one that waits for work, or else Claude Code in a new pane beside it, in a git worktree of its own, so it does not touch the files of agents already there. `t` picks another target, such as an agent that works now, which gets the issue when its turn ends.

A Claude Code that starts logs in to the account of the last session in that pane, or in another pane of the same Rex session, as the [claude-accounts](https://github.com/tornikegomareli/rex-claude-accounts) plugin sets it.

Comments and issues come from anyone who can write them, and an agent may act on what they say. Read them before you send.

`c` makes a git worktree of the pull request's branch with `gh pr checkout`, from a clone that a pane has open, and opens your shell there in a new pane. A fork's branch can be pushed to as well. The worktrees go in `~/.local/state/rex-stack/worktrees`, outside your clones. If a pane is on the branch already, `c` goes to it.

`R` starts Claude Code in a new pane, in a worktree of the branch, to review it. It may not edit files, commit, push or run `gh`. When it ends, the row shows how many problems it found, and `R` lists them: `space` picks, and `p` posts the picked ones to GitHub as one review from you, after you say yes. A finding on a line of the diff becomes a comment on that line; the rest go in the review's text.

`m` asks before it merges, with your default merge method. A pull request that only waits for required checks or reviews gets auto-merge instead, where the repository allows it. A draft, a conflict or a branch behind its base gets the reason instead.

When pull requests merge, their branches, worktrees and panes stay in your clones. The filters' line then says how many can go, and `x` lists them. `enter` closes the panes, removes the worktrees and deletes the branches. A branch with commits that did not merge, one checked out in the clone's own folder, a worktree with changes, and a pane whose agent still works all stay.

The diff opens in a floating pane, in the same view as the review and the checkpoints, from a clone that a pane has open. If the clone lacks the commits, they are fetched without changing a branch. Without a clone, the diff opens on GitHub.

The inbox reads GitHub once a minute with `gh`, and keeps the last read, so it opens at once. It reads the 50 newest open pull requests and issues of the repository; the tabs show how many are open. The monitor reads your pull requests too, for its events.

## Resume Claude Code sessions

When Rex stops, such as when the computer restarts, the Claude Code sessions in its panes end. Rex brings the panes back, as plain shells. rex-stack then runs `claude --resume` in each pane that had a session, with that pane's own session, in its folder and logged in to the same account. `claude --continue` can't do this: it picks the newest session in a folder, so two panes in one folder get the same one.

Set it up once:

```sh
~/.local/share/rexd/plugins/tornikegomareli.rex-stack/bin/rexstack sessions setup
```

This adds a SessionStart and a SessionEnd hook to `~/.claude/settings.json`, after a copy of the file in `settings.json.rex-stack.bak`, and records the sessions that run now. The hooks record which session each pane runs, and follow `/clear` and `/resume`.

A session you end yourself, with `/exit`, is not resumed, and neither is a pane you closed. A session resumes only after Rex itself restarted, so restarting rexd or updating the plugin starts nothing. Only the account carries over; other flags, such as `--model`, do not.

## Agent-made TUIs

Claude Code can open a terminal UI that it writes for the task, in a pane to the right of its own: buttons to approve a deploy, a list or table to pick from, a form, a chart. You use it with the keys or the mouse, and Claude gets what you chose when it closes. While it is open, Claude can read it and press its controls, when you ask.

Claude writes the UI as a [json-render](https://github.com/vercel-labs/json-render) spec. `@json-render/tui` draws it, and its MCP server gives Claude two tools: `snapshot` reads the screen, the controls and the state, and `act` focuses, types and presses. Each pane's Claude reaches only the TUI it opened.

Set it up once:

```sh
~/.local/share/rexd/plugins/tornikegomareli.rex-stack/bin/rexstack tui setup
```

This adds the `rex-tui` MCP server to Claude Code for all projects, with `claude mcp add --scope user`, and the skill `~/.claude/skills/rex-tui`, which tells Claude how to write a spec and open it. Ask Claude for a TUI, or let it decide when one helps. To remove it, run `claude mcp remove rex-tui --scope user` and delete the skill's folder.

## Options

```sh
rexd set tornikegomareli.rex-stack snapshot_mask='my-name another-word'
```

| Option | Default | Meaning |
| --- | --- | --- |
| `ide`, `checkpoints`, `snapshot`, `files`, `monitor`, `prs`, `resume` | `true` | Set one to `false` to turn that part off |
| `leader` | | A key, such as `ctrl+p`, that comes before each part's letter |
| `review_all` | `true` | Ask before every edit in the review pane |
| `snapshot_dir` | where macOS saves screenshots | Where snapshots go |
| `snapshot_mask` | | More regular expressions to mask, separated by spaces |
| `snapshot_copy` | `true` | Copy each snapshot to the clipboard |

## How it works

The review uses the protocol of Claude Code's VS Code and JetBrains plugins: MCP over a WebSocket on localhost, found through a lock file in `~/.claude/ide`. [claudecode.nvim](https://github.com/coder/claudecode.nvim/blob/main/PROTOCOL.md) documents it.

The file tree, the monitor and nvim open at their own width and stay still. While rex-stack opens one of them, it turns off the Rex app's Autobalance Splits and Animation Style, and turns them back on a second later. Otherwise the app would even out the panes, and the snappy animation would grow the pane past its width and spring it back.

Checkpoints live on `refs/rexstack/checkpoints/*`. To remove them from a repository:

```sh
git for-each-ref --format='%(refname)' refs/rexstack | xargs -n1 git update-ref -d
```

## More Rex tools

- [rexd](https://github.com/tornikegomareli/rexd): installs Rex plugins and keeps them running.
- [rexlauncher](https://github.com/tornikegomareli/rexlauncher): finds any pane by what was said in it, and runs any Rex action.
- [rex-claude-accounts](https://github.com/tornikegomareli/rex-claude-accounts): starts Claude Code logged in to the account you pick.
- [herdr2rex](https://github.com/tornikegomareli/herdr2rex): moves herdr workspaces into Rex.
- [duorex](https://github.com/InsaneArts/duorex): a 3D iPhone Duo in a Rex pane.
