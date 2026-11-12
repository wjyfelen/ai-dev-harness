# Go 代码规范指南

> 🔴 **本文件是权威源；若另行安装成 skill（`~/.claude/skills/<名>/SKILL.md`），那份是副本，改完必须同步**，
> 同步后 `diff` 读回比对。副本落后会让每次写 Go 代码加载的是旧规范——「正确时机」进场的是错误内容。
> 别指望记得：这条就写在你正在改的文件里。

适用于所有 Go 项目，基于 Effective Go、Go Code Review Comments、uber-go/guide、Google Go Style Guide。

**本文件管语言层规范；工程/架构层规范（N+1 红线、fail-fast 口径、MQ/可观测/DB 变更、性能回归防护-AI 自证、仓内命名差异保留等）见 [`engineering-practices.md`](engineering-practices.md)——写代码或 review 涉及 IO/SQL/MQ/架构时必须加载它。**

项目专属规范应放在各项目仓库的 `.claude/skills/` 下（项目级 skill）或项目 CLAUDE.md/doc，由 Claude 自动加载，不在本文件中管理。

---

## 核心原则

Go 的哲学是简洁、清晰、可组合。写代码时优先考虑可读性而非炫技，优先考虑显式而非隐式。
代码是写给人看的，顺便让机器执行。

---

## 0. 质量门槛（业界标准，强制）

**适用范围：用户提交的任何工程、任何新增 Go 代码，一律适用，没有例外。** 无论仓库是否配置了
lint/CI，都以本节的业界标准为准。**写代码时**交付前须自查达标；**review 代码时**必须把这三项列为
重点检查项，未达标一律按 Error 级问题指出。

| 指标 | 业界标准（强制） | 依据 |
|------|-----------------|------|
| **单测覆盖率** | 新增/改动代码 **≥ 80%** | SonarQube 默认质量门禁 |
| **圈复杂度** | 单函数 **≤ 10** | McCabe / NIST |
| **重复率** | **< 3%**（重复行占比） | SonarQube 默认质量门禁 |

> 这是"业界标准"口径，比部分项目本地 `.golangci.yml`（如 gocyclo=15）更严；以本节为准。

### 0.1 一个指标问两遍：增量门槛 + 工程棘轮

| 口径 | 量什么 | 判据 | 不达标 |
|---|---|---|---|
| **增量·绝对门槛** | 本次**新增或修改过的函数** | 上表三个数 | 必须当次改掉 |
| **工程·棘轮（只进不退）** | 改动涉及的**包** | **覆盖率不得下降** · **重复率不得升高** | 必须当次改掉 |

存量（这次没碰的函数）不在绝对门槛内——但棘轮那栏它跑不掉：**把存量搅得更差，一样拦**。
只查增量，存量会一直烂着；只查棘轮，新代码可以躺在"没变差"里继续烂。

🔴 **棘轮比的是同法测量的两个数（改动前 / 改动后），不是和 3% 比。**
存量已经 6% 的包，你交的改动让它变成 6.1% 就是不通过——哪怕你自己写的那几行一行不重。
反过来，存量 6% 你没动它、也没新增重复，就是通过。

**棘轮长什么样（同一份改动的形状）**：

| | 重构前 | 重构后 | 判定 |
|---|---|---|---|
| 增量重复率（改动行落在重复块内的占比） | 略高于 3% 线以下 | **更低** | 增量门槛 ✅ |
| 改动文件整体重复率 | 存量远高于 3% | **略降** | 棘轮 ✅（降了） |
| clone group 总数 | N | **≤ N** | 棘轮 ✅（没增） |

存量高于 3% 的那个数**不要求你降到 3%**——它只要求你别把它顶上去。

🔴 量"改动前"那一列必须**真切到那个 ref 的 worktree 里跑**。
拿旧 diff 的行号去量**当前已改过的文件**，量到的是改完之后的状态，"改动前"数字会严重偏低。

### 0.2 🔴 度量单位是**函数**，不是文件

`gocyclo -over 10 <file>` / `dupl <files>` 都是按**文件/包**报的。老文件里塞满存量高复杂度函数，
直接拿它的输出当增量结论必错，常见两种错法：
① 一屏和本次改动无关的告警，看不出自己的问题，索性不跑了；
② 把存量数字当成"我写的不达标"去改，改出越界 diff（违反 [`always-on.md`](../../rules/always-on.md) §3）。

**同一份改动（十几个改动文件）两种量法的形状**：

| 量法 | 圈复杂度 >10 | 重复率 |
|---|---|---|
| 按**改动文件**整体量 | 二十多个 | 远超 3% → 看着爆表 |
| 按**本次碰过的函数**量 | 少数几个 | 低于 3% → 实际达标 |

同一份改动，两种量法一个"严重超标"一个"合规"。**不说清量什么，这条规则就是不可执行的**——
阈值写的是"新增/改动代码"，配的命令却是整文件跑，规则就一直处于不可执行状态。

⚠️ 别把这条和 §0.1 的棘轮搞混：**增量门槛按函数量，棘轮按包量**（整包两次测量比大小）。

### 0.3 怎么量（可直接跑）

```bash
BASE=origin/main   # 或该仓默认分支；先 git fetch
FILES=$(git diff --name-only $BASE...HEAD -- '*.go' | grep -v '_test\.go$')
```

