# ai-dev-harness

Start with [knowledge-init](skills/knowledge-init/SKILL.md) and [map business entries to Go implementations](knowledge/INITIALIZE.md).

**English** | [简体中文](README.zh-CN.md)

A development workflow for Claude Code: **always-on rules + process criteria + skills + hooks + CI gates**.
Once installed, the AI works under the same hard rules every turn; hooks check key actions mechanically the moment they happen; CI gates keep the rules themselves from drifting or going dead.

The rules and docs themselves are written in Chinese. The links below point to them as-is.

## Core ideas

- **Raise the floor, not the ceiling**: whether a rule, tool, or gate is worth building comes down to one question: does it still work the one time the AI hallucinates? When the same shape of mistake shows up a second time, it gets escalated to a mechanical gate. See [raise-the-floor.md](docs/process/raise-the-floor.md).
- **Reachability**: for everything that lands, you must be able to say when and through what mechanism the AI will see it. If you can't, it is dead knowledge or a dead tool. See [always-on.md §0.6](rules/always-on.md).
- **Executable criteria**: the first reader is the AI. "Watch out for X" is as good as nothing; write "if A and B, then C". See [ai-facing.md](docs/process/ai-facing.md).

## System architecture

In one sentence: **four kinds of source of truth plus one local runtime location, wrapped in a fourteen-gate development flow, with an independent evaluation beside it**.
It targets three failure modes inherent to working with an AI:

| Failure | Remedy |
|---|---|
| Answering from memory | **Evidence discipline**: every conclusion carries the query command or the result rows |
| Rules not recalled when needed | **Mechanical triggers**: trigger words, event hooks, routing tables — never relying on "remembering" |
| Treating "it ran" as "it took effect" | **Effect verification**: look at what the action actually produced, not at what the tool returned |

### Engineering architecture: five layers, three data flows

```mermaid
flowchart TB
    L1["<b>① Assets · sources of truth in git</b> (MR-protected, reproducible)<br/>criteria | static facts: knowledge base | checkpoints + scenario tools | runtime facts: atomic tools"]
    L2["<b>② Distribution · runtime location ~/.claude</b><br/>rules @-pointer | hook registration | skill links (written by harness install, audited by --check)"]
    L3["<b>③ Execution</b> (two kinds of process, one set of assets)<br/>interactive sessions: a person present, fourteen gates, three hard stops | automated tasks: schedules and main pushes"]
    L4["<b>④ Capabilities</b> (used by sessions and tasks)<br/>skills: loaded by trigger words, orchestration only | hooks: block at the moment of action | tools: fetch facts, no judgement"]
    L5["<b>⑤ Targets</b> (permissions by environment)<br/>business repos: open MRs, never merge | test environment: writes double-confirmed | production: read-only"]
    EV["<b>Evaluation</b> (outside the system under test)<br/>golden set | deterministic assertions | regression gate"]

    L1 -- "distribute" --> L2
    L2 -- "load" --> L3
    L3 -- "call" --> L4
    L4 -- "act on" --> L5
    L5 -. "feed back: merge → knowledge re-check → optional draft PR · mistake → ledger → checkpoint · real question → FAQ" .-> L1
    L3 -. "answer snapshots" .-> EV
    EV -. "regression = red" .-> L1
```

The layer boundaries are hard: **assets hold only sources of truth and tool code, execution keeps no state, capabilities contain no business judgement, and targets are permissioned per environment**.
Three data flows:

| Flow | Direction | What it guarantees |
|---|---|---|
| Distribute | assets → runtime location → session | A rule is changed in one place only; rules (via the `@` pointer) and skills (via links) point straight at this repo, so a change takes effect at once; `harness install --check` reports what the runtime location is missing |
| Execute | session / task → capabilities → targets | Capabilities decide what *can* be done; checkpoints decide what *cannot* |
| Feed back | targets → assets | Merged code triggers knowledge re-verification; mistakes go into the ledger and become checkpoints on the second occurrence; real questions fill the FAQ. **The longer it runs, the more accurate the assets get** |

### Concurrent proposals for one rule

