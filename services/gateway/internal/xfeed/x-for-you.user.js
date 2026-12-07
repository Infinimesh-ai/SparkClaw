// ==UserScript==
// @name         X 推荐推文导出
// @namespace    local.automation-script.x-for-you
// @version      1.2.0
// @description  通过 MCP 的 getForYouTweets 读取 X「为你推荐」推文，也可从扩展菜单导出 JSON。
// @match        https://x.com/*
// @run-at       document-idle
// @inject-into  content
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
  let running = false;

  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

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
      const link = document.querySelector(homeLink);
      if (!link) throw new Error('页面上没有 X 首页入口。请确认此标签页已登录 X。');
      link.click();
      if (!await until(() => location.pathname === '/home' && selectedTab(), 10000)) {
        throw new Error('X 首页没有加载出来，请确认此标签页已登录 X。');
      }
    }
    if (!onForYou()) {
      const tab = Array.from(document.querySelectorAll(`${column} [role="tablist"] [role="tab"]`))
        .find(node => forYou.test(node.textContent.trim()));
      if (!tab) throw new Error('X 首页没有「为你推荐」（For you）标签。');
      tab.click();
      if (!await until(onForYou, 5000)) throw new Error('无法切换到 X 的「为你推荐」（For you）。');
    }
    if (fresh) {
      window.scrollTo({ top: 0, behavior: 'instant' });
      await sleep(2500);
    }
    await until(() => document.querySelector(`${column} [role="region"] ${card}`), 10000);
  }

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
    if (running) throw new Error('当前标签页正在读取推荐推文，请稍后再试。');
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
      const posts = await collect(limit, Math.max(5000, 22000 - (Date.now() - started)));
      // 扩展按 JSON 的 UTF-16 字符数限制结果。保留完整推文，并给外层字段留出空间。
      let length = 512;
      const overflow = posts.findIndex(post => {
        length += JSON.stringify(post).length + 1;
        return length > 256 * 1024;
      });
      if (overflow === 0) throw new Error('首条推文超出 MCP 单次返回大小限制。');
      return resultFor(overflow < 0 ? posts : posts.slice(0, overflow), limit);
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