**① 本次碰过的函数名单** —— `git diff -W` 把每个 hunk 展开到整个函数：

```bash
git diff -W $BASE...HEAD -- '*.go' | grep -E '^[ +-]func ' | sed 's/^.//' | sort -u
```

这是个**超集**（`-W` 展开出的窗口里相邻函数的声明行也会被抓到），条数会明显多于真正改过的函数。
超集是安全方向：宁可多核几个，不要漏掉自己改过的那个。

**② 圈复杂度（增量）**：`gocyclo -over 10 $FILES`，逐条比对①的名单；**名单外的是存量，不算你的**。

**③ 重复率** —— 🔴 `dupl` 输出的是 **clone group（块）个数，不是百分比**，"< 3%" 必须自己算：

```bash
dupl -threshold 48 -plumbing $FILES   # 输出 a.go:L1-L2: duplicate of b.go:L3-L4
```

- **增量重复率 = (落在重复块区间内的改动行数) ÷ (改动行数)**，改动行用 `git diff -U0` 取。
  交集为空 → 重复块全在存量里，不是你引入的。
- **工程重复率（棘轮） = (所有重复块覆盖的行数去重) ÷ (该包总行数)**，
  在改动前后各量一次比大小；改动前的测量用 worktree 切到 `$BASE` 量，别在原地切分支。
- **阈值别用默认 15**：那会把签名相同的函数**声明行**当重复报（4 个
  `func (d *Dao) QueryX(ctx context.Context, ids []int64)` 就是 4 组"重复"，全是噪音）。
  **统一用 48**（`-threshold 48`；其他文档或 skill 引用 dupl 阈值时以本节为准，不另立数字）。

**④ 覆盖率（棘轮）**（基线用 worktree 切，不要 `git stash`——多会话共用仓库，见 [`always-on.md`](../../rules/always-on.md) §2b）：

```bash
git worktree add /tmp/ratchet-base $BASE
# 在两个目录各跑一次带覆盖率的测试（mockey 仓记得 -gcflags="all=-l -N"），比 total 那一行
```

**新值 < 基线即不通过**，哪怕新代码自身达标。

### 0.4 不达标时的动作

- 覆盖率不足 → 补齐单元测试（优先覆盖分支、错误路径、边界）。
- 复杂度 > 10 → 拆分函数、抽取子函数、用早返回/查表法降嵌套（同时满足"单函数 ≤ 80 行"，见 §3）。
- 重复块**落在本次改动行上** → 立即抽公共函数（同 §7"构造不变式收拢在构造函数"的原则），
  不许留到下次；落在**存量**上 → 记下来另开分支，别在需求分支里改（[`always-on.md`](../../rules/always-on.md) §3）。
- **抽公共函数前先查仓里有没有现成的**：手写一个通用小工具（IN 占位符拼接、分页计算这类），
  常常是仓里已有惯例包的重复实现——那样重复率没降，只是从一个文件搬到另一个文件。
  例：数据层绝大多数包已经用 `squirrel`（`squirrel.Eq{"col": ids}` 自动展开 IN），
  只剩零星手写 SQL；按惯例走，重复自然就没了。

---

## 1. 命名规范

### 包名
- 使用小写单词，不用下划线或 mixedCaps：`strconv`，不是 `str_conv`
- 包名应短而有意义，是名词而非动词：`http`、`json`、`fmt`
- 避免无意义的包名如 `util`、`common`、`misc`、`helper` —— 这些名字不传达任何信息，应把内容放到更有语义的包中
- 包名不要与标准库冲突

### 变量与函数
- 使用 MixedCaps（驼峰），不用下划线：`readTimeout`，不是 `read_timeout`
- 局部变量倾向短名：循环变量 `i`、`k`、`v`，`err` 表示错误，`ctx` 表示 context
- 变量的名字长度应与其作用域成正比 —— 作用域越大，名字越具描述性
- 布尔变量/函数用 `is`、`has`、`can`、`should` 等前缀或直接用形容词：`isValid`、`hasPermission`
- 不要在名字中重复包名：`http.Server`，不是 `http.HTTPServer`

### 接口
- 单方法接口用方法名加 `-er` 后缀：`Reader`、`Writer`、`Formatter`
- 不要给所有类型都定义接口 —— 只在需要多态或解耦时才引入接口
- 接口应该在使用方定义，而非实现方（Accept interfaces, return structs）

### 导出与未导出
- 只导出包外需要使用的标识符
- 未导出的辅助函数、结构体字段应保持未导出，缩小 API 表面积

### 常量与枚举
- 常量使用 MixedCaps，不用 ALL_CAPS：`maxRetryCount`，不是 `MAX_RETRY_COUNT`

**枚举从 1 开始（`iota + 1`），除非零值本身是有意义的默认值。**

Go 的零值无法与"没赋值"区分。枚举从 0 开始时，未初始化的变量、map 未命中（`m[key]`）、JSON 反序列化缺字段，都会静默等于第一个枚举成员。

```go
// Bad: 零值 = statusApproved，任何未赋值路径都被读成"已通过"
const (
    statusApproved auditStatus = iota
    statusRejected
)

// Good: 零值不属于任何一态，消费方对零值走安全分支
const (
    statusApproved auditStatus = iota + 1
    statusRejected
)
```