```mermaid
flowchart TD
    A["Proposal A"] --> C["Build each candidate against main"]
    B["Proposal B"] --> C
    C --> D{"Revision, mappings, dependencies and tests pass?"}
    D -->|No| E["Resolve gaps, duplicates or conflicts"]
    D -->|Yes| F{"Verified main still current at merge?"}
    F -->|No| C
    F -->|Yes| N{"Removal detected?"}
    N -->|Yes| O["Human merge only"]
    N -->|No| G["Merge one under branch protection"]
```

[Concurrency and branch protection](docs/decisions/003-concurrent-proposals.md). Several PRs may propose changes to one authoritative definition.

### Knowledge updates after a push to main

```mermaid
flowchart TD
    A["Push to main"] --> B["Trace diff, Base and consumers and retain impact report"]
    INIT["Initialization or baseline changes"] --> AUD{"Check completeness, accuracy and uniqueness against fixtures"}
    AUD -->|Mismatch| K
    AUD -->|Passed| DS
    AUD -->|Unassessed exports| H
    DS -->|Missing direct declaration| K
    DS -->|Suspected dependency on changed Base| DR
    B --> DS["Compare both graphs for FAQ, Skill, scenario and derived Base impacts"]
    DS -->|Broken reference| K
    DS -->|Affected| DR{"Do all PR decisions match the Git changes?"}
    DR -->|Missing or stale| K
    DR -->|Complete| Z
    B --> X{"Removal, migration or unknown history?"}
    X -->|Yes| Y["L3 for the entire PR. Inspect old tests, evaluations and dependencies"]
    Y --> Z["Advice only. A human must merge"]
    X -->|No| T0["Read prior expectations and run the four test combinations"]
    T0 --> TP["Probe changed decisions and test adjacent integer thresholds"]
    TP -->|Evidence gap| K
    TP -->|Passed or outside scope| TA["Check merged PR, issue and independent approval or manual record"]
    TA --> T1{"Discriminating tests and matching acceptance record?"}
    T1 -->|Out of scope| D
    T1 -->|Insufficient evidence| K
    T1 -->|Yes| J["Harness binds AST, entry paths and test results to Git revisions and IDs"]
    J -->|Gaps| K["Warn and block, optionally sync GitHub Issues"] --> H
    J --> U{"Unapproved Base overlap on a function?"}
    U -->|Yes, review enabled| V["Compare rules and code, validate quotes and evidence IDs"]
    V --> W["Record findings by fingerprint and keep the check blocked"]
    W --> H
    U -->|Yes, review disabled| H
    U -->|No| C{"Checks pass and proposals enabled?"}
    C -->|Disabled or no source changes| D["Report only"]
    C -->|Failed checks| H["Manual investigation"]
    C -->|Reproduce fixed template| AC
    C -->|Other incremental changes| E["Draft Base text with evidence IDs"]
    C -->|Same evidence, separate context| R["Derive an independent correction"]
    R --> T{"Compare rule fields, text, IDs and numbers"}
    E --> T
    T -->|Disagree| K
    T -->|Agree| F{"Check semantics and omissions"}
    F -->|Confirmed change but no edit| K
    F -->|Rejected or uncertain| K
    F -->|Approved| AC{"Check every target, leaf test and decision"}
    AC -->|Gap or mismatch| K
    AC -->|Complete| G{"Rerun tests, recompute IDs and verify main"}
    G -->|Failed| H
    G -->|Passed| I{"Highest risk across the PR"}
    I -->|L3 or disabled| H
    I -->|L1 or reviewed L2| P{"Within ceiling, protected and verified?"}
    P -->|No| H
    P -->|Yes| M["Request merge at the verified head SHA"]
```

[Test matrix and business intent](docs/decisions/006-test-first-intent.md) · [ADR 008](docs/decisions/008-reviewed-intent.md) · [ADR 009](docs/decisions/009-branch-evidence.md) · [ADR 010](docs/decisions/010-review-completeness.md) · [ADR 011](docs/decisions/011-baseline-discovery.md) · [Evidence and gap policy](docs/decisions/002-knowledge-evidence.md) · [Configure the workflow](knowledge/INITIALIZE.md). Reporting is the default. Automatic merging requires explicit configuration. Deletions always require a [human merge](docs/decisions/005-manual-deletions.md). See the [risk policy](docs/decisions/004-risk-based-merge.md).

