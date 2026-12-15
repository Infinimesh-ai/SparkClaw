import crypto from 'node:crypto';
import fs from 'node:fs/promises';
import path from 'node:path';
import { ControllerError, invalidRequest } from './errors.mjs';

export const AI_CHAT_MAX_BYTES = 4 << 20;
const providers = {
  chatgpt: ['chatgpt.com', /^\/c\/[A-Za-z0-9-]+\/?$/u],
  claude: ['claude.ai', /^\/chat\/[A-Za-z0-9-]+\/?$/u],
  gemini: ['gemini.google.com', /^\/app\/[A-Za-z0-9_-]+\/?$/u],
  grok: ['grok.com', /^\/c\/[A-Za-z0-9-]+\/?$/u],
};
export function validateAIChatURL(provider, value) {
  let u;
  try { u = new URL(value); } catch { throw invalidRequest('ai_chat_url_invalid'); }
  const rule = providers[provider];
  if (!rule || u.protocol !== 'https:' || u.host !== rule[0] || u.username || u.password || u.search || u.hash || !rule[1].test(u.pathname)) throw invalidRequest('ai_chat_url_invalid');
  return u.href.replace(/\/$/u, '');
}

// Serialized into the task page. Keep text in the renderer and use timers:
// background tabs may not receive animation frames. Match the pinned exporter's
// selectors, including turns it would silently skip while their bodies load.
async function waitForGemini(expected) {
  const deadline = performance.now() + 50_000;
  const current = () => location.href.replace(/\/$/, '') === expected;
  const stop = [
    '[data-testid="stop-button"]', 'button[aria-label="Stop streaming"]',
    'button[aria-label="Stop response"]', 'button[aria-label="Stop generating"]',
    'button[aria-label="停止回答"]', 'button[aria-label="停止生成"]',
  ].join(',');
  function withTranscript(use) {
    if (document.querySelector(stop)) return null;
    const turns = document.querySelectorAll('user-query, model-response');
    if (!turns.length || turns.length % 2) return null;
    // Chromium may still skip older turns far above the viewport. Make their
    // innerText readable for this synchronous sample or export, then restore
    // the exact inline styles before yielding to the page.
    const skipped = new Map();
    for (const turn of turns) {
      if (turn.checkVisibility?.({contentVisibilityAuto:true}) !== false) continue;
      for (let el = turn; el && !skipped.has(el); el = el.parentElement) {
        if (getComputedStyle(el).contentVisibility === 'auto') skipped.set(el, el.getAttribute('style'));
      }
    }
    try {
      for (const el of skipped.keys()) el.style.setProperty('content-visibility', 'visible', 'important');
      const text = read(turns);
      return text && use(text);
    } finally {
      for (const [el, style] of skipped) {
        if (style === null) el.removeAttribute('style');
        else el.setAttribute('style', style);
      }
    }
  }
  function read(turns) {
    const text = [];
    for (const [i, turn] of turns.entries()) {
      const user = i % 2 === 0;
      if (turn.localName !== (user ? 'user-query' : 'model-response') || turn.getAttribute('aria-busy') === 'true') return null;
      const body = turn.querySelector(user ? 'div.query-content' : 'message-content')?.innerText;
      if (!body?.trim()) return null;
      text.push(body);
    }
    return text;
  }

  const same = (a, b) => a && b && a.length === b.length && a.every((s, i) => s === b[i]);
  let last, since, samples;
  while (performance.now() < deadline) {
    if (!current()) return {status:'source_changed'};
    const bridge = document.getElementById('sparkclaw-ai-export-bridge');
    const sample = bridge?.dataset.state === 'ready' ? withTranscript(text => text) : null;
    if (!same(sample, last)) {
      last = sample;
      since = performance.now();
      samples = 1;
    } else if (++samples >= 3 && performance.now() - since >= 2000) {
      // Check again synchronously in the same turn as the download command.
      return {
        status:'ready', count:sample.length,
        dispatch: (node, send) => node === bridge && current() && node.dataset.state === 'ready' &&
          !!withTranscript(text => same(text, sample) && send()),
      };
    }
    await new Promise(resolve => setTimeout(resolve, 500));
  }
  return {status:'not_ready'};
}