判断依据是**零值落到哪一侧**：如果第一个成员代表"放行、可执行、成功"这类宽松语义，必须从 1 开始，否则一个忘记赋值的变量就是 fail-open；如果零值确实是合理默认（如 `LogLevelInfo`、`SortAsc`），从 0 开始是对的，但要在注释里说明这是刻意的。

配套要求：
- 从 1 开始后，检查每个消费方对零值的行为是否 fail-closed（switch 有 default、判定函数返回 false），并补一条零值用例的单测锁住行为
- 枚举值**一旦透出到进程外**（接口出参、DB 落库、MQ 消息、跨服务契约），必须改为显式赋值 `= 1`、`= 2`，不能依赖 `iota`：中间插入一个成员会静默改变后面所有编号，而对端拿到的是旧编号
- 仅在包内做中间判定、不落库不出包的枚举，保持未导出 + `iota + 1` 即可，不要提升到公共 consts 包（导出即契约，会锁死后续演进）

---

## 2. 错误处理

### 基本原则
- 永远不要忽略错误，`_` 丢弃 error 必须有充分理由并加注释
- **日志打印格式（强制）**：`err` 参数放在**最后**（业务参数在前，先说发生了什么、涉及谁，再给错误详情）；
  **所有键值对**（不只 err）冒号后**带空格**：`userID: %d postIDs: %v, err: %v`，不是 `userID:%d`。
  自查命令：`grep -n ":%[a-z+]" <改动文件>` 输出为空才算过。
  正例：`logger.Errorf("%s Select fail, userID: %d postIDs: %v, err: %v", reqID, userID, postIDs, err)`；
  错误写法（err 插在业务参数前面 + 无空格）：`logger.Errorf("%s Select err:%v, userID:%d", reqID, err, userID)`
  🔴 老仓里常有大片既有日志是 `<key>:%d` 无空格写法，**不许照着周边代码写**：本条只约束新增 / 改动的行，既有行不顺手改（越界）。规范里的示例本身就是会被照抄的模板，示例必须与规则一致
- **决定不处理返回值时必须显式 `_ =` 丢弃，不许裸调用留 IDE/linter 黄色提醒**——
  典型：响应写出类函数（`json.NewEncoder(w).Encode` / `w.Write` 返回 error，写响应失败没有补救手段）：
  `_ = json.NewEncoder(w).Encode(resp)`。
  裸调用和 `_ =` 行为相同，但裸调用让读者分不清"想过了决定不处理"还是"忘了处理"
- 错误检查紧跟函数调用，使用 early return 模式减少嵌套：

```go
// Good: early return
val, err := doSomething()
if err != nil {
    return fmt.Errorf("do something: %w", err)
}
// 继续正常逻辑

// Bad: 不必要的嵌套
val, err := doSomething()
if err == nil {
    // 一大段正常逻辑...
} else {
    return err
}
```

### 错误包装
- 使用 `fmt.Errorf("context: %w", err)` 添加上下文信息
- 包装信息描述"正在做什么"而非"什么失败了"：`"query user: %w"` 而非 `"failed to query user: %w"`
- 不要重复已有的上下文 —— 如果调用方会添加上下文，底层就不必再加

### 自定义错误
- 需要让调用方判断错误类型时，定义 sentinel error（`var ErrNotFound = errors.New("not found")`）或自定义 error 类型
- 使用 `errors.Is()` 和 `errors.As()` 判断错误，不要用 `==` 或类型断言

### Panic
- 不要在库代码中 panic，只在程序初始化阶段确实不可恢复时使用
- 以 `Must` 前缀命名可能 panic 的函数：`MustParse`、`MustCompile`

---

## 3. 函数设计

### 函数签名
- 参数超过 3 个时，考虑使用 options struct 或 functional options 模式
- `context.Context` 作为第一个参数，不要放在 struct 中
- `error` 永远是最后一个返回值
- **严禁在已有 `ctx` 的情况下再额外传 `reqID string`（或其它已随 ctx 传递的链路追踪信息）作为函数参数**：RequestID 一律通过 `ctx` 携带，函数内部需要时用项目自己的 ctx 取值函数（如 `requestIDFrom(ctx)`）现取。既传 `ctx` 又传 `reqID string` 属于冗余且易出现两者不一致，一律改为只传 `ctx`。

### 函数/方法长度
- **单个函数或方法不得超过 80 行**（不含注释和空行），这是硬性要求
- 超过 80 行时必须拆分为多个职责单一的子函数
- 函数只做一件事 —— 如果函数名中有 "and"，大概率应该拆分

### 返回值
- 命名返回值只在提高文档可读性时使用，不要利用命名返回值做 naked return
- 多返回值超过 3 个时，考虑返回 struct

---

### 同一变量的多值分派用 `switch 变量`，不用无表达式 switch

对**同一个变量**按取值分派，写 `switch x { case A: case B: }`——读者一眼看出"在按 x 分类"，
且编译器能查重复 case。把它写成 `switch { case x == A: case x != B: case f(): }` 会把
"类型分派"和"其它维度判断"混成一张平铺的条件表，层次丢失（典型：按类型分派的 switch 里混进了一条有效期维度的判断）。

无表达式 `switch { case 条件 }` 只用于**多个互不相关条件**的择一，等价于 if/else if 链。
有层次时保持层次：外层按类型 switch，类型内部的附加判断放该 case 内的 if。

