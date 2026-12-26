---
type: faq
knowledge_refs:
  - knowledge/domains/coupon/base/lifecycle.md
  - knowledge/domains/promotion/base/stacking.md
domain: coupon
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/eligibility.go#Eligible 判定顺序与每个原因的条件"
  - code: "examples/promo-engine/order.go#CountsForThreshold 只有买家自己加购的商品计入门槛"
  - test: "examples/promo-engine/promo_test.go#TestEligible 每个原因各有一个用例"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——这张券模版的有效期、门槛、适用品类（运营随时改）。不必核——判定顺序与原因含义"
tags: ["券不可用", "不能用券", "门槛", "适用范围", "有效期"]
anchors: ["FUNC:Eligible", "FUNC:CountsForThreshold"]
---

# 这张券为什么用不了

## AI 使用摘要

- **适用场景**：「这张券为什么不能用」「券显示不可用」「满了还是用不了」
- **关键入口**：`examples/promo-engine/eligibility.go` 的 `Eligible`，返回第一个不满足的原因
- **关键规则**：🔴 **赠品、加价购、套餐拆出来的商品不计入门槛**。最常见的误会是「订单总额明明够了」——总额里含赠品或加价购，可计门槛的金额其实不够
- **使用前必须核对**：券模版的有效期、门槛、适用品类当前取值

## 规则

按顺序检查，报告**第一个**不满足的原因：

| 顺序 | 原因 | 含义 |
|---|---|---|
| 1 | 券不在可用状态 | 已被锁定、已核销、已过期或已作废 |
| 2 | 还没到生效时间 | 当前时间早于开始时间 |
| 3 | 已过有效期 | 当前时间不早于结束时间（结束时刻本身已不可用） |
| 4 | 不在适用范围 | 订单里没有任何商品属于券的适用品类 |
| 5 | 没有可抵扣金额 | 适用品类的商品都是赠品等非买家加购的商品 |
| 6 | 未达门槛 | 满减券：适用范围内、买家加购商品的小计低于门槛 |

排查时先问清楚是哪一条，再去核对那一条依赖的取值；不要从「订单总额」直接推断门槛满没满。

## 证据

- `Eligible` 的分支顺序就是上表顺序；`CountsForThreshold` 把来源不是购物车的行排除在门槛之外
- `TestEligible` 覆盖了全部原因，其中「赠品不计入门槛」与「只有赠品在范围内」各有一个用例
