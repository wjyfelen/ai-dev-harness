# 工具（harness tool）—— workflow 自身的工具

这里只放**与 workflow 机制本身相关、不依赖任何公司系统**的工具：度量、review 准确率闭环、文档可达性与引用核验；装机是 `harness install`。
查库 / 查日志 / 查监控 / 部署这类「原子能力」不在本仓核心——它们因团队而异，按 [`docs/process/tooling-layers.md`](../process/tooling-layers.md) 的分层接你们自己的实现；接入约定与两个可运行示例见 [`examples/facts/`](../../examples/facts/README.md)。

实现全部是 Go：每个工具一个包 `internal/tools/<名字把 - 换成 _>/`，经 `harness tool <名> [参数]` 运行。
**契约单源是各工具的 `--describe`**（`harness tool <名> --describe` 打印 JSON），本页只做索引，参数以它为准。
每个工具都有带 `@positive-control:` 阳性对照的 `_test.go`（或在注册项里写 `TestExempt` 理由）——由 `harness check registry-check` 机械检查，
它也检查本页逐名登记了每个工具。

## 清单

| 工具 | 干什么 | 只读 |
|---|---|---|
| `harness install` | 装机：常驻规则指针进 `~/.claude/CLAUDE.md`、按注册表把钩子写进 `settings.json`、软链 skills；幂等。**默认只预演，加 `--apply` 才写**；`--check` 只体检；`settings.json` 解析失败则中止不写 | 否（`--apply` 时写 Claude 配置目录，写前备份） |
| `knowledge-evidence` | [程序化证据链](../../knowledge/INITIALIZE.md)，绑定版本、AST、调用链、测试与依赖 | 默认只读，--test 执行已声明的 Go 测试 |
| `knowledge-map` | [业务入口与知识映射](../../knowledge/INITIALIZE.md)、覆盖率、更新提案及反馈 | 默认只读，propose 调用配置的适配器 |
| `knowledge-mrs` | 查询知识仓 Open MR，含 Draft，可按主题过滤 | 是 |
| `hook-feedback` | 给钩子判定打回执（拦对 / 误报），补上误报率这一格 | 否（追加一行回执） |
| `devflow-metrics` | 体系健康度：钩子拦截、规则总量、失败形状库载体分布、review 标记；测不了的显式列出 | 否（配了 stateDir 写报告；配了落地命令交出一行 JSON） |
| `spec-reachability` | 规范仓「死知识」体检：从 README / rules / skills 出发走不到的 md | 是 |
| `tool-ref-verify` | 文档里的工具引用还成立吗：路径存在、「没有工具」假断言、硬断言晚于实现改造 | 是 |
| `review-standards-route` | ② 关 review 前按 diff 算出必读规范清单，输出可直接贴进 reviewer prompt | 是 |
| `review-extract` | review 准确率 ①：从本机会话记录列出全部 Agent 调用、报告与后续对话窗口 | 是 |
| `review-code-diff` | review 准确率 ②：review 当时版本 vs 最终版本，锚点处改没改 | 是 |
| `agent-eval` | 黄金集判定（--live 可调用适配器）：读回答快照、跑确定性断言、与基线比较，有退化即判红；空套件、空转断言、快照缺字段、基线不可比一律退出码 2。建立思路见 [eval/README.md](../../eval/README.md) | 是（`--baseline-out` 时写基线文件） |
| `review-accuracy-stats` | review 准确率 ③：按固定口径算准确率与分维度统计 | 是 |
| `review-accuracy-weekly` | review 准确率周编排：提取 → 打标签 → 比对 → 统计 → 起草 → 复核 → MR → 流水线 → 通知；从不合并。🔴 **会把本机会话记录的提取物交给配置的 agent CLI**（及其背后的模型服务），`--dry-run` / `--calibrate` 也会；agent 子进程不继承 token 类环境变量，MR 由本工具自己开 | 否（开 MR、发通知） |

review 准确率几个工具共用的纯函数与 prompt 构造在 [`internal/reviewacc`](../../internal/reviewacc/)（库，不算对外工具）。
起 agent 的调用点由 `harness check agent-review-check` 检查：起草腿（`@agent-role: draft`）必须配复核腿（`@agent-role: review`）。

## 配置（与钩子同一套）

