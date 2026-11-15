# 性能取证手段谱系（发现问题用什么，各层管什么）

> 配套：[`checklist.md`](checklist.md)（查什么）、[`gates.md`](gates.md)（怎么挡门）。
> 本文管**怎么找到问题**。
>
> 落地到自己团队时，每条结论标注 **【实测】**（真跑过并看到结果）或 **【未验证】**（卡在什么地方）。
> 本文的通道状态列是模板，按自己的基础设施填。

## 一、六层谱系：各管各的，不可互相替代

| 层 | 手段 | 能查到的问题 | 典型状态 |
|---|---|---|---|
| 1 写法 | golangci-lint + gocritic | 分配浪费、大结构体拷贝、缺 ctx | 见 `gates.md` |
| 2 模式 | 自研 R-1~R-8 | 无界 SELECT、N+1、无节流、未分片、无兜底 | 见 `gates.md` |
| 3 执行计划 | `EXPLAIN` | 缺索引、全表扫描、JOIN 放大 | 通常可用 |
| 4 **实际执行统计** | `performance_schema` digest | **扫描/返回比、真实耗时排序、P99** | 常卡在权限 |
| 5 运行时分解 | 接口耗时构成面板 + access_log | 慢在 DB 还是下游、分位分布 | **多数团队已有，未用满** |
| 6 运行时内部 | pprof / GC / goroutine / eBPF / 分布式 tracing | 锁竞争、泄漏、跨服务扇出 | 看数据源配没配 |

**第 5 层零成本立刻可用，第 4 层性价比最高。**

## 二、第 5 层：已经有了，只是没系统用（零成本）

### 「单接口耗时构成」面板

排查慢接口的**第一站**，不用猜是 DB 慢还是下游慢。

如果框架按调用类型（DB / HTTP 下游 / 缓存 / RPC）记录了每次调用的耗时，
就能把**一个接口的总耗时拆开**，查询形态大致是：

```sql
-- 表名、列名均为占位，按自己的监控存储替换
select sum(<耗时列>) from <各调用类型的耗时表>
where <时间过滤> and <入口接口列> = '<接口>' group by <调用类型列>, <下游名列>, <时间桶>
```

这正是「性能按维度拆不按行数」那条原则的现成实现。理想的面板每个维度一张表，带：
`count` · `命中率` · `avg_time` · `<10ms/<50ms/<100ms/<200ms/<500ms/<1000ms/>1000ms` 分布 · `失败率`。

⚠️ 先确认 AI 能用的监控查询工具支不支持这个面板的数据源类型——不支持时要按分钟复算只能去扒 access_log。

### access_log 的 `duration_ms`

入口 access log 记录带入口耗时，下游调用的 access log 带下游单次耗时——
**不用任何额外工具就能按接口/按下游算分位**。

> 示例：入口耗时减去各次下游耗时之和，若剩下的是大头，瓶颈就不在下游——
> 这种分解是免费的。

### 其它常见数据源

eBPF 网络观测（看代码没埋点的网络时延）· 分布式 tracing（跨服务扇出；日志里 `traceparent` 是否在传）·
离线数仓（算分布/量级，**不打线上库**）· 长期指标存储（GC / goroutine / 内存）

## 三、第 3 层：EXPLAIN

### 通道

走 DB 只读查询工具（见 [`../process/capabilities.md`](../process/capabilities.md)）：`EXPLAIN SELECT ...`。

- 先确认语句真送达 MySQL（返回的是列名错之类的 SQL 错误，而不是权限错）
- ⚠️ 查询工具若有「禁止 `SELECT *`」之类的本地预检，常常只认 `SELECT/WITH/...` 开头——
  `EXPLAIN` 开头会被直接跳过，于是 `EXPLAIN SELECT *` 也会绕过检查——**自己别用 `SELECT *`**

### 六条机械判据

| 判据 | 级别 |
|---|---|
| `type = ALL` | 🔴 fail（全表扫描） |
| `key` 与 `possible_keys` 皆空 | 🔴 fail（连候选索引都没有） |
| `Extra` 含 `Using join buffer (Block Nested Loop)` | 🔴 fail（JOIN 一侧无索引，行数相乘） |
| `type = index` 且 `rows` 大 | ⚠️ warn（全索引扫描） |
| `Extra` 含 `Using filesort` / `Using temporary` | ⚠️ warn |
| `rows` 超阈值 | ⚠️ warn |

> 示例：对 `WHERE created_at > ?` 单条件做 EXPLAIN 得到 `type=ALL, key=空`，看似「缺索引」。
>
> ⚠️ **但这类结果不能直接当待办**（坑 4）：代码里真实的 WHERE 往往还有别的条件，
> 真实计划可能走别的索引，**单条件结论套不上去**；还要确认这条查询在生产上真的有调用方。

### 🔴 四个坑（不写进文档会误导）

1. **`rows` 是优化器估算，不是实际扫描行数**，基于统计信息、可能差数量级。
   「表有多少行 ≠ 这次查询扫多少行」这个坑换了形态还在——真实行数只有第 4 层能给
