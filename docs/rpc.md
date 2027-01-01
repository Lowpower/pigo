# RPC mode

```bash
pigo --mode rpc
```

JSONL on stdin/stdout. After extensions finish `session_start`, stdout may
carry those session events, including `entry_appended` for entries a handler
appends. Later stdout carries command responses and events.

Each request has a `type` (the command). Optional `id` is echoed on the
response:

```json
{"type":"response","command":"get_state","success":true,"id":1,"data":{…}}
```

Failures set `success` false and `error`. Unknown commands emit
`{"type":"error","message":"unsupported rpc command: …"}`.

## Commands

`quit` / `shutdown`, `abort`, `clear_queue`,
`prompt` (`message`, optional `streamingBehavior` = `steer`|`followUp`,
`images[]` with `data` + `mimeType`),
`steer`, `follow_up`, `new_session`, `get_state`, `set_model`, `cycle_model`,
`get_available_models`, `set_thinking_level`, `cycle_thinking_level`,
`get_available_thinking_levels`, `set_steering_mode`, `set_follow_up_mode`,
`compact` (`customInstructions?`), `set_auto_compaction`,
`bash` (`command`, `excludeFromContext?`), `abort_bash`,
`get_messages`, `get_last_assistant_text`, `set_session_name`,
`switch_session`, `clone`, `fork` (`entryId`), `get_fork_messages`,
`get_entries` (`since?`), `get_tree`, `navigate_tree`,
`export_html`, `get_commands`, `get_session_stats`,
`set_auto_retry`, `abort_retry`.

While a prompt is running, another `prompt` must set `streamingBehavior` or it
fails. Compaction in progress rejects `prompt`. Failures omit `data`.

A successful `prompt` returns `data.disposition`:

- `started` — the turn began immediately
- `queued` — the message entered the queue named by `streamingBehavior`
- `handled` — a slash command or input handler consumed it, so no turn starts

A successful `steer` or `follow_up` returns `data.disposition` of `queued` or
`handled`. `queued` means that command's queue. `clear_queue` is unchanged.

Agent JSON events (same shapes as [json.md](json.md), including queue,
compaction, and retry types) are mixed onto stdout during a run. Extension UI
uses `extension_ui_request` / `extension_ui_response`.

`notify` and `setStatus` are fire-and-forget. Each line has an `id`. Clients
do not answer them.

```json
{"type":"extension_ui_request","id":"…","method":"notify","message":"saved","notifyType":"info"}
{"type":"extension_ui_request","id":"…","method":"setStatus","statusKey":"git","statusText":"main"}
```

An empty `statusText` clears that status key. Dialog methods (`select`,
`confirm`, `input`, `editor`) still wait for `extension_ui_response` with the
same `id`.

An extension can request shutdown with `RequestShutdown`. If the session is idle
and no command is being handled, RPC mode exits without waiting for another
stdin command. Otherwise it exits after the current command writes its response,
or after the active run becomes idle. `quit` waits for an in-flight prompt to
settle. Closing stdin or receiving a shutdown signal abort an in-flight prompt,
wait for that abort to settle, then exit. Process exit emits `session_shutdown`
once and then closes extensions.

For a long-lived Unix socket instead of stdin/stdout, see [server.md](server.md).
