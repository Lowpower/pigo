# Auth

Storage: `~/.pigo/agent/auth.json` (mode 0600). Credential `type` is `api_key`
or `oauth`. Trust, extensions, and isolation: [security.md](security.md).

```bash
pigo auth login anthropic
pigo auth logout anthropic
pigo auth print-api-key anthropic
pigo auth print-bearer-token --min-expiry 60
pigo auth check --json
```

`pigo auth login <id>` also stores a key for a custom `models.json` provider id.
See [providers.md](providers.md).

`check` flags: `--json`, `--credentials`, `--no-refresh`.

`check` exits 0 when the provider is ready, 1 when it is not ready, and 2 when
the result is invalid. A failure of the check command itself, such as a missing
`--provider` or `--model`, or a `models.json` that cannot be read, also exits 2.
Other `auth` subcommands exit 1 when they fail. Not-ready and invalid results
are printed on stdout and do not add an `Error:` line.

Credential order for an API key is `--api-key`, then `auth.json`, then `models.json` `apiKey`, then the provider's environment variables. An empty `api_key` entry is skipped. `pigo auth check` reports a `models.json` key as `api_key` with source `models.json`. A `!command` value counts as configured and is not run. `--no-refresh` does not run it. `--credentials` without `--no-refresh` prints the resolved key.

## Built-in login targets

API key (env in parentheses): `anthropic` (`ANTHROPIC_API_KEY` and related),
`openai` / `openai-codex` (`OPENAI_API_KEY`), `opencode`, `openrouter`, `xai`,
`google` (`GEMINI_API_KEY`), `amazon-bedrock`, `llama.cpp`, plus catalog
providers (`OPENROUTER_API_KEY`, `GROQ_API_KEY`, …).

Anthropic workload identity is the last fallback, after a stored credential,
`ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_OAUTH_TOKEN`, and `ANTHROPIC_API_KEY`. It
runs only when `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID`, and
`ANTHROPIC_IDENTITY_TOKEN_FILE` are all set. The file holds an identity token
and is re-read on each exchange. `ANTHROPIC_SERVICE_ACCOUNT_ID` and
`ANTHROPIC_WORKSPACE_ID` are optional. The access token stays in memory and is
not written to `auth.json`. The exchange uses `ANTHROPIC_BASE_URL` when that is
set, otherwise `https://api.anthropic.com`.

OAuth (device or loopback): `anthropic`, `openai`, `openai-codex`, `github-copilot`,
`openrouter`, `kimi-coding`, `meta`, `xai`, `radius`. `/login openai` offers
Sign in with ChatGPT (a subscription token for the OpenAI API) or an API key.
That login keeps a stable `deviceId` in global settings and omits it from bug
reports. `openai-codex` is legacy: existing Codex credentials keep working and
are not moved to `openai`. `pigo auth login` still stores an API key.
`pigo auth login meta` runs a device-code sign-in, then mints a Model API key
(about 24h). The
identity token is stored as `refresh` and re-minted when the key expires. A
401/403 from mint means the session is gone: run `/login meta` again.
`META_API_KEY` is the API-key path. Callback bind host:
`PIGO_OAUTH_CALLBACK_HOST` (default `127.0.0.1`).

## MCP servers

Remote MCP OAuth tokens live in `~/.pigo/agent/mcp-auth.json` (mode `0600`),
not in `auth.json`. Each record is keyed by the server name and its URL.
Leaving `oauth.clientRegistration` unset uses dynamic client registration.
`"cimd"` uses the client metadata document at `docs/oauth/client.json`. Its
client id is `https://raw.githubusercontent.com/Lowpower/pigo/main/docs/oauth/client.json`
and does not change. `auth.provider` is read from the provider's `/login`
credential on each request. It is allowed in the user configuration and in
extension registration, and the server URL must be https unless it is loopback.
