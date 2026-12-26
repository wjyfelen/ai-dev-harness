---
type: base
knowledge_refs:
  - knowledge/domains/promotion/base/threshold.md
  - knowledge/domains/coupon/base/eligibility.md
  - knowledge/domains/promotion/base/allocation-refund.md
  - knowledge/domains/coupon/base/calculation.md
domain: promotion
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/stack.go#eligibleWeights 折扣权重"
  - code: "examples/promo-engine/stack.go#StackCoupons 同组互斥、按顺序在剩余基数上计算"
  - test: "examples/promo-engine/promo_test.go#TestStackCoupons 同组只用第一张、第二张用剩余基数"
  - test: "examples/promo-engine/promo_test.go#TestStackNeverExceedsOrder 叠加总额不超过订单金额"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——每张券模版所属的互斥组、券的使用优先顺序（运营配置）。不必核——计算顺序与互斥机制"
tags: ["叠加", "互斥", "计算顺序", "优先级", "多张券"]
anchors: ["FUNC:StackCoupons"]
---

# 多个优惠先算哪个、能不能叠加

## AI 使用摘要

- **适用场景**：「两张券能一起用吗」「为什么只用上了一张」「叠加后为什么比预期少」
- **关键入口**：`examples/promo-engine/stack.go` 的 `StackCoupons`
- **关键规则**：🔴 **后一张券按前一张分摊后剩下的金额计算，不按原价算**；所以「九折 + 满减」的结果取决于先后顺序
- **使用前必须核对**：券模版的互斥组与优先顺序

## 规则

1. **计算顺序**：先算商品级（套餐拆价），再加赠品与加价购的行，最后算订单级的券，每一步都基于买家此刻实际要付的价格。参考实现里这个顺序由 `Stage` 定义、由调用方按顺序调用，`StackCoupons` 只负责最后一步
2. **互斥**：同一互斥组里的券只用第一张可用的；不同组、或不属于任何组的券可以叠加
3. **剩余基数**：每张券算完就把优惠分摊到各行，下一张券的计算基数是各行剩下的金额
4. **兜底**：叠加的优惠总额不超过订单金额，应付不会为负
5. 按[订单行门槛资格](threshold.md)及券适用品类筛选抵扣行。

## 证据

- `StackCoupons` 维护每行的剩余金额，按传入顺序逐张计算，用 `used` 记录已占用的互斥组
- `TestStackCoupons`：同组两张只用第一张；食品 10% 折扣按第一张分摊后的 850 分计算，得 85 分
- `TestStackNeverExceedsOrder`：两张各减 80 分的券叠加在 100 分订单上，总共只减 100 分
