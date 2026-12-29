---
title: Configuration
description: Every sdd configuration key, where it lives, and how to set up the language model and embedding providers.
---

sdd reads its settings from three YAML files and merges them. `sdd config` shows the merged result and the file each value comes from.

## Configuration files

| Layer | File | Applies to |
| --- | --- | --- |
| User-global | `~/.config/sdd/config.yaml`, or `$XDG_CONFIG_HOME/sdd/config.yaml` when that variable is set | You, in every project on this machine |
| Project | `.sdd/config.yaml` | Everyone on the project. Committed to git. |
| Local | `.sdd/config.local.yaml` | You, in this checkout only. `sdd init` adds it to `.gitignore`. |

A later row overrides an earlier one: local wins over project, project wins over user-global, and user-global wins over the built-in default. A file sets only the keys it names and inherits the rest. Maps merge entry by entry, so `llm.api_keys.openai` in the local file keeps `llm.api_keys.anthropic` from the user-global file. A list replaces the whole list below it. Command-line flags such as `--model` or `--embedding-provider` override every file for that one command.

### Which keys go where

| Keys | Belong in | Notes |
| --- | --- | --- |
| `participant`, `llm.*`, `embedding.*`, `sync.*` | User-global | Any file works. Use the local file to override a value for one project. A value in the project file applies to everyone on the project and overrides their user-global value. |
| `sessions.retention` | User-global | sdd currently ignores it in the project files. |
| `dialogue.mode` | User-global or local | Set per person. sdd ignores it in the project file. |
| `verify.*` | Project or user-global | Each key names its files under [verify](#verify). The local file may only tighten them. |
| `graph_dir`, `default_branch`, `repo_id`, `language`, `skill_scope`, `supported_agents`, `dependencies` | Project | These describe the repository. sdd ignores them in the user-global file. |
| `events` | Project | The team's choice. sdd ignores it in the local file and in the user-global file. |
| `repos` | User-global | sdd ignores it in the project files. |

:::caution[Keep API keys out of the project file]
`.sdd/config.yaml` is committed and shared. sdd reads `api_keys` from any file and does not stop you, so put keys in the user-global or the local file. `sdd config set` writes only to those two.
:::

sdd skips a key it does not know, including a key in a file where it does not belong. Every command then warns `ignoring unknown config key` and names the key and the file, and `sdd config` lists these keys at the end. A file written by a newer sdd version therefore still works with an older one.

sdd also reads past a known key whose value it does not apply: a per-person key in the project file, such as `dialogue.mode`, or a value outside a setting's fixed set, such as `verify.mode light`. Every command then warns `ignoring config setting` with the key, the file and the reason, the value of the layer below applies, or the default, and `sdd config` lists these settings at the end.

## The sdd config command

| Command | What it does |
| --- | --- |
| `sdd config` | Lists every effective value with its source: `default`, `global`, `project` or `local`. Masks API keys. Add `--format json` for JSON. |
| `sdd config get <key>` | Prints one effective value without formatting, for use in scripts. |
| `sdd config get <prefix>` | Lists the values under a prefix, such as `llm`. Without an argument, lists all values. |
| `sdd config set <key> <value>` | Writes the key to the user-global file and creates the file if needed. Works outside a project. |
| `sdd config set --local <key> <value>` | Writes the key to `.sdd/config.local.yaml`. Works only inside an sdd project. |
| `sdd config unset [--local] <key>` | Removes the key from the user-global file, or with `--local` from the local file. |

- Keys are dotted paths, such as `llm.api_keys.openai`.
- `set` refuses a key that does not belong in the target file, such as `graph_dir` without `--local`.
- `set` refuses a value sdd would ignore or refuse when it reads the file: one outside a setting's fixed set, such as `dialogue.mode x`, or a `verify` value the layers do not allow together, such as a local `verify.mode` below the shared one. The refusal names the allowed values, and the file stays unchanged.
- `set` writes `8`, `0.5`, `true` and `false` as numbers and booleans, and everything else as text. Edit list values, such as `supported_agents`, in the file.
- `set` and `unset` change only the named key and keep the rest of the file, comments included.
- No command writes `.sdd/config.yaml` directly. `sdd init` creates it, `sdd repo add` and `sdd repo remove` change `dependencies`, and you edit the rest by hand and commit it.

:::note[Restart your agent after a change]
Your agent starts the sdd server, `sdd serve`, which reads the configuration once when it starts. Restart the agent after a change so the server picks it up. In Claude Code it is enough to run `/mcp` and restart the sdd server there. sdd commands in a terminal read the configuration on every run.
:::

## Keys

Durations use the units `s`, `m` and `h`, such as `90s`, `5m` or `1h30m`.

### Project

`sdd init` writes these keys to `.sdd/config.yaml`.

| Key | Default | Meaning |
| --- | --- | --- |
| `graph_dir` | `.sdd/graph` | Directory of the entry files, relative to the repository root, or an absolute path. |
| `default_branch` | The branch checked out during `sdd init` | A session that names no branch works on the branch checked out in the project directory, and on this branch when none is checked out. `sdd serve` does not start without it. |
| `repo_id` | Derived from the `origin` remote | The project's identity, such as `github.com/acme/platform`. Other graphs reference an entry here as `<repo_id>:<entry-id>`. Empty for a repository without a remote. Do not change it by hand. |
| `language` | English | Language of the entry text, as a locale code such as `en`, `de` or `de-DE`. Translated SDD vocabulary ships for `de`. |
| `skill_scope` | Asked by `sdd init` | `project` installs the skill into the repository, such as `.claude/skills/`. `user` installs it into your home directory, such as `~/.claude/skills/`. |
| `supported_agents` | `[claude]` | The agents `sdd init` installs the skill for: `claude`, `codex`, `antigravity`, or any combination. |
| `dependencies` | None | The `repo_id`s of other graphs this graph references. See [connected repositories](#connected-repositories). |

### Participant

| Key | Default | Meaning |
| --- | --- | --- |
| `participant` | None | Your name, recorded as the author of the entries you capture. `sdd init` asks for it, offers your git `user.name`, and writes it to `.sdd/config.local.yaml` unless another file already sets it. Every command warns while it is missing. |

### Dialogue

| Key | Default | Meaning |
| --- | --- | --- |
| `dialogue.mode` | `guided` | Who takes the choices an engine session would put to you. `guided`: you confirm each step. No entry asks you for a reason. A reason you give, or one the agent proposed in the draft you confirm, is written on the entry with `reason-by` naming you, and a directive's intent with `intent-by` naming you. `auto`: your agent takes each choice a procedure marks delegable and records a one-line reason with it, for a headless job too. Where a check blocks a capture, the agent may only take the one answer the step allows, revising the draft or retrying the check, and only once; it never overrides or skips a check, and sdd refuses words relayed as yours at those steps. A second block at the same step [parks the capture](/sdd/guides/working-with-coding-agents/#parked-captures). Every entry the agent writes in `auto` is marked `decided-by: agent`, and an agent alone writes only some kinds of entry ([decisions an agent takes alone](/sdd/guides/working-with-coding-agents/#decisions-an-agent-takes-alone)). A draft you confirmed in `guided` stays yours when the mode changes before the write. `assisted`: your agent takes the choices as in `auto`, and each entry's checked draft is played back to you once; your approval writes it as yours, marked `approved-by` you, its drafted reason and intent with it ([entries you approve](/sdd/guides/working-with-coding-agents/#entries-you-approve)). sdd reads the key from the user-global file and the local file `.sdd/config.local.yaml` only; in `.sdd/config.yaml` it is ignored with a warning naming the file and the key. `sdd init` asks for it, or takes `--dialogue-mode`, and writes it to the local file. Any other value is ignored with a warning and the session runs guided; a local value does so even when the user-global file sets `auto`. A session opens in the mode the config sets. Continued under an `sdd serve` that read another mode at its start, it follows that mode from its next call. |

### Language model

| Key | Default | Meaning |
| --- | --- | --- |
| `llm.provider` | `claude-cli` | `anthropic`, `openai`, `ollama` or `claude-cli`. See [language model providers](#language-model-providers). |
| `llm.model` | `claude-sonnet-4-6` | Model name as the provider spells it. sdd uses the default with any provider, so set a model whenever you change the provider. |
| `llm.api_keys.<provider>` | None | API key for a provider. Required for `anthropic` and `openai`. Optional for `ollama`, which receives it as a bearer token. |
| `llm.endpoint` | The vendor's public API | Base URL of a gateway or compatible service, for `openai` and `anthropic` only. Accepts the host, a URL ending in `/v1`, or the full URL ending in `/chat/completions` for `openai` or `/messages` for `anthropic`. |
| `llm.ollama_endpoint` | `http://localhost:11434` | Ollama server for the `ollama` provider. |
| `llm.timeout` | `2m` | Time limit for one model call. A pre-flight call past it leaves the draft unjudged, and the capture puts the timeout to you: send the call again, revise the draft, skip the check where `verify.skip` allows it, or drop the capture. The error names the setting, its value and `sdd config set llm.timeout <duration>`. |
| `llm.extract_timeout` | `1m` | Time limit for the reformat call that follows a check response that does not parse. `sdd new --preflight-extract-timeout <duration>` sets it for one command. |
| `llm.params.<name>` | None | Provider settings that sdd adds unchanged to every request body, such as `reasoning_effort` set to `low`. `claude-cli` ignores them. |
| `llm.rate_limit_rps` | See below | Maximum requests per second to `anthropic` or `openai`. Raise it on a higher account tier or for a gateway that allows more. |
| `llm.retry.max_attempts` | `5` | Attempts per call, counting the first. `1` turns retries off. |
| `llm.retry.base_delay` | `2s` | Wait before the first retry. The wait grows with each further retry. |
| `llm.retry.max_delay` | `60s` | Longest wait between two retries. |
| `llm.concurrency` | `4` | Not applied in this version. `sdd summarize --all` takes its worker count from `--concurrency`, which defaults to 4. |
| `llm.context_tokens` | None | The model's context window in tokens, which sizes the calls of the [prose verifier](#verify) only. Unset, a call holds about 100,000 characters, which fits every supported model. Set, a call fills half the window, counting 3 characters a token. |

sdd retries a call that failed with a temporary error, such as a rate limit or a dropped connection, and waits as long as the provider asks when it names a time. `claude-cli` ignores the rate limit and retry keys, since the `claude` command retries on its own.

When a checker's response does not parse, sdd makes one more call carrying the unparseable text and asking for the JSON alone, so a model that writes its conclusion into the `severity` field does not cost you the capture. A response that parses costs one call. `llm.extract_timeout` bounds the second call separately from `llm.timeout`, so a slipping endpoint cannot spend twice the configured timeout on one check. Both responses failing is an error naming both attempts.

Default rate limits:

| Provider | Model name contains | Requests per second |
| --- | --- | --- |
| `anthropic` | `opus` | 0.5 |
| `anthropic` | `haiku` | 2 |
| `anthropic` | anything else | 1 |
| `openai` | `mini` or `nano` | 2 |
| `openai` | anything else | 1 |
| `ollama`, `claude-cli` | any | no limit |

### Embedding

| Key | Default | Meaning |
| --- | --- | --- |
| `embedding.provider` | None | `openai` or `ollama`. Without a provider, search matches keywords only. |
| `embedding.model` | None | Embedding model, such as `text-embedding-3-small` or `qwen3-embedding:8b`. Required with a provider. |
| `embedding.api_keys.openai` | None | API key, required for `openai`. sdd does not fall back to `llm.api_keys.openai`. |
| `embedding.endpoint` | `https://api.openai.com` | Base URL of an OpenAI-compatible embeddings service, for `openai` only. sdd appends `/v1/embeddings`, so leave `/v1` off. |
| `embedding.ollama_endpoint` | `http://localhost:11434` | Ollama server for the `ollama` provider. Independent of `llm.ollama_endpoint`. |
| `embedding.timeout` | `2m` | Time limit for one request. |
| `embedding.batch_size` | `100` for `openai`, `64` for `ollama` | Texts sent in one request. |
| `embedding.dimensions` | The model's own size | Shorter vectors, for `openai` models that support it, such as `text-embedding-3-small`. `ollama` ignores it. |
| `embedding.rate_limit_rps` | `5` for `text-embedding-3` models, `3` for other `openai` models | Maximum requests per second to `openai`. `ollama` has no limit. |
| `embedding.query_template` | None | Template for search queries. See [query and document templates](#query-and-document-templates). |
| `embedding.document_template` | None | Template for entries when sdd indexes them. |

### Verify

The `verify` block sets how carefully a capture's draft is checked against the graph before it is written. The whole block with its defaults:

```yaml
verify:
  mode: prose            # off | grounding | prose
  skip: failure          # failure | never
  kinds: {}              # for example done: grounding
```

| Key | File | Default | Meaning |
| --- | --- | --- | --- |
| `verify.mode` | User-global, project, local (raise only) | `prose` | How carefully a capture's draft is checked. `off`: pre-flight checks the draft against the entries it references. `grounding`: the capture first reads the related entries through [`gather`](#grounding), with no check after. `prose`: grounding, then pre-flight runs over the whole reading and adds the checks for duplicates, outdated claims, clashes between entries and set-aside entries that bear on the draft. The project file wins over the user-global one, and the local file may only raise it, in the order `off`, `grounding`, `prose`. `sdd init` asks for it in a terminal while no file sets it, or takes `--verify-mode`, and writes it to `.sdd/config.yaml`. |
| `verify.kinds.<kind>` | User-global, project, local | None | The mode for drafts of one entry kind, for example `verify.kinds.done: grounding`. A named kind gets exactly its mode, stricter or looser than `verify.mode`; an unnamed kind gets `verify.mode`. A kind at `off` owes no grounding. Kinds merge one by one across the layers, and the local file may only raise each kind's mode. |
| `verify.skip` | User-global, project, local (tighten only) | `failure` | When a pre-flight answer that was cut short or ran past `llm.timeout` may be skipped. `failure`: you may skip it. `never`: the write waits until the check judged the draft. Only you skip, and never while a high finding is open. A skip writes `verification: skipped` into the entry and lowers its confidence to `low`. The local file may only tighten it toward `never`. |

A local `verify.mode`, `verify.kinds` value or `verify.skip` that would loosen what the shared files set is ignored on read with an `ignoring config setting` warning naming the key and the file, and the shared value applies; `sdd config set` refuses to write such a value. A `verify.mode`, `verify.skip` or `verify.kinds` value outside its set is ignored with an `ignoring config setting` warning, and the value of the layer below applies, or the default. `sdd config` shows the defaults.

#### Grounding

Under `grounding` and `prose`, a capture reads the graph before it drafts, through `gather`: the `gather` tool of the `sdd` server, or the `sdd gather` command.

```bash
sdd gather [entry-id...]
  --draft <text> | --draft-file <path>     # the draft, searched by meaning as it stands
  --topic <topic>...                       # the draft's topics
  --query/-q <phrase> --term/-t <term>...  # your own searches
  --subject <entry-id>                     # an existing entry stands in for the draft
  --embedding-provider, --embedding-model
```

The reading covers the graph the capture writes to; connected repositories are not searched. Its header names each read with its hit count and the live entries counted. Only live entries become candidates, each once; actors and roles never do. Entries named by ID come in full. Only a `gather` inside an engine capture grounds that capture; `sdd gather` prints the reading and credits none.

A capture under enforcement is refused until a `gather` inside it ran, and the refusal names the call that clears it. Every line the reading marked `!` must end in the draft's refs, supersedes or closes, or be set aside in its `verdicts` with a code: `topic-only`, `other-scope`, `term-clash`, `covered`, `meta` or `other`. Actor and role drafts are exempt. Entries that landed in the graph since the draft was assembled are listed before the write: you set them aside, revise the draft, or drop the capture.

`sdd new` under enforcement is refused outside an engine capture, and the error names the two ways out: the engine capture over the MCP server, or `--skip-grounding`. `--skip-grounding` writes the entry without a reading and records the bypass in it as `grounding: skipped` with `confidence: low`, which `sdd show` and `sdd export` show. A dry run and actor and role entries pass.

#### Prose verifier

Under `prose`, pre-flight judges the draft against the whole reading, with the same severity scale and the same override. Each finding names the entries it rests on. A high finding stops the write until you revise or override; the other findings come once, and the agent proceeds or revises. Each reading entry comes with a header that is never cut, then its body where the agent read it in full, else its brief. An entry the drafter was shown and left without a ref or verdict counts as implicitly dismissed, and a near-duplicate of the draft among these is a high finding. A reading too large for one call is split into the fewest calls, entries linked by refs kept together, else entries sharing a topic; every call carries the same rules and draft. An entry too large on its own is sent as whole paragraphs, code blocks and list items ranked by their overlap with the draft, in document order with headings kept and a marker where text is left out. A call holds about 100,000 characters, or half of `llm.context_tokens` when that is set. A draft whose rules and referenced entries alone exceed one call fails, naming `llm.context_tokens`.

The drafting agent picks the entry kind, so a draft whose kind is checked looser than another kind also gets a kind check: pre-flight tests whether the body answers its kind's question or that of a kind checked more strictly, and a misfit is a high finding that holds the write until the draft is relabelled or you override it.

#### Check timing

In a guided dialogue the agent plays the draft back without a check; once you confirm, the writing guide runs once on the content you approved, then pre-flight. A finding that needs a revision needs your confirm again, and a later change gets a writing check of the changed lines only. With `dialogue.mode: auto` both run before playback, and with `assisted` every check, pre-flight included, runs before the playback you approve.

#### The graph check

A graph check, one `gather` inside a capture, serves no entry in full. It serves lines, each with its marks, ID, status and first summary sentence: `!` for an entry likely bearing on the draft, which owes a reference or a verdict; `~ref` for an entry one reference from an entry the draft references; and a newer entry that refines it. With the lines comes the instruction "Open every entry you would reference and every entry that could contradict the draft. Then open those that look like bearing on the topic." `gather` with IDs alone opens entries in full, several in one call, and runs no search or listing.

A check searches with what the agent passes and with the draft itself: a search by meaning with the draft's own text, the agent's search phrase (`query`), one keyword search per term (`terms`), matched as whole words regardless of case, and the listing of every live entry under each of the draft's topics, whatever the size of the graph. No model call writes the searches. The capture owes a keyword search, so a check without terms leaves it owed. Each search lists up to 20 entries; a topic listing lists every live entry under the topic. A search by meaning needs an embedding model. Without one a check runs the keyword searches and the topic listings alone, states that no search by meaning ran, and the capture owes no search by meaning.

The lines come in one merged order: the entries a search found by reciprocal rank fusion over the ranks the searches gave them, as `sdd search` fuses its hybrid mode, then the entries only a topic listing found by their similarity to the draft. On a tie an entry one reference hop from an entry the draft references comes first. Entries of kind `done` stand last. The first five lines carry the mark. After them come at most 100 lines in doubt, then at most 300 listed as lower ranks, and a last line counts the rest. The entries the draft already references or answers are counted, without their IDs.

An entry that lands while a capture drafts is listed by sdd at the next report to `assemble`, as the lines of a check with its marks, and counts as read: no report is refused because it was not listed. A landed line marked `!` owes its answer like any other. A change that gives the draft a fundamentally different shape needs a new graph check, as each check states.

### Events

sdd keeps project events in an event store under `.sdd/events/`, one folder per channel.

Every write adds a file `<time>-<random>.jsonl` and never changes one, so files from two clones merge in git without conflicts. sdd merges a channel's small files into a larger one as they pile up. Each line holds one event as a JSON object: `id`, `type`, `time`, `writer`, `subject` (`uri`, `entries` or both) and the payload, as `payload` when it is JSON, else base64 in `payload_base64`. The folder names the channel. A file whose last line has no newline, or with a line that is no complete event, fails every read with an error naming the file, and no merge drops it. A field sdd does not know is ignored, and a merge keeps its line as written, so the lines a newer sdd writes in a `git` channel still read in an older one.

| Key | File | Default | Meaning |
| --- | --- | --- | --- |
| `events.channels.<name>.share` | Project | `local` | `local` keeps the channel on this machine, with a `.gitignore` in its folder. `git` commits it with the graph in the next sdd commit. |

| Command | What it does |
| --- | --- |
| `sdd events compact` | Merges each channel's files into one, holding every event once. |
| `sdd events export [--channel <name>]...` | Writes the events as JSON Lines ordered by time, every channel unless `--channel` names some. |
| `sdd events import <file\|->` | Validates every line first, then appends the events the store does not hold yet. It refuses a field it does not know, since it would drop it. |

### Sync and sessions

| Key | Default | Meaning |
| --- | --- | --- |
| `sync.cooldown` | `15m` | Every sdd command except `sdd init` runs `git fetch` in the background at most once per this interval, and reports when your branch is behind or ahead of its upstream. An invalid value counts as `15m`. |
| `sessions.retention` | `14d` | When `sdd serve` starts, it deletes the logs of sessions that ended longer ago than this. Accepts days, such as `14d`, or a duration, such as `336h`. Set it in the user-global file. An invalid value stops `sdd serve` from starting. |

### Connected repositories

| Key | File | Default | Meaning |
| --- | --- | --- | --- |
| `dependencies` | Project | None | The `repo_id`s of the graphs this graph references. `sdd repo add` adds one and commits the change. `sdd repo remove` removes one. |
| `repos` | User-global | None | How this machine reaches each connected repository, as a list of `repo_id` and `clone_url` pairs. `sdd repo add` writes it. |

```yaml
# ~/.config/sdd/config.yaml
repos:
  - repo_id: github.com/acme/platform
    clone_url: git@github.com:acme/platform.git
```

sdd keeps a clone of each connected repository under `~/.cache/sdd/<repo_id>`. A read that needs it pulls the clone at most once every 15 minutes. This interval is fixed.

## Language model providers

sdd calls the language model three times when it records an entry:

- The writing check reads the draft and points out unclear text.
- The pre-flight check compares the entry with the graph.
- The summary step writes the entry's one-line summary.

:::caution[The model must support structured output]
The writing check and the pre-flight check ask the model for a fixed response format, a JSON schema the provider must enforce. sdd sends the schema through each provider's structured output feature and never falls back to reading free text, so a provider or model without structured output fails the checks. Ollama Cloud ignores the schema and does not work. The summary is plain text and works with any model.
:::

| Provider | Sends requests to | Schema sent as | API key |
| --- | --- | --- | --- |
| `anthropic` | The Anthropic Messages API, or `llm.endpoint` | `output_config.format` | `llm.api_keys.anthropic` |
| `openai` | OpenAI chat completions, or any compatible service at `llm.endpoint` | `response_format` of type `json_schema`, strict | `llm.api_keys.openai` |
| `ollama` | The Ollama server at `llm.ollama_endpoint` | The `format` field | Optional |
| `claude-cli` | The local `claude` command, run as `claude -p` | `--json-schema` | None, uses your Claude Code login |

A gateway or compatible service must honor the schema field in the third column for the checks to work.

### Anthropic

```bash
sdd config set llm.provider anthropic
sdd config set llm.model claude-sonnet-4-6
sdd config set llm.api_keys.anthropic <your-api-key>
```

```yaml
llm:
  provider: anthropic
  model: claude-sonnet-4-6
  api_keys:
    anthropic: <your-api-key>
```

### OpenAI

```bash
sdd config set llm.provider openai
sdd config set llm.model gpt-5-mini
sdd config set llm.api_keys.openai <your-api-key>
```

```yaml
llm:
  provider: openai
  model: gpt-5-mini
  api_keys:
    openai: <your-api-key>
```

### Opper and other OpenAI-compatible services

With `llm.endpoint` set, the `openai` provider sends its requests to any service that implements the OpenAI chat completions protocol. [Opper](https://opper.ai) is a gateway that serves hosted open-weight models this way. The SDD evals run this model through this route:

```bash
sdd config set llm.provider openai
sdd config set llm.endpoint https://api.opper.ai/v3/compat/chat/completions
sdd config set llm.model greenpt/glm-5.3-flash
sdd config set llm.api_keys.openai <your-opper-key>
```

```yaml
llm:
  provider: openai
  endpoint: https://api.opper.ai/v3/compat/chat/completions
  model: greenpt/glm-5.3-flash
  api_keys:
    openai: <your-opper-key>
```

The Opper key goes under `openai` because the provider is `openai`. The default limit of 1 request per second assumes OpenAI's lowest account tier. Raise `llm.rate_limit_rps` if the service allows more.

### Ollama

Runs models on your machine. The Ollama server must be running when sdd starts, or sdd stops with `provider unreachable`.

```bash
sdd config set llm.provider ollama
sdd config set llm.model gemma4:26b
```

```yaml
llm:
  provider: ollama
  model: gemma4:26b
  ollama_endpoint: http://localhost:11434
```

Ollama cuts a prompt longer than its context size without an error, so sdd sets `num_ctx` on every call, sized from that call's prompt at 3 characters a token plus 8192 tokens for the answer and rounded up to a power of two, at least 16384: Ollama reloads the model whenever `num_ctx` changes, so calls of similar size share one value. `llm.context_tokens` does not change it.

Ollama Cloud does not work, because it ignores the response schema.

### Claude Code CLI

`claude-cli` is the fallback when no provider is set. It runs every call through `claude -p` with your Claude Code login, so it needs no API key, only the `claude` command on your `PATH`. Each call starts a new Claude Code process, which is slow, and checks can hit the 2 minute limit. If they do, raise `llm.timeout` or set up another provider.

```bash
sdd config set llm.provider claude-cli
sdd config set llm.model claude-sonnet-4-6
```

```yaml
llm:
  provider: claude-cli
  model: claude-sonnet-4-6
```

## Embedding providers

An embedding model turns each entry into a vector, so search finds entries by meaning. Without one, search matches keywords. `sdd info` shows `Search: vector,text` with an embedding provider and `Search: text` without.

Set the embedding provider in the user-global file. A search across connected repositories embeds every repository, the current one included, with the user-global embedding settings, so all results share one vector space.

### OpenAI

```bash
sdd config set embedding.provider openai
sdd config set embedding.model text-embedding-3-small
sdd config set embedding.api_keys.openai <your-api-key>
```

```yaml
embedding:
  provider: openai
  model: text-embedding-3-small
  api_keys:
    openai: <your-api-key>
```

`embedding.api_keys.openai` is separate from `llm.api_keys.openai`. Set it even when the language model uses the same key.

### OpenAI-compatible services

For another service that implements `POST /v1/embeddings`, set `embedding.endpoint` to its base URL without `/v1`. The `openai` provider always sends `embedding.api_keys.openai`, so for a service without authentication, set any value.

```bash
sdd config set embedding.provider openai
sdd config set embedding.endpoint http://localhost:8000
sdd config set embedding.model <model>
sdd config set embedding.api_keys.openai <key>
```

```yaml
embedding:
  provider: openai
  endpoint: http://localhost:8000
  model: <model>
  api_keys:
    openai: <key>
```

### Ollama

```bash
sdd config set embedding.provider ollama
sdd config set embedding.model qwen3-embedding:8b
```

```yaml
embedding:
  provider: ollama
  model: qwen3-embedding:8b
  ollama_endpoint: http://localhost:11434
  query_template: |-
    Instruct: Given a query phrase, retrieve related entries from a knowledge graph
    Query:{text}
```

The next section explains `query_template`.

### Query and document templates

Some embedding models expect an instruction or a prefix before the text. A template wraps the text, and `{text}` stands for it.

- `embedding.query_template` applies to search queries.
- `embedding.document_template` applies to entries when sdd indexes them.

Qwen3 embedding models expect an instruction on queries only, so set `query_template` as in the Ollama example above and leave `document_template` empty. Models with a prefix on both sides, such as E5 with `query: ` and `passage: ` or Nomic with `search_query: ` and `search_document: `, need both templates. OpenAI models need none.

A changed `query_template` applies to the next search. A changed `document_template`, provider, model or `dimensions` starts a new, empty index, which sdd fills on the next search or with `sdd index`.

### The search index

- `sdd index` embeds every entry the index does not hold yet. Run it once after you set up an embedding provider, or when you join a project with existing entries, so the first search does not have to wait.
- Every search by meaning, in the terminal or through your agent, first embeds the entries the index lacks, so new entries need no extra step.
- `sdd index --force` embeds every entry again.
- `sdd index --repo <repo_id>` or `sdd index --all-repos` also builds the indexes of connected repositories.

The index lives in `~/.cache/sdd/index/`, or `$XDG_CACHE_HOME/sdd/index/` when that variable is set, with one directory per project and embedding setup. A project's directory is named after its `repo_id`, or after a hash of the repository path when it has none.

The index only grows. It keeps every embedded version of every entry, so sdd versions that share it do not remove each other's work. `sdd index gc` lists the stored versions by group, `sdd index gc --drop <group>` deletes one group, and `--drop stale` deletes every version this checkout does not search.

## Environment variables

| Variable | Default | Effect |
| --- | --- | --- |
| `XDG_CONFIG_HOME` | `~/.config` | The user-global file is `$XDG_CONFIG_HOME/sdd/config.yaml`. |
| `XDG_CACHE_HOME` | `~/.cache` | Search indexes and clones of connected repositories live under `$XDG_CACHE_HOME/sdd`. |
| `XDG_STATE_HOME` | `~/.local/state` | Session logs live under `$XDG_STATE_HOME/sdd`. Must be an absolute path. |
| `SDD_SERVE_TOKEN` | None | The bearer token `sdd serve --transport http` requires on every request. Same as `--auth-token`. |
