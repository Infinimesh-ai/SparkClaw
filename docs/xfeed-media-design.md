# X feed pictures and videos in the app

> Language: English | [简体中文](../zh-cn/docs/xfeed-media-design.md)

Date: 2026-12-17. Status: implemented (phase 1). Scope: the X 推荐 page on the phones (JingSi Android and iOS), the `xfeed` link domain in Gateway, and the X userscript (`services/gateway/internal/xfeed/x-for-you.user.js`, kept the same as `automation-script/userscripts/x-for-you`).

## 1. Problem

Before this change, a post carried `media`, at most four picture addresses on `pbs.twimg.com` (photos and video posters only). The phones loaded these pictures straight from X's CDN and showed the first one. Tapping a post sent the user to x.com.

- A phone that cannot reach X's CDN shows no pictures and no avatars. The host browser can reach X, but the phone often cannot.
- The script did not read videos and GIFs. They showed as a still poster, and the only way to watch one was to open X.

## 2. Options considered

| Option | Verdict |
|---|---|
| Gateway downloads every picture and video when it reads a page | Rejected. Most posts in 推荐 are never opened. A video is several to tens of MB, and the feed is read again every 10 minutes. It would cost bandwidth and disk for nothing and slow down feed reads. |
| The phone asks, and only then Gateway downloads | Right for videos and large pictures. If thumbnails also waited for the ask, the list would show empty frames. |
| **Ask-driven with light prefetch and a bounded cache (chosen)** | Gateway prefetches the small things a page shows (thumbnails, avatars) when it answers that page. It fetches large pictures and videos when the phone opens them. Everything goes through one cache with a size limit. |

X's CDN addresses (`pbs.twimg.com`, `video.twimg.com`) are stable static URLs that need no sign-in, so fetching later is safe. Fetching them never touches the X tab, so it does not count against X's rate limit on its timeline API.

## 3. Design

### 3.1 Userscript (2.1.0)

`toPost` reads `legacy.extended_entities.media` (falling back to `entities.media`). Each item becomes:

```json
{"type": "photo|video|animated_gif", "url": "https://pbs.twimg.com/…", "width": 1200, "height": 675,
 "durationMs": 12345, "variants": [{"url": "https://video.twimg.com/…mp4", "bitrate": 832000}]}
```

`url` is the photo or the poster (`media_url_https`). `variants` keeps only `video/mp4` entries on `video.twimg.com` (no HLS playlists). Items whose `url` is not on `pbs.twimg.com` are dropped. At most four items are kept, as before. The DOM export (`getForYouTweets`, the menu) is unchanged.

### 3.2 Gateway: what a post carries

`Post.media` becomes a list of objects. The X addresses stay in Gateway; the phone receives only opaque keys:

```json
{"kind": "photo|video|gif", "width": 1200, "height": 675, "duration_ms": 12345,
 "thumb": "xm_…", "large": "xm_…", "video": "xm_…", "video_too_large": false}
```

and `avatar` is replaced by `avatar_key`. A key is `xm_` plus the first 32 hex digits of the SHA-256 of the exact source URL, so the same picture always gets the same key. The key is also the object id that `object.read` takes.

| Key | Source |
|---|---|
| `thumb` | the photo or poster with `name=small` (at most 680 px) |
| `large` | the photo or poster with `name=large` (at most 2048 px) |
| `video` | (video and gif only) one mp4 variant, see below |
| `avatar_key` | the avatar with `_normal.` → `_bigger.` (73 px) |

**Choosing a video variant.** Gateway estimates each variant's size as `bitrate × duration / 8`, reading the resolution from the `/WxH/` part of the URL. It takes the highest-bitrate variant whose short side is at most 720 px and whose estimate is at most 48 MiB. If there is none, it takes the smallest variant that fits 48 MiB. If none fits, the item has no `video` key and `video_too_large` is true; the phone then offers 在 X 中观看. A GIF has a single variant and no duration, so it is taken as long as the download cap allows.

