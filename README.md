<h1 align="center">rex-stack</h1>

<h3 align="center">Everything around your coding agents, in Rex.</h3>

<p align="center">
  <img src=".github/assets/film-hero.png" width="100%" alt="A Rex window: Claude Code reviews pull request #74 of omarchy-spaces on the left, and the GitHub pane on the right lists the repository's pull requests, with #74 marked as the one Claude works on" />
</p>

rex-stack adds what [Rex](https://www.superlogical.com/rex/docs) needs around Claude Code and other coding agents: the repository's pull requests and issues beside the agent that works on each, a live view of what every agent uses of the machine, a review of each edit, a checkpoint after every turn, a file tree, TUIs that Claude writes, snapshots of panes, and sessions that come back after a restart.

Each part is a plugin of its own. Install all of them, or only the ones you want.

## Install

```sh
rexd install tornikegomareli/rex-stack           # every part
rexd install tornikegomareli/rex-stack/github    # one part
```

[rexd](https://github.com/tornikegomareli/rexd) builds a small Go helper, so you need Go and the Xcode command line tools. One part alone needs rexd 0.4.0 or later. The GitHub part needs the [GitHub CLI](https://cli.github.com), logged in with `gh auth login`, and uses [Hunk](#with-hunk) if you have it. Agent-made TUIs need Node.js 24 or later.

| Part | | Alone | Key | With a leader |
| --- | --- | --- | --- | --- |
| [GitHub](#github-pull-requests-and-issues) | Pull requests and issues, with the agent that works on each | `rex-stack/github` | `ctrl+alt+shift+o` | leader `o` |
| [Monitor](#agent-monitor) | What each agent uses of the machine | `rex-stack/monitor` | `ctrl+alt+shift+m` | leader `m` |
| [Review](#review-claude-codes-edits) | Accept or reject each edit of Claude Code | `rex-stack/ide` | `ctrl+alt+shift+i` | leader `a` |
| [Checkpoints](#checkpoints) | A checkpoint after every agent turn | `rex-stack/checkpoints` | `ctrl+alt+shift+z` | leader `c` |
| [Files](#browse-files) | A file tree that opens files in nvim | `rex-stack/files` | `ctrl+alt+shift+e` | leader `e` |
| [TUIs](#agent-made-tuis) | TUIs that Claude writes, beside its pane | `rex-stack/tui` | | |
| [Snapshots](#snapshots) | A pane as a picture, with secrets masked | `rex-stack/snapshot` | `ctrl+alt+shift+s` | leader `i` |
| [Resume](#resume-claude-code-sessions) | Claude Code sessions back after a restart | `rex-stack/resume` | | |

With a leader key, as in LazyVim, each key is the leader and then one letter. Programs in Rex panes no longer get the leader key.

```sh
rexd set tornikegomareli.rex-stack leader=ctrl+p
```

A part installed alone has its own options, so set the leader for it: `rexd set tornikegomareli.rex-github leader=ctrl+p`. rexd refuses a part while the whole stack is installed, and the other way round, because both would load the same keys. Each part is also in [rexlauncher](https://github.com/tornikegomareli/rexlauncher) under `rex-stack`.

## GitHub pull requests and issues

`ctrl+alt+shift+o` opens, in a pane on the right, the repository of the pane you pressed it in: its open pull requests, the newest first, as GitHub lists them. Each one shows its checks, who opened it, its review, its open review threads, a conflict with its base, and the agent that works on its branch, in a pane whose folder is a clone of the repository on that branch. Press the key in another pane, and the open pane switches to that pane's repository.

<p align="center">
  <img src=".github/assets/film-issues.png" width="100%" alt="The GitHub pane on its Issues tab: the seven open issues of omarchy-spaces, newest first, with their authors and comments" />
</p>

| Tab | Filters, with `f` | |
| --- | --- | --- |
| Pull requests | All, Yours, Assigned to you, Review requested | All open in the repository |
| Issues | All, Yours, Assigned to you | All open in the repository |
| All repos | Yours, Review requested | Every repository on GitHub |

| | Keys |
| --- | --- |
| Next tab, or click it | `tab` |
| Next filter, or click it | `f` |
| Open the diff, or read the issue | `enter` `d` |
| Send to an agent | `s` |
| Go to the pane on the branch, or check it out in a new one | `c` |
| An agent reviews it, then shows what it found | `R` |
| Merge, or turn auto-merge on or off | `m` |
| Clean up what merged pull requests left | `x` |
| Open on GitHub | `o` |
| Search by title, branch, author, label or number | `/` |
| All keys | `?` |

### Read an issue

`enter` on an issue shows it in the pane: its labels, assignees, description and last 30 comments, with headings, code and quotes set apart. `s` sends it to an agent from there, and `o` opens it on GitHub.

### Send to an agent

`s` collects what a pull request asks to fix: a conflict with its base, the checks that failed with the end of each GitHub Actions log, the review threads not resolved, the reviews that request changes, and the comments since the last commit. On an issue, it takes the description and the comments. It shows all of it, and where it goes, before anything is sent. `n` adds a note of your own, and `enter` sends it.

<p align="center">
  <img src=".github/assets/film-send.png" width="100%" alt="The send screen for issue #77: it goes to the Claude Code in omarchy-spaces, and shows the issue's text before it is sent" />
</p>

- **An agent runs in the pane.** The text goes in as a paste. An agent that is busy gets it when its turn ends. An agent that waits for your answer, such as a permission, gets nothing until you answer it.
- **The pane shows a shell.** Claude Code starts there with the text. If a Claude Code session in that folder ended on the branch, it resumes that session.
- **An issue with no agent free.** Claude Code starts in a new pane beside a clone of the repository, in a git worktree of its own, so it does not touch the files of agents already there. `t` picks another target, such as an agent that works now.

A Claude Code that starts logs in to the same account as a Claude Code in that pane or in another pane of the same Rex session, as the [claude-accounts](https://github.com/tornikegomareli/rex-claude-accounts) plugin sets it. Comments and issues come from anyone who can write them, and an agent may act on what they say, so read them before you send.

### Check out, review, merge, clean up

`c` makes a git worktree of the branch with `gh pr checkout`, from a clone that a pane has open, and opens your shell there in a new pane. A fork's branch can be pushed to as well. If a pane is on the branch already, `c` goes to it.

`R` starts Claude Code in a new pane, in a worktree of the branch, to review it. It may not edit files, commit, push or run `gh`. When it ends, the row shows how many problems it found, and `R` lists them: `space` picks, and `p` posts the picked ones to GitHub as one review from you, after you say yes. A finding on a line of the diff becomes a comment on that line; the rest go in the review's text.

`m` asks before it merges, with your default merge method. A pull request that only waits for required checks or reviews gets auto-merge instead, where the repository allows it. A draft, a conflict or a branch behind its base gets the reason instead.

When pull requests merge, their branches, worktrees and panes stay in your clones. The filters' line then says how many can go, and `x` lists them. `enter` closes the panes, removes the worktrees and deletes the branches. A branch with commits that did not merge, one checked out in the clone's own folder, a worktree with changes, and a pane whose agent still works all stay.

### With Hunk

If [Hunk](https://github.com/modem-dev/hunk) is installed, as with `brew install hunk`, the GitHub pane uses it:

- **The diff** opens in Hunk, with a sidebar of files and split or unified layouts. A pull request with no clone open opens in Hunk straight from GitHub, instead of in the browser.
- **`R`** opens a Hunk window on the change, and Claude, in a pane below it, leaves each finding there as a note beside the line it is about. `R` again lists the notes, yours too, and `enter` shows one in Hunk. `p` posts the picked ones.
- **Notes you write in Hunk** on a pull request, with `c`, go to its agent with the rest of the feedback when you press `s`.

Without Hunk, rex-stack's own diff view shows the diff, and the review's findings come from the agent's last message.

The pane reads GitHub once a minute with `gh`, and keeps the last read, so it opens at once. It reads the 50 newest open pull requests and issues; the tabs show how many are open.

## Agent monitor

`ctrl+alt+shift+m` opens a live dashboard of every agent in Rex, from every session, in a pane on the right. For each agent, it adds up the CPU, memory, power, network and disk of every process the agent started, such as its MCP servers, builds and dev servers, and shows the ports they listen on. Power is in watts, from the energy macOS counts for each process.

<p align="center">
  <img src=".github/assets/film-monitor.png" width="100%" alt="The agent monitor beside Claude Code: totals for CPU, memory, power, network and disk, the machine's CPU and memory by agent, the Claude Code in omarchy-spaces with its MCP servers, and a chart of its CPU over the last minute" />
</p>

From the top:

- **Totals.** The agents' CPU, memory, power, network and disk added up, each with a dotted line of the last seconds.
- **CPU and memory bars.** The whole machine as one bar each: every agent's share in its own color, the rest of the machine in gray, and the free part as a dotted track that is hatched where use is high.
- **The list.** Agents or processes, ranked by one metric. Each row has a bar of its share, the number, a dotted line of the last seconds, and the change over the last ten seconds.
- **The selected row.** All its numbers, and a chart of the last minute with a dashed line where the metric is high.
- **Events.** Agents that start, end, finish a turn or wait for you, ports that open or close, CPU and memory spikes, and the processes you end.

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

The monitor reads the agents' processes 10 times a second and shows each rate as an average over the last second, so the numbers flow instead of jumping. It takes the background and text color from your Rex theme, and its own hues for the rest, so a theme in one hue still shows the agents apart. It writes only the cells that change, in one synchronized update a frame.

## Review Claude Code's edits

`ctrl+alt+shift+i` starts Claude Code in a new pane, with Rex as its IDE. Each edit that Claude Code wants to make opens as a diff in a floating pane.

<p align="center">
  <img src=".github/assets/film-review.png" width="100%" alt="Claude Code's edit to README.md in a floating review pane, with the added lines in green and the keys to accept, reject or edit it" />
</p>

| | Vim | Emacs |
| --- | --- | --- |
| Accept | `y` `:w` | `C-c C-c` |
| Reject | `n` `:q` | `C-c C-k` |
| Edit the change, then accept | `e` | |
| Next and previous change | `]c` `[c` | `M-n` `M-p` |
| Open and close a fold | `za` `zo` `zc` | `TAB` |

`?` shows every key. Closing the pane rejects the edit.

In this pane, Claude Code asks before every edit, even if your settings allow edits, so that every edit reaches the review. To keep your settings, run `rexd set tornikegomareli.rex-stack review_all=false`. To review edits from any terminal in Rex, start Claude Code through the helper:

```sh
alias claude="$HOME/.local/share/rexd/plugins/tornikegomareli.rex-stack/bin/rexstack claude --review-all"
```

With the part alone, the helper is in `tornikegomareli.rex-ide/bin`.

## Checkpoints

When an agent ends a turn, rex-stack saves the files of its repository as a git commit on a ref of its own. Your index, HEAD and branches stay as they are. It works with agents that report their status to Rex, such as Claude Code.

`ctrl+alt+shift+z` lists the checkpoints of the focused pane's repository. Pick one to review its turn, to compare it with your files now, or to restore it. A restore saves your current files as a checkpoint first, so you can undo it.

<p align="center">
  <img src=".github/assets/film-checkpoints.png" width="100%" alt="A checkpoint's turn in the diff view: the agent added a line to README.md, with the note it reported and how long ago" />
</p>

## Browse files

`ctrl+alt+shift+e` shows the files of the focused pane's folder in a pane on the left, like neo-tree. Enter opens a file in nvim beside the tree. The first file starts nvim, and later files open in the same nvim. If nvim already runs in the window, the tree uses it.

<p align="center">
  <img src=".github/assets/film-files.png" width="100%" alt="The file tree of omarchy-spaces on the left, with the branch at its foot, and nvim on the right with Model.js open" />
</p>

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

## Agent-made TUIs

Claude Code can open a terminal UI that it writes for the task, in a pane to the right of its own: buttons to approve a deploy, a list or table to pick from, a form, a chart. You use it with the keys or the mouse, and Claude gets what you chose when it closes. While it is open, Claude can read it and press its controls, when you ask.

<p align="center">
  <img src=".github/assets/film-tui.png" width="100%" alt="Claude Code opened a TUI beside its pane that lists the open issues of omarchy-spaces, with buttons to work on one or cancel" />
</p>

Claude writes the UI as a [json-render](https://github.com/vercel-labs/json-render) spec. `@json-render/tui` draws it, and its MCP server gives Claude two tools: `snapshot` reads the screen, the controls and the state, and `act` focuses, types and presses. Each pane's Claude reaches only the TUI it opened.

Set it up once, with the action "TUIs: Set Up Claude Code" in rexlauncher, or:

```sh
~/.local/share/rexd/plugins/tornikegomareli.rex-stack/bin/rexstack tui setup
```

This adds the `rex-tui` MCP server to Claude Code for all projects, with `claude mcp add --scope user`, and the skill `~/.claude/skills/rex-tui`, which tells Claude how to write a spec and open it. To remove it, run `claude mcp remove rex-tui --scope user` and delete the skill's folder.

## Snapshots

`ctrl+alt+shift+s` saves the focused pane as a PNG, in your Rex theme and font, and copies it to the clipboard. Emails and API tokens are masked.

<p align="center">
  <img src=".github/assets/snapshot.png" width="60%" alt="A snapshot of the Claude Code pane in omarchy-spaces: its review of pull request #73, in a window frame" />
</p>

## Resume Claude Code sessions

When Rex stops, such as when the computer restarts, the Claude Code sessions in its panes end. Rex brings the panes back, as plain shells. rex-stack then runs `claude --resume` in each pane that had a session, with that pane's own session, in its folder and logged in to the same account. `claude --continue` can't do this: it picks the newest session in a folder, so two panes in one folder get the same one.

Set it up once:

```sh
~/.local/share/rexd/plugins/tornikegomareli.rex-stack/bin/rexstack sessions setup
```

With the part alone, the helper is in `tornikegomareli.rex-resume/bin`. This adds a SessionStart and a SessionEnd hook to `~/.claude/settings.json`, after a copy of the file in `settings.json.rex-stack.bak`, and records the sessions that run now. The hooks record which session each pane runs, and follow `/clear` and `/resume`.

A session you end yourself, with `/exit`, is not resumed, and neither is a pane you closed. A session resumes only after Rex itself restarted, so restarting rexd or updating the plugin starts nothing. Only the account carries over; other flags, such as `--model`, do not.

## Options

```sh
rexd set tornikegomareli.rex-stack snapshot_mask='my-name another-word'
```

| Option | Default | Meaning |
| --- | --- | --- |
| `github`, `monitor`, `ide`, `checkpoints`, `files`, `tui`, `snapshot`, `resume` | `true` | With every part installed, set one to `false` to turn that part off |
| `leader` | | A key, such as `ctrl+p`, that comes before each part's letter |
| `review_all` | `true` | Ask before every edit in the review pane |
| `snapshot_dir` | where macOS saves screenshots | Where snapshots go |
| `snapshot_mask` | | More regular expressions to mask, separated by spaces |
| `snapshot_copy` | `true` | Copy each snapshot to the clipboard |

## How it works

Each part is a folder with its own `rex-plugin.toml`, and the top of the repository is every part together. rexd keeps the whole repository beside a part installed alone, so the part builds the same helper program, `rexstack`, from the code the parts share.

The review uses the protocol of Claude Code's VS Code and JetBrains plugins: MCP over a WebSocket on localhost, found through a lock file in `~/.claude/ide`. [claudecode.nvim](https://github.com/coder/claudecode.nvim/blob/main/PROTOCOL.md) documents it.

The panes on the sides open at their own width and stay still. While rex-stack opens one, it turns off the Rex app's Autobalance Splits and Animation Style, and turns them back on a second later. Otherwise the app would even out the panes, and the snappy animation would grow the pane past its width and spring it back.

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
