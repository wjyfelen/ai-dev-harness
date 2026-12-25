# 工程钩子

把「可确定性判定」的失效形状放到**动作发生那一刻**去判，而不是等 AI 想起来去翻规范。

暴露点四档：`文档`（等人想起来）< `review 清单`（提 MR 前）< `单测`（跑测试时）< **`工程钩子`（动作发生那一刻）**。
钩子是最后一档。判据见 [rules/always-on.md](../../rules/always-on.md) §0.5「抬高下限」、§0.6「可达性」。

实现全部是 Go：每个钩子一个包 `internal/hooks/<名字把 - 换成 _>/`，经唯一的二进制 `harness hook <名>` 运行（stdin = Claude Code 钩子载荷）。清单以 `harness list` 为准，本页与它逐名一致（`harness check registry-check` 机械检查每个钩子名在本页出现）。

## 🔴 拦截理由是写给 AI 的 prompt，不是给人的报错

钩子的输出会**直接进 AI 的上下文**，读完就要决定下一步。

| ❌ 给人的报错 | ✅ 给 AI 的 prompt |
|---|---|
| 「参数不合法」 | 「缺 `Review-Found: N`——它是②关的唯一数据源；**把这一行加进描述文件再重跑**」 |
| 「检查失败」 | 「这些目录的 .go 改了，但本会话没有一次晚于最后修改的 lint；**跑这条命令再提**」 |
| 「无数据」 | 「查不到流水线状态（token 缺失），**不是绿**；先修查询通道再判定」 |

三条判据，写新钩子时逐条过：

1. **说清接下来做什么**，不是「你错了」——AI 拿到 deny 就要选下一步动作，没有动作它只会重试
2. **区分「查不到」与「没有」**——这两件事对 AI 长得一模一样，静默当成「没有」就是假绿
3. **带上判据出处**（哪条规范），让 AI 能自己去读细则

还有一条给写钩子的人：**AI 不会「觉得不对劲然后停下来」**。判据要能机械触发（deny / 提醒 / 带阳性对照的测试），
指望「读到了就会照做」的，等于没做。

## 钩子清单

🔴 **全部钩子默认关闭。** 没在配置里显式开启的钩子：不判定、零输出、exit 0——装上就跑不会拦任何人。
开启方式（二选一，环境变量优先）：

```jsonc
// ~/.claude/hooks-config.json（或 $HARNESS_HOOKS_CONFIG 指向的文件）
{ "enabled": { "bash-content-guard": true, "pipeline-green-guard": true } }   // "*": true = 全开，单个写 false 再关掉
```

```bash
export HARNESS_HOOKS_ENABLE=bash-content-guard,pipeline-green-guard   # 或 all
```

名字就是 `harness list` 里的钩子名。测试（`go test ./...`）直接构造配置，不受开关影响。

档位（按「对 AI 的实际效果」分，与代码里的退出方式一致）：
- **deny** = PreToolUse 拦下这次工具调用；**拦一次** = 第一次拦、原样重跑放行（防死锁）。
- **拦收尾** = Stop 时 exit 2：这一轮不能结束，stderr 作为下一步要处理的事交给 AI（各自带「最多几次」的上限）。
- **提醒** = PostToolUse 时 exit 2 + stderr：动作已经执行完，不拦，只把判据推进上下文。
- **记录** = exit 0 + stderr：只在 Claude Code 的详细输出里可见，不进模型上下文。

### 拦截类（deny / 拦一次 / 拦收尾）

