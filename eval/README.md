# eval —— 评测层：黄金集、确定性断言、回归门

体系架构里的「评测」层回答一个问题：**改了规则、换了模型、改了工具之后，回答有没有变差。**
本目录用营销知识库助手做示例：7 道黄金题、7 条示例回答快照、一份基线；判定引擎是 `harness tool agent-eval`（[`internal/tools/agent_eval`](../internal/tools/agent_eval/)）。

```sh
# 判定：读快照、跑断言、与基线比较，有退化即退出码 1
go run ./cmd/harness tool agent-eval --suite eval/cases/promo-kb --input eval/examples/runs \
  --baseline eval/baselines/promo-kb.json --fail-on regression
```

> 🔴 **信任边界**：被评的一方不能自己改裁判。真实部署时，题目、引擎与基线应放在**独立于被评系统的仓库**里；这里与其他各层放在一起，只为演示完整结构。

## 一、题从哪来

| 来源 | 做法 |
|---|---|
| **复盘回流** | 定期复盘线上问答，把答错、被差评的会话整理成「候选回归题」：提问、期望行为、判定要点三要素，编译成题目入库 |
| **人工种子** | 人写的题，但**提问与期望行为必须先经业务方确认**再入库 |

两种都走 MR。**不写凭想象编的题**：没有真实出处的题，测的是出题人的想象，不是系统。
本仓的 7 道题是人工种子，期望行为都能在 [营销知识库](../knowledge/ROUTING.md) 里找到依据；快照是合成的示例回答（`source: synthetic`）。

## 二、一道题的结构

| 字段 | 作用 |
|---|---|
| `question` | 重放输入的原文 |
| `expected_behavior` | **自然语言真源**：期望的回答是什么样，给人看，也给将来的 LLM 判官用 |
| `assertions[]` | 由期望行为**编译**出的确定性断言；每条的 `note` 写它编译自哪一条要点 |
| `origin` | 来源、日期、类别，便于追溯与按类统计 |

断言是期望行为的编译产物：断言漂了，按期望行为重新编译，而不是改期望行为去迁就断言。

## 三、断言怎么写

| 类型 | 判什么 |
|---|---|
| `must_contain_all` / `must_contain_any` | 关键词全部 / 任一出现 |
| `must_not_contain` | 禁答内容不出现（例如把口径说成「系统故障」） |
| `answer_nonempty` | 非空，且不只有一句兜底话术 |
| `required_field` / `field_value_in` | 结构化回答的必答字段、字段取值在允许集内 |
| `required_tool_call` / `forbidden_tool_call` | 应调的工具（可校验参数）、禁调的工具 |
| `max_tool_errors` | 工具报错次数上限 |

写法上的三条：

1. **关键词写语义锚点，不写整句**：核心实体、数值、结论词（「未达门槛」「80」「作废」）。整句最先随措辞漂移，换个说法就误判
2. **每道题至少覆盖「结论 + 依据」**：结论对、依据错的回答同样要拦，例如要求先读对应的知识条目（`required_tool_call` 带 `path` 参数锚点）
3. **先做确定性断言，LLM 判官放后面**：确定性断言同输入同结论、可复跑、零成本；语义判断交给 LLM 判官之前，先把能确定判的判掉

## 四、基线与回归门

- **基线**：把一次已知良好的判定冻结成逐题逐断言的结论矩阵（`--baseline-out`）。**更新基线 = 一个 MR**，提交即声明「这一版是准出状态」，提交前要人工复核
- **回归**：基线里通过、这次没通过，就是退化；`--fail-on regression` 时退出码 1。基线里没有的新题不算退化
- **只和自己的基线比**：基线的 `suite` / `agent_id` 与本次套件不一致（外来基线，`foreign_baseline`），或本次题目与基线题号零重叠（`no_overlap`），都判「不可比」，`regressed` 为 `null`、`reason` 写明原因，**无论 `--fail-on` 取什么都退出码 2**，绝不报 `regressed: false`。套件按目录名比较，`./eval/cases/promo-kb` 与 `eval/cases/promo-kb` 算同一套件
- **尺子版本**：断言语义一变（新增类型、改判定口径）就升 `measurement_version`。版本不一致时判「不可比」而不是「没退化」，否则换尺子会被当成退化，或把真退化掩盖掉
- **只存结论**：判定记录与基线只有逐断言的通过与否，不存回答正文和工具返回。正文可能含用户数据，而且随时能重新采集

## 五、不许假绿

评测最危险的失败是「没测到却显示通过」。下面这些情况一律按**工具坏了**处理，退出码 2，绝不当通过：

