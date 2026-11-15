---
type: base
domain: coupon
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/template.go#TransitionTemplate 模版全部合法迁移与「创建人不能自审」"
  - code: "examples/promo-engine/template.go#Editable 只有草稿能改内容"
  - code: "examples/promo-engine/template.go#Issue 只有已生效且未过期的模版能发券，按用户幂等"
  - test: "examples/promo-engine/template_test.go#TestTemplateLifecycle 从草稿到终止的完整流转与自审被拒"
  - test: "examples/promo-engine/template_test.go#TestEditableOnlyAsDraft 各状态能否编辑"
  - test: "examples/promo-engine/template_test.go#TestIssue 发券、重试、发完、各状态不发券"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——某个模版当前的状态、创建人与审批人、剩余发放数量。不必核——状态机与审批规则"
tags: ["券模版", "批次", "审批", "自审", "暂停", "终止", "发券", "领券"]
anchors: ["FUNC:TransitionTemplate", "FUNC:Issue"]
---

# 券模版的状态怎么流转：审批、暂停、终止、发券

## AI 使用摘要

- **适用场景**：「券建好了为什么领不到」「为什么不能自己审批」「已上线的券能不能改面额」「暂停后已领的券还能用吗」
- **关键入口**：`examples/promo-engine/template.go` 的 `TransitionTemplate`（模版状态机）、`Issue`（发券）
- **关键规则**：🔴 **创建人不能审批自己建的模版**，必须换一个人审批；**只有草稿能改内容**，审批过的模版要改就新建一个
- **使用前必须核对**：模版当前状态、创建人与审批人、剩余发放数量

## 两套状态机的分工

| | 券模版（本篇） | 用户券（[lifecycle.md](lifecycle.md)） |
|---|---|---|
| 是什么 | 运营建的那张券：面额、门槛、范围、有效期、发放总量 | 发到某个人手里的一张 |
| 管什么 | **能不能发** | **能不能用、用在哪个订单** |
| 谁来推动 | 运营：提交、审批、暂停、终止 | 买家下单、支付结果、退款、到期 |

## 规则

```mermaid
stateDiagram-v2
    [*] --> 草稿
    草稿 --> 待审批: 提交
    待审批 --> 草稿: 驳回
    待审批 --> 已生效: 另一人审批通过
    已生效 --> 已暂停: 暂停发放
    已暂停 --> 已生效: 恢复发放
    已生效 --> 已终止: 终止
    已暂停 --> 已终止: 终止
    已终止 --> [*]
```

- **四眼原则**：审批人必须不是创建人，自己审批直接拒绝；审批通过时记录审批人
- **只有草稿能改**：提交之后内容冻结，审批人看到的就是最终发出去的；被驳回回到草稿才能再改
- **已终止没有出路**：想再发，新建一个模版
- **暂停和终止只管「还发不发」**：已经发到用户手里的券不受影响，仍按用户券自己的状态和有效期使用；要收回已发的券，对用户券做作废
- **发券条件**：模版已生效、当前时间早于结束时间、发放数量还有剩余
- **发券幂等，一人一张**：按「模版 + 用户」扣发放数量，同一用户重试拿到的是同一张券，不会多扣；发完返回「已发完」，不会超发（扣减语义见 [库存与预算](../../promotion/base/stock-budget.md)）

## 证据

- `TransitionTemplate` 用一张迁移表定义全部合法迁移，审批事件额外比较操作人与创建人
- `Issue` 先检查状态与时间，再按「模版号/用户」调用 `Stock.Reserve`
- `TestTemplateLifecycle` 走完草稿 → 待审批 → 驳回 → 再提交 → 自审被拒 → 他人审批 → 暂停 → 恢复 → 终止 → 终止后无法恢复；`TestIssue` 覆盖重试不重复扣、发完、草稿 / 暂停 / 终止 / 过期都不发
