import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

vi.mock('../../../helpers', async () => {
  const actual = await vi.importActual('../../../helpers');
  return {
    ...actual,
    API: { get: vi.fn(), put: vi.fn() },
    showError: vi.fn(),
    showSuccess: vi.fn(),
  };
});

import { API, showError, showSuccess } from '../../../helpers';
import RegisterRewardsPanel from '../RegisterRewardsPanel';

const makePayload = (overrides = {}) => ({
  register_enabled: true,
  methods: [
    {
      method: 'password',
      name: '邮箱 / 密码注册',
      kind: 'password',
      open: true,
      reason: '',
      rule: { enabled: false, points: 0, expire_days: 0 },
    },
    {
      method: 'custom:12',
      name: '江城模镜',
      kind: 'custom_oauth',
      provider_id: 12,
      slug: 'jiangcheng-mojing',
      open: true,
      reason: '',
      rule: { enabled: true, points: 100, expire_days: 30 },
    },
    {
      method: 'github',
      name: 'GitHub',
      kind: 'builtin_oauth',
      open: false,
      reason: 'method_disabled',
      rule: { enabled: true, points: 50, expire_days: 10 },
    },
    {
      method: 'discord',
      name: 'Discord',
      kind: 'builtin_oauth',
      open: false,
      reason: 'method_disabled',
      rule: { enabled: false, points: 0, expire_days: 0 },
    },
  ],
  ...overrides,
});

const renderPanel = async (payload = makePayload(), props = {}) => {
  API.get.mockResolvedValue({
    data: { success: true, data: payload },
  });
  const utils = render(
    <RegisterRewardsPanel pointsEnabled={true} {...props} />,
  );
  await screen.findByText('江城模镜');
  return utils;
};

beforeEach(() => {
  vi.clearAllMocks();
  API.put.mockResolvedValue({
    data: { success: true, data: makePayload() },
  });
});

