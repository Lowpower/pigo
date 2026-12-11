# Usage

## Modes

`--mode` is `text`, `json`, or `rpc`. `json` and `rpc` always use that mode.
`text` and the default follow the terminal: `--print` / `-p`, a non-TTY stdin,
or a non-TTY stdout selects print mode. Otherwise pigo opens the interactive
TUI. A positional prompt or `--prompt` is sent as soon as the TUI is up.
Further positional messages are sent in order, one turn at a time. `@file`
arguments join that first message: text is inlined, images are attached.
`pigo -r "hi"` waits until a session is picked; cancelling the picker drops
the prompt.

| Mode | Behaviour |
| --- | --- |
| interactive TUI | editor, slash commands, streaming. `pigo "hi"` opens the TUI and sends `hi` |
| `--print` / `-p` | process the prompt and exit. Also used when stdin or stdout is not a terminal |
| `--mode json` | JSONL agent events on stdout ([json.md](json.md)) |
| `--mode rpc` | JSONL request/response on stdin/stdout ([rpc.md](rpc.md)) |

`--tui-mode` is `fullscreen` (default) or `regular`. Fullscreen owns the mouse:
drag to highlight, and `fullscreenCopyOnSelect` (default true) copies the
selection; otherwise `Ctrl+X` copies it. To get the terminal's own scrollback
and mouse selection back (drag, then copy with the terminal's shortcut), pass
`--tui-mode regular` or set `"tuiMode": "regular"` in `settings.json`. An
explicit `regular` in an existing settings file is kept.

A new interactive session shows a startup header (version, compact key hints)
and loaded resources (`SYSTEM.md` / `APPEND_SYSTEM.md`, `AGENTS.md` /
`CLAUDE.md`, skills, prompt templates, extensions, themes). `Ctrl+O` expands
the full shortcut list and resource paths. `quietStartup` accepts `false`
(default, full listing), `true` (hide the startup block), or `"header"` (keep
the version and key hints, hide the model scope and loaded resources).
`--verbose` forces the full listing. Changelog notices still appear either way.

## Root flags

| Flag | Description |
| --- | --- |
| `-p`, `--print` | Print mode: process the prompt and exit |
| `--mode` | `text` / `json` / `rpc`. `text` still follows the TTY rules above |
| `--prompt` | Prompt text, sent like a positional prompt |
| `--config-dir` | Agent dir (default `~/.pigo/agent`; env `PIGO_CODING_AGENT_DIR`) |
| `--continue`, `-c` | Continue the latest session for this cwd |
| `--resume`, `-r` | Resume picker (interactive) or resume by `--session` |
| `--session` | Session path or id |
| `--no-session` | Do not persist |
| `--session-dir` | Override session storage directory |
| `--session-id` | Force the session file id |
| `--fork <path\|id>` | Fork a session into a new file |
| `--name`, `-n` | Session display name |
| `--provider` / `--model` / `--thinking` | Model selection; thinking: `off\|minimal\|low\|medium\|high\|xhigh\|max` |
| `--models` | Comma-separated patterns. A new session starts on the first match; Ctrl+P cycles the list |
| `--system-prompt` / `--append-system-prompt` | Replace or append system prompt (repeatable; text or file path) |
| `--no-context-files`, `-nc` | Skip `AGENTS.md` / `CLAUDE.md` |
| `--no-skills`, `-ns` / `--skill` | Disable skills or add extra skill paths |
| `--no-tools`, `-nt` / `--tools`, `-t` / `--exclude-tools`, `-xt` | Enabled tools: `a,b` replaces, `+a,-b` adjusts, `*` matches |
| `--no-builtin-tools`, `-nbt` | Disable built-in tools (extensions still register) |
| `--extension`, `-e` / `--no-extensions`, `-ne` | Extra extension (path, `npm:<pkg>`, `git:<url>`, or `builtin:<name>`) / skip discovery and built-in extensions |
| `--use-theme` / `--theme` / `--no-themes` | Theme name or extra theme files |
| `--prompt-template` / `--no-prompt-templates`, `-np` | Extra prompt templates |
| `--list-models` / `--list-models-query` | Print known models |
| `--offline` | Set `PIGO_OFFLINE=1` |
| `--export <session.jsonl> [out.html]` | Export a session to HTML |
| `--api-key` | In-process API key (not written to disk) |
| `--tui-mode` | `fullscreen` (default) \| `regular` |
| `--no-sandbox` | Do not wrap bash in the OS sandbox, and do not route tools into Docker |
| `--approve`, `-a` / `--no-approve`, `-na` | Trust / skip project-local resources this run |
| `--verbose` / `--version`, `-v` | |

Unknown `--flags` on the root command are held for extensions that
`register_flag`. Unclaimed leftovers become a CLI error.

## Subcommands

- `auth login|logout|print-api-key|print-bearer-token|check` — [auth.md](auth.md)
- `config` — TTY settings picker (`--print` dumps JSON; `--local` writes `.pigo/settings.json`)
- `install` / `remove` (`uninstall`) / `list` / `update` — [packages.md](packages.md)
- `server` / `client` — [server.md](server.md)
- cobra `help` / `completion` — [platforms.md](platforms.md#shell-aliases)
- `eval` — run JSON scenarios in isolated temp directories; `*.docs.json` is a paired docs-lift comparison ([`evals/`](../evals/README.md))

## Slash commands (TUI)

Type `/` in the editor. Built-ins:

`settings`, `model`, `tree`, `thinking`, `scoped-models`, `image`, `export`,
`import`, `share`, `bug`, `copy`, `name`, `session`, `changelog`, `hotkeys`, `help`
(`?`), `fork`, `clone`, `trust`, `login`, `logout`, `new`, `compact`, `resume`,
`reload`, `quit` (`exit`, `q`), `provider`, `theme`, `skills`, `tools`, `llama`,
`clear`.

File-based `/name` commands come from [prompt templates](prompt-templates.md)
and `/skill:name` from [skills](skills.md). Extensions can
`register_command`.

Prefix a line with `!` to run bash without going through the model.

`/image` generates an image through OpenRouter (`OPENROUTER_API_KEY`).
`/share` uploads via Radius when authenticated, otherwise a private GitHub gist,
unless `sessionShareDestination` is `gist` or `radius` (`PIGO_SHARE_VIEWER_URL`).

`/bug [description]` asks what went wrong, whether to include the session
transcript, and, when the transcript is left out, whether to attach a summary
written by the current model. That summary sends the transcript to the current
provider with your credentials; only the summary is attached. You can cancel
at any step. The report is written as `pigo-bug-report-<id>.zip` in the
working directory and is not uploaded. pigo prints that path plus a GitHub
new-issue URL. The form's title is the description's first line, or
`pigo bug report <id>`. The body names the zip file and asks you to attach it;
it does not include the local directory. The zip contains the environment,
model, loaded extensions, redacted settings, and assistant error diagnostics.
Crashes are stored in `~/.pigo/agent/crashes.json` and attached to the next
report. You submit the issue yourself and attach the zip.

`/debug` overwrites `pigo-debug.log` in the agent directory with the rendered
screen lines and the current conversation. Review the file before sharing it.

## Context files

Unless `--no-context-files` is set, pigo appends one context file from the
agent directory, then one from each directory from the filesystem root down
to the cwd. In each directory the first regular file wins, in this order:
`AGENTS.override.md`, `AGENTS.md`, `AGENTS.MD`, `CLAUDE.md`, `CLAUDE.MD`.
A linked worktree nested inside its main repository skips the main
repository's context file when it has the same name, so that file is not
applied twice.

### System prompt files

Replace the default system prompt with:

- `.pigo/SYSTEM.md` for a trusted project
- `~/.pigo/agent/SYSTEM.md` globally

`--system-prompt` still wins over these files. Append without replacing by
using `APPEND_SYSTEM.md` in either location, or `--append-system-prompt`.
CLI `--append-system-prompt` skips the discovered append file. Project files
require trust, the same as other `.pigo/` resources.
