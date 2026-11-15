---
type: boundary
domain: coupon
status: OFFICIAL
confidence: medium
source_env: [code]
evidence:
  - code: "examples/promo-engine/coupon.go#Transition 券系统只维护券自己的状态，不改订单与支付"
  - code: "examples/promo-engine/stack.go#StackCoupons 券系统给出每张券的优惠与分摊，订单侧据此计价"
  - human: "maintainers 2026-11-13 确认边界划分作为示例口径"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "不必核——这是示例口径；接入自己的业务时按团队实际分工改写"
tags: ["边界", "归属", "该不该做"]
anchors: ["TOPIC:券系统边界"]
---

# 券系统管什么、不管什么

## AI 使用摘要

- **适用场景**：评估需求时判断「这个改动该落在券系统，还是订单 / 支付 / 商品」
- **关键入口**：状态机 `Transition`、叠加计算 `StackCoupons`
- **关键规则**：🔴 **券系统只算「优惠多少、分给哪一行」，不决定最终价格、不改订单、不发起退款**
- **使用前必须核对**：本条是示例口径，接入真实业务时以团队分工为准

## 规则

| 归券系统 | 不归券系统 |
|---|---|
| 券模版与用户券的状态 | 订单状态、支付状态 |
| 能不能用、为什么不能用 | 商品价格本身 |
| 优惠金额、叠加与互斥、分摊到每一行 | 最终应付金额的汇总与展示 |
| 券的库存与预算 | 退款金额的发起与打款（券系统只提供每行的分摊数据） |

## 证据

- `Transition` 只修改券对象自身的字段；`StackCoupons` 只返回每张券的优惠与逐行分摊，不修改订单
