#!/usr/bin/env node
// Installs or updates the userscripts SparkClaw runs in the Automation Script
// extension through its MCP server, then verifies the installed code: the six
// generated mail userscripts and the pinned AI conversation exporter.
// Usage: install-automation-userscripts.mjs [--check] [--token-file F] [--endpoint URL]
import crypto from 'node:crypto';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const args = process.argv.slice(2);
const option = (name, fallback) => {
  const index = args.indexOf(name);
  return index >= 0 ? args[index + 1] : fallback;
};
const check = args.includes('--check');
const endpoint = option('--endpoint', 'http://127.0.0.1:5678/mcp');
const tokenFile = option('--token-file', path.join(process.env.XDG_CONFIG_HOME || path.join(os.homedir(), '.config'), 'sparkclaw/mail-mcp/token'));
const token = (await fs.readFile(tokenFile, 'utf8')).trim();

let session = '';
let nextID = 1;
async function rpc(method, params, notify = false) {
  const body = {jsonrpc: '2.0', method, ...(params ? {params} : {}), ...(notify ? {} : {id: nextID++})};
  const response = await fetch(endpoint, {method: 'POST', body: JSON.stringify(body), headers: {
    'content-type': 'application/json', accept: 'application/json, text/event-stream', authorization: 'Bearer ' + token,
    'mcp-protocol-version': '2025-06-18', ...(session ? {'mcp-session-id': session} : {})}});
  session = response.headers.get('mcp-session-id') || session;
  if (!response.ok) throw new Error(`${method}: HTTP ${response.status}`);
  if (notify) return null;
  let text = await response.text();
  if ((response.headers.get('content-type') || '').includes('text/event-stream')) {
    text = text.split('\n').filter(line => line.startsWith('data:')).map(line => line.slice(5).trim()).filter(Boolean).at(-1) || '';
  }
  const value = JSON.parse(text);
  if (value.error) throw new Error(`${method}: ${value.error.message}`);
  return value.result;
}
async function tool(name, args) {
  const result = await rpc('tools/call', {name, arguments: args});
  if (result.isError) throw new Error(`${name}: ${result.content?.[0]?.text || 'refused'}`);
  return result.structuredContent;
}

const meta = (code, key) => code.match(new RegExp(`^// @${key}\\s+(.+)$`, 'm'))?.[1].trim();
await rpc('initialize', {protocolVersion: '2025-06-18', capabilities: {}, clientInfo: {name: 'sparkclaw-userscripts-install', version: '1'}});
await rpc('notifications/initialized', null, true);
const mailDir = path.join(root, 'tools/mail-userscripts/dist');
const manifest = JSON.parse(await fs.readFile(path.join(mailDir, 'manifest.json'), 'utf8'));
const pinnedDir = path.join(root, 'tools/automation-userscripts');
const pinned = JSON.parse(await fs.readFile(path.join(pinnedDir, 'manifest.json'), 'utf8'));
const sources = [
  ...manifest.scripts.map(entry => ({file: path.join(mailDir, entry.file), mail: true})),
  ...pinned.scripts.map(entry => ({file: path.join(pinnedDir, entry.file), sha256: entry.sha256, mail: false})),
];
for (const source of sources) {
  source.code = await fs.readFile(source.file, 'utf8');
  if (source.sha256 && crypto.createHash('sha256').update(source.code).digest('hex') !== source.sha256) {
    throw new Error(`pinned userscript differs from its manifest: ${source.file}`);
  }
}
const {scripts: installed} = await tool('scripts_list', {});
let changed = 0, mailChanged = 0;
for (const {code, mail} of sources) {
  const name = meta(code, 'name'), namespace = meta(code, 'namespace');
  const matches = installed.filter(script => script.name === name && script.namespace === namespace);
  if (matches.length > 1) throw new Error(`duplicate installed script ${name}`);
  const current = matches[0] ? (await tool('scripts_get', {id: matches[0].id})).script : null;
  if (current && current.code === code && current.enabled) continue;
  if (check) throw new Error(`userscript is missing, changed or disabled: ${name}`);
  const written = await tool('scripts_write', {code, enabled: true, ...(current ? {id: current.id} : {})});
  if (!written.script.enabled) throw new Error(`userscript was not enabled: ${name}`);
  changed++;
  if (mail) mailChanged++;
}
// Verify every byte after writing.
const {scripts: after} = await tool('scripts_list', {});
for (const {file, code} of sources) {
  const script = after.find(item => item.name === meta(code, 'name') && item.namespace === meta(code, 'namespace'));
  if (!script || (await tool('scripts_get', {id: script.id})).script.code !== code || !script.enabled) throw new Error(`verification failed: ${path.basename(file)}`);
}
// Loaded pages keep the handlers of the previous revision, whose results
// Gateway rejects: reload every granted mail tab after a mail write. The AI
// exporter runs in the Controller's own task pages, which load it fresh.
let reloaded = 0;
if (mailChanged) {
  const contract = JSON.parse(await fs.readFile(path.join(root, 'services/gateway/internal/emailautomation/mail_userscripts.json'), 'utf8'));
  const origins = new Set(contract.providers.flatMap(provider => provider.origins));
  const {tabs} = await tool('tabs_list', {});
  for (const tab of tabs) {
    let origin = '';
    try { origin = new URL(tab.url).origin; } catch { continue; }
    if (!origins.has(origin)) continue;
    await tool('tab_reload', {tabId: tab.tabId});
    reloaded++;
  }
}
console.log(`${manifest.script_revision}: ${manifest.scripts.length} mail userscripts and ${pinned.scripts.length} pinned userscript current${changed ? `, ${changed} written, ${reloaded} mail tabs reloaded` : ''}`);
