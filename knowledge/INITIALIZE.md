# 从业务入口初始化和维护 Go 知识库

在仓根使用 [knowledge-init](../skills/knowledge-init/SKILL.md)。首次接入请从一个业务场景开始，先核对地图，再扩展范围。默认命令只读本地文件，输出 JSON。示例使用 [营销实现](../examples/promo-engine/)，入口由人和 Agent 结合路由、调用方与测试核实。

## 1. 用三个入口验证一份规则

```bash
harness tool knowledge-map discover examples/promo-engine
harness tool knowledge-map check
```

| 业务入口 | 调用链中的关键位置 | 共用定义 |
|---|---|---|
| 使用优惠券 | Eligible 过滤订单行 | [门槛资格](domains/promotion/base/threshold.md) |
| 发赠品 | ApplyGift 调用 giftQualifies | [门槛资格](domains/promotion/base/threshold.md) |
| 加价购 | ApplyAddOn 把资格函数传给 Subtotal | [门槛资格](domains/promotion/base/threshold.md) |

[entries.json](entries.json) 的 source 是仓根相对目录。entries 从业务动作映射到入口，rules 从审核过的规则名映射到代表实现。两者使用 `文件#函数`，方法加 `@接收类型`。每份正式 Base 至少一条 code 证据指向实际 Go 函数体。类型和配置写在正文，测试写 test，调用别的规则用 knowledge_refs。新增规则先登记到分母，再检查覆盖缺口。

输出 Entries 表示可达候选，Blocks 提供文件内起止行、分支行、实现摘要和调用候选，Owners 反查正式定义。单模块内解析扫描范围中的跨包引用和接收者类型。Candidates 与 Dispatch 用于复核接口候选。范围外依赖、构建标签及运行配置需回源核实。见[分支与边界复验](../docs/decisions/009-branch-evidence.md)。仅函数变更时比较前后 AST 函数体摘要。声明、常量或路径变化时按文件保守筛选。

### 程序化证据链

每条提案先取证。只允许引用本次程序输出的证据 ID。证据不足时列出缺口，不能用模型推断填补。只在可信代码的干净 Git 检出中执行测试，将报告写在仓外。

```bash
export HARNESS_CMD_GIT=git HARNESS_CMD_GO=go
harness tool knowledge-evidence --test
harness tool knowledge-evidence "$(git rev-parse HEAD^)" --test
```

第一条生成当前基线。第二条比较父提交和 HEAD，实际推送使用事件的 before。默认省略 --test 时仅检查测试声明，标为未运行。开启后按包执行 go test -json -count=1，只有当前包成功且指定测试确实通过才算通过。包内其他测试失败也会阻断。退出码 0 表示采集无缺口，1 表示有缺口，2 表示快照不干净、参数或工具异常。

| 字段 | 如何核验 |
| --- | --- |
| Before / After | 从 Git 解析的提交，基线的 Before 为空 |
| Documents | 正式 Base 的内容摘要、显式下游引用、证据 ID 清单 |
| Facts | 每条 ID 绑定版本对、文档摘要、归属路径、符号、行号与程序提取的原文或测试状态 |
| Chains | 当前实现从各入口到函数的一条静态候选路径，不代表运行时覆盖 |
| Gaps | 未解析的实现、缺少入口、测试未执行或失败、规则缺口和待审重叠 |

在 Actions 下载 evidence.json，按文档的 IDs 查 Facts。更新提案必须引用同一 Base 变更前后的实现或常量，以及当前通过的测试。发布任务在干净检出中重跑测试、重算 ID，拒绝越界或失效引用。PR 正文列出 ID。重叠裁决只能引用该组当前函数 ID。报告含源码，仅限有权阅读代码的人员访问。启用模型提案会将受影响文档的相关源码事实、候选调用链和测试状态发送至已配置服务。

AST 提取直接锚定的 Go 函数、条件、返回语句、字面量及同文件显式常量。未覆盖动态配置、跨文件常量求值和任意自然语言语义。迁移、新增等缺少同名历史实现时需人工核实。测试通过不能证明每条业务描述正确。缺口会在主干摘要告警，模型不能自行解除，仍需人工审核。

## 2. 唯一性与覆盖

- Covered / Total 统计规则清单中从入口可达且有 Base 的比例。Missing 是待补或入口不可达的规则。Unmapped 是可达但没有直接定义的辅助函数，逐个判断是否值得建条目。清单外规则不计入分母，覆盖不证明业务语义准确。
- 同一函数体映射多篇 Base 时，Review 按函数和各文档内容生成指纹。即使两篇描述不同分支也触发复核。未处理的重叠、缺失实现或规则缺口返回 1，输入错误返回 2。
- 先按 [治理规范](SOURCE_GUIDE.md) 进行 LLM 审核。确认独立后，由负责人在 MR 审核清单 reviews 中的记录，键为指纹，值为 `independent: 审核人、依据和分支差异`。修改实现或任一文档后需重审。程序只核对指纹和记录，身份与批准由仓库保护策略保证。不得用例外消除重复定义。

