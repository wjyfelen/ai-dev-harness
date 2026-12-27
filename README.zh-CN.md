# ai-dev-harness

从 [knowledge-init](skills/knowledge-init/SKILL.md) 开始，按[业务入口建立 Go 代码与知识的双向映射](knowledge/INITIALIZE.md)。

[English](README.md) | **简体中文**

给 Claude Code 用的研发 workflow：**常驻规则 + 流程判据 + skills + hooks + CI 门**。
装上之后，AI 每轮都带着同一套硬规则做事；关键动作发生的那一刻由钩子机械检查；规范本身由 CI 门守着不漂、不死。

## 核心理念

- **抬高下限，不是上限**：一条规范 / 工具 / 关卡值不值得做，只问「它在 AI 产生幻觉的那一次起不起作用」。同一形状的错第二次出现，就升级成机械门。见 [raise-the-floor.md](docs/process/raise-the-floor.md)。
- **可达性**：落地的每样东西都要答得出「AI 在什么时机、通过什么机制看见它」，答不出就是死知识 / 死工具。见 [always-on.md §0.6](rules/always-on.md)。
- **判据可执行**：第一读者是 AI。「要注意 X」等于没写，要写成「出现 A 且 B → 判 C」。见 [ai-facing.md](docs/process/ai-facing.md)。

## 体系架构

一句话：**四类真源 + 一个本机运行位，外面套一条十四关研发流程，旁边放一个独立的评测**。
它针对的是 AI 协作的三类固有失效：

| 失效 | 治法 |
|---|---|
| 凭记忆作答 | **证据纪律**：结论必须附查证命令或结果行 |
| 规矩召回不到 | **机械触发**：触发词、事件钩子、路由表，不指望「记得」 |
| 跑了当成生效 | **效果验证**：看操作的实际产物，不看工具返回 |

### 工程架构：五层 + 三条数据流

```mermaid
flowchart TB
    L1["<b>① 资产层 · git 真源</b>（受 MR 保护，换机器可复制）<br/>判据 ｜ 静态事实：知识库 ｜ 检查点 + 场景工具 ｜ 动态事实：原子工具"]
    L2["<b>② 分发层 · 运行位 ~/.claude</b><br/>规则 @ 指针 ｜ 钩子注册 ｜ skill 软链（harness install 写入，--check 体检）"]
    L3["<b>③ 执行层</b>（两种进程，共用同一份资产）<br/>交互会话：人在场，走十四关，三个硬停点等人 ｜ 自动化任务：定时任务与主干推送事件"]
    L4["<b>④ 能力层</b>（会话与任务都调它）<br/>skills：触发词加载，只做编排 ｜ 钩子：动作那一刻拦截 ｜ 工具：只取事实，不含判断"]
    L5["<b>⑤ 作用对象</b>（按环境分权限）<br/>业务仓：MR 只提不合 ｜ 测试环境：写操作双确认 ｜ 生产环境：只读"]
    EV["<b>评测</b>（独立于被评系统）<br/>黄金集 ｜ 确定性断言 ｜ 回归门"]

    L1 -- "分发" --> L2
    L2 -- "加载" --> L3
    L3 -- "调用" --> L4
    L4 -- "作用于" --> L5
    L5 -. "回流：代码合入 → 知识重验 → 可选草稿 PR · 犯错 → 台账 → 检查点 · 真实提问 → FAQ" .-> L1
    L3 -. "回答快照" .-> EV
    EV -. "有退化即判红" .-> L1
```

各层边界是硬的：**资产层只放真源与工具代码，执行层不存状态，能力层不含业务判断，作用对象按环境分权限**。
三条数据流：

| 数据流 | 方向 | 保证什么 |
|---|---|---|
| 分发 | 资产 → 运行位 → 会话 | 改规则只改真源一处；规则经 `@` 指针、skill 经软链直接指向本仓，改完即生效；`harness install --check` 体检运行位缺什么 |
| 执行 | 会话 / 任务 → 能力层 → 作用对象 | 能力层决定「能做什么」，检查点决定「什么做不了」 |
| 回流 | 作用对象 → 资产 | 代码合入触发知识重验；犯错进台账、同类第二次升级成检查点；真实提问补 FAQ。**系统用得越久，资产越准** |