| 钩子 | 事件 | 判据（一句话） | 档位 |
|---|---|---|---|
| [`bash-content-guard`](../../internal/hooks/bash_content_guard/) | PreToolUse:Bash | `--content/--body/-m` 等内容参数的**双引号值**里出现反引号或 `$(` → 会被 shell 先执行 | deny |
| [`exit-code-pipe-guard`](../../internal/hooks/exit_code_pipe_guard/) | PreToolUse:Bash | 管道之后读 `$?`，或 `$?` 前紧挨一条 echo → 读到的不是目标命令的退出码 | deny |
| [`credential-regex-guard`](../../internal/hooks/credential_regex_guard/) | PreToolUse:Bash | 用字符类正则从文本里截凭证（`glpat-[…]`、`sk-[…]`…）→ 截出残缺凭证，401 被误读成过期 | deny |
| [`git-branch-guard`](../../internal/hooks/git_branch_guard/) | PostToolUse:Write\|Edit 记账<br>PreToolUse:Bash 判定 | commit 时当前分支 ≠ 改文件时的分支；或在共用仓（`sharedRepos`）主工作区直接 commit | 拦一次 |
| [`consistency-grep-guard`](../../internal/hooks/consistency_grep_guard/) | PreToolUse:Bash（`git commit`） | 本次删掉的结论词 / 旧常量值，在当前仓或附加仓（`consistencyExtraRepos`）别处还在 | 拦一次 |
| [`rule-reachability-guard`](../../internal/hooks/rule_reachability_guard/) | PreToolUse:Bash（`git commit`） | 往规则仓 `.md` 新增判据，却没写它「什么时机、什么机制被看见」 | 拦一次 |
| [`mockey-gcflags-guard`](../../internal/hooks/mockey_gcflags_guard/) | PreToolUse:Bash | 依赖 mockey 的 Go 仓里裸跑 `go test`（没带 `-gcflags`）→ 打桩失效，FAIL 是假的 | deny |
| [`pkg-test-coverage-guard`](../../internal/hooks/pkg_test_coverage_guard/) | PostToolUse:Bash 记账<br>PreToolUse:Bash 判定 | commit 时，改过的 Go 包没有一次「不带 `-run`、覆盖到它、晚于最后修改」的 `go test` | deny |
| [`go-lint-guard`](../../internal/hooks/go_lint_guard/) | PostToolUse:Bash 记账<br>PreToolUse:Bash 判定 | commit 时，改过的目录没有一次晚于最后修改的 `golangci-lint`（没装则放行并提示；仓没配置则放行） | deny |
| [`quality-gate-guard`](../../internal/hooks/quality_gate_guard/) | PreToolUse:Bash（`git commit`） | 新增函数圈复杂度 >10、改过的函数复杂度变高、增量重复率 ≥3% 或整体重复率变高；`gocyclo` / `dupl` 没装则放行并提示 | deny |
| [`switch-default-guard`](../../internal/hooks/switch_default_guard/) | PreToolUse:Bash（`git commit`） | 本分支碰过的 Go switch 没有 `default`，或 `default` 空着（进程内用 `go/ast` 分析，不需要 Go 工具链） | deny |
| [`perf-selfcheck-guard`](../../internal/hooks/perf_selfcheck_guard/) | PostToolUse:Bash 记账<br>PreToolUse:Bash 判定 | diff 新增读库 / 外呼 / DDL，而本会话没跑过取数（`measureTools` / EXPLAIN），或新 SQL 涉及的表没逐表验过；单条 SQL JOIN ≥3 直接拦 | deny |
| [`pii-log-guard`](../../internal/hooks/pii_log_guard/) | PreToolUse:Edit\|Write | 新增的日志调用同一行里，PII 字段名（邮箱 / 手机号…）以裸值传入 | deny |
| [`review-agent-guard`](../../internal/hooks/review_agent_guard/) | PreToolUse:Bash（`git push`） | 本会话改了非测试 Go 文件要推，却没起过独立 reviewer（配了 `reviewChecklistMark` 时还要求 prompt 里贴了清单原文） | deny |
| [`mr-marker-guard`](../../internal/hooks/mr_marker_guard/) | PreToolUse:Bash | 新建 MR 的描述缺 `Review-Found: N`（线上修复还缺 `Escaped: N`），或该分支 HEAD 的流水线不是绿的（后一条只在接入 GitLab 时判） | deny |
| [`deploy-preflight-guard`](../../internal/hooks/deploy_preflight_guard/) | PreToolUse:Bash | 本会话没查过目标共享测试环境现状就执行部署命令（`deployCommandPattern`；**没配则不生效**） | 拦一次 |
| [`pipeline-green-guard`](../../internal/hooks/pipeline_green_guard/) | PostToolUse:Bash 记账<br>Stop 判定 | 本会话推过的 sha，**每一条**流水线都要 success、MR 无冲突；running / 查不到都不算绿；origin 不在 `gitlab.url` 主机上的仓不管 | 拦收尾（同一 sha 最多 3 次） |
| [`mr-mergeable-nudge`](../../internal/hooks/mr_mergeable_nudge/) | PostToolUse:Bash 记账<br>Stop 判定 | 本会话推过的分支上的 MR 有冲突 / head_pipeline 红 / 还在跑 | 拦收尾（同一批只拦一次） |
| [`index-sync-guard`](../../internal/hooks/index_sync_guard/) | Stop | memory 条目改了 `MEMORY.md` 索引没跟；知识仓草稿目录（`draftDir`）下建了草稿没登记索引 | 拦收尾（一会话一次；`stop_hook_active` 时不拦） |
| [`self-retraction-guard`](../../internal/hooks/self_retraction_guard/) | Stop | 本轮撤回了自己的结论，而触发它的只是一句纯追问（无新事实、非明确纠错） | 拦收尾（同一次只拦一次） |
| [`review-memory-nudge`](../../internal/hooks/review_memory_nudge/) | Stop | 用户说「记住」或否掉 review 结论，而本轮没写任何评审落点文件 | 拦收尾（同一句只拦一次） |
| [`correction-closure-nudge`](../../internal/hooks/correction_closure_nudge/) | SessionStart 记起点<br>Stop 判定 | 本轮用户消息像在纠错，而失效模式台账（`ledgerPath`）一个字没动 | 拦收尾（一会话一次） |
| [`knowledge-backfill-nudge`](../../internal/hooks/knowledge_backfill_nudge/) | PostToolUse:Bash / `mcp__.*` 记账<br>Stop 判定 | 本轮跑了 ≥3 次调查类查询，而知识仓（`knowledgeRepo`）一个字没动；顺带落知识库命中率度量 | 拦收尾（一会话一次） |
| [`stale-branch-answer-nudge`](../../internal/hooks/stale_branch_answer_nudge/) | PostToolUse:Read\|Grep\|Bash 记账<br>Stop 判定 | 读了停在非主干分支的业务仓工作区，全程没用 `git show origin/<主干>:` | 拦收尾（一会话一次） |