// Fixed bundled operation: no caller-provided selectors, code, or filesystem paths.
export async function captureAIChat({provider, url, outputDir, runCode}) {
  const source = validateAIChatURL(provider, url);
  const file = path.join(outputDir, `ai-chat-${crypto.randomUUID()}.json`);
  const code = `async page => {
    const expected = ${JSON.stringify(source)};
    const matches = () => page.url().replace(/\\/$/, '') === expected;
    if (!matches()) throw new Error('ai_chat_source_changed');
    const bridge = page.locator('#sparkclaw-ai-export-bridge');
    // Stay inside the Controller's 60s MCP call even on a slow initial load.
    const gemini = ${provider === 'gemini'};
    const deadline = Date.now() + 53000;
    const timeout = () => gemini ? Math.max(1, Math.min(25000, deadline - Date.now())) : 25000;
    let transcript, pending, download, count;
    try {
      if (gemini) {
        transcript = await page.evaluateHandle(${waitForGemini.toString()}, expected);
        const info = await transcript.evaluate(({status, count}) => ({status, count}));
        if (info.status !== 'ready') return info;
        count = info.count;
      } else {
        await bridge.waitFor({state:'attached', timeout:15000});
        const scope = await page.evaluate(() => !document.querySelector('[data-testid="stop-button"], button[aria-label="Stop streaming"], button[aria-label="Stop response"]'));
        if (!scope) throw new Error('ai_chat_loading_unverified');
      }
      pending = page.waitForEvent('download', {timeout:timeout()});
      pending.catch(() => {});
      const sent = await bridge.evaluate((node, snapshot) => {
        const send = () => {
          node.dataset.command = 'conversation.export-json';
          node.dataset.state = 'working';
          node.textContent = '';
          node.dispatchEvent(new Event('sparkclaw-ai-export-command'));
          return true;
        };
        return snapshot ? snapshot.dispatch(node, send) : send();
      }, transcript);
      if (sent === false) return {status:'not_ready'};
      await page.waitForFunction(() => ['ready', 'failed'].includes(document.querySelector('#sparkclaw-ai-export-bridge')?.dataset.state), null, {polling:100, timeout:timeout()});
      if (await bridge.getAttribute('data-state') !== 'ready') throw new Error(await bridge.innerText());
      download = await pending;
      const allowed = await page.evaluate(({value, expected}) => {
        const u = new URL(value);
        return ['blob:', 'https:'].includes(u.protocol) && u.origin === new URL(expected).origin && !u.username && !u.password;
      }, {value:download.url(), expected});
      if (!matches() || !allowed) throw new Error('ai_chat_download_source_invalid');
      await download.saveAs(${JSON.stringify(file)});
      if (await download.failure()) throw new Error('ai_chat_download_failed');
      return {status:'downloaded', count};
    } finally {
      if (transcript) await transcript.dispose().catch(() => {});
      if(download) await download.delete().catch(() => {});
      else if(pending) void pending.then(async d => { await d.cancel(); await d.delete(); }).catch(() => {});
    }
  }`;
  try {
    const result = await runCode(code);
    if (result?.status === 'source_changed') throw new ControllerError('browser_page_stale', 'ai_chat_source_changed', {status:409});
    if (result?.status === 'not_ready') throw new ControllerError('browser_script_timeout', 'ai_chat_loading_unverified', {status:504, retryable:true, notApplied:true});
    const stat = await fs.lstat(file);
    if (!stat.isFile() || stat.isSymbolicLink() || stat.uid !== process.getuid() || stat.size < 1 || stat.size > AI_CHAT_MAX_BYTES) throw invalidRequest('ai_chat_file_invalid_or_too_large');
    const bytes = await fs.readFile(file);
    const doc = JSON.parse(bytes.toString('utf8'));
    if (validateAIChatURL(provider, doc.url) !== source || !Array.isArray(doc.messages) || !doc.messages.length || doc.author !== provider || !doc.exporter) throw invalidRequest('ai_chat_export_invalid');
    for(const message of doc.messages) if (!['user','ai'].includes(message.author) || typeof message.content !== 'string') throw invalidRequest('ai_chat_messages_invalid');
    if (provider === 'gemini' && (result?.count !== doc.messages.length ||
        doc.messages.some((m, i) => m.author !== (i % 2 === 0 ? 'user' : 'ai') || !m.content.trim()))) {
      throw invalidRequest('ai_chat_messages_invalid');
    }
    return {content_base64:bytes.toString('base64'), sha256:crypto.createHash('sha256').update(bytes).digest('hex'), bytes:bytes.length};
  } finally { await fs.rm(file, {force:true}); }
}
