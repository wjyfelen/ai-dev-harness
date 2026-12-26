---
type: base
knowledge_refs:
  - knowledge/domains/promotion/base/allocation-refund.md
  - knowledge/domains/promotion/base/threshold.md
  - knowledge/domains/promotion/base/stacking.md
domain: combo
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/combo.go#ExpandCombo 套餐价按原价占比拆到每个组件，每个组件一行，之和精确等于套餐价"
  - test: "examples/promo-engine/promo_test.go#TestExpandCombo 拆分之和等于套餐价、每个组件一行且数量计 1，套餐价高于原价总和时报错"
  - test: "examples/promo-engine/promo_test.go#TestCouponsSkipPromotionLines 套餐行与加价购行不分到券优惠"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——套餐的组成与套餐价。不必核——拆价口径"
tags: ["套餐", "组合", "捆绑价", "拆价", "单退"]
anchors: ["FUNC:ExpandCombo"]
---

# 套餐价怎么拆到每个组件、单退一个组件退多少

## AI 使用摘要

- **适用场景**：「套餐里只退一个组件退多少」「套餐能不能再用券」
- **关键入口**：`examples/promo-engine/combo.go` 的 `ExpandCombo`
- **关键规则**：🔴 **套餐优惠（原价总和减套餐价）按各组件原价占比分摊**，每个组件拆成一行，各行之和精确等于套餐价，没有尾差丢失
- **使用前必须核对**：套餐组成与套餐价

## 规则

- 套餐价不能高于各件原价之和
- 套餐优惠按原价占比分摊到每个组件，规则与订单级优惠分摊相同，余数给原价最高的组件
- 每个组件拆成一行，不按件数再拆：数量计 1，价格是这个组件分到的全部金额（套餐里两份薯条也只是一行），避免按单价再除时丢失零头
- 拆出的行标记为套餐行：参与范围见[订单行门槛资格](../../promotion/base/threshold.md)和[叠加规则](../../promotion/base/stacking.md)
- 单退按组件行退，退的就是这个组件拆出来的金额，见 [部分退款](../../promotion/base/allocation-refund.md)

## 证据

- `ExpandCombo` 用 `Allocate` 分摊套餐优惠，再把每个组件转成一行
- `TestExpandCombo`：汉堡 500 分加两份薯条各 200 分，套餐价 777 分，拆出两行（两份薯条合为一行、数量计 1），之和为 777 分；套餐价高于原价总和时报错
