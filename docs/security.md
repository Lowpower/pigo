# Security

pigo runs tools on your machine (or in an optional Docker container). Treat
project-local resources and credentials as the two trust boundaries.

## Credentials

| Location | What |
| --- | --- |
| `~/.pigo/agent/auth.json` | API keys and OAuth tokens (mode `0600`) |
| `~/.pigo/agent/mcp-auth.json` | MCP server OAuth tokens, keyed by server name and URL (mode `0600`) |
| Provider env vars | `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `OPENROUTER_API_KEY`, … |
| `--api-key` | In-process only; not written to disk or copied into the environment |
| Session JSONL | Transcripts (mode `0600`, directory `0700`) |
| `models.json` | Optional plaintext `apiKey` (chmod `0600` when a key is present) |

Override the config root with `PIGO_CODING_AGENT_DIR` (or `--config-dir`).
See [auth.md](auth.md).

Print a stored secret only when you mean to: `pigo auth print-api-key` /
`print-bearer-token`. OAuth loopback binds `127.0.0.1` by default.
`PIGO_OAUTH_CALLBACK_HOST` is ignored unless it is a loopback address.

## Project trust

Local `.pigo/` files, ancestor `.agents/skills`, and project `sandbox.json`
do **not** load until the project is trusted. User `~/.agents/skills` always
loads.

Resolution order at startup:

1. `--approve` / `--no-approve` (this process only)
2. No project-local resources → treated as trusted
3. Extension `project_trust` event (`trusted` `yes` or `no`; `remember` writes cwd)
4. Saved decision in `~/.pigo/agent/trust.json` (cwd or a parent)
5. `settings.defaultProjectTrust`: `ask` (default), `always`, or `never`

`ask` with no saved decision opens a selector in the interactive TUI before
project resources load. The choice applies to this process. Trusting the
parent folder writes the parent and clears the cwd row. Session-only choices
are not written. Print / JSON / RPC modes do not prompt; `ask` stays
untrusted until `--approve` or a stored decision.

`/trust` shows the current decision and where it came from, then offers the
same persistent choices (not the session-only ones). A change is stored in
`trust.json` and takes effect on the next start. Writes to `trust.json` take
an exclusive lock. Switching to another session directory uses the saved
decision and the default, without the startup selector.

Untrusted projects skip `cwd/.pigo/settings.json`, `cwd/.pigo/mcp.json`,
`SYSTEM.md`, `APPEND_SYSTEM.md`, prompts, themes, skills, extensions, package
trees under `.pigo/npm` / `.pigo/git`, and `cwd/.pigo/sandbox.json`.

## Extensions

A user extension is a **subprocess**. The host talks length-prefixed JSON over
stdin/stdout. pigo does not load `*.ts` in-process. Built-in extensions named
`builtin:<name>` run in-process.

Load paths (see [extensions.md](extensions.md)):

- `-e` / `--extension` (local command, `npm:<pkg>`, `git:<url>`, or `builtin:<name>`)
- `~/.pigo/agent/extensions/`
- package manifests and `settings.extensions[]`
- built-in extensions `builtin:llama.cpp`, `builtin:codemode`, `builtin:tool-search`, and `builtin:mcp` (in-process; `extensions` entries `-builtin:<name>` / `+builtin:<name>` turn them off and on)

`--no-extensions` skips discovery and built-in extensions. Explicit `-e` still loads.
Project-local extension trees need trust, the same as other `.pigo/`
resources.

Extensions inherit a filtered environment: API keys, tokens, and
`*_SESSION_FILE` are stripped. Host methods `model.getApiKey*` /
`model.getProviderAuth` return an error instead of credentials. Use
`model.stream` / `model.complete` so the host attaches auth. `exec` still
runs as the current user — only load extensions you would run as a binary
on this machine.

## Tool isolation

Two optional layers; both off by default. `--no-sandbox` disables both.

**OS sandbox** ([tools.md](tools.md#sandbox)): Linux/darwin only. Wraps
**host bash** via `sandbox.json` (`bwrap` on Linux, seatbelt on Darwin).
Skipped when Docker isolation is on. Windows never wraps.

**Docker** ([tools.md](tools.md#docker-tools-in-container)): opt-in
`settings.container.image`. pigo and `auth.json` stay on the host.
`read` / `write` / `edit` / `bash` / `grep` / `find` / `ls` and `!` / `!!`
run in a session-long container. The container uses `--network=none` unless
`container.network` is true. API keys and OAuth tokens are never passed
into the container, even if named in `container.env`. Extension tools and
Windows `powershell` stay on the host. Missing Docker is an error, not a
fallback to the host.

`pigo server` Unix sockets are chmod `0600`. `/share` redacts common secret
patterns before upload. Self-update verifies `checksums.txt` from the GitHub
release.