### 🔴 switch 必须显式写 `default`

**判据：凡是 `switch`（含 type switch、无表达式 switch），都要写 `default` 分支，并且分支里写清楚走到这里时怎么处理。只能是下面两种之一：**

| 处理 | 写法 | 适用 |
|---|---|---|
| 报错 / 按失败处理 | 打 Error 日志，返回错误，或按「不通过」处理（fail-closed） | 走到这里说明数据异常；或者放过去可能出错的结果、造成资损 |
| 显式跳过 | `default:` 里写一行注释，说明为什么可以跳过（比如上游已经过滤掉、这里不会出现），再 `return` / `continue` | 确实与本逻辑无关的取值 |

禁止不写 `default`，让未列出的取值落到 switch 后面的语句里**隐式放行**。
读代码的人分不清「这个取值是作者考虑过、有意放过」，还是「漏想了」，坑就留给了后面改代码的人。

> 示例：`switch len(items)` 只列了 1 个、2 个两种，其余长度落到函数末尾的 `return true`，被放行
> → 应改为 `default:` 打 Error 并按不通过处理；若某个取值确实无关，`default:` 里注明为什么可以跳过。

### handler / 入口函数只做编排

鉴权 → 解析校验（委托请求结构体方法）→ 调下游（委托 client/DAO）→ 组装出参（委托构造函数）→ 写响应。
**handler 函数体内出现任何业务规则语句（字段修补、默认值填充、条件变换）都是信号：它有归属点，搬走。**
这是"逻辑收拢一步到位"的机械化判据——校验归请求结构体、构造不变式归构造函数、多路径共用归共享层；
"这里只有一处"不是散写的理由，第二个调用点出现时没人会记得补。
常见三种形态：多路径校验散写、校验散装 handler（该进 Valid()）、nil 修补散在 handler（该进构造函数）。

## 4. 注释与文档

### 文档注释
- 所有导出的类型、函数、常量、变量都必须有文档注释
- 注释以被描述的标识符名开头：`// Server represents an HTTP server.`
- 包注释写在 `doc.go` 或包内任一文件顶部

#### 中文注释也必须以标识符名开头

这条最容易漏 —— 中文描述习惯先写业务概念，读起来自然，但会被 lint 判违规（IDE 里表现为**注释行黄色波浪线**）。

```go
// ❌ 以业务概念开头
// 归档文章: 不计入统计的状态集合（log_and_skip）
var ArchivedPostStatuses = map[int64]bool{...}

// ✅ 以标识符名开头，业务描述接在后面
// ArchivedPostStatuses 是不计入统计的归档文章状态集合（log_and_skip）。
var ArchivedPostStatuses = map[int64]bool{...}
```

中文套「`<标识符名>` 是 / 返回 / 把 …」即可，语义一个字不用删：

| 声明类型 | 模板 |
|---|---|
| var / const（集合、映射） | `// XxxMap 是 …的映射` / `// XxxSet 是 …的集合` |
| 类型 | `// Xxx 是 …`（`是` 前可省略冠词，对应英文的 optional leading article） |
| 函数（有返回值） | `// Xxx 返回 …` |
| 函数（做动作） | `// Xxx 把 A 转成 B` / `// Xxx 校验 …` |

**多行注释只需第一行满足**。原本首行是补充说明的，把「标识符名 + 一句话」加在最前面，原内容整段下移：

```go
// PostToIndexInputs 把 post + author 组装成搜索索引入参，其中两个条件字段的来源：
// conditions.language ← post.LanguageList（…）；
// conditions.visibility ← author.Visibility ∩ post.Visibility（…）。
func PostToIndexInputs(...) {...}
```

#### 机械自查（不要靠肉眼）

对应 staticcheck 三条规则：`ST1020` 函数/方法、`ST1021` 类型、`ST1022` var/const。

```bash
# 未安装则先装（很多机器上 golangci-lint / staticcheck / gopls 一个都没有）
go install honnef.co/go/tools/cmd/staticcheck@latest

# 扫改动包
~/go/bin/staticcheck -checks 'ST1020,ST1021,ST1022' ./path/to/pkg/

# 扫整仓（老仓库存量违规可能很多，按域分批清，不要一次全改）
~/go/bin/staticcheck -checks 'ST1020,ST1021,ST1022' ./...
```

⚠️ `go vet` **查不出**这类问题，别拿它当通过依据。存量违规清理按**业务域**切，不要顺手改到无关域（会把 diff 撑大、review 变难）。

### 行内注释
- 解释"为什么"而非"是什么" —— 代码本身说明"是什么"
- TODO 注释格式：`// TODO(author): description`
- 不要注释掉代码保留 —— 版本控制系统会记住它

### 🔴 注释里的断言按证据对待，不按说明对待

注释里有一类句子不是"解释为什么"，而是**在陈述系统事实**——「唯一实现」「三条路径都
早退」「产线实测 5~11ms」「全仓只有这一处调用」。它们和代码不同：**编译器和测试都不检查
它们**，而下一个人（包括几天后的自己）会**把它们当成已经查证过的事实直接引用**。

所以这类句子要按证据的标准写，两条硬要求：

**① 断言「覆盖范围」的，必须逐条回代码 grep 验过才能写。**

