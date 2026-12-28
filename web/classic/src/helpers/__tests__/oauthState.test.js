import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { API, getOAuthState } from '../api';

describe('getOAuthState', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('从 state + nonce 响应中取出 state', async () => {
    const getSpy = vi.spyOn(API, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { state: 'state-1', nonce: 'nonce-1' },
      },
    });

    await expect(getOAuthState()).resolves.toBe('state-1');
    expect(getSpy).toHaveBeenCalledWith('/api/oauth/state?include_nonce=1');
  });

  it('兼容旧的字符串响应', async () => {
    vi.spyOn(API, 'get').mockResolvedValue({
      data: { success: true, data: 'legacy-state' },
    });

    await expect(getOAuthState()).resolves.toBe('legacy-state');
  });
});
