# Codemode

`codemode` runs one JavaScript script that can call the session's other tools.
It is built in and off by default. Add it with `defaultTools` or `--tools +codemode`.
A plain `--tools` list replaces the enabled set, so name the other tools too.

The tool argument is `{ "code": "<javascript>" }`. The script is the body of an
async function: top-level `await` and `return` work. A single expression is the
return value. Details below stay in this file; the tool description itself is
short.

## Globals

| Global | Behavior |
| --- | --- |
| `tools.<name>(args)` | Calls one tool. The name is the tool name with non-identifier characters replaced by `_`, so `mcp__dev-radius__search` is `tools.mcp__dev_radius__search`. A spelling that differs from exactly one tool only in case and punctuation calls that tool, so `tools.Bash` is `tools.bash`. `tools.github.get_release` calls `mcp__github__get_release` when that match is unique. An ambiguous spelling does not call a tool. |
| `text(value)` | Adds text to the tool result. Strings are kept as written; other values are JSON. |
| `image(value)` | Records an image on the tool result. The value is a base64 data URL, an `{ image_url }` object, or `{ type: "image", data, mimeType }`. PNG, JPEG, GIF, and WebP are accepted. Invalid base64 or mime is rejected and is not written into the result. A valid image is saved to a user-only temporary file, and the result names that path. |
| `console.log/info/warn/error/debug` | Adds one line per call. |
| `store(key, value)` / `load(key)` | Keeps one JSON value for later `codemode` calls in the same session. |
| `exit()` | Ends the script successfully. Text, images, and console output collected so far are kept. The return value is discarded, including when the script catches `exit()` and returns later. |
| `ALL_TOOLS` | Every callable tool as `{ name, description }`. `name` is the JavaScript identifier. The list includes tools this description does not list. `description` includes that tool's prompt guidelines. |
| `api(...args)` | Async. Looks up tool APIs and resolves to compact TypeScript. See [Find tools](#find-tools). |
| `searchTools(query, { limit?, namespace? })` | Async. Resolves to `{ name, description }[]`. Default limit is 8. |
| `describeTool(name)` | Async. Resolves to `{ description, declaration }`, or `null`. |
| `describeNamespace(name)` | Async. Resolves to `{ name, description?, instructions?, tools }`, or `null`. |
| `models.getModelsOfType(type, provider?)` | Async. Every known `chat`, `classifier`, or `image` model, optionally for one provider. |
| `models.getAvailableOfType(type, provider?)` | Async. Lists `chat`, `classifier`, or `image` models whose provider has credentials. OpenAI classifiers stay hidden while the stored OpenAI credential is ChatGPT OAuth. |
| `models.getModelOfType(type, provider, id)` | Async. One catalog row, or `null`. |
| `models.classify(model, context)` | Async. `model` is `{ provider, id }`. `context` is `{ state, questions, images? }`. Resolves to `{ stopReason, answers, usage?, errorMessage? }`. `stopReason` is `stop`, `error`, or `aborted`. A missing or incomplete model rejects. Provider, auth, and question-shape failures resolve with `stopReason: "error"` and do not reject. Usage from the call is included on the result and added to the codemode tool result, which counts toward the session cost. |
| `models.generateImages(model, context)` | Async. Generates images with the session credentials of the model's provider and adds the usage to the session cost. `model` is `{ provider, id }`; omit both for the default OpenRouter model. `context` is `{ prompt }`, `{ messages }` (user text is joined), or `{ input }` (text and image blocks). `context` may also set `aspectRatio` and `size`, and `images` or image blocks in `messages` / `input` are sent as reference images. Resolves to `{ provider, model, stopReason, images, usage?, errorMessage? }`. `stopReason` is `stop` or `error`; `images` are `{ type: "image", data, mimeType }` blocks that `image()` accepts. OpenRouter chat image models use `openrouter-chat-images`; models served only on `POST /images` use `openrouter-images`. |

`api`, `searchTools`, `describeTool`, and `describeNamespace` return promises. Await
them.

`tools` includes `direct` tools from the current session, plus tools whose
exposure is `codemode` or `deferred`. `hidden`, `model-only`, and `codemode`
itself are not included. A missing name rejects. A spelling that uniquely
matches one tool after ignoring case and punctuation calls that tool.

A namespace whose tools are still coming is pending. That includes an MCP
server with `codemode` or `deferred` tools that is connecting and has not
registered tools yet, and an extension namespace declared with
`registerPendingNamespace`. A script may call a tool in that namespace
before the tools are registered, in any spelling. The call waits for the
namespace, a minute at most, then runs the tool or fails: the namespace
failed, it is still connecting, or it has no such tool.

## Find tools

Scripts look up APIs with `await api(...)`. Each argument is one of:

- a namespace, in any spelling (`mcp__github`, `github`, `GitHub`): its tools'
  signatures, or the names of its tools when they would take more than about
  6,000 characters;
- a tool by name (`mcp__github__get_me`, `github.get_me`, or `get_me` for up to
  five tools of that name): its whole description and signature;
- `{ query, namespace?, limit? }`: the best matches (default 6), the first two
  as signatures and the rest one line each; within a namespace small enough to
  show whole, the namespace;
- `{ namespace }`: the namespace;
- any other string: a search for it.

`return await api("github", { query: "latest release" })` asks for several
things at once. `searchTools()`, `describeTool()`, `describeNamespace()`, and
`ALL_TOOLS` keep their previous return values.

`describeNamespace` accepts `mcp__server`, the same name with `-` and `_`
treated alike, and a namespace alias.

A lookup that names a pending namespace waits for it the same way a call
does: `api("github")`, `describeNamespace("github")`, `describeTool` of one
of its tools, and a search with `namespace` set. A search across namespaces
returns immediately and lists the namespaces still connecting.

## Calls and declarations

`describeTool` prints one line for how to call the tool and what it resolves
to, then the input properties. Integer, minimum, maximum, pattern, and default
constraints are `@` tags on the property comment.

A tool with no output schema resolves to its text and rejects on failure. A
tool that declares an output schema resolves to its value on failure too.
MCP-shaped tools (a namespace, or a name containing `mcp__`) resolve to
`{ content, structuredContent, isError }`. Without an output schema,
`structuredContent` is `unknown`.

Several `tools` and `models` calls may run at the same time via `Promise.all`.
`models.classify` and `models.generateImages` share a limit of four in-flight
calls per script. Further calls wait for a free slot. A classify call that
rejects before the provider runs does not take a slot.

## Output

The tool result lists each `text()` value and then a non-empty return value.
When that is more than one text item, every item starts with `==> text N/M <==`.
`console` calls follow in one `<console_output>` block, one call per line.
Each accepted image is a content block after the text, and the text names the
temporary file.

The script fails, and keeps the output collected so far, when `text()`,
`image()`, and `console` together pass 100000 calls, or when the text plus
base64 image data passes 16777216 characters. Catching the error does not
resume output.

While the tool is running the transcript shows `Elapsed`. The result ends with
`Took` and the same duration text as bash.

`settings.codemode.mode` is `on` or `only` (`on` when unset). `on` leaves the
other tools declared and notes that a script can call them. The codemode
description then lists tools that are not declared. `only`, when codemode
itself is enabled, declares only codemode to the model. `settings.codemode.inlineBudget`
is how many estimated tokens (characters / 4, default 3000) that description
may spend on declarations. Declarations that do not fit are omitted. `0` lists
namespace names only. Scripts find the rest with `api()` or `searchTools()`.