### 同一知识点的并发提案

```mermaid
flowchart TD
    A["提案 A"] --> C["各自与当前主干构建候选结果"]
    B["提案 B"] --> C
    C --> D{"版本、映射、依赖与测试通过？"}
    D -->|失败| E["补证或处理重复与冲突"]
    D -->|通过| F{"合入时主干仍为已验证版本？"}
    F -->|否| C
    F -->|是| N{"有删除事件？"}
    N -->|有| O["只允许人工合入"]
    N -->|无| G["按主干保护规则合入一份"]
```

[并发治理与主干保护设置](docs/decisions/003-concurrent-proposals.md) · 正式定义唯一，同一主题可以同时有多个 PR。

### 主干推送后的知识更新

```mermaid
flowchart TD
    A["推送到 main"] --> B["分析代码差异、Base 和下游依赖，保留影响报告"]
    INIT["首次构建或基线变更"] --> AUD{"独立验收样本核对完整性、准确性和唯一性"}
    AUD -->|差异| K
    AUD -->|通过| DS
    AUD -->|未评测导出函数| H
    DS -->|缺失直接声明| K
    DS -->|疑似依赖且来源变化| DR
    B --> DS["对比两版依赖，定位 FAQ、Skill、场景工具和派生 Base"]
    DS -->|失效引用| K
    DS -->|命中下游| DR{"PR 逐项核对下游处置与 Git 差异"}
    DR -->|漏项或过期| K
    DR -->|齐全| Z
    B --> X{"删除、迁移或证据无法比较？"}
    X -->|是| Y["整份 L3：回查旧实现、单测、评测、依赖"]
    Y --> Z["模型仅建议，必须人工合入"]
    X -->|否| T0["对照旧断言与评测，交叉执行新旧测试"]
    T0 --> TP["变更条件观测真假，整数门槛上下偏移复验"]
    TP -->|观测不足| K
    TP -->|通过或不适用| TA["核验已合入 PR、需求或 Bug 和独立审核记录，保留人工登记"]
    TA --> T1{"变更有区分用例且验收记录匹配？"}
    T1 -->|无相关变化| D
    T1 -->|证据不足| K
    T1 -->|是| J["Harness 按 Git 版本提取 AST、跨包静态链、接口候选和测试结果，分配证据 ID"]
    J -->|存在缺口| K["告警并阻断，可选同步 GitHub Issue"] --> H
    J --> U{"同一函数有未审批的多份 Base？"}
    U -->|有，已启用裁决| V["模型比对全文与实现，程序校验引文和证据 ID"]
    V --> W["按指纹输出分类与处置建议，保持阻断"]
    W --> H
    U -->|有，未启用裁决| H
    U -->|无| C{"检查通过且开启提案？"}
    C -->|关闭或无源码变化| D["仅保留报告"]
    C -->|检查失败| H["人工排查"]
    C -->|固定模板直接复算| AC
    C -->|其余增量变更| E["模型引用证据 ID 起草 Base 正文"]
    C -->|同一证据，隔离上下文| R["独立推导应改内容"]
    R --> T{"核对业务字段、原文、证据 ID 和数字"}
    E --> T
    T -->|分歧| K
    T -->|一致| F{"交叉审核语义与遗漏"}
    F -->|已确认行为变化但提案为空| K
    F -->|拒绝或不确定| K
    F -->|通过| AC{"逐份核对验收目标、叶子用例与处置"}
    AC -->|缺失或冲突| K
    AC -->|完整| G{"重跑测试、重算证据 ID、核对主干版本"}
    G -->|失败| H
    G -->|通过| I{"整份 PR 取最高风险"}
    I -->|L3 或未授权| H
    I -->|L1 或复核通过的 L2| P{"上限允许、主干保护及候选检查通过？"}
    P -->|否| H
    P -->|是| M["锁定提案 SHA 请求合入"]
```

[新旧测试与业务意图](docs/decisions/006-test-first-intent.md) · [ADR 008](docs/decisions/008-reviewed-intent.md) · [ADR 009](docs/decisions/009-branch-evidence.md) · [ADR 010](docs/decisions/010-review-completeness.md) · [ADR 011](docs/decisions/011-baseline-discovery.md) · [证据链与缺口治理设计](docs/decisions/002-knowledge-evidence.md) · [配置主干工作流](knowledge/INITIALIZE.md) · 默认仅生成报告。自动合入需显式开启，删除一律[人工合入](docs/decisions/005-manual-deletions.md)。其余详见[分级合入逻辑](docs/decisions/004-risk-based-merge.md)。