### 提醒类

| 钩子 | 事件 | 判据（一句话） | 档位 |
|---|---|---|---|
| [`effect-verify-guard`](../../internal/hooks/effect_verify_guard/) | PostToolUse:Bash | 刚做了 push / 提 MR / 合 MR / 部署 / 查库 / 改配置 → 推一张「❌ 不算数 / ✅ 要看的」表 | 提醒 |
| [`incident-ref-guard`](../../internal/hooks/incident_ref_guard/) | PostToolUse:Bash | 先查了日志、后拿 `origin/master` 当代码依据，全程没取事发版本（`logCommandPattern` 没配则不生效） | 提醒（一会话一次） |
| [`mr-sha-guard`](../../internal/hooks/mr_sha_guard/) | PostToolUse:Bash | push 改了开着的 MR 的 sha（必须告诉用户）；或 MR 已合 / 已关后还往该分支推（commit 搁浅） | 提醒 |
| [`memory-rule-placement-nudge`](../../internal/hooks/memory_rule_placement_nudge/) | PostToolUse:Write\|Edit | 往 memory 写 `type: feedback` + 无条件措辞 → 这是行为准则，该进规范仓 | 提醒 |
| [`delivery-reachability-guard`](../../internal/hooks/delivery_reachability_guard/) | Stop | 本轮写了钩子却没注册、写了 CI 门却没挂 job、memory 指针指向 main 上没有的文件、规则仓 MR 没合 | 记录 |

每个钩子包的包注释（`register.go` 或 `guard.go` 头部）都有完整的「为什么需要 / 判据 / 降噪 / 已知缺口」，改判据前先读它。
注册位置（事件:matcher）声明在包里 `registry.RegisterHook` 的 `Events` 字段，`harness list` 打印、`harness install` 据此写 settings.json，**不另维护清单**。

逃生门（命令里带上即放行，用了要在回复里跟用户说明理由）：
`SKIP_PKG_TEST_GUARD=1` · `SKIP_GO_LINT_GUARD=1` · `SKIP_QUALITY_GATE=1` · `SKIP_SWITCH_DEFAULT_GUARD=1` ·
`HARNESS_SKIP_PII_LOG_GUARD=1`（环境变量）· `REVIEW_AGENT_GUARD_SKIP=<理由>` · `SKIP_PERF_SELFCHECK=<理由>`（必须带理由，`=1` 不放行）。

## 安装

