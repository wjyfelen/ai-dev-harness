# 性能机械门禁（把清单从"靠人记"变成"跑得出数字"）

> **为什么要这份**：`checklist.md` 列出了要查什么，但 review 仍然会抓到「性能自证四项未写」——
> **清单再好，没有机械门禁就会被跳过**。
> 本文只管"怎么让它跑起来"，不重复"要查什么"。
>
> 🔴 **贯穿纪律：每一层都先跑不 fail、拿到真实误报率再决定要不要挡门。**
> 不出数字就开 fail CI，一周内必被关掉——与「三项质量门槛必须跑工具拿数字」同理。

## 零、这套门禁能盖住多少（先认清边界）

🔴 **性能问题一律按三步走，前一步消不掉才进下一步**。
可达性：[`skills/dev-flow/`](../../skills/dev-flow/) ③ 关加载 [`../process/dev-flow.md`](../process/dev-flow.md) §性能自查，那里就地写了这三步并指回本节；本节给每类问题落在哪一步。

| 步 | 做什么 | 验什么 | 为什么不能省 |
|---|---|---|---|
| ① 静态处理 | 静态扫描报出风险写法 → **先在写法上优化掉**（能不查就不查、加 LIMIT / 分页、补索引、拆 JOIN、加缓存） | 写法 | 成本最低，大部分风险在这一步消掉 |
| ② 测试环境验证 | 测试环境跑一遍，看结果对不对、EXPLAIN 走没走预期索引、驱动方向对不对 | **对不对**（逻辑、执行计划的形状） | 产线不试错；测试环境跑通只证明逻辑对，**证明不了量级扛得住** |
| ③ 产线跑一条 | 优化后仍有量级风险的，在**读库**、低谷、加 `/*+ MAX_EXECUTION_TIME(N) */`，用**最大的那个 key** 跑**一次**；JOIN / 扫描量类先跑 EXPLAIN（不真执行）多数就够 | **扛不扛得住**（真实耗时、扫描行数） | 测试环境数据量差太多，量级只有产线验得出；单条只读压不垮库（打高 CPU 靠并发），被超时掐掉本身就是结论：不能上 |

拿典型问题形态对照，**静态手段能完整给出结论的有一类、部分给出的有一类**；其余是「静态能报风险、结论在后两步」：

| 问题形态 | ① 静态能做到哪 | 结论从哪来 |
|---|---|---|
| 无上限维度上的 COUNT（量级失控）＋ 失败不写缓存（失败放大） | **COUNT 量级**：能报风险（按无上限维度做 COUNT，需量级标注）。**失败放大**：靠 `checklist.md` §六-25（singleflight + 负缓存）＋ 本文 R-6（待实现） | COUNT 量级：③ 产线跑一条；失败放大：② 超时注入单测——模拟查库超时，断言连续 N 次请求只查库 1 次。⚠️ 实际修法也可能是改方案绕开（见 `checklist.md` §六-25） |
| 某用户维度数据无限增长（写入侧无上限） | 能报风险——风险在**写入侧**：写入路径没有按维度设上限（同一 `user_id` 可无限写入、代码无次数上限校验，需量级标注写明该维度应有上限） | ② 验上限逻辑生效（超上限还能不能写）；③ 产线查行数最多的几个 user 已涨到什么量级、按该 user 查列表多慢 |
| 按某个父 id 的线性成本（明细特别多的父记录） | 能报风险：按父 id 对明细表做 COUNT 或无 LIMIT 查询（需标注哪些表按哪个维度无上限，标**量级**不标行数） | ③ 产线读库用最大的父 id 限时跑一次 |
| JOIN 驱动方向与两侧放大 | 能报风险：两侧都是无上限大表、被驱动表关联列无索引、大表一侧无过滤。**驱动方向静态永远判不了**（优化器运行时按统计信息选） | ② / ③ 的 EXPLAIN：直接显示谁驱动谁、每侧扫多少行；分布不均才对最大 key 真跑 |
| 缺索引 / 扫描行数 ≠ 表行数 | 🟡 **部分**：WHERE 列完全无索引 ✅（拿表结构比最左前缀，表结构可取团队维护的 ER / DDL 快照）；索引失效写法（列上套函数 / 隐式类型转换 / `OR` / `LIKE '%x'`）🟡 可写规则（待建） | 有索引但区分度低、范围太宽导致扫描量大 → ③ EXPLAIN |
| 循环内 SQL / 远程调用（N+1） | ✅ **唯一能完整机械命中的一类**（R-2） | ① 静态 |

