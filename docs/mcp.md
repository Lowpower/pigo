# MCP

pigo loads MCP servers from `~/.pigo/agent/mcp.json` and, once the project is
trusted, from `.pigo/mcp.json`. An untrusted project does not read
`.pigo/mcp.json` and does not start commands from it.

`auth` and `oauth` stay in the file. The loader does not interpret them.
`pigo mcp login` reads `oauth` when it signs in.

## Commands

```text
pigo mcp add <name> [--cwd <dir>] -- <command> [args...]
pigo mcp add <name> --url <url>
pigo mcp remove <name>
pigo mcp list [--json]
pigo mcp login <name> [--timeout 300s]
pigo mcp logout <name>
```

`--local` on add and remove writes `.pigo/mcp.json`. An untrusted project is
refused. `add` does not connect. `remove` leaves stored OAuth credentials.
`--cwd` sets the working directory of a stdio server and is stored as given.
Using it with `--url` or other HTTP flags is an error and does not write the
file. Omitting `--cwd` leaves a cwd already in the entry.
`list` exits 1 when the config has an error or an enabled server is not
connected. `--json` uses the same exit code. Disabled servers and an empty
config exit 0. `list --json` reports `resources: true` when a server has
resources, not a count. `login --timeout` limits the whole sign-in.

`--no-mcp` skips MCP for that run. A plain `--tools` list keeps MCP tools.
If any entry starts with `mcp__`, only the matching MCP tools stay.

`/mcp` lists servers without waiting for every connection. Enable, disable,
and reconnect update that server in place.

## File

```json
{
  "mcpServers": {
    "demo": {
      "command": "demo-server",
      "args": ["--stdio"],
      "exposure": "codemode"
    }
  }
}
```

`command` starts a stdio server. `url` is a streamable HTTP server. Both can
set `timeout` (seconds, default 60), `enabled`, `exposure`, `toolExposure`,
and `description`. Stdio also has `args`, `env`, and `cwd`. HTTP also has
`headers` and `bearerTokenEnvVar`.

Omit `exposure` and the server defaults to `codemode`.

A project entry with no `command` and no `url` may only set `enabled`,
`exposure`, and `toolExposure`. It overrides the user-level server of the
same name and keeps the rest, including `env` and `headers`. An entry that
has `command` or `url` replaces that server. Any other shape, or an override
for a name the user file does not define, is a config error and names the
file and the server.

Extensions can register a server for the current session with
`register_mcp_server`. The fields match one `mcpServers` entry. A file entry
with the same name wins. See [Extensions](extensions.md).

## Tools and startup

Each tool is registered as `mcp__<server>__<tool>`. `-` in the server name and
the tool name becomes `_`. Two tools on one server that collide after that
gain a stable hash of the original name. Two server names that collide are
not loaded, and the error names both.

`toolExposure` overrides the server exposure for one tool. An exact tool name
wins over a pattern. `*` matches any characters. Among patterns, the first
match wins.

A `direct` or `model-only` tool whose input schema uses a property name
providers reject, such as `$vectorSearch`, is registered as `codemode`. The
schema is left unchanged. `tool_search` does not load a tool with such a
name. `/mcp` and `pigo mcp list` say the tool is only reachable from
codemode. When that happens, pigo enables `codemode` unless `--tools` named
an explicit set.

A server blocks the first prompt only when its exposure is `direct` or a
`toolExposure` rule is `direct`. Other servers connect in the background.
A later call, `tool_search`, or a tool whose `reachesTools` names one of them
waits for that server. Connecting does not list resources. pigo only records
whether the server says it has resources.

A server with `codemode` or `deferred` tools is a pending namespace while it
connects and none of its tools are registered, including a reconnect after a
failure. A codemode script does not wait for those servers before it starts.
A call or a lookup that names the server waits for it, a minute at most. A
search across namespaces returns immediately and lists the servers still
connecting. `tool_search` and the resource tools still wait for every enabled
server.

`list_mcp_resources`, `list_mcp_resource_templates`, and `read_mcp_resource`
are registered after an enabled, non-hidden server with resources is connected,
and removed when none remain. Their exposure is the widest of those servers:
`direct`, then `model-only`, then `codemode`, then `deferred`. A server
exposure of `codemode` registers the tools as `deferred`, so the model reaches
them through `tool_search` and a codemode script can call them directly.
`toolExposure` does not change these three tools. `--no-mcp` does not register
them. A plain `--tools` list keeps them only when their names are in the list.

`list_mcp_resources` and `list_mcp_resource_templates` take optional `server`
and `cursor`. With `server`, one page is returned and `cursor` continues it.
Without `server`, every page of every server with resources is returned, sorted
by server name. `cursor` without `server` is an error. A named server with no
resources is an error that lists the servers that have resources.
`read_mcp_resource` requires `server` and `uri`.

Listings are JSON. `ui://` resources, media types with `profile=mcp-app`,
`_meta`, and icons are omitted. Text and images are returned
to the model. Other binary content is written to a `0600` temporary file and
the result names that path. Model-facing text longer than 20KB keeps its start
and end, and the full text is in another `0600` file. A codemode script
receives the uncut JSON object. A plain-text failure rejects the script call.

## System prompt

Enabled servers are listed in the `mcp_servers` section, one per line: the
server name, how its tools are reached, and the description or the first line
of the server instructions. When the section changes, pigo appends a system
message. It does not rewrite earlier session lines. Extensions subscribed to
`mcp_servers_change` are told when the set changes.
