import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
  fetchTokenKeys: vi.fn(),
  getServerAddress: vi.fn(),
  showError: vi.fn(),
}));

vi.mock('../../../helpers/token', () => ({
  fetchTokenKeys: mocks.fetchTokenKeys,
  getServerAddress: mocks.getServerAddress,
}));

vi.mock('../../../helpers', () => ({
  showError: mocks.showError,
}));

import { useTokenKeys } from '../useTokenKeys';

describe('useTokenKeys identity verification', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.fetchTokenKeys.mockResolvedValue(['token-key']);
    mocks.getServerAddress.mockReturnValue('https://example.com');
  });

  it('确认身份前不读取 API 密钥，验证通过后才加载', async () => {
    let verifiedAction;
    const verifyIdentity = vi.fn((action) => {
      verifiedAction = action;
    });
    const { result } = renderHook(() =>
      useTokenKeys(undefined, verifyIdentity),
    );

    await waitFor(() => {
      expect(verifyIdentity).toHaveBeenCalledTimes(1);
    });
    expect(mocks.fetchTokenKeys).not.toHaveBeenCalled();
    expect(result.current.isLoading).toBe(true);

    await act(async () => {
      await verifiedAction();
    });

    expect(mocks.fetchTokenKeys).toHaveBeenCalledTimes(1);
    expect(result.current.keys).toEqual(['token-key']);
    expect(result.current.isLoading).toBe(false);
  });
});