凡是注释里出现 **枚举**（`①②③` / 「三条」 / 「四种情形」 / 「以下全部」）或 **全称**
（「唯一」/「所有」/「全都」/「没有别处」），写下之前逐条验，review 时逐条重验。
判据：**这个枚举里的每一项，我能不能指出它在代码里的哪一行？**

两个典型形态，同一个模式：

| 注释宣称 | 实际 | 后果 |
|---|---|---|
| 「有三条早退是『不报错但一行没处理』：① 文章已下线 ② 订阅列表被清空 ③ 扫描触顶」 | ③ **根本没实现**——触顶只打 Warn 后返回已收集的候选，不早退 | 读注释的人认为已覆盖，不会再查；「跑了但没跑完」持续显示成完整成功 |
| 「`PostVisibility` 是文章可见性判定的**唯一实现**」 | 落地时只接了 2 条路径，另外 3 处各留一份手写 switch | 比不收拢更危险——改这里以为就够了，实际有三处不跟着变 |

**② 注释里写「实测」，必须同时带**日期**与**查证通道**。**

没有出处的「实测」会变成**自己给自己造的伪证据**：几天后引用它时，看到「实测」二字
就不再复核了。写不出出处，就写「推断，未实测」，与实测结论**分行写**。

> 判别：注释写「单批几毫秒（实测）」而没有日期与通道时，先问——这段代码在那个环境跑过吗？
> 新加的接口不可能已有产线实测。

**这两条为什么放在代码规范里而不是文档规范里**：文档有人读、有人质疑；
代码注释**没有 reviewer 会去核**，而它的引用者恰恰是最信任它的人。
配套的机械动作见 [`../process/dev-flow.md`](../process/dev-flow.md) §③.5「反向 grep」。

---

## 5. 并发

### Goroutine
- 启动 goroutine 时必须明确其生命周期 —— 谁创建、谁等待、何时退出
- 不要在不确定何时结束的情况下裸启 goroutine（goroutine 泄漏）
- **并发 goroutine 数量不得超过 5 个**
- 启动 goroutine 时必须选择以下两种模式之一：

  **模式一：WaitGroup / errgroup 等待完成**
  goroutine 在当前请求生命周期内完成，调用方同步等待结果：
  ```go
  g, ctx := errgroup.WithContext(ctx)
  g.SetLimit(5)
  for _, item := range items {
      g.Go(func() error {
          return process(ctx, item)
      })
  }
  if err := g.Wait(); err != nil {
      return fmt.Errorf("process items: %w", err)
  }
  ```

  **模式二：脱离 ctx 生命周期，fire-and-forget**
  goroutine 需要在请求结束后继续执行（如异步通知、审计等）。具体写法参见项目专属规范。
  通用原则：必须脱离请求 ctx 的 cancel 信号，必须有 panic recovery，错误在内部记日志处理。

### Channel
- 优先使用 channel 做通信，用 mutex 做状态保护
- 由发送方负责关闭 channel，接收方不要关闭
- 带 buffer 的 channel 大小需要有明确理由，默认用无 buffer channel

### Context
- 使用 `context.Context` 传播取消信号和超时
- 不要在 context 中存储业务数据（除了 trace ID 等跨层信息）
- 长时间运行的操作必须支持 context 取消

---

## 6. 包与导入

### 导入分组
导入按四组排列，用空行分隔，顺序如下：

```go
import (
    // 1. 标准库
    "context"
    "fmt"
    "time"

    // 2. 本项目包（当前仓库 module 下的包）
    "myproject/internal/service"
    "myproject/internal/model"

    // 3. 组织内部共享包（非本仓库、非开源的内部依赖）
    "example.com/platform/log"
    "example.com/platform/trace"

    // 4. 外部第三方包（github.com/、bitbucket.org/ 等开源依赖）
    "github.com/jmoiron/sqlx"
)
```

**严格遵守此顺序，不得混放。** 每组之间用空行分隔，组内按字母序排列。

### 包设计
- 避免循环依赖 —— 如果出现，说明抽象边界有问题
- `internal/` 目录限制包的可见范围
- 不要创建只有一个函数的包

---

## 7. Struct 与方法

### Struct 初始化
- 优先使用字段名初始化：`Server{Addr: ":8080"}` 而非 `Server{":8080"}`
- 零值应该可用 —— 设计 struct 时让零值有意义（如 `sync.Mutex`、`bytes.Buffer`）

### 方法接收者
- 值接收者用于小型不可变 struct，指针接收者用于需要修改状态或较大 struct
- 同一类型的所有方法应统一使用值接收者或指针接收者，不要混用
- 接收者名使用类型名首字母小写的缩写：`func (s *Server) Start()` 而非 `func (this *Server) Start()`

---

### 构造不变式收拢在构造函数

类型的构造不变式（集合字段非 nil 保证 JSON 输出 `[]` 而非 `null`、默认值、字段联动）
必须收拢在 `newXxx()` 构造函数里，**禁止在调用方构造后再修补**——修补散在外面，
第二个构造点必漏。错误形态（handler 里先构造再补 nil）：

```go
// Bad：不变式散落在调用方
result := PostListResult{Items: downstream.Items}
if result.Items == nil { result.Items = make([]*Post, 0) }

// Good：构造函数持有不变式
func newPostListResult(items []*Post) PostListResult {
    if items == nil { items = make([]*Post, 0) }
    return PostListResult{Items: items}
}
```

