import { describe, expect, it } from 'vitest';

import { buildCustomOAuthAuthorizationUrl } from '../api';

const baseProvider = {
  slug: 'whaihub',
  client_id: 'whaihub-portal',
  authorization_endpoint: 'https://www.whaihub.cn/v2/sso/authorize',
  scopes: 'openid profile email',
};

describe('buildCustomOAuthAuthorizationUrl', () => {
  it('OIDC 提供商携带 state、nonce 和回调地址', () => {
    const url = buildCustomOAuthAuthorizationUrl(
      { ...baseProvider, oidc: true },
      {
        state: 'state-1',
        nonce: 'nonce-1',
        redirectUri: 'https://maas.ovaijisuan.com/oauth/whaihub',
      },
    );

    expect(url.origin).toBe('https://www.whaihub.cn');
    expect(url.pathname).toBe('/v2/sso/authorize');
    expect(url.searchParams.get('client_id')).toBe('whaihub-portal');
    expect(url.searchParams.get('response_type')).toBe('code');
    expect(url.searchParams.get('scope')).toBe('openid profile email');
    expect(url.searchParams.get('state')).toBe('state-1');
    expect(url.searchParams.get('nonce')).toBe('nonce-1');
    expect(url.searchParams.get('redirect_uri')).toBe(
      'https://maas.ovaijisuan.com/oauth/whaihub',
    );
  });

  it('普通 OAuth 提供商不带 nonce', () => {
    const url = buildCustomOAuthAuthorizationUrl(baseProvider, {
      state: 'state-2',
      nonce: 'nonce-2',
      redirectUri: 'https://maas.ovaijisuan.com/oauth/whaihub',
    });

    expect(url.searchParams.get('state')).toBe('state-2');
    expect(url.searchParams.has('nonce')).toBe(false);
  });

  it('拒绝非完整 HTTP(S) 授权端点', () => {
    expect(() =>
      buildCustomOAuthAuthorizationUrl(
        { ...baseProvider, authorization_endpoint: '/relative/authorize' },
        {
          state: 'state-1',
          nonce: 'nonce-1',
          redirectUri: 'https://maas.ovaijisuan.com/oauth/whaihub',
        },
      ),
    ).toThrow('授权端点必须是完整的 URL');
  });
});