🔴 **「静态给不了结论」不等于「事前判不了」**：结论在 ② ③。
**三步能在上线前拦住绝大多数 SQL 写法与量级问题**（上表六类全部属此：查询侧看全量扫描，写入侧看有没有上限），但有两个前提、两个盲区：
- 前提：① 要先**报得出来**——依赖静态规则（R-6 等多数待实现）与**量级标注**（哪些表按哪个维度无上限），要先建；报不出来后两步不会启动。
- 盲区：**并发与锁竞争**（单条跑得快 ≠ 高并发不排队，热点行跑一次 SQL 验不出）；**业务量自然增长**（代码有上限，但用户数、业务量本身翻倍）——这两类靠压测与定期巡检（`evidence.md` 的 digest 巡检），不在上线前三步里。

③ 若有 DBA 基线（扫百万行耗多少时间与 CPU），扫描量大的可以用「EXPLAIN 预估行数 × 基线单位成本 × 调用频率」推算，不必每条都真跑。

**所以不要指望加 linter 解决最关心的问题。** 但这一类值得盖，且成本近乎零；
量级级问题走 [`evidence.md`](evidence.md) 的 EXPLAIN 与 digest 巡检。

## 一、流程门禁（P0，成本最低、收益最直接）

| 门禁 | 判据 | 谁执行 |
|---|---|---|
| MR 必含「性能自证四项」小节 | description 缺 [`../code/engineering-practices.md`](../code/engineering-practices.md) §6.1 那四项 → fail | CI 检查文本 |
| 改了 DAO / SQL 必附 EXPLAIN | diff 命中 DAO 文件或 SQL 常量，而 description 无 EXPLAIN 小节 → fail | CI 检查文本 |

🔴 **CI 不连产线库。** 产线只读通常走临时 token（时效短、人工申领），CI 没有常驻凭证。
**门禁机械化、取证人工化**——CI 只判"有没有附"，不自己去查。

## 二、静态门禁：golangci-lint 基线

🔴 **必须增量**：`golangci-lint run --new-from-merge-base=origin/main`。
老仓库全量开会出几千条存量违规，当天就会被关掉。

### 真正对得上本清单的（不在官方 performance 分类里）

| linter | 官方描述 | 对应清单 |
|---|---|---|
| `noctx` | Detects function and method with missing usage of `context.Context` | §五-22 超时 —— **没 ctx 就没超时**，最值钱 |
| `sqlclosecheck` | Checks that `sql.Rows`, `sql.Stmt`, `sqlx.NamedStmt`, `pgx.Query` are closed | §四-21 资源 |
| `rowserrcheck` | Checks whether `Rows.Err` of rows is checked successfully | §四-21 |
| `bodyclose` | Checks whether HTTP response body is closed successfully | §四-21 |
| `fatcontext` | Detects nested contexts in loops and function literals | §二 调用模式 |
| `contextcheck` | Check whether the function uses a non-inherited context | §五 下游 |

### 官方 performance 分类（仅 5 个）

`prealloc`（slice 预分配）· `perfsprint`（`fmt.Sprintf` 有更快替代）· `makezero`（非零初始长度的 slice）·
`durationcheck`（两个 duration 相乘）· `unqueryvet`（`SELECT *` 检测）

### `gocritic` performance 标签（13 个 checker，**默认全关**）

