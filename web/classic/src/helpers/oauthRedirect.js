import { safeRedirectTarget } from './authRedirect';

const STORAGE_KEY_PREFIX = 'oauth_redirect:';
const ERROR_STORAGE_KEY = 'oauth_error';

const keyForState = (state) => `${STORAGE_KEY_PREFIX}${state}`;

// 登录发起页和门户不在同一页面，回跳目标只能先随浏览器保存。
// 以 state 为键，避免同标签页里上一轮 OAuth 的目标串到下一轮。
export function rememberOAuthRedirect(state, redirectTarget) {
  const target = safeRedirectTarget(redirectTarget);
  if (!state || !target) return;
  try {
    window.sessionStorage.setItem(keyForState(state), target);
  } catch {
    // 回跳只是增强项；浏览器禁用存储时仍按默认落点完成登录。
  }
}

// 手机端失败时要整页跳回 /m，当前页面的提示会随之消失；先存起来，由手机端登录页读出显示。
export function rememberOAuthError(message) {
  try {
    window.sessionStorage.setItem(ERROR_STORAGE_KEY, String(message || ''));
  } catch {
    // 存不下就只是少一条提示，不影响跳转。
  }
}

export function takeOAuthError() {
  try {
    const message = window.sessionStorage.getItem(ERROR_STORAGE_KEY) || '';
    window.sessionStorage.removeItem(ERROR_STORAGE_KEY);
    return message;
  } catch {
    return '';
  }
}

export function takeOAuthRedirect(state) {
  if (!state) return '';
  const key = keyForState(state);
  try {
    const target = safeRedirectTarget(window.sessionStorage.getItem(key));
    window.sessionStorage.removeItem(key);
    return target;
  } catch {
    return '';
  }
}
