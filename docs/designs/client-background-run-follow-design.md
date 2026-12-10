# Following a Run in the Background on the Phone and the Watch

> Language: English | [简体中文](../../zh-cn/docs/designs/client-background-run-follow-design.md)

Date: 2026-11-24. Status: F1–F3 implemented and committed locally (JingSi-Andriod `5ad5e8d`, JingSi-Watch `6f9ec41`), not pushed; F0 and F4 are partly done (section 12). The code survey is based on SparkClaw `0aac6055`, JingSi-Andriod `a006c0e` and JingSi-Watch `9826910`.

This document adds one capability on top of the [client link layer design](../client-link-layer-design.md): after the phone or the watch sends a message, the client follows that run to its end even when the user leaves the app or the screen turns off, and reports the outcome with a system notification. It does not change section 8 of the link layer design, where push wake-up is out of scope.

## 1. Decision

- Build **run-scoped keep-alive**: the connection is kept only while a run started on this device is in progress, and released as soon as the run ends.
- No all-day connection and no vendor push channel.
- The backend, the [link contract](../link-contract.md) and the desktop client do not change. The work is in the JingSi-Andriod and JingSi-Watch repositories only.

## 2. Current state

| Client | What happens on leaving the foreground | What the user sees |
|---|---|---|
| Phone | `MainActivity.onStop` calls `ConnectionHub.pause()`, which closes every connection, including `SparkClawLinkChat` | The status reads "已暂停，返回前台后恢复". The run continues on the backend, but its result and any approval request appear only after the user returns |
| Watch | `LinkRepository.onBackground()` closes the link after 30 seconds; `RunPoller` polls `run.status` every 1.5 seconds for at most 180 seconds | Once the screen has been off for more than 30 seconds the poll cannot finish. Whether the CPU keeps scheduling the poll while the screen is off has not been checked on a real watch |

Neither client has a foreground service today. The phone declares no Service; the watch declares the `FOREGROUND_SERVICE` permission but no Service.

The phone's existing approval-follow notification (`ApprovalNotifications`, channel `approval-follow`) is a local follow that the user starts by hand for one approval. On leaving the foreground it changes to "需要打开静思核对当前状态". It does not follow a run to its end.

### 2.1 Backend limits on a run

The link layer itself does not limit how long a run can be followed: a subscription lives as long as its connection, `run.status` can be read at any time, and a finished run is answered from the stored conversation. The limits come from run execution.

| Item | Value | Source |
|---|---|---|
| Run budget | 1800 seconds, configurable (`workflow_run_max_duration_seconds`). Checked between model or tool requests; the run ends gracefully once it is exceeded | `config/defaults.go` |
| Hard deadline of a run | The run budget plus the 300-second model request timeout plus a 60-second grace, 2160 seconds (36 minutes) by default | `detachedExecutionTimeout`, `gateway/server.go` |
| Waiting for an approval | No expiry; it waits until the user decides | `app.Approval` has no expiry field |
| Continuing after an approval | Runs synchronously inside the `approval.resolve` request, with a fresh hard deadline. The backend publishes no `running` state meanwhile and one final state at the end | `linkApprovalResolve`, `gateway/link_handlers.go` |
| Event queue of one subscription | 2048 events; the oldest are dropped beyond that, and the client reads `run.status` again on the sequence gap | `linkEventQueueLimit` |
| Run state in memory | Kept while the process lives; after a backend restart `run.status` answers from the stored run state, without a streaming preview | `linkStoredRunStatus` |

## 3. Why not an all-day connection

- **There is nothing to deliver.** Each client sees only the conversations created on it (link layer 4.4). Conversations and approvals from WeChat and from schedules are not shown on the phone or the watch. When a device has started no run, the backend has nothing to send it.
- **The system reclaims background apps.** Xiaomi and OPPO systems restrict background apps by default, so an all-day connection needs the user to allow auto-start and exempt the app from battery limits by hand. The watch has about 1.8 GB of memory and a small battery.
- **Vendor push is expensive.** FCM is not available in mainland China. Xiaomi and OPPO channels would each need integration and vendor approval, and the console would need a wake-up outlet, while the console today is the self-hosted development environment.

## 4. Scope

**Included**

- Phone: runs this phone starts in a SparkClaw link-layer conversation (`SparkClawLinkChat`).
- Watch: commands sent through `LinkCommandRunner`.
- One system notification when the run ends, fails or needs an approval; the watch also vibrates once.

