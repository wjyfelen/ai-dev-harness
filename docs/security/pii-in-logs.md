# 个人信息不进日志

`secrets.md` 管的是 token / 密钥，**这份管用户的个人信息**（PII）——两者的判据不一样：
token 有框架的脱敏名单兜底，PII 没有，框架不认识 `user_email` 这种业务字段。
同型问题通常成片出现：修掉一处之后要全量扫（见 §全量扫一个仓的方法）。

## 什么算 PII（判据）

**算**：邮箱 · 手机号/电话 · 姓名（含收件人、联系人姓名）· 证件号（护照/身份证）·
生日 · 地址 · 银行卡号 · 用户 IP · 邮件正文（里面带姓名与联系方式）

**不算**（这些是排查要用的定位键，该留就留）：post_id · comment_id · user_id · session_id ·
分类 id · 状态码 · 条数 · 国家码 · 时间戳

🔴 **判 PII 看的是字段语义，不是字段名长相**。`category_name` / `tag_name` /
`site_name` 都带 name，都不是个人信息；`Recipient` 不带 name，却是收件人姓名。

## 三种形态，第三种最容易漏

### ① 直接把字段打进去

```go
logger.Warnf("%s user %d login email %s invalid", reqID, uid, loginEmail)  // ❌
```
最好认，也最容易被 grep 到。**这一档可以做成机械门**（见文末）。

### ② 整包打印一个带 PII 字段的结构体

```go
logger.Infof("%s profile check: %+v", reqID, userInfo)  // ❌ userInfo 里有 PhoneNumber
logger.Infof("%s contactInfo:%s", reqID, mustMarshal(contactInfo))  // ❌
```
🔴 **写的人看不见问题**：他看到的是 `userInfo`、`info`、`msg` 这样的变量名，
看不见里面有什么。典型如 `ContactInfo` 带 `PhoneNumber` + `HomeAddress` + `UserIP` 三类敏感信息，
可能被好几个地方整包打印，没有一处是作者存心要打手机号
（现值：`git grep -nE '%\+v|Marshal' origin/main -- '*.go' | grep -i contactinfo`）。

### ③ 打的是字节，但能还原回 PII —— 最隐蔽的一条

```go
logger.Infof("%s [MQ] Received post published message, event: %+v", reqID, msg)  // ❌
```

假设 `msg` 是 MQ 消息结构体，字段看着全是 ID 类，**但它带一个 `payload []byte`**（gzip 压缩过的业务 JSON）。
`%+v` 对 `[]byte` 会按十进制逐字节打出来：

- 单条日志很长，绝大部分是 `payload:[31 139 8 0 ...]`
- 把那段字节数组抠出来解压 → 明文 JSON
- 里面就是 `email`、`phone`、`name` 这类字段

**「日志里只有数字」不等于安全**。判据：只要日志里落了完整的序列化载荷（gzip 字节、
base64、hex、protobuf 二进制），就当它等于明文——多一步解码而已。

**同一形状也有不用解码的版本**：

```go
slog.Info("consume event", "payload", string(msg))  // ❌
```

原始报文里的 `name` / `email` / `phone` 明文直接可读，不需要任何解码。
**判据与上一条完全一样：整包载荷进日志 = PII 进日志**，
区别只是这次连"多一步解码"都省了。

🔴 这类写法（`%+v` 打含压缩载荷的结构体、`string(msg)` 打原始报文）是 **MQ 消费入口的常见默认写法**，
不是个别疏忽——接手一个新仓时，先看它的 MQ consumer 第一行打什么。

🔴 **还有第四种形态在隔壁**：SQL 日志把 `args` 一起打出来（DAO 参数里可能带用户密码、
邮箱这类值）。那一条归 [secrets.md](secrets.md) §SQL 日志不要打 args，判据相同、别只读一份。

## 怎么改（三选一）

| 场景 | 改法 |
|---|---|
| 这个值排查时还得能对上 | 脱敏：`maskPhone(x)` / `maskEmail(x)` 这类公共函数 |
| 打的是整个结构体 | 给它加 `LogString()`，只输出定位键与口径字段，**nil 安全** |
| 这个值排查用不上 | 只打长度或条数：`len(x)` / `len(list)` |

