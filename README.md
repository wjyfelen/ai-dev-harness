# ai-dev-harness

**English** | [简体中文](README.zh-CN.md)

A development workflow for Claude Code: **always-on rules + process criteria + skills + hooks + CI gates**.
Once installed, the AI works under the same hard rules every turn; hooks check key actions mechanically the moment they happen; CI gates keep the rules themselves from drifting or going dead.

The rules and docs themselves are written in Chinese. The links below point to them as-is.

## Core ideas

- **Raise the floor, not the ceiling**: whether a rule, tool, or gate is worth building comes down to one question: does it still work the one time the AI hallucinates? When the same shape of mistake shows up a second time, it gets escalated to a mechanical gate. See [raise-the-floor.md](docs/process/raise-the-floor.md).
- **Reachability**: for everything that lands, you must be able to say when and through what mechanism the AI will see it. If you can't, it is dead knowledge or a dead tool. See [always-on.md §0.6](rules/always-on.md).
- **Executable criteria**: the first reader is the AI. "Watch out for X" is as good as nothing; write "if A and B, then C". See [ai-facing.md](docs/process/ai-facing.md).

## Architecture

### Four carriers: when the AI sees them, and by what mechanism

```mermaid
flowchart TB
    subgraph Repo["This repo (mechanisms and placeholder examples only)"]
        R["rules/always-on.md<br/>always-on hard rules"]
        D["docs/<br/>process / coding / security / performance details"]
        S["skills/<br/>executable workflows"]
        B["cmd/harness<br/>the single Go binary"]
    end

    subgraph Local["User's machine (outside the repo, never committed)"]
        CM["~/.claude/CLAUDE.md<br/>one-line @ import pointer"]
        ST["~/.claude/settings.json<br/>hook registration + HARNESS_HOME"]
        SK["~/.claude/skills/<br/>symlinks"]
        CF["~/.claude/hooks-config.json<br/>actual config; credentials via env vars only"]
    end

    CC(["Claude Code session"])

    B -- "harness install --apply" --> CM
    B -- "harness install --apply" --> ST
    B -- "harness install --apply" --> SK

    CM -- "injected every turn" --> CC
    SK -- "loaded on trigger match" --> CC
    R -. "loaded by reference" .-> D
    S -. "loaded by reference" .-> D
    CC -- "before / after tool calls, at end of turn" --> HK["harness hook &lt;name&gt;"]
    HK -- "reads" --> CF
    HK -- "block / remind / allow" --> CC

    subgraph CI["CI (GitLab / GitHub Actions)"]
        GT["go vet · go test -race · staticcheck · gocyclo"]
        CK["harness check &lt;gate&gt;<br/>dead links · tables · credentials · deny words · registry consistency …"]
    end
    Repo -- "every push" --> CI
```

| Carrier | When it is visible | What guarantees reachability |
|---|---|---|
| Always-on rules `rules/` | Injected every turn | The `@` pointer written by `harness install` |
| skills | On trigger match | Symlinks from `harness install` + `skills-registry-check` |
| Details `docs/` | When referenced by a rule / skill / hook | `link-check` + `spec-reachability` (no entry point = dead knowledge) |
| Hooks | The moment an action happens | Registered in settings.json + `registry-check` (has tests, documented, no bypassing injection points) |
| CI gates | Every pipeline | Wired into both CI configs, otherwise `registry-check` goes red |

### A single hook invocation

```mermaid
sequenceDiagram
    participant CC as Claude Code
    participant H as harness hook name
    participant CFG as internal/config
    participant EX as sysexec / gitlab injection points
    CC->>H: stdin: event payload (tool name, arguments, transcript path)
    H->>CFG: read config (env vars → config file → empty)
    alt hook not turned on in enabled / dependency not configured
        H-->>CC: no output, exit 0 (allow)
    else turned on
        H->>EX: call external commands / GitLab API when needed
        Note over EX: only sent to the gitlab.url host (config file only), https only;<br/>no request if origin is not that host
        EX-->>H: result
        H-->>CC: block (deny / exit 2 + reason), remind, or allow
    end
    Note over H: any panic is caught: no output, allow;<br/>a broken hook can't stall the session
```

### Typical scenarios

Each hook below must first be turned on in the config (`enabled`), with the commands it depends on configured. When a hook is off or unconfigured, it always allows with no output.

**Scenario 1: committing Go changes untested or over the complexity limit, so the commit is blocked**

