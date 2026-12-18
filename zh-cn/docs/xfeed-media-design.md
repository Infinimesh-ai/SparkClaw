# 在应用内查看 X 推文的图片和视频

> 语言：[English](../../docs/xfeed-media-design.md) | 简体中文

日期：2026-12-17。状态：已实现（第一阶段）。范围：手机端（静思 Android 和 iOS）的 X 推荐页、Gateway 的 `xfeed` 连接域，以及 X 用户脚本（`services/gateway/internal/xfeed/x-for-you.user.js`，与 `automation-script/userscripts/x-for-you` 保持一致）。

## 1. 问题

改动之前，推文的 `media` 是最多 4 个 `pbs.twimg.com` 上的图片地址，只有照片和视频封面。手机直接从 X 的 CDN 加载这些图片，只显示第一张；点击推文会跳到 x.com。

- 手机连不上 X 的 CDN 时，图片和头像都显示不出来。宿主浏览器能访问 X，手机往往不能。
- 脚本没有读取视频和 GIF，它们只显示一张静态封面，要看只能打开 X。

## 2. 方案比较

| 方案 | 结论 |
|---|---|
| Gateway 读到一页推文时就下载全部图片和视频 | 不采用。推荐流里大多数推文不会被点开；一个视频有几 MB 到几十 MB，而推荐流每 10 分钟就会重新读取。带宽和磁盘都白白浪费，还会拖慢读流。 |
| 手机请求时 Gateway 才下载 | 适用于视频和大图。但如果缩略图也等手机请求才下载，列表里会是空白的图片框。 |
| **按需拉取、轻量预取，加有上限的缓存（采用）** | Gateway 回复某一页时，预取这一页要显示的小图（缩略图和头像）；大图和视频等手机打开时才拉取。所有文件都进同一个有容量上限的缓存。 |

X 的 CDN 地址（`pbs.twimg.com`、`video.twimg.com`）是稳定的静态地址，不需要登录，所以晚些再拉取是安全的。拉取这些地址不经过 X 标签页，不会占用 X 时间线接口的访问频率额度。

## 3. 设计

### 3.1 用户脚本（2.1.0）

`toPost` 读取 `legacy.extended_entities.media`，没有时退回 `entities.media`。每一项变为：

```json
{"type": "photo|video|animated_gif", "url": "https://pbs.twimg.com/…", "width": 1200, "height": 675,
 "durationMs": 12345, "variants": [{"url": "https://video.twimg.com/…mp4", "bitrate": 832000}]}
```

`url` 是照片或封面（`media_url_https`）。`variants` 只保留 `video.twimg.com` 上的 `video/mp4`，不要 HLS 播放列表。`url` 不在 `pbs.twimg.com` 上的项会被丢弃。与之前一样最多保留 4 项。DOM 导出（`getForYouTweets` 和菜单导出）不变。

### 3.2 Gateway：推文携带的内容

`Post.media` 改为对象列表。X 的地址只留在 Gateway，手机只拿到不透明的键：

```json
{"kind": "photo|video|gif", "width": 1200, "height": 675, "duration_ms": 12345,
 "thumb": "xm_…", "large": "xm_…", "video": "xm_…", "video_too_large": false}
```

`avatar` 改为 `avatar_key`。键由 `xm_` 加上源地址 SHA-256 的前 32 位十六进制组成，所以同一张图片的键总是相同的。键同时也是 `object.read` 使用的对象 id。

| 键 | 来源 |
|---|---|
| `thumb` | 照片或封面，`name=small`（最大 680 px） |
| `large` | 照片或封面，`name=large`（最大 2048 px） |
| `video` | 仅视频和 GIF：选定的一个 mp4 版本，见下文 |
| `avatar_key` | 头像，`_normal.` 换成 `_bigger.`（73 px） |

**视频版本的选择**：Gateway 按 `码率 × 时长 / 8` 估算每个版本的大小，分辨率从 URL 里的 `/宽x高/` 部分读出。优先选短边不超过 720 px、估算不超过 48 MiB 的最高码率版本；没有符合的，就选能装进 48 MiB 的最小版本；仍然没有，就不给 `video` 键，并把 `video_too_large` 设为 true，手机显示「在 X 中观看」。GIF 只有一个版本、没有时长，只要不超过下载上限就采用。