🔴 **给结构体加的是 `LogString()`，不要实现 `String()`**：
`String()` 会被 `fmt` 的 `%v/%+v` 隐式调用，等于悄悄改掉全仓所有打印该结构体的地方；
`LogString()` 只在显式调用处生效，影响面封闭、看得见。
（例外：像 `APIKey` 这种**本身就是敏感值的专用类型**，实现 `String()` 只返回前 4 位是对的——
它没有"安全打印"和"完整打印"两种需求。）

## 全量扫一个仓的方法

🔴 **step 0：先扫产线日志，不要直接从代码开扫。** 代码侧交叉比对给出的是「**可能**会打 PII 的地方」，
产线日志给出的是「**正在**打的那几条」，后者可以直接排优先级，而且不会误报。
做法：用日志查询工具（见 [`../process/capabilities.md`](../process/capabilities.md)）拉一个业务高峰的时间窗，
按**文件维度**统计命中：日志查询结果里每条带产生它的源文件字段，
用邮箱形态（排除公司自有域名）、带区号的手机号形态等正则过滤后按源文件聚合，就能一眼定位到日志点。

命中经常集中在极少数文件上：代码侧扫出的候选可能有十几处，而真正在打 PII 的只有一两处。

⚠️ 两条边界：样本有上限（查询工具通常有返回条数封顶）、只覆盖扫得出形态的字段
（姓名扫不出来，得靠命中那条日志的上下文顺带发现）。**所以 step 0 定的是优先级，不是穷尽性**。

1. 先定日志函数全集，**必须带 `-A2` 抓跨行参数**，只抓单行会漏。
   本仓有多少处现查：`git grep -c -E '(logger|log|slog)\.(Info|Error|Warn|Debug)f?\(' origin/main -- '*.go' | awk -F: '{n+=$NF} END{print n}'`
2. 机械列出「含 PII 字段的结构体」清单——扫结构体定义块里的字段名
   （常见命中 `UserInfo`/`ContactInfo`/`ProfileDTO`/`TokenInfo`/`UserProfile` …）
   数量随仓库漂移，要现值就跑：
   ```sh
   git grep -n '' origin/main -- '*.go' | grep -v _test.go \
     | awk -F: '/type [A-Z][A-Za-z]* struct/{t=$0} /User(Email|Mobile|IP)|PhoneNumber|Passport/{print t}' \
     | sort -u | wc -l
   ```
3. 拿这份清单去交叉比对所有 `%+v`/`%v`/`Marshal` 的日志行
4. 🔴 **每条都要回去 `git show` 看结构体定义再下结论**：按变量名猜必然误报——
   `XxxAddressInfo` 名字像含地址姓名，查实字段全是 ID 与时间戳，不该改

## 机械门

钩子 [`pii-log-guard`](../../internal/hooks/pii_log_guard/)（`harness hook pii-log-guard`，`PreToolUse:Edit|Write`，命中 deny）。

🔴 **门放行 ≠ 合规。** 门只认固定字段名清单（**长相**），而上面 §什么算 PII 的判据是**语义**的——
门必然是真子集。别把「门没报」读成「这段没问题」。

**只做一档：单行、形态①** —— 日志调用同一行里，某个 PII 字段名以**裸值形式**被传进去，
且该 token 没有被包在脱敏调用里（脱敏函数 / `len(` / 哈希 …；
完整清单以 `internal/hooks/pii_log_guard/guard.go` 的 `sanitizerRe` 为准，写在这里必然漂移）。

两处容易写错、门里已经处理掉的：**字符串字面量要先挖空**（`"...empty userEmail"` 打的是别的东西）、
**脱敏痕迹要绑定到命中的那个 token**（整行扫的话 `len(list)` 会把同行裸打的邮箱一起赦免）。

**故意不覆盖的三处**（别当成已覆盖）：形态 ② ③，以及**参数换行的跨行日志调用**——
判它们要么需要变量类型、要么看不到调用头，纯文本硬做必然误报，
而**误报的门会被绕过去、最后等于没有门**。这三处靠上面那套「结构体清单 × 交叉比对」批量扫。

逃生门：`HARNESS_SKIP_PII_LOG_GUARD=1`。