**Not included**

- Anything this device did not start: schedule results, approvals in WeChat conversations, mail alerts.
- Delivery after the system has killed the app process.
- Approve and reject buttons on the notification. Approvals are still decided inside the app, under the existing state-verification rule.
- The phone's other connection modes (Happy, managed cloud, self-hosted Relay). They close on leaving the foreground as before.
- The iOS and desktop clients.

## 5. Behavior

### 5.1 Lifecycle of a follow

One follow covers one run in progress in one conversation.

| Event | Action |
|---|---|
| `message.send` returns a `run_id` | Add the conversation to the follow set. Start the foreground service when the set goes from empty to non-empty |
| `approval.resolve` has been sent | Add the conversation to the follow set until the request returns. The continuation runs inside this request (2.1) |
| State becomes `completed`, `failed`, `cancelled` or `blocked` | Remove it from the set; post the result notification when the app is not in the foreground |
| State becomes `approval_pending` | Remove it from the set; post the approval notification when the app is not in the foreground |
| The time limit passes | Remove it from the set; post the "still working" notification |
| The backend is unreachable and does not return within the retry window | Remove it from the set; post the "connection lost" notification |
| The set becomes empty | Stop the foreground service and release the wake lock; close the connection when the app is not in the foreground |

A pending approval ends the follow, so the service's lifetime does not depend on how long the user takes to decide. The user taps the notification, decides the approval in the app, and the run continues; if the user leaves again, the second row keeps following.

### 5.2 Limits and polling

These values are proposals. They are set during implementation from measurements on real devices. The phone's limit is below the backend's default 36-minute hard deadline (2.1); if the device checks show that the foreground service holds reliably, the phone's limit can be raised to match the backend, so that the "still working" notification appears only when something is wrong.

| Item | Phone | Watch |
|---|---|---|
| Connection | Duplex, using the existing `run.subscribe` events | Pull, using the existing `RunPoller` on `run.status` |
| Limit for one follow | 15 minutes | 5 minutes |
| Polling interval | No polling | Every 1.5 seconds for the first 60 seconds, then every 5 seconds |
| Retry window when the backend is unreachable | 60 seconds | 30 seconds |

### 5.3 Notifications

| Case | Text | On tap |
|---|---|---|
| In progress (the ongoing notification a foreground service must show) | 静思正在等待回复 | Opens the conversation |
| Completed | The conversation title as the title, the first line of the answer as the text | Opens the conversation |
| Approval needed | 需要你确认一项操作 | Opens the approval in the conversation |
| Failed or blocked | The text the app already shows for that state | Opens the conversation |
| Limit passed | 仍在处理，打开静思查看 | Opens the conversation |
| Connection lost | 连接已断开，打开静思查看结果 | Opens the conversation |

- The in-progress notification uses a low-importance channel, with no sound and no vibration. Result notifications use a separate channel of default importance.
- The text is hidden on the lock screen, as on the existing `approval-follow` channel.
- At most one result notification per conversation; it is cleared when the user opens that conversation.
- No result notification is posted while the app is in the foreground, because the screen already shows the result.
- The watch vibrates once when the result arrives, using the existing `OppoWatchHaptics`.

### 5.4 Interface boundary

- No new screen, menu or setting, and no existing component is replaced.
- The phone's existing "已暂停，返回前台后恢复" status appears only when nothing is being followed. Its text does not change.
- The existing approval-follow notification behaves as before.
- The in-progress notification is required by the system for a foreground service and exists only during a run. It is not a permanent technical status display.

## 6. Phone design

**Foreground service**

- Add one foreground service of type `dataSync`, with the `FOREGROUND_SERVICE` and `FOREGROUND_SERVICE_DATA_SYNC` permissions. The phone build targets API level 36, where a type is required.
- Start it when the message is sent, not when the app leaves the foreground. Since Android 12 a foreground service cannot be started from the background; at send time the app is always in the foreground.
- Since Android 12 the notification of a foreground service is shown after a delay of about 10 seconds by default. The expected effect is that short runs show no in-progress notification. This needs checking on the Xiaomi system (section 8).

**Keeping the connection**

