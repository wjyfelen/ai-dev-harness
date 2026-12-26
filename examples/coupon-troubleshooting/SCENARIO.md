---
knowledge_refs:
  - knowledge/domains/coupon/base/lifecycle.md
  - knowledge/domains/promotion/base/stacking.md
---

# 优惠券不可用排查（场景化工具示例）

| 步骤 | 编排动作 | 变更后复核 |
|---|---|---|
| 1 | 调用取数工具查询券状态、关联订单和活动配置 | 取数异常时停止推断 |
| 2 | 对照[券生命周期](../../knowledge/domains/coupon/base/lifecycle.md)核对状态与订单归属 | 锁券和释放路径、状态解释 |
| 3 | 对照[叠加规则](../../knowledge/domains/promotion/base/stacking.md)核对订单行及计算顺序 | 可计金额的选择和排查顺序 |

使用真实订单时只返回所需的诊断结论和证据，不把订单明细写入共享文档。
