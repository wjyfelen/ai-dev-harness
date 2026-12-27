# ADR 003 · 同一知识点允许多个提案，合入前复验

## 原因与取舍

知识源唯一约束正式区。待定区允许不同 Agent 从不同入口独立调查、保留相互冲突的方案。Knowledge-Key 只用于检索。同一事件的重试仍复用已有自动 PR，不引入主题锁或版本计数器。不同来源可以各有一个分支。咨询可用 kb/faq/主题/提案号，旧分支继续可查。

## 合入协议

1. PR 事件检出 GitHub 构造的候选合并提交，验证主干和提案两个父提交。通过共同祖先区分主干侧变更和提案侧变更。Git 文本冲突由平台阻止。
2. 候选无净变更，或知识部分完全重复时，阻断并提示核实后关闭。存在其他有效贡献时保留它们。工作流不代替人关闭 PR。
3. 主干已经修改同篇知识时，即使修改不同行也重新取证。暂按保守策略处理其他 Go、知识、模块或场景依赖变更，也要求刷新。纯 README 变化可进入常规验证。自动分支额外保留生成提交作为证据起点，原实现变化时应重新生成，不能只合并主干消除旧版本提示。
4. 使用[证据链](002-knowledge-evidence.md)对候选树运行锚点、覆盖、重复、下游引用、链接、业务测试和回归评测。重复生成证据包检查稳定性。最后再次读取 main，前移则重新检查。语义冲突及证据缺口由负责人核实，静态检查无法证明所有自然语言结论。
5. A、B 同时通过后，A 先合入，B 的旧检查不再代表新主干。由严格分支保护拒绝旧结果；轮到 B 时更新其分支并复验。无需主动推送所有 Open PR。已刷新或手工变基的提案仍须审核变更后的业务含义。

## 部署边界

在 GitHub 的 main 分支保护中要求通过 PR 合入，选择必需检查 evidence，启用 Require branches to be up to date before merging，限制绕过，并在新提交时撤销过期批准。先让工作流成功运行，再将检查设为必需。CI 的最后一次版本读取与实际合入之间仍可能发生竞争，只有平台保护能在合入点阻止使用旧检查。请勿用同名检查替代本工作流。

支持队列的组织仓库可启用 Merge Queue，限制每批一份提案和构建并发为 1。merge_group 事件校验组合树和基线，不假设只有两个父提交。不要把队列组合树等同于单份 PR 的历史校验。个人账号仓库使用严格主干保护。参见 GitHub [分支保护](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches)和[队列说明](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue)。

## 验收

用真实临时 Git 分支覆盖同篇不同段落、同内容、无关文档前移、实现变更、自动分支刷新和候选版本不符。治理题 006、007 检查允许并行与证据过期后的拒绝行为。


## 后续决策

[ADR 004](004-risk-based-merge.md) 扩展了仅创建草稿的默认流程，明确可复算的 L1、隔离复核的 L2、转人工的 L3 以及合入时的授权边界。默认仍关闭自动合入。
