import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

vi.mock('../../../../helpers', async () => {
  const actual = await vi.importActual('../../../../helpers');
  return {
    ...actual,
    API: { put: vi.fn() },
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showWarning: vi.fn(),
  };
});

import { API, showSuccess } from '../../../../helpers';
import SettingsCreditLimit from '../SettingsCreditLimit';

const OPTIONS = {
  PreConsumedQuota: '500',
  'quota_setting.enable_free_model_pre_consume': true,
};

beforeEach(() => {
  vi.clearAllMocks();
  API.put.mockResolvedValue({ data: { success: true } });
});

describe('SettingsCreditLimit', () => {
  it('不再渲染新用户初始额度，其他额度设置仍可保存', async () => {
    const refresh = vi.fn();
    const { container } = render(
      <SettingsCreditLimit options={OPTIONS} refresh={refresh} />,
    );

    expect(screen.queryByText('新用户初始额度')).not.toBeInTheDocument();
    expect(screen.getByText('请求预扣费额度')).toBeInTheDocument();

    const preConsumedInput = Array.from(
      container.querySelectorAll('input'),
    ).find((input) => input.value === '500');
    expect(preConsumedInput).toBeTruthy();

    fireEvent.change(preConsumedInput, { target: { value: '600' } });
    fireEvent.click(screen.getByRole('button', { name: '保存额度设置' }));

    await waitFor(() => expect(API.put).toHaveBeenCalledTimes(1));
    expect(API.put).toHaveBeenCalledWith('/api/option/', {
      key: 'PreConsumedQuota',
      value: '600',
    });
    await waitFor(() => expect(showSuccess).toHaveBeenCalledWith('保存成功'));
    expect(refresh).toHaveBeenCalled();
  });
});
