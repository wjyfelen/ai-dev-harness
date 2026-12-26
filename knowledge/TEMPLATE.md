---
type: base
domain: <域名>
status: TEMPLATE
confidence: high
source_env: [code, test]
evidence:
  - code: "<仓内路径>#<函数名，方法追加 @接收类型> 这条证据证明了正文哪条结论"
  - test: "<仓内测试路径>#<测试函数名> 哪个用例覆盖了这条规则"
  - human: "<谁> <日期> 确认了正文某条断言"
owner: <负责人>
updated_at: "<YYYY-MM-DD>"
verify_before_use: "必核——会随时变的取值（配置、库存、开关）。不必核——稳定的机制"
tags: ["<检索词>"]
anchors: ["FUNC:<函数名>"]
---

# <一句话说清这篇回答什么问题>

## AI 使用摘要

- **适用场景**：什么样的提问应该读这篇
- **关键入口**：代码入口（路径 + 函数名）
- **关键规则**：最容易答错的那一条，放第一位
- **使用前必须核对**：哪些取值要现查

## 规则

逐条写结论；每条结论都能在 evidence 里找到对应的证据。

## 证据

Base 至少保留一条实现代码证据。逐条填写业务仓、核验提交、对应的函数分支或判定表达式、适用范围和结论。测试和人工说明不能替代实现映射。按[知识源构建规范](SOURCE_GUIDE.md)在 MR 记录全库查重结果和重叠裁决。FAQ、Skill 通过相对链接引用 Base。

状态改成 `OFFICIAL` 之前，`code:` / `test:` 证据必须能通过 `knowledge-anchor-check`。