2. **参数值决定计划**。代码里是 `?`，EXPLAIN 要真实值；数据倾斜时不同值走完全不同的计划
   （数据特别多的用户 vs 普通用户、`IN` 列表 10 个 vs 1000 个）。**附 EXPLAIN 必须写明用了什么值、为什么选它——
   要拿最坏值，不是随手一个**
3. **`EXPLAIN ANALYZE` 会真执行查询，产线绝对禁用**
4. 🔴 **EXPLAIN 的 WHERE 必须和真实查询逐字一致**。少一个条件、多一个条件，优化器选的索引就可能不同——
   拿简化过的 SQL 出的计划去下结论，等于没验。同理：**先确认这条 SQL 真有调用方**，
   死代码的执行计划再差也不是待办（见上方示例）

## 四、第 4 层：实际执行统计（性价比最高）

### 两张表选一张

| | 对象 | 特点 |
|---|---|---|
| 原始 | `performance_schema.events_statements_summary_by_digest` | 数值型，可排序/算比值，**做判据用这个** |
| 视图 | `sys.statement_analysis` | 已格式化成 `1.23 s` 字符串，人看方便、不能排序 |

⚠️ **单位**：`*_TIMER_WAIT` 是**皮秒**。`/1e9` = 毫秒，`/1e12` = 秒。搞错差 12 个数量级。

### 核心指标：扫描行数 / 返回行数比

**找烂查询最快的单一指标，不需要任何领域知识。** 扫 100 万行返回 10 行 → 比值 10 万。

```sql
SELECT SCHEMA_NAME, DIGEST_TEXT, COUNT_STAR,
       ROUND(AVG_TIMER_WAIT/1000000000, 2) AS avg_ms,
       SUM_ROWS_EXAMINED, SUM_ROWS_SENT,
       ROUND(SUM_ROWS_EXAMINED / GREATEST(SUM_ROWS_SENT, 1), 1) AS examined_per_sent,
       SUM_NO_INDEX_USED, LAST_SEEN
FROM performance_schema.events_statements_summary_by_digest
WHERE SCHEMA_NAME = '<your_db>' AND SUM_ROWS_EXAMINED > 1000000
ORDER BY examined_per_sent DESC LIMIT 20
```

### 另外四个用途

| 用途 | 排序键 | 找什么 |
|---|---|---|
| 最贵的查询 | `SUM_TIMER_WAIT DESC` | 累计吃掉最多 DB 时间——**高频小查询会浮上来**（列表页 COUNT 那类） |
| 没用索引 | `SUM_NO_INDEX_USED > 0`，按 `COUNT_STAR * SUM_ROWS_EXAMINED DESC` | 真实执行过的全表扫描（比 EXPLAIN 的估算硬） |
| 长尾 | `QUANTILE_99 DESC`（MySQL 8+） | 平均值会骗人，P99 不会 |
| 落盘 | `SUM_CREATED_TMP_DISK_TABLES > 0 OR SUM_SORT_MERGE_PASSES > 0` | 对上 EXPLAIN 的 `Using temporary`/`Using filesort` |

### 🔴 四个限制

1. **统计是累计值，不是时间窗**——从实例启动或上次 `TRUNCATE` 至今的总和。
   **只能看相对排序，不能问"最近一小时最慢的是谁"**；要时间窗得两次快照做差
2. **digest 表有容量上限**（`performance_schema_digests_size`，默认 10000）。溢出会出现
   `DIGEST_TEXT` 为 NULL 的汇总行——看到 NULL 行说明统计已不完整
3. **只反映当前实例**，主库和各从库统计完全不同
4. **`FIRST_SEEN`/`LAST_SEEN` 要一起看**——`LAST_SEEN` 三个月前的烂查询可能代码早删了

### 通道（常见卡点）

| 通道 | 常见卡点 |
|---|---|
| DB 只读查询工具 | ① 权限 scope 允不允许 `performance_schema`（常见 `information_schema` 被拦、`SHOW` 不拦）② 工具若有基于本地 DDL 索引的表名预检，系统表找不到时如何处理 |
| 监控平台的 MySQL 数据源 | 若有指向产线读库的 MySQL 数据源，可在监控平台的 Explore 里直接粘 SQL，绕开临时 token 的时效限制；但 AI 侧的监控工具通常只能跑挂在已有面板上的查询，需人工在 Explore 里先试一条 |

### 落成什么流程

**不是 per-MR 门禁**——它是累计统计，和"这次改动"对不上。合理形态是周期巡检：

| 频率 | 跑什么 | 产出 |
|---|---|---|
| 每周 | 扫描/返回比 + 总耗时 + 无索引 | 一张按严重度排序的「产线最烂查询」清单 |
| 上线后 24h | P99，对比本次涉及的表 | 新代码有没有引入长尾 |
| 故障复盘 | 两次快照做差 | 故障窗口内哪条查询暴涨 |

**分工：EXPLAIN 管「这次要上的 SQL 行不行」（拦新增），digest 巡检管「产线现在最烂的是谁」（挖存量）。**
存量类问题只有后者能主动发现。
