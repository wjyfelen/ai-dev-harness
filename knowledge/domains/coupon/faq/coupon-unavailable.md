---
type: faq
knowledge_refs:
  - knowledge/domains/coupon/base/eligibility.md
  - knowledge/domains/coupon/base/lifecycle.md
  - knowledge/domains/promotion/base/threshold.md
domain: coupon
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/eligibility.go#Eligible 判定顺序与每个原因的条件"
  - test: "examples/promo-engine/promo_test.go#TestEligible 每个原因各有一个用例"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——这张券模版的有效期、门槛、适用品类（运营随时改）。不必核——判定顺序与原因含义"
tags: ["券不可用", "不能用券", "门槛", "适用范围", "有效期"]
anchors: ["FUNC:Eligible"]
---

# 这张券为什么用不了

## AI 使用摘要

「满了为什么还用不了」先按[使用资格](../base/eligibility.md)核对返回原因。锁券时查[生命周期](../base/lifecycle.md)，金额不符时按[门槛资格](../../promotion/base/threshold.md)和券适用品类重算。核对实际券配置、订单行来源及金额，缺信息时明确列出缺项。

## 回答方式

给出首个失败原因、相关金额与证据。例如反馈订单 120 元，其中赠品标价 40 元，先确认另外 80 元是否都在适用范围，再和券门槛比较。
