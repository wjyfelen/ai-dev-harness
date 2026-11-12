# ai-dev-harness

[English](README.md) | **简体中文**

给 Claude Code 用的研发 workflow：**常驻规则 + 流程判据 + skills + hooks + CI 门**。
装上之后，AI 每轮都带着同一套硬规则做事；关键动作发生的那一刻由钩子机械检查；规范本身由 CI 门守着不漂、不死。

## 核心理念

- **抬高下限，不是上限**：一条规范 / 工具 / 关卡值不值得做，只问「它在 AI 产生幻觉的那一次起不起作用」。同一形状的错第二次出现，就升级成机械门。见 [raise-the-floor.md](docs/process/raise-the-floor.md)。
- **可达性**：落地的每样东西都要答得出「AI 在什么时机、通过什么机制看见它」，答不出就是死知识 / 死工具。见 [always-on.md §0.6](rules/always-on.md)。
- **判据可执行**：第一读者是 AI。「要注意 X」等于没写，要写成「出现 A 且 B → 判 C」。见 [ai-facing.md](docs/process/ai-facing.md)。

## 架构

### 四层载体：什么时候、靠什么机制被 AI 看见

```mermaid
flowchart TB
    subgraph Repo["本仓（只有机制与占位示例）"]
        R["rules/always-on.md<br/>常驻硬规则"]
        D["docs/<br/>流程 / 编码 / 安全 / 性能细则"]
        S["skills/<br/>可执行流程"]
        B["cmd/harness<br/>唯一 Go 二进制"]
    end

    subgraph Local["使用者本机（仓外，不提交）"]
        CM["~/.claude/CLAUDE.md<br/>@ 导入一行指针"]
        ST["~/.claude/settings.json<br/>钩子注册 + HARNESS_HOME"]
        SK["~/.claude/skills/<br/>软链"]
        CF["~/.claude/hooks-config.json<br/>实际配置；凭证只走环境变量"]
    end

    CC(["Claude Code 会话"])

    B -- "harness install --apply" --> CM
    B -- "harness install --apply" --> ST
    B -- "harness install --apply" --> SK

    CM -- "每轮注入" --> CC
    SK -- "触发词命中时加载" --> CC
    R -. "点名加载" .-> D
    S -. "点名加载" .-> D
    CC -- "工具调用前后 / 回合结束" --> HK["harness hook &lt;名&gt;"]
    HK -- "读" --> CF
    HK -- "拦截 / 提醒 / 放行" --> CC

    subgraph CI["CI（GitLab / GitHub Actions）"]
        GT["go vet · go test -race · staticcheck · gocyclo"]
        CK["harness check &lt;门&gt;<br/>死链 · 表格 · 凭证 · 禁用词 · 注册表一致性 …"]
    end
    Repo -- "每次 push" --> CI
```

| 载体 | 何时可见 | 由谁保证可达 |
|---|---|---|
| 常驻规则 `rules/` | 每轮注入 | `harness install` 写入的 `@` 指针 |
| skills | 触发词命中 | `harness install` 的软链 + `skills-registry-check` |
| 细则 `docs/` | 被规则 / skill / 钩子点名 | `link-check` + `spec-reachability`（无入口即死知识） |
| 钩子 | 动作发生那一刻 | settings.json 注册 + `registry-check`（有测试、在文档登记、不绕注入点） |
| CI 门 | 每次 pipeline | 两份 CI 配置都挂上，否则 `registry-check` 判红 |

### 一次钩子调用