### 四类真源 + 评测：各管一件事

| 层 | 回答什么 | 什么时候被读 | 边界：不做什么 | 典型失效 → 对策 |
|---|---|---|---|---|
| **判据** | 什么算对、什么算问题 | 常驻规则每轮注入；开工定方案、写码前算必读规范清单、提 MR 前 review 时被点名加载 | 不放事实（系统现状归知识库）；skill 只做触发与路由，细则不复制 | **想不起来** → 规则挂在必然发生的事件上（触发词、钩子、路由表） |
| **静态事实**（知识库） | 系统现在是什么样：链路、表结构、口径、边界契约、FAQ | PRD 关对照需求、① 关写方案找背景、排查线上问题、回答业务咨询 | 不放判据；内容只来自真实提问或真实排查；只有正式区能当事实引用 | **过期**：代码改了没跟着改 → 每条带证据锚点，代码合入触发自动重验 |
| **检查点 + 场景工具** | 现在该做什么、按什么顺序；什么做不了 | 没人主动读：在动作发生那一刻自己找上门（钩子、CI 门、定时任务） | 不含业务判断；钩子默认关闭，钩子自身出错一律零输出放行，不卡住会话 | **串不起来、拦不住** → 同类错第二次出现就升级成钩子或 CI 门 |
| **动态事实**（原子工具） | 运行时事实：日志、数据库、监控、部署 | 排查告警、上线后验证、查线上数据 | 一个工具只取一件事实，不含阈值与判断；写操作先预检、再确认 | **平台一升级路径全废** → 工具用 `--describe` 自描述参数，错误码带下一步动作 |
| **评测**（独立） | 系统有没有变差 | 改规则、换模型、改工具之后跑回归 | 不放在被评系统里；先做确定性断言，LLM 判官后置；空套件、没跑起来都不算通过 | **改坏了没人知道** → 黄金集 + 基线比对，有退化即判红 |

本仓落地状态：