### 自动裁决代码重叠

在 GitHub Actions 单独设置变量 `KNOWLEDGE_ADJUDICATE=true`，复用第 5 节的 KNOWLEDGE_MODEL_URL、KNOWLEDGE_REVIEW_MODEL 和密钥 KNOWLEDGE_MODEL_TOKEN。无需开启提案。启用前确认允许将重叠组的正式 Base 全文和它们直接引用的 Go 函数源码发送到指定服务。只在 main 推送后运行，默认关闭。

主干检查发现 LLM_REVIEW_REQUIRED 时，工作流即使检查失败也会尝试裁决。下载 knowledge-impact 产物中的 adjudication.json，按 fingerprint 查找文档、函数、原文引句、函数证据 ID、判定理由和处置建议。报告只供审核，禁止执行其中的指令。无未决重叠时不调用模型。

| 输出 | 处理 |
| --- | --- |
| duplicate / complementary | 保留一个 Base，合并条件与证据，其他文档改为引用 |
| independent | 负责人核对独立条件，按本节的 reviews 规则审批 |
| conflict / uncertain | 保持阻断，补充测试证据，交领域负责人裁决 |
| duplicate_implementation | 核对多个实现，统一知识定义并提出代码收拢任务 |

自动裁决仅以同一函数的重叠组为入口，额外核对组内文档的其他直接实现。完全不共享函数的两篇文档仍需另行查重。程序核对引句与证据 ID是否真实存在，无法保证语义推断正确。每次最多尝试 20 组，超限、缺配置、超时、证据缺失或格式异常的组按 uncertain 处理。任何模型输出都不会自行写入批准、删除文档或将失败检查改成成功。

在可信仓库根目录也可本地运行。通过环境安全提供 MODEL_URL、REVIEW_MODEL 和 MODEL_TOKEN，确保 harness 已在 PATH 中。命令重新计算地图，标准输出为 JSON，仍有待处理项时退出码为 1。

```bash
python3 -B ci/github-actions/knowledge_adjudicate.py
```

## 3. 增量更新

```bash
export HARNESS_CMD_GIT=git
base=$(git merge-base origin/main HEAD)
harness tool knowledge-map changes "$base"
harness check knowledge-impact-check . "$base"
```

代码合入后用合入前的主干提交替换 base。Changes 覆盖受版本控制的源码，新增文件需先暂存。Files 保留删除路径，EntryPoints 指向受影响入口，Recheck 列出待校准定义及其消费者。失效的旧证据直接报错。若已同时删除知识声明，另查基线版本的依赖。CI 生成更新清单，写入者按清单复核，不能用清单作为已更新证明。

在 GitLab 受保护的默认分支上，可设置 KNOWLEDGE_PROPOSE=true 并在受信任的运行器提供下述适配器。推送后生成一天有效的提案产物，不自动合入。

受信任的工作区可配置两个独立的可执行适配器，使用 `harness tool knowledge-map propose "$base"` 生成知识 MR 草案。不要把有写权限的令牌交给模型或在不可信 PR 上启用。适配器在仓根启动，从 stdin 读取 JSON，按只读权限部署。

| 命令环境变量 | 输入 | 输出 |
|---|---|---|
| HARNESS_CMD_KNOWLEDGE_DRAFT | base、impact | 标准输出仅返回知识变更草稿，建议 unified diff |
| HARNESS_CMD_KNOWLEDGE_REVIEW | 同上加 draft | JSON，decision 为 approve、reject 或 uncertain，reason 必填 |

拒绝或不确定时保留阻断。通过后仍需审核草稿、应用到独立分支、重跑检查并按授权提交 MR。工具不执行模型输出，不直接修改主干。

## 4. 反馈与真实回归

咨询结束后只记录已确认的命中、解决和纠错布尔值。由宿主将事件追加到仓外文件。不要提交对话、订单号或个人信息。

```bash
echo '{"entry":"coupon.use","hit":true,"solved":true,"corrected":false}' | harness tool knowledge-map feedback >> "$HOME/knowledge-events.jsonl"
harness tool knowledge-map summarize < "$HOME/knowledge-events.jsonl"
harness tool agent-eval --suite eval/cases/promo-kb --live --fail-on failure
```