依赖：Go ≥ 1.22（只用来编译 `harness`）、git。Go 相关钩子另需对应工具：`quality-gate-guard` 用 `gocyclo` 与 `dupl`
（`go install github.com/fzipp/gocyclo/cmd/gocyclo@latest`、`go install github.com/mibk/dupl@latest`），
`go-lint-guard` 用 `golangci-lint`，`pkg-test-coverage-guard` 用 `go`。🔴 外部工具没配 / 没装时一律**放行**并在 stderr 提示一行，不 deny。
GitLab 相关钩子不再调 curl：请求经 `internal/gitlab` 直接发出。

1. 编译：在仓根 `go install ./cmd/harness`（装到 `$(go env GOPATH)/bin`），或 `go build -o <路径>/harness ./cmd/harness`。
2. 配置放仓外：`cp config.example.json ~/.claude/hooks-config.json`，按下一节改；在 `enabled` 里打开要用的钩子（示例里全是 `false`）。
3. 预演再安装：`harness install`（默认只预演，不写任何文件）→ 确认后 `harness install --apply`。
   它按注册表把**已实现**钩子合并进 `settings.json`（写前备份、保序合并、只动指向本二进制与旧版 `node <本仓>/hooks/*` 的条目），
   同时写入 `env.HARNESS_HOME`、在 `CLAUDE.md` 加常驻规则指针、软链 skills。`harness install --check` 只体检，缺项 exit 1。
   Claude 配置目录可用 `CLAUDE_CONFIG_DIR` 覆盖；二进制位置用 `--bin <路径>` 指定（默认当前运行的这个）。
4. 验证：`go test ./...` 全过。默认关闭与「token 不外发」的回归是 `internal/hooks/all/defaultoff_test.go`，
   遍历注册表全部钩子 × 全部标准载荷；每个钩子包另有带 `@positive-control:` 阳性对照的表驱动测试。

   🔴 没有任何「自检模式」开关：测试直接构造配置（注入环境变量 / Runner / Transport），生产路径不读 `HARNESS_SELF_TEST` 这类变量。

   🔴 手动跑钩子要喂一段 JSON 或 `< /dev/null`：入口从 stdin 读载荷。例：
   `echo '{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"echo $?"}}' | HARNESS_HOOKS_ENABLE=exit-code-pipe-guard harness hook exit-code-pipe-guard`

`harness install --apply` 写出的条目形如（命令里的二进制是绝对路径，带引号）：

```json
{
  "env": { "HARNESS_HOME": "/path/to/ai-dev-harness" },
  "hooks": {
    "SessionStart": [
      { "hooks": [ { "type": "command", "command": "\"/path/to/harness\" hook correction-closure-nudge" } ] }
    ],
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [
        { "type": "command", "command": "\"/path/to/harness\" hook bash-content-guard" },
        { "type": "command", "command": "\"/path/to/harness\" hook exit-code-pipe-guard" }
      ] },
      { "matcher": "Edit|Write", "hooks": [
        { "type": "command", "command": "\"/path/to/harness\" hook pii-log-guard" }
      ] }
    ],
    "PostToolUse": [
      { "matcher": "Write|Edit", "hooks": [ { "type": "command", "command": "\"/path/to/harness\" hook git-branch-guard" } ] },
      { "matcher": "mcp__.*", "hooks": [ { "type": "command", "command": "\"/path/to/harness\" hook knowledge-backfill-nudge" } ] },
      { "matcher": "Read|Grep|Bash", "hooks": [ { "type": "command", "command": "\"/path/to/harness\" hook stale-branch-answer-nudge" } ] }
    ],
    "Stop": [
      { "hooks": [ { "type": "command", "command": "\"/path/to/harness\" hook pipeline-green-guard" } ] }
    ]
  }
}
```

（节选；全部条目以 `harness list` 的「事件:matcher」列为准，不要手抄。）

🔴 **注册条目必须与注册表声明一致**（事件 + matcher 都对上）。手工改过 settings.json 后跑一次 `harness install --check`：
matcher 不一致也算没注册——那个钩子永远不会触发，而「没触发」和「这次没问题」长得一模一样。

## 配置

