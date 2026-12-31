# Models

Specify a model as `provider/id` or `id`, optionally with `:<thinking>`:

```bash
pigo --model anthropic/claude-sonnet-4-5:high
pigo --thinking medium
pigo --models "claude-*,gpt-4o"
pigo --list-models
```

A `provider/id` pattern selects that one model. A bare name is a substring match, and `*` is a glob.

A model may set optional `rank` and `label`. Unset `rank` is 0. Lower rank sorts first, and the scale is shared across providers. `label` is a short source note such as `preset`. `--model` still matches an exact id first; a fuzzy pattern then keeps the lowest rank among similar candidates, then prefers an alias and the greatest id. `--list-models` keeps its `provider/id` and api columns, matches `label` in a query, and sorts by provider, rank, and id. `/model` and `/scoped-models` show `label` next to the id, match it in search, and add a small penalty per rank so a clearly better text match still wins.

Thinking levels: `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`.
Per-level token budgets: `settings.thinkingBudgets`. Per-model defaults:
`settings.modelThinkingLevels`.

A new session starts on the first model that matches `--models` or
`settings.enabledModels`. Ctrl+P / Shift+Ctrl+P cycle that list.
`/scoped-models` edits it. `/model` opens the selector. `/llama` manages a
llama.cpp router. Continuing or resuming a session keeps that session's model.

## Catalog

Built-in providers include `anthropic`, `openai`, `opencode`, `google`,
`amazon-bedrock`, `llama.cpp`, `radius`, plus catalog providers such as
`openrouter`, `xai`, `github-copilot`, `deepseek`, `groq`, `mistral`,
`google-vertex`, `azure`, Cloudflare, MiniMax, Moonshot, Z.AI,
and others. `pigo --list-models` is the live list. The Azure id is `azure`
(wire API `azure-openai-responses`, except `azure/deepseek-v4-pro`, which uses
Chat Completions). pigo does not rename an old `azure-openai-responses` id.
Change it by hand in `auth.json`, in `models.json`, and in `settings.json`
(`defaultProvider`, `enabledModels`, and `modelThinkingLevels`). A resumed
session that still names the old provider falls back to another model, and
its prompt cache is not reused. See [providers.md](providers.md).

