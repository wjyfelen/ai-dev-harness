---
type: base
domain: coupon
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/coupon.go#Transition 全部合法的状态迁移与退款时的过期判断"
  - code: "examples/promo-engine/coupon.go#Lock 同一订单重复锁券是幂等的"
  - test: "examples/promo-engine/promo_test.go#TestTransition 每条迁移与两条非法迁移"
  - test: "examples/promo-engine/promo_test.go#TestLockIsIdempotentAndOwned 重复锁券与跨订单操作"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——某张用户券当前的状态与关联订单。不必核——状态机本身"
tags: ["券状态", "锁券", "释放", "核销", "退券", "支付失败"]
anchors: ["FUNC:Transition", "FUNC:Lock"]
---

# 用户券的状态怎么流转：锁券、释放、核销、退券

## AI 使用摘要

- **适用场景**：「支付失败券回来了吗」「退款后券还能用吗」「券被占用了」
- **关键入口**：`examples/promo-engine/coupon.go` 的 `Transition`（状态机）与 `Lock`（下单锁券）
- **关键规则**：🔴 **退款只在券仍在有效期内时退回可用；已过期则直接作废**，退款不会让一张过期券复活
- **使用前必须核对**：这张券当前状态、锁在哪个订单上

## 规则

本篇是**用户券**（某个人手里的一张）的状态机。券模版的审批、暂停、终止、发券见 [template-lifecycle.md](template-lifecycle.md)。

```mermaid
stateDiagram-v2
    [*] --> 可用
    可用 --> 已锁定: 下单锁券
    已锁定 --> 可用: 支付失败或超时释放
    已锁定 --> 已使用: 支付成功
    已使用 --> 可用: 退款且仍在有效期内
    已使用 --> 已作废: 退款但已过期
    可用 --> 已过期: 有效期结束
    可用 --> 已作废: 运营收回
```

- 状态机之外的迁移一律报错，例如已使用的券不能再锁、已过期的券不能释放
- **锁券幂等**：同一订单重复锁同一张券直接成功，下单重试不会失败；真实系统要靠条件更新（只在状态为可用时才改为锁定）保证同样的语义
- **券归属订单**：券被锁定或使用后，只有该订单能释放、核销或退回它，防止别的订单误操作

## 证据

- `Transition` 用一张迁移表定义全部合法迁移，退款时比较当前时间与结束时间决定退回还是作废
- `TestTransition` 覆盖每条迁移，`TestLockIsIdempotentAndOwned` 覆盖重复锁券与跨订单操作被拒