| 情况 | 为什么危险 |
|---|---|
| 套件里一道题都没有、快照目录为空 | 没有输入就没有判定 |
| 题目没有断言 | 没有断言的题永远通过 |
| 断言参数空转：空关键词、缺字段名、缺工具名、关键词写成字符串 | 空转断言永远不会失败，跑起来和「没有这条判据」一模一样 |
| 未知断言类型 | 当成「跳过」会让判据静默失效 |
| 快照缺 `answer` 或 `tool_calls` | 缺回答时「禁答内容」「禁调工具」会静默判过；采集侧格式漂移必须当场暴露 |
| `--fail-on regression` 但没有基线、基线为空、或尺子版本不一致 | 没判过不等于没退化，查不到不等于绿 |
| 给了基线，但它属于别的套件或 agent、或与本次题目零重叠（任何 `--fail-on` 模式） | 拿错基线时一道题都比不了，「零道退化」会被读成「没退化」 |

缺快照的题按失败计（`--fail-on failure` 会拦），也不当通过。

## 六、加一道题

1. 在 `cases/<套件>/` 写 `<id>.json`：`question` + `expected_behavior` + 逐条 `assertions`（每条写 `note`）
2. 采集一条回答快照到快照目录：`case_id`、`answer`（字符串）、`tool_calls`（数组，没调用写空数组）必填
3. 跑引擎看判定；通过后提 MR。要把它纳入准出基线，用 `--baseline-out` 重新生成基线，一并提交

## 实测

把第 1 题的快照改成「这张券用不了，可能是系统故障」后与基线比较：退出码 1，报出该题退化，并逐条列出缺「未达门槛」「赠品」「80」、出现禁答内容「系统故障」；恢复原快照后退出码 0。

## 真实采集

使用 [--live 适配器协议](../knowledge/INITIALIZE.md)，与离线 --input 二选一。

## 知识治理回归集

[治理题集](cases/knowledge-governance/) 单独验证证据不足时如何答复和处理。前五道种子来自[证据与审批决策](../docs/decisions/002-knowledge-evidence.md)中的单位缺失、测试跳过、版本过期、独立复核分歧、重复告警和不完整扫描。合成快照只验证断言及回放链路。真实模型评测使用 --live，不能用合成成绩代替。工具及工作流的执行行为另由 Go 和 Python 测试验证。

```bash
harness tool agent-eval --suite eval/cases/knowledge-governance --input eval/examples/knowledge-governance --baseline eval/baselines/knowledge-governance.json --fail-on regression
```

每次改动评估是否改变预期行为、证据、工具调用或异常分支。有影响时连同方案、实现、评测题与断言一起提交。新增题目先验证错误答案能被拦下。变更既有基线需说明业务依据和差异，不能用重录基线消除退化。

第六、七题依据[并发提案决策](../docs/decisions/003-concurrent-proposals.md)，覆盖同主题并行、主干前移和无文本冲突的过期提案。

治理题 008 至 012 依据[分级合入决策](../docs/decisions/004-risk-based-merge.md)，分别覆盖固定小时模板、整份 PR 最高风险、业务条件冲突、L2 放行前提及主干前移。

治理题 013 至 018 依据[删除人工合入决策](../docs/decisions/005-manual-deletions.md)，覆盖函数内联、混合 PR、原实现与测试同时消失、单测断言删除、Base 合并和基线删项。

治理题 019 至 024 对应[新旧测试与业务意图](../docs/decisions/006-test-first-intent.md)，覆盖同步修改、编译不兼容、单点与区间、测试放宽、过期确认和覆盖缺口。真实 Go 测试矩阵另见[交叉验证测试](../ci/github-actions/test_knowledge_intent.py)。

治理题 025 至 030 对应[下游联动](../docs/decisions/007-downstream-review.md)，覆盖同时删除、间接依赖、工具边界、旧文残留、跨版本误判与人工合入。

治理题 031 至 036 覆盖[代码 PR 业务意图](../docs/decisions/008-reviewed-intent.md)中的授权、无工单、工单冲突、审批过期、用例差异及发布复验。

治理题 037 至 042 覆盖[调用链与边界证据](../docs/decisions/009-branch-evidence.md)中的同名方法、接口候选、单侧执行、边界偏移、编译失败与复合条件。

治理题 043 至 048 覆盖[逐项校验](../docs/decisions/010-review-completeness.md)的验收冲突、子用例错配、遗漏、无需修改、下游缺项与旧回执。

治理题 049 至 054 和[独立验收样本](knowledge-baseline.json)对应[首次构建验收与未声明依赖](../docs/decisions/011-baseline-discovery.md)。前者检查回答行为，后者对照真实代码、文档和测试。
