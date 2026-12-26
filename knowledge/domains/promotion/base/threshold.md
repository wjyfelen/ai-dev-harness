---
type: base
domain: promotion
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/order.go#CountsForThreshold l.Source == SourceCart"
  - test: "examples/promo-engine/promo_test.go#TestEligible 赠品对门槛的影响"
owner: maintainers
updated_at: "2026-12-26"
verify_before_use: "核对实际订单行来源、适用品类和活动配置"
tags: ["赠品", "加价购", "套餐", "凑单"]
anchors: ["FUNC:CountsForThreshold"]
---

# 订单行门槛资格

## AI 使用摘要

先核对订单行来源。只有买家直接加购的购物车行具有门槛资格，赠品、加价购和套餐拆分行都排除。活动还可进一步限制适用品类。

## 规则与证据

`CountsForThreshold` 只判断来源。不能从订单总价或商品单价反推资格。优惠券、赠品和加价购复用这一判定。优惠券最终可用性见[使用资格](../../coupon/base/eligibility.md)。