### Four sources of truth plus evaluation: one job each

| Layer | Answers | When it is read | Boundary: what it does not do | Typical failure → remedy |
|---|---|---|---|---|
| **Criteria** | what counts as right, what counts as a problem | always-on rules are injected every turn; the rest is loaded when named — settling a design, computing the required standards before coding, reviewing before an MR | holds no facts (how the system is today belongs to the knowledge base); skills only trigger and route, details are never copied | **not recalled** → every rule hangs on an event that is sure to happen (trigger words, hooks, routing tables) |
| **Static facts** (knowledge base) | what the system is like now: flows, schemas, definitions, boundary contracts, FAQ | checking a PRD, finding background for a design (gate ①), triaging production issues, answering business questions | holds no criteria; content comes only from real questions or real investigations; only the official area may be cited as fact | **goes stale** when code changes → every entry carries evidence anchors, and merged code triggers automatic re-verification |
| **Checkpoints + scenario tools** | what to do now and in what order; what cannot be done | nobody reads them on purpose: they show up at the moment of the action (hooks, CI gates, schedules) | contain no business judgement; hooks are off by default, and a failing hook produces no output and lets the action through instead of blocking the session | **steps don't connect, nothing stops the mistake** → the second occurrence of a mistake becomes a hook or CI gate |
| **Runtime facts** (atomic tools) | runtime facts: logs, databases, monitoring, deploys | triaging alerts, verifying a release, looking up live data | one tool fetches one fact, with no thresholds or judgement; every write goes through a preflight, then a confirmation | **paths break when the platform changes** → tools describe their parameters with `--describe`, and error codes carry the next action |
| **Evaluation** (independent) | has the system got worse | after changing rules, switching models or changing tools | lives outside the system under test; deterministic assertions first, an LLM judge later; an empty suite or a run that did not start never counts as a pass | **regressions go unnoticed** → golden set compared against a baseline; any regression turns it red |

What this repo contains today:

