# facts —— 动态事实层示例：原子工具的接入约定

体系架构里「动态事实」层放的是**原子工具**：一个工具只取一件运行时事实就返回，不含阈值、不下结论、不规定调查顺序（判断和顺序归编排层，见 [tooling-layers.md](../../docs/process/tooling-layers.md)）。
这类工具因团队而异，所以不进 `harness` 核心；本目录用两个可运行的例子演示**接入约定**，接自己的平台时照这个约定写。

| 示例 | 取什么 | 依赖 |
|---|---|---|
| [`db-query`](db-query/main.go) | 执行一条只读 SQL，返回行 | `FACTS_DB_CLI`：一个从 stdin 读 SQL、输出带表头的制表符分隔结果的数据库客户端命令 |
| [`lark-messages`](lark-messages/main.go) | 读一个飞书群最近的消息 | `lark-cli`，已用运维者身份登录 |

```sh
go run ./examples/facts/db-query --describe
FACTS_DB_CLI='mysql --batch --raw -h127.0.0.1 -ureadonly shop' \
  go run ./examples/facts/db-query --sql "SELECT id, state FROM user_coupon WHERE order_id = 'o1'"
go run ./examples/facts/lark-messages --chat-id oc_xxx --limit 20
```

## 约定

| 约定 | 为什么 | 示例里怎么做 |
|---|---|---|
| **`--describe` 自描述** | AI 不该靠记忆猜参数；平台一升级，猜的参数就全错 | 打印 JSON：用途、是否只读、参数、依赖的配置、各种返回 |
| **统一输出信封** | 调用方只认一种形状 | [`envelope`](envelope/envelope.go)：`status`（ok / blocked / error）、`result`、`error.class`、`next_actions` |
| **「查不到」和「没查成」必须可区分** | 两者输出一样时，工具坏了会被当成「没有数据」，结论直接错 | 客户端报错、未登录一律 `status: error` 并带 `error.class`（config / auth / timeout / upstream），绝不返回空结果冒充 |
| **错误带下一步** | AI 拿到错误能自己纠正，而不是放弃或瞎猜 | 每个错误都附 `next_actions`，例如未登录时提示由运维者执行 `lark-cli auth login` |
| **安全检查在工具里，且先于一切** | 不能指望调用方守规矩 | `db-query` 只放行单条只读语句，写关键字（含藏在 `WITH` 里的 `DELETE`、`INTO OUTFILE`）一律 `blocked`；没配数据库时写语句同样先被拦；查询总带行数上限与超时 |
| **退出码表达成败** | 「命令跑了」不等于「取到了」 | 0 取到 / 1 被安全规则拦下 / 2 工具或依赖出错 |
| **只取事实，不下结论** | 判断放进工具，换一个域就全错 | 返回原始行与原始消息，不判断「这算不算异常」 |

🔴 工具里的只读检查是**第二道**防线：数据库账号本身也要只读。
