# skills — 规范的可执行形态

本目录放 **skill**：把 `docs/` 与 `rules/` 里的方法论固化成"用户一开口就自动加载"的可执行流程。

## 为什么 skill 放在规范仓

**规矩放在被动召回的地方 = 召回不到 = 等于没定**。
文档要靠人（或 skill 协议）想起来去读；skill 由 description 里的触发词自动加载，
暴露点在「用户提出需求那一刻」，是最左的一档。

同时放在受 MR 保护的仓里还有一个好处：**改 skill 也要过 review**，不会某天被悄悄改坏。

## 分工：方法编排层 vs 工具层

**完整判据见 [`docs/process/tooling-layers.md`](../docs/process/tooling-layers.md)**。
要新建工具、给工具加参数、或决定「这东西放哪个仓」时，去那份过一遍。这里只留结论：

| 层 | 家 | 内容 |
|---|---|---|
| **方法编排层** | 本仓 `skills/` + `docs/` + `rules/` | **先查什么 → 按什么口径判 → 什么时候停 → 怎么交付**；外加**「怎么调用」**——哪个场景调哪个工具、传什么参数、什么顺序 |
| **工具层** | 团队的原子工具仓（独立仓，由使用者自备） | **原子工具：取一件事实就返回。** 不含阈值、verdict、调查顺序、交付格式 |

判据（任一为「是」就属编排层）：**内含判断？规定顺序？决定何时停/怎么交付？**
属工具层的特征是：换个业务域、换个人用，行为完全一样。

🔴 **新工具不要放本仓**，同类工具散在两个仓就违反多路径收拢。

🔴 **但也不要写死它的文件路径。** 工具仓一次整体重构，skill 里写死的路径就会一条不剩，
每条命令都是 `file not found`——skill 看着还在，实际全废。

**编排层持有「怎么调用」，但调用知识现取、不写死**：工具仓应提供能力发现与用法自述两个入口
（例如 `--find '<任务、服务、资源、时间>'` 与 `--describe <tool-id>`），
具体入口登记在 [`docs/process/capabilities.md`](../docs/process/capabilities.md)。

文档里的命令表是**加速缓存，不是真源**；用之前先 `git fetch` 自证路径存在。

⚠️ 工具仓自己也可能带编排层（给它自己入口用的工作流和钩子）。
**该借的是判据，不是接线**——理由见 tooling-layers.md。

## SKILL.md 编写约定

### 🔴 外部文档的新鲜度口径必须在 skill 里写死

skill 只要依赖一份仓外的文档（文档平台上的规范、PRD、另一个仓的 blob），
**就必须在那一步写清"什么时候重拉"**。不写，等于把它交给「我这一轮记不记得拉过」——
那不是口径，是运气；而且「凭记忆答对了」和「查过了」在输出上长得一模一样。

两档，按用途选，**不许留空**：

| 文档的用途 | 口径 | 例子 |
|---|---|---|
| **产出依据**：照它写 DDL / 写代码 / 下判决 | **每次触发重新拉取**，不复用记忆、不复用上一轮 | `dev-flow` 把**读取位**写死成 `origin/main` 的 blob（`git fetch -q` 再 `git show origin/main:<路径>`），不读工作副本 |
| **问答参考**：回答问题时引用 | **同会话复用、新会话必重拉** | 一次会话里反复问同一份指南，不必每轮重拉 |

拉取失败（认证过期 / 无权限 / 网络不通）时的动作同样要写死：
**提示并中断，禁止退化成「凭记忆回答」**。
推荐把取数 CLI 的可用性检查（如 `command -v <cli>`）当第 1 步硬门禁——不过就中断，不给降级建议。

### 路径怎么写

三类路径（自引用 / 跨仓引用 / 运行实参）的完整判据在
[`docs/process/ai-facing.md`](../docs/process/ai-facing.md) §五，写 SKILL.md 前过一遍。
自引用一律相对路径；运行实参里的本机绝对路径会让这套 skill 出不了那台机器，
用 `$HARNESS_HOME` 这类环境变量代替。

## 现有 skill

> 🔴 增删 skill 或改触发边界时，同一 MR 更新下表。

| skill | 触发 | 对应规范 |
|---|---|---|
| [knowledge-init](knowledge-init/SKILL.md) | 从业务入口建知识基线、补缺口、复核代码变更 | [初始化与验收](../knowledge/INITIALIZE.md) |
| [dev-flow](dev-flow/SKILL.md) | 要求实现需求或功能、修改接口、修复缺陷、编写或修订技术方案；讨论实现方案或排查定位问题时也走（至少方案关的读知识与收尾的知识回补） | [`docs/process/dev-flow.md`](../docs/process/dev-flow.md) |
| [post-release-review](post-release-review/SKILL.md) | 「上线后 review」「发布完看一下监控和日志」「灰度有没有问题」 | 判据真源：团队的发布观察预案（每次触发重拉）；只编排原子工具 |
| [error-log-governance](error-log-governance/SKILL.md) | 「治理 error 日志」「error 日志噪音」；以及「日志治理」「冗余日志」「日志量太大」「删日志」 | [`docs/ops/log-governance.md`](../docs/ops/log-governance.md)（指针，判据在 skill 本体） |
| [doc-writing](doc-writing/SKILL.md) | 「写个调研/复盘/文档」「整理成文档」「给产品/QA 写个说明」——**不在需求流程内**的独立文档；技术方案不从这进（走 dev-flow） | [`docs/writing/writing.md`](../docs/writing/writing.md) 等（skill 内路由表） |
| [latency-triage](latency-triage/SKILL.md) | 「接口变慢了」「好慢」「RT / 延时 / 超时」「性能问题」「P95 变差」「写操作慢了」「是不是某次发布导致变慢」，或贴延迟环比报表 | 判据在 skill 本体（硬规则 + 分步流程）；查法编排原子工具 |

## 安装

skill、钩子、常驻规则统一由 `harness install` 落地（幂等，可重复跑；先在仓根 `go install ./cmd/harness`）：

```bash
harness install           # 预演：列出要做什么，不写任何文件
harness install --apply   # 装：常驻规则指针写进 ~/.claude/CLAUDE.md、注册钩子、软链 skills（改 settings.json 前先备份）
harness install --check   # 只体检，缺什么报什么（缺 → exit 1）
```

**判据是 `--check` 的 exit code，不是「`ls` 一下软链在不在」**：软链好着但指向的工作副本停在旧分支，`ls` 发现不了。
钩子的注册与配置见 [`docs/dev/hooks.md`](../docs/dev/hooks.md)。
