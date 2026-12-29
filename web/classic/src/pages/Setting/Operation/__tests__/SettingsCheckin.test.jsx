import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';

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

import SettingsCheckin, {
  buildCheckinInputs,
  DEFAULT_CHECKIN_INPUTS,
} from '../SettingsCheckin';

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
});

describe('buildCheckinInputs', () => {
  it('部分 options 响应不会清空未返回字段的默认值', () => {
    const merged = buildCheckinInputs({
      'checkin_setting.enabled': 'true',
      'checkin_setting.reward_type': 'points',
      'checkin_setting.min_points': '10',
    });

    expect(merged['checkin_setting.enabled']).toBe(true);
    expect(merged['checkin_setting.reward_type']).toBe('points');
    expect(merged['checkin_setting.min_points']).toBe('10');
    expect(merged['checkin_setting.max_points']).toBe(
      DEFAULT_CHECKIN_INPUTS['checkin_setting.max_points'],
    );
    expect(merged['checkin_setting.min_quota']).toBe(
      DEFAULT_CHECKIN_INPUTS['checkin_setting.min_quota'],
    );
    expect(merged['checkin_setting.max_quota']).toBe(
      DEFAULT_CHECKIN_INPUTS['checkin_setting.max_quota'],
    );
    expect(merged['checkin_setting.points_expire_weeks']).toBe(
      DEFAULT_CHECKIN_INPUTS['checkin_setting.points_expire_weeks'],
    );
  });

  it('空对象/空值时全部回退到默认值', () => {
    expect(buildCheckinInputs({})).toEqual(DEFAULT_CHECKIN_INPUTS);
    expect(buildCheckinInputs(null)).toEqual(DEFAULT_CHECKIN_INPUTS);
    expect(buildCheckinInputs(undefined)).toEqual(DEFAULT_CHECKIN_INPUTS);
    expect(
      buildCheckinInputs({ 'checkin_setting.enabled': undefined })[
        'checkin_setting.enabled'
      ],
    ).toBe(false);
  });
});

describe('SettingsCheckin 对部分响应的渲染', () => {
  it('保留未返回字段的默认值，并识别积分模式', () => {
    const { container } = render(
      <SettingsCheckin
        options={{
          'checkin_setting.enabled': 'true',
          'checkin_setting.reward_type': 'points',
          'checkin_setting.min_points': '10',
          'points_setting.enabled': true,
        }}
        refresh={vi.fn()}
      />,
    );

    expect(
      screen.getByText('签到功能允许用户每日签到获取随机积分奖励'),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        '积分模式下签到只发放积分；额度奖励会把赠送混入现金池，因此已停用。',
      ),
    ).toBeInTheDocument();

    const values = Array.from(container.querySelectorAll('input')).map(
      (input) => input.value,
    );
    expect(values).toContain('10'); // 响应里有
    expect(values).toContain('10000'); // 响应缺失，保留默认 max_quota
    expect(values).toContain('0'); // 响应缺失，保留默认 max_points
  });
});
