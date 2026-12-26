---
type: base
domain: promotion
status: OFFICIAL
confidence: high
source_env: [code, test]
evidence:
  - code: "examples/promo-engine/stock.go#Release@Stock 归还预留库存"
  - code: "examples/promo-engine/stock.go#Reserve@Stock 不足即失败、同一键幂等"
  - test: "examples/promo-engine/promo_test.go#TestStockNeverOversells 100 个并发抢 10 份不超发，重复归还只还一次"
owner: maintainers
updated_at: "2026-11-13"
verify_before_use: "必核——当前剩余库存与预算（随时变化）。不必核——扣减与归还的语义"
tags: ["库存", "预算", "超发", "并发", "幂等", "防超卖"]
anchors: ["FUNC:Reserve", "FUNC:Release"]
---

# 券、赠品、预算会不会超发

## AI 使用摘要

- **适用场景**：「券会不会发超」「赠品送完了怎么办」「重试会不会扣两次」
- **关键入口**：`examples/promo-engine/stock.go` 的 `Reserve` / `Release`
- **关键规则**：🔴 **扣减是「剩余不足就整体失败」的条件扣减，且按业务键幂等**：同一个键重复扣只扣一次，重复归还只还一次
- **使用前必须核对**：当前剩余量

## 规则

- 券的发放数量、赠品数量、营销预算都按同一套语义管理
- 扣减：剩余不少于需求才扣，否则一份都不扣；库存永远不为负
- 幂等：每次扣减带唯一的业务键（如「订单号/活动号」），重复请求返回成功但不重复扣
- 归还：按同一个键归还，只还一次
- 示例是进程内实现；真实系统要由存储保证同样的语义，例如带条件的扣减（剩余不少于需求时才扣）加唯一键

## 证据

- `Reserve` 在锁内检查键是否已扣、剩余是否足够；`Release` 删除键后才加回
- `TestStockNeverOversells`：100 个并发请求抢 10 份，恰好 10 个成功、剩余为 0；同一键归还两次只还一次