## 8. 测试规范

### 硬性要求
- **所有新增代码必须附带单元测试，覆盖率 ≥ 80%**（业界标准，见 §0 质量门槛）
- 每次写完功能代码后，必须立即编写对应的测试
- 运行 `go test -coverprofile=coverage.out ./path/to/package/...` 验证覆盖率
- 使用 `go tool cover -func=coverage.out` 查看逐函数覆盖率

### 测试风格
- 测试文件与源文件同目录：`foo.go` → `foo_test.go`
- 测试函数命名：`TestXxx_描述场景`，如 `TestParseConfig_EmptyInput`
- 使用 table-driven tests 处理多场景：

```go
func TestAdd(t *testing.T) {
    tests := []struct {
        name     string
        a, b     int
        expected int
    }{
        {"positive numbers", 1, 2, 3},
        {"with zero", 0, 5, 5},
        {"negative numbers", -1, -2, -3},
    }
    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            got := Add(tt.a, tt.b)
            if got != tt.expected {
                t.Errorf("Add(%d, %d) = %d, want %d", tt.a, tt.b, got, tt.expected)
            }
        })
    }
}
```

### 🔴 会写库的测试必须自带清理

**判据（可机械执行）**：测试函数里出现 `INSERT` / `UPDATE` / `DELETE`，
或调用了任何会落库的函数 → 这个测试必须有清理。没有清理就是不合格。

#### 第一原则：只能删**自己 INSERT 的那一行**，读来的存量数据一个字都不能碰

测试库是多人共用的。测试里的数据分两类，处置完全相反：

| 数据来源 | 处置 |
|---|---|
| 测试自己 `INSERT` 的（或调用 `Create*` 插入的） | **必须删**，而且只能删这些 |
| 测试**读出来**当输入用的存量数据 | **一个字都不能删或改** —— 那是别人的数据 |

违反第二条的后果是**静默破坏**：删掉别人的数据后测试照常通过，没有任何人会发现。

#### 首选写法：按本次 INSERT 返回的主键删

```go
func TestXxx_Scene(t *testing.T) {
    db := getTestDB(t)
    defer db.Close()                                  // ① 先注册 → 最后执行

    id, err := CreateFoo(ctx, db, fixture)            // 业务函数返回 LastInsertId
    require.NoError(t, err)
    defer cleanupInsertedRow(t, db, "foo_table", id)  // ② 后注册 → 先执行，赶在 Close 之前
    ...
}
```

为什么按主键而不是按业务字段（`WHERE owner_id = 1` 这类）：业务字段的值不是测试独有的，
按它删会连别人的数据一起删掉。按本次 `LastInsertId` 删，只可能命中自己刚插的那一行，**零误删**。

🔴 **必须用 `defer` 注册，不能用 `t.Cleanup`**：
测试开头普遍写着 `defer db.Close()`，而 Go 的 `defer` 在函数返回时执行、
`t.Cleanup` 在那之**后**才执行 —— 用 `t.Cleanup` 注册清理，轮到它时连接已经被 Close，
`DELETE` 必然失败。`defer` 是 LIFO，后注册的先跑，所以顺序天然正确。

🔴 **清理失败必须 `t.Errorf`，不能 `t.Logf`**：`Logf` 会让「没删掉」变成一条没人看的日志，
测试照样绿、脏数据静默留在共享库里。若残留行落在唯一索引上，下一次测试会卡死在 `Duplicate entry`，
且报错指向唯一键、完全看不出根因是上一次没清理。

**适用前提，动手前要逐个查证**：被测函数是**单表、单条 INSERT 并返回 `LastInsertId`**。
如果它写了多张表（级联写入），按主键只能删掉主表那条，关联表留下孤儿数据 ——
那时要么让业务侧提供配套的删除函数，要么改用事务回滚，不能继续只删主表。

#### 退路：测试必须用固定业务 ID 时

只有当被测逻辑要求特定的业务 ID（无法用自增值）时，才退回这套：

```go
cid := int64(999001)      // 固定且一眼可辨是测试数据
cleanupRows(t, db, cid)   // 前置清理：清掉上次崩溃留下的残留
insertFixture(t, db, cid, ...)
defer cleanupRows(t, db, cid)
```

⚠️ 这套**自带误删风险**，用之前必须先查证该 ID 在目标库里当前不存在，
否则前置清理会删掉别人的数据。选值要明显偏离真实数据的取值域（`999001` 这种），
**绝不能用 `1` / `2` / `100` 这类小整数** —— 那几乎一定和真实数据撞上。

前置清理在这套里是必需的：固定 ID 撞唯一键会让下次测试直接红，而
上次跑如果 panic / Ctrl+C / 超时被 kill，`defer` 根本没执行过。

#### 更前一步

先问这个测试**是否真的需要写库**。纯逻辑（解析、校验、映射、状态机判定）一律不碰库；
只有验证 SQL 本身是否命中、事务是否回滚这类才需要真库。需要真库的必须能被
`testing.Short()` 或连接失败自动跳过，否则它会挂在每个人的 `go test ./...` 上。

🔴 **修一个失败的写库测试之前，先想「变绿之后它会往库里写什么」**：一个因插入失败而"碰巧"不留脏数据的测试，
修好之后可能变成每跑一次就往库里插一条——修的时候只想着「让它变绿」，会反而制造问题。