```mermaid
sequenceDiagram
    participant CC as Claude Code
    participant H as harness hook 名
    participant CFG as internal/config
    participant EX as sysexec / gitlab 注入点
    CC->>H: stdin：事件载荷（工具名、参数、会话记录路径）
    H->>CFG: 读配置（环境变量 → 配置文件 → 空）
    alt 钩子未在 enabled 里开启 / 依赖未配置
        H-->>CC: 零输出，exit 0（放行）
    else 已开启
        H->>EX: 需要时调用外部命令 / GitLab API
        Note over EX: 只发往 gitlab.url（仅配置文件）的主机，只许 https，<br/>origin 不是该主机则不发请求
        EX-->>H: 结果
        H-->>CC: 拦截（deny / exit 2 + 原因）或提醒，或放行
    end
    Note over H: 任何 panic 被兜住：零输出放行，<br/>坏钩子不能卡住会话
```

### 典型场景

以下钩子都需先在配置里开启（`enabled`），并配好各自依赖的命令；没开或没配时一律零输出放行。

**场景一：提交 Go 改动——没测、复杂度超标，commit 被拦下**

```mermaid
sequenceDiagram
    autonumber
    participant AI as Claude Code
    participant PT as pkg-test-coverage-guard
    participant QG as quality-gate-guard
    participant G as git / go / gocyclo
    AI->>AI: Edit internal/foo/bar.go
    AI->>PT: PreToolUse:Bash「git commit」
    PT->>G: git diff --cached → 改动的 Go 包
    PT->>PT: 查本会话记账：有没有晚于最后修改、不带 -run 的 go test 覆盖 internal/foo
    PT-->>AI: deny：internal/foo 改后没跑过整包测试
    AI->>G: go test ./internal/foo/...
    Note over PT: PostToolUse:Bash 记账：internal/foo 已测
    AI->>QG: PreToolUse:Bash「git commit」（再试）
    QG->>G: gocyclo / dupl 比对改动前后
    alt 新函数圈复杂度 > 10 或重复率升高
        QG-->>AI: deny：列出超标函数与数值
        AI->>AI: 拆函数后重新 commit
    else 达标
        QG-->>AI: 放行
        AI->>G: git commit 成功
    end
```

**场景二：push 之后想收尾——流水线没绿，不许说「做完了」**

```mermaid
sequenceDiagram
    autonumber
    participant AI as Claude Code
    participant PG as pipeline-green-guard
    participant GL as GitLab API（gitlab.url）
    AI->>AI: git push origin feature/x
    AI->>PG: PostToolUse:Bash
    PG->>PG: 解析 push 命令 → 记下 仓 / 分支 / sha
    AI->>PG: Stop（准备回复「已完成」）
    alt origin 不在 gitlab.url 主机上
        PG-->>AI: 放行，不发任何请求（token 不外发）
    else origin 是配置的 GitLab
        PG->>GL: 查该 sha 的全部流水线 + MR 可合性
        GL-->>PG: 状态
        alt 每条都 success 且无冲突
            PG-->>AI: 放行
        else running / failed / 查不到
            PG-->>AI: 拦收尾：列出哪条不绿，「查不到 ≠ 绿」
            AI->>AI: 等流水线 / 修红 / 修查询通道后再收尾
        end
    end
```

**场景三：被追问一句就推翻自己——回合结束时被拦**

```mermaid
sequenceDiagram
    autonumber
    participant U as 用户
    participant AI as Claude Code
    participant SR as self-retraction-guard
    U->>AI: 「为什么不适用？」（纯追问，无新事实）
    AI->>AI: 起草回复：「我之前错了，应该改成……」
    AI->>SR: Stop
    SR->>SR: 读会话记录：本轮有撤回措辞？触发消息是纯追问？
    alt 撤回 + 纯追问 + 本会话还没拦过
        SR-->>AI: 拦收尾：对方给的哪条新事实推翻了原结论？
        AI-->>U: 先补上原结论的理由，结论不变
    else 对方给了新事实或明确纠错
        SR-->>AI: 放行
    end
```

## 目录结构

