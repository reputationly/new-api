import React from 'react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import {
  render,
  screen,
  fireEvent,
  waitFor,
  act,
} from '@testing-library/react';

vi.mock('../../../helpers', async () => {
  const actual = await vi.importActual('../../../helpers');
  return {
    ...actual,
    API: {
      get: vi.fn(),
      post: vi.fn(),
    },
    showError: vi.fn(),
    showSuccess: vi.fn(),
  };
});

import { API } from '../../../helpers';
import ReconcilePage from '../index';

const summaryData = {
  start: 1700000000,
  end: 1700086400,
  inflow: [],
  consume: {
    total_quota: 0,
    points_consumed: 0,
    credit_consumed: 0,
    cash_consumed: 0,
  },
  balance: {
    cash: 0,
    points: 0,
    credit_used: 0,
    credit_limit: 0,
    credit_exposed: 0,
  },
  revenue: {
    cash_fen_total: 12345,
    gift_quota: 0,
    credit_grant: 0,
    adjust_quota: 0,
    expired_points_quota: 0,
  },
};

function mockReconcileApis(overrides = {}) {
  API.get.mockImplementation((url) => {
    const u = String(url);
    // override 的 key 是 URL 片段（例如 /reconcile/...），不能按完整 URL 等值查找。
    const override = Object.entries(overrides).find(([part]) =>
      u.includes(part),
    );
    if (override && typeof override[1] === 'function') return override[1](url);
    if (u.includes('/reconcile/admin/fund/summary')) {
      return Promise.resolve({ data: { success: true, data: summaryData } });
    }
    if (u.includes('/reconcile/admin/fund/consistency')) {
      return Promise.resolve({
        data: {
          success: true,
          data: { has_baseline: false, items: [], all_ok: true },
        },
      });
    }
    if (u.includes('/reconcile/admin/fund/entries')) {
      return Promise.resolve({
        data: { success: true, data: { items: [], total: 0 } },
      });
    }
    if (u.includes('/user/points/lots/surplus')) {
      return Promise.resolve({
        data: { success: true, data: { items: [], total: 0 } },
      });
    }
    return Promise.resolve({ data: { success: false } });
  });
}

const calledUrls = () => API.get.mock.calls.map(([url]) => String(url));
const called = (part) => calledUrls().some((url) => url.includes(part));

describe('对账管理页：按需加载与状态保留', () => {
  beforeEach(() => {
    API.get.mockReset();
    API.post.mockReset();
    mockReconcileApis();
  });

  it('默认收入对账不拉渠道列表，切到成本对账才加载', async () => {
    render(<ReconcilePage />);
    await waitFor(() =>
      expect(called('/reconcile/admin/fund/summary')).toBe(true),
    );
    expect(called('/api/channel/?')).toBe(false);

    fireEvent.click(screen.getByText('成本对账'));
    await waitFor(() => expect(called('/api/channel/?')).toBe(true));
  });

  it('切走再切回不重新请求 summary', async () => {
    render(<ReconcilePage />);
    await waitFor(() =>
      expect(called('/reconcile/admin/fund/summary')).toBe(true),
    );
    const before = calledUrls().filter((url) =>
      url.includes('/reconcile/admin/fund/summary'),
    ).length;

    fireEvent.click(screen.getByText('成本对账'));
    await waitFor(() => expect(called('/api/channel/?')).toBe(true));
    fireEvent.click(screen.getByText('收入对账'));
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 50));
    });

    const after = calledUrls().filter((url) =>
      url.includes('/reconcile/admin/fund/summary'),
    ).length;
    expect(after).toBe(before);
  });

  it('consistency 未返回时，summary 已经可以渲染', async () => {
    mockReconcileApis({
      '/reconcile/admin/fund/consistency': () => new Promise(() => {}),
    });
    render(<ReconcilePage />);

    // summary 的 ¥123.45 已经显示，尽管 consistency 永远 pending
    await screen.findByText(/123\.45/);
    expect(called('/reconcile/admin/fund/consistency')).toBe(true);
  });

  it('初始化基线成功后，强制刷新 summary 与 consistency', async () => {
    API.post.mockResolvedValue({
      data: { success: true, data: { created: 3 } },
    });
    render(<ReconcilePage />);

    fireEvent.click(
      await screen.findByRole('button', { name: '初始化对账基线' }),
    );
    fireEvent.click(await screen.findByText('确定'));

    await waitFor(() =>
      expect(API.post).toHaveBeenCalledWith(
        '/api/reconcile/admin/fund/baseline',
      ),
    );
    await waitFor(() => {
      const urls = calledUrls();
      expect(
        urls.some((url) => url.includes('/fund/consistency?refresh=1')),
      ).toBe(true);
      expect(
        urls.some(
          (url) => url.includes('/fund/summary') && url.includes('refresh=1'),
        ),
      ).toBe(true);
    });
  });
});