### 测试原则
- 测试行为而非实现 —— 测试应该在重构后仍然通过
- 使用 `t.Helper()` 标记测试辅助函数，让错误信息指向正确行号
- 使用 `t.Parallel()` 标记可并行的测试
- 使用 `testify/assert` 或 `testify/require` 简化断言（如果项目已引入）
- Mock 只用于外部依赖（数据库、HTTP 调用），内部逻辑直接测试
- 测试数据用 `testdata/` 目录存放

---

## 9. 性能惯例

- 预分配已知长度的 slice：`make([]T, 0, knownLen)`
- 避免在热路径上做 string 拼接，使用 `strings.Builder`
- 不要过早优化 —— 先写正确的代码，有性能问题时再用 benchmark 定位
- 使用 `sync.Pool` 复用频繁分配的对象
- 避免在循环中使用 `defer` —— defer 在函数返回时执行，不是在每次循环结束时

---

## 10. 代码组织

### 文件内顺序
建议按以下顺序组织代码：
1. 包声明与导入
2. 常量与变量
3. 类型定义
4. 构造函数（`New*`）
5. 方法（按逻辑分组）
6. 辅助函数（未导出）

### 项目结构
- `cmd/` — 可执行入口
- `internal/` — 不对外暴露的包
- `pkg/` — 可对外暴露的库（谨慎使用）
- 不要创建空的架子 —— 只在需要时才创建目录

---

## 11. 代码健壮性

### 魔法数与魔法字符串
- **禁止在代码中硬编码数字和字符串字面量**，必须提取为命名常量
- 唯一例外：`0`、`1`、`""`、`nil` 等含义不言自明的值

```go
// Bad
if retryCount > 3 {
    time.Sleep(500 * time.Millisecond)
}

// Good
const (
    maxRetryCount = 3
    retryInterval = 500 * time.Millisecond
)
if retryCount > maxRetryCount {
    time.Sleep(retryInterval)
}
```

### 全局可变状态
- **禁止导出的全局可变变量**（`var` 而非 `const`）
- 包级 `var` 只允许用于以下场景：配置初始化、sentinel error（`var ErrNotFound = errors.New(...)`）、`sync.Once`/`sync.Pool`
- 其他状态一律通过 struct 字段持有，通过构造函数注入

### 资源释放
- 打开文件、网络连接、数据库连接、锁等资源，**必须用 `defer` 确保释放，且 `defer` 紧跟在获取资源之后**
- 先检查 error 再 defer close：

```go
f, err := os.Open(path)
if err != nil {
    return err
}
defer f.Close()
```

- 对于 `io.Closer`，如果 `Close()` 可能返回有意义的 error（如写文件），需要处理而非忽略

### 消除重复优先用抽象，而不是复制一份改改

**判据：同一段逻辑要写第二遍时，先问「差异是不是只在类型或某一个参数上」。**
是 → 用泛型 / interface 抽掉；不是 → 才考虑各写一份，并写清为什么不能合。

`dupl` 只告诉你重复了，不告诉你该怎么合。合的方式有高下之分：

| 差异只在 | 抽法 |
|---|---|
| **元素类型** | 泛型类型参数 `[T any]` |
| **键值类型** | `[K comparable, V any]` |
| **取数/回调的来源** | 把那一步做成函数参数（回调），骨架只写一遍 |
| **行为分支** | 定义 interface，让调用方按行为选实现（Accept interfaces, return structs） |
| 真的是两套业务规则 | 才各写一份，注释写明「为什么不能合」 |

**为什么这条值得单独立**：复制粘贴的三份代码，坏处不是"多了两份"，而是
**下次只会改其中一份**。示例——用户资料、头像、偏好设置三个下游各写了一份批量取数，每份都是同一套样板
（建 map、起 mutex、分批、轮内并发、锁内 merge、fail-fast）。给其中一份补了分批，另一份就可能漏掉。
收成一个 `fetchMapInBatches[K comparable, V any]` 之后，分批口径只有一处可调，漏改这件事在结构上不可能发生。

```go
// Bad：三份样板，分批/并发/错误处理各写一遍 → 只会改其中一份
func fetchProfiles(...) { /* 建 map、mutex、分批、merge、fail-fast */ }
func fetchAvatars(...) { /* 同上 */ }
func fetchSettings(...) { /* 同上，但忘了分批 */ }

// Good：骨架一份，差异只有「键值类型」与「怎么取一批」
func fetchMapInBatches[K comparable, V any](ctx context.Context, tag string, ids []int64,
    fetch func(context.Context, []int64) (map[K]V, error)) (map[K]V, error)
```

**别过度**：只有一个调用方、且看不到第二个的，不要为了"将来可能"先泛型化——
那是另一种成本（没人用的类型参数让签名更难读）。**判据是「已经出现第二处」**，不是「可能出现」。

### 类型安全
- **避免滥用 `interface{}`/`any`**，优先使用具体类型或泛型
- 类型断言必须使用 comma-ok 模式，禁止裸断言：

```go
// Bad: 如果类型不匹配会 panic
val := x.(string)

// Good: 安全断言
val, ok := x.(string)
if !ok {
    return fmt.Errorf("unexpected type %T", x)
}
```

- 使用 type switch 处理多类型分支

