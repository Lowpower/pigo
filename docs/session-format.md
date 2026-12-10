# Session JSONL format

First line is a header. Every later line is an entry. `CurrentVersion` is `3`.

## Header

```json
{
  "type": "session",
  "version": 3,
  "id": "…",
  "timestamp": "2026-09-07T12:00:00Z",
  "cwd": "/path/to/project",
  "parentSession": "optional-parent-id",
  "name": "optional display name"
}
```

## Entries

Common fields: `type`, `id`, `parentId` (null on the first entry), `timestamp`.

| `type` | Extra fields |
| --- | --- |
| `message` | `message`, `usage?` |
| `model_change` | `provider`, `modelId`. The user's selection. It may name a virtual model |
| `thinking_level_change` | `thinkingLevel`. The user's thinking level, not the level a route dispatched |
| `compaction` | `summary`, `firstKeptEntryId`, `tokensBefore?`, `fromHook?`, `details?`, `usage?`, `systemMessage?` |
| `context_edit` | `targetId`, `replacement` (`null` omits the target from later model context) |
| `branch_summary` | `fromId`, `summary`, `fromHook?`, `details?` |
| `label` | `targetId`, `label` |
| `session_info` | `name` |
| `usage` | `kind` (e.g. `cache_warm`), `provider`, `model`, `usage`, `note?`. Counted in session totals. Not sent to the model |
| `custom` | `customType`, `data` (e.g. `pigo.share`, `pigo.bug-report`, `pi.virtual-model-state`) |
| `custom_message` | `customType`, `content`, `display` (included in the LLM context) |

Entries are buffered until the first user message, then flushed and
appended. Do not rewrite historical lines in place; fork instead.
Loading a version 1 or 2 file is the exception: a missing version counts
as 1, the whole file is migrated to version 3, and it is replaced
atomically. Version 3 and newer are not rewritten.

`customType: pigo.bug-report` records a local `/bug` zip. `data` has `id`,
`createdAt`, `hint`, `sessionIncluded`, `summaryIncluded`, `delivery` (`zip`),
and `path`. Crash records live in `agentDir/crashes.json` (`timestamp`,
`version`, `kind`, `message`, `stack`, `sessionFile`, `cwd`, `notified`), not
in the session file.

An assistant `message` records the model that produced it: `provider`, `api`,
`model`, and `thinkingLevel`. Under a virtual selection those fields name the
physical model and the thinking level dispatched for that request. A failed
route leaves `api` set to `pi-virtual` and the selected virtual provider and
id, so resume does not treat that reply as a physical model.

`customType: pi.virtual-model-state` stores router state for one virtual model.
`data` is `{ "provider", "modelId", "state" }`. The latest matching entry on
the current branch is that model's state. Forks copy the entry, and later
appends stay on the branch that wrote them. `/tree` reads the state of the
branch it lands on. Compaction does not send the entry to the model. Sessions
without these fields keep the previous restore behavior. The file version
stays `3`.

## System messages

A `message` entry may carry `message.role` `"system"`. The first request of a
session writes one with every prompt section and `toolsAdded`. Later changes
are patches: `sections` replaces a section by name (`null` removes it) and
`toolsRemoved` drops tools by `{ "name": "..." }`. Replaying them in order
yields the current prompt and tools. `replace: true` discards earlier state.

```json
{"type":"message","message":{"role":"system","content":"","sections":{"preamble":"You are an expert coding assistant operating inside pigo, a coding agent harness. You help users by reading files, executing commands, editing code, and writing new files.","tools":"<tools>\n- read: Read file contents\n\nIn addition to the tools above, you may have access to other custom tools depending on the project.\n</tools>","cwd":"<cwd>\n/project\n</cwd>"},"toolsAdded":[{"name":"read","description":"read a file","parameters":{}}],"timestamp":1733234400000}}
{"type":"message","message":{"role":"system","content":"","sections":{"skills":null},"toolsRemoved":[{"name":"write"}],"timestamp":1733234640000}}
```

Section names pigo writes, in render order: `preamble`, `tools`, `rules`,
`addendum`, `guidelines`, `project_context`, `skills`, `cwd`, `mcp_servers`.
Every section except `preamble` is stored wrapped in a tag of its own name
(`<cwd>\n/project\n</cwd>`). Unknown names are kept in first-seen order.
`mcp_servers` is one line per enabled MCP server. When it changes, pigo
appends a system message and leaves earlier lines in place.

Older sessions may also hold `append` (now `addendum`) and `date`, stored
without tags. They replay in their original position. When such a session
resumes, pigo writes a patch that sets both to `null`.

A compaction entry may include `systemMessage`, a complete checkpoint (every
current section and the full `toolsAdded` list). Replay starts from that
checkpoint and ignores system messages that fall before it, including ones in
the kept tail. Older compaction entries omit the field and keep the previous
behavior. Sessions without a leading system message declare it on the next
request. The session version stays `3`.

`firstKeptEntryId` is the first entry kept from before the compaction. A
retain-none compaction stores its own id there, so nothing before it stays in
model context. The field is always a string; JSON `null` is not written.

Generated compaction and branch summaries store `details` as
`{ "readFiles": [...], "modifiedFiles": [...] }`. How those lists are built is
described in [compaction](compaction.md). Extension summaries may omit
`details` or use their own shape.

## Context edits

A `context_edit` changes only later model context. The target entry stays in
the file, the tree, exports, and session usage. `replacement: null` omits the
target. A string replacement of an assistant or tool-result message becomes one
text block; role and tool metadata stay. When several edits name the same
target, the latest one on the current branch wins. Navigating to a point before
the edit shows the original text again. `context_edit` itself is not a model
message.
