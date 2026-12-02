const zh = chrome.i18n.getUILanguage().startsWith('zh');
const notice = document.querySelector('#notice');
const confirm = document.querySelector('#confirm');
const revoke = document.querySelector('#revoke');
if (zh) {
  notice.textContent = '打开登录页，然后选择账户。'; confirm.textContent = '我已成功登录'; revoke.textContent = '撤销 Janus 授权';
  document.querySelector('.hint').textContent = '密码不进入 AI 对话。Janus 授权结束后，网站登录态可能仍然有效。';
}
async function request(action, extra = {}) {
  notice.textContent = zh ? '正在准备登录表单，随后请完成 Janus 原生授权…' : 'Preparing the login form, then requesting native approval…';
  const reply = await chrome.runtime.sendMessage({action, ...extra});
  if (reply?.error) throw new Error(reply.errorCode || 'APPROVAL_OR_CONNECTION_FAILED');
  if (reply?.result?.status) {
    const translations = {
      'Login submitted once. Complete any website verification yourself; login status is unknown.': '已点击登录一次。如出现验证码或 MFA，请手动完成；当前登录结果未知。',
      'Filled. Complete website verification yourself before submitting.': '已填写，检测到验证环节，已暂停自动提交，请手动完成验证。',
      'Filled. Review unchecked agreement options before submitting.': '已填写，仍有未确认的协议选项，已暂停自动提交，请手动检查。',
      'Filled. Automatic submission was not confirmed; check the website before continuing.': '已填写，未能确认自动提交，请检查页面后继续；不会重复点击登录。',
      'Filled. Submit on the website yourself. Login status is unknown.': '已填写，请在网站上自行提交。当前登录结果未知。',
      'Janus authorization revoked. Website login may remain active.': 'Janus 授权已撤销，网站登录态可能仍然有效。',
      'Login confirmed by you. This is not automatic website verification.': '已记录你确认登录成功；这不是自动网站验证结果。'
    };
    notice.textContent = zh ? (translations[reply.result.status] || reply.result.status) : reply.result.status;
  }
  return reply.result;
}
function failure(error) {
  const reasons = {
    LOGIN_ACTION_AMBIGUOUS: ['Multiple login controls found; open account login manually.', '登录入口不唯一，请手动打开账号登录后重试。'],
    LOGIN_PREPARATION_REQUIRED: ['Open account login manually; embedded or unsupported login panels require manual preparation.', '未能自动打开账号登录，请手动切换；嵌入或不兼容的登录框需要进一步适配。'],
    TARGET_CHANGED: ['Page changed; retry on the intended login page.', '页面已变化，请在目标登录页重试。'],
    PASSWORD_FIELD_COUNT: ['Exactly one visible password field is required.', '需有且仅有一个可见密码框，请先切换到账户密码登录。'],
    PASSWORD_CREATION_FORM: ['Registration and password-change forms are not supported.', '暂不支持注册或修改密码表单。'],
    FORM_DESTINATION: ['A same-origin POST form is required; this form is not yet supported.', '当前仅支持同源 POST 表单，此页面表单尚不兼容。'],
    USERNAME_AMBIGUOUS: ['A unique username field could not be identified.', '无法唯一识别用户名输入框。'],
    FORM_UNAVAILABLE: ['The login form could not be inspected.', '无法检查登录表单。']
  };
  if (reasons[error?.message]) { notice.textContent = reasons[error.message][zh ? 1 : 0]; return; }
  notice.textContent = zh ? '操作未完成。请检查登录页、本机桥接注册或是否取消授权。' : 'Operation unavailable. Check the login page, host registration and native approval.'; }
confirm.addEventListener('click', () => { request('confirm').catch(failure); });
revoke.addEventListener('click', () => { request('revoke').catch(failure); });
request('list').then(data => {
  document.querySelector('#origin').textContent = data.origin + (data.origin.startsWith('http://') ? (zh ? ' · HTTP 未加密' : ' · HTTP unencrypted') : '');
  notice.textContent = data.accounts.length ? (zh ? '选择账户以申请安全填写。' : 'Choose an account to approve filling.') : (zh ? '无匹配账户。使用 janus credential --add website 添加。' : 'No matching accounts. Add one with janus credential --add website.');
  for (const account of data.accounts) {
    const row = document.createElement('div'); row.className = 'account';
    const label = document.createElement('div'); label.textContent = `${account.name} · ${account.username} · ${account.state}`; row.append(label);
    for (const candidate of account.hasCandidate ? [false, true] : [false]) {
      const button = document.createElement('button'); button.textContent = candidate ? (zh ? '测试候选密码' : 'Test candidate password') : (zh ? '授权填写' : 'Approve filling');
      button.addEventListener('click', () => { request('fill', {accountId: account.id, candidate}).catch(failure); }); row.append(button);
    }
    document.querySelector('#accounts').append(row);
  }
}).catch(failure);
