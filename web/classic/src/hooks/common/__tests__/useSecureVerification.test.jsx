import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
  API: {
    get: vi.fn(),
    post: vi.fn(),
  },
  showError: vi.fn(),
  showSuccess: vi.fn(),
  isPasskeySupported: vi.fn(),
}));

vi.mock('../../../helpers', () => ({
  API: mocks.API,
  showError: mocks.showError,
  showSuccess: mocks.showSuccess,
  isPasskeySupported: mocks.isPasskeySupported,
}));

import { useSecureVerification } from '../useSecureVerification';
import { API, isPasskeySupported, showError } from '../../../helpers';

const identityResponse = (verified, methods) => ({
  data: {
    success: true,
    data: { verified, methods },
  },
});

const strongMethodsResponse = (enabled) => ({
  data: {
    success: true,
    data: { enabled },
  },
});

describe('useSecureVerification identity verification', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    isPasskeySupported.mockResolvedValue(false);
    API.get.mockImplementation((url) => {
      if (url === '/api/user/2fa/status') {
        return Promise.resolve(strongMethodsResponse(false));
      }
      if (url === '/api/user/passkey') {
        return Promise.resolve(strongMethodsResponse(false));
      }
      return Promise.resolve(identityResponse(true, []));
    });
    API.post.mockResolvedValue({ data: { success: true } });
  });

  const renderVerificationHook = async () => {
    const rendered = renderHook(() => useSecureVerification());
    await act(async () => {});
    return rendered;
  };

  it('已验证时不打开弹窗并直接执行操作', async () => {
    API.get.mockImplementation((url) => {
      if (url === '/api/verify') {
        return Promise.resolve(identityResponse(true, ['password']));
      }
      if (url === '/api/user/2fa/status') {
        return Promise.resolve(strongMethodsResponse(false));
      }
      return Promise.resolve(strongMethodsResponse(false));
    });
    const action = vi.fn().mockResolvedValue('done');
    const { result } = await renderVerificationHook();

    let returnValue;
    await act(async () => {
      returnValue = await result.current.startIdentityVerification(action);
    });

    expect(returnValue).toBe('done');
    expect(action).toHaveBeenCalledTimes(1);
    expect(result.current.isModalVisible).toBe(false);
  });

  it('密码验证方式打开弹窗，提交原始密码后执行操作', async () => {
    API.get.mockImplementation((url) => {
      if (url === '/api/verify') {
        return Promise.resolve(identityResponse(false, ['password']));
      }
      if (url === '/api/user/2fa/status') {
        return Promise.resolve(strongMethodsResponse(false));
      }
      return Promise.resolve(strongMethodsResponse(false));
    });
    const action = vi.fn().mockResolvedValue('done');
    const { result } = await renderVerificationHook();

    await act(async () => {
      await result.current.startIdentityVerification(action);
    });

    expect(result.current.isModalVisible).toBe(true);
    expect(result.current.verificationMethods.hasPassword).toBe(true);
    expect(result.current.verificationState.method).toBe('password');
    expect(action).not.toHaveBeenCalled();

    await act(async () => {
      await result.current.executeVerification('password', ' secret ');
    });

    expect(API.post).toHaveBeenCalledWith('/api/verify', {
      method: 'password',
      password: ' secret ',
    });
    expect(action).toHaveBeenCalledTimes(1);
    expect(result.current.isModalVisible).toBe(false);
  });

  it('relogin 方式只打开重新登录面板，不执行操作', async () => {
    API.get.mockImplementation((url) => {
      if (url === '/api/verify') {
        return Promise.resolve(identityResponse(false, ['relogin']));
      }
      if (url === '/api/user/2fa/status') {
        return Promise.resolve(strongMethodsResponse(false));
      }
      return Promise.resolve(strongMethodsResponse(false));
    });
    const action = vi.fn();
    const { result } = await renderVerificationHook();

    await act(async () => {
      await result.current.startIdentityVerification(action);
    });

    expect(result.current.isModalVisible).toBe(true);
    expect(result.current.verificationMethods.needsRelogin).toBe(true);
    expect(result.current.verificationState.method).toBe('relogin');
    expect(action).not.toHaveBeenCalled();
  });

  it('验证失败时不执行操作并保留弹窗', async () => {
    API.get.mockImplementation((url) => {
      if (url === '/api/verify') {
        return Promise.resolve(identityResponse(false, ['password']));
      }
      if (url === '/api/user/2fa/status') {
        return Promise.resolve(strongMethodsResponse(false));
      }
      return Promise.resolve(strongMethodsResponse(false));
    });
    API.post.mockResolvedValue({
      data: { success: false, message: '密码错误' },
    });
    const action = vi.fn();
    const { result } = await renderVerificationHook();

    await act(async () => {
      await result.current.startIdentityVerification(action);
    });

    let verificationError;
    await act(async () => {
      verificationError = await result.current
        .executeVerification('password', 'wrong')
        .catch((error) => error);
    });

    expect(verificationError).toBeInstanceOf(Error);
    expect(verificationError.message).toBe('密码错误');
    expect(action).not.toHaveBeenCalled();
    expect(result.current.isModalVisible).toBe(true);
    expect(showError).toHaveBeenCalledWith('密码错误');
  });

  it('强验证没有 2FA 或 Passkey 时报错，且不暴露密码验证方式', async () => {
    const action = vi.fn();
    const { result } = await renderVerificationHook();

    let started;
    await act(async () => {
      started = await result.current.startVerification(action);
    });

    expect(started).toBe(false);
    expect(showError).toHaveBeenCalledWith(
      '您需要先启用两步验证或 Passkey 才能执行此操作',
    );
    expect(result.current.isModalVisible).toBe(false);
    expect(result.current.verificationMethods.hasPassword).toBe(false);
    expect(result.current.verificationMethods.needsRelogin).toBe(false);
    expect(action).not.toHaveBeenCalled();
  });
});