The offline list is a snapshot of [models.dev](https://models.dev) `api.json`
(MIT, Copyright 2025 models.dev), embedded in the binary. Refresh it from the
repo root before a release:

```bash
go run ./internal/models/cataloggen
```

CI checks the committed snapshot: it parses, each matched provider is non-empty,
and that provider's default model has a non-zero context window and max token
cap. Price, input types, and effort `thinkingLevelMap` values are copied when
models.dev has them. Image-generation and classifier models from that snapshot
are left out. `compat` is not filled from this snapshot, except the four
Qwen Token Plan providers, which store `thinkingFormat`, store, reasoning
effort, and `thinking_budget` from models.dev reasoning options. Refresh
only those four catalogs with `go run ./internal/models/cataloggen -qwen`.

Remote refresh asks for `types=chat,image,classifier`. A row with no `type` is
a chat model. `image` and `classifier` are stored and omitted from
`--list-models` and `/model`. Any other `type` is skipped, and the rest of the
refresh still applies. The same provider and id can exist once per type.
`openai/gpt-6-luna` is both a chat model and an `openai-decisions` classifier.
A llama.cpp model whose `output_modalities` are only `decisions` is registered
as a `typesafe-system-one` classifier and is not a chat model. A model that
also lists `text` stays a chat model and gains the same System One classifier.
Every other selectable llama.cpp model gains a `llama-cpp-classify` row, which
reads next-token label probabilities from the server root (`/tokenize`,
`/apply-template`, `/completion`) and does not report token usage.

llama.cpp chat models take thinking support from the router `/props` of each
loaded or sleeping model. If `chat_template_caps.reasoning_effort_levels`
lists effort values, `/thinking` offers exactly those levels and the request
sends `enable_thinking` plus `reasoning_effort` in `chat_template_kwargs`.
A chosen level also turns thinking on when the server default is off. A
template that only reads `enable_thinking` offers `off` and `medium`. A model
with no template information is treated as non-reasoning. Unloaded models keep
the thinking support found while they last ran.

Built-in classifiers besides GPT-6 Luna are TypeSafe `jev-latest`, OpenRouter
`typesafe/jev-1.13` and `~typesafe/jev-latest`, Cloudflare Workers AI
`typesafe/jev`, `@cf/cloudflare/clef`, and `@cf/cloudflare/clef-flash`, Vercel
`typesafe-ai/jev`, and OpenCode Zen `jev-1.13` and `jev-1.13-free`. They use
System One. Cloudflare posts to the account `/ai/run` endpoint.

OpenRouter reasoning levels are a second snapshot,
`internal/models/openrouter_reasoning.json`, taken from
`https://openrouter.ai/api/v1/models`. At load, that metadata replaces the
models.dev effort map for matching OpenRouter models and sets
`compat.thinkingFormat` to `openrouter`. Mandatory reasoning sets `off` to
null so a request does not send `reasoning.effort: "none"`. Refresh it with
`go run ./internal/models/cataloggen -openrouter-reasoning`. `cataloggen`
without that flag refreshes the chat, reasoning, and image snapshots.

OpenRouter image models are a third snapshot,
`internal/models/openrouter_images.json`, taken from
`https://openrouter.ai/api/v1/models?output_modalities=image`. A model whose
endpoints include `/api/v1/images` and not `/api/v1/chat/completions` uses
`openrouter-images` (`POST /images`). Every other image model uses
`openrouter-chat-images` (`POST /chat/completions`). `:batch` ids are left
out. Refresh it with
`go run ./internal/models/cataloggen -openrouter-images`.

`openrouter-images` used to mean the chat-completions image API. A
`models.json` image model that still has `"api": "openrouter-images"` for a
chat-completions model must be changed by hand to
`"api": "openrouter-chat-images"`. pigo does not rewrite `models.json`. A
saved `models-store.json` list that still has `openrouter-images` and no
`openrouter-chat-images` is migrated on load.

`llama.cpp` and `radius` are not in the snapshot. `kimi-coding` and
`openai-codex` keep a single local placeholder. `ant-ling` loads the
models.dev `bailing` list. Ling 3.x thinking is off or high, sent as
`thinking.type`. A `models.json` `compat.thinkingFormat` of `ant-ling`
still means `deepseek`.
`kimi-coding` uses Chat Completions at `https://api.kimi.com/coding/v1`. A
`models.json` `baseUrl` override must include `/v1`. Resumed sessions from the
previous Anthropic shape do not reuse the prompt cache. See
[providers.md](providers.md).

Remote overlays still win: `PIGO_CATALOG_BASE_URL` (empty by default) and
`pigo update --models` (cache `models-store.json`).

With an OpenRouter key (`OPENROUTER_API_KEY`, a stored api key, `--api-key`,
or OpenRouter OAuth), startup requests `GET {baseUrl}/models/user` and keeps
the chat models that key can use. Context length, max output, and price come
from that response. A missing or zero limit keeps the snapshot value. A
negative price counts as zero. The list is cached in `models-store.json`
under `openrouter-user` and reused offline while the key is still configured.
No key leaves the public snapshot in place, including when an older cache is
still on disk. A `models.json` `baseUrl` for `openrouter` is the host for
that request. `401`, `403`, and `404` leave the snapshot and the cache
unchanged.

`radius` ships a public model list, so `radius/balanced` and the other public
ids can be selected before a gateway responds. The public list also includes
classifier and image models. Those rows stay out of `--list-models` and
`/model`; `models.getModelOfType` and the classify / image calls select them.
Classifier calls use `POST {baseUrl}/decision`. Image calls use
`POST {baseUrl}/image`. `RADIUS_GATEWAY` /
`PIGO_RADIUS_GATEWAY` has no default host. When one of those is set and
`GET /v1/config` succeeds, the gateway snapshot replaces the public list:
ids the gateway omits are not selectable. The snapshot includes `models`,
`decision`, and `images`. It is cached in `models-store.json`. A later failed
fetch keeps that snapshot. The public list is used only when no gateway
snapshot has ever succeeded. With no gateway and no cached `radius` entry,
the public list itself is written there.

A `models.json` provider with `"oauth": "radius"` and `baseUrl` is a separate
gateway. It does not inherit the public list, and `baseUrl` is required:

```json
{ "providers": { "radius-dev": { "name": "Radius (dev)", "baseUrl": "http://127.0.0.1:8788", "oauth": "radius" } } }
```

## User overlay

`~/.pigo/agent/models.json`. Set `$schema` to
`https://raw.githubusercontent.com/Lowpower/pigo/main/docs/schemas/models.schema.json`
for editor completion. The key is ignored at runtime and is not rewritten
when the file is loaded.

```json
{
  "providers": {
    "local": {
      "baseUrl": "http://127.0.0.1:8080/v1",
      "api": "openai-completions",
      "apiKey": "sk-local",
      "models": [{ "id": "my-model", "contextWindow": 32768 }]
    }
  }
}
```

`headers` on a provider are sent on every request for that provider, including chat, image, and classifier calls, and including models not listed under `models`. `headers` on a model replace that model's header map. A non-empty model header overrides the provider header of the same name, ignoring letter case. An empty value does not remove a header. On a Codex request, `originator` and `User-Agent` stay at pigo's defaults when both layers omit them. `apiKey` and these header values accept a literal, `$NAME`, `${NAME}`, or a leading `!command`. The command runs when the request is sent and its output is not cached. A builtin provider uses `apiKey` when `auth.json` has no credential for that id, before the provider's environment variables. A missing variable or a failed command does not fall through to those variables. An empty `api_key` entry in `auth.json` is not a credential. Headers registered by an extension sit above this file: extension provider headers win over provider `headers`, and extension model headers win over `models[]` and `modelOverrides`. Extension values use the same rules and are resolved when the request is sent.

```json
{
  "providers": {
    "openai-codex": {
      "headers": { "originator": "my-agent", "User-Agent": "my-agent/1.0" },
      "models": [{ "id": "gpt-6.1-sol", "headers": { "originator": "my-agent-model" } }]
    }
  }
}
```

A model may declare prompt-cache lifetimes in seconds. Built-in Anthropic models use `short` 300 and `long` 3600. Other built-ins are unannotated. Cache warming runs only when the active retention tier has a lifetime.

```json
{ "id": "my-model", "promptCache": { "short": 300, "long": 3600 } }
```

`inputLimits.images.resize` sets how new images are scaled before they enter the session. It applies to user attachments, images returned by `read`, and image blocks in other tool results. Overlaying an existing model merges these fields and leaves the rest of the model in place. Omitted width and height fall back to 2000. `maxBytes` is the base64 payload cap and is enforced only when set. `jpegQuality` is used when the image is encoded as JPEG (default 80).

Images already in history are not rewritten when you switch models. With no `resize` object, `images.autoResize` still scales the longest edge to 2000px. Turning `images.autoResize` off skips resizing even when a profile is present.

```json
{
  "id": "vision-model",
  "inputLimits": {
    "images": {
      "resize": { "maxWidth": 1568, "maxHeight": 1568, "maxBytes": 524288, "jpegQuality": 75 }
    }
  }
}
```

Unknown provider ids are registered, including API-key auth. `apiKey` in
`models.json` works for those ids and for builtin providers. The same id in
`auth.json` still wins. Either one is enough for `--list-models` and requests.
Overlaying a custom gateway onto a builtin id such as `openai` still merges
catalogs; prefer a distinct provider id. See [providers.md](providers.md).

## modelOverrides

`modelOverrides` patches a chat model that already exists on that provider. It does not add a model, and an unknown id is ignored. Image and classifier rows with the same id stay unchanged. This is not `compaction.modelOverrides` in settings, which only sets compaction token budgets.

The patch is applied after `models` entries. `/model`, `--list-models`, the context window, cost, and cache warming all read the patched model.

- `name`, `reasoning`, `input`, `contextWindow`, `maxTokens`, `rank`, and `label` replace the current value. A missing field stays. `input: []` clears the input list. `0` is kept for `contextWindow`, `maxTokens`, and `rank`. An empty `label` clears the note.
- `thinkingLevelMap`, `promptCache`, and `samplingParams` merge per key. A thinking level set to `null` clears that level.
- `cost` replaces only the prices you set. `tiers`, when present, replaces the whole tier list.
- `inputLimits` and `samplingParamsByThinkingLevel` merge with the current model.
- `compat` merges per field. `openRouterRouting`, `vercelGatewayRouting`, `chatTemplateKwargs`, and `chatTemplateArgs` merge one level deeper.
- `headers` sit under headers from a `models` entry and are sent on the request. The `models` value wins for the same name, ignoring letter case. An empty value does not remove a header. Values use the same `$NAME`, `${NAME}`, and `!command` rules as provider headers. `id`, `api`, `baseUrl`, and `type` are not override fields.

```json
{
  "providers": {
    "anthropic": {
      "modelOverrides": {
        "claude-sonnet-4-5": {
          "contextWindow": 200000,
          "cost": { "cacheRead": 0.3 },
          "promptCache": { "short": 300 }
        }
      }
    }
  }
}
```

## samplingParams

`samplingParams` is a free-form object of OpenAI-compatible request fields.
Chat Completions and Responses (including Azure Responses) copy it onto the
request body. Unknown keys are sent as-is. `0`, `false`, and `null` are kept.
`{}` is the same as omitting the field.

User and remote overlays merge per key. A later overlay wins on keys it sets
and leaves the other keys in place. Per-request `samplingParams` then override
the merged model values. Fields the request already set, such as `max_tokens`
or `max_output_tokens`, stay as the caller set them.

Other APIs ignore the field. Compaction, branch summaries, cache warming,
and an extension `stream: true` handler receive the same resolved object.
An extension sees it on `stream_start` as `options.samplingParams`.

```json
{ "id": "local", "samplingParams": { "temperature": 0.7, "top_k": 0, "min_p": 0.05 } }
```

## compat

Per-model `compat` on a catalog entry:

- `supportsStrictMode`: Chat Completions sends `strict: true` only when this is
  `true` and the tool asked for constrained sampling. Unknown providers leave
  it off. `cerebras` never sends `strict`.
- `allowedFallbackModels`: Anthropic server-side fallbacks (`provider`, `model`,
  `cost`). A non-empty list is sent as `fallbacks`. An empty list omits the
  field. Overlaying an existing model replaces these two fields and keeps the
  rest of `compat`.
