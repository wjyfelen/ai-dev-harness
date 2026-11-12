# 钩子 / 门 / 工具的 Go 开发约定

本仓代码全部是 Go：一个二进制 `cmd/harness`（`harness hook|check|tool|install|list`），实现按注册项分包在
`internal/{hooks,checks,tools}/<snake_name>/`，共享层是 `internal/{config,gitlab,pushparse,hookio,hookrun,registry,sysexec,gitx,transcript,testkit,install,…}`。
下面是新增钩子 / 门 / 工具时要守的约定。钩子与工具的清单见 [hooks.md](hooks.md)、[tools.md](tools.md)。

三个样板，新写一个照着写：

| 样板 | 看什么 |
|---|---|
| `internal/hooks/exit_code_pipe_guard` | PreToolUse:Bash 纯判定 → deny；表驱动测试 |
| `internal/hooks/self_retraction_guard` | Stop + 读 transcript + 一会话一次；RE2 不支持的 lookbehind 怎么改写 |
| `internal/hooks/pipeline_green_guard` | PostToolUse 记账 + Stop 判定 + GitLab；真 git 夹具 + 假 Transport 端到端测试 |

## 1. 包结构：一个注册项一个包

- 包路径 `internal/hooks/<snake_name>/`、`internal/checks/<snake_name>/`、`internal/tools/<snake_name>/`，名字 = 注册名的 `-` 换 `_`
  （`registry-check` ① 机械检查）。包里 `register.go` 的 `init()` 调 `registry.RegisterHook|RegisterCheck|RegisterTool`，
  `Status: registry.Implemented`；可以加任意文件（`guard.go`、`verdict.go`、`*_test.go`）。
- 新包要在 `internal/{hooks,checks,tools}/all/all.go` 加一行空导入，否则二进制里没有它。
- 钩子名、事件:matcher 写在注册项的 `Events` 里，`harness list` 打印、`harness install` 据此写 settings.json。
  一个钩子挂多个事件就在 `Events` 里列多条，`install` 逐条注册。
- 要新共享代码时优先在自己包内写；确需跨包共享，新建 `internal/<主题>/` 包。

## 2. 读配置：一律经 `*config.Config`

| 要做的事 | 用（internal/config） | 说明 |
|---|---|---|
| 判钩子是否启用 | 不用写 | `hookrun.Dispatch` 统一做：未启用零输出 exit 0 |
| 读普通配置 | `c.String` / `c.StringList` / `c.Bool` / `c.Raw` | `HARNESS_*` env 非空优先；类型不对 → 默认值 |
| 读路径 | `c.Path` / `c.PathList` | `~`、`$HOME`、`$HARNESS_HOME` 展开 |
| 读正则 | `c.Regex` / `c.RegexList` | flags 用 `"i"`/`"m"`/`"s"` |
| 必需的正则（没配就放行） | `re, ok := c.NeedRegex(key, ENV, flags)`；`!ok` → `hookio.Pass()` | 没有「自检默认值」：测试自己注入 |
| 状态目录（没配就放行） | `dir, ok := c.StateDir(name)`；`!ok` → `Pass()` | |
| 外部命令 | `c.Cmd(name)` / `c.Need(name)` | 空 = 能力关闭 |
| 远端名 | `c.GitRemote()`（默认 origin）/ `c.GitRemoteOrEmpty()`（空 = 不 fetch） | 两种语义别混 |
| 主干分支 | `c.DefaultBranches` / `c.MainBranchNames` / `c.MainRefShowRe` | |
| GitLab | `c.GitLab()`（只认 https、tokenEnv 形态校验） | 一般不直接用，走 `gitlab.New` |
| shell / agent CLI / 状态根 / 会话记录目录 | `c.ShellCmd` / `c.AgentCLI` / `c.StateBase` / `c.SessionLogDir` | |
| 环境变量 / HOME | `c.Env("X")` / `c.Home()` | **不许** `os.Getenv` |
| 当前时间 | `c.Now()` | 测试可注入时钟 |

🔴 **没有任何自检模式开关**。测试直接 `config.Load(config.Options{Env: …, Home: …, Runner: …, Transport: …})` 注入合成配置。
环境变量 `HARNESS_SELF_TEST` 不被读取，也不许新增任何「某个环境变量 = 测试模式」的分支。

## 3. 外部调用：只经注入点

| 要做的事 | 用 | 禁止 |
|---|---|---|
| 跑 git | `gitx.Run(ctx, c, dir, args...)`（没配 git → `gitx.ErrNoGit`，放行） | `os/exec` |
| 跑别的命令 | `c.Need(name)` 拿路径 → `c.Runner().Run(ctx, sysexec.Cmd{…})`；`sh -c` 串用 `c.ShellCmd` | `os/exec` |
| 调 GitLab | `cl := gitlab.New(c, gitlab.Options{Tag: Name, Warn: …})` → `cl.ForRemote(origin)` → `cl.GetJSON` / `cl.Request` | `net/http`、自己拼带 token 的请求 |
| 读 transcript | `transcript.TextTurns` / `transcript.Lines` | |
| 会话状态 | `hookio.SessionFile` + `LoadJSON` / `SaveJSON`；一会话一次用 `hookio.OncePerSession` | |

`registry-check` 机械禁止 `internal/{hooks,checks,tools}` 的非测试源码 import `os/exec`、`net`、`net/http`、`syscall`，
以及调用 `os.Getenv/LookupEnv/Environ/Setenv/Unsetenv/Exit`。原因：default-off 测试的外发陷阱只拦得住注入点；
绕过注入点的外发在测试里是隐形的。`internal/gitlab` 的安全语义（主机严格相等、只许 https、不跟跳转、token 只来自
形如 `^[A-Z][A-Z0-9_]*TOKEN$` 的 env、只进请求头）已在库里，钩子不重复实现、也不放宽。
GitLab 的 URL 与 token 只认同一来源，规则见 [hooks.md](hooks.md) §GitLab 接入。