`appendCombine` · `hugeParam` · `rangeValCopy` · `rangeExprCopy` · `indexAlloc` · `stringXbytes` ·
`equalFold` · `preferDecodeRune` · `preferFprint` · `preferStringWriter` · `preferWriteByte` ·
`sliceClear` · `zeroByteRepeat`

热路径上收益最大的两个是 **`hugeParam`**（大结构体值传递）和 **`rangeValCopy`**（循环拷大对象）——
请求上下文、订单详情这类大结构体一次拷贝几百字节到几 KB。
`preferFprint` / `preferWriteByte` / `zeroByteRepeat` 收益低噪音大，建议关掉。

## 三、静态门禁：自研 8 条规则

**前 4 条查"发现"，后 4 条查"防护"。** 现成工具的覆盖情况要逐个核实，下表是核实时的结论。

| 规则 | 判据 | 🔴 例外（不写例外必被噪音淹掉） | 现成工具 |
|---|---|---|---|
| **R-1 无界 SELECT** | SQL 常量含 `SELECT`、不含 `LIMIT` | ① WHERE 命中主键或**完整唯一键**等值 → 最多 1 行<br>② 聚合且无 `GROUP BY`（`COUNT/SUM/MAX`）→ 恒 1 行<br>③ 小配置表白名单<br>④ SQL 已拼分页变量 | **无**（`unqueryvet` 规则很少，明确不含 missing LIMIT） |
| **R-2 循环内查询（N+1）** | 循环体内有 DB 调用 | 分页循环本身（每轮查一页） | `unqueryvet`（已进 golangci-lint，但社区小、无误报说明 → 先当建议项） |
| **R-3 定时任务无节流** | job 包里函数有循环 + DB 调用，调用链无 `time.Sleep`/`Ticker` | 单次执行的 job | 无 |
| **R-4 `IN` 未分片** | 拼 `IN (...)` 的参数是 slice，未经 chunk 函数、也无长度上限校验 | 已有数量上限校验的 | 无 |
| **R-5 DB 调用无 ctx** | 用裸 `Query`/`Exec`/`QueryRow` 而非 `*Context` 变体 | — | **`noctx` 现成** |
| **R-6 缓存无击穿防护** | 新增缓存读取既无 singleflight 也无负缓存 | — | 无 |
| **R-7 扇出无上限** | `errgroup`/goroutine 扇出无 `SetLimit`、也非固定 worker 池 | 固定小于 N 的并发 | 无 |
| **R-8 下游无降级开关** | 新增非核心下游调用，conf 里无对应 flag | 核心链路 | 无 |

R-3 / R-4 / R-6 / R-7 / R-8 不是新增要求，是把清单里 §一-9（批间 sleep）、§二-15（批量上限）、
§三-18（缓存击穿）、§六-26（扇出）、§五-22（熔断降级）**机械化**——这些不做成门就全靠人记。

### 先量覆盖面再选实现

动手前先量：仓里含 `SELECT` 的字符串常量有多少、其中不含 `LIMIT` 的多少、SQL builder 用量多少。

⚠️ 行级 grep 量出的是**上界**：多行反引号 SQL 的 `LIMIT` 在下一行会被算成"不含"，
真 analyzer 会拼完整常量再判，实际更低。**若 raw SQL 是绝对主体（相对 builder 一个数量级以上），
字符串级判据就盖得住主要面。**

### 实现建议

- **R-1 先做原型并量误报率**，见下节「R-1 实测：误报率与例外表」
- R-3/R-4/R-6/R-7/R-8 要看调用链，用 `go/analysis`（必要时 SSA）
- 接法：golangci-lint 的 `custom` plugin，或先当独立 `go vet -vettool` 跑，不进 CI
- 🔴 **不要把门禁架在小众 linter 的 custom rules DSL 上**——社区小、文档无误报说明

## 四、动手顺序

1. **流程门禁两条**（半天）—— 立刻止住"这一关被跳过"
2. **R-1 单条 analyzer**（半天）—— 出误报率
3. golangci-lint 基线（增量、先不 fail）—— 看噪音量
4. 其余自研规则，按问题出现频率排

