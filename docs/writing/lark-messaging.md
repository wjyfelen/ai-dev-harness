# 飞书群消息回复规程（飞书适配示例）

> 只管**在飞书群里发/回消息**这一件事。飞书文档编辑见 [lark-editing.md](lark-editing.md)；
> 消息正文怎么写（给人看、不写代码细节）见 [writing.md](writing.md)。
> 本仓内置的 IM 适配只有飞书；接其他 IM 见 [../dev/adding-an-im.md](../dev/adding-an-im.md)。
> 命令形态以 [`lark-cli`](https://github.com/larksuite/cli) 当前版本为准，跑之前先 `--help` 核对。

## 1. 🔴 谁问的回复谁：必须挂引用回复，并且必须真 @ 对方

群里同时有几条线在走（产品、QA、业务方各问各的），**一条不挂引用、不 @ 人的消息，
提问的人不会收到提醒，也认不出是在回自己那条**。所以两件事都要做，缺一不算回复：

1. 用回复接口（`POST /open-apis/im/v1/messages/<message_id>/reply`，即 `lark-cli im +messages-reply`），
   目标是**他问的那一条**，不是新发一条
2. 正文开头用结构化 @ 标记 `<at user_id="ou_xxx"></at>` 带上对方的 open_id，而不是字面 `@名字`

```bash
lark-cli im +messages-reply --message-id <他那条 om_xxx> --msg-type text --as user \
  --content '{"text": "<at user_id=\"ou_xxx\"></at> 正文"}'
```

`ou_xxx` 从对方消息的 `mentions[].id`、`sender.id`，或通讯录搜索取。

### 🔴 正文里写 `@名字` 是**普通文字**，不是 @

它在聊天窗里长得和真 @ 一模一样，但对方**收不到提醒**。

**回读判据：`lark-cli im +messages-mget --message-ids <om_xxx> --as user --format json` 读回刚发的消息，
看 `mentions` 字段有没有值，不能看 `content` 里有没有 `@名字`。**
两者的正文完全一样 —— 这是「跑了 ≠ 生效」在发消息上的形态。同时确认 `reply_to` 指向他问的那条。

发错了就撤回重发（`lark-cli im messages delete --message-id <om_xxx> --as user --yes`）。

## 2. 🔴 判「他这条在回哪条」看 `reply_to`，不是 `parent_id` / `root_id` / `quote`

飞书消息里有好几个看起来都像「父消息」的字段，字段名猜错会让结论整个反过来：
取了一个恰好为空的字段，就会误判「裸指代、不知道在问什么」，而记录回复关系的 `reply_to` 是有值的。

**判据：先把整条消息的全部字段打出来看（`+messages-mget ... --format json` 原样输出），不要按记忆里的字段名去取。**

## 3. 回之前先把原始问题读出来，不按转述答

转述会丢限定条件。`lark-cli im +chat-messages-list --chat-id <oc_xxx>` 拉一段上下文，
找到提问那条的原文（含它自己的 `reply_to`），再答。

⚠️ 消息列表 / 搜索接口有频控（`rate_limit`，可重试），撞到就等几十秒重试，不要换工具绕。

### 🔴 话题群：主列表只含顶层，话题内的回复要另拉

话题群里，`+chat-messages-list` 返回的只是**主列表（顶层消息）**；对方在话题里 @ 我的回复**不在主列表里**。
轮询群、排查「谁 @ 我了」时，只拉主列表就会漏掉话题内的提问。

**判据：主列表里每条带 `thread_id` 的消息，都要 `+threads-messages-list` 拉一遍话题内回复，再判有没有 @ 我。**
主列表 `--page-size` 也要拉够最近的消息——太小会连近处的 @ 都看不到。

```bash
lark-cli im +threads-messages-list --thread omt_xxx --as user --format json
#   ⚠️ 参数是 --thread，不是 --thread-id：写错返回空列表、还不报错，看着像「没人回」
```

**可达性**：在你所用的飞书 IM 操作 skill 开头写明「群里回别人问题之前必读本文」；
「排查谁 @ 我了」正是回问题前的读消息动作，这样那一刻本判据必被看见，不靠「下次记得」。

## 4. 正文按对外沟通写，不是按判据写

群消息的读者是人：不写 `file:line`、函数名、配置键名；结论先给，依据一句话。
细则见 [writing.md](writing.md)。**这与本体系「面向 AI」的默认相反**，见
[../process/ai-facing.md](../process/ai-facing.md) §一「先划清边界：哪些是对内、哪些是对外」。

## 自检清单

- [ ] 用的是 `+messages-reply`，`--message-id` 是**他问的那一条**
- [ ] 正文里是 `<at user_id=…>`，不是字面 `@名字`
- [ ] 回读过：`mentions` 有值、`reply_to` 指向对的那条
- [ ] 原始提问是自己读到的，不是转述
- [ ] 话题群：主列表里带 `thread_id` 的，都 `+threads-messages-list` 拉过话题内回复
