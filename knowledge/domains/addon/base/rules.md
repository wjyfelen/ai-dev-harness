---
type: base
knowledge_refs:
  - knowledge/domains/promotion/base/threshold.md
domain: addon
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/addon.go#ApplyAddOn 门槛、限购与加购行标记"
  - test: "examples/promo-engine/promo_test.go#TestAddOn 按优惠价加购、未达门槛、超过限购、不计入门槛"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——活动门槛、优惠价、限购数量。不必核——订单行来源标记"
tags: ["加价购", "换购", "限购", "凑单"]
anchors: ["FUNC:ApplyAddOn"]
---

# 加价购怎么才能买、能买几件、能不能凑别的优惠

## AI 使用摘要

- **适用场景**：「加价购的商品能不能凑满减」「为什么加购不了」
- **关键入口**：`examples/promo-engine/addon.go` 的 `ApplyAddOn`
- **关键规则**：金额范围按[订单行门槛资格](../../promotion/base/threshold.md)判断。
- **使用前必须核对**：活动门槛、优惠价、限购数量

## 规则

- 可计门槛的金额未达到门槛 → 不能加购
- 加购数量必须在 1 到限购数量之间
- 加购行按优惠价入单，标记为加价购行；参与范围见[订单行门槛资格](../../promotion/base/threshold.md)

## 证据

- `ApplyAddOn` 先校验门槛再校验数量，加入的行来源标记为加价购
- `TestAddOn` 覆盖按优惠价加入、未达门槛报错、超过限购报错，以及加购后可计门槛的金额不变