取值顺序：**环境变量 → 配置文件 → 钩子内默认值**。配置文件按以下顺序找第一个存在的：
设了 `$HARNESS_HOOKS_CONFIG` 就只读它；否则 `$HARNESS_HOME/config.json` → `~/.claude/hooks-config.json`。
路径类值支持 `~/` 与 `$HARNESS_HOME`。🔴 **所有外部调用都只来自配置**：要执行的命令（git / go / lint …）、HTTP 端点、命令识别正则、路径与目录，代码里不写死；**每个键默认为空 = 该能力关闭**，用到它的钩子零输出 exit 0。`commands.<name>` 也可用环境变量 `HARNESS_CMD_<NAME>`（大写，`-` 换成 `_`）覆盖。没配的键不会因此拦人；
没开启（`enabled`）的钩子什么都不做。
🔴 凡是依赖团队专属工具或本机目录的键（部署 / 取数 / 日志命令形态、`codeRoot`、各类仓路径），**默认都是空**：
仓里不带这些工具，猜一个默认形态只会误拦或误报。[`config.example.json`](../../config.example.json) 里团队专属的命令与路径都是 `<placeholder>`；只有开源工具的可执行名（git / go / gocyclo / dupl / golangci-lint）等少数通用默认值保留原样，清单见它的 `_comment`。
读取逻辑在 [`internal/config`](../../internal/config/)；钩子、门、工具共用这一份。

