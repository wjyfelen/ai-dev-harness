# ROUTING —— 知识库唯一入口

**收到问题后不要全量读 `knowledge/`。** 先按本文定位到具体文件，再按需读取。

准备新增、修改或删除知识时，先按[知识源构建规范](SOURCE_GUIDE.md)全库查重。

## 本文只路由正式区

下面的路由表只指向 `status: OFFICIAL` 的条目。按本文走，读不到未核实的内容，不需要逐篇判断能不能信。

## 七步读取流程

```
01  拿到问题或需求
02  抽线索：玩法名、状态名、错误原因、函数名、字段名
03  按「二、按域路由」定位候选域
04  读 domains/<域>/README.md（域总览 + 导航）
05  被问问题 → 先读该域 faq/；查机制 → 读 base/；判归属 → 读 boundary.md
06  读条目的「AI 使用摘要」与 verify_before_use，必核项去现查
07  作答时引用条目路径与它的证据锚点；知识库答不上来的，记为知识缺口
```

若正式区无法解答，按[知识回补流程](../docs/process/dev-flow.md) §⑤ 检索 Open MR，再回源核实。待定提案不能作为正式依据。仅有可复用增量时才在提交前复查。允许并行提交同主题 MR，合入前复验最新候选结果。

## 二、按域路由

| 线索 | 域 | 入口 |
|---|---|---|
| 优惠券、满减、折扣、券不可用、锁券、退券、券模版、审批、发券 | coupon | [domains/coupon/README.md](domains/coupon/README.md) |
| 赠品、满赠、买赠、送礼 | gift | [domains/gift/README.md](domains/gift/README.md) |
| 加价购、换购、加 1 元得 | addon | [domains/addon/README.md](domains/addon/README.md) |
| 套餐、组合、捆绑价 | combo | [domains/combo/README.md](domains/combo/README.md) |
| 多个优惠一起用、叠加、互斥、分摊、部分退款、库存、预算、超发 | promotion（跨玩法共用） | [domains/promotion/README.md](domains/promotion/README.md) |

共用规则入口：[订单行门槛资格](domains/promotion/base/threshold.md) · [优惠券使用资格](domains/coupon/base/eligibility.md)

## 三、常见问题 → 条目

| 问题 | 条目 |
|---|---|
| 这张券为什么用不了 | [coupon/faq/coupon-unavailable.md](domains/coupon/faq/coupon-unavailable.md) |
| 券建好了领不到、为什么不能自己审批、上线后能不能改 | [coupon/base/template-lifecycle.md](domains/coupon/base/template-lifecycle.md) |
| 支付失败 / 退款后券回不回来 | [coupon/base/lifecycle.md](domains/coupon/base/lifecycle.md) |
| 折扣券为什么少了一分钱、满减怎么算 | [coupon/base/calculation.md](domains/coupon/base/calculation.md) |
| 两张券能不能一起用、先算哪个 | [promotion/base/stacking.md](domains/promotion/base/stacking.md) |
| 部分退款退多少钱 | [promotion/base/allocation-refund.md](domains/promotion/base/allocation-refund.md) |
| 券 / 赠品会不会超发 | [promotion/base/stock-budget.md](domains/promotion/base/stock-budget.md) |
| 赠品为什么没送 | [gift/base/rules.md](domains/gift/base/rules.md) |
| 加价购的商品能不能凑满减 | [addon/base/rules.md](domains/addon/base/rules.md) |
| 套餐里单退一个组件退多少 | [combo/base/pricing.md](domains/combo/base/pricing.md) |
| 某个需求该不该由券系统做 | [coupon/boundary.md](domains/coupon/boundary.md) |
