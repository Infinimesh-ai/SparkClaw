// ==UserScript==
// @name         X 推荐推文导出
// @namespace    local.automation-script.x-for-you
// @version      2.2.0
// @description  通过 MCP 读取 X「为你推荐」推文和推文评论（按页懒加载）、用 X 自己的回复框发评论，也可从扩展菜单导出 JSON。
// @match        https://x.com/*
// @run-at       document-start
// @inject-into  page
// @grant        GM_registerMenuCommand
// @grant        GM_mcp
// @noframes
// ==/UserScript==

(() => {
  'use strict';

  const column = '[data-testid="primaryColumn"]';
  const card = 'article[data-testid="tweet"]';
  const forYou = /^(?:为你推荐|為你推薦|推荐|推薦|For you)$/i;
  const homeLink = 'a[data-testid="AppTabBar_Home_Link"]';
  // 一次 MCP 返回的上限（扩展按 JSON 的 UTF-16 字符数计），给外层字段留出空间。
  const resultBudget = 240 * 1024;
  let running = false;

  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

  /** 以 `code: 说明` 抛出，Gateway 按 code 告诉手机原因。 */
  function fail(code, message) {
    throw new Error(`${code}: ${message}`);
  }

  // --- parse:begin（纯函数，测试直接加载这一段）
  function decodeEntities(text) {
    return text.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, '&');
  }

  /** X 显示计数的方式：1234 → 1.2K。 */
  function compact(value) {
    const n = Number(value);
    if (value === undefined || value === null || value === '' || !Number.isFinite(n)) return '';
    if (n < 1000) return String(n);
    const [unit, size] = n < 1e6 ? ['K', 1e3] : n < 1e9 ? ['M', 1e6] : ['B', 1e9];
    const scaled = n / size;
    return (scaled < 10 ? scaled.toFixed(1) : Math.floor(scaled).toString()).replace(/\.0$/, '') + unit;
  }

  /** 拆掉可见性包装；被删或不可见的推文返回 { unavailable: true }。 */
  function unwrapTweet(result) {
    let r = result;
    if (!r) return null;
    if (r.__typename === 'TweetWithVisibilityResults') r = r.tweet;
    if (!r) return null;
    if (r.__typename === 'TweetTombstone' || r.__typename === 'TweetUnavailable') return { unavailable: true };
    return r.legacy ? r : null;
  }

  function userOf(tweet) {
    const u = tweet.core?.user_results?.result || {};
    return {
      name: u.core?.name || u.legacy?.name || '',
      screenName: u.core?.screen_name || u.legacy?.screen_name || '',
      avatar: u.avatar?.image_url || u.legacy?.profile_image_url_https || '',
    };
  }

  function tweetText(tweet) {
    const legacy = tweet.legacy;
    const note = tweet.note_tweet?.note_tweet_results?.result?.text;
    if (note) return decodeEntities(note).trim();
    let chars = Array.from(legacy.full_text || '');
    const range = legacy.display_text_range;
    // 回复开头的 @提及和结尾的媒体短链不在 display_text_range 里，X 也不显示。
    if (Array.isArray(range) && range.length === 2) chars = chars.slice(range[0], range[1]);
    let text = chars.join('');
    for (const m of legacy.entities?.media || []) if (m.url) text = text.split(m.url).join('');
    for (const u of legacy.entities?.urls || []) if (u.url && u.display_url) text = text.split(u.url).join(u.display_url);
    return decodeEntities(text).trim();
  }

  const pictureHost = /^https:\/\/pbs\.twimg\.com\/(?:media|ext_tw_video_thumb|amplify_video_thumb|tweet_video_thumb)\//;
  const videoHost = /^https:\/\/video\.twimg\.com\//;

  /** 图片、视频与 GIF：照片或封面（url）、尺寸、时长，以及视频的 mp4 版本（不要 HLS）。最多 4 项。 */
  function tweetMedia(legacy) {
    const seen = new Set();
    const out = [];
    for (const m of legacy.extended_entities?.media || legacy.entities?.media || []) {
      const url = m.media_url_https || '';
      if (!pictureHost.test(url) || seen.has(url)) continue;
      seen.add(url);
      const type = m.type === 'video' || m.type === 'animated_gif' ? m.type : 'photo';
      const item = {
        type,
        url,
        width: Number(m.original_info?.width) || 0,
        height: Number(m.original_info?.height) || 0,
      };
      if (type !== 'photo') {
        const info = m.video_info || {};
        if (Number(info.duration_millis) > 0) item.durationMs = Number(info.duration_millis);
        item.variants = (info.variants || [])
          .filter(v => v.content_type === 'video/mp4' && videoHost.test(v.url || ''))
          .map(v => ({ url: v.url, bitrate: Number(v.bitrate) || 0 }));
      }
      out.push(item);
      if (out.length === 4) break;
    }
    return out;
  }

  /** 一条推文结果 → 与 getForYouTweets 相同的字段。转帖返回原推文，context 写明谁转帖。 */
  function toPost(result, context = '') {
    const tweet = unwrapTweet(result);
    if (!tweet || tweet.unavailable) return null;
    const legacy = tweet.legacy;
    const inner = legacy.retweeted_status_result?.result;
    if (inner) {
      const who = userOf(tweet);
      const post = toPost(inner, `${who.name || '@' + who.screenName} 转帖了`);
      if (post) return post;
    }
    const user = userOf(tweet);
    const id = tweet.rest_id || legacy.id_str;
    if (!id || !user.screenName) return null;
    const created = new Date(legacy.created_at);
    return {
      id,
      handle: `@${user.screenName}`,
      author: user.name || `@${user.screenName}`,
      publishedAt: Number.isNaN(created.getTime()) ? '' : created.toISOString(),
      text: tweetText(tweet),
      url: `https://x.com/${user.screenName}/status/${id}`,
      avatar: user.avatar,
      media: tweetMedia(legacy),
      context,
      replies: compact(legacy.reply_count),
      reposts: compact(legacy.retweet_count),
      likes: compact(legacy.favorite_count),
      views: compact(tweet.views?.count),
    };
  }

  /** 在响应里找 timeline 的 instructions（不依赖具体的数据路径名）。 */
  function findInstructions(root) {
    const queue = [[root, 0]];
    while (queue.length) {
      const [node, depth] = queue.shift();
      if (!node || typeof node !== 'object' || depth > 6) continue;
      if (Array.isArray(node.instructions)) return node.instructions;
      for (const value of Object.values(node)) if (value && typeof value === 'object') queue.push([value, depth + 1]);
    }
    return null;
  }

  function timelineEntries(instructions) {
    const entries = [];
    for (const instruction of instructions) {
      if (Array.isArray(instruction.entries)) entries.push(...instruction.entries);
      if (instruction.entry) entries.push(instruction.entry);
    }
    return entries;
  }

  function isBottomCursor(entry) {
    const content = entry.content || {};
    return content.cursorType === 'Bottom' || /^cursor-bottom/.test(entry.entryId || '');
  }

  /** HomeTimeline（为你推荐）一页 → { posts, hasMore }。广告和光标不算推文。 */
  function parseTimeline(json) {
    const instructions = findInstructions(json?.data);
    if (!instructions) throw new Error('x_format: X 推荐时间线的数据结构无法识别。');
    const posts = [];
    let hasMore = false;
    const add = itemContent => {
      if (!itemContent || itemContent.promotedMetadata || itemContent.itemType !== 'TimelineTweet') return;
      const post = toPost(itemContent.tweet_results?.result);
      if (post && !posts.some(p => p.id === post.id)) posts.push(post);
    };
    for (const entry of timelineEntries(instructions)) {
      const content = entry.content || {};
      if (isBottomCursor(entry)) hasMore = true;
      else if (content.itemContent) add(content.itemContent);
      else if (Array.isArray(content.items)) for (const item of content.items) add(item.item?.itemContent);
    }
    return { posts, hasMore };
  }

  /**
   * TweetDetail 一页 → { focal, unavailable, replies, hasMore }。
   * 每个 conversationthread 是一个回复串：第一条回复主推文（depth 0），其后是串内的回复（depth 1）；
   * 串里有「显示回复」光标时，最后一条带 moreInX。第一条不是回复主推文的串（广告、推荐）被丢弃。
   */
  function parseDetail(json, focalId) {
    const instructions = json?.data?.threaded_conversation_with_injections_v2?.instructions || findInstructions(json?.data);
    if (!instructions) throw new Error('x_format: X 推文详情的数据结构无法识别。');
    let focal = null;
    let unavailable = false;
    let hasMore = false;
    const replies = [];
    for (const entry of timelineEntries(instructions)) {
      const id = entry.entryId || '';
      const content = entry.content || {};
      if (isBottomCursor(entry)) {
        hasMore = true;
      } else if (id === `tweet-${focalId}`) {
        const raw = content.itemContent?.tweet_results?.result;
        const tweet = unwrapTweet(raw);
        if (!tweet || tweet.unavailable) unavailable = true;
        else focal = toPost(raw);
      } else if (id.startsWith('conversationthread-') && Array.isArray(content.items)) {
        const threadId = id.slice('conversationthread-'.length);
        const thread = [];
        let more = false;
        for (const item of content.items) {
          const itemContent = item.item?.itemContent;
          if (!itemContent) continue;
          if (itemContent.itemType === 'TimelineTimelineCursor') {
            more = true;
            continue;
          }
          if (itemContent.promotedMetadata || itemContent.itemType !== 'TimelineTweet') continue;
          const tweet = unwrapTweet(itemContent.tweet_results?.result);
          if (!tweet || tweet.unavailable) continue;
          const post = toPost(itemContent.tweet_results.result);
          if (!post) continue;
          thread.push({ ...post, replyTo: tweet.legacy.in_reply_to_status_id_str || '', threadId, depth: thread.length ? 1 : 0, moreInX: false });
        }
        if (!thread.length || thread[0].replyTo !== focalId) continue;
        if (more) thread[thread.length - 1].moreInX = true;
        replies.push(...thread);
      }
    }
    return { focal, unavailable, replies, hasMore };
  }
  // --- parse:end

  // ---------- 拦截 X 自己的 GraphQL 请求（document-start 时装好，页面内导航不会丢） ----------

  const watched = /\/i\/api\/graphql\/[^/]+\/(HomeTimeline|TweetDetail|CreateTweet)(?:\?|$)/;
  const listeners = new Set();
  const recent = []; // 最近抓到的请求（xfeedProbe 用来核对）
  const problems = { signedOut: 0, rateLimited: 0 };

  /** GraphQL variables: in the query of a GET, in the JSON body of a POST (X posts HomeTimeline). */
  function variablesOf(url, body) {
    try {
      if (typeof body === 'string' && body.startsWith('{')) {
        const variables = JSON.parse(body).variables;
        if (variables && typeof variables === 'object') return variables;
      }
    } catch {
      // Not JSON: fall back to the query.
    }
    try {
      return JSON.parse(new URL(url, location.origin).searchParams.get('variables') || '{}');
    } catch {
      return {};
    }
  }

  function deliver(op, url, status, json, body) {
    const event = { op, url, status, json, at: Date.now(), variables: variablesOf(url, body) };
    recent.push({ op, status, at: event.at, cursor: Boolean(event.variables.cursor), focal: event.variables.focalTweetId || '' });
    if (recent.length > 20) recent.shift();
    if (status === 401 || status === 403) problems.signedOut = event.at;
    if (status === 429) problems.rateLimited = event.at;
    if (op === 'TweetDetail' && json) recordDetail(event);
    for (const listener of listeners) {
      try {
        listener(event);
      } catch (error) {
        console.error(error);
      }
    }
  }

  const pageFetch = window.fetch;
  window.fetch = function (input, init) {
    const promise = pageFetch.apply(this, arguments);
    try {
      const url = typeof input === 'string' ? input : input?.url || String(input);
      const match = watched.exec(url);
      const body = typeof init?.body === 'string' ? init.body : '';
      if (match) {
        promise.then(response => response.clone().json()
          .then(json => deliver(match[1], url, response.status, json, body), () => deliver(match[1], url, response.status, null, body)))
          .catch(() => {});
      }
    } catch {
      // 记录失败不影响页面自己的请求。
    }
    return promise;
  };

  const xhrOpen = XMLHttpRequest.prototype.open;
  const xhrSend = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.open = function (method, url) {
    this.__xfeedUrl = String(url);
    return xhrOpen.apply(this, arguments);
  };
  XMLHttpRequest.prototype.send = function (body) {
    const url = this.__xfeedUrl || '';
    const match = watched.exec(url);
    const sent = typeof body === 'string' ? body : '';
    if (match) {
      this.addEventListener('load', () => {
        let json = null;
        try {
          json = this.responseType === 'json' ? this.response
            : this.responseType === '' || this.responseType === 'text' ? JSON.parse(this.responseText) : null;
        } catch {
          json = null;
        }
        deliver(match[1], url, this.status, json, sent);
      });
    }
    return xhrSend.apply(this, arguments);
  };

  /** 等下一次满足条件的请求；超时返回 null。 */
  function nextResponse(test, timeoutMs) {
    return new Promise(resolve => {
      const listener = event => {
        if (!test(event)) return;
        listeners.delete(listener);
        clearTimeout(timer);
        resolve(event);
      };
      const timer = setTimeout(() => {
        listeners.delete(listener);
        resolve(null);
      }, timeoutMs);
      listeners.add(listener);
    });
  }

  // ---------- 推文详情：按主推文记下抓到的每一页 ----------

  const details = new Map(); // focalId → { focal, unavailable, pages: [{ replies, hasMore }] }

  function recordDetail(event) {
    const focalId = String(event.variables.focalTweetId || '');
    if (!/^\d+$/.test(focalId)) return;
    let page;
    try {
      page = parseDetail(event.json, focalId);
    } catch (error) {
      details.set(focalId, { error: error.message, pages: [] });
      return;
    }
    let detail = details.get(focalId);
    // 没有 cursor 是第一页：重新打开推文时从头记。
    if (!event.variables.cursor || !detail || detail.error) {
      detail = { focal: null, unavailable: false, pages: [] };
      details.set(focalId, detail);
    }
    if (page.focal) detail.focal = page.focal;
    if (page.unavailable) detail.unavailable = true;
    detail.pages.push({ replies: page.replies, hasMore: page.hasMore });
    if (details.size > 30) details.delete(details.keys().next().value);
  }

  // ---------- 页面状态与导航 ----------

  const signInPage = /^\/(?:login|i\/flow\/login|logout)/;

  function checkSignedIn() {
    if (signInPage.test(location.pathname)) fail('x_signed_out', '后端浏览器中的 X 未登录。');
    if (Date.now() - problems.signedOut < 60000) fail('x_signed_out', 'X 拒绝了请求，后端浏览器中的 X 可能已退出登录。');
    if (Date.now() - problems.rateLimited < 60000) fail('x_rate_limited', 'X 暂时限制了访问频率，请稍后再试。');
  }

  /** 在 X 的单页应用里换地址，不刷新页面（MCP 通道和拦截都留在这个文档里）。 */
  function spaGo(path) {
    if (location.pathname === path) return;
    history.pushState({}, '', path);
    window.dispatchEvent(new PopStateEvent('popstate', { state: {} }));
  }

  function selectedTab() {
    return document.querySelector(`${column} [role="tablist"] [role="tab"][aria-selected="true"]`);
  }

  function onForYou() {
    return location.pathname === '/home' && forYou.test(selectedTab()?.textContent.trim() || '');
  }

  async function until(test, timeoutMs) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      if (test()) return true;
      await sleep(250);
    }
    return test();
  }

  /**
   * Brings the tab to 首页 › 为你推荐 without reloading it (the MCP channel lives in this document).
   * With fresh, clicking 首页 while already there scrolls X's timeline to the top and loads newer posts.
   */
  async function goForYou(fresh) {
    if (location.pathname !== '/home' || fresh) {
      // 刚重新加载（如脚本升级后）时 X 还没渲染出侧栏：先等它，登录页才算未登录。
      await until(() => document.querySelector(homeLink) || signInPage.test(location.pathname), 10000);
      checkSignedIn();
      const link = document.querySelector(homeLink);
      if (link) link.click();
      else spaGo('/home');
      if (!await until(() => location.pathname === '/home' && selectedTab(), 10000)) {
        checkSignedIn();
        fail('x_loading', 'X 首页还没加载出来，请稍后再试。');
      }
    }
    if (!onForYou()) {
      const tab = Array.from(document.querySelectorAll(`${column} [role="tablist"] [role="tab"]`))
        .find(node => forYou.test(node.textContent.trim()));
      if (!tab) fail('x_format', 'X 首页没有「为你推荐」（For you）标签。');
      tab.click();
      if (!await until(onForYou, 5000)) fail('x_format', '无法切换到 X 的「为你推荐」（For you）。');
    }
    if (fresh) window.scrollTo({ top: 0, behavior: 'instant' });
  }

  function scrollToEnd() {
    window.scrollTo({ top: document.documentElement.scrollHeight, behavior: 'instant' });
  }

  /** 把结果截到 MCP 单次返回的大小以内，保留完整条目。 */
  function fit(items, outer) {
    let length = JSON.stringify(outer).length + 64;
    const kept = [];
    for (const item of items) {
      length += JSON.stringify(item).length + 1;
      if (length > resultBudget) break;
      kept.push(item);
    }
    return kept;
  }

  // ---------- MCP 入口：推荐流一页 ----------

  /**
   * fresh：回到「为你推荐」顶部，等 X 重新加载时间线，返回第一页。
   * 否则：在「为你推荐」滚到底，等 X 加载下一页，返回这期间抓到的推文。
   */
  async function xfeedTimeline({ params }) {
    const fresh = params?.fresh === true;
    return exclusive(async () => {
      checkSignedIn();
      const pages = [];
      const collect = event => {
        if (event.op === 'HomeTimeline') pages.push(event);
      };
      listeners.add(collect);
      try {
        const wasHome = location.pathname === '/home';
        await goForYou(fresh);
        const deadline = Date.now() + 12000;
        if (fresh || !wasHome) {
          // 回到首页时 X 会先请求第一页（或从缓存显示）；没有就向下滚。
          await nextResponse(e => e.op === 'HomeTimeline', 4000);
        }
        while (Date.now() < deadline && !(fresh ? pages.length : pages.some(e => e.variables.cursor))) {
          checkSignedIn();
          if (!fresh) scrollToEnd();
          await nextResponse(e => e.op === 'HomeTimeline', 1500);
        }
      } finally {
        listeners.delete(collect);
      }
      checkSignedIn();
      const ok = pages.filter(e => e.status === 200 && e.json);
      if (!ok.length) {
        if (fresh) fail('x_timeout', 'X 没有重新加载推荐时间线，请稍后再试。');
        return { posts: [], hasMore: true, pages: 0 };
      }
      const posts = [];
      let hasMore = false;
      for (const event of ok) {
        const page = parseTimeline(event.json);
        for (const post of page.posts) if (!posts.some(p => p.id === post.id)) posts.push(post);
        hasMore = page.hasMore;
      }
      const outer = { hasMore, pages: ok.length };
      return { ...outer, posts: fit(posts, outer) };
    });
  }

  // ---------- MCP 入口：一条推文的评论 ----------

  /**
   * id：主推文；pages：Gateway 已经拿到的页数。
   * 不在这条推文上时先打开它（页面内导航），然后向下滚，直到抓到第 pages+1 页或没有更多。
   * 返回第 pages 页之后的回复，以及当前一共抓到的页数。
   */
  async function xfeedReplies({ params }) {
    const id = String(params?.id || '');
    const known = params?.pages === undefined ? 0 : params.pages;
    if (!/^\d{1,25}$/.test(id)) throw new Error('id 应为推文的数字 ID。');
    if (!Number.isInteger(known) || known < 0 || known > 200) throw new Error('pages 应为 0 到 200 的整数。');
    return exclusive(async () => {
      checkSignedIn();
      const deadline = Date.now() + 12000;
      const here = (/\/status\/(\d+)/.exec(location.pathname) || [])[1] === id;
      if (!here || !details.get(id)?.pages.length) {
        details.delete(id);
        const first = nextResponse(e => e.op === 'TweetDetail' && String(e.variables.focalTweetId) === id && !e.variables.cursor, 6000);
        spaGo(`/i/status/${id}`);
        if (!await first && !details.get(id)?.pages.length) {
          checkSignedIn();
          // 页面内导航没有生效时整页打开：这次调用会随旧文档取消，Gateway 重试时新页面已抓到第一页。
          location.assign(`https://x.com/i/status/${id}`);
          fail('x_navigating', '正在打开推文页面。');
        }
      }
      let detail = details.get(id);
      while (detail && !detail.error && !detail.unavailable && detail.pages.length < known + 1
        && detail.pages[detail.pages.length - 1].hasMore && Date.now() < deadline) {
        checkSignedIn();
        scrollToEnd();
        await nextResponse(e => e.op === 'TweetDetail' && String(e.variables.focalTweetId) === id, 1500);
        detail = details.get(id);
      }
      checkSignedIn();
      if (!detail) fail('x_timeout', 'X 没有加载这条推文。');
      if (detail.error) throw new Error(detail.error);
      if (detail.unavailable && !detail.focal) fail('x_not_visible', '这条推文已删除或不可见。');
      const last = detail.pages[detail.pages.length - 1];
      const replies = [];
      for (const page of detail.pages.slice(known)) {
        for (const reply of page.replies) if (!replies.some(r => r.id === reply.id)) replies.push(reply);
      }
      const outer = { focal: detail.focal, pages: detail.pages.length, hasMore: Boolean(last?.hasMore) };
      return { ...outer, replies: fit(replies, outer) };
    });
  }

  // ---------- MCP 入口：回复一条推文 ----------

  const dialog = '[role="dialog"]';

  /** 推文页里 id 这条推文的卡片（时间链接指向 /status/id，不算引用卡）。 */
  function articleOf(id) {
    return Array.from(document.querySelectorAll(`${column} ${card}`)).find(article => {
      if (article.parentElement.closest(card)) return false;
      return Array.from(article.querySelectorAll('a[href] time[datetime]')).some(time => {
        const link = time.closest('a[href]');
        return link.closest(card) === article && new RegExp(`/status/${id}/?$`).test(new URL(link.href).pathname);
      });
    });
  }

  function composerOf(box) {
    return box?.querySelector('[data-testid="tweetTextarea_0"]') || null;
  }

  /** 比较时不计空白：X 的编辑器会把换行放进不同的块里。 */
  function squash(text) {
    return String(text || '').replace(/\s+/g, '');
  }

  /** 用粘贴放入文字（X 的编辑器当作输入，换行保留）；没生效再用 insertText。 */
  async function typeInto(editor, text) {
    editor.focus();
    const data = new DataTransfer();
    data.setData('text/plain', text);
    editor.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
    if (await until(() => squash(editor.textContent) === squash(text), 1500)) return true;
    editor.focus();
    document.execCommand('selectAll', false);
    document.execCommand('insertText', false, text);
    return until(() => squash(editor.textContent) === squash(text), 1500);
  }

  /** 关掉回复对话框并丢弃草稿，让标签页恢复原样。 */
  async function closeComposer() {
    const box = document.querySelector(dialog);
    if (!box || !composerOf(box)) return;
    box.querySelector('[data-testid="app-bar-close"]')?.click();
    await until(() => document.querySelector('[data-testid="confirmationSheetConfirm"]') || !composerOf(document.querySelector(dialog)), 2000);
    // 「放弃」草稿；没有询问时对话框已经关了。
    document.querySelector('[data-testid="confirmationSheetConfirm"]')?.click();
    await until(() => !composerOf(document.querySelector(dialog)), 2000);
  }

  /** CreateTweet 的响应 → { reply } 或以 X 的说明失败。 */
  function createdReply(event, id) {
    const errors = Array.isArray(event.json?.errors) ? event.json.errors : [];
    const result = event.json?.data?.create_tweet?.tweet_results?.result;
    if (event.status === 200 && result) {
      const post = toPost(result);
      if (post) return { reply: { ...post, replyTo: id } };
    }
    if (event.status === 401 || (event.status === 403 && !errors.length)) fail('x_signed_out', 'X 拒绝了请求，后端浏览器中的 X 可能已退出登录。');
    if (event.status === 429) fail('x_rate_limited', 'X 暂时限制了访问频率，请稍后再试。');
    const message = errors.map(e => e?.message).filter(Boolean).join('；');
    fail('x_reply_rejected', message ? `X 没有发出这条评论：${message}` : `X 没有发出这条评论（${event.status}）。`);
  }

  /**
   * id：被回复的推文；text：评论内容。打开这条推文，点它的回复按钮，在 X 的输入框里放入文字并点「回复」，
   * 以 X 的 CreateTweet 响应确认。返回 { reply }。点了「回复」却没等到响应时以 x_reply_unconfirmed 失败。
   */
  async function xfeedReply({ params }) {
    const id = String(params?.id || '');
    const text = typeof params?.text === 'string' ? params.text.trim() : '';
    if (!/^\d{1,25}$/.test(id)) throw new Error('id 应为推文的数字 ID。');
    if (!text || text.length > 25000) throw new Error('text 应为 1 到 25000 个字符。');
    return exclusive(async () => {
      checkSignedIn();
      if ((/\/status\/(\d+)/.exec(location.pathname) || [])[1] !== id) {
        spaGo(`/i/status/${id}`);
        if (!await until(() => articleOf(id), 6000)) {
          checkSignedIn();
          // 页面内导航没有生效时整页打开：还没输入任何内容，Gateway 会在新页面上再调用一次。
          location.assign(`https://x.com/i/status/${id}`);
          fail('x_navigating', '正在打开推文页面。');
        }
      }
      if (!await until(() => articleOf(id), 6000)) {
        checkSignedIn();
        fail('x_loading', 'X 还没显示这条推文，请稍后再试。');
      }
      const article = articleOf(id);
      const reply = Array.from(article.querySelectorAll('[data-testid="reply"]')).find(node => node.closest(card) === article);
      if (!reply) fail('x_reply_rejected', 'X 没有为这条推文显示回复按钮，可能不允许回复。');
      await closeComposer();
      reply.click();
      let clicked = false;
      try {
        if (!await until(() => composerOf(document.querySelector(dialog)), 5000)) {
          fail('x_reply_rejected', 'X 没有打开回复框，这条推文可能不允许你回复。');
        }
        const box = document.querySelector(dialog);
        if (!await typeInto(composerOf(box), text)) fail('x_format', '无法在 X 的回复框里输入文字。');
        const ready = () => {
          const button = box.querySelector('[data-testid="tweetButton"]');
          return button && button.getAttribute('aria-disabled') !== 'true' && !button.disabled ? button : null;
        };
        if (!await until(ready, 3000)) {
          // X 在超出字数时把计数圈标成负数并禁用按钮。
          const over = box.querySelector('[data-testid="countdown-circle"], [role="progressbar"]');
          if (over && /-\d/.test(over.textContent || over.getAttribute('aria-valuenow') || '')) fail('x_reply_too_long', '评论超出了 X 的字数限制。');
          fail('x_reply_rejected', 'X 的「回复」按钮不可用，可能超出了字数限制。');
        }
        const created = nextResponse(e => e.op === 'CreateTweet' && String(e.variables?.reply?.in_reply_to_tweet_id || '') === id, 12000);
        ready().click();
        clicked = true;
        const event = await created;
        if (!event) fail('x_reply_unconfirmed', '点了「回复」，但没有等到 X 的结果，请在 X 上查看是否已发出。');
        return createdReply(event, id);
      } catch (error) {
        // 发出前失败，或 X 拒绝了：关掉对话框、丢弃草稿。
        if (!clicked || !/^x_reply_unconfirmed/.test(error.message)) await closeComposer().catch(() => {});
        throw error;
      }
    });
  }

  /** 最近抓到的请求名称和状态，用来核对拦截是否生效。 */
  function xfeedProbe() {
    return { url: location.href, recent: recent.slice(), cachedDetails: Array.from(details.keys()) };
  }

  // ---------- 原有的 DOM 读取（getForYouTweets 与菜单导出） ----------

  function readText(element) {
    if (!element) return '';
    const copy = element.cloneNode(true);
    for (const img of copy.querySelectorAll('img[alt]')) img.replaceWith(img.alt);
    for (const br of copy.querySelectorAll('br')) br.replaceWith('\n');
    return copy.textContent.trim();
  }

  /** The count X shows on an action button ("1.2K"), or '' when it shows none. */
  function count(article, isOuter, testIds) {
    const button = Array.from(article.querySelectorAll(testIds.map(id => `[data-testid="${id}"]`).join(',')))
      .find(isOuter);
    return button?.textContent.trim() || '';
  }

  function readPost(article) {
    // 引用卡可以带有自己的作者、时间和正文。
    if (article.parentElement.closest(card)) return null;
    const isOuter = node => node.closest(card) === article && !node.closest('[role="link"]');
    const author = Array.from(article.querySelectorAll('[data-testid="User-Name"]')).find(isOuter);
    const time = author?.querySelector('time[datetime]');
    const link = time?.closest('a[href]');
    if (!link || article.querySelector('[data-testid="promotedIndicator"]')) return null;
    const url = new URL(link.href);
    const match = /^\/(\w+)\/status\/(\d+)\/?$/.exec(url.pathname);
    if (url.origin !== location.origin || !match) return null;
    const [, handle, id] = match;
    const profile = Array.from(author.querySelectorAll('a[href]')).find(anchor =>
      anchor.pathname.toLowerCase() === `/${handle.toLowerCase()}`);
    const body = Array.from(article.querySelectorAll('[data-testid="tweetText"]')).find(isOuter);
    const avatar = Array.from(article.querySelectorAll('[data-testid="Tweet-User-Avatar"] img[src]'))
      .find(img => img.closest(card) === article);
    // 图片与视频封面，不含引用卡里的。
    const media = Array.from(article.querySelectorAll('[data-testid="tweetPhoto"] img[src], [data-testid="videoPlayer"] video[poster]'))
      .filter(node => node.closest(card) === article && !node.closest('[role="link"][tabindex]:not([href])'))
      .map(node => node.getAttribute('src') || node.getAttribute('poster'))
      .filter(src => /^https:\/\/pbs\.twimg\.com\/(?:media|ext_tw_video_thumb|amplify_video_thumb|tweet_video_thumb)\//.test(src))
      .filter((src, index, all) => all.indexOf(src) === index)
      .slice(0, 4);
    const views = Array.from(article.querySelectorAll('a[href$="/analytics"]')).find(node => node.closest(card) === article);
    const social = article.querySelector('[data-testid="socialContext"]');
    return {
      id,
      handle: `@${handle}`,
      author: readText(profile) || `@${handle}`,
      publishedAt: time.getAttribute('datetime'),
      text: readText(body),
      url: `${url.origin}/${handle}/status/${id}`,
      avatar: avatar?.src || '',
      media,
      context: social ? readText(social) : '',
      replies: count(article, isOuter, ['reply']),
      reposts: count(article, isOuter, ['retweet', 'unretweet']),
      likes: count(article, isOuter, ['like', 'unlike']),
      views: views?.textContent.trim() || '',
    };
  }

  async function collect(limit, timeoutMs) {
    const posts = new Map();
    const startY = window.scrollY;
    const deadline = Date.now() + timeoutMs;
    let lastProgress = Date.now();
    let previousY = startY;
    try {
      while (Date.now() < deadline) {
        if (!onForYou()) throw new Error('请在已登录的 X 主页选中「为你推荐」（For you），加载后重试。');
        const size = posts.size;
        for (const article of document.querySelectorAll(`${column} [role="region"] ${card}`)) {
          const post = readPost(article);
          if (post) posts.set(post.id, post);
          if (posts.size === limit) break;
        }
        if (posts.size === limit) break;
        if (posts.size > size || window.scrollY !== previousY) lastProgress = Date.now();
        if (Date.now() - lastProgress >= 8000) break;
        previousY = window.scrollY;
        window.scrollBy({ top: Math.max(1, Math.floor(window.innerHeight * 0.8)), behavior: 'instant' });
        await sleep(500);
      }
    } finally {
      if (window.scrollY !== startY && onForYou()) window.scrollTo({ top: startY, behavior: 'instant' });
    }
    if (!posts.size) throw new Error('未读取到推文。请确认推荐时间线已加载，再重新导出。');
    return Array.from(posts.values());
  }

  async function exclusive(work) {
    if (running) throw new Error('x_busy: 当前标签页正在读取 X，请稍后再试。');
    running = true;
    try {
      return await work();
    } finally {
      running = false;
    }
  }

  function resultFor(posts, requested) {
    return { timeline: 'for_you', exportedAt: new Date().toISOString(), requested,
      count: posts.length, partial: posts.length < requested, posts };
  }

  async function getForYouTweets({ params }) {
    if (params != null && (typeof params !== 'object' || Array.isArray(params)
        || Object.keys(params).some(key => key !== 'limit' && key !== 'fresh'))) {
      throw new Error('参数应为仅含可选字段 limit 和 fresh 的对象。');
    }
    const limit = params?.limit === undefined ? 20 : params.limit;
    if (!Number.isInteger(limit) || limit < 1 || limit > 100) throw new Error('limit 应为 1 到 100 的整数。');
    if (params?.fresh !== undefined && typeof params.fresh !== 'boolean') throw new Error('fresh 应为布尔值。');
    return exclusive(async () => {
      const started = Date.now();
      await goForYou(params?.fresh === true);
      if (params?.fresh === true) await sleep(2500);
      await until(() => document.querySelector(`${column} [role="region"] ${card}`), 10000);
      const posts = await collect(limit, Math.max(5000, 22000 - (Date.now() - started)));
      const kept = fit(posts, { timeline: 'for_you', exportedAt: '', requested: limit, count: 0, partial: false });
      if (!kept.length) throw new Error('首条推文超出 MCP 单次返回大小限制。');
      return resultFor(kept, limit);
    });
  }

  if (typeof GM_mcp !== 'undefined' && typeof GM_mcp.register === 'function') {
    GM_mcp.register({
      getForYouTweets: {
        description: '读取当前已登录 X 主页「为你推荐」的推文；不在首页时先切换过去。fresh 为 true 时先回到顶部加载最新推文。返回 posts、实际条数 count 和 partial。建议 script_call 设置 timeoutMs 为 25000。',
        inputSchema: { type: 'object', properties: {
          limit: { type: 'integer', minimum: 1, maximum: 100, default: 20 },
          fresh: { type: 'boolean', default: false },
        }, additionalProperties: false },
        handle: getForYouTweets,
      },
      xfeedTimeline: {
        description: '读取「为你推荐」的一页（拦截 X 的 HomeTimeline 请求）。fresh 为 true 时回到顶部重新加载并返回第一页，否则滚到底加载下一页。返回 posts、hasMore。约 12 秒内完成。',
        inputSchema: { type: 'object', properties: { fresh: { type: 'boolean', default: false } }, additionalProperties: false },
        handle: xfeedTimeline,
      },
      xfeedReplies: {
        description: '读取一条推文的评论（拦截 X 的 TweetDetail 请求）。id 为推文 ID，pages 为已取得的页数；返回之后新加载的 replies、focal、累计页数 pages 和 hasMore。约 12 秒内完成。',
        inputSchema: { type: 'object', properties: {
          id: { type: 'string', pattern: '^\\d{1,25}$' },
          pages: { type: 'integer', minimum: 0, maximum: 200, default: 0 },
        }, required: ['id'], additionalProperties: false },
        handle: xfeedReplies,
      },
      xfeedReply: {
        description: '用 X 自己的回复框回复一条推文：id 为被回复的推文 ID，text 为评论内容。以 X 的 CreateTweet 响应确认，返回发出的 reply。建议 script_call 设置 timeoutMs 为 25000。',
        inputSchema: { type: 'object', properties: {
          id: { type: 'string', pattern: '^\\d{1,25}$' },
          text: { type: 'string', minLength: 1, maxLength: 25000 },
        }, required: ['id', 'text'], additionalProperties: false },
        handle: xfeedReply,
      },
      xfeedProbe: {
        description: '列出最近拦截到的 HomeTimeline / TweetDetail 请求（名称、状态、是否带 cursor），用于核对。',
        handle: xfeedProbe,
      },
    }).catch(console.error);
  }

  function download(result) {
    const blob = new Blob([JSON.stringify(result, null, 2)], { type: 'application/json;charset=utf-8' });
    const href = URL.createObjectURL(blob);
    const anchor = document.createElement('a');
    anchor.href = href;
    anchor.download = `x-for-you-${result.exportedAt.replace(/[:.]/g, '-')}.json`;
    document.body.append(anchor);
    try {
      anchor.click();
    } finally {
      anchor.remove();
      setTimeout(() => URL.revokeObjectURL(href), 30000);
    }
  }

  GM_registerMenuCommand('导出推荐推文（JSON）', async () => {
    if (running) return alert('正在导出推荐推文，请稍候。');
    if (!onForYou()) return alert('请打开 X 主页，选中「为你推荐」（For you），等推文出现后再导出。');
    const input = prompt('要导出多少条推荐推文？请输入 1 到 100 的整数。', '20');
    if (input === null) return;
    const limit = Number(input.trim());
    if (!Number.isInteger(limit) || limit < 1 || limit > 100) return alert('请输入 1 到 100 的整数。');
    try {
      const posts = await exclusive(() => collect(limit, 90000));
      download(resultFor(posts, limit));
      if (posts.length < limit) alert(`时间线在等待期内只加载了 ${posts.length} 条可导出的推文，已按实际条数导出。`);
    } catch (error) {
      alert(error.message);
    }
  });
})();
