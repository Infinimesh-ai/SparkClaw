// ==UserScript==
// @name         淘宝商品搜索（MCP）
// @namespace    local.automation-script.product-search
// @version      1.1.0
// @description  按商品名称、品牌或型号搜索淘宝，返回商品详情、展示价格及其条件。
// @match        https://www.taobao.com/*
// @match        https://s.taobao.com/search*
// @run-at       document-start
// @inject-into  auto
// @noframes
// @grant        GM_mcp
// @grant        GM_registerMcpHandler
// @grant        GM_openInTab
// @grant        GM_getValue
// @grant        GM.setValue
// @grant        GM.deleteValue
// @grant        GM_addValueChangeListener
// @grant        GM_removeValueChangeListener
// ==/UserScript==

(() => {
  'use strict';
  const fields = {
    name: '商品名称，如无线鼠标',
    brand: '品牌，如罗技',
    model: '型号，如 M650',
    specification: '规格、尺寸、颜色或容量',
    keywords: '其他搜索关键词',
  };
  const inputSchema = {
    type: 'object',
    properties: {
      ...Object.fromEntries(Object.entries(fields).map(([key, description]) =>
        [key, { type: 'string', description, minLength: 1, maxLength: 200 }])),
      limit: { type: 'integer', minimum: 1, maximum: 20, default: 5 },
    },
    anyOf: Object.keys(fields).map(key => ({ required: [key] })),
    additionalProperties: false,
  };

  function parseInput(params) {
    if (!params || typeof params !== 'object' || Array.isArray(params)) throw new Error('请传入商品信息对象');
    for (const key of Object.keys(params)) {
      if (!Object.hasOwn(inputSchema.properties, key)) throw new Error(`不支持的参数：${key}`);
    }
    const terms = [];
    for (const key of Object.keys(fields)) {
      if (params[key] === undefined) continue;
      if (typeof params[key] !== 'string' || params[key].length > 200) throw new Error(`${key} 需要 200 字以内的文本`);
      const term = params[key].trim().replace(/\s+/g, ' ');
      if (term && !terms.includes(term)) terms.push(term);
    }
    if (!terms.length) throw new Error('请至少提供商品名称、品牌、型号、规格或关键词之一');
    const limit = params.limit === undefined ? 5 : params.limit;
    if (!Number.isInteger(limit) || limit < 1 || limit > 20) throw new Error('limit 需要 1 至 20 的整数');
    return { query: terms.join(' '), limit };
  }
  // Bundled into each standalone userscript by build.mjs.
  function clean(value, max = 500) {
    if (typeof value !== 'string' && typeof value !== 'number') return null;
    return String(value).replace(/\s+/g, ' ').trim().slice(0, max) || null;
  }

  function plainTitle(value) {
    // The APIs use inline markup to highlight matches. Never insert it into the live page.
    return clean(clean(value, 2000)?.replace(/<[^>]*>/g, '').replace(/&amp;/g, '&'));
  }

  function textAt(element, selector) {
    return clean(element.querySelector(selector)?.textContent);
  }

  function imageUrl(value) {
    const raw = clean(value, 1500);
    if (!raw || !/^(?:https?:)?\/\//i.test(raw)) return null;
    try {
      const url = new URL(raw, 'https://localhost');
      return url.href;
    } catch { return null; }
  }

  function cardImage(card, selector) {
    const image = card.querySelector(selector);
    return imageUrl(image?.currentSrc) || imageUrl(image?.getAttribute('data-lazy-img'))
      || imageUrl(image?.getAttribute('src'));
  }

  function priceFields(value, label) {
    const priceText = clean(value, 80);
    const number = priceText?.replace(/^[¥￥]\s*/, '');
    const exact = /^(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d+)?$/.test(number || '');
    return { price: exact ? Number(number.replace(/,/g, '')) : null,
      priceText, priceLabel: clean(label, 80), currency: 'CNY' };
  }

  function selectItems(items, limit) {
    const seen = new Set();
    return items.filter(item => {
      if (!item?.id || !item.title || !/^\d+$/.test(item.id) || seen.has(item.id)) return false;
      seen.add(item.id);
      return true;
    }).slice(0, limit);
  }

  function searchAddress(site, query) {
    const url = new URL(site.path, site.origin);
    url.search = site.param + '=' + encodeURIComponent(query);
    return url.href;
  }

  function accessState() {
    const visible = el => !!el && !!el.getClientRects().length;
    if (/安全验证|验证码|安全校验/.test(document.title) ||
        [...document.querySelectorAll('iframe[src*="punish"], iframe[src*="captcha"], #J_Checkcode, #nocaptcha')]
          .some(visible)) return 'verification_required';
    if (/用户登录|会员登录|欢迎登录/.test(document.title) ||
        [...document.querySelectorAll('iframe[src*="login.taobao.com"], iframe[src*="passport.jd.com"]')]
          .some(visible)) return 'login_required';
    return null;
  }

  const messages = {
    login_required: '请在 Chrome 打开 searchUrl，完成站点登录后重新调用。',
    verification_required: '请在 Chrome 打开 searchUrl，完成站点验证后重新调用。',
    search_unavailable: '未能确认搜索结果。请打开 searchUrl 检查页面是否已加载、需要登录或验证，然后重试。',
  };

  function readSearchPage(site, request, deadline) {
    return new Promise(resolve => {
      let timer, observer, pending, previousIds, lastChange = 0, finished = false;
      const finish = result => {
        if (finished) return;
        finished = true;
        clearInterval(timer);
        observer.disconnect();
        document.removeEventListener('load', check, true);
        resolve(result);
      };
      function check() {
        if (finished) return;
        const page = new URL(location.href);
        if (page.origin === site.origin && page.searchParams.get(site.param) === request.query) {
          // Some versions preload a first-party search response before rendering the cards.
          const preload = site.preload?.(request.query);
          if (preload && preload !== pending) {
            pending = preload;
            Promise.resolve(preload).then(response => {
              const result = site.parseNetwork(response, request.limit);
              if (result) finish(result);
            }).catch(() => {});
          }
          const blocked = accessState();
          if (blocked) return finish({ status: blocked });
          if (site.empty()) return finish({ status: 'no_results', source: 'page', items: [] });
          const items = selectItems(site.readCards(), request.limit);
          const ids = items.map(item => item.id).join(',');
          const now = Date.now();
          if (ids !== previousIds) { previousIds = ids; lastChange = now; }
          const settled = items.length >= request.limit || now - lastChange >= 800;
          if (items.length && ((settled && items.every(item => item.priceText)) || now >= deadline)) {
            return finish({ status: 'ok', source: 'page', items });
          }
        }
        if (Date.now() >= deadline) finish({ status: 'search_unavailable' });
      }
      observer = new MutationObserver(check);
      observer.observe(document, { childList: true, subtree: true, characterData: true });
      document.addEventListener('load', check, true);
      timer = setInterval(check, 350);
      check();
    });
  }

  async function openSearch(request, url) {
    const key = 'product-search-' + crypto.randomUUID();
    const deadline = Date.now() + 16000;
    await GM.setValue(key, { query: request.query, limit: request.limit, deadline });
    let listener, timer, tab;
    try {
      return await new Promise((resolve, reject) => {
        listener = GM_addValueChangeListener(key, (_key, _old, value) => {
          if (value?.result) resolve(value.result);
        });
        timer = setTimeout(() => resolve({ status: 'search_unavailable' }), 17500);
        try {
          tab = GM_openInTab(url + '#' + key, { active: false, insert: true });
          tab.onclose = () => resolve({ status: 'search_unavailable' });
        } catch (err) { reject(err); }
      });
    } finally {
      clearTimeout(timer);
      if (listener) GM_removeValueChangeListener(listener);
      tab?.close();
      await GM.deleteValue(key);
    }
  }

  async function search(site, params) {
    const request = parseInput(params);
    const searchUrl = searchAddress(site, request.query);
    let result = await site.search?.(request);
    if (!result) result = await openSearch(request, searchUrl);
    return { platform: site.label, query: request.query, searchUrl, observedAt: new Date().toISOString(),
      items: [], ...result, ...(messages[result.status] && { message: messages[result.status] }) };
  }

  function start(site) {
    const named = typeof GM_mcp !== 'undefined' && typeof GM_mcp.register === 'function';
    if (!named && typeof GM_registerMcpHandler !== 'function') return;
    const key = location.hash.slice(1);
    if (location.origin === site.origin && /^product-search-[0-9a-f-]{36}$/.test(key)) {
      const job = GM_getValue(key);
      if (job?.deadline > Date.now() && new URL(location.href).searchParams.get(site.param) === job.query) {
        readSearchPage(site, job, job.deadline).then(result => {
          if (GM_getValue(key)?.deadline === job.deadline) return GM.setValue(key, { result });
        }).catch(console.error);
      }
      return;
    }
    if (named) {
      GM_mcp.register({
        [site.handler]: {
          description: `搜索${site.label}商品。可只传名称，返回商品详情、展示价、价格条件和店铺。`,
          inputSchema, handle: ({ params }) => search(site, params),
        },
      }).catch(console.error);
      return;
    }
    GM_registerMcpHandler(params => search(site, params)).catch(console.error);
  }
  function taobaoLink(id, url) {
    let host = 'item.taobao.com';
    try {
      if (new URL(url, 'https://item.taobao.com').hostname === 'detail.tmall.com') host = 'detail.tmall.com';
    } catch { /* Sponsored cards may only provide a tracking link. */ }
    return `https://${host}/item.htm?id=${id}`;
  }

  function taobaoNetwork(response, limit) {
    const status = String(response?.ret?.[0] || '');
    if (/NEED_LOGIN|SESSION_EXPIRED/.test(status)) return { status: 'login_required' };
    if (/USER_VALIDATE|RGV587|验证码|滑块/.test(status)) return { status: 'verification_required' };
    const data = response?.data;
    if (!status.startsWith('SUCCESS') || !Array.isArray(data?.itemsArray)) return null;
    if (!data.itemsArray.length && (data.noResultMod || String(data.mainInfo?.totalResults) === '0')) {
      return { status: 'no_results', source: 'network', items: [] };
    }
    const items = selectItems(data.itemsArray.map(row => {
      if (!row) return null;
      const id = clean(row.item_id || row.nid);
      const price = row.priceShow || {};
      return { id, title: plainTitle(row.title), url: taobaoLink(id, row.auctionURL),
        imageUrl: imageUrl(row.pic_path || row.imageUrl || row.uprightImg),
        ...priceFields(price.price ?? row.price, price.suffixText || price.priceDesc),
        brand: clean(row.brandName), shop: clean(row.shopInfo?.title || row.nick),
        sales: clean(row.realSales), location: clean(row.procity),
        details: [clean(row.subTitle), clean(row.sellingPoint)].filter(Boolean) };
    }), limit);
    return items.length ? { status: 'ok', source: 'network', items } : null;
  }

  const site = {
    label: '淘宝', handler: 'searchTaobao', origin: 'https://s.taobao.com', path: '/search', param: 'q',
    async search({ query, limit }) {
      const client = unsafeWindow.lib?.mtop;
      if (typeof client?.request !== 'function') return null;
      let timer;
      try {
        const response = await Promise.race([
          client.request({ api: 'mtop.relationrecommend.wirelessrecommend.recommend', v: '2.0',
            type: 'POST', timeout: 4500, data: { appId: '34385', params: JSON.stringify({
              q: encodeURIComponent(query), m: 'pc', vm: 'nw', tab: 'all', page: 1, n: 48,
              pageSize: 48, sort: '_coefp', qSource: 'url',
            }) } }),
          new Promise(resolve => { timer = setTimeout(resolve, 5000); }),
        ]);
        return taobaoNetwork(response, limit);
      } catch (error) {
        return taobaoNetwork(error, limit);
      } finally { clearTimeout(timer); }
    },
    empty() {
      const message = textAt(document, '[class*="recommendTitle--"], [class*="noResult"], [class*="emptyTips"]');
      return /没有找到|没有搜到|未找到|暂无.*商品/.test(message || '');
    },
    readCards() {
      return Array.from(document.querySelectorAll('#content_items_wrapper a[id^="item_id_"]'), card => {
        const id = card.id.slice('item_id_'.length);
        return { id, title: textAt(card, '[class*="title--"], [class*="Title--"]'),
          url: taobaoLink(id, card.getAttribute('href')),
          imageUrl: cardImage(card, 'img[class*="mainImg--"], img[class*="mainPic--"]'),
          ...priceFields(textAt(card, '[class*="innerPriceWrapper--"]'),
            textAt(card, '[class*="suffixText--"], [class*="priceDesc--"]')),
          brand: null, shop: textAt(card, '[class*="shopNameText--"]'),
          sales: textAt(card, '[class*="realSales--"]'),
          location: clean(Array.from(card.querySelectorAll('[class*="procity--"]'), el => el.textContent).join(' ')),
          details: Array.from(card.querySelectorAll('[class*="abstractInnerWrapper--"]'), el => clean(el.textContent))
            .filter(Boolean).slice(0, 8) };
      });
    },
  };
  start(site);
})();