| 层 | 本仓里有什么 | 状态 |
|---|---|---|
| 判据 | 常驻规则、十四关流程、写作 / 代码 / 安全 / 性能规范、技术方案模版、失效模式台账 | ✅ [`rules/`](rules/always-on.md) · [`docs/`](#文档索引) · [`skills/`](skills/README.md) |
| 静态事实 | 公共营销知识库示例（优惠券、赠品 Gift、加价购 Add-on、套餐 Bundle / Combo，及跨玩法的叠加、分摊、库存），锚定到参考实现 [`examples/promo-engine`](examples/promo-engine/)；锚点重验门 `knowledge-anchor-check`、结构门 `frontmatter-schema-check`、⑤ 关回补提醒钩子 `knowledge-backfill-nudge` | ✅ [`knowledge/`](knowledge/README.md)（入口 [ROUTING.md](knowledge/ROUTING.md)）；入口覆盖与变更清单已接入 CI；起草和独立复核需配置适配器 |
| 检查点 + 场景工具 | 钩子、守规范自身的 CI 门、度量与 review 准确率工具 | ✅ [`internal/hooks/`](internal/hooks/) · [`internal/checks/`](internal/checks/) · [`internal/tools/`](internal/tools/) · [`ci/`](ci/) |
| 动态事实 | 原子工具接入约定（`--describe` 自描述、统一输出信封、错误分类带下一步、安全检查先于一切）与两个示例：只读查库 `db-query`、读飞书群消息 `lark-messages` | ✅ 约定与示例 [`examples/facts/`](examples/facts/README.md)；真实工具由使用者按自己的平台提供 |
| 评测 | 判定引擎 `harness tool agent-eval`（9 种确定性断言、基线比较、回归门、不许假绿）；营销知识库助手的 7 道黄金题、示例快照与基线；评测集建立思路 | ✅ [`eval/`](eval/README.md)，回归门已挂进 CI（判的是合成的示例快照，只演示机制，不代表测了真实 agent）；🚧 LLM 判官、线上复盘自动回流待补 |

[知识库设计](knowledge/SOURCE_GUIDE.md)将知识分为 Base、FAQ 和 Skill。Base 唯一定义规则并映射实现代码，FAQ 和 Skill 引用它。

知识新增、修改和删除统一走 MR。Open MR（含 Draft）就是待定区。咨询发现缺口时，排查前和提交前各查一次 `harness tool knowledge-mrs [knowledge-id]`，按主题查重，允许多个待定提案，合入前复验最新候选结果。见[知识回补流程](docs/process/dev-flow.md) §⑤。

**为什么按变化频率分层**：判据随经验改，事实随代码变，工具随平台升级，三者节奏完全不同。
混在一起，任何一个变都要惊动另外两个；分开之后，知识自更新才可能只动知识库，自动合并也才敢只授权给它。
评测放在被评系统之外，是信任边界：被评的一方不能自己改裁判。

### 六条设计原则

1. **单一真源**：判据、知识、钩子、工具只活在 git（改动必过 MR），运行位只是镜像；同一条规则任何时刻只有一处描述。
2. **机械触发 > 被动召回**：规则按「什么时机生效」归档——skill 触发词、钩子事件、路由表；记忆只放进度与指针，不放规则。
3. **证据纪律**：陈述数据、状态、历史必须附查询命令或结果行；「实测」只用于真跑过的，推断单独标注。
4. **错误驱动演进**：不写「以防万一」的规则，每条都来自一次真实返工；同类错第二次出现就升级成机械门。
5. **四层分工，依赖只向下**：判据管「怎么做对」，知识管「现在是什么样」，编排管「什么场景调什么」，原子工具只「取一件事实就返回」。
6. **人机边界写死**：三个硬停点（方案认可 / diff 过目 / PRD 口径）归人；业务仓 MR 只提不合；业务口径与设计意图不从代码行为反推，问人。

## 研发流程：从需求到合入的十四关

[`skills/dev-flow`](skills/dev-flow/SKILL.md) 是它的可执行形态，说出「做这个需求」「修这个 bug」「写技术方案」就自动加载；细则在 [docs/process/dev-flow.md](docs/process/dev-flow.md)。
**前六关都在写代码之前**——需求方向错了，写得越快越糟。

```mermaid
flowchart TB
    subgraph P1["写码之前（前六关）"]
        PRD["PRD 关：疑问清单发产品"]:::stop --> B0["⓪ 分支：共用仓走 worktree"]
        B0 --> S0["①.0 服务定位：先定域和服务"]
        S0 --> D1["① 方案：读知识库 + 回代码核实"]:::stop
        D1 --> D2["①.5 方案文档：按模版写"]
        D2 --> D3["①.6 文档 review：独立 agent 回代码核事实"]
    end
    subgraph P2["写码与自查"]
        C0["②.0 规范清单：写码前先算必读规范"] --> C1["② 编码 + 代码 review：独立 agent ×2 视角"]
        C1 --> T1["③ 单测 + 性能自查：改动行有测试会红"]
        T1 --> T2["③.5 五者一致：反向 grep"]
        T2 --> T3["③.6 验收 agent：逐条核 AC"]
    end
    subgraph P3["提交与验证"]
        MR["③.7 提 MR：等人过目 diff"]:::stop --> E1["④ 测试环境实测：断言须区分新旧代码"]
        E1 --> K5["⑤ 知识回补"]
    end
    D3 --> C0
    T3 --> MR
    E1 -. "不过：带日志回 ②" .-> C1
    classDef stop stroke:#d9480f,stroke-width:3px
```

橙色粗框是**三个硬停点**，必须等人：PRD 疑问清单发出后等口径、方案经人认可才动手、MR diff 经人过目才部署。
收尾必须落**三态表**：每关标 ✅通过 / ⬜不适用（带理由）/ 🔴未做（带原因），**有一关未做就不能说「做完了」**。

### 澄清问题怎么生成（PRD 关）

见 [docs/process/dev-flow.md §PRD 关](docs/process/dev-flow.md) 与 [docs/writing/requirement-docs.md](docs/writing/requirement-docs.md)：

1. **先建齐四份文档**：待确认清单、技术方案、测试记录、上线计划，空的也建——这几份的失效模式不是写错，是根本没写。
2. **PRD 原文锚定**：逐条摘录，列出 PRD 已经拍死、不需要再论证的选择。
3. **拿知识库对照 PRD**，找四类问题：与系统现状冲突、与历史已拍板口径冲突、PRD 没写清而系统有分支、数据假设与实测不符。
4. **拿生产数据评估**：能不能办到、代价多少、与现网抵不抵触，三问都要有数字（给分布不给总数）。只讲代码行为的疑问会被当成「研发的顾虑」，带数字的才是「要决定的事」。
5. **产出疑问清单发产品，不自己消化**。格式是能逐条回复的表格：编号 · 分级（P0 阻塞 / P1 需确认 / P2 建议）· 归属 · 内容 · 建议 · 结论。
   AI 能凭证据判断的直接写结论并标「可推翻」，只把需要对方拍板的留空。知识库答不上来的部分记为知识缺口，交给 ⑤ 关。

### 技术方案什么时候写、怎么写（①～①.6）

- **单向门**：待确认清单里「阻塞开发」的条目全部有结论之前，**不许写技术方案正文**——没拍板的口径会反过来改方案，先写的必然重写。
- **按模版写**（[docs/writing/tech-design-template.md](docs/writing/tech-design-template.md)）：链路影响清单不许留空、存量数据怎么处理必须回答、实现约束分「必须遵守（带判据）/ 建议参考（带路径）」两档；跨服务需求画全链路时序图并标出各方改动；篇幅与改动量相称。
- **独立 agent 审文档**：过模版自检表、**回代码核实每一条事实性陈述**、按读者纪律检查——只审文风不回代码等于没审。
- **写代码前回读待确认清单**：已拍板的结论优先级高于 PRD 原文，因为它存在的理由就是 PRD 有歧义或写错。

### agent 分工

| 阶段 | 由谁做 | 为什么 |
|---|---|---|
| 出方案 | 主会话 | 方案是人机共同敲定的，讨论出来的口径不在任何文件里，独立 agent 拿不到 |
| 审方案（①.6） | 独立 agent | 拿方案 + 自检表 + 代码，逐条给结论 |
| 写代码 | 主会话 | — |
| 审代码（②） | 独立 agent ×2 视角 | 按算出来的规范清单逐项核，不凑数报风格问题 |
| 验收（③.6） | 独立 agent | 拿 PRD 的验收标准逐条映射到实现，找不到实现的直接报，不自己判「可能不需要」 |

## 运行时：本仓怎么到达 AI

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
| [`knowledge/`](knowledge/README.md) | 静态事实层示例：公共营销知识库，只从 [ROUTING.md](knowledge/ROUTING.md) 进 | 按路由读到时 |
| [`examples/promo-engine/`](examples/promo-engine/) | 营销玩法参考实现，知识库条目的证据锚点指向它 | — |
| [`examples/facts/`](examples/facts/README.md) | 动态事实层示例：原子工具接入约定与两个只读工具 | 按需调用 |
| [`eval/`](eval/README.md) | 评测层：黄金题、示例快照、基线与建立思路；引擎是 `harness tool agent-eval` | 每次 pipeline（回归门） |
| [`config.example.json`](config.example.json) | 配置样例：除 `_comment` 列明的通用默认值外全是占位；实际配置放仓外，见 [配置放仓外](#配置放仓外) | — |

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
  仓根的 `config.json` 已在 `.gitignore` 里，只作本机临时覆盖用；要共享的只有 [`config.example.json`](config.example.json) 这份样例：团队专属的值一律是 `<placeholder>`，只有开源工具可执行名等通用默认值保留原样，哪些键允许保留见它的 `_comment`。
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
         failure-regression-check agent-review-check knowledge-anchor-check knowledge-impact-check; do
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
| `knowledge-impact-check` | 反查受影响的 Skill、场景工具和 FAQ，拦截失效或非正式 Base 引用。 [knowledge_refs](knowledge/README.md) · [ADR 007](docs/decisions/007-downstream-review.md) |
| `knowledge-anchor-check` | 正式知识条目的 `code:` / `test:` 证据锚点指向的文件与符号必须存在；正式条目至少有一条可重验锚点 |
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
