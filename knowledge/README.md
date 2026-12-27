# knowledge —— 静态事实层示例：公共营销知识库

本目录是体系架构里「静态事实」层的**示例**：用电商通用的营销玩法（优惠券、赠品、加价购、组合套餐）演示一个知识库该怎么组织、怎么被 AI 读到、怎么跟着代码不过期。
内容是公共领域知识，锚定到本仓的参考实现 [`examples/promo-engine`](../examples/promo-engine/)；接入自己的业务时，照这个结构换成自己的域和代码即可。

## 首次接入

使用 [knowledge-init](../skills/knowledge-init/SKILL.md) 先确认业务入口，再建代码与知识的双向映射。参见[初始化、变更和评测](INITIALIZE.md)。

## 知识分工

Base 定义规则并映射代码块，FAQ 提供问法和入口，Skill 组织执行步骤。后两者链接到 Base。详见[知识源构建规范与治理设计](SOURCE_GUIDE.md)，其中列明重叠判定、人工裁决及尚待自动化的检查。

## 如何更新

首次建库和每次写入前，按[知识源构建规范](SOURCE_GUIDE.md)全库查重。一个知识点只在一份权威文档中定义，其他位置通过链接引用。

正式区只经 MR 更新，待定区就是 Open MR（含 Draft）。[回补流程](../docs/process/dev-flow.md) §⑤ 说明如何按主题查重、并行提案与合入前复验。GitLab 示例命令为 `harness tool knowledge-mrs coupon.faq.unavailable`，匹配 MR 描述的 `Knowledge-Key: coupon.faq.unavailable` 或约定的咨询分支。该工具只读，不自动发起或合并 MR。

## 怎么读

**只从 [ROUTING.md](ROUTING.md) 进**：先抽线索，定位域，再读具体条目。不要全量读本目录——上下文塞得越多，越容易被无关信息带偏。

## 目录

| 路径 | 是什么 |
|---|---|
| [`ROUTING.md`](ROUTING.md) | 唯一入口：读取流程、域路由、问题 → 条目 |
| [`TEMPLATE.md`](TEMPLATE.md) | 新条目模版 |
| `domains/<域>/README.md` | 域总览与导航 |
| `domains/<域>/faq/` | 入口层：被问问题先看这里 |
| `domains/<域>/base/` | 机制层：规则、口径、状态机 |
| `domains/<域>/boundary.md` | 边界契约：这件事归不归本域 |

## 条目格式

每篇以 frontmatter 开头，字段含义：

| 字段 | 含义 |
|---|---|
| `status` | `OFFICIAL` = 已核实，可当事实引用；其他值（如 `DRAFT`）不参与路由，也不能当事实引用 |
| `confidence` | 结论把握：`high` / `medium` / `low` |
| `evidence` | 证据锚点列表。`code:` / `test:` 写成 `<仓内路径>#<函数或类型名> 说明`，可被机械重验；`human:` 写谁在哪天确认了什么 |
| `verify_before_use` | 用之前必须现查的部分（会变的取值），与不必核的部分（稳定的机制） |
| `anchors` | 被监控的绑定点，供检索与变更匹配 |

正文第一节固定是「AI 使用摘要」：适用场景、关键入口、关键规则、使用前必须核对。

## 怎么保证不过期

- CI 门 `knowledge-anchor-check`：`OFFICIAL` 条目里每条 `code:` / `test:` 证据指向的文件与函数必须存在。代码改名、删函数而没同步改知识，流水线直接判红——**知识跟着代码改，而不是靠人想起来**
- CI 门 `frontmatter-schema-check`：证据条目必须挂在 `evidence:` 下，否则会被静默丢出重验范围
- 钩子 `knowledge-backfill-nudge`：研发流程 ⑤ 关提醒把排查和需求里新搞清楚的事实回写进来
- `OFFICIAL` 条目没有任何可重验的代码证据，同样判红：没有锚点的知识等于没人看管的知识

## 反查业务依赖

在同一仓库的 `SKILL.md`、场景化工具旁的 `SCENARIO.md` 或 `knowledge/` 下的 Markdown 文件头中声明直接依赖。原子工具和通用代码检查规则不挂业务依赖。一个流程已经用 Skill 承载时无需再建场景文件。

```yaml
---
knowledge_refs:
  - knowledge/domains/coupon/base/lifecycle.md
  - knowledge/domains/promotion/base/stacking.md
---
```

每行两个空格、短横线和一个仓根相对路径。只支持这种块列表。正文写明依赖影响哪个步骤，见[Skill 示例](../examples/coupon-refund/SKILL.md)和[场景工具示例](../examples/coupon-troubleshooting/SCENARIO.md)。

- 删除前运行 `harness check knowledge-impact-check .` 查看当前全部依赖，包括 Base 之间的间接依赖。
- MR 中运行 `harness check knowledge-impact-check . <基线提交SHA>`，需配置 Git。按基线与当前工作树差异列出 REVIEW，基线为空或全零时列出全部。检查始终扫描所有声明。
- INVALID 表示目标已删除、路径失效、引用自身或目标不是正式 Base，检查失败。迁移时同步改引用，退役时核对相关步骤并修改或撤销流程。
- REVIEW 只提示复核，不会自动改写流程。报告基于当前快照，无法发现同时被移除的声明、未声明的自然语言依赖或其他仓库中的消费者。评审时一并核对删除前的依赖和本次 Diff。

### GitHub 下游联动

上述单树检查之外，GitHub 工作流还会对照两版依赖，见[下游复核方案](../docs/decisions/007-downstream-review.md)。本地复现时在仓根执行以下命令，两个版本均需完整 Git SHA。

```sh
report=$(mktemp -d)
python3 -B ci/github-actions/knowledge_downstream.py "$(git rev-parse HEAD^)" "$(git rev-parse HEAD)" "$report"
cat "$report/downstream.json"
```

查看输出目录下的 downstream.json。若目录中已有本次 knowledge-update.json，程序同时检查 Recheck 给出的来源。需要逐项写明修改、测试结果或无需调整的证据。删除仍由人工处理。

[未声明依赖发现](../docs/decisions/011-baseline-discovery.md)会拦截未声明的直接链接或路径。共用函数或相同正文为 SUSPECTED，确认后再补 knowledge_refs。
