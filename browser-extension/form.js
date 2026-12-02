// Serialized by scripting.executeScript into the isolated world. No secret is
// returned from this function; page code can nevertheless read a filled field.
export function websiteForm(operation, expectedOrigin, username, password) {
  try {
  if (window.top !== window || location.origin !== expectedOrigin || !['http:', 'https:'].includes(location.protocol)) throw new Error('Target changed');
  if (operation === 'identity') return {ready: true};
  const visible = el => !el.disabled && !el.readOnly && el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden' && getComputedStyle(el).display !== 'none';
  const passwords = [...document.querySelectorAll('input[type="password"]')].filter(visible);
  if (passwords.length !== 1) throw new Error('Use a page with exactly one visible password field');
  const secret = passwords[0];
  if (['new-password', 'one-time-code'].includes(secret.autocomplete)) throw new Error('Password creation forms are not supported');
  const form = secret.form;
  if (!form || form.method.toLowerCase() !== 'post' || new URL(form.action || location.href, location.href).origin !== expectedOrigin) throw new Error('Form destination must match approved origin');
  const usernames = [...form.querySelectorAll('input')].filter(el => visible(el) && el !== secret && ['email', 'text'].includes(el.type) && !['one-time-code', 'new-password'].includes(el.autocomplete));
  // Inspect field metadata only; never read existing field values or choose by position.
  const hints = el => [el.name, el.id, el.placeholder, el.getAttribute?.('aria-label'), ...[...(el.labels || [])].map(label => label.textContent)].filter(Boolean).join(' ').replace(/([a-z])([A-Z])/g, '$1 $2').toLowerCase();
  const eligible = usernames.filter(el => !/(captcha|验证码|校验码|动态码|\b(?:otp|verification|verify|security)[_\s-]*code\b)/i.test(hints(el)));
  const preferred = eligible.filter(el => (el.autocomplete || '').toLowerCase().split(/\s+/).includes('username'));
  const semantic = eligible.filter(el => /(?:^|[^a-z0-9])(?:username|user[_\s-]*name|user|account|login|email|e[_\s-]*mail)(?:$|[^a-z0-9])|用户名|登录名|账号|帐号|邮箱/.test(hints(el)));
  const choices = preferred.length ? preferred : semantic.length ? semantic : eligible;
  if (choices.length !== 1) throw new Error('Cannot identify a unique username field');
  if (operation === 'inspect') return {ready: true};
  if (operation !== 'fill') throw new Error('Unsupported form operation');
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
  setter.call(choices[0], username);
  setter.call(secret, password);
  // Set both fields before page handlers run; these events never carry the
  // credential in event.detail or a custom page message.
  choices[0].dispatchEvent(new Event('input', {bubbles: true}));
  secret.dispatchEvent(new Event('input', {bubbles: true}));
  secret.dispatchEvent(new Event('change', {bubbles: true}));
  // A modal may render its agreement beside, rather than inside, the form.
  const dialog = secret.closest?.('[role="dialog"], dialog, [aria-modal="true"]');
  const enclosing = dialog || form.parentElement;
  const scope = enclosing && !['BODY', 'HTML'].includes(enclosing.tagName) && [...enclosing.querySelectorAll('input[type="password"]')].filter(visible).length === 1 && [...enclosing.querySelectorAll('form')].every(item => item === form) ? enclosing : form;
  // Only an unambiguous agreement checkbox in this approved login container.
  // Never infer consent from an element ID, or toggle unrelated preferences.
  const agreements = [...scope.querySelectorAll('input[type="checkbox"], [role="checkbox"]')].filter(el => {
    if (!(el.type === 'checkbox' || el.getAttribute?.('role') === 'checkbox') || el.disabled || el.readOnly || el.getAttribute?.('aria-disabled') === 'true') return false;
    if (el.form && el.form !== form) return false;
    const labelled = (el.getAttribute?.('aria-labelledby') || '').split(/\s+/).filter(Boolean).map(id => document.getElementById(id)?.textContent || '').join(' ');
    let nearby = '';
    let wrapper = el.parentElement;
    for (let depth = 0; depth < 2 && wrapper && wrapper !== scope; depth++, wrapper = wrapper.parentElement) {
      if (!scope.contains(wrapper) || wrapper.querySelectorAll('input[type="checkbox"], [role="checkbox"]').length !== 1 || wrapper.querySelectorAll('input:not([type="checkbox"]), button, [role="button"]').length) break;
      if (visible(wrapper) && (wrapper.textContent || '').length <= 400) { nearby = wrapper.textContent; break; }
    }
    if (!visible(el) && !nearby) return false;
    // Consent wording and protocol names may be split across label and sibling links.
    // Include the bounded wrapper even when a short accessible label exists.
    const label = [labelled, el.getAttribute?.('aria-label'), ...[...(el.labels || [])].map(item => item.textContent), el.closest?.('label')?.textContent, nearby].filter(Boolean).join(' ').normalize('NFKC').toLowerCase();
    const accepts = /同意|接受|同意する|동의|\b(agree|accept|accepte|acepto|aceitar|zustimmen|akzeptieren)\b/.test(label);
    const terms = /用户协议|用戶協議|服务协议|服務協議|服务条款|服務條款|隐私政策|隱私政策|利用規約|プライバシー|이용약관|개인정보|\b(terms|privacy|conditions|confidentialité|privacidad|datenschutz|nutzungsbedingungen)\b/.test(label);
    const unrelated = /营销|行銷|订阅|訂閱|记住|記住|自动登录|自動登入|\b(marketing|newsletter|subscribe|remember|promotions|offers)\b/.test(label);
    return accepts && terms && !unrelated;
  });
  if (agreements.length === 1 && location.origin === expectedOrigin && secret.form === form) {
    const agreement = agreements[0];
    const checked = agreement.type === 'checkbox' ? agreement.checked : agreement.getAttribute('aria-checked') === 'true';
    if (!checked && agreement.getAttribute?.('aria-checked') !== 'mixed' && !agreement.indeterminate) agreement.click();
  }
  return {filled: true, login: 'unknown'};
  } catch (error) {
    const codes = {
      'Target changed': 'TARGET_CHANGED',
      'Use a page with exactly one visible password field': 'PASSWORD_FIELD_COUNT',
      'Password creation forms are not supported': 'PASSWORD_CREATION_FORM',
      'Form destination must match approved origin': 'FORM_DESTINATION',
      'Cannot identify a unique username field': 'USERNAME_AMBIGUOUS',
      'Unsupported form operation': 'FORM_OPERATION'
    };
    return {errorCode: codes[error?.message] || 'FORM_UNAVAILABLE'};
  }
}