describe('注册积分奖励表', () => {
  it('展示全部注册方式（包括关闭的自定义 Provider）及其只读存量值', async () => {
    await renderPanel();

    expect(API.get).toHaveBeenCalledWith(
      '/api/points/admin/registration-rewards',
    );
    expect(screen.getByText('邮箱 / 密码注册')).toBeInTheDocument();
    expect(screen.getByText('GitHub')).toBeInTheDocument();
    expect(
      screen.getByText('自定义 OAuth · jiangcheng-mojing'),
    ).toBeInTheDocument();

    const githubSwitch = screen.getByRole('switch', {
      name: 'GitHub 注册赠分开关',
    });
    // 已启用存量规则的关闭行允许在这里关闭，但不能改数值
    expect(githubSwitch).toBeEnabled();
    expect(githubSwitch).toBeChecked();

    const githubPoints = screen.getByRole('spinbutton', {
      name: 'GitHub 赠送积分',
    });
    const githubExpire = screen.getByRole('spinbutton', {
      name: 'GitHub 积分有效期（天）',
    });
    expect(githubPoints).toBeDisabled();
    expect(githubExpire).toBeDisabled();
    expect(githubPoints).toHaveValue('50');
    expect(githubExpire).toHaveValue('10');
    expect(screen.getByText('入口未开放，已保留原有规则')).toBeInTheDocument();

    const discordSwitch = screen.getByRole('switch', {
      name: 'Discord 注册赠分开关',
    });
    expect(discordSwitch).toBeDisabled();
    expect(discordSwitch).not.toBeChecked();
    expect(screen.getByText('入口开放后才能配置')).toBeInTheDocument();
  });

  it('奖励关闭时积分与有效期输入框禁用；开启后启用', async () => {
    await renderPanel();

    const passwordSwitch = screen.getByRole('switch', {
      name: '邮箱 / 密码注册 注册赠分开关',
    });
    const passwordPoints = screen.getByRole('spinbutton', {
      name: '邮箱 / 密码注册 赠送积分',
    });
    const passwordExpire = screen.getByRole('spinbutton', {
      name: '邮箱 / 密码注册 积分有效期（天）',
    });

    expect(passwordSwitch).not.toBeChecked();
    expect(passwordPoints).toBeDisabled();
    expect(passwordExpire).toBeDisabled();

    fireEvent.click(passwordSwitch);

    await waitFor(() => expect(passwordPoints).toBeEnabled());
    expect(passwordExpire).toBeEnabled();
  });

  it('开启赠分但积分为 0 时拒绝保存并提示', async () => {
    await renderPanel();

    fireEvent.click(
      screen.getByRole('switch', { name: '邮箱 / 密码注册 注册赠分开关' }),
    );
    fireEvent.click(screen.getByRole('button', { name: '保存注册奖励' }));

    await waitFor(() => expect(showError).toHaveBeenCalled());
    expect(showError.mock.calls[0][0]).toContain(
      '邮箱 / 密码注册：开启注册赠分时，赠送积分必须大于 0',
    );
    expect(API.put).not.toHaveBeenCalled();
  });

  it('保存时提交开放方法；未改动的关闭行保持省略', async () => {
    await renderPanel();

    fireEvent.click(
      screen.getByRole('switch', { name: '邮箱 / 密码注册 注册赠分开关' }),
    );
    const passwordPoints = screen.getByRole('spinbutton', {
      name: '邮箱 / 密码注册 赠送积分',
    });
    fireEvent.change(passwordPoints, { target: { value: '50' } });

    const updatedPayload = makePayload();
    updatedPayload.methods[0].rule = {
      enabled: true,
      points: 50,
      expire_days: 0,
    };
    API.put.mockResolvedValue({
      data: { success: true, data: updatedPayload },
    });

    fireEvent.click(screen.getByRole('button', { name: '保存注册奖励' }));

    await waitFor(() => expect(API.put).toHaveBeenCalledTimes(1));
    expect(API.put).toHaveBeenCalledWith(
      '/api/points/admin/registration-rewards',
      {
        rules: [
          {
            method: 'password',
            enabled: true,
            points: 50,
            expire_days: 0,
          },
          {
            method: 'custom:12',
            enabled: true,
            points: 100,
            expire_days: 30,
          },
        ],
      },
    );
    await waitFor(() =>
      expect(showSuccess).toHaveBeenCalledWith('注册积分奖励已保存'),
    );
    // 关闭行 GitHub 的草稿未改动，不提交，仍展示原值
    expect(
      screen.getByRole('spinbutton', { name: 'GitHub 赠送积分' }),
    ).toHaveValue('50');
  });

  it('关闭行已启用存量奖励可关闭：保存时按原始数值提交 enabled:false', async () => {
    await renderPanel();

    const githubSwitch = screen.getByRole('switch', {
      name: 'GitHub 注册赠分开关',
    });
    fireEvent.click(githubSwitch);

    await waitFor(() => expect(githubSwitch).not.toBeChecked());
    expect(githubSwitch).toBeDisabled();
    expect(screen.getByText('入口未开放，保存后停止赠分')).toBeInTheDocument();
    expect(
      screen.getByRole('spinbutton', { name: 'GitHub 赠送积分' }),
    ).toBeDisabled();
    expect(
      screen.getByRole('spinbutton', { name: 'GitHub 积分有效期（天）' }),
    ).toBeDisabled();

    const updatedPayload = makePayload();
    updatedPayload.methods.find((m) => m.method === 'github').rule = {
      enabled: false,
      points: 50,
      expire_days: 10,
    };
    API.put.mockResolvedValue({
      data: { success: true, data: updatedPayload },
    });

    fireEvent.click(screen.getByRole('button', { name: '保存注册奖励' }));

    await waitFor(() => expect(API.put).toHaveBeenCalledTimes(1));
    expect(API.put).toHaveBeenCalledWith(
      '/api/points/admin/registration-rewards',
      {
        rules: [
          {
            method: 'password',
            enabled: false,
            points: 0,
            expire_days: 0,
          },
          {
            method: 'custom:12',
            enabled: true,
            points: 100,
            expire_days: 30,
          },
          {
            method: 'github',
            enabled: false,
            points: 50,
            expire_days: 10,
          },
        ],
      },
    );
    await waitFor(() =>
      expect(showSuccess).toHaveBeenCalledWith('注册积分奖励已保存'),
    );
    // 保存后响应里已是关闭状态，不再显示待停用
    expect(
      screen.queryByText('入口未开放，保存后停止赠分'),
    ).not.toBeInTheDocument();
    expect(screen.getAllByText('入口开放后才能配置').length).toBeGreaterThan(0);
  });

  it('撤销更改会恢复到服务端下发的草稿', async () => {
    await renderPanel();

    const passwordSwitch = screen.getByRole('switch', {
      name: '邮箱 / 密码注册 注册赠分开关',
    });
    fireEvent.click(passwordSwitch);
    const passwordPoints = screen.getByRole('spinbutton', {
      name: '邮箱 / 密码注册 赠送积分',
    });
    await waitFor(() => expect(passwordPoints).toBeEnabled());
    fireEvent.change(passwordPoints, { target: { value: '20' } });
    await waitFor(() => expect(passwordPoints).toHaveValue('20'));

    const resetButton = screen.getByRole('button', { name: '撤销更改' });
    await waitFor(() => expect(resetButton).toBeEnabled());
    fireEvent.click(resetButton);

    await waitFor(() => expect(passwordSwitch).not.toBeChecked());
    expect(passwordPoints).toBeDisabled();
    expect(passwordPoints).toHaveValue('0');
  });

  it('撤销更改也会恢复关闭行的待停用草稿', async () => {
    await renderPanel();

    const githubSwitch = screen.getByRole('switch', {
      name: 'GitHub 注册赠分开关',
    });
    fireEvent.click(githubSwitch);
    await waitFor(() => expect(githubSwitch).not.toBeChecked());
    expect(githubSwitch).toBeDisabled();

    const resetButton = screen.getByRole('button', { name: '撤销更改' });
    await waitFor(() => expect(resetButton).toBeEnabled());
    fireEvent.click(resetButton);

    await waitFor(() => expect(githubSwitch).toBeChecked());
    expect(githubSwitch).toBeEnabled();
    expect(screen.getByText('入口未开放，已保留原有规则')).toBeInTheDocument();
  });

  it('全站注册关闭时仍可关闭已启用的存量奖励', async () => {
    const payload = makePayload({ register_enabled: false });
    payload.methods = payload.methods.map((method) => ({
      ...method,
      open: false,
      reason: 'global_disabled',
    }));
    await renderPanel(payload);

    expect(
      screen.getByText(
        '全站注册已关闭：所有注册入口当前都不可用。重新开启全站注册后才能新配置或开启奖励；已启用的存量奖励仍可在这里关闭。',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('switch', { name: '邮箱 / 密码注册 注册赠分开关' }),
    ).toBeDisabled();
    expect(
      screen.getByRole('switch', { name: 'Discord 注册赠分开关' }),
    ).toBeDisabled();
    expect(
      screen.getByRole('switch', { name: 'GitHub 注册赠分开关' }),
    ).toBeEnabled();
    expect(
      screen.getByRole('switch', { name: '江城模镜 注册赠分开关' }),
    ).toBeEnabled();
    expect(screen.getAllByText('入口开放后才能配置').length).toBeGreaterThan(0);

    const githubSwitch = screen.getByRole('switch', {
      name: 'GitHub 注册赠分开关',
    });
    fireEvent.click(githubSwitch);
    await waitFor(() => expect(githubSwitch).not.toBeChecked());
    expect(githubSwitch).toBeDisabled();

    const updatedPayload = makePayload({ register_enabled: false });
    updatedPayload.methods = updatedPayload.methods.map((method) => ({
      ...method,
      open: false,
      reason: 'global_disabled',
    }));
    updatedPayload.methods.find((m) => m.method === 'github').rule = {
      enabled: false,
      points: 50,
      expire_days: 10,
    };
    API.put.mockResolvedValue({
      data: { success: true, data: updatedPayload },
    });

    fireEvent.click(screen.getByRole('button', { name: '保存注册奖励' }));
    await waitFor(() => expect(API.put).toHaveBeenCalledTimes(1));
    expect(API.put).toHaveBeenCalledWith(
      '/api/points/admin/registration-rewards',
      {
        rules: [
          {
            method: 'github',
            enabled: false,
            points: 50,
            expire_days: 10,
          },
        ],
      },
    );
  });

  it('后端保存失败时透出错误信息且不清空草稿', async () => {
    await renderPanel();
    API.put.mockResolvedValue({
      data: { success: false, message: '关闭的注册方式不能修改' },
    });

    fireEvent.click(
      screen.getByRole('switch', { name: '邮箱 / 密码注册 注册赠分开关' }),
    );
    fireEvent.change(
      screen.getByRole('spinbutton', { name: '邮箱 / 密码注册 赠送积分' }),
      { target: { value: '10' } },
    );
    fireEvent.click(screen.getByRole('button', { name: '保存注册奖励' }));

    await waitFor(() =>
      expect(showError).toHaveBeenCalledWith('关闭的注册方式不能修改'),
    );
    expect(showSuccess).not.toHaveBeenCalled();
    expect(
      screen.getByRole('spinbutton', { name: '邮箱 / 密码注册 赠送积分' }),
    ).toHaveValue('10');
  });

  it('加载失败时禁用保存且不提交空规则', async () => {
    API.get.mockResolvedValue({
      data: { success: false, message: '注册方式列表加载失败' },
    });
    render(<RegisterRewardsPanel />);

    expect(await screen.findByText('注册方式列表加载失败')).toBeInTheDocument();
    const saveButton = screen.getByRole('button', { name: '保存注册奖励' });
    expect(saveButton).toBeDisabled();
    fireEvent.click(saveButton);
    expect(API.put).not.toHaveBeenCalled();
  });
});

describe('积分系统总开关状态', () => {
  it('积分系统未启用时，已开启且积分>0 的开放行显示暂不发放', async () => {
    await renderPanel(makePayload(), { pointsEnabled: false });

    expect(screen.getByText('暂不发放')).toBeInTheDocument();
    expect(screen.getByText('积分系统未启用，暂不发放')).toBeInTheDocument();
    expect(screen.queryByText('已生效')).not.toBeInTheDocument();
    expect(screen.queryByText('注册成功后发放')).not.toBeInTheDocument();
  });

  it('积分系统启用时正常显示已生效', async () => {
    await renderPanel(makePayload(), { pointsEnabled: true });

    expect(screen.getByText('已生效')).toBeInTheDocument();
    expect(screen.getByText('注册成功后发放')).toBeInTheDocument();
    expect(screen.queryByText('暂不发放')).not.toBeInTheDocument();
  });

  it('配置仍在加载时不提前声称已生效', async () => {
    await renderPanel(makePayload(), {
      pointsEnabled: null,
      pointsLoading: true,
    });

    expect(screen.getByText('待确认')).toBeInTheDocument();
    expect(screen.getByText('积分系统状态加载中')).toBeInTheDocument();
    expect(screen.queryByText('已生效')).not.toBeInTheDocument();
  });

  it('配置加载失败时不提前声称已生效', async () => {
    await renderPanel(makePayload(), {
      pointsEnabled: null,
      pointsError: true,
    });

    expect(screen.getByText('待确认')).toBeInTheDocument();
    expect(
      screen.getByText('积分系统状态加载失败，暂无法确认是否发放'),
    ).toBeInTheDocument();
    expect(screen.queryByText('已生效')).not.toBeInTheDocument();
  });

  it('开启但积分为 0 的行仍显示待完善', async () => {
    const payload = makePayload();
    payload.methods[1].rule = {
      enabled: true,
      points: 0,
      expire_days: 30,
    };
    await renderPanel(payload, { pointsEnabled: false });

    expect(screen.getByText('待完善')).toBeInTheDocument();
    expect(screen.getByText('开启时赠送积分需大于 0')).toBeInTheDocument();
  });
});
