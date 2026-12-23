import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

vi.mock('../../../helpers', async () => {
  const actual = await vi.importActual('../../../helpers');
  return {
    ...actual,
    API: { get: vi.fn(), post: vi.fn(), delete: vi.fn() },
    copy: vi.fn(),
    showError: vi.fn(),
    showSuccess: vi.fn(),
  };
});

import { API, copy, showError } from '../../../helpers';
import PlatformOverviewKeys from '../PlatformOverviewKeys';

const keyItem = {
  id: 7,
  name: '官网数据展示',
  key_prefix: 'po_abcdef',
  created_at: 1798024729,
  expires_at: 0,
  last_used_at: 0,
};

beforeEach(() => {
  vi.clearAllMocks();
});

describe('PlatformOverviewKeys', () => {
  it('加载并展示只读 Key 列表', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { items: [keyItem] } },
    });

    render(<PlatformOverviewKeys />);

    expect(await screen.findByText('官网数据展示')).toBeTruthy();
    expect(API.get).toHaveBeenCalledWith('/api/platform/overview/keys');
    expect(screen.getByText('po_abcdef')).toBeTruthy();
    expect(screen.getByText('永不过期')).toBeTruthy();
    expect(screen.getByText('从未使用')).toBeTruthy();
  });

  it('创建后只展示一次完整 Key，并复制到剪贴板', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { items: [] } },
    });
    API.post.mockResolvedValue({
      data: {
        success: true,
        data: {
          id: 8,
          name: '第三方站点',
          key: 'po_created_key_value',
          key_prefix: 'po_created',
          created_at: 1798024729,
          expires_at: 1798025000,
        },
      },
    });

    render(<PlatformOverviewKeys />);
    await waitFor(() => expect(API.get).toHaveBeenCalled());

    fireEvent.click(screen.getByRole('button', { name: /新建只读 Key/ }));
    const nameInput = await screen.findByPlaceholderText('例如：官网数据展示');
    fireEvent.change(nameInput, { target: { value: '第三方站点' } });
    fireEvent.click(screen.getByRole('button', { name: '创建' }));

    await waitFor(() => expect(API.post).toHaveBeenCalledTimes(1));
    expect(API.post).toHaveBeenCalledWith('/api/platform/overview/keys', {
      name: '第三方站点',
      expires_in_days: 30,
    });
    expect(await screen.findByText('只读 Key 已创建')).toBeTruthy();
    expect(screen.getByDisplayValue('po_created_key_value')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '复制 Key' }));
    await waitFor(() =>
      expect(copy).toHaveBeenCalledWith('po_created_key_value'),
    );
  });

  it('创建失败时展示后端错误信息', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { items: [] } },
    });
    API.post.mockResolvedValue({
      data: {
        success: false,
        message: 'expires_in_days 必须在 0 到 3650 之间',
      },
    });

    render(<PlatformOverviewKeys />);
    await waitFor(() => expect(API.get).toHaveBeenCalled());
    fireEvent.click(screen.getByRole('button', { name: /新建只读 Key/ }));
    await screen.findByPlaceholderText('例如：官网数据展示');
    fireEvent.click(screen.getByRole('button', { name: '创建' }));

    await waitFor(() =>
      expect(showError).toHaveBeenCalledWith(
        'expires_in_days 必须在 0 到 3650 之间',
      ),
    );
  });

  it('确认吊销后刷新 Key 列表', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { items: [keyItem] } },
    });
    API.delete.mockResolvedValue({ data: { success: true } });

    render(<PlatformOverviewKeys />);
    await screen.findByText('官网数据展示');

    fireEvent.click(screen.getByRole('button', { name: '吊销' }));
    await screen.findByText('确定吊销这个只读 Key 吗？');
    const confirmButtons = screen.getAllByRole('button', { name: '吊销' });
    fireEvent.click(confirmButtons[confirmButtons.length - 1]);

    await waitFor(() =>
      expect(API.delete).toHaveBeenCalledWith('/api/platform/overview/keys/7'),
    );
    await waitFor(() => expect(API.get).toHaveBeenCalledTimes(2));
  });
});
