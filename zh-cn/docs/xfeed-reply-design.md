# 在资讯里回复 X 推文

> 语言：[English](../../docs/xfeed-reply-design.md) | 简体中文

日期：2026-12-18。状态：已实现。范围：手机（JingSi Android 和 iOS）资讯的推文页、Gateway 的 `xfeed` 链路域，以及 X 用户脚本（`services/gateway/internal/xfeed/x-for-you.user.js`，与 `automation-script/userscripts/x-for-you` 保持一致）。

## 1. 目标

在资讯里打开一条推文后，主人可以回复这条推文本身，也可以回复下面显示的任意一条评论。回复由宿主浏览器里已登录的 X 发出，和读取推荐用的是同一个账号。点「发送」即发，不另弹确认；发出的回复可以在 X 里删除。

## 2. 怎样发出回复

| 方案 | 结论 |
|---|---|
| **操作 X 自己的回复框（采用）** | 脚本在 X 标签页打开推文，点它的回复按钮，把文字放进 X 的输入框，再点 X 的「回复」，并以 X 自己的 `CreateTweet` 响应确认结果。发出的请求和主人手动回复时 X 网页发的完全一样。只依赖 `reply`、`tweetTextarea_0`、`tweetButton` 这类 `data-testid` 标记，读取推荐时已经在依赖同类标记。 |
| 直接调用 X 的 `CreateTweet` GraphQL | 不采用。快 2–4 秒，但脚本要自己带上操作编号（随 X 发版变化）、功能开关（常变）和 `x-client-transaction-id` 签名（X 混淆过的算法，第三方 X 客户端最常见的失效原因）。缺少页面平时附带行为的请求，在 X 看来也更像自动化。 |

## 3. 设计

### 3.1 用户脚本（2.2.0）

新增处理器 `xfeedReply {id, text}`。`id` 是被回复的推文（打开的推文或它的某条评论）。

1. 标签页不在 `/status/<id>` 时，在 X 的单页应用里打开它；没生效就整页打开并以 `x_navigating` 失败。这时还没有输入任何内容，Gateway 会在新页面上再调用一次。
2. 找到 `<id>` 的推文卡片（时间链接指向 `/status/<id>`），点它的 `reply` 按钮，等回复对话框出现。
3. 用粘贴事件放入文字（X 的编辑器当作输入处理，换行也保留），不行再用 `insertText`。然后核对输入框里的文字。
4. 等 `tweetButton` 可用。一直不可用时，X 显示超长提示就以 `x_reply_too_long` 失败，否则以 `x_reply_rejected` 失败。
5. 点击后最多等 12 秒，等 `reply.in_reply_to_tweet_id` 为 `<id>` 的 `CreateTweet` 响应。发出的推文以 `{reply: post}` 返回（字段与读取到的评论相同）。X 的错误（重复、超长、疑似自动化）以 `x_reply_rejected` 失败并带上 X 的说明；没有响应则以 `x_reply_unconfirmed` 失败。
6. 对话框打开后无论哪一步失败，都会关闭对话框并丢弃草稿，让标签页恢复原样。

拦截器也会监听 `CreateTweet`。

### 3.2 Gateway：`xfeed.reply`

```
xfeed.reply {request_id, post, to?, text} ->
  {request_id, state: sending|sent|failed, reply?, index?, error?: {code, message}}
```

- `request_id` 是手机为一次发送生成的标识（16–64 个 `[A-Za-z0-9_-]` 字符）。第一次请求在后台开始发送并回答 `sending`；手机每 2 秒用相同参数再问一次，直到 `sent` 或 `failed`。同一个标识绝不会发送两次，再问只读取状态；同一个标识配不同参数是 `bad_request`。状态保留一小时（最多 64 个）。
- `post` 是打开的推文；`to` 是被回复的推文（默认为 `post`）。`text` 去掉首尾空白后不能为空，最多 25,000 个字符；X 自己的字数限制由 X 判断。
- 发送走评论的队列和标签页，不会和该标签页上的评论读取重叠。脚本调用给 25 秒。
- `sent` 回答带上新的 `reply`（`thread_id`、`depth`）和 Gateway 把它放进评论列表的位置 `index`：回复推文本身时，作为新的评论串放在 0 处（depth 0）；回复某条评论时，放在该评论串最后一条之后（depth 1，`thread_id` 相同）。Gateway 在自己持有的评论里插到这个位置，手机也插到同一位置，两边的 `after` 位置保持一致。Gateway 已不再持有这条推文的评论时回答 `index: -1`，手机把回复放在最上面。
- 失败：`x_reply_too_long`、`x_reply_rejected`、`x_reply_unconfirmed`，以及读取时的错误（`x_signed_out`、`x_rate_limited`、`x_tab_missing`、`x_script_unavailable`、`x_unavailable`、`x_timeout`）。脚本可能已经点了「回复」之后超时的发送回答 `x_reply_unconfirmed`：Gateway 不会自行重发，因为重发可能发出两条。X 本身也会拒绝内容完全相同的第二条回复。

### 3.3 手机

推文页底部固定一个评论框：输入框（「发表评论」）和发送按钮。每条评论有「回复」操作，点它把评论框指向这条评论（「回复 @handle」，点 × 回到回复推文本身），并聚焦输入框。

- 输入框有文字且没有正在发送时，发送按钮可用。发送中输入框和按钮不可用，按钮显示进度。
- `sent`：清空输入框，评论框回到回复推文本身，回复插到 `index` 处。
- `failed` 或调用失败：文字留在输入框里，上方一行说明原因（`x_reply_unconfirmed` 时提示先去 X 查看再决定是否重发）。修改文字或再次发送时这行消失。
- 后端没有 `xfeed.reply`（`unsupported` 或未知方法）：评论框保留但不可用，显示「当前后端版本还不能发评论」。
- 演示模式不显示评论框，和它不显示推荐一样。
- 草稿在应用运行期间按推文保留，离开页面不会丢。

## 4. 测试

- Go：参数检查、请求标识幂等、用假 MCP 服务器跑后台发送、新回复的位置（推文、评论串、未知）、未确认超时、错误码。
- 脚本：解析部分不变；回复流程在真实宿主浏览器上验证。
- 手机：构建、界面上的评论框和回复操作，以及在真机上对主人选定的推文实际回复一次。
