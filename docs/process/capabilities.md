# 能力目录：我要做什么 → 走哪个入口

> **只解决一件事：动手前知道「这个能力存在、入口在哪」。** 判据、限制、踩坑写在各入口
> 自己的文件里，这里不重复。本表与 `rules/always-on.md` §1「查证通道」冲突时**以它为准**
> ——那份每轮注入，是本表的上游。
>
> 不知道归到哪一行 → 若团队有按能力反查的工具（本仓不自带），先反查一次，比猜快；
> 没有就逐行读本表。**skill 不在本表**：harness 每轮把可调用 skill 的
> 名字 + description 注进上下文，那份列表就是 skill 的入口。
>
> 🔴 **这是模板**。下表的行是虚构示例，展示格式；各团队按「怎么填」一节换成自己的真实入口。
> 工具仓若是多会话共用的工作副本，**跑之前先看它是不是停在别人分支上**（`git -C "$TOOLS_HOME" status -sb`）。

## 表

🔴 **具体命令只出现在本表**。规则、细则与 skill 里一律写「运行本表登记的 <能力名> 入口」，不抄命令：
命令换了只改这一处。下表中 `<…>` 都是占位，本仓不自带这些工具；本仓自带的只有标「本仓」的几行。

| 我要做什么 | 入口（按优先级，前者不通才走后者） | 探测（exit 0 = 入口在） |
|---|---|---|
| 查日志：产线 / 预发 / 测试环境（按模板聚合、按 pod / request_id 过滤、基线对比） | ① MCP `mcp__<log-server>__query_logs` ② `<日志查询 CLI>` | MCP：调 `list_envs` 有返回；CLI：`<日志查询 CLI> --describe` |
| 查库：产线 / 测试 DB 数据（只读；实例概览、主从判断） | `<DB 只读查询 CLI>` | `<DB 只读查询 CLI> --describe` |
| 查监控：服务指标（QPS / 错误率 / 耗时）基线对比、接口 TopN、K8s 资源、DB 与缓存服务端指标、慢 SQL / 锁 | ① MCP `mcp__<metric-server>__<tool>` ② `<监控查询 CLI>` | `<监控查询 CLI> --describe` |
| 查 CI 流水线 / MR 状态（`has_conflicts`、`detailed_merge_status`、`head_pipeline`） | ① CI MCP（`list_pipelines` / `get_merge_request_pipelines`）② 代码托管 API 直连 | `curl -s -o /dev/null -w '%{http_code}\n' -H "PRIVATE-TOKEN: ${GITLAB_TOKEN}" "<gitlab-url>/api/v4/version"` → `200` |
| 查部署：各集群 / 环境当前跑的版本 | `<部署平台查询 CLI>` | `<部署平台查询 CLI> --describe` |
| 查配置：配置中心当前值 | `<配置查询 CLI>` | `<配置查询 CLI> --describe` |
| 发布范围分析：两个 tag 之间的改动、依赖是否在默认分支 | git（配置 `commands.git`）+ `<发布范围脚本>` | `git --version` |
| 服务定位：短名 → 完整服务名 / 仓 / 负责人 | `<服务目录 CLI>` | `<服务目录 CLI> --describe` |
| 耗时拆分：两窗口对比，按可用区 / 版本 / 调用方分组，拆比例变化与组内变化 | `<耗时拆分脚本>` | `<耗时拆分脚本> --describe` |
| 测试环境入口：部署到隔离组、网关探针（不存在路径看 404 / 503） | `<测试环境部署 CLI>`；探针：`curl -s -o /dev/null -w '%{http_code}' -H "<路由 header>: <隔离组>" "${TEST_GATEWAY_URL}/v1/<srv>/__probe_does_not_exist__"` | `<测试环境部署 CLI> --describe` |
| 文档平台：块编辑、目录列举、评论读取（内置飞书适配；其他平台见 [adding-an-im.md](../dev/adding-an-im.md)） | `lark-cli docs` / wiki 接口（编辑规程见 [lark-editing.md](../writing/lark-editing.md)） | `lark-cli --version` |
| 在线表格写入（治理明细、指标趋势） | `<表格 CLI>`；指标落地走配置 `commands.metrics-sink` | `<表格 CLI> --version` |
| IM 通知 / 群消息（内置飞书适配；钉钉、企业微信等见 [adding-an-im.md](../dev/adding-an-im.md)） | 配置 `commands.notify`（`sh -c`，正文走 stdin）；飞书回复规程见 [lark-messaging.md](../writing/lark-messaging.md) | `echo test \| sh -c "$HARNESS_NOTIFY_CMD"` |
| headless agent（定时任务里跑一段指令） | 配置 `commands.claude` + `claudeArgs`，指令追加在参数之后 | `"$HARNESS_CMD_CLAUDE" --version` |
| 规范路由：按 diff 算 review 必读规范（本仓） | `harness tool review-standards-route --repo <被审仓>` | `harness tool review-standards-route --describe` |
| 规范可达性 / 工具引用核验（本仓） | `harness tool spec-reachability`；`harness tool tool-ref-verify --scope standards` | 各自 `harness tool <名> --describe` |