Gateway 用一个有上限的映射记住每个发出去的键对应的源地址和类别（图片或视频）。映射最多 8192 项，超出时淘汰最久未用的。Gateway 只拉取脚本给出的地址，只走 `https`，只访问 `pbs.twimg.com` 和 `video.twimg.com`，重定向也只在这两个主机之间跟随。

### 3.3 Gateway：`xfeed.media`

```
xfeed.media {key} -> {key, state: "ready"|"loading"|"failed", object?: {object_id, size, content_type, sha256}, error?: {code, message}}
```

与 `xfeed.list` 一样，回答从不等待网络。键已在缓存中就回答 `ready`，手机随后用 `object.read` 读取 `object_id`（与键相同）并校验 `sha256`。否则 Gateway 把下载排进队列并回答 `loading`，手机过一会再问（图片每 0.6 秒，视频每 1 秒）。

错误码：

| 错误码 | 含义 | 手机端处理 |
|---|---|---|
| `x_media_unknown` | Gateway 不知道这个键（重启过，或推文已过期） | 刷新推文或打开 X |
| `x_media_gone` | X 回答 403/404/410 | 显示「无法加载」，并提供打开 X |
| `x_media_too_large` | 超过上限（图片 16 MiB，视频 48 MiB；下载到上限即中断） | 显示「在 X 中观看」 |
| `x_media_failed` | 网络或其他失败；2 分钟后再请求会重试 | 显示「重试」 |

**缓存**：文件放在 `<link state>/xfeed-media/` 下，每项是 `<key>.bin` 加 `<key>.json`（内容类型、大小、sha256、来源、最后使用时间）。总容量最多 1 GiB，7 天没用过的会被删除；超过容量时先删最久未用的。缓存里已有的文件即使 Gateway 重启、不再记得来源，也照样能读取。

**下载队列**：图片 4 个工作者，视频 1 个。每个类别有「请求」和「预取」两条队列，工作者总是先取请求队列的任务，所以用户点开的内容不会排在一整页预取后面。已在队列或正在下载的键不会重复排队。失败会被记住 2 分钟（`x_media_gone` 记住 30 分钟），手机的轮询不会反复冲击 X。

**预取**：Gateway 回复 `xfeed.list` 的一页，或回复 `xfeed.replies` 的一页及其主推文时，把这些推文的 `thumb` 和头像以预取优先级排进队列。视频和大图从不预取。

**`object.read`**：`linkOpenObject` 通过 xfeed 缓存解析 `xm_` 开头的 id，主人的任何客户端设备都可以读取。

### 3.4 手机端

现有页面、卡片和入口保持不变（见 `AGENTS.md` 中的 UI 变更边界）。改动如下：

- 头像和卡片首图改为通过 `xfeed.media` 和 `object.read` 加载，不再直接访问 X。视频和 GIF 卡片在封面上显示播放标记。`+N` 角标保留。
- **点卡片上的图片打开查看器**，列表页和推文页都一样。点卡片其他位置的行为不变：在列表里打开推文页，在推文页里打开 X。推文页顶部的「在 X 中打开」按钮保留。
- **查看器**是全屏深色页面，从点击的那一项开始，左右滑动浏览这条推文的所有媒体。页面上有关闭按钮、页码和「在 X 中打开」按钮。
  - 照片：先显示缩略图，`large` 到达后替换。支持缩放（双指捏合或双击）。
  - 视频和 GIF：先显示封面和下载进度（已读字节数 / `size`）。下载完成后用系统播放器播放；GIF 静音循环播放。`video_too_large` 或出错时显示原因和「在 X 中观看」。
- 下载结果存进手机缓存（`xfeed-media`，最多 200 MB，先删最久未用的），以 `xm_` 键命名，并按 `sha256` 校验。

## 4. 第二阶段（未做）

- 边下边播：在手机上做一个本地 HTTP 端点，把播放器的 Range 请求转成 `object.read`。
- 引用推文里的媒体。
- 走局域网时选更高的视频清晰度。

## 5. 验收

- Gateway 单元测试：脚本输出解码成键、视频版本选择、主机白名单、`xfeed.media` 的各个状态、请求优先于预取、缓存上限与重启后仍可读取、`object.read` 读取 `xm_` id。
- 脚本测试：用保存下来的、含照片、视频和 GIF 的 `HomeTimeline` 响应测试 `parse` 段。
- 手机端：列表通过 Gateway 显示头像和缩略图；点图片打开查看器；左右滑动、缩放、播放视频和 GIF、过大和失败状态都正常；原有的卡片点击和「在 X 中打开」仍然正常。