**每一步先出数字再上门禁。**

## 五、R-1 实测：误报率与例外表

原型：`go/parser` 独立扫描（不依赖被扫仓库能编译），遍历 `*ast.BasicLit` + 常量拼接 /
`fmt.Sprintf` 模板 → 拼出完整 SQL → 分桶判定。输出位置一律为**从仓库根起算的完整路径 + 行号**。

### 三轮迭代的形态

| 轮次 | 改了什么 | HIT 量级 |
|---|---|---|
| 第 1 版 | 只判「含 SELECT 且不含 LIMIT」 | **上千条** |
| 第 2 版 | 排除 worktree 副本 / 备份 / test 目录；新增例外：SQL 片段、外层聚合、`IN` 约束 | 几十条 |
| 第 3 版 | 判定前剥 SQL 注释；模板占位符例外 | 再降一截 |

结论：**判据本身可用，但例外表决定一切** —— 不带例外表的 R-1
噪音远大于可用版本，开了当天就会被关掉。

### 逐条看出的四类误报

| # | 类型 | 示例 | 能否机械修 |
|---|---|---|---|
| ① | **模板占位符**（LIMIT 运行时拼入） | `SELECT id FROM t {WHERE_CLAUSE} ORDER BY id DESC {LIMIT_CLAUSE}` | ✅ 可修 |
| ② | **SQL 内联注释挡住聚合匹配** | `SELECT /* repo.getCount */ count(*) FROM ...` —— 是聚合，但 `/* */` 让 `SELECT COUNT(` 匹配不上 | ✅ 可修（判定前剥注释） |
| ③ | **唯一键列名不叫 `*id`** | `WHERE url = ?`、`WHERE guid = ?` | ❌ **需要表的唯一键清单**（可从 `SHOW CREATE TABLE` 生成），纯字符串判不了 |
| ④ | **小配置表全量加载（有意的）** | 部门配置表的 `GetAll…` | ❌ **需要人定白名单** |

### 例外桶（第 3 版）

| 桶 | 判据 |
|---|---|
| `EXEMPT_FRAGMENT` | 不以 `SELECT`/`WITH` 开头 = SQL 片段/子查询，被拼进外层 |
| `EXEMPT_AGG` | 整条以 `SELECT COUNT(`/`SUM(`… 开头（外层聚合恒 1 行） |
| `EXEMPT_PKEQ` | `WHERE` 含 `\w*id = ?` 且无 `IN (` |
| `EXEMPT_IN` | 含 `IN (` —— 结果集受列表长度约束，**列表上限归 R-4 管，不是 R-1** |
| `EXEMPT_TEMPLATE` | 含 `{LIMIT_CLAUSE}`/`WHERE_CLAUSE` 等占位符 |
| `UNKNOWN_DYNAMIC` | 有动态拼接/格式化，LIMIT 可能在别处 → **待人核，不算 HIT** |

### 🔴 分场景开，不要一刀切

| 范围 | 建议 | 理由 |
|---|---|---|
| C 端核心服务 | 增量模式 + **fail** | 延迟敏感路径，无界 SELECT 就是隐患 |
| 管理后台服务 | 增量模式 + **只 warn** | HIT 大半在这里，全量加载是常态，③④ 两类误报集中 |
| 样本少的仓 | 增量模式 + 先 **warn** | 样本太少，先观察 |

增量模式指 `--new-from-merge-base=origin/main`：一次 MR 通常只涉及 0~2 条 SQL，
**人工确认成本极低**；而全量存量不该阻塞任何人。

### 还缺什么才能收敛 ③④

1. **表的唯一键清单** —— 从产线 `SHOW CREATE TABLE` 批量生成（DB 只读查询工具的 `SHOW` 通常不被 scope 拦）
2. **小配置表白名单** —— 要人定。判据建议：行数级别固定（部门、地区、模板这类）且业务上必须全取
