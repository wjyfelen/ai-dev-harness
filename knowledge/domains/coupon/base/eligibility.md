---
type: base
knowledge_refs:
  - knowledge/domains/coupon/base/lifecycle.md
  - knowledge/domains/promotion/base/threshold.md
domain: coupon
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/eligibility.go#Eligible 判定顺序与每个原因的条件"
  - code: "examples/promo-engine/eligibility.go#inScope 品类判断"
  - code: "examples/promo-engine/eligibility.go#anyInScope 范围判断"
  - test: "examples/promo-engine/promo_test.go#TestEligible 每个原因各有一个用例"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——这张券模版的有效期、门槛、适用品类（运营随时改）。不必核——判定顺序与原因含义"
tags: ["券不可用", "不能用券", "门槛", "适用范围", "有效期"]
anchors: ["FUNC:Eligible"]
---

# 优惠券使用资格

## AI 使用摘要

`Eligible` 返回首个不满足的条件。先核对券状态和模版配置。金额范围见[订单行门槛资格](../../promotion/base/threshold.md)。

## 规则

按顺序检查，报告**第一个**不满足的原因：

| 顺序 | 原因 | 含义 |
|---|---|---|
| 1 | 券不在可用状态 | 已被锁定、已核销、已过期或已作废 |
| 2 | 还没到生效时间 | 当前时间早于开始时间 |
| 3 | 已过有效期 | 当前时间不早于结束时间（结束时刻本身已不可用） |
| 4 | 不在适用范围 | 订单里没有任何商品属于券的适用品类 |
| 5 | 没有可抵扣金额 | 适用品类的商品都是赠品等没有门槛资格的商品 |
| 6 | 未达门槛 | 满减券：适用范围内、有门槛资格的商品小计低于门槛 |

排查时先问清楚是哪一条，再去核对那一条依赖的取值；不要从「订单总额」直接推断门槛满没满。

## 证据

`TestEligible` 覆盖失败原因及边界。
