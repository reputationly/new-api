import React from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

vi.mock('../../../../../helpers', async () => {
  const actual = await vi.importActual('../../../../../helpers');
  return {
    ...actual,
    API: { get: vi.fn(), put: vi.fn() },
    copy: vi.fn(),
    showError: vi.fn(),
    showSuccess: vi.fn(),
  };
});

import ChannelPointsRewards, {
  buildNewRuleDraft,
} from '../ChannelPointsRewards';
import { API, showSuccess } from '../../../../../helpers';

/**
 * 渠道奖励的「有效期」初值必须被保存，且不再继承旧版全局
 * `new_user_expire_days`。输入框用 initValue 显示预填值，而待保存的 draft
 * 只在 onChange 时才写入——打开弹窗时就要把预填值放进 draft。
 */

describe('buildNewRuleDraft', () => {
  it('把传入的有效期带进 draft（不动输入框直接保存也不丢）', () => {
    const draft = buildNewRuleDraft(90);
    expect(draft.expire_days).toBe(90);

    const payload = { ...draft, enabled: true };
    expect(payload.expire_days).toBe(90);
  });

  it('缺省为 0（永不过期），不是缺字段', () => {
    const draft = buildNewRuleDraft();
    expect(Object.prototype.hasOwnProperty.call(draft, 'expire_days')).toBe(
      true,
    );
    expect(draft.expire_days).toBe(0);
  });

  it('脏输入被收敛成非负整数', () => {
    expect(buildNewRuleDraft(undefined).expire_days).toBe(0);
    expect(buildNewRuleDraft(null).expire_days).toBe(0);
    expect(buildNewRuleDraft('30').expire_days).toBe(30);
    expect(buildNewRuleDraft(-5).expire_days).toBe(0);
    expect(buildNewRuleDraft(12.7).expire_days).toBe(12);
  });

  it('积分默认 0（不赠送），避免预填成其它值', () => {
    expect(buildNewRuleDraft(90).points).toBe(0);
  });
});

const EXISTING_RULE = {
  inviter_id: 7,
  username: 'Alice',
  aff_code: 'abc123',
  points: 100,
  expire_days: 30,
  remark: '合作渠道',
  enabled: true,
};

beforeEach(() => {
  vi.clearAllMocks();
  API.put.mockResolvedValue({ data: { success: true } });
});

afterEach(() => {
  document.body.innerHTML = '';
});

describe('ChannelPointsRewards 与积分管理接口', () => {
  it('保存渠道规则走 /api/points/admin/options', async () => {
    render(
      <ChannelPointsRewards
        options={{
          'points_setting.enabled': true,
          'points_setting.channel_rewards': JSON.stringify([EXISTING_RULE]),
        }}
        refresh={vi.fn()}
        disabled={false}
      />,
    );

    expect(await screen.findByText('Alice')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('switch', { name: 'Alice 启用渠道奖励' }));

    await waitFor(() => expect(API.put).toHaveBeenCalledTimes(1));
    expect(API.put).toHaveBeenCalledWith('/api/points/admin/options', {
      key: 'points_setting.channel_rewards',
      value: JSON.stringify([{ ...EXISTING_RULE, enabled: false }]),
    });
    await waitFor(() =>
      expect(showSuccess).toHaveBeenCalledWith('渠道积分奖励已保存'),
    );
  });

  it('新建渠道规则默认有效期为 0，不读取旧版 new_user_expire_days', async () => {
    render(
      <ChannelPointsRewards
        options={{
          'points_setting.enabled': true,
          'points_setting.new_user_expire_days': '90',
          'points_setting.channel_rewards': '[]',
        }}
        refresh={vi.fn()}
        disabled={false}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: /添加渠道/ }));
    const expireInput = await screen.findByPlaceholderText('0 = 永不过期');
    expect(expireInput).toHaveValue('0');
  });

  it('积分系统关闭时展示提示并禁用添加/开关', () => {
    render(
      <ChannelPointsRewards
        options={{
          'points_setting.enabled': false,
          'points_setting.channel_rewards': JSON.stringify([EXISTING_RULE]),
        }}
        refresh={vi.fn()}
        disabled
      />,
    );

    expect(
      screen.getByText('积分系统总开关未启用，本表配置不会生效。'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /添加渠道/ })).toBeDisabled();
  });
});
