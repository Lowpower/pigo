# Settings

Global file: `~/.pigo/agent/settings.json` (or `$PIGO_CODING_AGENT_DIR/settings.json`).

Trusted projects may also read `cwd/.pigo/settings.json`. Project files cannot
set `defaultProjectTrust` or `selfUpdateCommand`.

Viper loads the JSON file, then applies `PIGO_`-prefixed environment variables
that match field names (`PIGO_PROVIDER`, `PIGO_MODEL`, …).

Set `$schema` to
`https://raw.githubusercontent.com/Lowpower/pigo/main/docs/schemas/settings.schema.json`
for editor completion. The key is ignored at runtime and kept when settings
are saved. Unknown keys are kept.

## Common fields

| Field | Notes |
| --- | --- |
| `provider` / `defaultProvider` | Default provider id |
| `model` / `defaultModel` | Default model id |
| `theme` | TUI theme name, or `<light>/<dark>` to follow the terminal appearance |
| `thinking` / `defaultThinkingLevel` | `off` … `max` |
| `thinkingDisplay` | Anthropic thinking text: `summarized` (default) or `omitted`. Any other value is ignored |
| `thinkingBudgets` | Map of thinking level → token budget |
| `modelThinkingLevels` | Per-model default thinking level, keyed `provider/id`. `/settings` opens the model list, then that model's thinking levels. Clearing an override removes the key. The session `thinking` row is unchanged |
| `contextWindow` | Optional override. Effective window is this value when set, otherwise the selected model's catalog `contextWindow`, otherwise `200000`. Omit the key (or the historical default `200000`) to follow the model. `200000` itself is not stored as an override |
| `compactionEnabled` / `compaction.{enabled,reserveTokens,keepRecentTokens,modelOverrides}` | [compaction.md](compaction.md) |
| `steeringMode` / `followUpMode` | Queue behaviour while streaming |
| `retry.{enabled,maxRetries,baseDelayMs,maxAgentDelayMs}` and `retry.provider.{timeoutMs,maxRetries,maxRetryDelayMs}` | Agent retry (maxAgentDelayMs default 60000) |
| `defaultTools` | Built-ins enabled at startup. Unset means `read,bash,edit,write`. `+name` / `-name` adjust the previous layer; any other list replaces it. `*` is a pattern in a replacement list |
| `codemode.mode` | `on` (default) or `only`, when `codemode` is enabled. `on` keeps other tools declared and notes the script call. `only` declares only `codemode` |
| `codemode.inlineBudget` | Estimated tokens (characters / 4) the `codemode` description may spend on tool declarations. Default 3000. `0` lists namespaces only |
| `enabledModels` | Ctrl+P cycle allowlist (globs) |
| `defaultProjectTrust` | `ask` \| `always` \| `never` (global only) |
| `sessionDir` | Session storage root |
| `sessionShareDestination` | `/share` destination: `auto` (default), `gist`, or `radius`. `auto` uses Radius when authenticated and otherwise a private GitHub gist. `gist` always uses a gist. `radius` requires Radius authentication and does not fall back. Invalid values fail when settings load. Trusted projects may override it |
| `enableSkillCommands` | `/skill:name` slash (default true). `/settings` cycles `true` / `false` |
| `shellPath` / `shellCommandPrefix` | Bash wrapper |
| `externalEditor` | Ctrl+G editor |
| `doubleEscapeAction` | `tree` \| `fork` \| `none` |
| `treeFilterMode` | `default` \| `no-tools` \| `user-only` \| `labeled-only` \| `all` |
| `branchSummary.{skipPrompt,reserveTokens}` | Fork/tree summaries |
| `terminal.{showImages,imageWidthCells,hyperlinks,images,clearOnShrink,showTerminalProgress,trueColor}` | TUI terminal. `/settings` cycles image width `60` / `80` / `120` (default 60). `clearOnShrink` and `showTerminalProgress` default false |
| `markdown.{mermaid,codeBlockIndent}` | Markdown rendering |
| `images.{blockImages,autoResize}` | Image attachments (autoResize default true, max edge 2000) |
| `tuiMode` / `fullscreenExitOutput` | TUI layout (default `fullscreen` uses the alternate screen; `"tuiMode": "regular"` keeps the terminal's own scrollback and native selection) |
| `fullscreenScrollbar` | `auto` \| `always` \| `hidden` (bool true/false still accepted; unset is `auto`) |
| `fullscreenCopyOnSelect` | Fullscreen only: copy the mouse selection on release (default true). When false, the highlight stays and `Ctrl+X` copies it |
| `fullscreenWheelScrollLines` | Lines per mouse-wheel event in fullscreen mode. `auto` (default) speeds up fast wheel spins where the terminal does not. A number is a fixed line count, clamped from 1 to 100. Alt+wheel moves five times as far |
| `warnings.anthropicExtraUsage` | TUI notice when Anthropic subscription/OAuth auth is active (default true). `/settings` opens a Warnings submenu; this is the only switch |
| `quietStartup` | Startup listing. `false` (default) shows it, `true` hides it, `"header"` keeps the version and key hints and hides the model scope and loaded resources. `/settings` cycles `true` / `header` / `false`. A change applies on the next startup |
| `httpProxy` / `httpIdleTimeoutMs` / `websocketConnectTimeoutMs` | Networking. `httpIdleTimeoutMs` default is 300000 (5 min). `0` disables the idle limit. `/settings` cycles 30 sec, 1 min, 2 min, 5 min, and disabled. A custom millisecond value is shown as `N sec` until the next cycle enters those presets. `retry.provider.timeoutMs`, when set, remains the effective timeout |
| `transport` | `sse`, `websocket`, `websocket-cached`, or `auto` (default). `/settings` cycles these. `websocket-cached` is stored; the Codex client treats it as `auto` |
| `editorPaddingX` | Horizontal editor padding. `/settings` cycles `0`–`3` (default 0) |
| `outputPad` | Horizontal padding for messages and tool output. `/settings` cycles `0` / `1` (default 1) |
| `autocompleteMaxVisible` | Visible autocomplete rows. `/settings` cycles `3`, `5`, `7`, `10`, `15`, `20` (default 5, clamped 3–20) |
| `showHardwareCursor` | Use the terminal cursor instead of a drawn cursor (default false) |
| `hideThinkingBlock` / `showCacheMissNotices` | Display |
| `cacheWarming` | `off` \| `streaming` \| `idle` (default `streaming`). Global file only. Replays an eligible request with a 1-token output cap at 90% of the model's prompt-cache lifetime, when expected savings are at least $0.05. `streaming` stops when the agent settles (60 minute cap). `idle` continues between runs (30 minute cap). |
| `lastChangelogVersion` / `collapseChangelog` | `/changelog` |
| `enableInstallTelemetry` / `enableAnalytics` / `trackingId` | Telemetry. `enableInstallTelemetry` (default true) also gates span export unless `PIGO_TELEMETRY` overrides |
| `deviceId` | Stable installation UUID for Sign in with ChatGPT. Created on first use. Global file only, and omitted from bug reports |
| `packages` / `extensions` / `skills` / `prompts` / `themes` / `npmCommand` | Resource lists. `extensions` also takes `-builtin:<name>` and `+builtin:<name>` for `llama.cpp`, `codemode`, `tool-search`, and `mcp` |
| `selfUpdateCommand` | Argv array `pigo update` runs to update pigo itself. Placeholders: `{packageName}`, `{version}`, `{installSpec}`. `PIGO_SELF_UPDATE_COMMAND` takes precedence. Global file only |
| `container.{image,mounts,env,network}` | Opt-in Docker isolation for built-in tools and `!` (see [tools.md](tools.md)). `network` default false (`--network=none`) |

Related files in the agent dir:

- `auth.json` — credentials
- `keybindings.json` — [keybindings.md](keybindings.md)
- `trust.json` — project trust
- `models.json` — user model overlay
- `models-store.json` — catalog cache
- `extensions/sandbox.json` — [tools.md](tools.md)

Interactive editor: `pigo config` or `/settings`.