| 配置键 | 环境变量 | 作用 | 默认 | 被哪些钩子用 |
|---|---|---|---|---|
| `enabled` | `HARNESS_HOOKS_ENABLE` | 开启哪些钩子：`{"<hook-name>": true}`，`"*": true` 全开；环境变量写逗号列表或 `all` | 全部关闭 | 全部钩子 |
| `stateDir` | `HARNESS_STATE_DIR` | 会话级状态目录 | 空 = 带状态的钩子不生效 | 全部带状态的钩子 |
| `commands.git` | `HARNESS_CMD_GIT` | git 可执行文件 | 空 = 依赖 git 的钩子不生效 | consistency-grep / correction-closure / delivery-reachability / git-branch / incident-ref / index-sync / knowledge-backfill / mockey-gcflags / mr-marker / mr-mergeable / mr-sha / perf-selfcheck / pipeline-green / quality-gate / review-agent / rule-reachability / stale-branch-answer / switch-default |
| `commands.go` | `HARNESS_CMD_GO` | go 可执行文件 | 空 = 不生效 | pkg-test-coverage |
| `commands.gocyclo` | `HARNESS_CMD_GOCYCLO` | gocyclo 可执行文件 | 空 = 不生效 | quality-gate |
| `commands.dupl` | `HARNESS_CMD_DUPL` | dupl 可执行文件 | 空 = 不生效 | quality-gate |
| `commands.golangci-lint` | `HARNESS_CMD_GOLANGCI_LINT` | golangci-lint 可执行文件 | 空 = 不生效 | go-lint |
| `gitlab.url` | —（🔴 不读环境变量） | GitLab 根地址（**只接受 https**）；带 token 的请求只发往这个主机，远端主机不一致的仓不管。来源规则见下文「GitLab 接入」 | 空 = 不访问 GitLab | delivery-reachability / mr-marker / mr-mergeable / mr-sha / pipeline-green（经 `internal/gitlab`） |
| `gitlab.tokenEnv` | —（token 本身在它指的那个变量里） | 从哪个环境变量读 token，必须形如 `^[A-Z][A-Z0-9_]*TOKEN$`；写了但形态不合法 → 视为没有 token。写了就只认它，不回退 `GITLAB_TOKEN`。🔴 token 不写进配置文件 | `GITLAB_TOKEN` | 同上 |
| `gitRemote` | `HARNESS_GIT_REMOTE` | git 远端名 | `origin` | 读远端 ref / 远端地址的钩子（consistency-grep / delivery-reachability / effect-verify / git-branch / incident-ref / index-sync / mockey-gcflags / mr-marker / mr-mergeable / mr-sha / pipeline-green / review-agent / rule-reachability / stale-branch-answer / switch-default） |
| `defaultBranch` | `HARNESS_DEFAULT_BRANCH` | 主干分支名 | 空 = 读 `<remote>/HEAD`，再兜底 `main` / `master` | 同上 |
| `testCommandPattern` | `HARNESS_TEST_COMMAND_PATTERN` | 「跑了测试」的命令正则 | 空 = 不生效 | pkg-test-coverage / mockey-gcflags |
| `lintCommandPattern` | `HARNESS_LINT_COMMAND_PATTERN` | 「跑了 lint」的命令正则 | 空 = 不生效 | go-lint |
| `explainPattern` | `HARNESS_EXPLAIN_PATTERN` | 「取过执行计划」的正则（不区分大小写） | 空 = 不生效 | perf-selfcheck |
| `measureTools` | `HARNESS_MEASURE_TOOLS` | 除 EXPLAIN 外也算「取过数」的命令名（脚本基名） | 空 | perf-selfcheck |
| `deployCommandPattern` | `HARNESS_DEPLOY_COMMAND_PATTERN` | 「部署」命令正则 | 空 = 不拦不提醒 | deploy-preflight / effect-verify |
| `deployPreflightPattern` | `HARNESS_DEPLOY_PREFLIGHT_PATTERN` | 「查过环境现状」命令正则 | 空 | deploy-preflight |
| `queryCommandPattern` | `HARNESS_QUERY_COMMAND_PATTERN` | 「查库 / 查日志」命令正则 | 空 = 不提醒 | effect-verify |
| `configChangeCommandPattern` | `HARNESS_CONFIG_CHANGE_COMMAND_PATTERN` | 「改配置开关」命令正则 | 空 = 不提醒 | effect-verify |
| `mrCreateCommandPattern` | `HARNESS_MR_CREATE_COMMAND_PATTERN` | 「新建 MR」命令正则 | 空 = mr-marker 不生效、effect-verify 不提醒这条 | mr-marker / effect-verify |
| `mrMergeCommandPattern` | `HARNESS_MR_MERGE_COMMAND_PATTERN` | 「合并 MR」命令正则 | 空 = 不提醒 | effect-verify |
| `selfMergeProjects` | `HARNESS_SELF_MERGE_PROJECTS` | 允许 AI 自己合 MR 的项目（路径或数字 id） | 空 = 合并一律提示「该由用户点」 | effect-verify |
| `logCommandPattern` | `HARNESS_LOG_COMMAND_PATTERN` | 「执行了日志查询」命令正则 | 空 = 不生效 | incident-ref |
| `versionPattern` | `HARNESS_VERSION_PATTERN` | 「取过事发版本」的正则（不区分大小写） | `<前缀>version=` / `<前缀>version:` / `vX.Y.Z` | incident-ref |
| `probeCommandPattern` | `HARNESS_PROBE_COMMAND_PATTERN` | 算「调查类」的 Bash 命令正则 | 空 | knowledge-backfill |
| `probeMcpPattern` | `HARNESS_PROBE_MCP_PATTERN` | 算「调查类」的 MCP 工具名正则 | 空 | knowledge-backfill |
| `knowledgeRepo` | `HARNESS_KNOWLEDGE_REPO` | 知识仓本地路径 | 空 = 钩子整个关闭（不记度量、不提醒） | knowledge-backfill |
| `knowledgeHitPattern` | `HARNESS_KNOWLEDGE_HIT_PATTERN` | 读了哪些路径算命中知识库 | `<知识仓目录名>/` | knowledge-backfill |
| `draftDir` | `HARNESS_DRAFT_DIR` | 兼容旧草稿目录；使用 Open MR 待定区时留空 | 空 = 草稿登记判据不生效 | index-sync |
| `draftIdPattern` | `HARNESS_DRAFT_ID_PATTERN` | 草稿 id 的正则 | `[\w-]+` | index-sync |
| `memoryPathPattern` | `HARNESS_MEMORY_PATH_PATTERN` | memory 目录的路径正则（以 `/` 结尾） | 空 = 不生效 | index-sync / memory-rule-placement |
| `memoryIndexName` | `HARNESS_MEMORY_INDEX_NAME` | memory 索引文件名 | 空 = memory 索引判据不生效 | index-sync |
| `settingsPath` | `HARNESS_SETTINGS_PATH` | 核对钩子注册用的 settings 文件 | 空 = 不判钩子是否注册 | delivery-reachability |
| `ciRepo` | `HARNESS_CI_REPO` | CI 门所在仓 | 空 = 不判 CI 门 | delivery-reachability |
| `ciConfigFiles` | `HARNESS_CI_CONFIG_FILES` | CI 门挂在哪几个 yml 里 | 空 = 不判 CI 门 | delivery-reachability |
| `ruleRepos` | `HARNESS_RULE_REPOS` | 规则 / 知识仓的本地克隆路径 | 空 | rule-reachability / delivery-reachability |
| `ruleRepoNames` | `HARNESS_RULE_REPO_NAMES` | 规则仓的远端仓名 | 空 | rule-reachability |
| `consistencyExtraRepos` | `HARNESS_CONSISTENCY_EXTRA_REPOS` | 结论词要额外扫的仓（扫其远端默认分支） | 空 | consistency-grep |
| `sharedRepos` | `HARNESS_SHARED_REPOS` | 多 agent 并发写的仓（目录名），主工作区直接 commit 拦一次 | 空 | git-branch |
| `codeRoot` | `HARNESS_CODE_ROOT` | 本地仓根目录 | 空 = 不生效 | stale-branch-answer |
| `businessRepoPattern` | `HARNESS_BUSINESS_REPO_PATTERN` | `codeRoot` 下哪些目录算业务仓 | 全算 | stale-branch-answer |
| `excludeRepoPattern` | `HARNESS_EXCLUDE_REPO_PATTERN` | 排除哪些目录 | 不排除 | stale-branch-answer |
| `ledgerPath` | `HARNESS_LEDGER_PATH` | 失效模式台账文件 | 空 = 不生效 | correction-closure |
| `correctionStrongPatterns` / `correctionWeakPatterns` / `correctionExcludePatterns` | — | 追加的「纠错」强 / 弱特征词与「是决策不是纠错」排除词（正则字符串数组；内置只有通用词） | 空 | correction-closure |
| `disclosurePattern` | `HARNESS_DISCLOSURE_PATTERN` | 「已如实交代还没到位」的措辞正则（替换默认） | `未合\|待合\|尚未合入\|未注册\|not merged\|opened` | delivery-reachability |
| `hookFilePattern` / `ciGatePattern` | `HARNESS_HOOK_FILE_PATTERN` / `HARNESS_CI_GATE_PATTERN` | 被回扫的钩子 / CI 门所在仓里，什么路径算一个钩子 / 一道 CI 门（读文件里的 `@register` 声明比对 settings.json）。各自配了才判；本仓这种 Go 注册表式的钩子用 `harness install --check` 核注册 | 空 = 不回扫钩子 / CI 门 | delivery-reachability |
| `memoryHandledPattern` | `HARNESS_MEMORY_HANDLED_PATTERN` | memory 条目里「已处理过归属」的标记措辞（正则） | 空 = 不认标记，所有命中条目都提醒 | memory-rule-placement |
| `mockeyRepos` | `HARNESS_MOCKEY_REPOS` | 兜底名单 | 空（自动识别 go.mod 依赖） | mockey-gcflags |
| `reviewerPattern` | `HARNESS_REVIEWER_PATTERN` | 判一次子 agent 调用是不是 reviewer 的正则 | 空 = review-agent 不生效、review-memory 的「否掉 review 结论」判据不生效 | review-agent / review-memory |
| `reviewerTools` | `HARNESS_REVIEWER_TOOLS` | 哪些工具调用算起子 agent | `Agent` `Task` `Workflow` | review-agent |
| `reviewerSkillPattern` | `HARNESS_REVIEWER_SKILL_PATTERN` | 哪些 skill 名算 review | 空 = 不认 skill | review-agent |
| `reviewChecklistMark` | `HARNESS_REVIEW_CHECKLIST_MARK` | review 清单原文里一句独有的标记串 | 空 = 不要求贴清单 | review-agent |
| `reviewChecklistHint` | — | deny 时告诉 AI 去哪取清单 | 通用提示 | review-agent |
| `reviewSinkPattern` | `HARNESS_REVIEW_SINK_PATTERN` | 哪些文件算评审判据的落点 | 空 = 不生效 | review-memory |
| `piiMaskHint` | — | deny 文案里推荐的脱敏写法 | 通用提示 | pii-log |

