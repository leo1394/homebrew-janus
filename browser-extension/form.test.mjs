import test from 'node:test';
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
const source = await readFile(new URL('./form.js', import.meta.url), 'utf8');
const {websiteForm} = await import(`data:text/javascript,${encodeURIComponent(source)}`);
function rejects(fn) { assert.ok(fn()?.errorCode); }
function fixture() {
  globalThis.window = {}; window.top = window;
  globalThis.location = {origin: 'https://example.com', protocol: 'https:', href: 'https://example.com/login'};
  class Input {
    constructor(type, autocomplete) { this.type = type; this.autocomplete = autocomplete; this.events = []; }
    set value(v) { this.contents = v; }
    getClientRects() { return [1]; }
    dispatchEvent(e) { this.events.push(e.type); }
  }
  globalThis.HTMLInputElement = Input;
  globalThis.getComputedStyle = () => ({visibility: 'visible', display: 'block'});
  const user = new Input('text', 'username'), secret = new Input('password', 'current-password');
  const form = {method: 'post', action: location.href, querySelectorAll: () => [user, secret]}; secret.form = form;
  globalThis.document = {querySelectorAll: () => [secret]};
  return {user, secret, form};
}
test('fills only exact origin and returns no credential', () => {
  const {user, secret} = fixture();
  assert.deepEqual(websiteForm('fill', location.origin, 'synthetic-user', 'synthetic-password'), {filled: true, login: 'unknown'});
  assert.equal(user.contents, 'synthetic-user'); assert.equal(secret.contents, 'synthetic-password');
  assert.deepEqual(secret.events, ['input', 'change']);
});
test('rejects wrong origin, cross-origin form, iframe and ambiguous password forms', () => {
  let f = fixture(); rejects(() => websiteForm('fill', 'https://evil.example', '', ''));
  f.form.method = 'get'; rejects(() => websiteForm('fill', location.origin, '', '')); f.form.method = 'post';
  f.form.action = 'https://evil.example'; rejects(() => websiteForm('fill', location.origin, '', ''));
  fixture(); window.top = {}; rejects(() => websiteForm('inspect', location.origin));
  f = fixture(); document.querySelectorAll = () => [f.secret, f.secret]; rejects(() => websiteForm('fill', location.origin, '', ''));
});
test('confirmation identity works after navigation without a login form', () => {
  fixture(); document.querySelectorAll = () => [];
  assert.deepEqual(websiteForm('identity', location.origin), {ready: true});
  rejects(() => websiteForm('inspect', location.origin));
});
test('manifest permissions remain explicit and do not expose page or external message APIs', async () => {
  const manifest = JSON.parse(await readFile(new URL('./manifest.json', import.meta.url)));
  assert.deepEqual(manifest.permissions, ['activeTab', 'scripting', 'nativeMessaging']);
  assert.equal(manifest.host_permissions, undefined); assert.equal(manifest.externally_connectable, undefined);
  assert.equal(manifest.content_scripts, undefined);
});

test('HTTP explicit origin fills but cannot use HTTPS approval or cross-protocol action', () => {
  const f = fixture();
  location.origin = 'http://example.com'; location.protocol = 'http:'; location.href = 'http://example.com/backend'; f.form.action = location.href;
  assert.deepEqual(websiteForm('fill', location.origin, 'synthetic', 'synthetic'), {filled: true, login: 'unknown'});
  rejects(() => websiteForm('fill', 'https://example.com', '', ''));
  f.form.action = 'https://example.com/backend';
  rejects(() => websiteForm('fill', location.origin, '', ''));
});

test('form failure returns only a static diagnostic code', () => {
  const f = fixture(); f.form.method = 'get';
  assert.deepEqual(websiteForm('inspect', location.origin), {errorCode: 'FORM_DESTINATION'});
  fixture(); document.querySelectorAll = () => { throw new Error('private-page-content'); };
  assert.deepEqual(websiteForm('inspect', location.origin), {errorCode: 'FORM_UNAVAILABLE'});
});