```mermaid
sequenceDiagram
    autonumber
    participant AI as Claude Code
    participant PT as pkg-test-coverage-guard
    participant QG as quality-gate-guard
    participant G as git / go / gocyclo
    AI->>AI: Edit internal/foo/bar.go
    AI->>PT: PreToolUse:Bash "git commit"
    PT->>G: git diff --cached → changed Go packages
    PT->>PT: check this session's ledger: any go test without -run, after the last edit, covering internal/foo?
    PT-->>AI: deny: internal/foo has no full package test since it changed
    AI->>G: go test ./internal/foo/...
    Note over PT: PostToolUse:Bash records: internal/foo tested
    AI->>QG: PreToolUse:Bash "git commit" (retry)
    QG->>G: compare gocyclo / dupl before vs. after
    alt new function cyclomatic complexity > 10 or duplication went up
        QG-->>AI: deny: lists offending functions and values
        AI->>AI: split the function, commit again
    else within limits
        QG-->>AI: allow
        AI->>G: git commit succeeds
    end
```

**Scenario 2: wrapping up after a push while the pipeline isn't green, so "done" is not allowed**

```mermaid
sequenceDiagram
    autonumber
    participant AI as Claude Code
    participant PG as pipeline-green-guard
    participant GL as GitLab API (gitlab.url)
    AI->>AI: git push origin feature/x
    AI->>PG: PostToolUse:Bash
    PG->>PG: parse the push command → record repo / branch / sha
    AI->>PG: Stop (about to reply "done")
    alt origin is not on the gitlab.url host
        PG-->>AI: allow, no request sent (token never leaves)
    else origin is the configured GitLab
        PG->>GL: all pipelines for that sha + MR mergeability
        GL-->>PG: status
        alt every one is success and no conflicts
            PG-->>AI: allow
        else running / failed / not found
            PG-->>AI: block wrap-up: list what isn't green; "not found ≠ green"
            AI->>AI: wait for the pipeline / fix the red / fix the query path, then wrap up
        end
    end
```

**Scenario 3: reversing itself after a single follow-up question, so the turn end is blocked**

```mermaid
sequenceDiagram
    autonumber
    participant U as User
    participant AI as Claude Code
    participant SR as self-retraction-guard
    U->>AI: "Why doesn't it apply?" (pure follow-up, no new facts)
    AI->>AI: drafts reply: "I was wrong earlier, it should be…"
    AI->>SR: Stop
    SR->>SR: read transcript: retraction wording this turn? trigger message a pure follow-up?
    alt retraction + pure follow-up + not yet blocked this session
        SR-->>AI: block wrap-up: which new fact from the user overturned the original conclusion?
        AI-->>U: fill in the reasoning for the original conclusion; conclusion unchanged
    else user gave new facts or an explicit correction
        SR-->>AI: allow
    end
```

## Repository layout