外部调用（git、GitLab API、agent CLI、通知、指标落地、能力目录）与路径约定（状态目录、会话记录目录）一律来自配置，
入口是 [`internal/config`](../../internal/config/)：**与钩子同一份配置文件、同一套键名**。
取值顺序：环境变量 > 配置文件（设了 `$HARNESS_HOOKS_CONFIG` 就只读它；否则 `$HARNESS_HOME/config.json` → `~/.claude/hooks-config.json`）> 空。
**空 = 该能力关闭**：工具打印「⏭ 未配置 …，跳过」并正常退出（或把那一项标「无数据」）。凭证只走环境变量。
钩子专属的键见 [hooks.md「配置」](hooks.md#配置)。工具用到的：

🔴 环境变量只认 `HARNESS_` 前缀（规则见 [hooks.md](hooks.md) 配置一节）；tool-ref-verify 不执行外部仓里的任何脚本。

| 环境变量 | 配置键 | 谁用 | 含义 |
|---|---|---|---|
| `HARNESS_HOME` | — | 全部 | 本仓根；`harness install --apply` 写进 settings.json 的 `env`。工具没设时取当前目录，`harness install` 没设时从当前目录往上找 |
| `HARNESS_CMD_GIT` | `commands.git` | spec-reachability / review-code-diff / review-standards-route / devflow-metrics / review-accuracy-weekly | git 可执行文件 |
| `HARNESS_GIT_REMOTE` / `HARNESS_DEFAULT_BRANCH` | `gitRemote` / `defaultBranch` | 同上 | 远端名（空 = 不 fetch，读 HEAD 或本地分支）与默认分支（默认 `main`） |
| —（URL 不读环境变量）/ `gitlab.tokenEnv` 指的变量（默认 `GITLAB_TOKEN`） | `gitlab.url` / `gitlab.tokenEnv` | devflow-metrics / review-accuracy-weekly | 一律经 `internal/gitlab`，来源规则见 [hooks.md](hooks.md) §GitLab 接入 |
| `HARNESS_CMD_CLAUDE` / `HARNESS_CLAUDE_ARGS` | `commands.claude` / `claudeArgs` | review-accuracy-weekly | agent CLI 与参数（默认 `-p`），prompt 追加在参数之后 |
| `HARNESS_NOTIFY_CMD`（或 `HARNESS_CMD_NOTIFY`） | `commands.notify` | review-accuracy-weekly | 通知命令，`sh -c` 执行、正文走 stdin；发到哪个 IM 由命令决定（内置飞书适配，接钉钉 / 企业微信等见 [adding-an-im.md](adding-an-im.md)）。没配 = 不发，打到 stderr |
| `HARNESS_METRICS_SINK_CMD`（或 `HARNESS_CMD_METRICS_SINK`） | `commands.metrics-sink` | devflow-metrics | 指标落地命令，`sh -c` 执行、一行 JSON 走 stdin；没配 = 不发 |
| `HARNESS_CMD_SH` | `commands.sh` | 上面两条 `sh -c` 命令 | 执行命令串的 shell；没配用 `sh` |
| `HARNESS_STATE_DIR` | `stateDir` | hook-feedback / devflow-metrics / review-accuracy-weekly | 状态与报告根（与钩子同一个键） |
| `HARNESS_SESSION_LOG_DIR` | `sessionLogDir` | review-extract / devflow-metrics / review-accuracy-weekly | 本机 agent 会话记录目录（jsonl） |
| `CLAUDE_CONFIG_DIR` | — | `harness install` | Claude 配置目录，默认 `~/.claude` |
| `HARNESS_REVIEW_ACCURACY_PROJECT` | — | review-accuracy-weekly | 规范仓在代码托管上的项目路径（编排器往这里开 MR） |
| `HARNESS_REVIEW_MEMORY_FILES` | — | review-accuracy-weekly | 评审记忆文件（仓内相对路径，逗号分隔），用于算新条目起始编号 |
| `HARNESS_METRICS_GITLAB_PROJECTS` | — | devflow-metrics | 统计 `Review-Found` / `Escaped` 标记的项目路径，逗号分隔 |
| `HARNESS_REVIEW_REPO_STANDARDS` | — | review-standards-route | JSON 文件：`[{"match":"<正则>","standards":["<仓内路径>"]}]`，仓 → 该仓特有规范 |
| `HARNESS_REVIEW_TARGET_OWN_PATHS` | — | review-standards-route | 被审仓自己的规范目录 / review checklist 等（冒号分隔、相对被审仓根）；`CLAUDE.md` / `AGENTS.md` 恒扫 |
| `HARNESS_TRV_TOOL_REPOS` / `HARNESS_TRV_MEMORY_DIR` / `HARNESS_TRV_BARE_DIRS` | `toolRepos` / `memoryDir` / `bareToolDirs` | tool-ref-verify | 额外工具仓（`名=路径`）、AI 记忆目录、`tools/` 子目录名（都可空） |
| `HARNESS_TRV_ABSENCE_PATTERNS` / `HARNESS_TRV_NEGATIVE_MARKERS` | `absencePatterns` / `negativeMarkerPatterns` | tool-ref-verify | 追加团队自己的「工具不存在」断言措辞 / 「反例、历史记录」标记措辞（正则片段；内置只有通用词） |
| `HARNESS_TRV_CATALOG_CMD`（或 `HARNESS_CMD_TOOL_CATALOG`） | `commands.tool-catalog` | tool-ref-verify | 外部能力目录命令；没配则用内置目录（本二进制注册的工具 `--describe`） |
| `HARNESS_AGENT_KEEP_ENV` | `keepEnv` | review-accuracy-weekly | agent 子进程环境是**白名单**：默认只传 `PATH` `HOME` `USER` `LOGNAME` `SHELL` `LANG` `LC_ALL` `LC_CTYPE` `TERM` `TMPDIR` `TZ`，这里追加（如 agent CLI 登录用的变量）。GitLab token 列进来也不传 |

## 常用

```sh
go install ./cmd/harness                       # 或 go build -o <路径>/harness ./cmd/harness
harness install && harness install --apply     # 先预演再装机（幂等，可重复跑）
harness tool review-standards-route --repo <被审仓> --base <remote>/<默认分支>
harness tool hook-feedback --hook <钩子名> --false-positive --why "<为什么算误报>"
harness tool devflow-metrics --days 30
harness tool spec-reachability && harness tool tool-ref-verify --scope standards
```

## 加一个新工具

1. 新建包 `internal/tools/<snake_name>/`，`init()` 里 `registry.RegisterTool`（`Describe` 必填：至少含 `tool` 与 `usage`），
   在 [`internal/tools/all/all.go`](../../internal/tools/all/all.go) 加一行空导入。
2. 写测试：带一条 `// @positive-control:` 阳性对照；退出码 2 = 工具自己坏了。补不了测试的，在注册项写 `TestExempt` 并说清**为什么现在补不了**
   （豁免了却已有测试 → `registry-check` 判红，豁免会腐烂）。
3. 在上面的清单里加一行（`registry-check` 机械检查）。约定细节见 [porting.md](porting.md)。
