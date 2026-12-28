import { beforeEach, describe, expect, it } from 'vitest';

import { rememberOAuthRedirect, takeOAuthRedirect } from '../oauthRedirect';

describe('OAuth 登录回跳目标', () => {
  beforeEach(() => {
    sessionStorage.clear();
  });

  it('按 state 保存，并在登录完成后一次性取出', () => {
    rememberOAuthRedirect('state-a', '/pricing');

    expect(takeOAuthRedirect('state-a')).toBe('/pricing');
    expect(takeOAuthRedirect('state-a')).toBe('');
  });

  it('不同 state 的回跳目标互不影响', () => {
    rememberOAuthRedirect('state-a', '/pricing');
    rememberOAuthRedirect('state-b', '/console/topup');

    expect(takeOAuthRedirect('state-a')).toBe('/pricing');
    expect(takeOAuthRedirect('state-b')).toBe('/console/topup');
  });

  it.each([
    'https://evil.example',
    '//evil.example',
    '/\\evil.example',
    'pricing',
    '',
    null,
  ])('拒绝非站内相对路径: %s', (target) => {
    rememberOAuthRedirect('state-a', target);

    expect(takeOAuthRedirect('state-a')).toBe('');
  });

  it('取出时再次校验，避免被篡改的存储值变成开放重定向', () => {
    sessionStorage.setItem('oauth_redirect:state-a', '//evil.example');

    expect(takeOAuthRedirect('state-a')).toBe('');
    expect(sessionStorage.getItem('oauth_redirect:state-a')).toBeNull();
  });

  it('缺少 state 时不保存也不读取', () => {
    rememberOAuthRedirect('', '/pricing');
    rememberOAuthRedirect(null, '/pricing');

    expect(sessionStorage.length).toBe(0);
    expect(takeOAuthRedirect('')).toBe('');
  });
});