// Preparation contains no credentials and never submits a form or follows links.
export async function websitePrepare(expectedOrigin) {
  const valid = () => window.top === window && location.origin === expectedOrigin && ['http:', 'https:'].includes(location.protocol);
  const visible = el => !el.disabled && el.getAttribute('aria-disabled') !== 'true' && el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden' && getComputedStyle(el).display !== 'none';
  const normalize = value => (value || '').normalize('NFKC').toLowerCase().replace(/[\s\u200b]+/g, ' ').trim().replace(/[.!。！…]+$/, '').trim();
  // Exact intent phrases, not substring matching. Unknown wording needs manual preparation.
  const phrases = {
    account: ['账号登录', '帐号登录', '账户登录', '账号密码登录', '账户密码登录', '密码登录', '使用密码登录', '帳號登入', '帳戶登入', '密碼登入', '使用密碼登入', 'account login', 'password login', 'sign in with password', 'sign in with a password', 'log in with password', 'use password', 'use a password', 'パスワードでログイン', '비밀번호로 로그인', 'se connecter avec un mot de passe', 'mit passwort anmelden', 'iniciar sesión con contraseña'],
    open: ['去登录', '登录', '立即登录', '请登录', '登入', '立即登入', '前往登入', 'log in', 'login', 'sign in', 'sign-in', 'ログイン', '로그인', 'se connecter', 'connexion', 'anmelden', 'iniciar sesión', 'iniciar sessão']
  };
  const accessibleName = el => {
    const labelled = (el.getAttribute('aria-labelledby') || '').trim().split(/\s+/).filter(Boolean);
    const labels = labelled.map(id => document.getElementById(id)?.textContent || '').join(' ');
    return normalize(labels || el.getAttribute('aria-label') || el.textContent);
  };
  const semanticControl = el => ['BUTTON', 'A'].includes(el.tagName) || ['button', 'tab'].includes(el.getAttribute('role'));
  const clicked = new Set();
  const deadline = Date.now() + 5000;
  try {
    while (Date.now() < deadline) {
      if (!valid()) return {errorCode: 'TARGET_CHANGED'};
      const passwords = [...document.querySelectorAll('input[type="password"]')].filter(visible);
      if (passwords.length) return passwords.length === 1 ? {ready: true} : {errorCode: 'PASSWORD_FIELD_COUNT'};
      const controls = [...document.querySelectorAll('button, a, [role="button"], [role="tab"], span, div')].filter(el => {
        if (!visible(el) || el.closest('form, button[type="submit"], button[form]') || el.form || el.getAttribute('type') === 'submit' || el.getAttribute('form')) return false;
        const link = el.closest('a') || (el.tagName === 'A' ? el : null);
        if (link && link.getAttribute('href') && link.getAttribute('href') !== '#') return false;
        // Match the innermost label, not every ancestor containing that label.
        return ![...el.children].some(child => visible(child) && accessibleName(child) === accessibleName(el));
      });
      let action;
      for (const [step, labels] of Object.entries(phrases)) {
        if (clicked.has(step)) continue;
        const candidates = controls.filter(el => labels.includes(accessibleName(el)));
        const semantic = candidates.filter(semanticControl);
        const matches = semantic.length ? semantic : candidates;
        if (matches.length > 1) return {errorCode: 'LOGIN_ACTION_AMBIGUOUS'};
        if (matches.length === 1) { action = {step, element: matches[0]}; break; }
      }
      if (action) { clicked.add(action.step); action.element.click(); }
      await new Promise(resolve => setTimeout(resolve, 100));
    }
    return {errorCode: 'LOGIN_PREPARATION_REQUIRED'};
  } catch { return {errorCode: 'LOGIN_PREPARATION_REQUIRED'}; }
}

