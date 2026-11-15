---
type: base
domain: promotion
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/allocate.go#Allocate 按权重分摊，余数给权重最大的一行"
  - code: "examples/promo-engine/allocate.go#RefundAmount 按件数比例退回实付金额"
  - test: "examples/promo-engine/promo_test.go#TestAllocateAddsUpExactly 分摊之和恒等于优惠总额"
  - test: "examples/promo-engine/promo_test.go#TestRefundAmount 部分退款金额"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——具体订单每行的分摊结果（下单时落库的值）。不必核——分摊与退款口径"
tags: ["分摊", "部分退款", "退多少", "余数", "尾差"]
anchors: ["FUNC:Allocate", "FUNC:RefundAmount"]
---

# 订单级优惠怎么分到每一行、部分退款退多少

## AI 使用摘要

- **适用场景**：「只退一件退多少钱」「为什么两件一样的商品优惠差了一分」
- **关键入口**：`examples/promo-engine/allocate.go` 的 `Allocate`、`RefundAmount`
- **关键规则**：🔴 **分摊的余数（尾差）全部给权重最大的一行**，所以金额相同的行之间可能差一分钱；各行之和永远等于优惠总额
- **使用前必须核对**：下单时实际落下来的每行分摊值，不要事后重算

## 规则

- 订单级优惠按各行金额占比分摊，每行向下取整，剩下的零头加到权重最大的那一行
- 部分退款退的是**实付**：该行金额减去它分到的优惠，再按退货件数占比计算，向下取整
- 分摊结果应在下单时保存。事后重算可能因为价格、规则变化得出不同的数

## 证据

- `Allocate` 先按比例整数除法，再把差额补到权重最大的行
- `TestAllocateAddsUpExactly` 用多组权重验证分摊之和恒等于总额；`TestRefundAmount`：900 分的行分摊 90 分优惠，退 1 件（共 3 件）退 270 分
