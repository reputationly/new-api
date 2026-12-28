import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';

vi.mock('../../../../../helpers', async () => {
  const actual = await vi.importActual('../../../../../helpers');
  return {
    ...actual,
    API: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
    showError: vi.fn(),
    showSuccess: vi.fn(),
  };
});

import { API } from '../../../../../helpers';
import AccountManagement from '../AccountManagement';

const status = {
  password_login_enabled: true,
  github_oauth: false,
  discord_oauth: false,
  linuxdo_oauth: false,
  telegram_oauth: false,
  wechat_login: false,
  oidc_enabled: false,
  custom_oauth_providers: [],
};

const baseProps = {
  t: (key) => key,
  userState: {
    user: {
      has_password: false,
      parent_user_id: 0,
      email: '',
      github_id: '',
      discord_id: '',
      linux_do_id: '',
      oidc_id: '',
      telegram_id: '',
      wechat_id: '',
    },
  },
  status,
  systemToken: '',
  setShowEmailBindModal: vi.fn(),
  setShowWeChatBindModal: vi.fn(),
  generateAccessToken: vi.fn(),
  handleSystemTokenClick: vi.fn(),
  setShowChangePasswordModal: vi.fn(),
  setShowAccountDeleteModal: vi.fn(),
  passkeyStatus: { enabled: false },
  passkeySupported: false,
  passkeyRegisterLoading: false,
  passkeyDeleteLoading: false,
  onPasskeyRegister: vi.fn(),
  onPasskeyDelete: vi.fn(),
};

beforeEach(() => {
  vi.clearAllMocks();
  API.get.mockImplementation((url) => {
    if (url === '/api/user/oauth/bindings') {
      return Promise.resolve({ data: { success: true, data: [] } });
    }
    if (url === '/api/user/2fa/status') {
      return Promise.resolve({
        data: {
          success: true,
          data: { enabled: false, locked: false, backup_codes_remaining: 0 },
        },
      });
    }
    return Promise.resolve({ data: { success: true, data: {} } });
  });
});

describe('账号管理密码提示', () => {
  it('未设密码且开启密码登录时提示设置密码', async () => {
    render(<AccountManagement {...baseProps} />);

    fireEvent.click(screen.getByText('安全设置'));

    expect(
      await screen.findByText(
        '尚未设置本地密码，设置后可直接使用用户名或邮箱登录',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('设置密码')).toBeInTheDocument();
  });

  it('关闭密码登录后不再引导设置密码', async () => {
    const { rerender } = render(<AccountManagement {...baseProps} />);
    fireEvent.click(screen.getByText('安全设置'));
    await screen.findByText(
      '尚未设置本地密码，设置后可直接使用用户名或邮箱登录',
    );

    rerender(
      <AccountManagement
        {...baseProps}
        status={{ ...status, password_login_enabled: false }}
      />,
    );

    expect(
      screen.queryByText('尚未设置本地密码，设置后可直接使用用户名或邮箱登录'),
    ).not.toBeInTheDocument();
    expect(
      screen.getByText('定期更改密码可以提高账户安全性'),
    ).toBeInTheDocument();
    expect(screen.getByText('修改密码')).toBeInTheDocument();
  });
});