test('identifies a named username beside captcha without autocomplete', () => {
  const {user, secret, form} = fixture(); user.autocomplete = ''; user.name = 'username';
  const captcha = new HTMLInputElement('text', ''); captcha.name = 'captcha';
  form.querySelectorAll = () => [user, secret, captcha];
  assert.deepEqual(websiteForm('fill', location.origin, 'synthetic-user', 'synthetic-password'), {filled: true, login: 'unknown'});
  assert.equal(user.contents, 'synthetic-user'); assert.equal(captcha.contents, undefined);
});
test('uses associated Chinese labels and never reads existing values', () => {
  const {user, secret, form} = fixture(); user.autocomplete = ''; user.labels = [{textContent: '用户名：'}];
  Object.defineProperty(user, 'value', {get() { throw new Error('must not read'); }});
  const captcha = new HTMLInputElement('text', ''); captcha.placeholder = '请输入验证码';
  form.querySelectorAll = () => [user, secret, captcha];
  assert.deepEqual(websiteForm('inspect', location.origin), {ready: true});
});
test('rejects duplicate semantic usernames and opaque multiple fields without writing', () => {
  const {user, secret, form} = fixture(); user.autocomplete = ''; user.name = 'username';
  const other = new HTMLInputElement('text', ''); other.name = 'account';
  form.querySelectorAll = () => [user, secret, other];
  assert.deepEqual(websiteForm('fill', location.origin, 'synthetic', 'synthetic'), {errorCode: 'USERNAME_AMBIGUOUS'});
  user.name = ''; other.name = '';
  assert.deepEqual(websiteForm('fill', location.origin, 'synthetic', 'synthetic'), {errorCode: 'USERNAME_AMBIGUOUS'});
  assert.equal(user.contents, undefined); assert.equal(secret.contents, undefined);
});

const {websitePrepare} = await import(`data:text/javascript,${encodeURIComponent(source)}`);
function preparationFixture() {
  fixture();
  let passwords = []; let controls = []; const clicks = [];
  const control = (text, action, options = {}) => ({
    textContent: text, children: [], tagName: 'BUTTON',
    getAttribute: key => options[key] || null, closest: () => options.form || null,
    getClientRects: () => [1], click() { clicks.push(text); action?.(); }
  });
  document.querySelectorAll = selector => selector.startsWith('input') ? passwords : controls;
  return {clicks, control, setControls: value => { controls = value; }, showPassword: () => { passwords = [control('')]; }};
}
test('prepares login modal then account tab without submitting or receiving credentials', async () => {
  const f = preparationFixture();
  const account = f.control('账号登录', f.showPassword);
  f.setControls([f.control('去登录', () => f.setControls([account, f.control('短信登录'), f.control('扫码登录')]))]);
  assert.deepEqual(await websitePrepare(location.origin), {ready: true});
  assert.deepEqual(f.clicks, ['去登录', '账号登录']);
});
test('already visible password needs no click; duplicate login actions fail closed', async () => {
  let f = preparationFixture(); f.showPassword();
  assert.deepEqual(await websitePrepare(location.origin), {ready: true}); assert.deepEqual(f.clicks, []);
  f = preparationFixture(); f.setControls([f.control('账号登录'), f.control('账号登录')]);
  assert.deepEqual(await websitePrepare(location.origin), {errorCode: 'LOGIN_ACTION_AMBIGUOUS'}); assert.deepEqual(f.clicks, []);
});
test('preparation stops if clicking changes origin', async () => {
  const f = preparationFixture(); f.setControls([f.control('去登录', () => { location.origin = 'https://other.example'; })]);
  assert.deepEqual(await websitePrepare('https://example.com'), {errorCode: 'TARGET_CHANGED'});
  assert.deepEqual(f.clicks, ['去登录']);
});

test('prepares common localized entry and password labels', async () => {
  for (const [entry, account] of [['  SIGN  IN! ', 'Sign in with a password'], ['立即登入', '密碼登入'], ['ログイン', 'パスワードでログイン'], ['로그인', '비밀번호로 로그인'], ['Se connecter', 'Se connecter avec un mot de passe'], ['Anmelden', 'Mit Passwort anmelden'], ['Iniciar sesión', 'Iniciar sesión con contraseña']]) {
    const f = preparationFixture();
    f.setControls([f.control(entry, () => f.setControls([f.control(account, f.showPassword)]))]);
    assert.deepEqual(await websitePrepare(location.origin), {ready: true});
    assert.deepEqual(f.clicks, [entry, account]);
  }
});
test('accessible label selects password login without clicking third-party or submit controls', async () => {
  const f = preparationFixture();
  f.setControls([
    f.control('Sign in with Google'), f.control('Sign up'), f.control('SMS login'),
    f.control('Sign in', null, {type: 'submit'}), f.control('Sign in', null, {form: 'login-form'}),
    f.control('icon', f.showPassword, {'aria-label': 'Use a password'})
  ]);
  assert.deepEqual(await websitePrepare(location.origin), {ready: true}); assert.deepEqual(f.clicks, ['icon']);
});
test('aria-labelledby is recognized; multiple semantic matches remain ambiguous', async () => {
  let f = preparationFixture(); document.getElementById = id => id === 'label' ? {textContent: 'Password login'} : null;
  f.setControls([f.control('', f.showPassword, {'aria-labelledby': 'label'})]);
  assert.deepEqual(await websitePrepare(location.origin), {ready: true});
  f = preparationFixture(); f.setControls([f.control('Sign in'), f.control('Log in')]);
  assert.deepEqual(await websitePrepare(location.origin), {errorCode: 'LOGIN_ACTION_AMBIGUOUS'}); assert.deepEqual(f.clicks, []);
});

