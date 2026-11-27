// In-page login probes ported from App-CLI qqmail-login-probe.mjs,
// gmail-browser.mjs (`inspectGmailLogin`, `extractAccountHint`) and
// outlook-browser.mjs (`classifyProbeEvidence`, `deriveMaskedAccountHint`).
import {fail, host, delay} from './common.mjs';

const QQ_ORIGINS = ['https://mail.qq.com', 'https://wx.mail.qq.com'];
const GMAIL_ORIGIN = 'https://mail.google.com';
const GOOGLE_ACCOUNTS_ORIGIN = 'https://accounts.google.com';
const OUTLOOK_ORIGINS = ['https://outlook.live.com', 'https://outlook.office.com', 'https://outlook.office365.com'];
const MICROSOFT_LOGIN_ORIGINS = ['https://login.live.com', 'https://login.microsoftonline.com'];
const QQ_SELECTORS = Object.freeze({
  accountMarker: '.frame-header .xmail-cmp-profile-btn .profile-user-info .user-email',
  loginPage: '.login-page',
});

// Gateway `validAccountHint`: 1-2 leading characters, one `***@`, lower-case
// dotted domain, at most 64 code points.
export function validAccountHint(value) {
  if (typeof value !== 'string' || [...value].length > 64 || /[\r\n\0]/u.test(value)) return false;
  const separator = value.lastIndexOf('***@');
  if (separator <= 0 || value.split('***@').length !== 2) return false;
  const prefix = value.slice(0, separator), domain = value.slice(separator + 4);
  return [...prefix].length <= 2 && prefix.trim() === prefix && domain !== '' && domain === domain.toLowerCase() &&
    !/[ @/\\]/u.test(domain) && domain.includes('.');
}

function visible(element) {
  if (!element || element.isConnected === false) return false;
  const style = host().window.getComputedStyle(element);
  const rect = element.getBoundingClientRect();
  return rect.width > 0 && rect.height > 0 && style.display !== 'none' && style.visibility !== 'hidden' &&
    Number.parseFloat(style.opacity || '1') > 0;
}

const all = selector => Array.from(host().window.document.querySelectorAll(selector));
const firstVisible = selector => all(selector).find(visible) ?? null;

function pageURL() {
  let url;
  try { url = new URL(host().window.location.href); } catch { fail('email_provider_origin_invalid'); }
  if (url.protocol !== 'https:' || url.username || url.password) fail('email_provider_origin_invalid');
  return url;
}