Gateway remembers every key it has handed out, with its source URL and class (image or video), in a bounded map (8192 entries, least recently used dropped). It fetches only URLs that came from the script, only over `https`, and only from `pbs.twimg.com` or `video.twimg.com`. Redirects are followed only within those hosts.

### 3.3 Gateway: `xfeed.media`

```
xfeed.media {key} -> {key, state: "ready"|"loading"|"failed", object?: {object_id, size, content_type, sha256}, error?: {code, message}}
```

Like `xfeed.list`, the answer never waits for the network. A cached key answers `ready`, and the phone then reads `object_id` (equal to the key) with `object.read` and checks `sha256`. Otherwise Gateway queues the download, answers `loading`, and the phone asks again (every 0.6 s for pictures, 1 s for videos).

Error codes:

| Code | Meaning | Phone |
|---|---|---|
| `x_media_unknown` | Gateway does not hold this key (it restarted, or the post aged out) | Refresh the post or open X |
| `x_media_gone` | X answered 403/404/410 | Show 无法加载 and offer X |
| `x_media_too_large` | Over the cap (pictures 16 MiB, videos 48 MiB; the stream is cut at the cap) | Offer 在 X 中观看 |
| `x_media_failed` | Network or other failure; asking again after 2 minutes retries | Show 重试 |

**Cache.** Files live in `<link state>/xfeed-media/` as `<key>.bin` plus `<key>.json` (content type, size, sha256, source, last use). The cache holds at most 1 GiB, and entries unused for 7 days are dropped; above the limit, the least recently used entries go first. A file in the cache is served even after a restart, when Gateway no longer remembers the key's source.

**Download queues.** Pictures have 4 workers and videos 1. Each class has two queues, asked and prefetch; a worker always takes an asked job first, so a tap is not stuck behind a page of prefetches. A key already queued or running is not queued again. A failure is remembered for 2 minutes (`x_media_gone` for 30 minutes), so the phones' polling does not hammer X.

**Prefetch.** When Gateway answers an `xfeed.list` page, or an `xfeed.replies` page together with its focal post, it queues the `thumb` keys and avatars of those posts at prefetch priority. Videos and large pictures are never prefetched.

**`object.read`.** `linkOpenObject` resolves an `xm_` id through the xfeed cache, for any client device of the owner.

### 3.4 Phones

The existing page, cards and entries stay as they are (`AGENTS.md` UI boundaries). The changes:

- Avatars and the card's first picture load through `xfeed.media` and `object.read` instead of from X. A video or GIF card shows a play mark on its poster. The `+N` badge stays.
- **Tapping a card's picture opens the viewer**, both in the list and on the post page. Tapping anywhere else on the card does what it did before: in the list it opens the post page, and on the post page it opens X. The 在 X 中打开 button in the post page's header stays.
- **The viewer** is a full-screen dark page that pages sideways through the post's media, starting at the one tapped. It has a close button, a page counter and an 在 X 中打开 button.
  - Photo: the thumbnail is shown at once, then replaced by `large` when it arrives. It can be zoomed (pinch or double tap).
  - Video and GIF: the poster is shown with download progress (bytes read out of `size`). When the file is complete it plays with the system player; a GIF loops without sound. With `video_too_large` or an error, the viewer shows the reason and 在 X 中观看.
- Downloads go into the phone's cache (`xfeed-media`, at most 200 MB, least recently used removed first), keyed by `xm_` key and checked against `sha256`.

## 4. Phase 2 (not done)

- Playing while downloading: a local HTTP endpoint on the phone that turns the player's range requests into `object.read` calls.
- Media in quoted posts.
- Choosing a higher video quality when the link path is LAN.

## 5. Acceptance

- Gateway unit tests: script output decoded into keys, variant choice, host allowlist, `xfeed.media` states, asked-before-prefetch ordering, the cache limit and serving after a restart, and `object.read` of an `xm_` id.
- A script test of the `parse` section against a saved `HomeTimeline` response with a photo, a video and a GIF.
- On the phones: the list shows avatars and thumbnails through Gateway; tapping a picture opens the viewer; swiping, zooming, playing a video and a GIF, and the too-large and failed states work. The existing card taps and 在 X 中打开 still work.