- `ConnectionHub.pause()` keeps `SparkClawLinkChat` and its connection while something is being followed, and closes the other runtimes as before.
- `ConnectionHub.current()` requires the app to be in the foreground today. Callbacks of the link-layer conversation must stay live during a follow, so the condition becomes "in the foreground, or following".
- On return, `resume()` does not rebuild a link-layer conversation that is still alive, which avoids a needless reconnect.
- Network changes are reported through the existing `NetworkChanged` path. The network callback stays registered during a follow.

**Wake lock**

- While the app is out of the foreground and something is being followed, hold a partial wake lock whose timeout equals the follow limit. Release it on return or when the set becomes empty.
- This needs the `WAKE_LOCK` permission.

**Notification permission**

- The manifest already declares `POST_NOTIFICATIONS`. At the first send after the feature ships, show the system permission dialog once if it has never been requested.
- If the user refuses, the follow still runs without notifications, and the result is ready when the user returns.

**Notification routing**

- A result notification carries the conversation identifier and goes through the existing `routeNotification()` entry in `MainActivity`, which opens that conversation.

## 7. Watch design

- Add one foreground service. The watch targets API level 33 and the real device runs Android 11. The manifest already has `FOREGROUND_SERVICE`; `WAKE_LOCK` is added.
- The watch starts the service when it leaves the foreground with a command still waiting for its result. Android 11 has no background-start restriction.
- While the service is alive, the 30-second close timer of `onBackground()` is cancelled. After the service ends, the link closes under the original rule.
- `RunPoller` takes its polling interval and maximum wait from the caller. The foreground keeps the current 1.5 seconds and 180 seconds; the background follow uses the values in 5.2.
- The result is written into the existing command-result state, so the result page shows it when the user raises the wrist.
- Tapping the approval notification opens the existing authorization page.

## 8. Items to verify

None of these has been measured on a real device. They are checked before implementation, and the results may change the values or the approach in sections 5, 6 and 7.

| Item | Device | Effect |
|---|---|---|
| How long the foreground service and the connection survive with the screen off | Redmi K70, OPPO Watch | Whether the limits can be reached |
| Whether the system's power saving cuts the network of a foreground service after several minutes with the screen off | Both | Whether a wake lock is required, and the limit values |
| Whether the in-progress notification is really delayed by 10 seconds | Redmi K70 | If not, every send shows a notification, and the service must start on leaving the foreground instead |
| Restrictions on the `dataSync` type at target level 36 | Redmi K70 | Since Android 15 this type is limited to 6 hours in total per 24 hours; this design uses far less |
| Whether today's watch keeps polling while the screen is off | OPPO Watch | Confirms the current state described in section 2 |
| Battery cost of a 5-minute follow | OPPO Watch | The watch's limit and polling interval |
| Whether each client's timeout for the `approval.resolve` request covers the continuation after an approval | Both | The continuation can take up to 36 minutes. With a shorter timeout the request fails first, and the client must retry with the same idempotency key or poll `run.status` |

## 9. Failure and recovery

- **The process is killed.** No notification. On return the app catches up with `sync.changes`, `session.messages` and `run.status` under the existing link-layer rule. Events only accelerate; the cursor is the truth.
- **The connection drops during a follow.** The link layer reconnects on its own. The phone calls `run.subscribe` again and receives the current snapshot; the watch's next poll returns the current state.
- **No recovery within the retry window.** The follow ends with the "connection lost" notification. There is no offline queue, as in link layer 3.12.
- **A gap in event sequence numbers.** The phone reads `run.status` again, under the contract's existing rule.
- **The user cancels the run in the app.** The state becomes `cancelled`, the follow ends as in 5.1, and no notification is posted.

## 10. Implementation steps

| Step | Repository | Content |
|---|---|---|
| F0 | Both | Finish the device checks in section 8 and fix the values |
| F1 | JingSi-Andriod | Foreground service, follow set, the pause and resume changes in `ConnectionHub`, wake lock |
| F2 | JingSi-Andriod | Result notifications, notification routing, the notification permission request |
| F3 | JingSi-Watch | Foreground service, the close-timer change, `RunPoller` parameters, vibration and notification |
| F4 | Both | Acceptance on real devices |

The JingSi-Watch repository is read-only for this account, so the F3 commit can only stay local.

## 11. Acceptance