| Layer | Contents here | Status |
|---|---|---|
| Criteria | always-on rules, the fourteen-gate flow, writing / coding / security / performance standards, the design template, the failure-mode ledger | ✅ [`rules/`](rules/always-on.md) · [`docs/`](#documentation-index) · [`skills/`](skills/README.md) |
| Static facts | a public marketing knowledge base as the example (coupons, Gift (free gift), Add-on (add-on purchase), Bundle / Combo (bundle pricing), plus cross-promotion stacking, allocation and stock), anchored to the reference implementation [`examples/promo-engine`](examples/promo-engine/); anchor re-verification gate `knowledge-anchor-check`, structure gate `frontmatter-schema-check`, gate-⑤ backfill hook `knowledge-backfill-nudge` | ✅ [`knowledge/`](knowledge/README.md) (entry point [ROUTING.md](knowledge/ROUTING.md)); CI reports coverage and change impact. Drafting and independent review require configured adapters. |
| Checkpoints + scenario tools | hooks, CI gates guarding the rules themselves, metrics and review-accuracy tools | ✅ [`internal/hooks/`](internal/hooks/) · [`internal/checks/`](internal/checks/) · [`internal/tools/`](internal/tools/) · [`ci/`](ci/) |
| Runtime facts | the atomic-tool contract (`--describe` self-description, one output envelope, error classes with next actions, safety checks before anything else) and two examples: read-only SQL `db-query`, Feishu group messages `lark-messages` | ✅ contract and examples in [`examples/facts/`](examples/facts/README.md); real tools are provided by the user for their own platform |
| Evaluation | the judging engine `harness tool agent-eval` (nine deterministic assertion types, baseline comparison, regression gate, no false greens); seven golden questions for the marketing knowledge assistant with example snapshots and a baseline; how to build an eval set | ✅ [`eval/`](eval/README.md), regression gate wired into CI (it judges synthetic example snapshots, so it only demonstrates the mechanism; it does not measure a live agent); 🚧 LLM judge and automatic feedback from production reviews to come |

The [knowledge design](knowledge/SOURCE_GUIDE.md) assigns each business rule to one Base document backed by implementation code. FAQs and Skills reference that definition. Overlapping code requires review, with unresolved cases escalated to a domain owner.

For knowledge changes, open MRs (including drafts) serve as the staging area. Use `harness tool knowledge-mrs [knowledge-id]` to find related GitLab proposals before investigating a gap and again before submitting. See the [knowledge workflow](docs/process/dev-flow.md) (§⑤).

**Why split by rate of change**: criteria change with experience, facts change with the code, tools change with the platform — three different rhythms.
Mixed together, any change disturbs the other two; kept apart, knowledge self-updates touch only the knowledge base, which is what makes it safe to grant automatic merges to that layer alone.
Evaluation lives outside the system under test as a trust boundary: the party being judged must not be able to edit the judge.

### Six design principles

1. **Single source of truth**: criteria, knowledge, hooks and tools live only in git (every change goes through an MR); the runtime location is a mirror. Any rule is described in exactly one place.
2. **Mechanical triggers over passive recall**: rules are filed by *when* they must apply — skill trigger words, hook events, routing tables; memory holds progress and pointers, never rules.
3. **Evidence discipline**: statements about data, state or history carry the query command or the result rows; "verified" is used only for what actually ran, and inference is labelled as such.
4. **Driven by real mistakes**: no "just in case" rules — each one comes from a real rework; the second occurrence of the same kind of mistake becomes a mechanical gate.
5. **Four layers, dependencies point down**: criteria say how to do it right, knowledge says what things are like now, orchestration says what to call in which scenario, atomic tools fetch one fact and return.
6. **The human/AI boundary is fixed**: three hard stops (design approval / diff review / PRD decisions) belong to people; MRs to business repos are opened, never merged by the AI; business definitions and design intent are never inferred from code behaviour — ask.

## Development flow: fourteen gates from requirement to merge

[`skills/dev-flow`](skills/dev-flow/SKILL.md) is its executable form and loads automatically on requests like "implement this requirement", "fix this bug" or "write the technical design"; the details are in [docs/process/dev-flow.md](docs/process/dev-flow.md).
**The first six gates all come before any code** — if the direction is wrong, writing faster only makes it worse.

```mermaid
flowchart TB
    subgraph P1["Before any code (first six gates)"]
        PRD["PRD gate: question list to product"]:::stop --> B0["⓪ branch: worktree for shared repos"]
        B0 --> S0["①.0 service placement: domain and service first"]
        S0 --> D1["① design: knowledge base + check the code"]:::stop
        D1 --> D2["①.5 design doc: from the template"]
        D2 --> D3["①.6 doc review: independent agent checks facts in code"]
    end
    subgraph P2["Coding and self-checks"]
        C0["②.0 standards list: computed before coding"] --> C1["② code + review: independent agents, two perspectives"]
        C1 --> T1["③ unit tests + performance: a wrong changed line fails a test"]
        T1 --> T2["③.5 five-way consistency: reverse grep"]
        T2 --> T3["③.6 acceptance agent: each criterion checked"]
    end
    subgraph P3["Submit and verify"]
        MR["③.7 open MR: a person reviews the diff"]:::stop --> E1["④ test-environment run: assertions tell old code from new"]
        E1 --> K5["⑤ knowledge backfill"]
    end
    D3 --> C0
    T3 --> MR
    E1 -. "fails: back to ② with logs" .-> C1
    classDef stop stroke:#d9480f,stroke-width:3px
```

The thick orange boxes are the **three hard stops** that wait for a person: after the PRD question list goes out, before coding (design approved), and before deploying (diff reviewed).
The wrap-up always ends with a **three-state table**: every gate is ✅ passed / ⬜ not applicable (with a reason) / 🔴 not done (with a reason) — **if any gate is not done, the work is not "done"**.

### How clarifying questions are produced (PRD gate)

See [docs/process/dev-flow.md §PRD gate](docs/process/dev-flow.md) and [docs/writing/requirement-docs.md](docs/writing/requirement-docs.md):

1. **Create all four documents first**: open questions, technical design, test record, release plan — even empty. Their failure mode is not being wrong, it is not existing at all.
2. **Anchor to the PRD text**: quote it item by item and list the choices the PRD has already settled, so they are not argued again.
3. **Check the PRD against the knowledge base** for four kinds of problem: conflicts with how the system works today, conflicts with decisions already made, places the PRD leaves open where the system branches, and data assumptions that measurement contradicts.
4. **Assess with production data**: can it be done, what does it cost, does it clash with what is live — each answered with numbers (distributions, not totals). A question that only cites code behaviour reads as "an engineer's worry"; one with numbers reads as "a decision to make".
5. **Send the question list to product; do not resolve it yourself.** It is a table people can answer line by line: id · severity (P0 blocking / P1 to confirm / P2 suggestion) · owner · content · suggestion · decision.
   Where the AI can decide from evidence it writes the decision and marks it "can be overturned"; only items that need the other side are left open. Whatever the knowledge base cannot answer is a knowledge gap and goes to gate ⑤.

### When and how the technical design is written (① – ①.6)

- **One-way gate**: until every "blocks development" item in the open-questions list has a decision, **the design body is not written** — an undecided definition rewrites the design, so anything written earlier is written twice.
- **Use the template** ([docs/writing/tech-design-template.md](docs/writing/tech-design-template.md)): the call-chain impact list may not be empty, handling of existing data must be answered, implementation constraints are split into "must follow (with criteria)" and "recommended (with paths)"; cross-service work gets an end-to-end sequence diagram marking each party's change; length matches the size of the change.
- **An independent agent reviews the document**: against the template's self-check table, **checking every factual statement in the code**, and against the reader rules — reviewing only the prose without the code is no review.
- **Re-read the open-questions list before coding**: its decisions outrank the PRD text, because it exists precisely where the PRD was ambiguous or wrong.

### Agent roles

| Stage | Done by | Why |
|---|---|---|
| Design | main session | the design is settled together with a person; definitions agreed in conversation are in no file, so an independent agent cannot see them |
| Design review (①.6) | independent agent | takes design + self-check table + code, gives a verdict per item |
| Coding | main session | — |
| Code review (②) | independent agents, two perspectives | checks item by item against the computed standards list; no padding with style nits |
| Acceptance (③.6) | independent agent | maps each PRD acceptance criterion to the implementation; reports any with no implementation instead of deciding it "may not be needed" |

## Runtime: how this repo reaches the AI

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
| [`knowledge/`](knowledge/README.md) | Static-facts example: a public marketing knowledge base, entered only through [ROUTING.md](knowledge/ROUTING.md) | When routed to |
| [`examples/promo-engine/`](examples/promo-engine/) | Reference implementation of the promotions; knowledge-entry evidence anchors point here | — |
| [`examples/facts/`](examples/facts/README.md) | Runtime-facts example: the atomic-tool contract and two read-only tools | On demand |
| [`eval/`](eval/README.md) | Evaluation layer: golden questions, example snapshots, baseline and how to build the set; the engine is `harness tool agent-eval` | Every pipeline (regression gate) |
| [`config.example.json`](config.example.json) | Config sample: placeholders, except the generic defaults its `_comment` lists; real config lives outside the repo, see [Configuration stays outside the repo](#configuration-stays-outside-the-repo) | — |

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
  `config.json` at the repo root is in `.gitignore` and is only for temporary local overrides; the only thing to share is [`config.example.json`](config.example.json), where everything team-specific is a `<placeholder>` (only generic defaults such as open-source executable names are kept; its `_comment` lists which keys may keep them).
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
         failure-regression-check agent-review-check knowledge-anchor-check knowledge-impact-check; do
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
| `knowledge-impact-check` | Report affected Skills, scenario tools and FAQs. Reject broken or non-official Base references. [knowledge_refs](knowledge/README.md) · [ADR 007](docs/decisions/007-downstream-review.md) |
| `knowledge-anchor-check` | Every `code:` / `test:` evidence anchor in an OFFICIAL knowledge entry points to a file and symbol that exist; each OFFICIAL entry has at least one such anchor |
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
