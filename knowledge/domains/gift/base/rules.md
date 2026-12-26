---
type: base
knowledge_refs:
  - knowledge/domains/promotion/base/threshold.md
domain: gift
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/gift.go#giftQualifies 赠品触发条件"
  - code: "examples/promo-engine/gift.go#ApplyGift 达到条件且能扣到库存才加赠品行"
  - test: "examples/promo-engine/promo_test.go#TestGift 满额送、买指定商品送、每单一份、送完不送"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——赠品活动的门槛、指定商品、剩余库存。不必核——触发与扣减规则"
tags: ["赠品", "满赠", "买赠", "没送赠品"]
anchors: ["FUNC:ApplyGift"]
---

# 赠品什么时候送、送几个、送完了怎么办

## AI 使用摘要

- **适用场景**：「为什么没送赠品」「满两倍门槛能送两份吗」
- **关键入口**：`examples/promo-engine/gift.go` 的 `ApplyGift`
- **关键规则**：🔴 **赠品送完时订单照常成交，只是不送**；不会因为赠品没库存而下单失败
- **使用前必须核对**：活动门槛、指定商品、剩余赠品库存

## 规则

- 触发条件二选一：设置了指定商品时，购物车里有该商品即满足；否则可计门槛的金额达到门槛即满足
- **每单只送一份**，超过门槛多少倍都一样
- 赠品以 0 元加入订单，标记为赠品行；参与范围见[订单行门槛资格](../../promotion/base/threshold.md)
- 同一订单重复计算不会重复扣赠品库存（按「订单号/活动号」幂等）

## 证据

- `ApplyGift` 先判断条件，再按订单号和活动号扣库存，扣不到就原样返回订单
- `TestGift` 覆盖满额触发、指定商品触发、同一订单重复计算只扣一份、送完后其他订单不送、未达门槛不送