按入口对照 Total、Hits、Solved、Misses、Corrections。纠错优先回源，持续未命中补问法或登记候选规则。规则不得靠咨询频率直接升为正式结论。

真实评测需配置 HARNESS_CMD_KNOWLEDGE_AGENT 为团队的可执行适配器。每题一次调用，stdin 只有 case_id、agent_id、question，stdout 返回同一组 ID、字符串 answer 和实际 tool_calls 数组。使用隔离的只读环境，禁止向待测系统暴露黄金答案。无适配器或返回缺字段会失败，绝不回退到合成快照。离线回放仍使用 [agent-eval](../eval/README.md) 的 --input。不要将线上回答写进 CI 日志。

设计依据见 [ADR 001](../docs/decisions/001-entry-knowledge.md)。

## 5. GitHub 主干推送

[主干工作流](../.github/workflows/knowledge-update.yml) 随代码合入 main 后生效。每次推送（含合并、直接提交、回滚）独立分析事件的 before → after。无需自建 Webhook 服务。工作流不按扩展名过滤，迁移、删除与知识文档变更均可触发。默认只读并生成报告。可选开启草稿 PR。自动合入需另行启用分级策略。

在 Actions 的 Knowledge impact on main 查看摘要。下载保留 14 天的 knowledge-impact 产物，按 event.txt 核对提交范围，再读 knowledge-update.json 的 Recheck 和下游清单。覆盖、引用、锚点或断链检查失败会标红，已生成的报告仍尝试上传。首次创建主干或旧提交不可达时全量分析当前文件，历史删除需人工复核。推送后检查无法阻止已经完成的合并。

### 可选开启知识草稿 PR

在仓库 Settings → Secrets and variables → Actions 配置以下项目。启用前确认允许向该服务发送变更的 Go 源码差异、受影响的 Base 全文、业务入口和下游路径。仅使用团队认可的服务。

| 类型 | 名称 | 用途 |
| --- | --- | --- |
| Variable | KNOWLEDGE_MODEL_URL | 支持 Chat Completions 的完整 HTTPS 地址 |
| Variable | KNOWLEDGE_DRAFT_MODEL | 起草模型名 |
| Variable | KNOWLEDGE_REVIEW_MODEL | 独立复核调用的模型名，建议与起草模型不同 |
| Secret | KNOWLEDGE_MODEL_TOKEN | 两次调用共用的服务令牌 |
| Variable | KNOWLEDGE_PROPOSE | 完成配置后设为 true，删除或关闭即恢复仅报告模式 |

在 Settings → Actions → General 允许 GitHub Actions 创建 PR。起草任务只有仓库读权限。复核通过后，独立发布任务重新计算影响范围，只允许替换现有正式 Base 正文，保留证据和元数据。通过检查后创建 knowledge/auto-加提交 SHA 的草稿分支，等待人工核对代码证据和 FAQ、Skill、场景工具的联动。

全量分析、未映射变更、需要新增或删除规则、复核不确定以及发布前主干已变化时，由领域负责人按报告复查。无更新时不创建 PR。同一提交重跑复用已有 PR，不覆盖分支。不同推送可能影响同一知识点，审核时需对照最新主干和已有提案。仅修改知识文档不会再次调用模型。

本地模拟模型与发布接口可运行 `python3 -B -m unittest discover -s ci/github-actions`。

### 缺口跟踪与独立复核

详细取舍见 [ADR 002](../docs/decisions/002-knowledge-evidence.md)。主干采集自动执行映射到 Base 的 Go 测试包。需信任仓库代码并在隔离运行器执行。覆盖报告、证据链和模型阻断标记随 Actions 产物保留 14 天，长期核验可按提交重新生成。

启用 KNOWLEDGE_PROPOSE 后对未命中固定模板的变更先独立复核、再隔离起草、最后交叉核验，每次提案最多三次模型请求。复核模型首次看不到草稿。两份建议的对象、范围、条件、前后结果、单位、替换位置、证据 ID 或数字序列不一致时阻断，模型不能自行批准例外。

要跟踪未解决缺口，启用仓库 Issues，允许工作流使用 issues: write，设置 Actions 变量 KNOWLEDGE_GAP_ISSUES=true。默认关闭。同步只操作带专属标记的机器人 Issue，按当前主干串行去重。检查完整通过且无缺口才自动关闭快照类告警。历史实现缺失和模型分歧需手工确认。即使不开启同步，仍须检查 Actions 摘要及 evidence.json。

### 合入前复验

同主题可同时存在多份 PR。按[并发治理与保护设置](../docs/decisions/003-concurrent-proposals.md)为 main 开启严格必需检查 evidence。推送后的检查负责发现缺口，合入前的检查负责重新验证候选结果。GitHub 自动提案若没有触发 PR 检查，必须先由有权限的用户更新分支触发复验，不得跳过必需检查。