列表类环境变量用逗号分隔；正则类值写成 JSON 字符串（反斜杠要双写）。

🔴 **环境变量只认 `HARNESS_` 前缀。** 表里「环境变量」列之外的名字（如 `NOTIFY_CMD`、`CI_REPO`）即便设了也不读：
`internal/config` 的取值函数对不以 `HARNESS_` 开头的变量名一律返回空（`TestOverrideNeedsHarnessPrefix` 守着）。
例外只有三类非配置项：系统变量 `HOME` / `PATH`、Claude Code 自己的 `CLAUDE_CONFIG_DIR`、`gitlab.tokenEnv` 指的 token 变量。

## GitLab 接入

🔴 **URL 与 token 只认同一来源：配置文件的 `gitlab` 段。** 实现在 [`internal/config`](../../internal/config/commands.go) 的 `GitLab()`：

1. **URL 只来自配置文件的 `gitlab.url`，不读任何环境变量**（没有 `GITLAB_URL` / `HARNESS_GITLAB_URL`）。
   原因：Claude Code 的项目级 `.claude/settings.json` 能用 `env` 注入环境变量；若 URL 可由环境变量给，
   一个仓就能把 URL 改成自己的主机，再把 origin 指向同一主机，token 就发过去了。
2. **项目内的配置文件不算数**：实际读到的配置文件位于当前项目（cwd 向上第一个含 `.git` 的目录）之内时，
   整个 `gitlab` 段忽略（其他键照常生效）。这挡住「项目用 `env` 把 `HARNESS_HOOKS_CONFIG` / `HARNESS_HOME` 指到仓内文件」。
   推论：把 `gitlab` 段写在用户级配置（`~/.claude/hooks-config.json`，或仓外的 `$HARNESS_HOOKS_CONFIG`）；
   在本仓里工作时，本仓的 `config.json` 里的 `gitlab` 段不生效。
