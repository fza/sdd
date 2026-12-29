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
| Local | `.sdd/config.local.yaml` | You, in this checkout only. `sdd init` lists it in `.sdd/.gitignore`. |

A later row overrides an earlier one: local wins over project, project wins over user-global, and user-global wins over the built-in default. A file sets only the keys it names and inherits the rest. Maps merge entry by entry, so `llm.api_keys.openai` in the local file keeps `llm.api_keys.anthropic` from the user-global file. A list replaces the whole list below it. Command-line flags such as `--model` or `--embedding-provider` override every file for that one command.

### Which keys go where

| Keys | Belong in | Notes |
| --- | --- | --- |
| `participant`, `llm.*`, `embedding.*` | User-global | Any file works. Use the local file to override a value for one project. A value in the project file applies to everyone on the project and overrides their user-global value. |
| `sync.default.*`, `sync.hosts.*` | User-global | The [git limits](#sync-and-sessions) hold for every project on the machine. In a project file sdd ignores them with a warning naming the file and the key, and `sdd config set --local` refuses them. |
| `connected.*` | Any file | Whether you capture into connected graphs. See [connected repositories](#connected-repositories). |
| `inbound.*` | Project | Whether the graph accepts captures from other graphs. sdd reads it from the committed `.sdd/config.yaml` only, drops it from a local file, and `sdd config set` refuses it. |
| `sessions.retention` | User-global | One daily pass collects the sessions of every project on the machine. sdd ignores it in the project files with a warning, and `sdd config set --local` refuses it. |
| `dialogue.mode` | User-global or local | Set per person. sdd ignores it in the project file. |
| `llm_prefilter.*` | User-global | Any file works, as for `llm.*`. |
| `verify.*` | Project or user-global | Each key names its files under [verify](#verify). The local file may only tighten `verify.mode`, `verify.kinds` and `verify.skip`, and wins for the keys that describe the machine. |
| `cache.retention`, `index.replaced_retention` | User-global | The cache is shared by every project on the machine. sdd ignores them in the project files, and `sdd config set --local` refuses them. |
| `secrets.rules_update` | User-global | Every scan on the machine shares one rule file. sdd ignores it in the project files with a warning, and `sdd config set --local` refuses it. |
| `graph_dir`, `default_branch`, `repo_id`, `language`, `skill_scope`, `supported_agents`, `dependencies` | Project | These describe the repository. sdd ignores them in the user-global file. |
| `events`, `recheck` | Project | The team's choice. sdd ignores them in the local file and in the user-global file. |
| `repos` | User-global | sdd ignores it in the project files. |
| `contribution` | Local | sdd refuses it in `.sdd/config.yaml` and ignores it in the user-global file. |
| `hooks` | Any file | The lists of all files run together; those that came with the repository only once [allowed](#allowing-a-projects-hooks). See [hooks](#hooks). |
| `llm.debug` | User-global or local | sdd ignores it in the shared `.sdd/config.yaml`. |

:::caution[Keep API keys out of the project file]
`.sdd/config.yaml` is committed and shared. sdd reads `api_keys` from any file and does not stop you, so put keys in the user-global or the local file. `sdd config set` writes only to those two.
:::

sdd skips a key it does not know, including a key in a file where it does not belong. Every command then warns `ignoring unknown config key` and names the key and the file, and `sdd config` lists these keys at the end. A file written by a newer sdd version therefore still works with an older one.

sdd also reads past a known key whose value it does not apply: a per-person key in the project file, such as `dialogue.mode`, or a value outside a setting's fixed set, such as `verify.mode light`. Every command then warns `ignoring config setting` with the key, the file and the reason, the value of the layer below applies, or the default, and `sdd config` lists these settings at the end.

### A graph in a repository of its own

The graph can live in an sdd project of its own, beside the repository where the work happens. The work repository's history then carries only the work, and every `sdd:` commit lands in the project's repository. Point the work repository at the project with `project_dir`:

```yaml
# work repository: .sdd/config.yaml, committed
project_dir: ../app-sdd       # folder holding the project's .sdd/, relative to this repository's root: its real folder, symlinks resolved
skill_scope: project
supported_agents: [claude]
```

```yaml
# work repository: .sdd/config.local.yaml, gitignored
project_dir: /home/ada/src/app-sdd   # this machine's checkout of the project; absolute paths only here
```

```text
app/                         # only work commits
  .sdd/config.yaml           # project_dir, skill_scope, supported_agents, hooks
  .sdd/config.local.yaml     # optional: project_dir and hooks for this machine
  .claude/skills/            # sdd init installs and commits these here
  .mcp.json
  src/

app-sdd/                     # only sdd: commits
  .sdd/config.yaml           # graph_dir, repo_id, default_branch, language, dependencies, ...
  .sdd/config.local.yaml     # participant and other personal settings
  .sdd/meta.json
  .sdd/graph/
```

- The project holds every setting, the graph, `meta.json`, sessions and stats. The work repository's `.sdd/config.yaml` may set only `project_dir`, `skill_scope`, `supported_agents` and [`hooks`](#hooks), and its `.sdd/config.local.yaml` only `project_dir` and `hooks`. sdd refuses any other key there and names the file and the key.
- `project_dir` must name an initialised project that sets no `project_dir` of its own, in either of its files.
- `sdd config set --local project_dir <path>` writes the work repository's own `.sdd/config.local.yaml`. In a repository holding its own project it is refused: point a repository with `sdd init --project-dir`.
- Commands run in the work repository act on the project: captures commit there, `sdd serve` serves it, the write gate reads its `meta.json`, `sdd repo add` declares the dependency there, and `sdd sync --pull` pulls its repository.
- The work stays in the work repository: `sdd init` installs the skills and registers the MCP server there, `sdd wip start` branches it, and closure evidence comes from its history.
- A `graph_dir` leading into another repository, a repository nested in the project included, is refused. Make that graph a project of its own and point at it with `project_dir`. A `graph_dir` leading out of the project into no repository is refused too, by `sdd init` as by every later command, and so is a `project_dir` naming a folder inside the work repository, a folder containing it, a folder inside another repository rather than at its root, or a project in no repository.

`sdd init --project-dir` writes the pointer and sets up a missing project:

```bash
sdd init --project-dir ../app-sdd                  # missing project: set up there, then point here
sdd init --project-dir ../app-sdd --language de    # the new project's settings; asked on a terminal otherwise
sdd init                                           # repeat in the work repository: follows the recorded project_dir
```

- A folder outside any repository is created when missing and gets its own repository through `git init`. A folder that is a repository root, such as an empty clone, is used as is.
- An absolute `--project-dir` is recorded relative to the repository, between the real folders. One outside the repository's parent folder is refused: pass it relative, or set the absolute path as `project_dir` in `.sdd/config.local.yaml`.
- The project folder must not lie inside the work repository or inside another repository, and must not contain the work repository.
- `--graph-dir` and `--language` configure the new project. Beside an existing project they are refused: run `sdd init` with them in the project.
- Only a typed `--project-dir` sets a project up. A recorded `project_dir` naming a missing folder is refused with advice to clone the project there, so a teammate's clone never grows a second, empty graph.
- `--bump` is refused in a work repository. Run it in the project.

### A graph repository sdd clones

With `graph_repo`, the graph lives in a repository of its own on a remote, and sdd keeps the only checkout of it. You keep no checkout of the graph by hand:

```yaml
# code repository: .sdd/config.yaml, committed
graph_repo: github.com/acme/app-sdd   # repo ID: host/path, no scheme, user or .git
graph_dir: .sdd/GRAPH-ELSEWHERE.md    # guard against sdd versions without graph_repo
skill_scope: project
supported_agents: [claude]
```

```bash
sdd init --graph-repo git@github.com:acme/app-sdd.git
```

- A fresh `sdd init` in a terminal asks where the graph should live: in this repository, in a repository of its own on a remote (`graph_repo`), or in a local folder without a remote (`project_dir`). It never asks again once the answer is recorded.
- `sdd init --graph-repo <address>` derives the repo ID from the address and clones the graph repository. The repository must exist on the remote, empty or set up. sdd sets up `.sdd/` there when it is empty, and pushes. Only after the push succeeds does it commit the pointer config, the guard file, the skills and the MCP registration in the code repository.
- The clone lives under `~/.local/share/sdd/repos/<repo_id>/`, or `$XDG_DATA_HOME/sdd/repos/<repo_id>/` when that variable is set. `sdd repo path <repo_id>` prints the folder. The clone holds every commit but fetches file contents only for `.sdd/` and a `graph_dir` outside it. A connected repository with the same `repo_id` shares it.
- The clone has two remotes, `ssh` and `https`, and uses the one that last worked. When that one cannot connect or log in, sdd tries the other. A push the server refuses, such as one to a protected branch your account may not push to, is not tried over the other remote: both reach the same rule. The sync notice then names the refusal and the protocol it came over.
- The clone belongs to sdd. Before every sync round and every push, sdd restores the tracked files, removes untracked ones and drops commits it did not write, so a hand edit there is lost. The file `SDD_MANAGED__EDITS_ARE_DISCARDED.md` at the clone's root says so.
- The local layer is the code repository's `.sdd/config.local.yaml`. It may set any key, and `sdd config set --local` writes there, never into the clone.
- `graph_repo` wins over a `project_dir` beside it, and sdd ignores the `graph_dir` beside it. An sdd version without `graph_repo` reads that `graph_dir` as the graph folder and finds a file, so every capture fails with `not a directory` and writes nothing.
- A graph repository whose own config sets `graph_repo` is an error: sdd names the key and the file, and works on neither.
- A graph repository set up through `--graph-repo` or `--project-dir` gets `graph_dir: graph`. A recorded `graph_dir` is always kept.
- The clone [syncs on its own](#sync). When the upstream branch was force-pushed, the clone follows it and never force-pushes back. Entries the new upstream lacks are set aside under `.git/sdd-set-aside/` in the clone. One whose references all resolve and that passes pre-flight's mechanical checks returns on its own; for the rest, the sync notice names how to capture each again or discard it.

## The sdd config command

| Command | What it does |
| --- | --- |
| `sdd config` | Lists every effective value with its source: `default`, `global`, `project` or `local`. Masks API keys. Add `--format json` for JSON. |
| `sdd config get <key>` | Prints one effective value without formatting, for use in scripts. |
| `sdd config get <prefix>` | Lists the values under a prefix, such as `llm`. Without an argument, lists all values. |
| `sdd config set <key> <value>` | Writes the key to the user-global file and creates the file if needed. Works outside a project. |
| `sdd config set --local <key> <value>` | Writes the key to `.sdd/config.local.yaml`. Works only inside an sdd project. |
| `sdd config set [--local] --repo <repo_id> connected.write <value>` | Writes `connected.repos.<repo_id>.write`, keeping a `repo_id` with dots as one key. |
| `sdd config unset [--local] <key>` | Removes the key from the user-global file, or with `--local` from the local file. |

- Keys are dotted paths, such as `llm.api_keys.openai`.
- `set` refuses a key that does not belong in the target file, such as `graph_dir` without `--local`.
- `set` refuses an empty value, since `unset` removes a key, and a value sdd would ignore or refuse when it reads the file: one outside a setting's fixed set, such as `embedding.provider voyage`, `skill_scope machine` or `dialogue.mode x`, or a `verify` value the layers do not allow together, such as a local `verify.mode` below the shared one. The refusal names the allowed values, and the file stays unchanged.
- `set` writes `8`, `0.5`, `true` and `false` as numbers and booleans, and everything else as text. Edit list values, such as `supported_agents`, in the file.
- `set` and `unset` change only the named key and keep the rest of the file, comments included.
- `set` and `unset` run on a user-global file whose only fault is a value sdd refuses to load, such as a `secrets.rules_update` outside `daily` and `off`, so you repair it through them. A file that does not parse still fails them.
- No command writes `.sdd/config.yaml` directly. `sdd init` creates it, `sdd repo add` and `sdd repo remove` change `dependencies`, and you edit the rest by hand and commit it.

:::note[A running server follows config changes]
Your agent starts the sdd server, `sdd serve`. Before each tool call it checks the config files. After a change it answers with the new configuration and names the settings that changed; a file that fails to load refuses every call until it is fixed. This includes the `llm` settings: the next call goes to the language model they name. sdd commands in a terminal read the configuration on every run.
:::

## Keys

Durations use the units `s`, `m` and `h`, such as `90s`, `5m` or `1h30m`.

### Project

`sdd init` writes these keys to `.sdd/config.yaml`.

| Key | Default | Meaning |
| --- | --- | --- |
| `graph_dir` | `.sdd/graph`, or `graph` in a graph repository `sdd init` sets up through `--graph-repo` or `--project-dir` | Directory of the entry files, relative to the repository root, or an absolute path inside the repository. |
| `project_dir` | None | Set only in a work repository: the sdd project holding its graph. See [a graph in a repository of its own](#a-graph-in-a-repository-of-its-own). |
| `graph_repo` | None | Set only in a code repository: the `repo_id` of the repository holding its graph, which sdd clones and syncs. See [a graph repository sdd clones](#a-graph-repository-sdd-clones). |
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

### Contribution mode

For a fork whose features go upstream as pull requests: keeps each feature's entries on that feature's branch.

| Key | Default | Meaning |
| --- | --- | --- |
| `contribution` | None | An upstream ref, such as `origin/main`. Set, every graph write in this checkout is refused unless the checked-out branch is cut from the ref and is neither `default_branch` nor the ref's own branch. Covers `sdd new`, `sdd rewrite`, `sdd summarize`, `sdd wip start`, `sdd wip done` and captures through `sdd serve`. A ref that does not resolve refuses every write, so fetch it first. Set it with `sdd config set --local contribution origin/main` in the feature's worktree. `sdd info` and the session framing show `Mode: contribution (origin/main)` while it is on. |

### Dialogue

| Key | Default | Meaning |
| --- | --- | --- |
| `dialogue.mode` | `guided` | Who takes the choices an engine session would put to you. `guided`: you confirm each step. No entry asks you for a reason. A reason you give, or one the agent proposed in the draft you confirm, is written on the entry with `reason-by` naming you, and a directive's intent with `intent-by` naming you. `auto`: your agent takes each choice a procedure marks delegable and records a one-line reason with it, for a headless job too. Where a check blocks a capture, the agent may only take the one answer the step allows, revising the draft or retrying the check, and only once; it never overrides, settles or skips a check, and sdd refuses words relayed as yours at those steps. A second block at the same step [parks the capture](/sdd/guides/working-with-coding-agents/#parked-captures). Every entry the agent writes in `auto` is marked `decided-by: agent`, and an agent alone writes only some kinds of entry ([decisions an agent takes alone](/sdd/guides/working-with-coding-agents/#decisions-an-agent-takes-alone)). A draft you confirmed in `guided` stays yours when the mode changes before the write. `assisted`: your agent takes the choices as in `auto`, and each entry's checked draft is played back to you once; your approval writes it as yours, marked `approved-by` you, its drafted reason and intent with it ([entries you approve](/sdd/guides/working-with-coding-agents/#entries-you-approve)). sdd reads the key from the user-global file and the local file `.sdd/config.local.yaml` only; in `.sdd/config.yaml` it is ignored with a warning naming the file and the key. `sdd init` asks for it, or takes `--dialogue-mode`, and writes it to the local file. Any other value is ignored with a warning and the session runs guided; a local value does so even when the user-global file sets `auto`. A session opens in the mode the config sets. Continued under an `sdd serve` that read another mode at its start, it follows that mode from its next call. |

### Language model

| Key | Default | Meaning |
| --- | --- | --- |
| `llm.provider` | `claude-cli` | `anthropic`, `openai`, `ollama` or `claude-cli`. See [language model providers](#language-model-providers). |
| `llm.model` | `claude-sonnet-4-6` | Model name as the provider spells it. sdd uses the default with any provider, so set a model whenever you change the provider. |
| `llm.effort` | `medium` for `claude-cli` and `anthropic`; `low` for `openai` and `ollama` | Reasoning effort, passed as written: to `claude-cli` as `--effort`, to `anthropic` as `output_config.effort`, to `openai` as `reasoning_effort` and to `ollama` as `think`. sdd sends it only to models whose API takes it: on `anthropic` Claude Opus 4.5 and later Opus models, Sonnet 4.6 and later, Haiku 5.5 and later, and the Fable and Mythos models; on `openai` the o-series and GPT-5 and later, but not `-chat` models or `o1-mini` and `o1-preview`; on `ollama` the `gpt-oss` models, which take thinking levels. Other models run at their own default. A value for the same field in `llm.params` wins. |
| `llm.api_keys.<provider>` | None | API key for a provider. Required for `anthropic` and `openai`. Optional for `ollama`, which receives it as a bearer token. |
| `llm.endpoint` | The vendor's public API | Base URL of a gateway or compatible service, for `openai` and `anthropic` only. Accepts the host, a URL ending in `/v1`, or the full URL ending in `/chat/completions` for `openai` or `/messages` for `anthropic`. |
| `llm.ollama_endpoint` | `http://localhost:11434` | Ollama server for the `ollama` provider. |
| `llm.timeout` | `5m` for `claude-cli`, `2m` for every other provider | Time limit for one model call. `sdd new --preflight-timeout` and `sdd summarize --timeout` override it for one run. A pre-flight call past it leaves the draft unjudged, and the capture puts the timeout to you: send the call again, revise the draft, skip the check where `verify.skip` allows it, or drop the capture. The error names the setting, its value and `sdd config set llm.timeout <duration>`. |
| `llm.extract_timeout` | `1m` | Time limit for the reformat call that follows a check response that does not parse. `sdd new --preflight-extract-timeout <duration>` sets it for one command. |
| `llm.max_tokens` | `4096` | Output cap of one call to `anthropic` or `openai`. A reasoning model spends its thinking against the cap, so it needs a higher one. `0` sends no cap, except on `anthropic`, whose API requires one and gets 32000; a Claude model with a lower output limit needs an explicit cap. `ollama` uses the server's own limit. |
| `llm.params.<name>` | None | Provider settings that sdd adds unchanged to every request body, such as `reasoning_effort` set to `low`. `claude-cli` ignores them. |
| `llm.preflight.params.<name>` | None | Provider settings for the pre-flight calls alone, laid over `llm.params` key by key, such as `reasoning_effort` set to `medium` while other calls keep `high`. Unset, pre-flight takes `llm.params` as they stand. `claude-cli` ignores them. |
| `llm.structured_output` | `auto` | How the checks ask the model for JSON: `json_schema`, `json_object` or `auto`. `claude-cli` ignores it. See [structured output modes](#structured-output-modes). |
| `llm.rate_limit_rps` | See below | Maximum requests per second to `anthropic` or `openai`. Raise it on a higher account tier or for a gateway that allows more. |
| `llm.retry.max_attempts` | `5` | Attempts per call, counting the first. `1` turns retries off. |
| `llm.retry.base_delay` | `2s` | Wait before the first retry. The wait grows with each further retry. |
| `llm.retry.max_delay` | `60s` | Longest wait between two retries. |
| `llm.claude_cli.credentials` | `login` | What `claude-cli` authenticates with. `login` uses your Claude Code login: `claude -p` gets no `ANTHROPIC_*` or `CLAUDE_*` variable but the login's own and a few TLS and path ones, and no user, project or local settings file. `env` passes the environment and your settings, so `claude -p` can run on an Anthropic API key or another provider such as Bedrock or Vertex. See [Claude Code CLI](#claude-code-cli). |
| `llm.concurrency` | `4` | Not applied in this version. `sdd summarize --all` takes its worker count from `--concurrency`, which defaults to 4. |
| `llm.context_tokens` | None | The model's context window in tokens, which sizes the calls of the [prose verifier](#verify) only. Unset, a call holds about 100,000 characters, which fits every supported model. Set, a call fills half the window, counting 3 characters a token. |
| `llm.debug` | `false` | `true` writes one transcript per call into `.sdd/tmp/llm-debug/`: the purpose, provider, model, duration and tokens, both prompt parts, the response schema and the raw response. Transcripts hold graph content, so sdd ignores the key in the project file, with a warning. `sdd serve` reads it at start. |

sdd retries a call that failed with a temporary error, such as a rate limit or a dropped connection, and waits as long as the provider asks when it names a time. `claude-cli` ignores the rate limit and retry keys, since the `claude` command retries on its own.

When a checker's response does not parse, sdd makes one more call carrying the unparseable text and asking for the JSON alone, so a model that writes its conclusion into the `severity` field does not cost you the capture. A response that parses costs one call. `llm.extract_timeout` bounds the second call separately from `llm.timeout`, so a slipping endpoint cannot spend twice the configured timeout on one check. Both responses failing is an error naming both attempts. A first response that holds no analysis at all, such as a refusal or an error page, fails the check too.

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
| `embedding.endpoint` | `https://api.openai.com` | Base URL of an OpenAI-compatible embeddings service, for `openai` only. sdd appends `embedding.path`, so leave the path off. |
| `embedding.path` | `/v1/embeddings` | Request path sdd appends to `embedding.endpoint`, for `openai` only. Starts with `/` and holds no scheme or host; sdd refuses anything else. `ollama` ignores it. |
| `embedding.ollama_endpoint` | `http://localhost:11434` | Ollama server for the `ollama` provider. Independent of `llm.ollama_endpoint`. |
| `embedding.timeout` | `2m` | Time limit for one request. |
| `embedding.keep_alive` | `30m` | How long Ollama keeps the model loaded after sdd's last request, as a Go duration. A negative one, such as `-1s`, keeps it loaded; `0` unloads it at once. Ollama's own default unloads it after 5 idle minutes, so a search after a pause waits for a reload. `openai` ignores it. |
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

`deep` runs grounding and pre-flight's mechanical checks, then a tool-using verifier agent in place of pre-flight's model. The verifier, in a child session, reads the draft, the rules pre-flight's model would have applied and the grounding reading, checks claims against the code and its history, and exchanges findings with the drafting agent for at most 3 rounds. Before a finding reaches the drafting agent, sdd checks what it cites: a passage it quotes must be in the draft, a cited file in the checkout, or at the revision the source names, and holding any quote given from it, a commit in the repository and an entry in the graph; a URL is checked for its form only, never fetched. A finding about a draft claim no source can check carries no sources and no edits and quotes the claim: it asks the drafting agent for the source. Refused findings go back to the verifier for one repair; refused again, they end the exchange as a verifier failure. The drafting agent accepts or contests each finding with a reason, and the verifier holds, concedes, revises or drops each contested one.

How the reading places its entries is described under [Ranking the deep reading](#ranking-the-deep-reading).

sdd turns the findings into edits of the draft and shows them as a diff, each hunk labelled by its finding; findings the agents settle are applied, and findings left open go to you. Accepting the diff has sdd write it into the draft. The diff comes with every entry its refs, closes or supersedes name that the drafting agent has not read in full, each in full: sdd writes a ref only to an entry the drafting agent read in full, and the verifier's own reading does not count for it. An edit of yours after a verdict that changes only text the exchange's edits wrote or its findings quote counts as settled: neither the verifier nor the writing guide judges it again. Any other draft changed after a verdict goes to the same verifier as a revision, the changed passages and the entries read since, which it judges against the reading it holds, again for at most 3 rounds. A verifier sdd runs headless takes a revision the same way: its next round resumes the session its last round reported. A fresh verifier reads everything again only once the earlier one ended, after 3 revisions, or when a headless round reported no session to resume, and its dispatch says which. Findings the verifier left without a change are played back to you before the write, on that one playback round only.

A capture is written only under a deep verdict for its exact draft. A skipped exchange hands the draft to pre-flight's model before the write; where that answer is cut short or runs past `llm.timeout`, you may skip it too, and the entry is written at `low`.

#### Runners and rounds

| Runner | What runs the verifier |
| --- | --- |
| `subagent` | The drafting agent's harness runs a fresh-context subagent, the `sdd_delegate` subagent `sdd init` installs. Where the harness has no subagent tool, sdd falls back to `claude` where `supported_agents` names it and its CLI is on `PATH`, and otherwise refuses, naming `verify.runner`. |
| `claude` | sdd runs `claude -p` headless in the project checkout, read-only and without a shell: files, the web, and sdd as its only MCP server, whose `read_git` reads history. Each later round resumes the same session. |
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

Every git fetch and push sdd starts, from any sdd process on the machine, passes one gate that holds it to the git limits below. They hold per remote host and live in the user-global file only. A remote that is a local path or a `file://` URL is never limited.

| Key | Default | Meaning |
| --- | --- | --- |
| `sync.default.fetch_cooldown` | `5m` | Least time between two fetches from one remote. A value below `1m` is ignored. sdd lengthens it when the remotes on one host would otherwise exceed the hourly limit. A clone where none exists yet is not held by it, unless that clone failed itself: it then waits for the retry or the cooldown like a fetch. |
| `sync.default.push_cooldown` | `30s` | Least time between two pushes to one remote. A value below `10s` is ignored. |
| `sync.default.retries` | `2` | Retries of a fetch or push whose transport failed, within its cooldown. A refused login, a rate limit, a rejected push or a merge conflict is never retried. |
| `sync.default.concurrency` | `2` | Git network operations that run at the same time against one host. |
| `sync.default.lease_pause` | `10m` | How long a clone's [lease](#leases) holds after the last call that renewed it. A value below `1m` is ignored. |
| `sync.default.read_wait` | `15s` | How long a call waits for the sync round its lease start runs. A value below `1s` is ignored. |
| `sync.default.ssh.per_hour` | `600` | SSH operations per hour against one host. |
| `sync.default.https.per_hour` | `600` | HTTPS operations per hour against one host, with credentials. |
| `sync.default.https.per_hour_unauthenticated` | `60` | HTTPS operations per hour against one host, without credentials. |
| `sync.default.ssh.per_minute` | A tenth of `ssh.per_hour` | SSH operations per minute against one host. Once reached, every operation waits for the next minute. |
| `sync.default.https.per_minute` | A tenth of `https.per_hour` | The same for HTTPS with credentials. |
| `sync.default.https.per_minute_unauthenticated` | A tenth of `https.per_hour_unauthenticated` | The same for HTTPS without credentials. |
| `sync.hosts.<host>.<limit>` | The `sync.default` value | Any limit above for one remote host, such as `sync.hosts.github.com.https.per_hour`. |
| `sessions.retention` | `14d` | The daily `sdd cache prune` deletes the logs and staged attachments of sessions, in every project, that ended longer ago than this. Open sessions and logs sdd cannot read stay. Accepts days, such as `14d`, or a duration, such as `336h`. Set it in the user-global file. An invalid value fails the prune run. |

`sdd config set` refuses a value below its minimum; read from a file, such a value is ignored with a warning. A git limit in a project file is ignored with a warning naming the file and the key.

`sync.cooldown` no longer exists. sdd reads past it in any file without a warning, and `sdd config` does not list it. `sdd config set` refuses it: `git operations sdd starts are limited per remote host under sync.default and sync.hosts in the global config`.

#### Leases

The clones sdd keeps under `~/.local/share/sdd/repos/`, those of connected repositories and the project's own `graph_repo` clone, fetch automatically only while a lease holds. A graph inside the code repository has no lease and never syncs automatically. Every `sdd serve` on the machine shares one lease per clone. A lease starts or renews:

- for the home project's graph, on `start_session`, `start_procedure`, `resume_session` and a read naming no repository;
- for a project, on every procedure call working in it: `start_procedure`, `next`, `park` and `abandon`;
- for a repository a call names: `search` or `view` with `repos` or `all_repos`; `search`, `show`, `view`, `read_attachment` or `info` with `project`; a capture ref `<repo-id>:<entry-id>`; a capture into a dependency.

`registry` reads no repository and renews nothing. A lease ends `lease_pause` after its last renewal.

While a lease holds, the timer of `sdd serve` fetches the clone once per effective fetch cooldown, described under [git credits](#git-credits). Without a lease it fetches nothing. Commits waiting in a clone are pushed whether a lease holds or not.

When a call starts a lease and the clone's effective fetch cooldown has passed, one sync round runs at once and the call waits for it at most `read_wait`. Past that, the call reads the clone as it stands and its sync notice says the refresh still runs and when the clone last fetched; the round finishes in the background. A lease starting inside the cooldown reads the clone as it stands and fetches nothing. The CLI commands that read connected repositories, `sdd show`, `sdd view`, `sdd search`, `sdd export` and `sdd new` with a ref into one, start or renew the leases of the repositories they read the same way and print the same warning. A command ends only once its rounds have finished.

#### Git credits

sdd counts every git network operation it starts in a bucket per host: SSH, HTTPS with credentials, or HTTPS without. Automatic fetches may use 90 percent of each bucket's hourly limit; the rest is kept for pushes and for syncs you command. The clones sdd keeps under `~/.local/share/sdd/repos/` share the fetches: the fetch cooldown of each repository is at least one hour times the number of those clones in its bucket, divided by 90 percent of the bucket's hourly limit. Repositories you work in yourself and removed clones do not count. With the defaults this lengthens the cooldown from 46 clones on, or from 5 over HTTPS without login. An HTTPS repository whose login sdd does not know yet counts in both HTTPS buckets and takes the longer cooldown.

Once a clone may fetch again, each span of one cooldown that passes without a fetch earns its host and protocol one credit. The credit expires one hour after its span began. A credit lets one operation run inside its cooldown:

- The push of commits sdd just wrote, such as a capture into a connected repository right after its last push.
- A sync you command with `sdd sync`, `sdd repo sync` or the `sync_repos` tool, its fetch or its push.

A sync you command also spends its credit past the wait a failed fetch or push set, so you can check a fix at once; a failure the host answered with a rate limit still holds it. An operation a failure holds back is named that way, such as `sync: push skipped: the last push failed at 14:02, next allowed at 14:07`. The push after a capture and the rounds `sdd serve` runs keep that wait. Other reads and the rounds `sdd serve` runs on its own never spend a credit. Even with one, fetches of one repository stay at least 1 minute apart and its pushes at least 10 seconds apart, and the hourly and per-minute limits and `concurrency` still apply. Without a credit the operation waits for its cooldown.

#### Sync

How sdd syncs a graph depends on where the graph lives.

A graph inside the code repository syncs only when you ask. A capture stays a local commit, and sdd never merges into your branch unasked. `sdd sync` fetches as far as the git limits admit, then prints where the branch stands:

```text
sync: fast-forward available, 3 commits behind
sync: merge is clean, 2 remote / 1 local
sync: merge would conflict in .sdd/graph/2026/11/15-091200-d-tac-abc.md, 2 remote / 1 local
sync: local ahead by 1, consider push
sync: fetch skipped, next allowed at 14:05
```

Without an upstream, `sdd sync` fails with the status line as its error. `sdd sync --pull` merges the upstream branch, never rebases, and commits the merge as `sdd: merge <upstream>`. Every other command except `sdd init` and `sdd cache` runs the same fetch in the background and reports when your branch is behind or ahead of its upstream.

A [`graph_repo` clone](#a-graph-repository-sdd-clones) syncs on its own:

- `sdd new`, `sdd summarize`, `sdd wip start`, `sdd wip done`, `sdd lint fix`, `sdd rewrite`, `sdd init` and `sdd repo add` push their commit before they return, and so does every capture through `sdd serve`. A failed push fails the command and keeps the commit.
- A sync round fetches, merges the upstream branch and pushes what waits. A rejected push merges the upstream branch and pushes once more. The timer of `sdd serve` runs a round while the clone's [lease](#leases) holds and its fetch is due.
- `sdd sync` runs a round at once, also while sync is paused.

A round that cannot finish leaves a record for the branch. Every tool result of your agent's `sdd serve` then carries a sync notice. The first session to see it gets the steps to fix it, and `sdd info` shows the record with the same steps. A merge conflict pauses automatic sync until you merge by hand; other blocks are retried each round.

#### Merge drivers

`sdd init` routes the entry files to the merge driver `sdd git-merge entry` in `<graph_dir>/.gitattributes`, and every command that touches the graph's git writes the driver into `.git/config`. When only one side of a merge changed an entry's `title` or `summary`, that side wins. Changed on both sides, the value whose UTF-8 bytes sort first wins, so every clone gets the same result in either merge direction. The body and the other keys merge as text. When that text merge leaves a conflict and both sides carry an [`updated`](/sdd/guides/browsing-the-graph/) time that parses, the side with the later time wins: the driver writes its whole file and the merge is clean. With `updated` missing or unparseable on either side, or the same time on both, the conflict stays. Without the driver in `.git/config`, or without `sdd` on `PATH`, git merges the file as text with conflict markers.

In the clones it keeps, sdd passes the drivers with every git call, and `sdd git-merge config` merges `.sdd/config.yaml` key by key: `dependencies` as a set, and a value changed on both sides takes the upstream value, with a warning. An upstream deletion of an entry wins over a local `title` or `summary` change. git calls both drivers; you never run them yourself.

### Cache

Both keys accept days, such as `90d`, or a duration, such as `2160h`. `sdd config set` refuses any other value. See [the search index](#the-search-index) for what `sdd cache prune` deletes.

| Key | Default | Meaning |
| --- | --- | --- |
| `cache.retention` | `90d` | `sdd cache prune` deletes an index store, a graph snapshot, an embedding calibration, a git gate record or a dropped repository's clone nothing used for longer than this, and the session folder and staged attachments of a project unused that long. Also how long a checkout's record keeps the index versions it reads. |
| `index.replaced_retention` | `14d` | `sdd cache prune` deletes an index version replaced longer ago than this, versions of an older index format unused that long, and the index store of an embedding setup another one replaced. |

### Credential scan

| Key | Default | Meaning |
| --- | --- | --- |
| `secrets.rules_update` | `daily` | `daily`: the [daily cleanup](#cleanup) fetches the rule file of gitleaks' latest release when it is newer than the one in use. `off`: sdd asks GitHub nothing and [scans for credentials](/sdd/working-modes/#capture) with the rule file built into sdd only, also when it fetched a newer one before. Read from the user-global file only. |

`sdd config set` refuses any other value. In the user-global file, another value fails every command but `sdd config set` and `unset` with an error naming the file, the key, the value and the valid values. In a project or local file the key is ignored with a warning, whatever its value.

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

sdd keeps a clone of each connected repository under `~/.local/share/sdd/repos/<repo_id>`, the same kind of clone as a [`graph_repo` clone](#a-graph-repository-sdd-clones). A read that needs it starts or renews the clone's [lease](#leases), which runs the clone's sync round once its effective fetch cooldown has passed. The [connected repositories guide](/sdd/guides/connected-repositories/#a-connected-graph-is-what-was-pushed) describes the round.

#### Captures into connected graphs

A capture into another graph needs the consent of both sides. Both settings are off by default.

| Key | File | Default | Meaning |
| --- | --- | --- | --- |
| `connected.write` | Any file | `false` | Whether you capture into connected graphs. |
| `connected.repos.<repo_id>.write` | Any file | `connected.write` | The same for one repository. It wins over `connected.write` after the layers merge. |
| `inbound.accept` | Project | `false` | Whether this graph accepts captures from other graphs. |
| `inbound.repos.<repo_id>.accept` | Project | `inbound.accept` | The same for captures from one repository. |

```yaml
# writing side: user-global, .sdd/config.yaml or .sdd/config.local.yaml
connected:
  write: false
  repos:
    github.com/acme/platform:
      write: true
```

```yaml
# receiving side: the graph's committed .sdd/config.yaml only
inbound:
  accept: false
  repos:
    github.com/acme/app:
      accept: true
```

```bash
sdd config set --repo github.com/acme/platform connected.write true
```

sdd checks both settings when a procedure that publishes into another graph starts, before the dialogue, and reads `inbound.accept` again on the fresh clone before it writes. The capture writes through the sdd-owned clone and pushes from there. A refusal names the closed side and how to open it:

```text
capture into a connected graph refused: connected.write does not allow writing into github.com/acme/platform; set it with `sdd config set --repo github.com/acme/platform connected.write true`
capture into a connected graph refused: github.com/acme/platform does not accept captures from github.com/acme/app; its committed .sdd/config.yaml needs inbound.accept or inbound.repos.github.com/acme/app.accept set to true
```

## Language model providers

sdd calls the language model three times when it records an entry:

- The writing check reads the draft and points out unclear text.
- The pre-flight check compares the entry with the graph.
- The summary step writes the entry's one-line summary. The title comes from the entry's `# ` heading; the summary step writes a title only when `sdd summarize` fills an older entry without one.

Under [grounding](#grounding), the ranking judge runs on the `llm_prefilter` model, or on Haiku 5.5 through the claude CLI in a Claude host.

:::caution[The model must support structured output]
The writing check, the pre-flight check and the summary step ask the model for a fixed response format, a JSON schema. By default sdd sends the schema through each provider's structured output feature; for a model that cannot take it, the [`json_object` mode](#structured-output-modes) asks for any JSON object and checks the answer against the schema itself. sdd never passes on an answer that does not match the schema, so a model that answers in neither form fails them. Ollama Cloud ignores the schema and does not work.
:::

| Provider | Sends requests to | Schema sent as | API key |
| --- | --- | --- | --- |
| `anthropic` | The Anthropic Messages API, or `llm.endpoint` | `output_config.format` | `llm.api_keys.anthropic` |
| `openai` | OpenAI chat completions, or any compatible service at `llm.endpoint` | `response_format` of type `json_schema`, strict | `llm.api_keys.openai` |
| `ollama` | The Ollama server at `llm.ollama_endpoint` | The `format` field | Optional |
| `claude-cli` | The local `claude` command, run as `claude -p` | `--json-schema` | None, uses your Claude Code login |

A gateway or compatible service must honor the schema field in the third column for the checks to work, unless `llm.structured_output` is `json_object`.

### Structured output modes

`llm.structured_output` picks how the writing check and the pre-flight check ask for JSON:

- `json_schema` sends the schema for the provider to enforce.
- `json_object` asks for any JSON object (`response_format: {"type": "json_object"}` on `openai`, `format: json` on `ollama`, no format field on other providers such as `anthropic`), states the schema in the system prompt and validates the answer against it locally, after dropping properties the schema does not declare. An answer that is not one JSON object matching the schema is never passed on: the check sends it to the reformat call described under [language model](#language-model), whose answer is validated the same way.
- `auto`, the default, sends `json_schema`. When the endpoint answers 400 because the model does not support JSON schema mode (code `model_not_capable`, or a message naming `json_schema` or `json_object`), the call is retried once in `json_object` mode, and that endpoint and model stay on `json_object` for the rest of the process. The switch is logged at info level with the refusal it acted on. Any other 400 fails the call. The retry runs inside the call's `llm.timeout` (or `llm.extract_timeout`).

Some OpenAI-compatible services serve a model in `json_object` mode only, while another service accepts `json_schema` for the same model. `claude-cli` ignores the setting.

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

`claude-cli` is the fallback when no provider is set. It runs every call through `claude -p` with your Claude Code login, so it needs no API key, only the `claude` command on your `PATH`. Each call starts a new Claude Code process and answers only when its turn completes, so a call gets 5 minutes by default where other providers get 2. A long entry can still run past that: raise `llm.timeout` or set up another provider.

```bash
sdd config set llm.provider claude-cli
sdd config set llm.model claude-sonnet-4-6
```

```yaml
llm:
  provider: claude-cli
  model: claude-sonnet-4-6
```

sdd runs `claude -p` isolated:

- `--tools ""` and `--strict-mcp-config`: no built-in tools and no MCP servers.
- `--safe-mode`: instruction files, skills, plugins, hooks and your other customizations stay out of the prompt.
- `--no-session-persistence`: no transcript of the draft stays under `~/.claude`.
- An empty temporary working directory, removed after the call, so no project file is in reach either.
- In every mode, none of the variables a Claude Code session hands the processes it starts, such as `CLAUDECODE`, `CLAUDE_CODE_SESSION_ID` or `CLAUDE_CODE_ENTRYPOINT`. When an agent started sdd, the call would otherwise count itself part of that agent's session.
- With `llm.claude_cli.credentials: login`, the default, no `ANTHROPIC_*` or `CLAUDE_*` variable reaches `claude -p`, matched without regard to case, except `CLAUDE_CONFIG_DIR`, `ANTHROPIC_CONFIG_DIR`, `CLAUDE_SECURESTORAGE_CONFIG_DIR`, `CLAUDE_CODE_OAUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR`, `CLAUDE_CODE_CERT_STORE`, `CLAUDE_CODE_CLIENT_CERT`, `CLAUDE_CODE_CLIENT_KEY`, `CLAUDE_CODE_CLIENT_KEY_PASSPHRASE`, `CLAUDE_CODE_DISABLE_LOOPED_CROSS_CERT_DROP`, `CLAUDE_CODE_DISABLE_SELF_NAMED_CERT_DROP`, `CLAUDE_CODE_GIT_BASH_PATH` and `CLAUDE_CODE_TMPDIR`. Every other variable passes. No user, project or local settings file loads (`--setting-sources ""`), since a settings file's `env` block and `apiKeyHelper` apply even in safe mode; managed policy settings still apply.

Every variable that moves a call off the login, such as a key, an endpoint, a provider switch, `ANTHROPIC_PROFILE` or a host-managed credential, sits in Claude's own name space. Provider credentials outside it, such as `AWS_*`, take effect only through a `CLAUDE_CODE_USE_*` switch inside it. To use an API key or another variable of that name space, set `llm.claude_cli.credentials: env`, or use `provider: anthropic`. With `env`, `claude -p` loads your settings and can also run on another provider such as Bedrock or Vertex. A proxy or CA set only in your settings' `env` block is left out in `login` mode: export it, or use `env`.

A cancelled call ends with every process it started, and `sdd serve` ends the calls still running as it stops.

Two file-borne routes stay open in `login` mode:

- The `env` map of Claude Code's global config, `$CLAUDE_CONFIG_DIR/.claude.json`, else `~/.claude.json`, or a legacy `.config.json` in Claude Code's config directory. Claude Code applies it whatever `--setting-sources` says, so a key, endpoint or provider switch there moves the call off your login.
- An Anthropic Console profile. Claude Code looks for it in `ANTHROPIC_CONFIG_DIR`, else `$XDG_CONFIG_HOME/anthropic`, else `~/.config/anthropic`, under the name in `<dir>/active_config`, else `default`. A profile of type `oidc_federation` takes precedence over your stored claude.ai login and may carry its own `base_url`, so with one the calls run on that profile, unless `CLAUDE_CODE_OAUTH_TOKEN` or its file descriptor is set. A `user_oauth` profile answers only when no claude.ai login is stored.

Without either, and unless your managed policy settings' `env` sets one, `login` mode bills your Claude Code login.

`claude-cli` needs Claude Code 2.1.169 or later, the first version with `--safe-mode`. An older `claude` stops with `unknown option`, and sdd shows that message.

If you ran `claude-cli` on an exported `ANTHROPIC_API_KEY` without a Claude Code login, calls now fail with `Not logged in`. Sign in to Claude Code with `/login`, or set `llm.claude_cli.credentials: env`. With one of the two file-borne routes above, the calls run on it instead of failing. Any other `ANTHROPIC_*` or `CLAUDE_*` variable a setup relied on needs `llm.claude_cli.credentials: env` too.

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

For another service that implements the OpenAI embeddings API, set `embedding.endpoint` to its base URL without a path. sdd posts to `/v1/embeddings` under it. For a gateway that serves the route elsewhere, set `embedding.path` too, such as `/v3/compat/embeddings`. The `openai` provider always sends `embedding.api_keys.openai`, so for a service without authentication, set any value.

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

A search waits at most 5 seconds for an index another process writes, then prints `sdd: search index busy for 5s; falling back to text search` and matches the query's words as text. A search that finds another process filling the index prints `sdd: another process is filling the search index; searching the index as it stands` and searches without waiting. `sdd index` waits for that fill, and searches through `sdd serve` skip it as the terminal does. A connected repository's index held past 5 seconds is searched by text. Without a terminal, a fill longer than 15 seconds prints its progress on stderr, at most every 15 seconds.

#### Input limit

Each embedding endpoint accepts a limited input, in tokens. On its first fill, sdd measures that limit with three requests: 1000 Latin characters, 1000 CJK characters and 20,000 Latin characters. An endpoint that cuts long input off or refuses it costs up to nine more requests, plus the repeats below. A request that fails without an HTTP error answer (a dropped connection, a server error, a timeout, a refused connection, a failed name lookup, a rate limit, an unknown error) is sent once more. A connection dropped twice, or a server error twice, counts as a refusal only if one more request at the last accepted size succeeds, and the next fill measures that limit once more, one process at a time and at most every 10 minutes: a limit at least as high is kept for good, a lower one replaces it, and a failed measurement keeps it to measure again. Any other repeated failure, or a failed request at the last accepted size, fails the fill without storing a limit. sdd then cuts every chunk to 90 percent of the limit, counted for the costliest text, and stores the result per embedding setup, `embedding.endpoint` and `embedding.path` in `calibration/` beside the index. An endpoint that reports no token counts gets a cap of 2048 characters. A changed cap embeds every entry once more. Searches keep finding every entry meanwhile.

#### Cleanup

sdd runs `sdd cache prune` in the background at most once a day. Any command except `sdd cache` starts it as its own process when the last run started or was launched a day ago or more, and a running `sdd serve` checks every hour. The command never waits for it, and the run prints nothing; its output goes to `~/.local/state/sdd/cache-prune.log`, replaced per run. A failed background run is reported once: as a warning by the next command, or in `notices.cache` on the next MCP tool result. `sdd cache prune` deletes what nothing needs and reports the bytes freed:

- after `sessions.retention`: ended sessions of every project, with their staged attachments, in the state folder and in the `.sdd/sessions` of every checkout sdd opened the project from
- after `index.replaced_retention`: replaced index versions, versions of older index formats, the index store of an embedding setup another one replaced
- after `cache.retention`: unused index stores, graph snapshots and calibrations, and the git gate's record of a remote no lease, fetch or push touched within that time and with no next allowed time ahead
- after `cache.retention`: the session folder of a project no session-store write and no `sdd serve` start used, once no session log is left in it, and its staged attachments once no session on the machine owns them, a session open in a checkout the project was opened from included. They stay while no checkout of the project is on record, or a recorded one has been missing for less than `cache.retention` since a run first found it missing, as on an unmounted volume. A checkout missing longer, as a removed worktree, drops out of the record.
- at once: graph snapshots of directories that no longer exist
- the clone of a repository `sdd repo remove` dropped under the same config file that `repos` no longer names, under `~/.local/share/sdd/repos/` or where an earlier sdd kept it under `~/.cache/sdd`, unless a sync holds it, it holds commits no remote-tracking branch reaches, or a fetch or push reached its remote within `cache.retention`; a kept clone is logged with its reason
- a clone missing from `repos` alone stays, and so does every clone of a repository `repos` names
- a dropped clone holding another clone, or the path of a repository `repos` names, stays, with a warning
- a clone missing from `repos` alone stays, `graph_repo` clones included, and so does every clone of a repository `repos` names
- every clone of a repository `repos` names gets `git gc --auto`, which packs it by git's own thresholds; a clone a sync holds waits for the next run
- with `repos` missing or empty, or the XDG directories set only in part, a run that would remove a clone removes none and fails
- with `XDG_STATE_HOME` set while `XDG_CACHE_HOME` or `XDG_DATA_HOME` is not, or the reverse, a run sweeps no session or project state and fails; `XDG_CONFIG_HOME` plays no part
- leftovers of killed processes older than a day: git trace files, unfinished clones, and the folders of an older clone layout that hold only lock files

It never deletes an open session, a session log it cannot read, or a version any checkout read within `cache.retention`, and it skips an index store another process holds. One run per machine at a time, at most 5 minutes: a background run that finds another running exits quietly, and `sdd cache prune` started by hand fails with `another cache pruning run is in progress`. `sdd info` shows the last run. `sdd cache prune` reports a failed run as its error.

While `secrets.rules_update` is `daily`, the background run also asks GitHub for gitleaks' latest release and fetches its rule file into `~/.cache/sdd/secret-rules/` when it is newer than the one in use ([credential scan](/sdd/working-modes/#capture)). Each request gives up after 20 seconds. A failed or rejected fetch keeps the rule file in use and does not stop the run's other work, but fails the run: the next command, or the next MCP tool result in `notices.cache`, reports it once, and `sdd info` shows it with its reason until a later check succeeds. `sdd cache prune` by hand fetches nothing.

`sdd index gc` lists the stored versions by group, `sdd index gc --drop <group>` deletes one group, and `--drop stale` deletes every version no search of this checkout reads.

## sdd serve flags

| Flag | Default | Effect |
| --- | --- | --- |
| `--output-schema` | Off | For debugging and for programs that read the replies as data, not through a model: lists each tool's reply schema. Agents don't need it. |
| `--mcp-output-tokens` | `MAX_MCP_OUTPUT_TOKENS`, else none | Claude Code's MCP output limit in tokens, which lowers the [size of a result](/sdd/guides/working-with-coding-agents/#compaction) served to Claude Code. |

## Hooks

A hook is a script sdd runs at an event of a running procedure, such as a prose linter on a capture draft. It reads the event as JSON on stdin and may answer with findings, which join the step's own.

| Key | Default | Meaning |
| --- | --- | --- |
| `event` | Required | The event, below. |
| `command` | Required | A file in the layer's hooks folder. Escape a space in its name with a backslash. |
| `args` | None | Arguments passed as they stand, without a shell. |
| `timeout` | `600` | Seconds before sdd stops the hook and its child processes and fails the call. |
| `findings` | `false` | The hook may answer with findings. Only an event with a findings channel accepts it. |

### Where hooks live

Every config file may declare `hooks`: the user-global file, and both `.sdd/config.yaml` and `.sdd/config.local.yaml` of the project. In a project whose graph lives in a [repository of its own](#a-graph-in-a-repository-of-its-own), the work repository's two files declare hooks as well. sdd runs the hooks of every file together.

`command` names a file in the declaring layer's hooks folder:

| Declared in | Hooks folder |
| --- | --- |
| User-global config | `~/.config/sdd/hooks/` |
| `.sdd/config.yaml` | `.sdd/hooks/`, committed with the project |
| `.sdd/config.local.yaml` | `.sdd/hooks/local/`, which `sdd init` adds to `.gitignore` |

sdd refuses an absolute path, `..`, a name it would have to look up on `PATH`, and anything a shell would interpret. A hook runs without a shell, with the hooks folder as its working directory, so `args` resolve from there too. Put an interpreter in the script's shebang and make the script executable. A hook in the committed file may not run a script from `local/`, which only your machine has, and a hook in the local file runs only a script from `local/`, never the repository's, which a pull could change. For these two rules sdd compares the folders themselves, so a link or another spelling of `local` changes nothing.

### Allowing a project's hooks

Hooks in `.sdd/config.yaml` arrive with every clone, so sdd runs them only after you allow them on your machine. Until then sdd skips them, and the step it serves names `sdd hooks allow`. Hooks in the user-global file are your own and run without it.

A hook in the local file is your own only when git says the repository tracks neither `.sdd/config.local.yaml` nor anything under `.sdd/hooks/local/`, in any spelling of the names, and none of `.sdd`, `.sdd/hooks` and `.sdd/hooks/local` is a link. Otherwise it waits for an allow too: when the repository tracks the file, for example after a forced `git add`; when a folder on the way is a link, past which git does not look; and when git cannot answer, as in an unpacked archive or a copied folder with no `.git`, in a repository git refuses as unsafe, or without git. The step sdd serves says which applies. `sdd hooks allow` needs git, so outside a repository such hooks do not run; declare them in the user-global file instead.

```bash
sdd hooks allow   # review the repository's .sdd/hooks first
```

- `sdd hooks allow` allows, per repository, the hooks of `.sdd/config.yaml` and those of a local file that waits for an allow. It names a hook sdd refuses to run, such as one whose script is missing, as refused.
- It records a hash over those hook declarations and over every file the repository tracks in `.sdd/hooks/`, by content and mode, a link by the text git stores for it: scripts, files they source or import, files their arguments name, interpreters kept there. sdd follows no link.
- Any change to them, a new tracked file included, skips those hooks again until you allow them again. Files the repository does not track do not count, since no clone or pull brings them: a hook may write into its folder, but sdd ignores what it writes there. Code a hook loads from outside `.sdd/hooks/` is not covered.
- sdd checks the hash again right before each hook runs. A change in the milliseconds between that check and the hook reading its files still runs.
- In a project whose graph lives in a repository of its own, it allows both repositories' hooks.
- The record lives in `~/.local/state/sdd/hooks/allowed.json`, keyed by the repository's `repo_id`, or by its path when it sets none. sdd writes it readable only by you. An unreadable record allows nothing, the step sdd serves says so, and `sdd hooks allow` rewrites it. Any other problem checking the hooks skips them with a notice as well; it fails no call.

### Events

| Event | Fires | Accepts findings |
| --- | --- | --- |
| `capture.assemble` | The draft is complete, before any paid call | Yes |
| `capture.guide` | The writing guide is done | Yes |
| `capture.preflight` | Pre-flight is done | Yes |
| `entry.written` | A capture wrote its entry | No |

Every step of every procedure raises `<procedure>.<step>` when it is done, also named `<procedure>.<step>.done`, and `<procedure>.<step>.start` when the procedure arrives at it. `*` stands for any procedure or step: `*.*` matches every step being done, `*.*.start` every arrival. Only the events in the table are supported; the others follow the procedures' steps and may change with them.

A hook naming an event no procedure raises never runs, and the next step sdd serves says so. A hook sdd cannot run, such as one whose script is missing or not executable, fails only the calls raising an event it matches.

A failing `.start` hook holds its step: sdd runs it again on every call, and the step's work, such as the pre-flight call, waits until it passes.

### Running a hook

Hooks on one event run at once. A hook sees only `PATH`, `HOME`, `LANG`, `LC_ALL`, `LC_CTYPE`, `TMPDIR`, `USER` and `LOGNAME` of sdd's environment, so API keys and tokens in sdd's environment do not reach it. An allowed hook still runs with your rights and can read your files, sdd's config with its API keys and `~/.netrc` included. A hook fails the call when it exits nonzero, outlives its timeout, writes more than 1 MiB to stdout, or writes anything to stdout but nothing or `{"findings": [...]}`. A high finding holds the step like one of the step's own. Medium and low findings go to your agent to weigh: after `capture.assemble` in a review of their own, after `capture.guide` with the writing guide's findings, and after `capture.preflight` among pre-flight's findings.

The payload carries `event`, `time`, `project`, `branch`, `session`, `procedure`, `instance`, `step` and `phase` (`start` or `done`, or `round` on a step that declares rounds, which no shipped step does yet); `transition`, the step the procedure moves to, when a step is done; `findings`, the step's findings so far, on a step with a findings channel; `draft` during a capture, with `type`, `kind`, `layer`, `refs`, `topics`, `body`, `attachments`, `body_hash`, `supersedes` and `closes` (entry ID lists); and `entry`, the written entry's ID, on `entry.written`. A finding has `severity` (`high`, `medium` or `low`), `category` and `observation`.

A Vale check on every capture draft:

```yaml
# .sdd/config.yaml
hooks:
  - event: capture.assemble
    command: vale.sh
    findings: true
    timeout: 60
```

```sh
#!/bin/sh
# .sdd/hooks/vale.sh
set -e
jq -r .draft.body | vale --config .vale.ini --ext .md --output JSON --no-exit |
  jq '{findings: [.[][] | {category: .Check, observation: .Message,
    severity: (if .Severity == "error" then "high" elif .Severity == "warning" then "medium" else "low" end)}]}'
```

## Environment variables

| Variable | Default | Effect |
| --- | --- | --- |
| `XDG_CONFIG_HOME` | `~/.config` | The user-global file is `$XDG_CONFIG_HOME/sdd/config.yaml`. |
| `XDG_CACHE_HOME` | `~/.cache` | Search indexes, embedding calibrations and graph snapshots live under `$XDG_CACHE_HOME/sdd`. |
| `XDG_DATA_HOME` | `~/.local/share` | The clones sdd keeps of connected repositories and of `graph_repo` graphs live under `$XDG_DATA_HOME/sdd/repos`. |
| `XDG_STATE_HOME` | `~/.local/state` | Session logs, project use stamps, the hook allow record, the relevance ledger, the logs of verifier rounds and the record and log of the last `sdd cache prune` and the git gate's record of each remote live under `$XDG_STATE_HOME/sdd`. Must be an absolute path. |
| `SDD_GRAPH_CACHE` | On | Every command keeps a snapshot of each graph it loads under `$XDG_CACHE_HOME/sdd/graph`, and reads it while no graph file changed. A cache dir sdd cannot write costs one warning and no failure. `off` reads every entry file, for sandboxes and read-only homes. |
| `SDD_TIMING` | Off | Any true value prints one line on stderr per ended phase of a command, `timing: <phase> <duration>ms at <offset>ms`. Same as `--timing`. |
| `SDD_SERVE_TOKEN` | None | The bearer token `sdd serve --transport http` requires on every request. Same as `--auth-token`. |
| `MAX_MCP_OUTPUT_TOKENS` | None | Claude Code's MCP output limit in tokens, read by `sdd serve`. Same as `--mcp-output-tokens`. |
