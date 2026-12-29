import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';

vi.mock('../../../helpers', async () => {
  const actual = await vi.importActual('../../../helpers');
  return {
    ...actual,
    API: { get: vi.fn(), put: vi.fn() },
    showError: vi.fn(),
    showSuccess: vi.fn(),
  };
});

vi.mock('../../../components/table/redemptions', () => ({
  default: () => <div>REDEMPTIONS_TABLE</div>,
}));
vi.mock('../../Setting/Operation/SettingsPoints', () => ({
  default: (props) => (
    <div>
      POINTS_SETTINGS:
      {String(props.options?.['points_setting.enabled'])}
    </div>
  ),
}));
vi.mock('../../Setting/Operation/SettingsCheckin', () => ({
  default: () => <div>CHECKIN_SETTINGS</div>,
}));
vi.mock('../../Setting/Operation/components/ChannelPointsRewards', () => ({
  default: (props) => <div>CHANNEL_REWARDS:{String(props.disabled)}</div>,
}));
vi.mock('../RegisterRewardsPanel', () => ({
  default: (props) => <div>REGISTER_REWARDS:{String(props.pointsEnabled)}</div>,
}));

import { API, AdminRoute } from '../../../helpers';
import PointsAdmin, {
  LegacyRedemptionRedirect,
  resolvePointsAdminTab,
} from '../index';

function LocationProbe() {
  const location = useLocation();
  return (
    <div data-testid='location'>
      {location.pathname}
      {location.search}
    </div>
  );
}

const renderPointsAdmin = (initialEntry = '/console/points') =>
  render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <LocationProbe />
      <Routes>
        <Route path='/console/points' element={<PointsAdmin />} />
      </Routes>
    </MemoryRouter>,
  );

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  API.get.mockResolvedValue({
    data: {
      success: true,
      data: [
        { key: 'points_setting.enabled', value: 'true' },
        { key: 'points_setting.require_kyc', value: 'false' },
      ],
    },
  });
});

describe('积分管理页签', () => {
  it('默认打开兑换码页签并通过 admin options 接口加载设置', async () => {
    renderPointsAdmin();

    expect(await screen.findByText('REDEMPTIONS_TABLE')).toBeInTheDocument();
    expect(screen.getByTestId('location').textContent).toBe('/console/points');
    expect(API.get).toHaveBeenCalledWith('/api/points/admin/options');
  });

  it('切换页签会写入 URL tab，并支持直接深链进入', async () => {
    renderPointsAdmin();
    await screen.findByText('REDEMPTIONS_TABLE');

    fireEvent.click(screen.getByText('签到设置'));
    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toBe(
        '/console/points?tab=checkin',
      ),
    );
    expect(await screen.findByText('CHECKIN_SETTINGS')).toBeInTheDocument();

    fireEvent.click(screen.getByText('积分设置'));
    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toBe(
        '/console/points?tab=rules',
      ),
    );
    expect(await screen.findByText('POINTS_SETTINGS:true')).toBeInTheDocument();

    fireEvent.click(screen.getByText('渠道积分奖励'));
    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toBe(
        '/console/points?tab=channel-rewards',
      ),
    );
    expect(
      await screen.findByText('CHANNEL_REWARDS:false'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByText('注册积分奖励'));
    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toBe(
        '/console/points?tab=register-rewards',
      ),
    );
    expect(
      await screen.findByText('REGISTER_REWARDS:true'),
    ).toBeInTheDocument();
  });

  it('直接访问合法 tab 深链会渲染对应页签', async () => {
    renderPointsAdmin('/console/points?tab=register-rewards');
    expect(
      await screen.findByText('REGISTER_REWARDS:true'),
    ).toBeInTheDocument();
  });

  it('未知 tab 回退到默认兑换码页签', async () => {
    renderPointsAdmin('/console/points?tab=unknown');
    expect(await screen.findByText('REDEMPTIONS_TABLE')).toBeInTheDocument();
    expect(resolvePointsAdminTab('unknown')).toBe('redemption');
    expect(resolvePointsAdminTab(null)).toBe('redemption');
  });

  it('配置加载失败时只显示错误，不渲染可编辑设置', async () => {
    API.get.mockResolvedValueOnce({
      data: { success: false, message: '配置接口不可用' },
    });
    renderPointsAdmin('/console/points?tab=rules');

    expect(await screen.findByText('配置接口不可用')).toBeInTheDocument();
    expect(screen.queryByText(/POINTS_SETTINGS/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument();
  });

  it.each([
    ['rules', 'POINTS_SETTINGS:true'],
    ['checkin', 'CHECKIN_SETTINGS'],
    ['channel-rewards', 'CHANNEL_REWARDS:false'],
  ])('%s 页签加载失败后可点击重试重新加载设置', async (tab, expectedText) => {
    API.get.mockResolvedValueOnce({
      data: { success: false, message: '配置接口不可用' },
    });
    renderPointsAdmin(`/console/points?tab=${tab}`);

    expect(await screen.findByText('配置接口不可用')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '重试' }));

    expect(await screen.findByText(expectedText)).toBeInTheDocument();
    expect(API.get).toHaveBeenCalledTimes(2);
    expect(API.get).toHaveBeenLastCalledWith('/api/points/admin/options');
  });

  it('将积分系统关闭状态传给注册奖励表', async () => {
    API.get.mockResolvedValueOnce({
      data: {
        success: true,
        data: [{ key: 'points_setting.enabled', value: 'false' }],
      },
    });
    renderPointsAdmin('/console/points?tab=register-rewards');

    expect(
      await screen.findByText('REGISTER_REWARDS:false'),
    ).toBeInTheDocument();
  });

  it('配置加载失败时注册奖励表收到未知状态，不冒充已开启或已关闭', async () => {
    API.get.mockResolvedValueOnce({
      data: { success: false, message: '配置接口不可用' },
    });
    renderPointsAdmin('/console/points?tab=register-rewards');

    expect(
      await screen.findByText('REGISTER_REWARDS:null'),
    ).toBeInTheDocument();
  });
});

describe('旧 /console/redemption 重定向', () => {
  const renderLegacy = () =>
    render(
      <MemoryRouter initialEntries={['/console/redemption']}>
        <Routes>
          <Route
            path='/console/redemption'
            element={
              <AdminRoute>
                <LegacyRedemptionRedirect />
              </AdminRoute>
            }
          />
          <Route path='/console/points' element={<LocationProbe />} />
          <Route path='/forbidden' element={<div>FORBIDDEN</div>} />
          <Route path='/login' element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>,
    );

  it('管理员会被重定向到 /console/points?tab=redemption', async () => {
    localStorage.setItem('user', JSON.stringify({ role: 10 }));
    renderLegacy();
    expect((await screen.findByTestId('location')).textContent).toBe(
      '/console/points?tab=redemption',
    );
  });

  it('普通用户仍被管理员守卫拦到 forbidden', () => {
    localStorage.setItem('user', JSON.stringify({ role: 1 }));
    renderLegacy();
    expect(screen.getByText('FORBIDDEN')).toBeInTheDocument();
  });

  it('未登录用户仍被带去登录页并保留来源', async () => {
    renderLegacy();
    expect((await screen.findByTestId('location')).textContent).toBe(
      '/login?redirect=%2Fconsole%2Fredemption',
    );
  });
});