| Path | What it is | When it takes effect |
|---|---|---|
| [`rules/`](rules/always-on.md) | Always-on hard rules, **injected every turn** via an `@` import in `~/.claude/CLAUDE.md` | Every turn |
| [`docs/`](#documentation-index) | Details on process, coding, security, performance, writing; loaded by rules / skills / hooks when referenced | When referenced |
| [`skills/`](skills/README.md) | The executable form of the rules (feature dev flow, doc writing, triage skills), auto-loaded on trigger match | On trigger match |
| [`cmd/harness`](cmd/harness/) | The only binary: `harness hook` / `check` / `tool` / `install` / `list` | — |
| [`internal/hooks/`](internal/hooks/) | Claude Code hooks: mechanical checks before / after tool calls and at end of turn; block or remind. List in [docs/dev/hooks.md](docs/dev/hooks.md) | The moment an action happens |
| [`internal/checks/`](internal/checks/) | CI gates guarding the rules repo itself (dead links, tables, credentials, local paths, registry consistency, etc.), see [CI](#ci) below | Every pipeline |
| [`internal/tools/`](internal/tools/) | The workflow's own tools: metrics, review accuracy loop, reachability and reference verification. List in [docs/dev/tools.md](docs/dev/tools.md) | Manual / scheduled |
| `internal/{config,gitlab,sysexec,…}` | Shared layer: config, the token-bearing request exit, external command injection point, test fixtures, etc.; Go dev conventions in [docs/dev/porting.md](docs/dev/porting.md) | — |
| [`config.example.json`](config.example.json) | Config sample with placeholders only; real config lives outside the repo, see [Configuration stays outside the repo](#configuration-stays-outside-the-repo) | — |

## Quick start

Prerequisites: Go ≥ 1.22, git.

```sh
git clone <repo-url> <dir>/ai-dev-harness && cd <dir>/ai-dev-harness
go install ./cmd/harness          # installs to $(go env GOPATH)/bin; or go build -o <path>/harness ./cmd/harness
harness install                   # dry run: lists what it would do, writes nothing
harness install --apply           # install / reconcile (idempotent, safe to rerun; backs up settings.json first)
harness install --check           # health check only: lists what's missing and exits 1
harness list                      # all hooks / gates / tools and their registered event:matcher
```

`harness install` does three things: adds a line `@<repo>/rules/always-on.md` to `~/.claude/CLAUDE.md`; merges implemented hooks from the registry into `~/.claude/settings.json` as
`"<harness binary>" hook <name>` (also writing `env.HARNESS_HOME`);
and symlinks `skills/<name>/` into `~/.claude/skills/`. Override the Claude config directory with `CLAUDE_CONFIG_DIR`, and the binary location with `--bin <path>`.
Once installed, **all hooks are off by default**; turn them on one by one in the config (see [docs/dev/hooks.md](docs/dev/hooks.md#钩子清单)). After changing hook code, rerun `go install`.

## Configuration

**Every external call comes from config**: the code hosting API, IM notifications (Lark is built in today; for DingTalk, WeCom, etc. see [adding-an-im.md](docs/dev/adding-an-im.md)), metrics sinks, how the agent CLI is launched, git remotes, invoked external commands, and the directories / path conventions to scan.
Nothing is hard-coded in source. Hooks (`harness hook`), gates (`harness check`), and tools (`harness tool`) read **the same** config:

- Loading logic: [`internal/config`](internal/config/); external commands go only through the `internal/sysexec` injection point, token-bearing requests only through [`internal/gitlab`](internal/gitlab/)
  (`harness check registry-check` mechanically forbids hooks / gates / tools from bypassing them with direct `os/exec`, `net/http`, `os.Getenv`).
- Precedence: env vars > config file (`$HARNESS_HOOKS_CONFIG` → `$HARNESS_HOME/config.json` → `~/.claude/hooks-config.json`) > empty.
  **Only `HARNESS_*` env vars are read** (plus `HOME`, `PATH`, `CLAUDE_CONFIG_DIR`, and the variable named by `gitlab.tokenEnv`); other names such as `NOTIFY_CMD` are ignored even if set.
  Copy the config file from [`config.example.json`](config.example.json).
- **Empty = capability off**: hooks allow with no output; tools / gates print "⏭ 未配置 …，跳过" (not configured, skipping) and exit normally. Hooks also have a master switch `enabled`, all off by default.
- **Credentials never go in the config file**, only in env vars.
- **GitLab**: the address comes only from `gitlab.url` in the config file (no env var is accepted; the `gitlab` section of a config file inside the current project is ignored);
  the token comes only from the env var named by `gitlab.tokenEnv` (default `GITLAB_TOKEN` when omitted; once set, no fallback to `GITLAB_TOKEN`). See [hooks.md §GitLab 接入](docs/dev/hooks.md#gitlab-接入).

External commands follow one convention: env var `HARNESS_CMD_<NAME>` (uppercase, `-` becomes `_`) or config key `commands.<name>`.

| Env var | Config key | Used by | Meaning |
|---|---|---|---|
| `HARNESS_HOME` | — | All | Repo root; `harness install --apply` writes it into `env` in settings.json |
| `HARNESS_HOOKS_CONFIG` | — | All | Config file path (if set, only this file is read) |
| `HARNESS_HOOKS_ENABLE` | `enabled` | Hooks | Which hooks to turn on (comma-separated or `all`); all off by default |
| `HARNESS_STATE_DIR` | `stateDir` | Hooks, tools | State / report directory; if unset, stateful hooks and report-writing tools skip |
| `HARNESS_SESSION_LOG_DIR` | `sessionLogDir` | Tools | Local agent transcript directory |
| `HARNESS_CMD_GIT` | `commands.git` | Hooks, tools | git executable |
| `HARNESS_GIT_REMOTE` / `HARNESS_DEFAULT_BRANCH` | `gitRemote` / `defaultBranch` | Hooks, tools | Remote name and default branch (hooks fall back to `origin`; tools don't fetch if unset) |
| — (URL: no env var) / the var named by `gitlab.tokenEnv` (default `GITLAB_TOKEN`) | `gitlab.url` / `gitlab.tokenEnv` | Hooks, tools | Query pipelines, open MRs, count MR labels; https only, token only in request headers, only sent to the `gitlab.url` host |
| `HARNESS_CMD_CLAUDE` / `HARNESS_CLAUDE_ARGS` | `commands.claude` / `claudeArgs` | Tools | Agent CLI and its arguments |
| `HARNESS_NOTIFY_CMD` (or `HARNESS_CMD_NOTIFY`) | `commands.notify` | Tools | Notification command (`sh -c`, body via stdin); which IM it reaches is up to this command (Lark built in; DingTalk, WeCom, etc. see [adding-an-im.md](docs/dev/adding-an-im.md)). Unset = no notifications |
| `HARNESS_METRICS_SINK_CMD` (or `HARNESS_CMD_METRICS_SINK`) | `commands.metrics-sink` | Tools | Metrics sink command (`sh -c`, one JSON line via stdin). Unset = nothing sent |
| `HARNESS_DENY_WORDS_FILE` | — | `harness check deny-words-check` | Path to an out-of-repo deny-word list; unset = this gate skips (see next section) |
| `HARNESS_AGENT_KEEP_ENV` | `keepEnv` | Tools | Extra vars to keep beyond the agent subprocess env allowlist (`PATH`, `HOME`, `LANG`, etc.), e.g. the agent CLI's login var; the GitLab token is never passed even if listed |
| `HARNESS_AGENT_CALL_PATTERN` | — | `harness check agent-review-check` | Adds your team's own agent CLI names (regex); `claude` and `AgentCLI(` are built in |
| `HARNESS_DIAGRAM_DIR` | — | `harness check diagram-check` | Doc directory that requires diagrams, default `docs` |
| `CLAUDE_CONFIG_DIR` | — | `harness install` | Claude config directory, default `~/.claude` |

Hook-specific keys (repo lists, command-matching regexes, deploy / query command shapes, etc.) are in the config table of [docs/dev/hooks.md](docs/dev/hooks.md#配置);
tool-specific keys (`HARNESS_REVIEW_*`, `HARNESS_TRV_*`, `HARNESS_METRICS_GITLAB_PROJECTS`, etc.) are in [docs/dev/tools.md](docs/dev/tools.md#配置与钩子同一套).

Atomic capabilities like querying databases, logs, monitoring, or deploying vary by team and are not in this repo. Wire up your own implementations following the layering in [tooling-layers.md](docs/process/tooling-layers.md),
and register the entry points in [capabilities.md](docs/process/capabilities.md). Rules, details, and skills only say "run the <capability> entry registered in capabilities.md";
concrete commands appear only in capabilities.md.

## Configuration stays outside the repo

This repo ships **mechanisms and examples only**, never actual config values; any value in docs or examples is a `<placeholder>`.

- **Real config lives outside the repo**: `~/.claude/hooks-config.json` (or another out-of-repo path set via `HARNESS_HOOKS_CONFIG`), never committed.
  `config.json` at the repo root is in `.gitignore` and is only for temporary local overrides; the only thing to share is [`config.example.json`](config.example.json), which is all placeholders.
- **Team-private lists and coordinates** (repo lists, capability entry points, spreadsheet coordinates, notification channels, etc.) also go in the out-of-repo config; the rules only say "read from config".
- **Credentials go in env vars only**, never in any config file.
- **CI private variable `HARNESS_DENY_WORDS_FILE`**: points to an out-of-repo deny-word file (e.g. the original org name, internal system names), injected via the CI platform's private / protected variables
  (GitLab: Settings → CI/CD → Variables, type **File**; GitHub: a repo secret, written to a temp file in the workflow and its path passed to this variable).
  List format: one regex per line (POSIX ERE syntax, compiled as RE2), lines starting with `#` are comments, blank lines ignored, case-insensitive (the package comment in [`internal/checks/deny_words_check`](internal/checks/deny_words_check/) is authoritative).
  `harness check deny-words-check` reads it and scans the whole repo; any hit is red, reporting only "file:line + list entry number", never the word itself. If unset, it prints a skip.
  The deny-word list itself must never enter the repo: its words are exactly what it guards against leaking.

## CI

[`.gitlab-ci.yml`](.gitlab-ci.yml) and [`ci/github-actions/checks.yml`](ci/github-actions/checks.yml) are equivalent (the latter is a GitHub Actions template: copy it to `.github/workflows/checks.yml` to enable it; pushing a workflow file needs a token with the `workflow` scope); when adding / removing a gate, change both.
Both run only Go steps: gofmt + `go vet`, `go test -race`, `staticcheck`, `gocyclo -over 10`, then `harness check <gate> .` for each gate.
Each gate's self-test is the `_test.go` in its own package (with an `@positive-control:` positive control), run by `go test`; `harness check` only does the real check.
The regression test for hooks being "off by default + token never leaves" is [`internal/hooks/all/defaultoff_test.go`](internal/hooks/all/defaultoff_test.go), also run by `go test`. To run it all locally:

```sh
gofmt -l cmd internal && go vet ./... && go test -race -count=1 ./...
go run ./cmd/harness list                                   # all gate names
for g in registry-check frontmatter-schema-check prose-length-check author-voice-check diagram-check \
         skills-registry-check secret-scan deny-words-check local-path-check link-check table-check \
         failure-regression-check agent-review-check; do
  go run ./cmd/harness check "$g" . >/dev/null 2>&1 && echo "ok  $g" || echo "RED $g"
done
HARNESS_CMD_GIT=git go run ./cmd/harness tool spec-reachability --ref HEAD   # reads blobs at HEAD; prints a skip if the repo has no commits yet
```

| Gate (`harness check <name>`) | What it checks |
|---|---|
| `registry-check` | Registry consistency: every hook / gate / tool has a package, tests with a positive control, doesn't bypass injection points, gates are wired into CI, hooks / tools are documented in [hooks.md](docs/dev/hooks.md) / [tools.md](docs/dev/tools.md), command regexes accept a `VAR=x` prefix |
| `link-check` | Broken in-repo relative links and wikilinks in markdown |
| `table-check` | Markdown table column counts: header / separator / data rows agree |
| `secret-scan` | Structured credential formats (reports location, never content) |
| `deny-words-check` | Words from the out-of-repo list must not appear in this repo (`HARNESS_DENY_WORDS_FILE`) |
| `local-path-check` | Hard-coded local paths (absolute home paths + optional `.local-path-deny`) |
| `frontmatter-schema-check` | List items in knowledge-entry frontmatter sit under list-typed keys |
| `diagram-check` | `flow-*.md` / `state-*.md` must include a mermaid diagram |
| `prose-length-check` | A single `<p>` in public HTML pages must not exceed 220 characters |
| `author-voice-check` | No author-perspective content in public HTML docs |
| `skills-registry-check` | The `skills/` directory matches every skill registry, name by name |
| `failure-regression-check` | Hooks / gates that the [failure-shape ledger](docs/process/failure-mode-patterns.md) claims have landed are still implemented entries in the registry |
| `agent-review-check` | Agent launch sites (Go: launching the agent CLI via `sysexec` / `exec.Command`, including call sites of wrapper functions) must be tagged `@agent-role`, and every drafting leg needs a review leg |

New gates must be wired into both CI configs, otherwise `registry-check` goes red; new md files must be linked from a README (`README.md` / `README.zh-CN.md`), `rules/`, or `skills/`,
otherwise `harness tool spec-reachability` flags them as dead knowledge.

## Documentation index

**Always-on and process**

| Doc | Contents |
|---|---|
| [rules/always-on.md](rules/always-on.md) | Always-on hard rules (injected every turn) |
| [docs/process/ai-facing.md](docs/process/ai-facing.md) | What this system is for: written for AI, not humans |
| [docs/process/raise-the-floor.md](docs/process/raise-the-floor.md) | The goal: raise the floor of AI-delivered work |
| [docs/process/dev-flow.md](docs/process/dev-flow.md) | Feature development gate flow |
| [docs/process/change-scope.md](docs/process/change-scope.md) | Change-scope discipline |
| [docs/process/not-doing.md](docs/process/not-doing.md) | Things confirmed not to do, after gathering evidence |
| [docs/process/failure-mode-patterns.md](docs/process/failure-mode-patterns.md) | Failure-shape pattern library and escalation ledger |
| [docs/process/incident-triage.md](docs/process/incident-triage.md) | Playbook for locating production / test-env issues |
| [docs/process/capabilities.md](docs/process/capabilities.md) | Capability catalog: what I want to do → which entry point |
| [docs/process/tooling-layers.md](docs/process/tooling-layers.md) | Layering principle: tool layer vs. method orchestration layer |
| [docs/process/reproducible.md](docs/process/reproducible.md) | Reproducibility criteria: when something handed to others counts as done |
| [docs/process/review-layers.md](docs/process/review-layers.md) | The three-layer structure of code review rules |
| [docs/process/review-memory.md](docs/process/review-memory.md) | Review memory: per-repo review criteria with a lifecycle |
| [docs/process/review-accuracy.md](docs/process/review-accuracy.md) | Review accuracy: criteria for labeling / drafting / reviewing |

**Coding, architecture, database**

| Doc | Contents |
|---|---|
| [docs/code/engineering-practices.md](docs/code/engineering-practices.md) | Supplementary engineering practices |
| [docs/code/go-style.md](docs/code/go-style.md) | Go coding style |
| [docs/code/api-validation.md](docs/code/api-validation.md) | API parameter validation |
| [docs/code/api-update-pattern.md](docs/code/api-update-pattern.md) | Write pattern for update APIs (diff in memory first) |
| [docs/code/wire-contract.md](docs/code/wire-contract.md) | External protocol fields: naming and locking |
| [docs/architecture/layering.md](docs/architecture/layering.md) | Layering and consolidating logic |
| [docs/database/table-design.md](docs/database/table-design.md) | MySQL table design conventions |

**Security**

| Doc | Contents |
|---|---|
| [docs/security/README.md](docs/security/README.md) | Security rules overview |
| [docs/security/authz.md](docs/security/authz.md) | Authorization and privilege escalation |
| [docs/security/data-boundary.md](docs/security/data-boundary.md) | Data boundaries (horizontal privilege escalation) |
| [docs/security/input-output.md](docs/security/input-output.md) | Input validation and output leaks |
| [docs/security/secrets.md](docs/security/secrets.md) | Credentials and sensitive data |
| [docs/security/pii-in-logs.md](docs/security/pii-in-logs.md) | Keeping personal data out of logs |
| [docs/security/dependencies.md](docs/security/dependencies.md) | Dependencies and supply chain |

**Performance and operations**

| Doc | Contents |
|---|---|
| [docs/performance/checklist.md](docs/performance/checklist.md) | Performance self-check list |
| [docs/performance/evidence.md](docs/performance/evidence.md) | Spectrum of performance evidence-gathering methods |
| [docs/performance/gates.md](docs/performance/gates.md) | Mechanical performance gates |
| [docs/ops/test-env-verify-criteria.md](docs/ops/test-env-verify-criteria.md) | Test-env verification: criteria and blind spots |
| [docs/ops/release-order.md](docs/ops/release-order.md) | Release ordering |
| [docs/ops/log-governance.md](docs/ops/log-governance.md) | Log governance |

**Writing**

| Doc | Contents |
|---|---|
| [docs/writing/writing.md](docs/writing/writing.md) | How to write research / postmortem docs |
| [docs/writing/tech-design-template.md](docs/writing/tech-design-template.md) | Technical design template |
| [docs/writing/requirement-docs.md](docs/writing/requirement-docs.md) | Requirement doc structure |
| [docs/writing/api-protocol.md](docs/writing/api-protocol.md) | How to list API protocols in docs |
| [docs/writing/lark-editing.md](docs/writing/lark-editing.md) | Lark adaptation example: doc block editing procedure |
| [docs/writing/lark-messaging.md](docs/writing/lark-messaging.md) | Lark adaptation example: IM group reply procedure |
| [docs/dev/adding-an-im.md](docs/dev/adding-an-im.md) | Adding another IM / doc platform (DingTalk, WeCom) |

**Skills, hooks, tools, and dev conventions**

| Doc | Contents |
|---|---|
| [skills/README.md](skills/README.md) | Skill list, trigger phrases, and installation |
| [docs/dev/hooks.md](docs/dev/hooks.md) | Hook list, installation, full config key table, conventions for writing new hooks |
| [docs/dev/tools.md](docs/dev/tools.md) | Tool list and config |
| [docs/dev/porting.md](docs/dev/porting.md) | Go dev conventions |