---

## 🔴 `make([]T, len(x))` + `append` = 前面塞一堆零值

`make([]T, n)` 建的是**长度 n、全是零值**的切片，`append` 追加在**后面**。
要预分配容量必须写 `make([]T, 0, n)`。

```go
// ❌ 输入 3 条，实际传给 SQL 的是 [0 0 11 22 33]，长度 5，前 2 个是无效 id
ids := make([]int64, len(list)-1)
for _, r := range list { ids = append(ids, r.Id) }

// ✅
ids := make([]int64, 0, len(list))
for _, r := range list { ids = append(ids, r.Id) }
```

**为什么危险**：编译通过、测试可能也过（多查几个 id=0 的行通常查不到东西），
**症状是静默的** —— SQL 白扫、`IN` 列表被撑大、依赖"查回来几条"的逻辑判错。

**机械自查**：

```bash
grep -nE "make\(\[\][a-zA-Z0-9_*.]+, len\(" <改动文件> | grep -v ", 0,"
```

命中的逐个确认是不是想要「预填零值」——绝大多数情况不是。

> 典型形态：`make([]int64, len(list)-1)` 之后再 `append`。审计中顺带发现这类写法时属范围外缺陷，
> 按 [`always-on.md`](../../rules/always-on.md) §3 另开分支处理，不在当前需求分支里改。

---

## Review 输出格式

当对 Go 代码进行 review 时，按以下格式逐条输出问题：

```
### [严重程度] 问题简述
- 位置：`<从仓库根起算的完整路径>:行号`
- 问题：具体描述
- 建议：如何修改
- 依据：引用本规范的哪条规则
```

🔴 **「位置」必须是从仓库根起算的完整路径 + 行号，跨仓时带仓库名。**
表格形式输出时，「位置」列同样适用——那一列正是读者拿去 IDE 定位、去 MR 跳转用的。

| | 示例 |
|---|---|
| ❌ 文件名 | `handler.go:120` |
| ❌ 半路径 | `post/handler.go:120` |
| ✅ 完整路径 | `internal/post/handler.go:120` |
| ✅ 跨仓带仓库名 | `other-repo: internal/store/post_comments.go:88` |

**为什么**：老仓里 `apis.go` / `handler.go` 这类同名文件常散在多个服务、多层目录下，
半路径定位不到，读者得自己 grep 一遍。

> 模板本身必须给对示范：模板若写成 `file.go:行号`，照着输出就必然是半路径。
> 改模板而不是靠人记，是把暴露点左移到「输出那一刻」。

严重程度分为：
- **Error**：必须修复（如忽略错误、goroutine 泄漏，以及 §0 三项质量门槛未达标——按 §0.1 两个口径各判一次：
  增量（本次碰过的函数）覆盖率 < 80% / 圈复杂度 > 10 / 重复率 ≥ 3%，或包的棘轮被拉低）
- **Warning**：强烈建议修复（如命名不规范、缺少文档注释）
- **Info**：可以改进（如代码组织、性能优化建议）

> review 时务必优先核对 §0 的三项质量门槛（覆盖率 / 圈复杂度 / 重复率），这是重点检查项。

---

## 检查清单

写完或 review Go 代码时，逐项检查：

- [ ] **【质量门槛】先用 `git diff -W` 拿到本次碰过的函数名单**——增量三项只量名单内的（§0.2，量成整文件必错）
- [ ] **【质量门槛·增量】名单内函数：覆盖率 ≥ 80% · 圈复杂度 ≤ 10 · 增量重复率 < 3%**（§0.3 有可直接跑的命令）
- [ ] **【质量门槛·棘轮】改动涉及的包：覆盖率没降、重复率没升**（§0.1，两次同法测量比大小）
- [ ] 抽公共函数前查过仓里有没有现成惯例包（§0.4 末条）
- [ ] 命名符合 Go 惯例（MixedCaps、短变量名、包名无下划线）
- [ ] 所有错误都已处理，未使用 `_` 丢弃 error
- [ ] 错误包装提供了有意义的上下文
- [ ] 导出标识符都有文档注释，**且首行以标识符名开头**（中文注释同样适用，§4；跑 `staticcheck -checks 'ST1020,ST1021,ST1022'` 验，`go vet` 查不出）
- [ ] 导入按标准库/第三方/本项目分组
- [ ] goroutine 有明确的生命周期管理
- [ ] 函数参数合理（不超过 3 个或使用 options pattern）
- [ ] 没有在有 `ctx` 时再额外传 `reqID string`——RequestID 一律走 ctx，内部用项目的 ctx 取值函数现取
- [ ] 单个函数/方法不超过 80 行
- [ ] 无魔法数和魔法字符串，已提取为命名常量
- [ ] 枚举从 1 开始（`iota + 1`），零值不落在"放行/成功"这一侧；透出进程外的枚举已改显式赋值
- [ ] 无导出的全局可变变量
- [ ] 资源获取后紧跟 `defer` 释放
- [ ] 类型断言使用 comma-ok 模式，无裸断言
- [ ] struct 使用字段名初始化
- [ ] 测试文件命名与位置正确（`foo.go` → `foo_test.go`）
- [ ] 测试使用 table-driven 风格（多场景时）
- [ ] 已遵循项目专属规范（如项目仓库 `.claude/skills/` 下有定义）
