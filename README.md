<h1 align="center">rex-stack</h1>

<h3 align="center">My Rex setup for working with coding agents.</h3>

<p align="center">
  <img src=".github/assets/film-hero.png" width="100%" alt="A Rex window: Claude Code reviews pull request #74 of omarchy-spaces on the left, and the GitHub pane on the right lists the repository's pull requests, with #74 marked as the one Claude works on" />
</p>

This is my own stack of plugins for [Rex](https://www.superlogical.com/rex/docs), the terminal I work in. I run several Claude Code agents at a time, and these are the things I added around them: the pull requests and issues of the repository I'm in, next to the agent that works on each; what every agent uses of the machine; a review of each edit; a checkpoint after every turn; a file tree; TUIs that Claude writes; snapshots of panes; and sessions that come back after a restart.

It's my personal setup, made for the way I work, and I share it as it is. Each part is a plugin of its own, so take only the parts you like. Most things can be changed: the keys, which parts load, and their options. [Make it yours](#make-it-yours) shows how.

## My keys

I came to Rex from herdr, so `ctrl+p` is my prefix for everything: I press `ctrl+p`, then a letter. My own Rex config uses that prefix for panes, tabs and sessions, and rex-stack takes the letters that are left.

| Part | What it does | My key | Default key |
| --- | --- | --- | --- |
| [GitHub](#github-pull-requests-and-issues) | Pull requests and issues, with the agent that works on each | `ctrl+p o` | `ctrl+alt+shift+o` |
| [Monitor](#agent-monitor) | What each agent uses of the machine | `ctrl+p m` | `ctrl+alt+shift+m` |
| [Agent Undo](#agent-undo) | What a command would destroy, and the files back with one key | `ctrl+p u` | `ctrl+alt+shift+u` |
| [Skills](#skills) | Search an agent's skills, and put the ones you pick in its prompt | `ctrl+p /` | `ctrl+alt+shift+k` |
| [Anatomy](#anatomy) | How the code works, drawn live, with what an agent changes | `ctrl+p x` | `ctrl+alt+shift+x` |
| [Review](#review-claude-codes-edits) | Accept or reject each edit of Claude Code | `ctrl+p a` | `ctrl+alt+shift+i` |
| [Checkpoints](#checkpoints) | A checkpoint after every agent turn | `ctrl+p c` | `ctrl+alt+shift+z` |
| [Files](#browse-files) | A file tree that opens files in nvim | `ctrl+p e` | `ctrl+alt+shift+e` |
| [Snapshots](#snapshots) | A pane as a picture, with secrets masked | `ctrl+p i` | `ctrl+alt+shift+s` |
| [TUIs](#agent-made-tuis) | TUIs that Claude writes, beside its pane | | |
| [Resume](#resume-claude-code-sessions) | Claude Code sessions back after a restart | | |

My keys come from one option, `leader=ctrl+p`. Without it, each part has the default key in the last column, so `ctrl+p` stays free for your shell and your editor. Every part is also in [rexlauncher](https://github.com/tornikegomareli/rexlauncher) under `rex-stack`, so you can run it without a key.

## GitHub pull requests and issues

`ctrl+p o` opens, in a pane on the right, the repository of the pane you pressed it in: its open pull requests, the newest first, as GitHub lists them. Each one shows its checks, who opened it, its review, its open review threads, a conflict with its base, and the agent that works on its branch, in a pane whose folder is a clone of the repository on that branch. Press the key in another pane, and the open pane switches to that pane's repository.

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

`ctrl+p m` opens a live dashboard of every agent in Rex, from every session, in a pane on the right. For each agent, it adds up the CPU, memory, power, network and disk of every process the agent started, such as its MCP servers, builds and dev servers, and shows the ports they listen on. Power is in watts, from the energy macOS counts for each process.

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

## Agent Undo

Before Claude Code runs a command that destroys files or work, a pane over the agent shows what the command would destroy, and you decide. With your yes, a copy is kept first, and `ctrl+p u` brings the files back.

The pane shows:

- **The command**, and what it does in words, such as "Claude wants to delete docs/ and prototype/".
- **Large numbers** for the files, their size, and the files with changes Git does not have.
- **Each target**, with a bar of its size and its state: uncommitted, saved in Git, ignored by Git, or outside the project.
- **A map** of everything inside, each area as large as its share of the bytes, in the color of its state.
- **Why it is dangerous**, when it is: a variable that is not set, so `rm -rf $BUILD_DIR/` deletes `/`; a path outside the project; your home folder; or a command that no copy brings back.

| | Keys |
| --- | --- |
| Keep a copy, then let the command run | `enter` |
| Let it run with no copy | `a` |
| Refuse: Claude is told not to run it, and to ask you | `esc` |

Agent Undo reads the command as a shell does: `cd` before `rm`, globs, `~`, variables, `$(pwd)`, `sudo`, `xargs`, and scripts given to `bash -c`. It stops for `rm`, `find -delete`, `git clean -f`, `git reset --hard`, `git checkout -- .`, `git restore`, and `mv` over a file. It also stops for commands that no copy brings back, such as `git push --force`, `terraform destroy`, `kubectl delete`, and `DROP TABLE` in `psql`. A command that deletes only files Git ignores, or temporary files, runs without a pane.

The copy is an APFS clone: it takes no space until the files change, and a folder of any size clones in one step. Copies stay for 7 days. `ctrl+p u` lists every command Agent Undo stopped, with the copies you can bring back. A restore puts back what is missing and leaves newer files as they are. After `git reset --hard`, it brings back the uncommitted work.

Turn it on once with "Agent Undo: Watch Claude Code" in the command palette, or `rexstack undo setup`. It adds a `PreToolUse` hook to `~/.claude/settings.json` and saves the old file beside it. Outside Rex, the hook keeps a copy and lets Claude Code ask in its own prompt. `rexstack undo try 'rm -rf build'` shows the pane for a command without running it.

## Skills

`ctrl+p /` opens, beside the agent you pressed it in, every skill that agent can load: Claude Code's, Codex's or pi's, with your own, the project's, and the plugins'. Type to search names and descriptions. Each skill shows how often you used it, when last, and how many tokens it adds to the context. The large numbers at the top add up the skills you picked.

| | Keys |
| --- | --- |
| Pick a skill, or take it back | `tab` |
| Read its SKILL.md | `→` |
| Put the picked skills in the agent's prompt | `enter` |
| Sort by most used, recent, name or size | `ctrl+s` |
| Clear the search, then close | `esc` |

`enter` puts the skills in the prompt and gives the agent the focus. Claude Code and pi load a skill only when it starts the prompt, so the skills go in front of what you typed, as `/name` or `/skill:name`. Codex takes `$name` anywhere, so they go where your cursor is.

Claude Code counts how often you use each skill, and the pane reads its counts. For Codex and pi, it reads their sessions and counts the ones that loaded each skill. The first time takes a few seconds, and after that it reads only the sessions that changed.

## Anatomy

`ctrl+p x` draws, beside the pane you pressed it in, how the code of that pane's repository is built. Modules come up in strata: the entry at the top, the modules each one uses below it, the foundations at the bottom. Links run between them as on a circuit board. Each module's links leave it by one trunk and share its buses, and dots move along them toward what is called, more dots where there are more calls. A box shows a module's name, its size, its roles, and a strip of its files, warmer for files that changed more often.

The picture is pixels, drawn with the kitty graphics protocol, which Rex supports. The panel under it says what the focused module is, with the first sentence of its doc comment, the lines that give it each role, and what it uses and what uses it, each with the place in the source.

| | Keys |
| --- | --- |
| Move between modules | `←` `→` `↑` `↓`, or click |
| Go into a module, a file or a type; back out | `enter`; `esc` |
| Open the source in `$EDITOR`, over the pane | `o` |
| Find a module, file, type or function | `/` |
| Change the mode | `tab`, or `1` to `9` |
| Make the drawing larger or smaller; as it opened | `+` `-`; `0` |

Each mode answers one question on the same picture, so modules keep their places:

| Mode | Question |
| --- | --- |
| Architecture | How is this system organized? |
| Impact | What could a change here reach? Up in amber, what uses it; down in blue, what it needs, with the steps on each box. |
| Flow | What happens when this runs? A light follows the calls from the module's entry, or from a function you find with `/`, in the order the source makes them. `space` plays and pauses, `,` and `.` step, `-` and `+` change the speed. |
| Hotspots | Where does the code change most? From the last year of Git history. |
| Complexity | Where is it hard to follow? Branches for every 100 lines, and the functions with the most. |
| Coupling | What is tied to what? Links as wide as their calls, and each module's fan-in, fan-out and instability. |
| Health | What deserves a look? Cycles, modules most others use, outsized modules, complex functions, hotspots, functions nothing calls, and files that change together with no link between them. Each finding names the line that shows it, and `enter` opens it. |
| Live | What is the agent changing now? |
| Evolution | How did the architecture grow? Sixteen commits from the branch's history play on the same picture: a module comes in with its first files, a link with its first import, and each box counts its lines then. `space` plays, `,` and `.` step. Links known only by name are not replayed. |

The live view watches the repository's files. When they change, it reads the code again and shows what changed in its architecture: the modules an agent touches light up, with the files it touched lit in their strips; a new link draws itself in; a removed one stays a moment as a red dash; and the modules that use what changed, which could feel it, keep a dimmer light and the number of steps away. A change that breaks the build, such as an import cycle, is called out as such. The top line names the agents working in the repository, from any session, with the state each reports to Rex. A log lists each change with its place in the source, and a line adds up what changed since you opened the pane. `b` compares with now instead. You see it in every mode: a changed module has a blue mark, and the status line names each new or removed link.

### Ask in words

Ask the agent beside the pane, in words: "show me what happens when a user logs in", "what would break if I remove this service", "what did you change". The agent reads the code, then answers on the picture with `rexstack anatomy show`: it lights the parts of its answer, follows a function's calls, or focuses a module in a mode, and writes a short answer under the picture. `esc` clears it.

```sh
rexstack anatomy setup     # the skill that teaches it, for Claude Code, Codex and pi
```

This writes `rex-anatomy/SKILL.md` in `~/.claude/skills`, `~/.codex/skills` and `~/.pi/agent/skills`. You can also drive the pane from a shell in the repository:

```sh
rexstack anatomy show --light internal/auth,Session --say "The token is kept in Session."
rexstack anatomy show --flow LoginModel.logIn
rexstack anatomy show --mode impact --focus internal/store
```

What the analysis knows depends on the language, and each edge records how it is known:

- **Go**: the type checker resolves every call and type use, so calls, data passed between functions (the types of their arguments and results), functions nothing calls, and interfaces with their implementations are exact.
- **Swift, TypeScript and JavaScript, Python, Rust, Kotlin and Java**: imports are resolved to files: relative imports, other packages of an npm or Cargo workspace, and Swift modules, which are a package's targets or folders at the top of the repository. Declarations are read from the syntax. Uses of types and calls of functions are matched by name; a link known only by a name is dashed.
- **Roles** come from the libraries code calls: `URLSession`, `fetch` or `net/http` is network; `JSONDecoder` or `encoding/json` is encoding; `FileManager`, `os.WriteFile` or SQL is storage; SwiftUI views or React is interface; `@Observable` or `useState` is state; `exec` or `Process` is processes; `main` or `@main` is the entry.

In the overview, each module keeps only its five strongest links known by name, each with two references or more. Links that close a cycle are drawn as arcs pointing up, and only links the compiler resolved mark a cycle. Flow is a static path: what the source says can happen, in order, not a record of a run. Anatomy has no runtime traces yet. It leaves tests, dependencies, builds, generated code, documentation and examples out. Each reading is kept in `~/.local/state/rex-stack/anatomy`, so a repository that did not change opens at once.

## Review Claude Code's edits

`ctrl+p a` starts Claude Code in a new pane, with Rex as its IDE. Each edit that Claude Code wants to make opens as a diff in a floating pane.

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

`ctrl+p c` lists the checkpoints of the focused pane's repository. Pick one to review its turn, to compare it with your files now, or to restore it. A restore saves your current files as a checkpoint first, so you can undo it.

<p align="center">
  <img src=".github/assets/film-checkpoints.png" width="100%" alt="A checkpoint's turn in the diff view: the agent added a line to README.md, with the note it reported and how long ago" />
</p>

## Browse files

`ctrl+p e` shows the files of the focused pane's folder in a pane on the left, like neo-tree. Enter opens a file in nvim, in the place of the pane beside the tree, such as your agent. The agent keeps running. Esc twice in nvim brings the agent back, and nvim keeps your buffers for the next file. If you quit nvim, the agent comes back too. If nvim already runs in the window, the tree opens files there.

<p align="center">
  <img src=".github/assets/film-files.png" width="100%" alt="The file tree of omarchy-spaces on the left, with the branch at its foot, and nvim on the right with Model.js open" />
</p>

The tree shows git status. It follows the file that nvim shows, and it updates when files change, for example when an agent writes them.

| | Keys |
| --- | --- |
| Open a file, or open and close a folder | `l` `enter`, or a click |
| Close the folder | `h` |
| Open in a vertical split, a split, a tab | `s` `S` `t` |
| Bring back the pane that nvim replaced | `esc` `esc` in nvim |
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

This adds the `rex-tui` MCP server to Claude Code for all projects, with `claude mcp add --scope user`, and the skill `~/.claude/skills/rex-tui`, which tells Claude how to write a spec and open it, with examples to start from. After you update rex-stack, run it again to update the skill. To remove it, run `claude mcp remove rex-tui --scope user` and delete the skill's folder.

### Dashboards

When Claude shows numbers, such as results, measurements or a repository's history, it draws a live dashboard in color and motion. Large digits count up, area charts fill with a gradient and draw themselves in, and bars grow into place. Status ticks and heatmaps show history at a glance.

The data comes from commands that Claude writes. Each one prints JSON, and the TUI runs it again on an interval, so the dashboard stays live. A dashboard takes 65% of the space beside the agent, and its rows wrap when the pane is narrow. Ask "show me what happened in this repo" to see one: the skill's example draws a repository's last 30 days from `git log`.

### Pictures

The TUI shows real pictures, in the colors of your Rex theme: image files, HTML pages, SVG drawings and Mermaid diagrams. Rex draws them with the kitty graphics protocol, so you see the picture itself. Claude shows them on its own when a picture says more than text: two or three layouts to choose from, a diagram of how parts connect, or screenshots before and after a change. Ask it to show you something, and it does the same.

- A gallery puts pictures side by side or one above the other, whichever makes them larger in the pane. A TUI with pictures takes 60% of the space beside the agent.
- Click a picture, or press `z`, to see it alone in the pane. `←` `→` go to the other pictures, and `esc` goes back.
- While the TUI is open, ask Claude in its pane for a change. It edits the picture's file, and the pane draws it again in place.
- Claude's pages link a style sheet in your theme's colors, with frames for a browser window and a phone, and common parts such as cards, buttons, badges and tabs. `rexstack tui render FILE` draws a page as the pane will, as a PNG, so Claude can look at it first.

Pages and diagrams need Google Chrome, Chromium, Brave or Edge. Mermaid 12.4.1 comes with rex-stack, in `tui/vendor`.

## Snapshots

`ctrl+p i` saves the focused pane as a PNG, in your Rex theme and font, and copies it to the clipboard. Emails and API tokens are masked.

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

## Install

```sh
rexd install tornikegomareli/rex-stack           # every part
rexd install tornikegomareli/rex-stack/github    # one part
```

[rexd](https://github.com/tornikegomareli/rexd) installs Rex plugins. It builds a small Go helper, so you need Go and the Xcode command line tools. One part alone needs rexd 0.4.0 or later. The GitHub part needs the [GitHub CLI](https://cli.github.com), logged in with `gh auth login`, and uses [Hunk](#with-hunk) if you have it. Agent-made TUIs need Node.js 24 or later.

| Part | Install it alone |
| --- | --- |
| GitHub | `rexd install tornikegomareli/rex-stack/github` |
| Monitor | `rexd install tornikegomareli/rex-stack/monitor` |
| Review | `rexd install tornikegomareli/rex-stack/ide` |
| Checkpoints | `rexd install tornikegomareli/rex-stack/checkpoints` |
| Files | `rexd install tornikegomareli/rex-stack/files` |
| TUIs | `rexd install tornikegomareli/rex-stack/tui` |
| Snapshots | `rexd install tornikegomareli/rex-stack/snapshot` |
| Resume | `rexd install tornikegomareli/rex-stack/resume` |
| Anatomy | `rexd install tornikegomareli/rex-stack/anatomy` |

rexd refuses a part while the whole stack is installed, and the other way round, because both would load the same keys.

To update:

```sh
rexd update tornikegomareli.rex-stack
```

## Make it yours

Most of rex-stack is options, set with `rexd set`. To use my keys:

```sh
rexd set tornikegomareli.rex-stack leader=ctrl+p
```

With a leader, as in LazyVim, each key is the leader and then one letter, and programs in Rex panes no longer get the leader key. A part installed alone has its own options, so set it there: `rexd set tornikegomareli.rex-github leader=ctrl+p`.

| Option | Default | Meaning |
| --- | --- | --- |
| `leader` | | A key, such as `ctrl+p`, that comes before each part's letter |
| `github`, `monitor`, `ide`, `checkpoints`, `files`, `tui`, `snapshot`, `resume` | `true` | With every part installed, set one to `false` to turn that part off |
| `review_all` | `true` | Ask before every edit in the review pane |
| `snapshot_dir` | where macOS saves screenshots | Where snapshots go |
| `snapshot_mask` | | More regular expressions to mask, separated by spaces |
| `snapshot_copy` | `true` | Copy each snapshot to the clipboard |

For any other key, bind the part's action in your own Rex config, `~/.config/rex/init.lua`, after `require("rexd")`:

```lua
rex.bind("cmd+shift+o", "rexstack_github")
```

| Part | Action |
| --- | --- |
| GitHub | `rexstack_github` |
| Monitor | `rexstack_monitor` |
| Review | `rexstack_claude` |
| Checkpoints | `rexstack_checkpoints` |
| Files | `rexstack_files` |
| Snapshots | `rexstack_snapshot` |

## Remove

```sh
rexd remove tornikegomareli.rex-stack
```

If you set up session resume, delete the two `rexstack sessions hook` hooks from `~/.claude/settings.json`. If you set up TUIs, run `claude mcp remove rex-tui --scope user` and delete `~/.claude/skills/rex-tui`. [Checkpoints](#how-it-works) stay in your repositories until you delete their refs.

## How it works

Each part is a folder with its own `rex-plugin.toml`, and the top of the repository is every part together. rexd keeps the whole repository beside a part installed alone, so the part builds the same helper program, `rexstack`, from the code the parts share.

The review uses the protocol of Claude Code's VS Code and JetBrains plugins: MCP over a WebSocket on localhost, found through a lock file in `~/.claude/ide`. [claudecode.nvim](https://github.com/coder/claudecode.nvim/blob/main/PROTOCOL.md) documents it.

The panes on the sides open at their own width and stay still. While rex-stack opens one, it turns off the Rex app's Autobalance Splits and Animation Style, and turns them back on a second later. Otherwise the app would even out the panes, and the snappy animation would grow the pane past its width and spring it back.

Checkpoints live on `refs/rexstack/checkpoints/*`. To remove them from a repository:

```sh
git for-each-ref --format='%(refname)' refs/rexstack | xargs -n1 git update-ref -d
```

## The rest of my Rex setup

Besides rex-stack, these run in my Rex:

- [rexd](https://github.com/tornikegomareli/rexd): installs my Rex plugins and keeps them running.
- [rexlauncher](https://github.com/tornikegomareli/rexlauncher): finds any pane by what was said in it, and runs any Rex action.
- [rex-claude-accounts](https://github.com/tornikegomareli/rex-claude-accounts): starts Claude Code logged in to the account I pick.
- [herdr2rex](https://github.com/tornikegomareli/herdr2rex): moved my herdr workspaces into Rex.

## License

MIT
