# 接入其他 IM / 文档平台

本仓**只内置飞书**一套 IM 与在线文档适配（命令行用 [`lark-cli`](https://github.com/larksuite/cli)）。
二进制本身不调用任何 IM 接口：所有「发消息 / 写文档」都经下表的扩展点交给你配置的命令或你写的规程。
所以接一个新平台，不改 Go 代码，只做三件事：配命令、写一份该平台的规程、在 skill 里换掉飞书那一步。

> 下文里钉钉、企业微信的接口细节来自其公开文档，**以各自官方文档的当前版本为准**；本仓不内置也不测试它们。
> 文中只有占位，不写任何真实租户、群、机器人或凭证。

## 1. 本仓里所有和 IM 有关的扩展点

| 扩展点 | 位置 | 谁用 | 换平台时做什么 |
|---|---|---|---|
| 通知命令 | 配置 `commands.notify`，或环境变量 `HARNESS_NOTIFY_CMD` / `HARNESS_CMD_NOTIFY`（见 [tools.md](tools.md)） | `review-accuracy-weekly` 出错 / 出结果时 | 换成发到新平台的命令。`sh -c` 执行，**正文走 stdin**，命令串里不要拼正文 |
| 指标落地命令 | 配置 `commands.metrics-sink`，或 `HARNESS_METRICS_SINK_CMD` / `HARNESS_CMD_METRICS_SINK` | `devflow-metrics` | 一行 JSON 走 stdin；落到表格、群机器人或时序库都行 |
| 在线文档编辑规程 | [`docs/writing/lark-editing.md`](../writing/lark-editing.md)（飞书适配示例） | 写方案 / 报告进在线文档时 | 照它的判据（块 id 定位、写后回读、不整份覆盖、先查评论）写一份新平台版，命令换成新平台的 |
| IM 回复规程 | [`docs/writing/lark-messaging.md`](../writing/lark-messaging.md)（飞书适配示例） | 在群里回别人问题时 | 同上：引用回复 + 结构化 @ + 回读被 @ 的人这三条判据不变，字段名换成新平台的 |
| skill 里的 IM 步骤 | [`skills/doc-writing`](../../skills/doc-writing/SKILL.md)（写进文档平台那一行）、[`skills/post-release-review`](../../skills/post-release-review/SKILL.md)（命中回滚判据推送通知）、[`skills/error-log-governance`](../../skills/error-log-governance/SKILL.md)（落在线多维表格、指派通知） | 命中 skill 时 | 把指向飞书规程 / 飞书多维表格的那一步换成新平台的规程 / 表格 |
| 能力目录 | [`docs/process/capabilities.md`](../process/capabilities.md) 的「文档平台」「IM 通知」两行 | 找能力时 | 把示例 CLI 与探测命令换成新平台的 |

🔴 通知 / 指标命令的约束（换平台不变）：凭证只放环境变量，不写进配置文件和命令串；正文只走 stdin，
不拼进 URL 或命令参数（会进进程列表和 shell 历史）。

## 2. 钉钉

| 能力 | 怎么接 |
|---|---|
| 通知（群机器人） | 自定义机器人 webhook：`POST https://oapi.dingtalk.com/robot/send?access_token=<token>`，`msgtype` 用 `text` / `markdown`。安全设置选「加签」时，用 `timestamp + "\n" + secret` 做 HmacSHA256、Base64 后 URL 编码，作为 `timestamp`、`sign` 两个参数附在 URL 上。webhook 有频率限制（以官方文档为准），批量通知要合并 |
| 读消息 / 引用回复 | 群机器人 webhook 只能发、不能读。读群消息、按消息回复需要在开放平台建应用，用应用的机器人 / 消息接口，并申请对应权限 |
| 在线文档编辑 | 需要开放平台应用调用文档类接口；块结构、评论锚点、权限模型与飞书不同，规程要按其接口重写 |

`commands.notify` 示例（占位，加签计算交给你自己的小脚本）：

```json
{ "commands": { "notify": "<your-dingtalk-notify-script>" } }
```

脚本从 stdin 读正文、从环境变量读 `access_token` 与加签 secret，自己算签名后 POST。

## 3. 企业微信

| 能力 | 怎么接 |
|---|---|
| 通知（群机器人） | 群机器人 webhook：`POST https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=<key>`，`msgtype` 用 `text` / `markdown`。markdown 内容上限 **4096 字节**（UTF-8，中文约 1300 字），超了要截断或拆条；每个机器人**每分钟最多 20 条**，批量通知要合并或限速 |
| 读消息 / 引用回复 | 群机器人 webhook 只能发。读消息、回复需要自建应用并使用其消息接口 / 回调，按官方要求配置可信域名与权限 |
| 在线文档编辑 | 需要自建应用调用文档类接口，可用能力以官方文档为准；规程要按其接口重写 |

`commands.notify` 示例（占位）：

```json
{ "commands": { "notify": "<your-wecom-notify-script>" } }
```

脚本从 stdin 读正文，按 4096 字节切分，控制在每分钟 20 条以内，`key` 从环境变量读。

## 4. 能力对照

| 平台 | 通知（发群消息） | 读消息 / 引用回复 | 在线文档编辑 |
|---|---|---|---|
| 飞书（内置） | 群机器人 webhook，或应用 + `lark-cli im` | 应用 + `lark-cli im`（`+messages-reply` / `+chat-messages-list` / `+threads-messages-list`），规程见 [lark-messaging.md](../writing/lark-messaging.md) | 应用 + `lark-cli docs` / wiki 接口，规程见 [lark-editing.md](../writing/lark-editing.md) |
| 钉钉 | 自定义机器人 webhook（可选加签） | 需开放平台应用 + 消息接口 | 需开放平台应用 + 文档接口 |
| 企业微信 | 群机器人 webhook（markdown ≤ 4096 字节、≤ 20 条/分钟） | 需自建应用 + 消息接口 / 回调 | 需自建应用 + 文档接口 |

## 5. 接完自查

- [ ] `echo test | sh -c "$HARNESS_NOTIFY_CMD"` 在目标群里收到了（看群，不看命令返回码）
- [ ] 凭证只在环境变量里；`config.json` 与命令串里没有 token / secret / key
- [ ] 新平台的文档编辑 / 回复规程写好了，并在用到它的 skill 和 [capabilities.md](../process/capabilities.md) 里替换了飞书那一步的链接
- [ ] 超长正文、频率限制的处理在通知脚本里，而不是指望调用方少发