## 4. 输出协议：返回 `hookio.Result`，不自己写 stdout / 退出

| 要表达的 | 返回 | 落到 Claude Code 协议 |
|---|---|---|
| 放行 / 不适用 / 出错 | `hookio.Pass()` | 零输出 exit 0 |
| 拒绝这次工具调用 | `hookio.Deny(reason)` | stdout `hookSpecificOutput.permissionDecision: "deny"` |
| Stop 拦收尾 / PostToolUse 提醒 | `hookio.Block(msg)` | stderr + exit 2 |
| 记录档 | `hookio.Note(msg)` | stderr + exit 0 |
| 系统消息 | `hookio.SystemMessage(msg)` | stdout `{systemMessage}` |
| `stop_hook_active=true` 直接放行 | 注册项 `HonorStopHookActive: true` | — |
| panic | 不用写：`hookrun.Dispatch` 接住，生产零输出 exit 0 | 测试里 panic 会让 default-off 失败 |

事件:matcher 过滤由 `hookrun.Matches` 先做；挂多个事件的钩子在函数里按 `hook_event_name` 分支即可。
门的 `Run(e *registry.Env) int`：0 干净 / 1 命中 / 2 工具自身坏了（参数错、依赖没配却必须有、解析失败）。
**未配置的可选依赖** 打印「⏭ 未配置 …，跳过」exit 0；**配了却找不到** exit 2，不许绿。
工具的 `Describe` 写成 `map[string]any`（`harness tool <名> --describe` 打印 JSON）。

## 5. 正则与字符串的 Go 差异

- **RE2 没有 lookahead / lookbehind / 反向引用**。`(?<!x)`、`(?=…)`、`(?!…)` 改成显式代码（样板：`self_retraction_guard` 的
  `notPrecededBy`、`buDui`；`internal/gitlab` 的 `RemoteHost`；`pushparse.Segments`），并给改写处单独写对照测试。
  配置里写了带断言的正则 → 编译失败 → 按「没配」处理。仓根 `config.example.json` 的 `mrCreateCommandPattern` 已是无断言的 RE2 写法，
  `mr_marker_guard` 的测试直接读这份样例做对照。
- Go 的 `\s` 只有 ASCII 空白；要认全角空格等 Unicode 空白时显式处理。
- 截断中文用 `[]rune`，别按字节截。
- 切空白用 `strings.Fields`；JSON 解析失败 → fail-open。
- deny 理由 / 提醒正文带上 `判据出处：rules/always-on.md §…`。

## 6. 测试：每个已实现项必须有

1. **表驱动单测**：判据的每一条都要有用例，含防误报反例。
2. **`// @positive-control: <为什么它必然命中>`** 标在一条必然命中的夹具上（`registry-check` 机械检查：没有 → 红）。
3. **默认关闭**：不用写——`internal/hooks/all/defaultoff_test.go` 自动遍历注册表全部钩子 × 全部标准载荷
   （A 无配置零输出 / A2 带 `HARNESS_SELF_TEST=1` 仍零输出 / A3 `HARNESS_HOOKS_ENABLE=all` + 空配置只有免配置名单里的钩子出声 /
   B GitHub origin + token 零外发 / C GitLab origin 阳性对照 / D 七组部分配置不 panic、零外发）。你的钩子只要按注入点写就自动覆盖；它失败就是你的钩子有问题。
4. **访问 GitLab 的钩子**：注册项写 `UsesGitLab: true` 与 `Probe`（「会真外发」的阳性对照，
   载荷名见 `testkit.Fixture.Payloads`），C 段据此断言真会外发；Probe 的 `Expect` / `Forbid` 是外发 URL 的子串断言。
5. **端到端**（有状态 / 读仓的钩子）：`testkit.NewFixture(t)` 给临时 Go 小仓 + transcript；`testkit.TrapRunner`
   包真实 Runner、拦网络子命令；GitLab 用假 `http.RoundTripper`（样板：`pipeline_green_guard/guard_test.go`）。
6. 测试函数同样受 `gocyclo -over 10` 约束：断言多时收成 `[]struct{name string; ok bool}` 表再循环。

## 7. 元检查由 `registry-check` 统一承担

不另写「检查门的门」：`registry-check` 机械检查已实现项都有带 `@positive-control:` 的 `_test.go`、门都挂进 CI、
钩子 / 工具都在 [hooks.md](hooks.md) / [tools.md](tools.md) 登记、钩子源码里的正则锚定。
`failure-regression-check` 核对的「接住件」是**注册表里的已实现项**，台账正文写「钩子 `<注册名>`」「CI 门 `<注册名>`」，
名字必须能在 `harness list` 里查到。

## 8. 交付前自查

```sh
gofmt -l cmd internal                  # 空
go vet ./...
go test -race -count=1 ./...           # 含 default-off 与 registry-check（本仓自己必须合规）
staticcheck ./...
gocyclo -over 10 ./cmd ./internal      # 无输出
go run ./cmd/harness list              # 你的项显示「已实现」
go run ./cmd/harness check registry-check .
```

新门写完：把 `go run ./cmd/harness check <名> .` 同时加进 `.gitlab-ci.yml` 的 `harness-checks` 与
`ci/github-actions/checks.yml`（不挂 → `registry-check` 判红）；新钩子 / 工具在 [hooks.md](hooks.md) / [tools.md](tools.md) 登记一行。
