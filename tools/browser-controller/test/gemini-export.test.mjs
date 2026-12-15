import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import vm from 'node:vm';
import {backendOperationHandlers} from '../src/mcp-backend-operations.mjs';
import {BACKGROUND_INPUT_EVALUATE_FUNCTION} from '../../browser-bridge/src/protocol.mjs';

const url = 'https://gemini.google.com/app/fixture01';
const args = {provider:'gemini', url};

// Exercise the installed MCP result format, including typed failures before
// there is a file. The page function runs without access to module globals.
async function run(t, page) {
  const outputDir = await fs.mkdtemp(path.join(os.tmpdir(), 'gemini-export-'));
  t.after(() => fs.rm(outputDir, {recursive:true, force:true}));
  let selected = false, rendering = false;
  try {
    return await backendOperationHandlers['ai_chat.export'](args, {
      outputDir,
      async selectPage() { selected = true; },
      async evaluate(marker) {
        assert.ok(selected);
        assert.equal(marker, BACKGROUND_INPUT_EVALUATE_FUNCTION);
        rendering = true;
      },
      async callJSONTool(name, {code}) {
        assert.ok(rendering);
        assert.equal(name, 'browser_run_code_unsafe');
        const result = await vm.runInNewContext('(' + code + ')(page)', {page});
        return {payload:{result:JSON.stringify(result)}};
      },
    });
  } finally {
    assert.deepEqual(await fs.readdir(outputDir), []);
  }
}

function waitingPage(sample) {
  let ms = 0;
  const bridge = {dataset:{state:'ready'}};
  const location = {href:url};
  const document = {
    getElementById: () => bridge,
    querySelector: () => sample(ms).stop || null,
    querySelectorAll: () => sample(ms).messages.map(([localName, body]) => ({
      localName, getAttribute: () => null,
      querySelector: () => body === null ? null : {innerText:body},
    })),
  };
  return {
    url: () => location.href,
    locator: () => ({}),
    waitForEvent: () => assert.fail('download started without a stable transcript'),
    async evaluateHandle(fn, expected) {
      const value = await vm.runInNewContext('(' + fn + ')(expected)', {
        expected, document, location, performance:{now:() => ms},
        setTimeout(resolve, delay) {
          ms += delay;
          assert.ok(ms <= 51000);
          if (sample(ms).redirect) location.href = 'https://gemini.google.com/app/other';
          resolve();
        },
      });
      return {evaluate: callback => callback(value), dispose: async () => {}};
    },
  };
}

test('Gemini rejects missing, partial, changing and generating turns with a script timeout', async t => {
  const question = ['user-query','Question'];
  const answer = ['model-response','Answer'];
  for (const sample of [
    () => ({messages:[]}),
    () => ({messages:[question]}),
    () => ({messages:[question, ['model-response',null]]}),
    () => ({messages:[question,answer,question,['model-response','   ']]}),
    () => ({messages:[question,answer],stop:true}),
    ms => ({messages:[question,['model-response',String(ms)]]}),
  ]) {
    await assert.rejects(run(t, waitingPage(sample)), {code:'browser_script_timeout', retryable:true});
  }
});

test('Gemini cannot follow a different conversation while waiting', async t => {
  await assert.rejects(run(t, waitingPage(ms => ({messages:[],redirect:ms >= 1000}))), {code:'browser_page_stale'});
});

const native = {skip:!process.env.SPARKCLAW_TEST_CHROMIUM, timeout:15000};
async function fixture(t) {
  const {chromium} = await import('playwright');
  const browser = await chromium.launch({executablePath:process.env.SPARKCLAW_TEST_CHROMIUM,headless:true});
  t.after(() => browser.close());
  const page = await browser.newPage({acceptDownloads:true});
  await page.route('**/*', route => route.fulfill({contentType:'text/html',body:'<!doctype html><main></main>'}));
  await page.addInitScript(() => {
    window.GM_getValue = (_, fallback) => fallback;
    window.GM_setValue = window.GM_registerMenuCommand = () => {};
  });
  await page.addInitScript({content:await fs.readFile(new URL('../../automation-userscripts/ai-chat-export.user.js', import.meta.url),'utf8')});
  await page.goto(url);
  await page.locator('#sparkclaw-ai-export-bridge[hidden]').waitFor({state:'attached'});
  return page;
}

test('Gemini waits through an empty response and changing text, then downloads once', native, async t => {
  const page = await fixture(t);
  let downloads = 0;
  page.on('download', () => downloads++);
  await page.evaluate(() => {
    const main = document.querySelector('main');
    setTimeout(() => {
      main.innerHTML = '<user-query><div class="query-content">Question</div></user-query><model-response></model-response>';
    }, 200);
    setTimeout(() => {
      document.querySelector('model-response').innerHTML = '<message-content>Partial</message-content>';
    }, 750);
    setTimeout(() => { document.querySelector('message-content').textContent = 'Final answer'; }, 2200);
  });
  const out = await run(t, page);
  const doc = JSON.parse(Buffer.from(out.content_base64, 'base64'));
  assert.deepEqual(doc.messages.map(m => [m.author,m.content]), [['user','Question'],['ai','Final answer']]);
  assert.equal(downloads, 1);
  assert.equal(await page.locator('#sparkclaw-ai-export-bridge').getAttribute('data-state'), 'ready');
});

test('Gemini includes offscreen history without changing styles or scrolling', native, async t => {
  const page = await fixture(t);
  await page.evaluate(() => {
    const main = document.querySelector('main');
    main.style.cssText = 'overflow-y:auto;height:400px';
    const pair = n => '<user-query><div class="query-content">Q' + n + '</div></user-query>' +
      '<model-response><message-content>A' + n + '</message-content></model-response>';
    main.innerHTML = '<section style="content-visibility:auto;contain-intrinsic-size:120px">' +
      pair(1) + '</section><div style="height:4000px"></div>' + pair(2);
    main.scrollTop = main.scrollHeight;
  });
  await page.waitForFunction(() => document.querySelector('.query-content').innerText === '');
  const state = () => page.evaluate(() => [document.querySelector('main').scrollTop,
    document.querySelector('section').getAttribute('style')]);
  const before = await state();
  const out = await run(t, page);
  const doc = JSON.parse(Buffer.from(out.content_base64, 'base64'));
  assert.deepEqual(doc.messages.map(m => m.content), ['Q1','A1','Q2','A2']);
  assert.deepEqual(await state(), before);
});

test('Gemini rejects a download that drops a response during dispatch', native, async t => {
  const page = await fixture(t);
  await page.evaluate(() => {
    document.querySelector('main').innerHTML = '<user-query><div class="query-content">Question</div></user-query>' +
      '<model-response><message-content>Answer</message-content></model-response>';
    document.addEventListener('sparkclaw-ai-export-command', () => document.querySelector('message-content').remove(),
      {capture:true, once:true});
  });
  await assert.rejects(run(t, page), /ai_chat_messages_invalid/);
});