- Phone: send a run that takes more than 30 seconds, switch to another app and turn the screen off. A notification arrives when the run ends, and tapping it opens the conversation with the answer shown.
- Phone: when the run needs an approval, a notification arrives. After tapping it the approval can be decided in the app, and the run continues.
- Phone: a run that ends within 10 seconds shows no in-progress notification.
- Watch: send a command and lower the wrist. The watch vibrates when the result arrives, and the result page shows the answer when the wrist is raised.
- Both: after the run ends the foreground service stops, the in-progress notification disappears and the connection closes.
- Both: switching between Wi-Fi and cellular during a follow still delivers the result.
- Both: after the process is killed and the app is reopened, the conversation matches the backend.
- Existing interactions are unchanged: the phone's conversation list, send, stop and approval follow, and the watch's commands and authorization page, are each checked again.

## 12. Implementation notes

Implemented on 2026-11-24 on top of JingSi-Andriod `a006c0e` and JingSi-Watch `9826910`.

| Repository | Where |
|---|---|
| JingSi-Andriod | `RunFollow.kt` (follow set, `RunFollowService`, wake lock, notifications); `ConnectionHub` `pause`/`resume(keepLink)`; `SparkClawLinkChat` reports the end of a watched run through `Sink.runEnded`; `MainActivity` routes `ai.infinimesh.jingsi.RUN` notifications and asks for the notification permission once at the first send |
| JingSi-Watch | `follow/CommandFollow.kt` (`CommandFollowService`, wake lock, notification, one vibration); `LinkRepository` `onBackground`/`onForeground`; `RunPace` in `RunPoller.kt` |

Decisions taken during implementation:

- The phone starts the follow when the send or the approval decision is made, before the request returns, so the service is always started in the foreground. A send that fails or never runs ends the follow without a notification.
- The phone's `approval.resolve` request waits as long as the follow limit (15 minutes) instead of 30 seconds, because the continuation runs inside that request (section 8, last row).
- Out of the foreground the phone does not redraw its screen on link events; the screen is brought up to date on return.
- The watch reads its pace on every poll. Once a command has been followed in the background it keeps the 5-minute limit even if the user returns. A backend that stays unreachable for 30 seconds in the background ends the command with "连接已断开，稍后可在电脑端查看结果".
- A result that arrived in the background has already vibrated, so the command page does not vibrate again when the user returns.

Verified so far:

- JingSi-Andriod `build.sh`: compile and all fixtures pass. On the Redmi K70 (HyperOS, Android 16), connected to work2: the first send asked once for the notification permission; the dataSync service started at send time; with the screen on and the app in the background the run ended after 17 seconds, the service stopped and one result notification was posted with the conversation title and the answer's first line; tapping it from the Today page opened the conversation with the answer shown, and the notification was cleared; returning to an open conversation also cleared its notification.
- JingSi-Watch: 66 app unit tests pass, including five new `RunPoller` pace tests. On the OPPO Watch (OWW261), connected to the work2 backend over ISCP: a quick command sent and followed by leaving the app and turning the screen off kept polling, the service stopped and the wake lock was released when the result arrived, one result notification was posted, the result page showed the answer on return and the notification was cleared. A command kept in the foreground started no service and posted no notification. The approval route opens the existing authorization page.
- **HyperOS freezes the app with the screen off.** About 5 seconds after the screen turns off, the system's GreezeManager freezes the app although its log records the foreground service: it disables the wake lock, destroys the app's TCP sockets and blocks its network. Adding the app to the battery-optimization whitelist (`deviceidle`) does not change this. The follow resumes when the screen turns on: the system thaws the app, the link reconnects and the result notification is posted within 8 seconds. With the app's battery policy set to 无限制 (Settings → app → 省电策略), the app was not frozen and the result arrived with the screen off after 19 seconds. So on HyperOS, with the default policy, a result reaches the user only when the screen next turns on; delivery with the screen off needs the user to set 无限制. Decision (2026-11-24): the app does not guide the user to that setting; on HyperOS with the default policy the result arrives when the screen next turns on.
- On HyperOS, notifications of a newly installed app are not shown on the lock screen until the user allows it in the system settings.
- The in-progress notification is delayed by the system as expected: a foreground run of 9.9 seconds never showed it, and a 19-second run showed it about 10 seconds after the service started. A message sent while staying in the app posted no result notification; the conversation list, the drawer status line and the send flow are unchanged. The battery policy and the whitelist used for these tests were restored afterwards.
- Not yet tested: survival with the screen off for several minutes under 无限制, battery cost, the approval notification and the stop button during a followed run on the phone.

