import {websiteForm, websitePrepare, websiteSubmit} from './form.js';
const HOST = 'com.janus.ai.confidential.browser';
let port;
let sequence = 0;
let filling = false;
const pending = new Map();
const sessions = new Map();
const generations = new Map();
const approving = new Map();
function connection() {
  if (port) return port;
  port = chrome.runtime.connectNative(HOST);
  port.onMessage.addListener(message => {
    const waiter = pending.get(message.requestId);
    if (!waiter || message.version !== 1) return;
    pending.delete(message.requestId); clearTimeout(waiter.timer);
    if (message.error) waiter.reject(new Error(message.error)); else waiter.resolve(message.result);
  });
  port.onDisconnect.addListener(() => {
    port = undefined; sessions.clear();
    for (const waiter of pending.values()) { clearTimeout(waiter.timer); waiter.reject(new Error('Janus connection closed. Register the browser host and retry.')); }
    pending.clear();
  });
  return port;
}
function rpc(method, params = {}) {
  return new Promise((resolve, reject) => {
    const requestId = String(++sequence);
    const timer = setTimeout(() => { pending.delete(requestId); reject(new Error('Janus approval timed out')); }, 195000);
    pending.set(requestId, {resolve, reject, timer});
    try { connection().postMessage({version: 1, requestId, method, params}); }
    catch { clearTimeout(timer); pending.delete(requestId); reject(new Error('Cannot connect to Janus')); }
  });
}
async function targetFor(tabId, documentId, requireForm = true) {
  const tab = await chrome.tabs.get(tabId);
  const url = new URL(tab.url);
  if (!['http:', 'https:'].includes(url.protocol)) throw new Error('Only HTTP(S) login pages are supported');
  const target = {tabId}; if (documentId) target.documentIds = [documentId]; else target.frameIds = [0];
  const results = await chrome.scripting.executeScript({target, func: websiteForm, args: [requireForm ? 'inspect' : 'identity', url.origin]});
  if (results.length === 1 && results[0].result?.errorCode) throw new Error(results[0].result.errorCode);
  if (results.length !== 1 || !results[0].result?.ready || !results[0].documentId) throw new Error('Login form unavailable');
  return {origin: url.origin, tabId, windowId: tab.windowId, documentId: results[0].documentId, frameId: 0};
}
async function invalidate(tabId, navigation = false) {
  generations.set(tabId, (generations.get(tabId) || 0) + 1);
  const approval = approving.get(tabId);
  if (approval) await rpc('target.cancel', {target: approval}).catch(() => {});
  const session = sessions.get(tabId);
  // A consumed fill receipt may survive navigation for user confirmation only.
  // It cannot deliver another password or authorize a different document.
  if (navigation && session?.filled) return;
  sessions.delete(tabId);
  if (session) await rpc('lease.revoke', {sessionId: session.id}).catch(() => {});
}
chrome.tabs.onRemoved.addListener(tabId => { void invalidate(tabId); });
chrome.tabs.onUpdated.addListener((tabId, change) => { if (change.url || change.status === 'loading') void invalidate(tabId, true); });
async function handle(message) {
  const [tab] = await chrome.tabs.query({active: true, currentWindow: true});
  if (!tab?.id) throw new Error('Select a website tab');
  if (message.action === 'list') {
    const target = await targetFor(tab.id, undefined, false);
    await rpc('hello');
    const result = await rpc('account.listForOrigin', {target});
    return {origin: target.origin, accounts: result.accounts, session: sessions.get(tab.id)?.id};
  }
  if (message.action === 'revoke') { await invalidate(tab.id); return {status: 'Janus authorization revoked. Website login may remain active.'}; }
  if (message.action === 'confirm') {
    const session = sessions.get(tab.id); if (!session) throw new Error('No filled login to confirm');
    const current = await targetFor(tab.id, undefined, false);
    if (current.origin !== session.target.origin || current.windowId !== session.target.windowId) throw new Error('Return to the approved website before confirming');
    await rpc('login.confirm', {sessionId: session.id, target: session.target});
    return {status: 'Login confirmed by you. This is not automatic website verification.'};
  }
  if (message.action !== 'fill' || typeof message.accountId !== 'string') throw new Error('Unsupported action');
  if (approving.has(tab.id)) throw new Error('Approval is already pending');
  await invalidate(tab.id);
  const generation = generations.get(tab.id);
  const initial = await targetFor(tab.id, undefined, false);
  const prepared = await chrome.scripting.executeScript({target: {tabId: tab.id, documentIds: [initial.documentId]}, func: websitePrepare, args: [initial.origin]});
  if (prepared.length !== 1 || !prepared[0].result?.ready) throw new Error(prepared[0]?.result?.errorCode || 'LOGIN_PREPARATION_REQUIRED');
  if (generations.get(tab.id) !== generation) throw new Error('TARGET_CHANGED');
  const target = await targetFor(tab.id, initial.documentId);
  if (JSON.stringify(target) !== JSON.stringify(initial)) throw new Error('TARGET_CHANGED');
  approving.set(tab.id, target);
  let grant;
  try { grant = await rpc('login.request', {accountId: message.accountId, target, candidate: message.candidate === true}); }
  finally { if (approving.get(tab.id) === target) approving.delete(tab.id); }
  let delivery;
  try {
    if (generations.get(tab.id) !== generation) throw new Error('Page navigated during approval');
    const current = await targetFor(tab.id, target.documentId);
    if (JSON.stringify(current) !== JSON.stringify(target)) throw new Error('Page changed during approval');
    sessions.set(tab.id, {id: grant.sessionId, target});
    delivery = await rpc('fill.claim', {sessionId: grant.sessionId, permit: grant.permit, target});
    if (generations.get(tab.id) !== generation) throw new Error('Page changed before filling');
    const results = await chrome.scripting.executeScript({target: {tabId: tab.id, documentIds: [target.documentId]}, func: websiteForm, args: ['fill', target.origin, delivery.username, delivery.password]});
    if (results.length === 1 && results[0].result?.errorCode) throw new Error(results[0].result.errorCode);
    if (results.length !== 1 || !results[0].result?.filled) throw new Error('Filling failed');
    await rpc('fill.result', {sessionId: grant.sessionId, target, status: 'filled'});
    const receipt = sessions.get(tab.id); if (receipt) receipt.filled = true;
    delivery.password = ''; delivery.username = '';
    // Record the receipt before a submit can navigate. Never retry a submission.
    let submission = 'manual';
    try {
      if (generations.get(tab.id) === generation) {
        const result = await chrome.scripting.executeScript({target: {tabId: tab.id, documentIds: [target.documentId]}, func: websiteSubmit, args: [target.origin]});
        if (result.length === 1) submission = result[0].result?.submission || 'manual';
      }
    } catch { /* Navigation may destroy the frame; do not resubmit. */ }
    const statuses = {
      submitted: 'Login submitted once. Complete any website verification yourself; login status is unknown.',
      verification: 'Filled. Complete website verification yourself before submitting.',
      agreement: 'Filled. Review unchecked agreement options before submitting.'
    };
    return {status: statuses[submission] || 'Filled. Automatic submission was not confirmed; check the website before continuing.'};
  } catch (error) {
    sessions.delete(tab.id); await rpc('lease.revoke', {sessionId: grant.sessionId}).catch(() => {}); throw error;
  } finally {
    if (delivery) { delivery.password = ''; delivery.username = ''; } grant.permit = '';
  }
}
chrome.runtime.onMessage.addListener((message, sender, respond) => {
  if (sender.id !== chrome.runtime.id || sender.url !== chrome.runtime.getURL('popup.html')) return false;
  if (message.action === 'fill' && filling) { respond({error: 'A fill request is already pending.'}); return false; }
  const fill = message.action === 'fill'; if (fill) filling = true;
  handle(message).then(result => respond({result}), error => {
    const codes = ['LOGIN_ACTION_AMBIGUOUS', 'LOGIN_PREPARATION_REQUIRED', 'TARGET_CHANGED', 'PASSWORD_FIELD_COUNT', 'PASSWORD_CREATION_FORM', 'FORM_DESTINATION', 'USERNAME_AMBIGUOUS', 'FORM_OPERATION', 'FORM_UNAVAILABLE'];
    respond({error: 'Operation unavailable or canceled.', errorCode: codes.includes(error?.message) ? error.message : 'APPROVAL_OR_CONNECTION_FAILED'});
  }).finally(() => { if (fill) filling = false; });
  return true;
});