// Called only after the native fill receipt is recorded, with no credentials.
export async function websiteSubmit(expectedOrigin) {
  const shown = el => el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden' && getComputedStyle(el).display !== 'none';
  const name = el => [el.name, el.id, el.autocomplete, el.getAttribute('autocomplete'), ...[...(el.labels || [])].map(label => label.textContent), el.getAttribute('aria-label'), el.getAttribute('title'), el.getAttribute('alt'), el.getAttribute('placeholder'), el.getAttribute('class')].filter(Boolean).join(' ').toLowerCase();
  const verification = /captcha|recaptcha|hcaptcha|turnstile|one-time-code|\botp\b|\bmfa\b|two.factor|verification|验证码|驗證碼|动态码|動態碼|短信码|短信驗證|安全验证|安全驗證|滑块|滑塊/i;
  try {
    // Allow input/change handlers to update checkbox and button state.
    await new Promise(resolve => setTimeout(resolve, 150));
    if (window.top !== window || location.origin !== expectedOrigin || !['http:', 'https:'].includes(location.protocol)) return {submission: 'manual'};
    const passwords = [...document.querySelectorAll('input[type="password"]')].filter(shown);
    if (passwords.length !== 1) return {submission: 'manual'};
    const secret = passwords[0], form = secret.form;
    if (!form || form.method.toLowerCase() !== 'post' || new URL(form.action || location.href, location.href).origin !== expectedOrigin) return {submission: 'manual'};
    const enclosing = secret.closest('[role="dialog"], dialog, [aria-modal="true"]') || form.parentElement;
    const scope = enclosing && !['BODY', 'HTML'].includes(enclosing.tagName) && [...enclosing.querySelectorAll('input[type="password"]')].filter(shown).length === 1 && [...enclosing.querySelectorAll('form')].every(item => item === form) ? enclosing : form;
    // An unrelated page iframe is not evidence of a verification challenge.
    const candidates = [...document.querySelectorAll('iframe, input, img, [role="dialog"], [role="alert"], [id], [class]')].filter(shown);
    const challenge = candidates.some(el => {
      let frameIdentity = '';
      if (el.tagName === 'IFRAME' && el.getAttribute('src')) {
        try { const url = new URL(el.getAttribute('src'), location.href); frameIdentity = url.hostname + url.pathname; } catch { /* Unknown frame stays manual when inside the login container. */ }
      }
      return verification.test(name(el) + ' ' + frameIdentity) || (['alert', 'dialog'].includes(el.getAttribute('role')) && verification.test(el.textContent || ''));
    });
    const boxes = [...scope.querySelectorAll('input[type="checkbox"], [role="checkbox"]')];
    // Leave unidentified unchecked options to the user rather than submit prematurely.
    if (boxes.some(el => el.type === 'checkbox' ? !el.checked || el.indeterminate : el.getAttribute('aria-checked') !== 'true')) return {submission: 'agreement'};
    if (challenge) return {submission: 'verification'};
    if (candidates.some(el => el.tagName === 'IFRAME' && scope.contains?.(el))) return {submission: 'manual'};
    const labels = ['登录', '登入', '立即登录', '立即登入', 'log in', 'login', 'sign in', 'sign-in', 'ログイン', '로그인', 'se connecter', 'connexion', 'anmelden', 'iniciar sesión', 'iniciar sessão'];
    const buttons = [...scope.querySelectorAll('button, input[type="submit"], [role="button"]')].filter(el => {
      if (!shown(el) || el.disabled || el.getAttribute('aria-disabled') === 'true' || (el.form && el.form !== form) || el.getAttribute('formaction') || el.getAttribute('formmethod') || el.getAttribute('formtarget')) return false;
      const label = (el.getAttribute('aria-label') || (el.tagName === 'INPUT' ? el.getAttribute('value') : el.textContent) || '').normalize('NFKC').toLowerCase().replace(/\s+/g, ' ').trim();
      return labels.includes(label);
    });
    if (buttons.length !== 1) return {submission: 'manual'};
    if (location.origin !== expectedOrigin || secret.form !== form || new URL(form.action || location.href, location.href).origin !== expectedOrigin) return {submission: 'manual'};
    buttons[0].click();
    return {submission: 'submitted'};
  } catch { return {submission: 'manual'}; }
}