| 路径 | 是什么 | 何时生效 |
|---|---|---|
| [`rules/`](rules/always-on.md) | 常驻硬规则，经 `~/.claude/CLAUDE.md` 的 `@` 导入**每轮注入** | 每轮 |
| [`docs/`](#文档索引) | 流程、编码、安全、性能、写作等细则；由规则 / skill / 钩子在需要时点名加载 | 被点名时 |
| [`skills/`](skills/README.md) | 规范的可执行形态（需求开发流程、文档写作、排查类 skill），命中触发词自动加载 | 触发词命中 |
| [`cmd/harness`](cmd/harness/) | 唯一的二进制：`harness hook` / `check` / `tool` / `install` / `list` | — |
| [`internal/hooks/`](internal/hooks/) | Claude Code 钩子：工具调用前后 / 回合结束时机械检查，拦截或提醒。清单见 [docs/dev/hooks.md](docs/dev/hooks.md) | 动作发生那一刻 |
| [`internal/checks/`](internal/checks/) | 守规范仓自身的 CI 门（死链、表格、凭证、本机路径、注册表一致性等），见下文 [CI](#ci) | 每次 pipeline |
| [`internal/tools/`](internal/tools/) | workflow 自身的工具：度量、review 准确率闭环、可达性与引用核验。清单见 [docs/dev/tools.md](docs/dev/tools.md) | 手动 / 定时 |
| `internal/{config,gitlab,sysexec,…}` | 共享层：配置、带 token 的请求出口、外部命令注入点、测试夹具等；Go 开发约定见 [docs/dev/porting.md](docs/dev/porting.md) | — |
| [`config.example.json`](config.example.json) | 全占位的配置样例；实际配置放仓外，见 [配置放仓外](#配置放仓外) | — |

## 快速开始

前置：Go ≥ 1.22、git。

```sh
git clone <本仓地址> <dir>/ai-dev-harness && cd <dir>/ai-dev-harness
go install ./cmd/harness          # 装到 $(go env GOPATH)/bin；或 go build -o <路径>/harness ./cmd/harness
harness install                   # 预演：列出要做什么，不写任何文件
harness install --apply           # 安装 / 对齐（幂等，可重复跑；改 settings.json 前先备份）
harness install --check           # 只体检：缺什么就列出来并 exit 1
harness list                      # 全部钩子 / 门 / 工具与注册的 事件:matcher
```

`harness install` 做三件事：在 `~/.claude/CLAUDE.md` 加一行 `@<本仓>/rules/always-on.md`；按注册表把已实现钩子以
`"<harness 二进制>" hook <名>` 合并进 `~/.claude/settings.json`（同时写入 `env.HARNESS_HOME`）；
把 `skills/<名>/` 软链到 `~/.claude/skills/`。Claude 配置目录可用 `CLAUDE_CONFIG_DIR` 覆盖，二进制位置用 `--bin <路径>` 指定。
钩子装上后**默认全部关闭**，在配置里逐个开启（见 [docs/dev/hooks.md](docs/dev/hooks.md#钩子清单)）。改了钩子代码要重新 `go install`。

## 配置

**一切外部调用都来自配置**：代码托管 API、IM 通知（IM 当前内置飞书，钉钉、企业微信等见 [接入指引](docs/dev/adding-an-im.md)）、指标落地、agent CLI 的起法、git 远端、被调用的外部命令，以及扫描的目录 / 路径约定。
源码里不写死。钩子（`harness hook`）、门（`harness check`）、工具（`harness tool`）读**同一套**配置：

- 读取逻辑：[`internal/config`](internal/config/)；外部命令只经 `internal/sysexec` 注入点，带 token 的请求只经 [`internal/gitlab`](internal/gitlab/)
  （`harness check registry-check` 机械禁止钩子 / 门 / 工具绕过它们直接 `os/exec`、`net/http`、`os.Getenv`）。
- 取值顺序：环境变量 > 配置文件（`$HARNESS_HOOKS_CONFIG` → `$HARNESS_HOME/config.json` → `~/.claude/hooks-config.json`）> 空。
  **只读取 `HARNESS_*` 环境变量**（外加 `HOME`、`PATH`、`CLAUDE_CONFIG_DIR` 与 `gitlab.tokenEnv` 指名的变量）；`NOTIFY_CMD` 这类别的名字设了也不读。
  配置文件从 [`config.example.json`](config.example.json) 复制。
- **空 = 该能力关闭**：钩子零输出放行，工具 / 门打印「⏭ 未配置 …，跳过」后正常退出。钩子另有总开关 `enabled`，默认全关。
- **凭证不写进配置文件**，只走环境变量。
- **GitLab**：地址只来自配置文件的 `gitlab.url`（不接受环境变量；项目内的配置文件里的 `gitlab` 段会被忽略）；
  token 只来自 `gitlab.tokenEnv` 指名的变量（没写 tokenEnv 时默认 `GITLAB_TOKEN`；写了就不回退 `GITLAB_TOKEN`）。见 [hooks.md §GitLab 接入](docs/dev/hooks.md#gitlab-接入)。

外部命令的统一写法：环境变量 `HARNESS_CMD_<NAME>`（大写，`-` 换成 `_`）或配置键 `commands.<name>`。

| 环境变量 | 配置键 | 谁用 | 含义 |
|---|---|---|---|
| `HARNESS_HOME` | — | 全部 | 本仓根；`harness install --apply` 会写进 settings.json 的 `env` |
| `HARNESS_HOOKS_CONFIG` | — | 全部 | 配置文件路径（设了就只读它） |
| `HARNESS_HOOKS_ENABLE` | `enabled` | 钩子 | 开启哪些钩子（逗号分隔或 `all`）；默认全关 |
| `HARNESS_STATE_DIR` | `stateDir` | 钩子、工具 | 状态 / 报告目录；没配 → 带状态的钩子与写报告的工具跳过 |
| `HARNESS_SESSION_LOG_DIR` | `sessionLogDir` | 工具 | 本机 agent 会话记录目录 |
| `HARNESS_CMD_GIT` | `commands.git` | 钩子、工具 | git 可执行文件 |
| `HARNESS_GIT_REMOTE` / `HARNESS_DEFAULT_BRANCH` | `gitRemote` / `defaultBranch` | 钩子、工具 | 远端名与默认分支（钩子没配远端用 `origin`；工具没配 = 不 fetch） |
| —（URL 不读环境变量）/ `gitlab.tokenEnv` 指名的变量（默认 `GITLAB_TOKEN`） | `gitlab.url` / `gitlab.tokenEnv` | 钩子、工具 | 查流水线、开 MR、统计 MR 标记；只许 https，token 只进请求头，只发往 `gitlab.url` 的主机 |
| `HARNESS_CMD_CLAUDE` / `HARNESS_CLAUDE_ARGS` | `commands.claude` / `claudeArgs` | 工具 | agent CLI 与参数 |
| `HARNESS_NOTIFY_CMD`（或 `HARNESS_CMD_NOTIFY`） | `commands.notify` | 工具 | 通知命令（`sh -c`，正文走 stdin）；发到哪个 IM 由这条命令决定（内置飞书，钉钉、企业微信等见 [adding-an-im.md](docs/dev/adding-an-im.md)）。没配 = 不发 |
| `HARNESS_METRICS_SINK_CMD`（或 `HARNESS_CMD_METRICS_SINK`） | `commands.metrics-sink` | 工具 | 指标落地命令（`sh -c`，一行 JSON 走 stdin）。没配 = 不发 |
| `HARNESS_DENY_WORDS_FILE` | — | `harness check deny-words-check` | 仓外禁用词表路径；没配 = 本门跳过（见下节） |
| `HARNESS_AGENT_KEEP_ENV` | `keepEnv` | 工具 | agent 子进程环境白名单（`PATH`、`HOME`、`LANG` 等）之外额外保留的变量，如 agent CLI 登录用的变量；GitLab token 列进来也永不传递 |
| `HARNESS_AGENT_CALL_PATTERN` | — | `harness check agent-review-check` | 追加团队自己的 agent CLI 名（正则）；内置认 `claude` 与 `AgentCLI(` |
| `HARNESS_DIAGRAM_DIR` | — | `harness check diagram-check` | 要求配图的文档目录，默认 `docs` |
| `CLAUDE_CONFIG_DIR` | — | `harness install` | Claude 配置目录，默认 `~/.claude` |

钩子专属的键（仓名单、命令识别正则、部署 / 查询命令形态等）见 [docs/dev/hooks.md](docs/dev/hooks.md#配置) 的配置表；
工具专属的键（`HARNESS_REVIEW_*`、`HARNESS_TRV_*`、`HARNESS_METRICS_GITLAB_PROJECTS` 等）见 [docs/dev/tools.md](docs/dev/tools.md#配置与钩子同一套)。

查库 / 查日志 / 查监控 / 部署这类原子能力因团队而异，不在本仓；按 [tooling-layers.md](docs/process/tooling-layers.md) 的分层接你们自己的实现，
并在 [capabilities.md](docs/process/capabilities.md) 登记入口。规则、细则与 skill 只写「运行 capabilities.md 里登记的 <能力名> 入口」，
具体命令只出现在 capabilities.md。

## 配置放仓外

本仓只带**机制与示例**，不带任何实际配置值；文档和示例里出现的值一律是 `<placeholder>`。

- **实际配置放仓外**：`~/.claude/hooks-config.json`（或用 `HARNESS_HOOKS_CONFIG` 指向的其他仓外路径），不提交。
  仓根的 `config.json` 已在 `.gitignore` 里，只作本机临时覆盖用；要共享的只有 [`config.example.json`](config.example.json) 这份全占位的样例。
- **团队私有的名单与坐标**（仓名单、能力入口、表格坐标、通知渠道等）同样放仓外配置，规范里只写「从配置读」。
- **凭证只走环境变量**，不进任何配置文件。
- **CI 私有变量 `HARNESS_DENY_WORDS_FILE`**：指向一个仓外的禁用词文件（如原组织名、内部系统名），由 CI 平台的私有 / 受保护变量注入
  （GitLab：Settings → CI/CD → Variables，类型选 **File**；GitHub：仓库 secret，workflow 里落成临时文件再把路径交给本变量）。
  词表格式：一行一个正则（POSIX ERE 写法，按 RE2 编译），`#` 开头为注释，空行忽略，不分大小写（以 [`internal/checks/deny_words_check`](internal/checks/deny_words_check/) 的包注释为准）。
  `harness check deny-words-check` 读它扫全仓，命中即红，且只报「文件:行号 + 词表第几条」、不打印词本身；没配则打印跳过。
  禁用词表本身不能进仓——表里的词就是要防的泄露。

## CI

[`.gitlab-ci.yml`](.gitlab-ci.yml) 与 [`ci/github-actions/checks.yml`](ci/github-actions/checks.yml) 是等价的两份（后者是 GitHub Actions 模板：复制到 `.github/workflows/checks.yml` 即启用；推送 workflow 文件需要令牌带 `workflow` 权限），加 / 删门时两边同步改。
两份都只跑 Go 步骤：gofmt + `go vet`、`go test -race`、`staticcheck`、`gocyclo -over 10`，再逐个跑 `harness check <门> .`。
门的自检就是各自包里的 `_test.go`（带 `@positive-control:` 阳性对照），由 `go test` 跑；`harness check` 只做真检查。
钩子「默认关闭 + token 不外发」的回归是 [`internal/hooks/all/defaultoff_test.go`](internal/hooks/all/defaultoff_test.go)，也在 `go test` 里。本地跑一遍：

```sh
gofmt -l cmd internal && go vet ./... && go test -race -count=1 ./...
go run ./cmd/harness list                                   # 全部门名
for g in registry-check frontmatter-schema-check prose-length-check author-voice-check diagram-check \
         skills-registry-check secret-scan deny-words-check local-path-check link-check table-check \
         failure-regression-check agent-review-check; do
  go run ./cmd/harness check "$g" . >/dev/null 2>&1 && echo "ok  $g" || echo "RED $g"
done
HARNESS_CMD_GIT=git go run ./cmd/harness tool spec-reachability --ref HEAD   # 读 HEAD 的 blob；仓库还没有提交时打印「跳过」
```

| 门（`harness check <名>`） | 查什么 |
|---|---|
| `registry-check` | 注册表一致性：每个钩子 / 门 / 工具有包、有带阳性对照的测试、不绕注入点、门挂进 CI、钩子 / 工具在 [hooks.md](docs/dev/hooks.md) / [tools.md](docs/dev/tools.md) 登记、命令正则认 `VAR=x` 前缀 |
| `link-check` | markdown 仓内相对链接与 wikilink 断链 |
| `table-check` | markdown 表格列数：表头 / 分隔行 / 数据行一致 |
| `secret-scan` | 结构化凭证格式（只报位置不报内容） |
| `deny-words-check` | 仓外词表里的词不许出现在本仓（`HARNESS_DENY_WORDS_FILE`） |
| `local-path-check` | 写死本机路径（绝对 home 路径 + 可选 `.local-path-deny`） |
| `frontmatter-schema-check` | 知识条目 frontmatter 的列表项挂在列表型键下 |
| `diagram-check` | `flow-*.md` / `state-*.md` 必须带 mermaid 图 |
| `prose-length-check` | 对外 HTML 页面单个 `<p>` 不超过 220 字 |
| `author-voice-check` | 对外 HTML 文档里不许有作者视角内容 |
| `skills-registry-check` | `skills/` 目录与各处 skill 登记逐名一致 |
| `failure-regression-check` | [失败形状台账](docs/process/failure-mode-patterns.md) 声称已落地的钩子 / 门在注册表里仍是已实现项 |
| `agent-review-check` | 起 agent 的调用点（Go：经 `sysexec` / `exec.Command` 起 agent CLI，含包装函数的调用处）必须标 `@agent-role`，起草腿必须配复核腿 |

新增门必须挂进两份 CI 配置，否则 `registry-check` 判红；新增 md 必须能从 README（`README.md` / `README.zh-CN.md`）、`rules/` 或 `skills/` 链到，
否则 `harness tool spec-reachability` 判为死知识。

## 文档索引

**常驻与流程**

| 文档 | 内容 |
|---|---|
| [rules/always-on.md](rules/always-on.md) | 常驻硬规则（每轮注入） |
| [docs/process/ai-facing.md](docs/process/ai-facing.md) | 本体系的定位：面向 AI，不面向人 |
| [docs/process/raise-the-floor.md](docs/process/raise-the-floor.md) | 本体系的目标：抬高 AI 交付的下限 |
| [docs/process/dev-flow.md](docs/process/dev-flow.md) | 需求开发关卡流程 |
| [docs/process/change-scope.md](docs/process/change-scope.md) | 改动范围纪律 |
| [docs/process/not-doing.md](docs/process/not-doing.md) | 取证后确认不做的清单 |
| [docs/process/failure-mode-patterns.md](docs/process/failure-mode-patterns.md) | 失败形状模式库与升级账本 |
| [docs/process/incident-triage.md](docs/process/incident-triage.md) | 线上 / 测试环境问题定位套路 |
| [docs/process/capabilities.md](docs/process/capabilities.md) | 能力目录：我要做什么 → 走哪个入口 |
| [docs/process/tooling-layers.md](docs/process/tooling-layers.md) | 工具层 / 方法编排层分层原则 |
| [docs/process/reproducible.md](docs/process/reproducible.md) | 可复制判据：交付给别人用的东西怎么算做到了 |
| [docs/process/review-layers.md](docs/process/review-layers.md) | 代码评审规范的三层结构 |
| [docs/process/review-memory.md](docs/process/review-memory.md) | 评审记忆：按仓沉淀、带生命周期的 review 判据 |
| [docs/process/review-accuracy.md](docs/process/review-accuracy.md) | Review 准确率：打标签 / 起草 / 复核的判据 |

**编码、架构、数据库**

| 文档 | 内容 |
|---|---|
| [docs/code/engineering-practices.md](docs/code/engineering-practices.md) | 工程实践补充 |
| [docs/code/go-style.md](docs/code/go-style.md) | Go 代码规范 |
| [docs/code/api-validation.md](docs/code/api-validation.md) | API 参数校验 |
| [docs/code/api-update-pattern.md](docs/code/api-update-pattern.md) | 更新接口的写库模式（先内存比对） |
| [docs/code/wire-contract.md](docs/code/wire-contract.md) | 对外协议字段：命名与锁定 |
| [docs/architecture/layering.md](docs/architecture/layering.md) | 分层与逻辑收拢 |
| [docs/database/table-design.md](docs/database/table-design.md) | MySQL 表设计约定 |

**安全**

| 文档 | 内容 |
|---|---|
| [docs/security/README.md](docs/security/README.md) | 安全规范总览 |
| [docs/security/authz.md](docs/security/authz.md) | 鉴权与越权 |
| [docs/security/data-boundary.md](docs/security/data-boundary.md) | 数据边界（水平越权） |
| [docs/security/input-output.md](docs/security/input-output.md) | 输入校验与输出泄露 |
| [docs/security/secrets.md](docs/security/secrets.md) | 凭证与敏感信息 |
| [docs/security/pii-in-logs.md](docs/security/pii-in-logs.md) | 个人信息不进日志 |
| [docs/security/dependencies.md](docs/security/dependencies.md) | 依赖与供应链 |

**性能与运维**

| 文档 | 内容 |
|---|---|
| [docs/performance/checklist.md](docs/performance/checklist.md) | 性能自查清单 |
| [docs/performance/evidence.md](docs/performance/evidence.md) | 性能取证手段谱系 |
| [docs/performance/gates.md](docs/performance/gates.md) | 性能机械门禁 |
| [docs/ops/test-env-verify-criteria.md](docs/ops/test-env-verify-criteria.md) | 测试环境验证：判据与盲区 |
| [docs/ops/release-order.md](docs/ops/release-order.md) | 上线顺序 |
| [docs/ops/log-governance.md](docs/ops/log-governance.md) | 日志治理 |

**写作**

| 文档 | 内容 |
|---|---|
| [docs/writing/writing.md](docs/writing/writing.md) | 调研 / 复盘类文档写法 |
| [docs/writing/tech-design-template.md](docs/writing/tech-design-template.md) | 技术方案模版 |
| [docs/writing/requirement-docs.md](docs/writing/requirement-docs.md) | 需求文档结构 |
| [docs/writing/api-protocol.md](docs/writing/api-protocol.md) | 接口协议在文档中怎么列 |
| [docs/writing/lark-editing.md](docs/writing/lark-editing.md) | 飞书适配示例：文档块编辑规程 |
| [docs/writing/lark-messaging.md](docs/writing/lark-messaging.md) | 飞书适配示例：IM 群消息回复规程 |
| [docs/dev/adding-an-im.md](docs/dev/adding-an-im.md) | 接入其他 IM / 文档平台：钉钉、企业微信 |

**Skills、钩子、工具与开发约定**

| 文档 | 内容 |
|---|---|
| [skills/README.md](skills/README.md) | skill 清单、触发语与安装 |
| [docs/dev/hooks.md](docs/dev/hooks.md) | 钩子清单、安装、配置键全表、写新钩子的约定 |
| [docs/dev/tools.md](docs/dev/tools.md) | 工具清单与配置 |
| [docs/dev/porting.md](docs/dev/porting.md) | Go 开发约定 |
