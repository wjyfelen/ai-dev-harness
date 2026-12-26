---
type: base
knowledge_refs:
  - knowledge/domains/promotion/base/threshold.md
domain: coupon
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/calc.go#CouponDiscount 三种券的计算、向下取整、封顶、不超过基数"
  - test: "examples/promo-engine/promo_test.go#TestCouponDiscount 每条规则一个用例"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——券模版的面额、折扣率、封顶值。不必核——计算口径"
tags: ["优惠金额", "满减", "折扣", "封顶", "舍入", "少一分钱"]
anchors: ["FUNC:CouponDiscount"]
---

# 优惠金额怎么算：满减、折扣、封顶、舍入

## AI 使用摘要

- **适用场景**：「折扣券为什么少了一分钱」「满减到底减多少」「为什么只减了 X」
- **关键入口**：`examples/promo-engine/calc.go` 的 `CouponDiscount`
- **关键规则**：🔴 **折扣向下取整到最小货币单位**，宁少给一分不多给一分；这是「少一分钱」的原因，不是 bug
- **使用前必须核对**：模版面额、折扣率、封顶值

## 规则

金额一律用最小货币单位（分）的整数存储与计算，不用浮点数。

| 券类型 | 优惠金额 |
|---|---|
| 直减券 | 面额 |
| 满减券 | 可计门槛的金额达到门槛时为面额，否则为 0 |
| 折扣券 | 基数 × 折扣率，向下取整；有封顶时不超过封顶值 |

任何券的优惠都**不超过计算基数**，应付金额不会变成负数。计算基数按适用范围和[门槛资格](../../promotion/base/threshold.md)确定；多张券叠加时，后一张的基数是前面的券分摊之后剩下的金额，见 [叠加规则](../../promotion/base/stacking.md)。

## 证据

- `CouponDiscount` 对折扣券用整数除法向下取整，再与封顶值、基数取较小值
- `TestCouponDiscount`：999 分打 85 折得 149 分优惠（不是 149.85）；50% 折扣封顶 300 分；面额大于基数时只减到 0
