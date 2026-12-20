---
name: rex-anatomy
description: Answers questions about how a codebase works by drawing the answer in the Anatomy pane beside you in Rex. Use it when the person asks how the code works, what happens when something runs, where data comes from or goes, what depends on what, what a change could reach, or what you changed, and an Anatomy pane is open for the repository (or they ask you to show it there).
---

# Show answers in Anatomy

Anatomy is a pane in Rex that draws the repository: modules in layers, the links between them, and modes that answer one question each. You can drive it with one command, `REXSTACK anatomy show`, run from inside the repository.

## How to answer

1. Read the code until you know the answer. Anatomy shows what you give it; it does not check your answer.
2. Show it with one command. Name parts exactly: a module by its folder (`internal/skills`), a file by its path, a type or function by its name (`LoginModel.logIn` or `logIn`).
3. Read the command's output. It prints `found` for each part it lit and `not found` for each name it could not resolve. Fix the names that were not found and run it again.
4. In your reply, say in one line what the pane shows.

## The command

| To show | Run |
| --- | --- |
| Parts that answer the question, with a short answer | `REXSTACK anatomy show --light internal/auth,internal/api,Session --say "Login starts in LoginView, posts to /session in api/client.go:40, and keeps the token in Session."` |
| What happens when a function runs, call by call | `REXSTACK anatomy show --flow LoginModel.logIn` |
| What a change to a module could reach | `REXSTACK anatomy show --mode impact --focus internal/store` |
| One module, file, type or function | `REXSTACK anatomy show --focus view.go` |
| A mode | `--mode architecture`, `impact`, `flow`, `hotspots`, `complexity`, `coupling`, `health` or `live` |
| Nothing lit again | `REXSTACK anatomy show --clear` |

Flags combine: `--light` and `--say` together write the answer under the picture and light its parts.

## Rules

- Keep `--say` to three sentences or fewer. Name files with line numbers, so the person can open them from the pane.
- Light only the parts the answer needs. Lighting everything says nothing.
- Flow is a static path from the calls in the source. Do not call it a record of a run.
- If the command says no Anatomy view is open, tell the person to open one with `ctrl+p x`, or the key their setup uses for the action "Anatomy: See How This Code Works".