function agreementFixture(labels) {
  const f = fixture();
  const boxes = labels.map(text => {
    const box = new HTMLInputElement('checkbox', ''); box.form = f.form;
    box.labels = [{textContent: text}]; box.checked = false; box.clicks = 0;
    box.click = () => { box.checked = !box.checked; box.clicks++; };
    return box;
  });
  f.form.querySelectorAll = () => [f.user, f.secret, ...boxes];
  return {...f, boxes};
}
test('checks only the login agreement after filling and never unchecks accepted terms', () => {
  const {boxes} = agreementFixture(['阅读并接受用户协议和隐私政策', '记住登录', '订阅优惠']);
  assert.deepEqual(websiteForm('inspect', location.origin), {ready: true}); assert.equal(boxes[0].checked, false);
  assert.deepEqual(websiteForm('fill', location.origin, 'synthetic', 'synthetic'), {filled: true, login: 'unknown'});
  assert.deepEqual(boxes.map(box => box.checked), [true, false, false]);
  websiteForm('fill', location.origin, 'synthetic', 'synthetic'); assert.equal(boxes[0].clicks, 1);
});
test('ambiguous, mixed marketing consent and disabled agreements remain manual', () => {
  let f = agreementFixture(['I agree to the terms and privacy policy', 'I accept the terms']);
  websiteForm('fill', location.origin, 'synthetic', 'synthetic'); assert.ok(f.boxes.every(box => !box.checked));
  f = agreementFixture(['I agree to the terms and subscribe to marketing']);
  websiteForm('fill', location.origin, 'synthetic', 'synthetic'); assert.equal(f.boxes[0].checked, false);
  f = agreementFixture(['I accept the privacy policy']); f.boxes[0].disabled = true;
  websiteForm('fill', location.origin, 'synthetic', 'synthetic'); assert.equal(f.boxes[0].checked, false);
});

test('agreement text in a compact checkbox wrapper is recognized without a label', () => {
  const f = agreementFixture(['']); const box = f.boxes[0]; box.labels = [];
  const wrapper = {textContent: '阅读并接受网盘用户协议和隐私政策', getClientRects: () => [1], querySelectorAll: selector => selector.startsWith('input[type="checkbox"]') ? [box] : []};
  box.parentElement = wrapper; f.form.contains = el => el === wrapper;
  websiteForm('fill', location.origin, 'synthetic', 'synthetic'); assert.equal(box.checked, true);
});

const {websiteSubmit} = await import(`data:text/javascript,${encodeURIComponent(source)}`);
function submitFixture() {
  const f = fixture(); let clicks = 0; let challenges = []; let boxes = [];
  const element = (tagName, textContent = '', attrs = {}) => ({tagName, textContent, getClientRects: () => [1], getAttribute: key => attrs[key] || null, click: () => { clicks++; }});
  const button = element('BUTTON', '登录'); button.form = f.form;
  let buttons = [button];
  f.secret.closest = () => null;
  f.form.querySelectorAll = selector => selector.startsWith('input[type="checkbox"]') ? boxes : buttons;
  document.querySelectorAll = selector => selector === 'input[type="password"]' ? [f.secret] : challenges;
  return {...f, button, element, clicks: () => clicks, setChallenges: value => { challenges = value; }, setBoxes: value => { boxes = value; }, setButtons: value => { buttons = value; }};
}
test('submits a unique enabled login once after fill, not an unrelated action', async () => {
  const f = submitFixture();
  f.setButtons([f.button, f.element('BUTTON', '注册')]);
  assert.deepEqual(await websiteSubmit(location.origin), {submission: 'submitted'}); assert.equal(f.clicks(), 1);
});
test('verification, embedded challenges and unchecked agreement pause submission', async () => {
  for (const kind of ['otp', 'iframe', 'agreement']) {
    const f = submitFixture();
    if (kind === 'otp') f.setChallenges([f.element('INPUT', '', {autocomplete: 'one-time-code'})]);
    if (kind === 'iframe') f.setChallenges([f.element('IFRAME', '', {title: 'captcha'})]);
    if (kind === 'agreement') f.setBoxes([{type: 'checkbox', checked: false}]);
    assert.deepEqual(await websiteSubmit(location.origin), {submission: kind === 'agreement' ? 'agreement' : 'verification'});
    assert.equal(f.clicks(), 0);
  }
});
test('duplicate, disabled and cross-origin submit destinations do not submit', async () => {
  for (const kind of ['duplicate', 'disabled', 'destination']) {
    const f = submitFixture();
    if (kind === 'duplicate') f.setButtons([f.button, f.element('BUTTON', 'Sign in')]);
    if (kind === 'disabled') f.button.disabled = true;
    if (kind === 'destination') f.form.action = 'https://other.example/login';
    assert.deepEqual(await websiteSubmit(location.origin), {submission: 'manual'}); assert.equal(f.clicks(), 0);
  }
});