3. **token 只来自 `gitlab.tokenEnv` 指的环境变量**（没写 tokenEnv → `GITLAB_TOKEN`）。写了 tokenEnv 就只认它，
   那个变量为空时不回退 `GITLAB_TOKEN`（那可能是另一台 GitLab 的 token）；形态不合法 → 视为没有 token。
4. 所有带 token 的请求统一走 [`internal/gitlab`](../../internal/gitlab/)：仓的 origin 主机必须与 `gitlab.url` 主机严格相等，
   否则不发请求、放行，并在 stderr 留一行说明；请求地址只由 `gitlab.url` 拼出，只许 https、不跟随跳转，token 只进请求头。

origin 在 GitHub 等其他托管上的仓，这几个钩子不管。`registry-check` 机械禁止钩子包 import `net/http` 自己发请求。
回归测试：`internal/config` 的 `TestGitLab`、`TestGitLabIgnoresProjectConfig`。

## 写新钩子的约定

步骤与样板见 [porting.md](porting.md)（Go 开发约定）。要点：

- 新建包 `internal/hooks/<snake_name>/`，在 `init()` 里 `registry.RegisterHook`（名字、`Events`、档位、`Status: registry.Implemented`），
  并在 [`internal/hooks/all/all.go`](../../internal/hooks/all/all.go) 里加一行空导入；本页清单加一行。
- 包注释写清：事件、为什么需要（失效形状，不写人名日期单号）、判据、降噪、已知缺口、逃生门。
- 开关不用自己判：`hookrun.Dispatch` 统一做，未开启零输出 exit 0。
- 团队专属常量（地址、仓名、工具命令形态）一律经 `*config.Config` 读，不写死；外部命令只经 `c.Runner()` / `gitx`，
  GitLab 只经 `internal/gitlab`，环境变量只经 `c.Env`（`registry-check` 机械禁止 `os/exec`、`net/http`、`os.Getenv` 等）。
- 解析 `git push` 推了哪些分支一律用 [`internal/pushparse`](../../internal/pushparse/)，别再手写一份——
  `… 2>&1`、`-o merge_request.create` 都不能被当成分支，解析错时调用方是静默放行。
- **必须有测试**：「没命中」和「没跑起来」长得一样。表驱动测试里要有**阳性对照**（标 `// @positive-control: <为什么必然命中>`，
  `registry-check` 机械检查）和**防误报反例**；默认关闭与零外发由 `internal/hooks/all/defaultoff_test.go` 自动覆盖。
- 一律 fail-open：门自己出错（解析失败、网络不通、读不到文件、外部工具没装）不许挡住正常工作——
  唯一例外是「形状认出来了但拿不到判定所需的状态」，按「查不到 ≠ 通过」处理，并在文案里说清是查不到。
- 命令识别锚定在**命令边界**（行首 / `;` / `&&` / `|` / 子 shell），并允许 `VAR=x` 前缀（`registry-check` ⑦ 机械检查）；
  引号里、heredoc 正文里出现的字样是数据不是命令。