export function qqAccountHint(value) {
  const account = String(value ?? '').replace(/\s+/gu, ' ').trim();
  if (account.length > 254 || !/^[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?$/u.test(account)) fail('page_contract_changed');
  const separator = account.lastIndexOf('@');
  const local = account.slice(0, separator);
  const domain = account.slice(separator + 1).toLowerCase();
  const hint = [...`${[...local].slice(0, 2).join('')}***@${domain}`].slice(0, 64).join('');
  // App-CLI could emit a hint Gateway rejects (dotless or cut domain).
  if (!validAccountHint(hint)) fail('page_contract_changed');
  return hint;
}

export function gmailAccountHint(label) {
  if (typeof label !== 'string' || !label.startsWith('Google Account:')) return undefined;
  const accountMarker = label.match(/\(([^()\r\n]{1,128})\)\s*$/);
  if (accountMarker === null) return undefined;
  const candidate = accountMarker[1];
  const separator = candidate.indexOf('@');
  if (separator <= 0 || separator !== candidate.lastIndexOf('@') || separator === candidate.length - 1) return undefined;
  const localPart = candidate.slice(0, separator);
  const rawDomain = candidate.slice(separator + 1);
  const localPattern = /^[\p{L}\p{N}\p{M}.!#$%&'*+/=?^_\x60{|}~-]+$/u;
  const domainPattern = /^[A-Z0-9](?:[A-Z0-9-]{0,61}[A-Z0-9])?(?:\.[A-Z0-9](?:[A-Z0-9-]{0,61}[A-Z0-9])?)+$/i;
  if (!localPattern.test(localPart) || localPart.startsWith('.') || localPart.endsWith('.') || localPart.includes('..') || !domainPattern.test(rawDomain)) return undefined;
  const hint = Array.from(localPart).slice(0, 2).join('') + '***@' + rawDomain.toLowerCase();
  return validAccountHint(hint) ? hint : undefined;
}

export function outlookAccountHint(marker) {
  if (marker === null || typeof marker?.label !== 'string') return null;
  const label = marker.label.normalize('NFKC');
  const emailPattern = /[\p{L}\p{M}\p{N}.!#$%&'*+/=?^_\x60{|}~-]+@[A-Z0-9](?:[A-Z0-9-]{0,61}[A-Z0-9])?(?:\.[A-Z0-9](?:[A-Z0-9-]{0,61}[A-Z0-9])?)+/giu;
  const candidates = Array.from(label.matchAll(emailPattern), match => match[0]).filter(email => {
    const separator = email.lastIndexOf('@');
    const localPart = email.slice(0, separator), domain = email.slice(separator + 1);
    return localPart !== '' && !localPart.startsWith('.') && !localPart.endsWith('.') && !localPart.includes('..') && domain.length <= 253;
  });
  if (candidates.length !== 1) return null;
  const email = candidates[0];
  const separator = email.lastIndexOf('@');
  const hint = Array.from(email.slice(0, separator)).slice(0, 2).join('') + '***@' + email.slice(separator + 1).toLowerCase();
  return validAccountHint(hint) ? hint : null;
}

async function probeQQ() {
  let url, login = false, marker = null;
  for (let attempt = 0; attempt < 6; attempt++) {
    url = pageURL();
    if (!QQ_ORIGINS.includes(url.origin)) fail('email_provider_origin_invalid');
    login = Boolean(firstVisible(QQ_SELECTORS.loginPage));
    marker = firstVisible(QQ_SELECTORS.accountMarker);
    if (login || marker || !['/', '/home/index'].includes(url.pathname) || attempt === 5) break;
    await delay(200);
  }
  // A visible login page wins over a stale account header during sign-out.
  if (login) fail('email_login_required');
  if (url.pathname !== '/home/index' || !marker) fail('page_contract_changed');
  return {schema_version: 1, status: 'ready', provider: 'qq_mail', account_hint: qqAccountHint(marker.innerText ?? marker.textContent)};
}

async function probeGmail() {
  const collect = () => ({
    url: host().window.location.href,
    compose: all('[role="button"][gh="cm"]').some(visible),
    label: firstVisible('[aria-label^="Google Account:"]')?.getAttribute('aria-label') ?? '',
  });
  const origin = () => { try { return new URL(host().window.location.href).origin; } catch { return ''; } };
  const deadline = Date.now() + 8000;
  let state = collect();
  while (Date.now() < deadline && !state.compose && origin() === GMAIL_ORIGIN) { await delay(100); state = collect(); }
  if (typeof state.label !== 'string' || state.label.length > 512) fail('email_browser_output_invalid');
  const url = pageURL();
  if (![GMAIL_ORIGIN, GOOGLE_ACCOUNTS_ORIGIN].includes(url.origin)) fail('email_provider_origin_invalid');
  if (url.origin === GOOGLE_ACCOUNTS_ORIGIN) fail('email_login_required');
  if (!url.pathname.startsWith('/mail/') || !state.compose) fail('email_page_contract_changed');
  const hint = gmailAccountHint(state.label);
  return {schema_version: 1, status: 'ready', provider: 'gmail', ...(hint !== undefined ? {account_hint: hint} : {})};
}

const OUTLOOK_MAILBOX = ['button[aria-label="New mail"]', 'button[aria-label="New message"]', 'button[aria-label="新邮件"]',
  'button[aria-label="新建邮件"]', '[role="navigation"] button[aria-label="Mail"]', '[role="navigation"] button[aria-label="邮件"]'].join(', ');
const OUTLOOK_ACCOUNT = ['#OwaTitleBar button#O365_MainLink_MePhoto', '#OwaTitleBar button#O365_MeFlexPane_ButtonID',
  '#OwaTitleBar button[data-testid="mectrl_headerPicture"]'].join(', ');

async function probeOutlook() {
  const collect = () => {
    const control = firstVisible(OUTLOOK_ACCOUNT);
    return {mailbox: all(OUTLOOK_MAILBOX).some(visible),
      marker: control ? {source: 'account_control', label: control.getAttribute('aria-label') || control.getAttribute('title') || ''} : null};
  };
  const origin = () => { try { return new URL(host().window.location.href).origin; } catch { return ''; } };
  const deadline = Date.now() + 8000;
  let evidence = collect();
  while (Date.now() < deadline && !evidence.mailbox && OUTLOOK_ORIGINS.includes(origin())) { await delay(100); evidence = collect(); }
  if (evidence.marker && evidence.marker.label.length > 512) fail('browser_output_invalid');
  const url = pageURL();
  if (MICROSOFT_LOGIN_ORIGINS.includes(url.origin)) fail('email_login_required');
  if (!OUTLOOK_ORIGINS.includes(url.origin)) fail('email_provider_origin_invalid');
  if (!url.pathname.startsWith('/mail/') || !evidence.mailbox) fail('outlook_page_contract_changed');
  const hint = outlookAccountHint(evidence.marker);
  return {schema_version: 1, status: 'ready', provider: 'outlook', ...(hint !== null ? {account_hint: hint} : {})};
}

export function probeLogin(provider) {
  if (provider === 'qq_mail') return probeQQ();
  if (provider === 'gmail') return probeGmail();
  if (provider === 'outlook') return probeOutlook();
  fail('email_network_capability_unavailable');
}