test('agreement beside the form is scoped to a single login container', () => {
  const f = agreementFixture(['阅读并接受用户协议和隐私政策']); const box = f.boxes[0]; box.form = null;
  const parent = {tagName: 'DIV', querySelectorAll: selector => selector === 'form' ? [f.form] : selector === 'input[type="password"]' ? [f.secret] : [box]};
  f.form.parentElement = parent;
  f.form.querySelectorAll = () => [f.user, f.secret];
  websiteForm('fill', location.origin, 'synthetic', 'synthetic'); assert.equal(box.checked, true);
});

test('unrelated page frames are not reported as verification; unknown login frames stay manual', async () => {
  let f = submitFixture(); f.setChallenges([f.element('IFRAME', '', {title: 'Help video'})]);
  assert.deepEqual(await websiteSubmit(location.origin), {submission: 'submitted'});
  f = submitFixture(); const frame = f.element('IFRAME'); f.setChallenges([frame]); f.form.contains = el => el === frame;
  assert.deepEqual(await websiteSubmit(location.origin), {submission: 'manual'}); assert.equal(f.clicks(), 0);
});
test('unchecked agreement is reported before a separate verification warning', async () => {
  const f = submitFixture(); f.setBoxes([{type: 'checkbox', checked: false}]); f.setChallenges([f.element('IFRAME', '', {title: 'captcha'})]);
  assert.deepEqual(await websiteSubmit(location.origin), {submission: 'agreement'}); assert.equal(f.clicks(), 0);
});

test('split consent label and sibling protocol links are combined before checking', () => {
  const f = agreementFixture(['阅读并接受']); const box = f.boxes[0];
  // Observed structure: span > input + label[for] + a(protocol) + text + a(privacy).
  const links = [{textContent: '网盘用户协议'}, {textContent: '隐私政策'}];
  const wrapper = {textContent: '阅读并接受网盘用户协议 和隐私政策', children: [box, ...box.labels, ...links], getClientRects: () => [1], querySelectorAll: selector => selector.startsWith('input[type="checkbox"]') ? [box] : []};
  box.parentElement = wrapper; f.form.contains = el => el === wrapper;
  assert.deepEqual(websiteForm('fill', location.origin, 'synthetic', 'synthetic'), {filled: true, login: 'unknown'});
  assert.equal(box.checked, true); assert.equal(box.clicks, 1);
  websiteForm('fill', location.origin, 'synthetic', 'synthetic'); assert.equal(box.clicks, 1);
});
test('a short label cannot hide marketing consent in the same wrapper', () => {
  const f = agreementFixture(['接受用户协议']); const box = f.boxes[0];
  const wrapper = {textContent: '接受用户协议并订阅营销消息', getClientRects: () => [1], querySelectorAll: selector => selector.startsWith('input[type="checkbox"]') ? [box] : []};
  box.parentElement = wrapper; f.form.contains = el => el === wrapper;
  websiteForm('fill', location.origin, 'synthetic', 'synthetic'); assert.equal(box.clicks, 0);
});

test('replaces browser-prefilled username and password instead of appending or skipping', () => {
  const {user, secret} = fixture();
  user.value = 'synthetic-browser-user'; secret.value = 'synthetic-browser-password';
  assert.deepEqual(websiteForm('fill', location.origin, 'synthetic-selected-user', 'synthetic-selected-password'), {filled: true, login: 'unknown'});
  assert.equal(user.contents, 'synthetic-selected-user'); assert.equal(secret.contents, 'synthetic-selected-password');
  assert.deepEqual(user.events, ['input']); assert.deepEqual(secret.events, ['input', 'change']);
});
