---
name: doc-writing
description: 独立文档写作的入口——调研报告、故障复盘、排查结论、数据画像/榜单、给产品或QA的说明、对外文档。当用户说"写个调研/复盘/文档""整理成文档""给产品/QA/老板写个说明""把结论写下来"，且不在需求开发流程内时触发。⚠️ 技术方案不从这进：走 dev-flow（①.5 关自带模版）。本 skill 零判据，只路由到 docs/writing/ 细则。
---

# 独立文档写作 —— 协议

🔴 **本文只做路由，全部细则以本规范仓 `origin/main` 上的 `docs/writing/` 为准，不复制内容。**
读之前先 `git -C "$HARNESS_HOME" fetch -q`，再 `git show origin/main:docs/writing/<文件>`
（共用检出会停在别人分支——判据同 [dev-flow](../dev-flow/SKILL.md) §第一件事）。

## 为什么有这个 skill

写文档的判据（writing.md）只在 dev-flow ①.5 有机械入口，**不走需求流程的
独立文档没有触发点**——只靠记忆被动召回的规矩，等于召回不到。

## 路由表：写什么 → 动笔前必读哪份

| 文档类型 | 必读细则 | 一句话记忆点 |
|---|---|---|
| 调研 / 复盘 / 排查结论 / 画像 / 榜单 | [`docs/writing/writing.md`](../../docs/writing/writing.md)（全文 + 自检清单） | 只写事实不写判断；每表一句结论式引导语 |
| 给产品/业务的决策类 | `writing.md` §14 | 固定五段各 1~2 句；先给最短版 |
| 给 QA 的提测/回归说明 | `writing.md` §4 | 判据=读者要不要动这段代码；故障形态单独成段 |
| 含接口协议的任何文档 | [`docs/writing/api-protocol.md`](../../docs/writing/api-protocol.md) | 五段结构；嵌套开子表禁长前缀；§示例：现网真实形状 + 新增 / 改动行高亮 |
| 需求文档 / PRD 对照 | [`docs/writing/requirement-docs.md`](../../docs/writing/requirement-docs.md) | — |
| 要写进在线文档平台的 | 飞书：[`docs/writing/lark-editing.md`](../../docs/writing/lark-editing.md)；其他平台按 [`docs/dev/adding-an-im.md`](../../docs/dev/adding-an-im.md) 换成该平台的规程 | 局部编辑、写后读回复查；代码 / JSON 写成代码块 |
| 文档里有 JSON / SQL / 代码 / 命令 | `writing.md` §18 | 一律代码块 + 标语言，JSON 缩进格式化，表格单元格里也一样 |
| **技术方案** | 🔴 **不从这进** —— 走 dev-flow ①.5（[`tech-design-template.md`](../../docs/writing/tech-design-template.md) + 链路影响清单 + ①.6 agent review） | — |

## 两条硬动作（写完必做）

1. **逐条过 writing.md 的自检清单**——不是"感觉过了"，逐条。
2. 文档落点：说"文档"默认指**团队文档平台**（仓库 md 没人读）；非代码产物的本地副本不放进仓库。
