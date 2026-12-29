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
| `llm_prefilter.*` | User-global | Any file works, as for `llm.*`. |
| `verify.*` | Project or user-global | Each key names its files under [verify](#verify). The local file may only tighten `verify.mode`, `verify.kinds` and `verify.skip`, and wins for the keys that describe the machine. |
| `graph_dir`, `default_branch`, `repo_id`, `language`, `skill_scope`, `supported_agents`, `dependencies` | Project | These describe the repository. sdd ignores them in the user-global file. |
| `events`, `recheck` | Project | The team's choice. sdd ignores them in the local file and in the user-global file. |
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
| `dialogue.mode` | `guided` | Who takes the choices an engine session would put to you. `guided`: you confirm each step. No entry asks you for a reason. A reason you give, or one the agent proposed in the draft you confirm, is written on the entry with `reason-by` naming you, and a directive's intent with `intent-by` naming you. `auto`: your agent takes each choice a procedure marks delegable and records a one-line reason with it, for a headless job too. Where a check blocks a capture, the agent may only take the one answer the step allows, revising the draft or retrying the check, and only once; it never overrides, settles or skips a check, and sdd refuses words relayed as yours at those steps. A second block at the same step [parks the capture](/sdd/guides/working-with-coding-agents/#parked-captures). Every entry the agent writes in `auto` is marked `decided-by: agent`, and an agent alone writes only some kinds of entry ([decisions an agent takes alone](/sdd/guides/working-with-coding-agents/#decisions-an-agent-takes-alone)). A draft you confirmed in `guided` stays yours when the mode changes before the write. `assisted`: your agent takes the choices as in `auto`, and each entry's checked draft is played back to you once; your approval writes it as yours, marked `approved-by` you, its drafted reason and intent with it ([entries you approve](/sdd/guides/working-with-coding-agents/#entries-you-approve)). sdd reads the key from the user-global file and the local file `.sdd/config.local.yaml` only; in `.sdd/config.yaml` it is ignored with a warning naming the file and the key. `sdd init` asks for it, or takes `--dialogue-mode`, and writes it to the local file. Any other value is ignored with a warning and the session runs guided; a local value does so even when the user-global file sets `auto`. A session opens in the mode the config sets. Continued under an `sdd serve` that read another mode at its start, it follows that mode from its next call. |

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
  mode: prose            # off | grounding | prose | deep
  skip: failure          # weighed | failure | never
  depth:
    down: 2
    up: 1
  prefilter_from: 30
  prefilter: true
  auto_calibrate: true
  ranking_timeout: 45s
  judge_timeout: 1m
  judge_minimum: 50
  runner: subagent       # subagent | claude | driver
  driver:                # never in .sdd/config.yaml
    command: ""
    args: []
  claude:
    model: sonnet
    effort: medium       # low | medium | high | xhigh | max
  round_timeout: 10m
  idle_timeout: 10m
  kinds: {}              # for example directive: deep
```

| Key | File | Default | Meaning |
| --- | --- | --- | --- |
| `verify.mode` | User-global, project, local (raise only) | `prose` | How carefully a capture's draft is checked. `off`: pre-flight checks the draft against the entries it references. `grounding`: the capture first reads the related entries through [`gather`](#grounding), with no check after. `prose`: grounding, then pre-flight runs over the whole reading and adds the checks for duplicates, outdated claims, clashes between entries and set-aside entries that bear on the draft. `deep`: grounding, then a [verifier agent](#deep-verifier) judges in place of pre-flight's model. `deep` needs Claude Code: under `deep`, or with a kind set to `deep` in `verify.kinds`, a session from Codex fails to start or resume and names the setting, as does a Codex capture into a connected repository whose own config checks it `deep`. The project file wins over the user-global one, and the local file may only raise it, in the order `off`, `grounding`, `prose`, `deep`. `sdd init` asks for it in a terminal while no file sets it, or takes `--verify-mode`, and writes it to `.sdd/config.yaml`. |
| `verify.kinds.<kind>` | User-global, project, local | None | The mode for drafts of one entry kind, for example `verify.kinds.done: grounding`. A named kind gets exactly its mode, stricter or looser than `verify.mode`; an unnamed kind gets `verify.mode`. While no kind is named, `done`, `actor`, `role`, `focus`, `annotation`, `insight`, `question`, `activity` and `procedure` are checked at most at `prose`. A kind at `off` owes no grounding. Kinds merge one by one across the layers, and the local file may only raise each kind's mode. |
| `verify.skip` | User-global, project, local (tighten only) | `failure` | When a check may be skipped: the deep exchange, or a pre-flight answer that was cut short or ran past `llm.timeout`. `weighed`: also after you weighed the skip; sdd recommends a run for a draft naming a checkout path, a URL or a commit, for a directive, plan or contract above the operational layer, for a supersede or close, and while pre-flight has medium findings open. `failure`: only after a verifier failure, or for an unjudged pre-flight answer. `never`: the write waits until the check judged the draft. Only you skip, and never while a high finding is open. A skip writes `verification: skipped` into the entry and lowers its confidence: to `low` after a failure or an unjudged answer, and at most `medium` for a weighed skip. The local file may only tighten it toward `never`. |
| `verify.depth.down`, `verify.depth.up` | User-global, project, local | `2`, `1` | How far down and up a candidate's chain of refs the reading takes in candidates. |
| `verify.prefilter_from` | User-global, project, local | `30` | How many candidates a graph check must hold before it sends them to the ranking judge. A check with fewer sends none: the agent judges its lines itself, and the first five carry the mark. |
| `verify.prefilter` | User-global, project, local | `true` | Rates the relevance of each listed entry before the reading judges it, and sets aside the ones the [hiding rules](#proof-before-hiding) hide: below the calibrated threshold or the [far floor](#the-far-floor). The [ranking judge](#relevance-prefilter) rates them, and the `deep` verifier's reading ranks with the same judge and threshold: see [Ranking the deep reading](#ranking-the-deep-reading). |
| `verify.auto_calibrate` | User-global, project, local | `true` | Lets `sdd serve` calibrate the ranking judge in the background: it scores the labelled pairs the judge has not scored until the judge holds the top recall stage, then replays past entries until the [hiding rules](#proof-before-hiding) hold their proofs and scans written entries. This spends model calls. `false` leaves calibration to `sdd grounding update`. See [Background calibration](#background-calibration). |
| `verify.ranking_timeout` | User-global, project, local | `45s` | How long the `deep` verifier's reading waits for its ranking judge, as a duration such as `45s`, counted from the start of the ranking pass. Past it the entries the judge left unscored rank by similarity to the draft. See [Ranking the deep reading](#ranking-the-deep-reading). |
| `verify.judge_timeout` | User-global, project, local | `1m` | How long a capture's graph check (`gather`) waits for its ranking judge, as a duration such as `1m`. `0` waits until the judge is done; a value above `0` and under `30s` reads as `30s`. See [The graph check](#the-graph-check). |
| `verify.judge_minimum` | User-global, project, local | `50` | How many of a graph check's candidates the ranking judge scores before the check goes on without it, a count of 1 or more. A list shorter than it is judged whole. See [The graph check](#the-graph-check). |
| `verify.runner` | User-global, project, local | `subagent` | What runs the deep verifier. See [runners and rounds](#runners-and-rounds). Under `deep`, `sdd init` asks for it while no file sets it, or takes `--verify-runner`, and writes it to the local file; it offers `claude` only where `supported_agents` names it and `driver` only where a file sets `verify.driver.command`. The setting describes the machine, so the local file wins. |
| `verify.driver.command`, `verify.driver.args` | User-global, local | None | The command the `driver` runner runs each round. sdd refuses it in `.sdd/config.yaml`, since it would run on every contributor's machine. |
| `verify.claude.model`, `verify.claude.effort` | User-global, project, local | `sonnet`, `medium` | The model and effort of the deep verifier: the `claude` runner passes them to `--model` and `--effort`, and a `subagent` dispatch names them when the MCP client is Claude Code. The values pass as written. The local file wins. |
| `verify.round_timeout` | User-global, project, local | `10m` | How long one round of a verifier sdd launched may run, counted from its launch or from the end of the round before it, whichever is later. Past it the round fails, and the capture puts the failure to you. The local file wins. |
| `verify.idle_timeout` | User-global, project, local | `10m` | How long a capture waiting on its verifier lets the verifier's session go without a call. Past it sdd ends the verifier's session, and the capture puts the failure to you, naming the bound. The local file wins. |

A local `verify.mode`, `verify.kinds` value or `verify.skip` that would loosen what the shared files set, or a `verify.driver` in `.sdd/config.yaml`, is ignored on read with an `ignoring config setting` warning naming the key and the file, and the shared value applies; `sdd config set` refuses to write such a value. A `verify.mode`, `verify.skip`, `verify.runner`, `verify.claude.effort` or `verify.kinds` value outside its set, a `verify.round_timeout`, `verify.idle_timeout` or `verify.ranking_timeout` that is no positive duration, a `verify.judge_timeout` that is no duration of `0` or more, or a `verify.judge_minimum` below 1, is ignored with an `ignoring config setting` warning, and the value of the layer below applies, or the default. `sdd config` shows the defaults.

#### Grounding

Under `grounding`, `prose` and `deep`, a capture reads the graph before it drafts, through `gather`: the `gather` tool of the `sdd` server, or the `sdd gather` command.

```bash
sdd gather [entry-id...]
  --draft <text> | --draft-file <path>     # the draft, searched by meaning as it stands
  --kind <kind> --topic <topic>...         # the draft's kind and topics
  --query/-q <phrase> --term/-t <term>...  # your own searches
  --wait                                   # judge until the minimum holds, without a time limit
  --subject <entry-id>                     # an existing entry stands in for the draft
  --embedding-provider, --embedding-model
```

The reading covers the graph the capture writes to; connected repositories are not searched. Its header names each read with its hit count, the live entries counted and the prefilter's status: `off`, `ok`, `partial` or `failed`. Only live entries become candidates, each once; actors and roles never do. Entries named by ID come in full, at most 12. Only a `gather` inside an engine capture grounds that capture; `sdd gather` prints the reading and credits none.

A capture under enforcement is refused until a `gather` inside it ran, and the refusal names the call that clears it. Every line the reading marked `!` must end in the draft's refs, supersedes or closes, or be set aside in its `verdicts` with a code: `topic-only`, `other-scope`, `term-clash`, `covered`, `meta` or `other`. Actor and role drafts are exempt. Entries that landed in the graph since the draft was assembled are listed before the write: you set them aside, revise the draft, or drop the capture. A draft can also report a `strain` between two entries the reading listed, `contradicts`, `duplicates` or `outdates`, which opens a [recheck](#recheck) item; while it is open, a draft citing one side of it is refused, and a draft citing neither or both passes.

`sdd new` under enforcement is refused outside an engine capture, and the error names the two ways out: the engine capture over the MCP server, or `--skip-grounding`. `--skip-grounding` writes the entry without a reading and records the bypass in it as `grounding: skipped` with `confidence: low`, which `sdd show` and `sdd export` show. A dry run and actor and role entries pass.

#### Prose verifier

Under `prose`, pre-flight judges the draft against the whole reading, with the same severity scale and the same override. Each finding names the entries it rests on. A high finding stops the write until you revise or override; the other findings come once, and the agent proceeds or revises. Each reading entry comes with a header that is never cut, then its body where the agent read it in full, else its brief. A reading too large for one call is split into the fewest calls, entries linked by refs kept together, else entries sharing a topic; every call carries the same rules and draft. An entry too large on its own is sent as whole paragraphs, code blocks and list items ranked by their overlap with the draft, in document order with headings kept and a marker where text is left out. A call holds about 100,000 characters, or half of `llm.context_tokens` when that is set. A draft whose rules and referenced entries alone exceed one call fails, naming `llm.context_tokens` and `verify.mode: deep`.

The drafting agent picks the entry kind, so a draft whose kind is checked looser than another kind also gets a kind check: pre-flight tests whether the body answers its kind's question or that of a kind checked more strictly, and a misfit is a high finding that holds the write until the draft is relabelled or you override it.

#### Deep verifier

`deep` runs grounding and pre-flight's mechanical checks, then a tool-using verifier agent in place of pre-flight's model. The verifier, in a child session, reads the draft, the rules pre-flight's model would have applied and the grounding reading, checks claims against the code and its history, and exchanges findings with the drafting agent for at most 3 rounds. Before a finding reaches the drafting agent, sdd checks what it cites: a passage it quotes must be in the draft, a cited file in the checkout and holding any quote given from it, a commit in the repository and an entry in the graph; a URL is checked for its form only, never fetched. Refused findings go back to the verifier for one repair; refused again, they end the exchange as a verifier failure. The drafting agent accepts or contests each finding with a reason, and the verifier holds, concedes, revises or drops each contested one.

How the reading places its entries is described under [Ranking the deep reading](#ranking-the-deep-reading).

sdd turns the findings into edits of the draft and shows them as a diff, each hunk labelled by its finding; findings the agents settle are applied, and findings left open go to you. Accepting the diff has sdd write it into the draft. The diff comes with every entry its refs, closes or supersedes name that the drafting agent has not read in full, each in full: sdd writes a ref only to an entry the drafting agent read in full, and the verifier's own reading does not count for it. An edit of yours after a verdict that changes only text the exchange's edits wrote or its findings quote counts as settled: neither the verifier nor the writing guide judges it again. Any other draft changed after a verdict goes to the same verifier as a revision, the changed passages and the entries read since, which it judges against the reading it holds, again for at most 3 rounds. A verifier sdd runs headless takes a revision the same way: its next round resumes the session its last round reported. A fresh verifier reads everything again only once the earlier one ended, after 3 revisions, or when a headless round reported no session to resume, and its dispatch says which. Findings the verifier left without a change are played back to you before the write.

A capture is written only under a deep verdict for its exact draft. A skipped exchange hands the draft to pre-flight's model before the write; where that answer is cut short or runs past `llm.timeout`, you may skip it too, and the entry is written at `low`.

#### Runners and rounds

| Runner | What runs the verifier |
| --- | --- |
| `subagent` | The drafting agent's harness runs a fresh-context subagent, the `sdd_delegate` subagent `sdd init` installs. Where the harness has no subagent tool, sdd falls back to `claude` where `supported_agents` names it and its CLI is on `PATH`, and otherwise refuses, naming `verify.runner`. |
| `claude` | sdd runs `claude -p` headless in the project checkout, read-only: files, the web, `git log`, `git show`, `git diff` and `git blame`, and sdd as its only MCP server. Each later round resumes the same session. |
| `driver` | sdd runs `verify.driver.command` with `verify.driver.args` each round. |

sdd runs each `claude` and `driver` round in a detached `sdd` process of its own, bounded by `verify.round_timeout`. The call that launches it returns at once, the round keeps running when the `sdd serve` that launched it exits, and the capture's next call, through any server, picks the findings up. A round starts once the round before it recorded its outcome. A round is a verifier failure when it fails, ends before its verifier delivered, ends its process without recording an outcome, runs past its timeout, or has no running process a minute after its launch. The capture puts the failure to you, naming the cause and the round's log file. Each round writes its output to `$XDG_STATE_HOME/sdd/rounds/<repository>/<verifier session>-round-<n>.log`, by default under `~/.local/state`. Abandoning the capture or ending the verifier's session stops a running round with the agent CLI it started.

A `driver` command reads one JSON request on stdin each round, `{"round": 1, "session": "<child session>", "instance": "<child instance>", "prompt": "<round prompt>", "driver_state": "<last round's state>"}`, starts or continues its agent with the prompt, and prints `{"driver_state": "<state for the next round>"}` as its last line once the round ends. The agent reports through the child session's `next` calls, never through the driver. A nonzero exit or a missing `driver_state` line fails the round. The driver runs in the round's process group: when the round's process ended without an outcome while the driver still runs, sdd stops the driver with that group.

#### Check timing

In a guided dialogue the agent plays the draft back without a check; once you confirm, the writing guide runs once on the content you approved, then the verifier. A finding that needs a revision needs your confirm again, and a later change gets a writing check of the changed lines only. With `dialogue.mode: auto` both run before playback, and with `assisted` every check, pre-flight included, runs before the playback you approve.

#### The graph check

A graph check, one `gather` inside a capture, serves no entry in full. It serves lines, each with its marks, ID, status and first summary sentence: `!` for an entry likely bearing on the draft, which owes a verdict or, once opened, a reference; the judge's score, such as `.87`, or `?` where no judge scored it; `~ref` for an entry one reference from an entry the draft references; and a newer entry that refines it. With the lines comes the instruction "Open every entry you would reference and every entry that could contradict the draft. Then open those that look like bearing on the topic." `gather` with IDs alone opens entries in full, several in one call, and runs no search, listing or judge call. A judge with thresholds marks every score at or above its relevant threshold and sets aside every score below its set-aside threshold. A judge without them marks its five best scores at 0.5 or above. A check the agent judges itself, because the judge failed, is off, fell short of `verify.judge_minimum`, or was not called for fewer than 30 candidates, marks its first five unscored lines. Every marked line is shown. Of the entries in doubt, at most 100 are lines, then at most 300 are listed as lower ranks, and a last line counts the rest; a judge whose ranking recall is weak doubles the 100 to 200. Unscored entries stand in the merged order described below. Entries set aside are counted per reason, without their IDs. The `deep` verifier's reading places its lines the same way ([Ranking the deep reading](#ranking-the-deep-reading)). An entry of the lower ranks is not shown: it gets a state only when the draft references it, a verdict dismisses it, or `gather` with its ID opens it.

A capture's graph check, the `gather` call naming the capture, searches with what the agent passes and with the draft itself: a search by meaning with the draft's own text, the agent's search phrase (`query`), one keyword search per term (`terms`), matched as whole words regardless of case, and the listing of every live entry under each of the draft's topics, whatever the size of the graph. No model call writes the searches. The capture owes a keyword search, so a check without terms leaves it owed. Each search lists up to 20 entries; a topic listing lists every live entry under the topic. A search by meaning needs an embedding model. Without one a check runs the keyword searches and the topic listings alone, states that no search by meaning ran, and the capture owes no search by meaning.

The ranking judge scores the candidates in one merged order: the entries a search found by reciprocal rank fusion over the ranks the searches gave them, as `sdd search` fuses its hybrid mode, then the entries only a topic listing found by their similarity to the draft. On a tie an entry one reference hop from an entry the draft references comes first and an entry of kind `done` last. A `done` entry the judge scored ranks by its score like any other, last only among equal scores or without one; the `deep` verifier's reading ranks it the same way. Links between candidates and the dates of entries change no score and no rank. A line to judge names a newer entry that refines its entry, and never which search found it.

The judge has `verify.judge_timeout` to score the list. At that limit a check stops once the judge has scored `verify.judge_minimum` candidates, or the whole list where it is shorter. Short of that by at most 10, it keeps judging until the minimum holds or one further limit passes. Short by more, or still short after that, the check serves the lines with a section that says how many of how many were judged and why: the judge failed, with its error; background calibration is scoring with the judge, with how many of its pairs; the judge holds no recall stage, or a lower one than its unscored labelled pairs would give, where `sdd grounding update` calibrates it (pairs whose entry the judge cannot read, such as one without a summary for a chat judge, count toward no stage); or the judge answers, but too slowly for the list within the limit. The agent then puts the choice to the person: wait, calling `gather` again with the same searches and `wait` (`--wait` on the command line), which has the judge score without a limit until the minimum holds, or go on and judge the lines itself. In an autonomous dialogue the check waits one further limit in place of that choice, and the agent judges from the lines when the judge is still short. The session log and the server log record every shortfall; the written entry does not.

A judgement stays with the capture when the draft changes: a later check, and the `deep` verifier's reading, send the judge only the candidates that hold none and the low judgements due a second look, and the judge scores them against the draft as it stands. A judgement that places its entry as likely bearing is never judged again on its own. A low one, given against an earlier draft, is judged again when the check's merged order ranks its entry among the first 20, when the draft gains a topic the entry stands under or a reference one reference step from it, or when the draft moved: fewer than 15 of the 20 entries nearest to the draft as first judged are among the 20 nearest to it now. The draft it then moved to counts as judged from there on. Without an embedding model the last rule does not run. `rejudge` on `gather` has the judge score every candidate of that check again. Each check states that a change which gives the draft a fundamentally different shape needs a new graph check.

An entry that lands while a capture drafts is listed by sdd at the next report to `assemble`, as the lines of a check with the judge's marks, and counts as read: no report is refused because it was not listed. A landed line marked `!` owes its answer like any other.

#### The far floor

Every scoring call of a gather also rates three entries far from the draft. An entry is far when it is live, is no candidate of the gather, none the draft answers and none the binary ships, shares no topic and no topic area (the first component of a topic path) with the draft, and lies more than two reference hops (refs, supersedes or closes, in either direction) from every entry the draft references. sdd picks the three by a hash of the draft and the entry ID, so every gather of one draft picks alike, and puts them among the call's lines in the form of every other line, at positions drawn the same way. The three far scores of a call set its line in one of two forms: the careful form, the lowest of them, and the median form, their median. A candidate the judge rates no higher than the line of its own call is set aside, in a group of its own in the gather's result, with and without a calibrated threshold. The floor takes the median form only at the full [step](#proof-before-hiding), which a replay proof gives it, and the careful form below it. The careful form rests on no label and no proof, so it sets aside from the first gather on a machine and for any judge: on five graphs, with a Haiku judge and the production prompt, neither form hid any of 179 needed entries, the careful form set aside 24 to 40% of about 65 candidates and the median form 38 to 47%.

Two kinds of candidate never fall below the floor, whatever their score: one within two reference hops of an entry the draft references, and one that two or more of the gather's reads found. A gather has no floor when fewer than three entries are far from the draft, when the draft has neither a topic nor a reference, or when a call of the judge holds no more than three entries. The far entries take three of the entries a call holds, and a call sent again in halves carries them in every half. Their scores are not kept.

A floor verdict stays with the capture: a later gather of the same draft scores no candidate again that it holds a score for, and keeps each one where its first verdict put it. A held verdict gives way only to what the floor never overrides: a candidate the draft has since referenced a neighbour of, or a second read has found, returns to the lines, and once misses have taken the floor down to compute-only its held verdicts set nothing aside.

#### Proof before hiding

The threshold and the far floor are the hiding rules: each sets a graph check's candidates aside by score, and no set-aside returns among its lines. A rule hides only as far as its step allows, one of three per judge:

- Full: the replay proof's bound is at or above 0.98, which 189 needed entries with none hidden give. The threshold sets aside below its cut, the far floor in its median form.
- Narrowed: the bound is at or above 0.90, which 35 needed entries with none hidden give. The threshold sets aside only below half its cut. The far floor holds this step from the first check without a proof, in its careful form.
- Compute-only: the rule computes what it would set aside and sets nothing aside. The threshold holds this step without a proof. The gather's prefilter line names what a rule at this step would have set aside.

The proof comes from past entries replayed in the background on the ranking judge of a command without a client. A replayed entry plays the draft: its text without every sentence that names an entry it references, against the entries with earlier IDs. Its candidates are those a semantic search of that text and the listings of its topics find, at most 764, scored with the far entries in every call; its references are not given to the far floor, since they are the answers the replay checks. A needed entry is one the replayed entry refs, closes or supersedes. The proof is the Wilson lower bound (95%) of the share of needed entries the rule did not hide. It names the judge, the revision of the judge's prompt, the graph's size and the counts. It expires when the prompt changes, or once the graph has grown by a quarter since; a threshold whose proof expired sets nothing aside, and a far floor falls back to its careful form, until fresh replays prove it again. Replayed entries are spread over topic areas and months. About 53 replays give a full proof.

A rule goes one step down on misses from three captures since its latest replay, and only a fresh replay lifts it again. A miss is a needed entry a rule hid in a capture's check, recorded by one of four detectors:

- Rescue: the written entry references an entry a rule hid in its own check.
- Verifier: a finding of the `deep` verifier rests on an entry the drafting agent's check hid.
- Person: the person's own words relayed during the capture, at playback among them, name an entry its check hid, by full or short ID.
- Scan after writing: in the background, the judge reads the written entry and the 20 entries each rule hid closest to its line and flags those that duplicate or contradict it, a question other than the ranking's. A hidden entry without a summary is left out of the scan's call, as of the ranking's. About one judge call per written entry.

Each replay also hides one of its needed entries on purpose and has the scan read it among the entries hidden closest to the line, so `sdd grounding status` shows beside each count of misses the share of planted misses the scan caught: without it, no misses could not be told from a scan that sees nothing. The status also shows the margins of the references the captures wrote above the threshold's cut, and how many lie below it or within 0.05 above. A growing share close above the cut warns that it sits too high; it moves no rule.

The proof records live in machine state beside the relevance ledger, in a `proofs` folder, and are not shared through the repository.

#### Background calibration

While `verify.auto_calibrate` is on, `sdd serve` calibrates the ranking judge of a command without a client in the background, from a minute after it starts: on first use, after a judge change, or once captures add labelled pairs the judge has not scored. On a ledger without labels it first labels the graph's own references, as `sdd grounding update` does. It then scores the labelled pairs the judge has not scored, the referencing entries with the most referenced pairs first. Each request holds one entry's referenced pairs and a sample of its other labelled pairs, up to 60, since a chat judge scores an entry against the others in its call. It scores at once until the judge holds the next stage, then stops; each further request waits until no tool call has reached the server for a minute, stage by stage, up to the top stage. It never blocks a capture: while a graph check's judge scores, it sends no new request. Only one server per repository on a machine scores at a time. The log names the start, each stage reached and each failure; a referencing entry whose request failed is left until the next server. This spends model calls: up to one request per referencing entry until the top stage holds.

With no labelled pair left to score, the server runs the scan after writing on each capture whose check hid entries, then replays past entries while either [hiding rule](#proof-before-hiding) lacks a full proof, eight entries a round. Each of their judge calls waits until no tool call has reached the server for a minute, so none runs beside a live check. A replay needs the semantic search, so a server without an embedding model replays nothing. In the measurement behind the far floor a replayed entry cost 0.5 to 0.65 cents with a Haiku judge.

When the server quits, every scoring request in flight is cancelled. Each request's scores are stored as soon as it returns, so the next server resumes with the pairs still unscored and pays for none twice. `sdd grounding update` stores its scores the same way.

#### Ranking the deep reading

The `deep` verifier's first reading serves in full only the draft's declared targets: its refs and the entries it supersedes, closes or approves. Every other entry the capture's checks listed or the drafter read, and every entry that closes or supersedes a target or that a target closes or supersedes, is a line placed as a [graph check](#the-graph-check) places its lines, under the same marks and limits, `~ref` marking an entry one reference from a target. A line names what the drafter did with its entry: `drafter: read`, `drafter: dismissed, <code>`, `drafter: shown, left unanswered`, or on a marked line `not read by the drafter`. An entry the drafter dismissed is always a marked or doubtful line, never a lower rank or a count; the verifier opens it by ID to audit the dismissal. An entry the drafter was shown and left without a ref or verdict counts as implicitly dismissed, in the `prose` reading too, and a near-duplicate of the draft among these is a high finding. sdd marks for the verifier every entry that closes or supersedes a target, every entry a target closes or supersedes, and every entry the ranking places as likely bearing, each line naming why; the drafter's findings list states which of them the verifier opened.

The reading ranks with the [ranking judge](#relevance-prefilter) gather's prefilter used for the same capture, while `verify.prefilter` is on. Scores the gather already holds for the draft are reused, so no pair is scored twice. The [far floor](#the-far-floor) and the [steps of the hiding rules](#proof-before-hiding) are gather's alone: the deep reading's ranking calls carry no far entries, an entry the floor set aside ranks in the deep reading by its score, and the reading sets aside every score below the judge's set-aside threshold at its full cut. Of the entries it sets aside, 3%, at least one, come back drawn blind: unscored lines among the lines in doubt, picked and placed by a hash of the reading. Each entry a finding rests on counts as referenced by the written entry. An entry the verifier opened from those the reading set aside, with no finding resting on it, is counted apart, with no effect on any rule.

Ranking starts as soon as the capture's draft and reading stand together, when `assemble` passes or `gather` runs after the draft, and runs while the playback and pre-flight do. The reading waits for it at most `verify.ranking_timeout` from its start; a call whose answer breaks or runs out its time is sent again in halves within it. Entries the judge left unscored, by then or because there is no judge, rank by their similarity to the draft in the local search index, the most similar first, then in listed order; without an embedder they keep listed order. Where the judge scored none of them, the verifier judges the reading as an agent judges a graph check it judges itself: the first five unscored lines are marked. The reading's header names its ranking source: the judge, similarity, listed order, or mixed, with the count of each.

What a ranking pass scored is kept on disk beside the session's staged attachments and goes with them: a later reading of the same draft, and an `sdd serve` started anew, rank with those scores and send no scored entry to the judge again. A verifier round ranks its reading once: the entries one pass left unscored go to the judge again with the next round, not within the same one.

When sdd builds the verifier's reading it runs the capture's searches again against the final draft: the search by meaning with its text, every search phrase and keyword term the capture's checks passed, and the listing of each of its topics. Their merged order places the candidates, joined by the entries these searches find; one no search found stands by its similarity to the draft. The reading's header names how many entries the judge, the searches and similarity placed.

#### Relevance prefilter

The ranking judge rates how much each candidate bears on the draft, from `verify.prefilter_from` candidates on, for the graph check and the `deep` verifier's reading alike. It runs on a chat model the `llm_prefilter` block sets, with the keys of [`llm`](#language-model) that apply to a judge: `provider`, `model`, `endpoint`, `ollama_endpoint`, `api_keys`, `timeout`, `params`, `concurrency`, `rate_limit_rps` and `retry`. The judge scores up to 100 entries a call, each listed as one line, its type, kind and summary, with entry IDs stripped; the answer holds one score per entry:

```yaml
llm_prefilter:
  provider: openai
  model: gpt-5-mini
  timeout: 45s
  concurrency: 8
```

| Key | Default | Meaning |
| --- | --- | --- |
| `llm_prefilter.provider`, `llm_prefilter.model`, `llm_prefilter.endpoint`, `llm_prefilter.ollama_endpoint`, `llm_prefilter.api_keys.<provider>` | The `llm` value | The judge's model and connection. Each value the block sets wins over the `llm` one. |
| `llm_prefilter.timeout` | `45s` | Time limit for one scoring call. Inside a graph check or a ranking pass a call of more than one entry gets at most half the time the pass has left, so one that runs out its time leaves room for its halves. |
| `llm_prefilter.concurrency` | `8` | Judge calls in flight across every reading; each call rates a batch of up to 100 entries. |

An entry without a summary goes into no call: it stays unscored, a line to judge that is never set aside, and is never one of a call's far entries. In a gather with a [far floor](#the-far-floor) three of a call's entries are its far ones. A call whose answer breaks, lacks a score or runs out its time is sent again in halves, down to one entry a call beside the far ones, and sdd remembers the half per model in `~/.local/state/sdd/relevance/chat-batch-sizes.json`, so the next run starts there. A call answered at the remembered size doubles that size at once, up to 100, so a failure that passed does not keep the calls small; a size that breaks again is halved again. No doubling reaches the size of a call that broke within the last hour, which sdd remembers per model in `chat-batch-failures.json` beside it, so a model that always breaks above some size pays for a failed call there once an hour, not every second pass. A remembered size below 10 does not outlast the process that halved down to it, because calls that small take a pass longer than its time limit: the next sdd command, and a server at its start and after each config change, starts at 100 again and replaces the size in the file once one of its calls breaks.

Two dedicated judges rate a whole batch of candidates in one call over their own protocol. `llm_prefilter.provider` picks them: `systemone`, Jev over the System One protocol, or `cohere`, Cohere rerank. The block then takes nothing from `llm`; it needs its own key under `llm_prefilter.api_keys.<provider>`:

```yaml
llm_prefilter:
  provider: systemone
  api_keys:
    systemone: <your-opper-key>
```

| Provider | Default `endpoint` | Default `model` | Direction | One call |
| --- | --- | --- | --- | --- |
| `systemone` | `https://api.opper.ai/v3/compat/v1/systemone` | `jev-1.14.0` | Both: one score answers the pair either way | Up to 281 candidates and 30,476 tokens of draft and candidates; each question comes on top |
| `cohere` | `https://api.opper.ai/v3/rerank` | `aws/cohere/rerank-v3.5` | Draft to candidate only | Up to 1,000 candidates, each within 4,096 tokens beside the draft and the instruction that leads the query |

`endpoint` and `model` point the judge at another host speaking the same protocol; `endpoint` must be an absolute http or https URL. `timeout` and `rate_limit_rps` apply as for a chat judge; `params`, `concurrency`, `ollama_endpoint` and `retry` belong to chat providers, and a dedicated judge refuses them. Only `llm_prefilter.provider` names a dedicated judge: `llm.provider` set to one is refused. The judge's identity is `<provider>:<model>`, calibrated on its own: a new judge stays uncalibrated until `sdd grounding update` scores the labelled pairs. It reads no prompt, so it has no prompt revision, and it answers no question, so no [scan after writing](#proof-before-hiding) runs with it. A candidate that does not fit beside the draft in Cohere's window goes to judge uncut. A judge that answers 429 is called once more after the delay its `Retry-After` asks for, in seconds or as a date, plus up to a quarter more at random so calls refused together come back apart, where that wait fits in `timeout`. `llm.provider` set to a dedicated judge is refused by `sdd config set` too. Whole entry texts go to the judge's vendor. A missing key fails the prefilter's build, `sdd serve` included, naming the key; `sdd config set` refuses a provider outside the list.

Without an `llm_prefilter` block the judge depends on the client. A session whose MCP client is a Claude host ranks with Haiku 5.5 (`claude-haiku-5-5`) through the claude CLI. Any other client ranks on the `llm` provider and model. A command without a client, such as `sdd grounding status` or `sdd grounding update`, takes the Claude host's judge when it finds `claude` on `PATH`, else the `llm` provider. Any `llm_prefilter` value replaces both: the configured judge ranks, whatever the client, each value it sets winning over the `llm` block's. A judge is named `chat:<model>`, and calibration keys its labels on that name.

`sdd grounding status` shows the ranking judge's calibration:

```
labels:  2,412 pairs scored by people's choices
         14 referenced · 1,280 dismissed implicitly (11 later flipped to bearing) · 0 set aside with a code
judge:   chat:claude-haiku-5-5 (default on a Claude host; `llm_prefilter` would replace it)
         2,412 pairs unscored · no recall stage yet (bound 0.00) · stage 0.90 needs ~35 more referenced pairs · no threshold yet
auto:    on (verify.auto_calibrate): `sdd serve` scores unscored labelled pairs until the top stage holds, then replays past entries and scans written ones in the background
         uncalibrated: run `sdd grounding update`
hiding:  rules hide only on a replay proof for judge chat:claude-haiku-5-5, prompt revision 1c0e9a52, on 1,840 live entries
         threshold: compute-only · no proof yet
           hid 0 in 12 checks, would have hidden 310 at full · misses: 0 rescue, 0 verifier, 0 person, 0 scan (no planted miss yet)
         far-floor: narrowed · no proof yet; careful form from the first check
           hid 240 in 12 checks, would have hidden 395 at full · misses: 0 rescue, 0 verifier, 0 person, 0 scan (no planted miss yet)
         margins: of 31 references, 0 scored below the cut and 2 within 0.05 above it; a warning only, it moves no rule
```

`labels` counts the labelled pairs whatever judge scored them; `judge` and `hiding` read the judge a command without a client ranks with (see [relevance prefilter](#relevance-prefilter)). The unscored pairs leave out those whose entry the judge cannot read, such as one without a summary for a chat judge, since no update scores them. `auto` says whether a server calibrates that judge in the background, and while one does, since when, how many pairs it scored or that it replays past entries and scans written ones, the stage the judge holds and whether it waits for the server to idle. `hiding` shows the [hiding rules](#proof-before-hiding): each rule's step and the proof it rests on, what it hid in the captures' checks and what it would have hidden at its full step, its misses by detector beside the rate at which the scan caught planted misses, and the margins of references above the threshold's cut. `--verbose` shows that judge's full calibration: the label weights, the labels by kind and source, the recall stage and the next one, the thresholds, ranking recall, drift steps, how many hidden entries the verifier opened, and how the pairs scoring at or above the relevant threshold were answered, per reason code, over the live labels alone, then the same `hiding` lines. Labels come from live captures or are replayed from the graph's references, as `sdd grounding update` seeds them. Calibration counts both sources; `sdd grounding status --exclude-replay` shows it over the live labels alone.

A judge's thresholds rest on recall stages: the Wilson lower bound (95%) of its weighted recall over the referenced labels at 0.90, 0.95 or 0.98. A judge that misses no reference holds them from 35, 73 and 189 referenced pairs it scored. The highest stage the judge holds sets its set-aside threshold, at the highest score that keeps the recall bound at that stage; below 0.90 the judge has no threshold, so only the [far floor](#the-far-floor) sets aside and no threshold marks a line. In a capture's reading the thresholds rest on the live labels and on the past entries [replayed as whole checks](#proof-before-hiding): each replayed entry's references are positive labels and its other candidates negative ones of weight 0.25, the weight of an implicit dismissal, since no reader said they do not bear. The references the graph seeds (`sdd grounding update`) do not count there, as a seeding request holds no line that does not bear, unlike a live check. Once the live labels alone hold a stage, the lower of two thresholds sets aside, the one over every label or the one over the live labels: a replayed reference is easier to find than an entry a live draft needs, so both sources together would prove more than live captures show. The relevant threshold, which marks a line `!`, is the lowest score, never below the set-aside threshold, from which the Wilson lower bound (95%) of the referenced share of the live labels and the replayed checks' reaches 0.5. Seeded labels are references only, with no dismissal beside them, so they do not count for it. While those labels reach that bound at no score, the judge marks nothing by the threshold and those entries stay lines. Where replayed labels take part in the calibration, `sdd grounding status` names the labels each threshold rests on, `(all labels)` or `(live labels)`. A lower stage rests on fewer labels, so its threshold is less sure. A threshold sets aside only as far as its [step](#proof-before-hiding) allows. `sdd grounding status` names the stage the judge holds and the referenced pairs the next one needs.

A live capture adds about two referenced labels, so a new judge would hold no stage for a long time. `sdd grounding update` seeds it from the graph itself: it labels each entry with every entry it refs, closes or supersedes, leaving out actors, roles and the entries the binary ships, as replayed references, skipping pairs already labelled, then has the ranking judge score every labelled pair it has not scored, one request per referencing entry. `--force` scores every labelled pair again, the new scores replacing the judge's old ones. Its labels count as replayed ones: `--exclude-replay` leaves them out, and `--drop-replay` takes them back. A reference makes an easier positive than an entry a capture's reading had to find, so a calibration resting on seeded labels may set aside more than one resting on live ones, until the live labels hold a stage of their own and their lower threshold takes over. While the judge holds no stage, `sdd grounding status` says so and names the command.

`sdd grounding update` scores the labelled pairs with the ranking judge of a command without a client, the one `sdd grounding status` names; no other judge sends a request. A referencing entry whose requests fail, past `llm_prefilter.timeout` for one, does not stop the run: its pairs stay unscored and the other entries are scored. Once the judge is done, the command lists each failed entry with its judge and cause and exits non-zero; running it again scores the pairs the failures left. On a terminal a progress bar named for the judge counts the pairs done, failed ones included, and how many failed.

A judge's ranking recall is the weighted share of its referenced labels it scores at 0.5 or above. Measured from 20 referenced labels on, a recall below 0.9 makes the judge weak: `sdd grounding status --verbose` warns, and the graph check and the deep reading it ranks list 200 lines in doubt instead of 100.

| Command | What it does |
| --- | --- |
| `sdd grounding status [--exclude-replay] [--verbose]` | Shows the labels, the ranking judge's calibration and the hiding rules' steps, proofs and misses. `--exclude-replay` calibrates over live labels alone. `--verbose` adds the label weights and kinds, thresholds, ranking recall, drift steps, opened hidden entries and precision per reason code. |
| `sdd grounding update [--force]` | Labels each entry with every entry it refs, closes or supersedes, then has the ranking judge score the labelled pairs it has not scored. `--force` scores every labelled pair again. |

#### Shown-entry states

Every entry a capture's reading showed, as a line or opened in full, ends the capture in one of four states: referenced (in the draft's refs, supersedes or closes), opened (served in full), dismissed explicitly (in `verdicts`), or dismissed implicitly, which sdd records at publish for every shown entry left without another state. An entry printed only as a set-aside ID, a count or a lower rank gets no state. Each state is a calibration label weighted by how much it says: referenced 1, opened 0.5, an explicit dismissal 1, an implicit one 0.25. References are positive labels; dismissals coded `topic-only`, `other-scope` or `term-clash`, opened or not, and implicit ones are negative; `other` is counted only, and `covered`, `meta` and an opened entry without a code leave calibration. Calibration and the recall bound count labels by weight, so four implicit dismissals weigh as one explicit answer. When a later entry references both an entry and a candidate that entry's capture dismissed implicitly, by refs of any kind (`refines` among them), supersedes or closes, sdd flips that dismissal to a positive label at the later entry's publish. `sdd grounding status` shows the flip rate: the implicit dismissals flipped, of all recorded.

#### Relevance ledger

The verdicts and scores behind that calibration form the relevance ledger, which stays on your machine: it lives in `~/.local/state/sdd/relevance/<repository>/`, or under `$XDG_STATE_HOME/sdd/relevance/` when that variable is set, keyed like the search index, and never in the repository. Each machine and clone builds its own. A corrupt ledger fails `gather`.

| Command | What it does |
| --- | --- |
| `sdd relevance compact [--drop-replay]` | Merges the ledger into one segment. `--drop-replay` leaves the replayed labels out, taking a seed back; a pair a live capture also labels stays. |

### Recheck

| Key | File | Default | Meaning |
| --- | --- | --- | --- |
| `recheck.responsible` | Project | None | The participants a catch-up shows the open recheck items to. Empty shows them to everyone. |

The recheck list holds the strains captures reported between two entries, and hand edits: non-merge commits that change an entry file without the `sdd:` subject prefix. The first scan sets a baseline and ignores earlier history; sdd scans after every capture write. An item heals once a later entry cites every entry of it, or once one of its entries is superseded or closed.

| Command | What it does |
| --- | --- |
| `sdd recheck scan` | Records every hand edit committed since the baseline. |
| `sdd recheck list` | Shows the open items with a healing suggestion, or `No open recheck items.` |

### Events

sdd keeps project events, such as the recheck items, in an event store under `.sdd/events/`, one folder per channel.

Every write adds a file `<time>-<random>.jsonl` and never changes one, so files from two clones merge in git without conflicts. sdd merges a channel's small files into a larger one as they pile up. Each line holds one event as a JSON object: `id`, `type`, `time`, `writer`, `subject` (`uri`, `entries` or both) and the payload, as `payload` when it is JSON, else base64 in `payload_base64`. The folder names the channel. A file whose last line has no newline, or with a line that is no complete event, fails every read with an error naming the file, and no merge drops it. A field sdd does not know is ignored, and a merge keeps its line as written, so the lines a newer sdd writes in a `git` channel still read in an older one.

| Key | File | Default | Meaning |
| --- | --- | --- | --- |
| `events.channels.<name>.share` | Project | `local` | `local` keeps the channel on this machine, with a `.gitignore` in its folder. `git` commits it with the graph in the next sdd commit. |

| Command | What it does |
| --- | --- |
| `sdd events compact` | Merges each channel's files into one, holding every event once. Healed recheck items are dropped. |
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

Under [grounding](#grounding), the ranking judge runs on the `llm_prefilter` model, or on Haiku 5.5 through the claude CLI in a Claude host.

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
| `XDG_STATE_HOME` | `~/.local/state` | Session logs, the relevance ledger and the logs of verifier rounds live under `$XDG_STATE_HOME/sdd`. Must be an absolute path. |
| `SDD_SERVE_TOKEN` | None | The bearer token `sdd serve --transport http` requires on every request. Same as `--auth-token`. |