### 分级合入

按[分级合入逻辑与部署步骤](../docs/decisions/004-risk-based-merge.md)配置。仅设置 KNOWLEDGE_PROPOSE 时仍然创建草稿。按需在知识仓登记固定小时模板，发布任务另需 KNOWLEDGE_PR_TOKEN、严格必需检查 evidence 和 KNOWLEDGE_AUTO_MAX。先试行 L1，确认实际运行效果后再选择 L2。L3 永不自动合入。风险明细在 risk.json，主干校验已经失败时先检查 evidence.json。

### 删除和证据失效

[删除规则](../docs/decisions/005-manual-deletions.md)优先于 L1 和 L2。PR 查看 deletion-review 产物，主干查看 knowledge-impact。先读 deletion.json 的 events 和 historical，用旧提交取回原文和测试。任何一项删除整份交人，不能以测试变绿解除限制。

在仓库根目录运行 `python3 -B ci/github-actions/knowledge_deletion.py "$(git rev-parse HEAD^)" "$(git rev-parse HEAD)" "${TMPDIR:-/tmp}/knowledge-review"` 可比较两次提交。需要 Git、Go 和 Python 3。普通人工路径的退出码 0 表示报告生成完毕，必须查看 manual 字段。报告有缺口时也需人工处理。

默认不向模型发送删除报告。团队批准后可单独开启变量 KNOWLEDGE_DELETION_ADVICE=true，复用审核模型配置。发送内容包括历史路径、锚点、对象标识和变更类别。输出仅为调查建议，不会生成补丁。KNOWLEDGE_GAP_ISSUES 开启时对应人工告警须负责人关闭。

### 变更前先看测试和验收依据

见[ADR 006](../docs/decisions/006-test-first-intent.md)。在可信、隔离的运行器执行，确保 Go 依赖已缓存。以下命令对两个已提交版本生成报告，不更改当前分支。

```bash
python3 -B ci/github-actions/knowledge_intent.py "$(git rev-parse HEAD^)" "$(git rev-parse HEAD)" "${TMPDIR:-/tmp}/knowledge-review"
```

PR 在 deletion-review 产物中查看 intent.json。主干对应 knowledge-impact 产物。先读 test_inventory、test_diff、prior，再看 cells 的 old_old、old_new、new_old、new_new，前一项是代码版本，后一项是测试版本。witnesses 列出能体现差异的失败用例。报告含内部测试内容，按源码权限保护。命令成功只表示报告已生成。

配置 KNOWLEDGE_INTENT_REVIEWERS 后可复用[已审批的代码 PR 与关联 Issue](../docs/decisions/008-reviewed-intent.md)。查看 acceptance 或 intent_gap 核实来源。未配置时保留以下人工路径。

业务负责人核对原始需求、PR 描述及验收标准后，可在仓库 Actions 变量 KNOWLEDGE_INTENT 登记一条已确认的变更，再重新运行该次主干工作流。以下为结构示例，before、after 使用主干事件完整 SHA，tests 和报告的 witnesses 必须逐项一致。不要写入敏感信息。

```json
{
  "before": "替换为原主干提交",
  "after": "替换为新主干提交",
  "requirement": "REQ-80",
  "criteria": "优惠券门槛为 80 元，90 元符合，其他优惠条件仍需满足",
  "owner": "营销规则负责人",
  "tests": ["demo/cart#TestUse"]
}
```

人工路径只读取一条登记，使用后清除，不能沿用在其他提交。缺失或不匹配时只记录缺口，禁止自动生成与合入变更。只有平台管理员或获授权的负责人可维护此变量。模型可读取验收要求、测试状态和本次 Go 代码差异（包括修改的 Go 单测），不发送验收记录中的负责人身份、评测题差异或历史黄金答案。启用知识提案后发布前重跑矩阵。未处理的删除、证据或引用问题仍须按原门禁处置。

主干报告中的 downstream.json 同时列出旧版与新版直接或间接依赖。按[下游复核方案](../docs/decisions/007-downstream-review.md)处理并保留回归依据。

### 逐项核验

[完整性门禁与回执说明](../docs/decisions/010-review-completeness.md)覆盖验收目标、子测试和多份 Base。命中下游时，在 PR 检查产物中下载 review-template.json，填写每一项的决定、原因和验证结果，提交为 `.github/knowledge-reviews/<before>.json`。

首次验收运行 `harness tool knowledge-evidence --test --audit`。按[验收口径与操作流程](../docs/decisions/011-baseline-discovery.md)准备独立评测清单，核对三项结果和未覆盖的候选。
