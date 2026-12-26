---
name: coupon-refund-example
description: 核对退款后用户券是否应退回的示例流程，仅用于演示业务依赖。
knowledge_refs:
  - knowledge/domains/coupon/base/lifecycle.md
---

# 退款后查券

1. 确认退款结果，取得退款完成时间、用户券状态、有效期和对应订单。缺失数据时列出待核项。
2. 读取[用户券生命周期](../../knowledge/domains/coupon/base/lifecycle.md)，按退款发生时的条件检查状态迁移。
3. 对比实际状态与预期，报告差异和依据。未核实的状态不做承诺，不执行退券操作。
