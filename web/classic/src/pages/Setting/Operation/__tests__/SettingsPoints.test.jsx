import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';

vi.mock('../../../../helpers', async () => {
  const actual = await vi.importActual('../../../../helpers');
  return {
    ...actual,
    API: { get: vi.fn(), put: vi.fn() },
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showWarning: vi.fn(),
  };
});

import { API, showSuccess, showWarning } from '../../../../helpers';
import SettingsPoints from '../SettingsPoints';

const OPTIONS = {
  'points_setting.enabled': true,
  'points_setting.require_kyc': false,
  'points_setting.quota_per_point': '684.93',
  'points_setting.kyc_verified_points': '100',
  'points_setting.kyc_inviter_points': '200',
  'points_setting.kyc_verified_expire_days': '90',
  'points_setting.kyc_inviter_expire_days': '180',
  'points_setting.enabled_channels': JSON.stringify([1, 2]),
};

const renderSettings = () =>
  render(
    <MemoryRouter>
      <SettingsPoints options={OPTIONS} refresh={vi.fn()} />
    </MemoryRouter>,
  );

beforeEach(() => {
  vi.clearAllMocks();
  API.get.mockResolvedValue({
    data: { success: true, data: { items: [] } },
  });
  API.put.mockResolvedValue({ data: { success: true } });
});

describe('SettingsPoints', () => {
  it('不再渲染旧的新用户注册赠分与内嵌渠道奖励', async () => {
    renderSettings();

    await waitFor(() => expect(API.get).toHaveBeenCalled());
    expect(screen.queryByText('新用户注册赠送积分')).not.toBeInTheDocument();
    expect(screen.queryByText('注册赠分有效期（天）')).not.toBeInTheDocument();
    expect(screen.queryByText('渠道积分奖励')).not.toBeInTheDocument();
    expect(screen.getByText('实名认证赠送积分(本人)')).toBeInTheDocument();
    expect(
      screen.getByText(/新用户注册奖励已移至「注册积分奖励」页签/),
    ).toBeInTheDocument();
  });

  it('保存积分设置走 /api/points/admin/options', async () => {
    const { container } = renderSettings();
    await waitFor(() => expect(API.get).toHaveBeenCalled());

    const pointsInput = Array.from(container.querySelectorAll('input')).find(
      (input) => input.value === '100',
    );
    expect(pointsInput).toBeTruthy();
    fireEvent.change(pointsInput, { target: { value: '150' } });

    fireEvent.click(screen.getByRole('button', { name: '保存积分设置' }));

    await waitFor(() => expect(API.put).toHaveBeenCalledTimes(1));
    expect(API.put).toHaveBeenCalledWith('/api/points/admin/options', {
      key: 'points_setting.kyc_verified_points',
      value: '150',
    });
    await waitFor(() => expect(showSuccess).toHaveBeenCalledWith('保存成功'));
  });

  it('没有修改时不发请求', async () => {
    renderSettings();
    await waitFor(() => expect(API.get).toHaveBeenCalled());
    fireEvent.click(screen.getByRole('button', { name: '保存积分设置' }));
    await waitFor(() =>
      expect(showWarning).toHaveBeenCalledWith('你似乎并没有修改什么'),
    );
    expect(API.put).not.toHaveBeenCalled();
  });
});
