import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';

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
  buildCheckinUpdatePlan,
  DEFAULT_CHECKIN_INPUTS,
} from '../SettingsCheckin';
import { API, showError, showSuccess, showWarning } from '../../../../helpers';

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  API.put.mockResolvedValue({ data: { success: true } });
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

const BASELINE = {
  'checkin_setting.enabled': true,
  'checkin_setting.min_quota': '1000',
  'checkin_setting.max_quota': '10000',
  'checkin_setting.reward_type': 'points',
  'checkin_setting.min_points': '10',
  'checkin_setting.max_points': '30',
  'checkin_setting.points_expire_weeks': '0',
};

const OPTIONS = {
  ...BASELINE,
  'points_setting.enabled': true,
};

const findInputByValue = (container, value) =>
  Array.from(container.querySelectorAll('input')).find(
    (input) => input.value === String(value),
  );

describe('buildCheckinUpdatePlan', () => {
  it('目标 min > max 时返回明确错误，不产生任何更新', () => {
    expect(
      buildCheckinUpdatePlan(
        { ...BASELINE, 'checkin_setting.min_quota': '12000' },
        BASELINE,
      ),
    ).toEqual({
      error: '签到最小额度不能大于最大额度',
      updates: [],
    });
    expect(
      buildCheckinUpdatePlan(
        {
          ...BASELINE,
          'checkin_setting.min_points': '40',
          'checkin_setting.max_points': '20',
        },
        BASELINE,
      ),
    ).toEqual({
      error: '签到最小积分不能大于最大积分',
      updates: [],
    });
  });

  it('额度区间整体上移（目标 min > 基线 max）先发 max', () => {
    const plan = buildCheckinUpdatePlan(
      {
        ...BASELINE,
        'checkin_setting.min_quota': '12000',
        'checkin_setting.max_quota': '15000',
      },
      BASELINE,
    );
    expect(plan.error).toBeNull();
    expect(plan.updates).toEqual([
      { key: 'checkin_setting.max_quota', value: '15000' },
      { key: 'checkin_setting.min_quota', value: '12000' },
    ]);
  });

  it('额度区间整体下移（目标 max < 基线 min）先发 min', () => {
    const plan = buildCheckinUpdatePlan(
      {
        ...BASELINE,
        'checkin_setting.min_quota': '500',
        'checkin_setting.max_quota': '800',
      },
      BASELINE,
    );
    expect(plan.updates).toEqual([
      { key: 'checkin_setting.min_quota', value: '500' },
      { key: 'checkin_setting.max_quota', value: '800' },
    ]);
  });

  it('积分区间整体上移先发 max', () => {
    const plan = buildCheckinUpdatePlan(
      {
        ...BASELINE,
        'checkin_setting.min_points': '40',
        'checkin_setting.max_points': '50',
      },
      BASELINE,
    );
    expect(plan.updates).toEqual([
      { key: 'checkin_setting.max_points', value: '50' },
      { key: 'checkin_setting.min_points', value: '40' },
    ]);
  });

  it('积分区间整体下移先发 min', () => {
    const plan = buildCheckinUpdatePlan(
      {
        ...BASELINE,
        'checkin_setting.min_points': '5',
        'checkin_setting.max_points': '8',
      },
      BASELINE,
    );
    expect(plan.updates).toEqual([
      { key: 'checkin_setting.min_points', value: '5' },
      { key: 'checkin_setting.max_points', value: '8' },
    ]);
  });

  it('中间状态本来就合法时保持原顺序', () => {
    const plan = buildCheckinUpdatePlan(
      {
        ...BASELINE,
        'checkin_setting.min_quota': '2000',
        'checkin_setting.max_quota': '12000',
      },
      BASELINE,
    );
    expect(plan.updates).toEqual([
      { key: 'checkin_setting.min_quota', value: '2000' },
      { key: 'checkin_setting.max_quota', value: '12000' },
    ]);
  });

  it('只改一侧时按单个改动提交，其他改动项一并保留', () => {
    const plan = buildCheckinUpdatePlan(
      {
        ...BASELINE,
        'checkin_setting.enabled': false,
        'checkin_setting.max_points': '60',
      },
      BASELINE,
    );
    expect(plan.updates).toEqual([
      { key: 'checkin_setting.enabled', value: 'false' },
      { key: 'checkin_setting.max_points', value: '60' },
    ]);
  });

  it('没有改动时返回空更新列表', () => {
    expect(buildCheckinUpdatePlan(BASELINE, BASELINE)).toEqual({
      error: null,
      updates: [],
    });
  });
});

describe('SettingsCheckin 顺序保存', () => {
  it('区间上移时先发 max，第一个请求返回后才发 min', async () => {
    const calls = [];
    API.put.mockImplementation(
      (url, body) =>
        new Promise((resolve) => {
          calls.push({ url, body, resolve });
        }),
    );
    const refresh = vi.fn();
    const { container } = render(
      <SettingsCheckin options={OPTIONS} refresh={refresh} />,
    );

    fireEvent.change(findInputByValue(container, '1000'), {
      target: { value: '12000' },
    });
    fireEvent.change(findInputByValue(container, '10000'), {
      target: { value: '15000' },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存签到设置' }));

    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0].url).toBe('/api/points/admin/options');
    expect(calls[0].body).toEqual({
      key: 'checkin_setting.max_quota',
      value: '15000',
    });
    expect(calls).toHaveLength(1);

    await act(async () => {
      calls[0].resolve({ data: { success: true } });
    });
    await waitFor(() => expect(calls).toHaveLength(2));
    expect(calls[1].body).toEqual({
      key: 'checkin_setting.min_quota',
      value: '12000',
    });

    await act(async () => {
      calls[1].resolve({ data: { success: true } });
    });
    await waitFor(() => expect(showSuccess).toHaveBeenCalledWith('保存成功'));
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it('目标 min > max 时前端拦截，不发任何请求', async () => {
    const { container } = render(
      <SettingsCheckin options={OPTIONS} refresh={vi.fn()} />,
    );
    fireEvent.change(findInputByValue(container, '1000'), {
      target: { value: '12000' },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存签到设置' }));

    await waitFor(() =>
      expect(showError).toHaveBeenCalledWith('签到最小额度不能大于最大额度'),
    );
    expect(API.put).not.toHaveBeenCalled();
    expect(showWarning).not.toHaveBeenCalled();
  });

  it('首个请求失败时显示错误、停止后续请求且不刷新基线', async () => {
    API.put.mockResolvedValueOnce({
      data: { success: false, message: '额度上限校验失败' },
    });
    const refresh = vi.fn();
    const { container } = render(
      <SettingsCheckin options={OPTIONS} refresh={refresh} />,
    );
    fireEvent.change(findInputByValue(container, '1000'), {
      target: { value: '12000' },
    });
    fireEvent.change(findInputByValue(container, '10000'), {
      target: { value: '15000' },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存签到设置' }));

    await waitFor(() =>
      expect(showError).toHaveBeenCalledWith('额度上限校验失败'),
    );
    expect(API.put).toHaveBeenCalledTimes(1);
    expect(showSuccess).not.toHaveBeenCalled();
    expect(refresh).not.toHaveBeenCalled();

    // 基线未更新：再次保存仍从 max 开始发
    fireEvent.click(screen.getByRole('button', { name: '保存签到设置' }));
    await waitFor(() => expect(API.put).toHaveBeenCalledTimes(2));
    expect(API.put.mock.calls[1][1]).toEqual({
      key: 'checkin_setting.max_quota',
      value: '15000',
    });
  });
});
