# Replying to X posts from 资讯

> Language: English | [简体中文](../zh-cn/docs/xfeed-reply-design.md)

Date: 2026-12-18. Status: implemented. Scope: the post page of 资讯 on the phones (JingSi Android and iOS), the `xfeed` link domain in Gateway, and the X userscript (`services/gateway/internal/xfeed/x-for-you.user.js`, kept the same as `automation-script/userscripts/x-for-you`).

## 1. Goal

From a post opened in 资讯, the owner can reply to the post itself or to any reply shown under it. The reply is posted by the owner's signed-in X in the host browser, the same account the feed is read with. Pressing 发送 posts it; there is no extra confirmation step. A posted reply can be deleted in X.

## 2. How the reply is posted

| Option | Verdict |
|---|---|
| **Drive X's own reply box (chosen)** | The script opens the post in the X tab, presses its reply button, puts the text into X's composer and presses X's 回复. It confirms the result from X's own `CreateTweet` response. The request is exactly what X's web client sends when the owner replies by hand. It depends only on `data-testid` markers (`reply`, `tweetTextarea_0`, `tweetButton`), of the kind the feed reader already depends on. |
| Call X's `CreateTweet` GraphQL directly | Rejected. About 2–4 seconds faster, but the script would have to supply the operation id (changes with X's releases), the feature flags (change often) and the `x-client-transaction-id` signature (X's obfuscated algorithm, the usual reason third-party X clients break). Requests without the page's usual behaviour also look more automated to X. |

## 3. Design

### 3.1 Userscript (2.2.0)

New handler `xfeedReply {id, text}`. `id` is the post being replied to (the opened post or one of its replies).

1. If the tab is not on `/status/<id>`, open it inside X's single-page app. If that does not take, open it with a full load and fail `x_navigating`; nothing has been typed, so Gateway calls again once on the new page.
2. Find the article of `<id>` (its time link points at `/status/<id>`), press its `reply` button and wait for the composer dialog.
3. Put the text in with a paste event (X's editor takes it as typed text, line breaks included); fall back to `insertText`. Check that the composer holds the text.
4. Wait for `tweetButton` to be enabled. If it stays disabled, fail `x_reply_too_long` when X shows the length warning, otherwise `x_reply_rejected`.
5. Press it and wait up to 12 seconds for X's `CreateTweet` response whose `reply.in_reply_to_tweet_id` is `<id>`. A created post comes back as `{reply: post}` (the same fields as a reply read from X). X's errors (duplicate, too long, looks automated) fail `x_reply_rejected` with X's message. No response fails `x_reply_unconfirmed`.
6. On any failure after the dialog opened, the dialog is closed and its draft discarded, so the tab is left as it was.

The interceptor also watches `CreateTweet`.

### 3.2 Gateway: `xfeed.reply`

```
xfeed.reply {request_id, post, to?, text} ->
  {request_id, state: sending|sent|failed, reply?, index?, error?: {code, message}}
```

- `request_id` is the phone's id for one send (16–64 characters of `[A-Za-z0-9_-]`). The first request starts the send in the background and answers `sending`; the phone asks again with the same arguments every 2 seconds until `sent` or `failed`. A request id is never sent twice: asking again only reads the state. The same id with other arguments is a `bad_request`. States are kept for an hour (at most 64).
- `post` is the opened post; `to` is the post replied to (default `post`). `text` is trimmed and must be non-empty and at most 25,000 characters; X applies its own length limit.
- The send runs on the replies queue and tab, so it never overlaps a replies read in that tab. The script's call is given 25 seconds.
- A `sent` answer carries the new `reply` (`thread_id`, `depth`) and the `index` where Gateway put it in the post's replies: a reply to the post starts a new thread at index 0 (depth 0); a reply to a reply goes after the last reply of that thread (depth 1, the same `thread_id`). Gateway inserts it at that index in the replies it holds, so the phone inserts it at the same place and the `after` positions of both sides stay in step. A post whose replies Gateway no longer holds answers `index: -1`, and the phone shows the reply at the top.
- Failures: `x_reply_too_long`, `x_reply_rejected`, `x_reply_unconfirmed`, and the read errors (`x_signed_out`, `x_rate_limited`, `x_tab_missing`, `x_script_unavailable`, `x_unavailable`, `x_timeout`). A send that timed out after the script may have pressed 回复 answers `x_reply_unconfirmed`: Gateway never sends again on its own, because a second send could post twice. X itself refuses an identical second reply.

### 3.3 Phones

On the post page, a composer is docked at the bottom: a field ("发表评论") and a send button. Each reply has a 回复 action; tapping it points the composer at that reply ("回复 @handle", with × to go back to replying to the post) and focuses the field.

- 发送 is enabled when the field has text and nothing is sending. While sending, the field and button are disabled and the button shows progress.
- `sent`: the field clears, the composer goes back to the post, and the reply is inserted at `index`.
- `failed` or the call failing: the text stays in the field, and a line above it says why (for `x_reply_unconfirmed`: check X before sending again). The line goes when the text is edited or sent again.
- A backend without `xfeed.reply` (`unsupported` / unknown method): the composer stays, disabled, with "当前后端版本还不能发评论".
- Demo mode shows no composer, as it shows no feed.
- The draft is kept per post while the app runs; leaving the page keeps it.

## 4. Testing

- Go: argument checks, request-id idempotency, the background send with a fake MCP server, placement of the new reply (post, thread, unknown), the unconfirmed timeout, and the error codes.
- Script: the parse part is unchanged; the reply flow is checked on the real host browser.
- Phones: build, the composer and reply action in the UI, and one real reply on the device to a post chosen by the owner.
