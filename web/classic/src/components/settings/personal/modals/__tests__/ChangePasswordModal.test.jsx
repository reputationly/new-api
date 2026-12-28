import React from 'react';
import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';

import ChangePasswordModal from '../ChangePasswordModal';

const baseProps = {
  t: (key) => key,
  showChangePasswordModal: true,
  setShowChangePasswordModal: vi.fn(),
  inputs: {
    original_password: '',
    set_new_password: '',
    set_new_password_confirmation: '',
  },
  handleInputChange: vi.fn(),
  changePassword: vi.fn(),
  turnstileEnabled: false,
  turnstileSiteKey: '',
  setTurnstileToken: vi.fn(),
};

describe('修改密码弹窗', () => {
  it('未设置本地密码时隐藏原密码输入并显示设置提示', async () => {
    render(<ChangePasswordModal {...baseProps} passwordUnset />);

    expect(await screen.findByText('设置本地密码')).toBeInTheDocument();
    expect(
      screen.getByText(
        '设置后可直接在登录页使用用户名或邮箱加密码登录，不必依赖第三方登录入口。',
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByPlaceholderText('请输入原密码'),
    ).not.toBeInTheDocument();
  });

  it('已设置密码时保留原密码输入', async () => {
    render(<ChangePasswordModal {...baseProps} passwordUnset={false} />);

    expect(await screen.findByText('修改密码')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('请输入原密码')).toBeInTheDocument();
  });
});
