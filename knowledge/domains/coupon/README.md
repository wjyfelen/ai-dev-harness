# coupon —— 优惠券

一张券 = **模版**（面额、门槛、适用范围、有效期，所有人共用）+ **用户券**（某个人手里的一张）。两者各有一套状态机：模版管「能不能发」，用户券管「能不能用」。

| 想知道 | 读 |
|---|---|
| 使用资格与失败原因顺序 | [base/eligibility.md](base/eligibility.md) |
| 券为什么用不了 | [faq/coupon-unavailable.md](faq/coupon-unavailable.md) |
| 券模版怎么流转：审批、暂停、终止、发券 | [base/template-lifecycle.md](base/template-lifecycle.md) |
| 用户券怎么流转：锁券、释放、核销、退券 | [base/lifecycle.md](base/lifecycle.md) |
| 优惠金额怎么算：满减、折扣、封顶、舍入 | [base/calculation.md](base/calculation.md) |
| 这件事归不归券系统管 | [boundary.md](boundary.md) |
| 多张券一起用 | [../promotion/base/stacking.md](../promotion/base/stacking.md) |