## 怎么填

每行三样，缺一不加：

| 列 | 写什么 | 不写什么 |
|---|---|---|
| 我要做什么 | 用**动作**描述（「查日志」「提 MR」「发消息」），覆盖的环境写进括号 | 工具名（AI 是按要做的事来找的） |
| 入口 | 按优先级列 ①②③，MCP 写 `mcp__<server>__<tool>` 形态；有稳定公开入口（如工具仓的 `bin/<id>`）一律写公开入口，没有的写实现路径并标「无 bin 入口」 | 用法、参数解释、踩坑（放进入口自己的文件） |
| 探测 | 一条**真跑过**的命令，exit 0 = 入口在 | 「应该能跑」的命令 |

建议覆盖的行（按团队实际有无取舍）：日志、DB、监控（指标 / 慢 SQL / 中间件 / K8s / 告警 URL）、CI、
代码事实（某服务 / 符号在哪个仓、产线跑的是哪个 ref）、资源归属（表 / 索引 / Topic / API 属于哪个服务）、
现象 → 已有排查结论、测试环境部署 / 共享测试环境 / 打 tag、提 MR / release 合并、需求管理系统（单号 / 排期 / 节点）、
IM / 文档平台（示例：飞书）、需求 → 工具反查。

⚠️ **`--describe` / `--version` 只证「入口在」，不证「能用」**：token 过期、MCP 掉线时它们照样 exit 0。
要证能用得跑一次**真只读调用**（`list_envs` / 一条 `SELECT 1` / 一个 `/version`）——「跑通」与「跑过」
不是一回事（`rules/always-on.md` §2b 同源判据）。

🔴 **MCP 类入口先看自己的工具列表，再看配置**。
配置文件里配着某个 server，**不代表本会话能用**——MCP 工具是会话启动时
载入的，配了没载入 = 工具列表里没有。此时去 curl 那个端点只会拿到
`401 + www-authenticate: Bearer`（OAuth 未握手），去别的仓找同名工具也找不到。
**判据：`mcp__<server>__<tool>` 出现在我自己的工具列表里，才算这个通道存在；不在就立刻走下一优先级。**
下一优先级通常是官方 CLI（认证独立于 MCP，单独查登录状态）。

> **触发时机与载体（`rules/always-on.md` §0.6 自检）**：触发点是「我要下一句『这个 MCP 通道没有 / 这个能力不存在』，
> 或者准备去找某个 MCP 通道」的那一刻，**不是打开本文件的时候**。
> 载体：`rules/always-on.md` §1「查证通道」每轮指路到本文件，另可在使用它的 skill 里放一份就地版本。
> ⚠️ **无机械门**：判「我是先看工具列表还是先翻配置」要读过程、静态判不了。
> 别把它当门——它是给已经想到去查的人省掉一串无效探查。

## 怎么维护这张表

- **只加「能力 → 入口 → 探测」三样**。任何一句解释都该放进那个入口自己的文件——重复的解释会漂移，
  而漂移的两份 AI 判断不出哪份新（`docs/process/ai-facing.md` §二 #5「一个事实只有一处」）。
- **有 bin 入口一律写公开入口（如工具仓的 `bin/<id>`）**；确实没有 bin 入口的才写实现路径，**并在格里标「无 bin 入口」**。
  能力反查工具的 `usage` 若对两者一律打实现路径，**不能照抄**。
- **每行的探测命令必须是真跑过的**：新加一行就连着跑一遍，跑不通就不要写进表。
  写完命令不等于命令对——「本机能跑」与「对」长得一模一样。
- **日志 / 库 / 监控 / CI 这四行与 `rules/always-on.md`「查证通道」同源，改一边必须改另一边**。
  这一处没有机械门（判「两个文件里的入口名一致」要读语义），**第二次漂移就升级成 CI 检查**。
