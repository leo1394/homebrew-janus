import test from 'node:test';
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
const code = await readFile(new URL('./background.js', import.meta.url), 'utf8');
let serial = 0;
async function setup({holdApproval = false, preparationError, submission, submitNavigation = false} = {}) {
  const events = {}; const calls = []; const injections = []; let response; let held;
  const tab = {id: 1, windowId: 2, url: 'https://example.com/login'};
  const port = {
    onMessage: {addListener(fn) { response = fn; }}, onDisconnect: {addListener(fn) { events.disconnect = fn; }},
    postMessage(q) {
      calls.push(q.method);
      const reply = () => response({version: 1, requestId: q.requestId, result: q.method === 'login.request' ? {sessionId: 'session', permit: 'single-use'} : q.method === 'fill.claim' ? {username: 'synthetic', password: 'synthetic-only'} : q.method === 'account.listForOrigin' ? {accounts: []} : {}});
      if (holdApproval && q.method === 'login.request') held = reply; else queueMicrotask(reply);
    }
  };
  globalThis.chrome = {
    runtime: {id: 'extension', getURL: p => `chrome-extension://extension/${p}`, connectNative: () => port, onMessage: {addListener(fn) { events.message = fn; }}},
    tabs: {get: async () => tab, query: async () => [tab], onRemoved: {addListener(fn) { events.removed = fn; }}, onUpdated: {addListener(fn) { events.updated = fn; }}},
    scripting: {executeScript: async q => { injections.push(q); if (q.func.name === 'websiteSubmit' && submitNavigation) { events.updated(1, {status: 'loading'}); throw new Error('document gone'); } return [{documentId: 'doc1', result: q.func.name === 'websiteSubmit' && submission ? {submission} : q.func.name === 'websitePrepare' && preparationError ? {errorCode: preparationError} : q.args[0] === 'fill' ? {filled: true} : {ready: true}}]; }}
  };
  await import(`data:text/javascript,${encodeURIComponent(code.replace("import {websiteForm, websitePrepare, websiteSubmit} from './form.js';", 'const websiteForm = () => {}; const websitePrepare = () => {}; const websiteSubmit = () => {};') + `\n// ${++serial}`)}`);
  const request = m => new Promise(resolve => events.message(m, {id: 'extension', url: 'chrome-extension://extension/popup.html'}, resolve));
  return {events, calls, injections, request, release: () => held(), held: () => !!held, tab};
}
test('background keeps secret delivery off popup channel and pins document', async () => {
  const x = await setup(); const reply = await x.request({action: 'fill', accountId: 'account'});
  assert.ok(reply.result.status.startsWith('Filled'));
  assert.ok(!JSON.stringify(reply).includes('synthetic-only'));
  const fill = x.injections.find(q => q.args[0] === 'fill'); assert.deepEqual(fill.target.documentIds, ['doc1']);
  x.events.updated(1, {status: 'loading'}); await new Promise(r => setImmediate(r));
  const confirmed = await x.request({action: 'confirm'}); assert.ok(confirmed.result);
  assert.equal(x.calls.filter(m => m === 'fill.claim').length, 1);
});
test('navigation during approval cancels request and never claims password', async () => {
  const x = await setup({holdApproval: true}); const result = x.request({action: 'fill', accountId: 'account'});
  while (!x.held()) await new Promise(r => setImmediate(r));
  x.events.updated(1, {status: 'loading'}); await new Promise(r => setImmediate(r)); x.release();
  assert.ok((await result).error); assert.ok(x.calls.includes('target.cancel'));
  assert.ok(!x.calls.includes('fill.claim')); assert.ok(!x.injections.some(q => q.args[0] === 'fill'));
});
test('foreign page cannot request extension actions', async () => {
  const x = await setup(); assert.equal(x.events.message({action: 'fill'}, {id: 'extension', url: 'https://example.com'}, () => assert.fail()), false);
  assert.deepEqual(x.calls, []);
});

test('preparation failure never requests or claims a credential', async () => {
  const x = await setup({preparationError: 'LOGIN_ACTION_AMBIGUOUS'});
  const reply = await x.request({action: 'fill', accountId: 'account'});
  assert.equal(reply.errorCode, 'LOGIN_ACTION_AMBIGUOUS');
  assert.ok(!x.calls.includes('login.request')); assert.ok(!x.calls.includes('fill.claim'));
});

test('submission follows the recorded fill receipt and never repeats after navigation', async () => {
  let x = await setup({submission: 'submitted'});
  const reply = await x.request({action: 'fill', accountId: 'account'});
  assert.ok(reply.result.status.startsWith('Login submitted once'));
  assert.ok(x.calls.includes('fill.result'));
  assert.equal(x.injections.filter(q => q.func.name === 'websiteSubmit').length, 1);
  const submit = x.injections.find(q => q.func.name === 'websiteSubmit');
  assert.deepEqual(submit.args, ['https://example.com']); assert.deepEqual(submit.target.documentIds, ['doc1']);
  x = await setup({submitNavigation: true});
  const navigated = await x.request({action: 'fill', accountId: 'account'});
  assert.ok(navigated.result.status.includes('not confirmed'));
  assert.equal(x.injections.filter(q => q.func.name === 'websiteSubmit').length, 1);
  assert.ok(!x.calls.includes('lease.revoke'));
});
