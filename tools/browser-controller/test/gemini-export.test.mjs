import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import vm from 'node:vm';
import {backendOperationHandlers} from '../src/mcp-backend-operations.mjs';

const url = 'https://gemini.google.com/app/fixture01';
const args = {provider:'gemini', url};

// Exercise the installed MCP result format, including typed failures before
// there is a file. The page function runs without access to module globals.
async function run(t, page) {
  const outputDir = await fs.mkdtemp(path.join(os.tmpdir(), 'gemini-export-'));
  t.after(() => fs.rm(outputDir, {recursive:true, force:true}));
  try {
    return await backendOperationHandlers['ai_chat.export'](args, {
      outputDir, selectPage: async () => {},
      async callJSONTool(name, {code}) {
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

test('Gemini waits through an empty response and changing text, then downloads once', {
  skip:!process.env.SPARKCLAW_TEST_CHROMIUM, timeout:30000,
}, async t => {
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
  const bridge = page.locator('#sparkclaw-ai-export-bridge[hidden]');
  await bridge.waitFor({state:'attached'});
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
  assert.equal(await bridge.getAttribute('data-state'), 'ready');
});
