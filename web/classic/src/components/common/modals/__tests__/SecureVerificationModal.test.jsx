import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import SecureVerificationModal from '../SecureVerificationModal';

const baseProps = {
  visible: true,
  verificationMethods: {
    has2FA: false,
    hasPasskey: false,
    passkeySupported: false,
    hasPassword: false,
    needsRelogin: false,
  },
  verificationState: {
    method: 'password',
    loading: false,
    code: '',
  },
  onVerify: vi.fn(),
  onCancel: vi.fn(),
  onCodeChange: vi.fn(),
  onMethodSwitch: vi.fn(),
  onRelogin: vi.fn(),
};

describe('SecureVerificationModal', () => {
  it('渲染密码验证页并提交密码', () => {
    const onVerify = vi.fn();
    render(
      <SecureVerificationModal
        {...baseProps}
        verificationMethods={{
          ...baseProps.verificationMethods,
          hasPassword: true,
        }}
        verificationState={{
          ...baseProps.verificationState,
          code: 'secret',
        }}
        onVerify={onVerify}
      />,
    );

    const input = screen.getByPlaceholderText('请输入登录密码');
    expect(input).toHaveAttribute('type', 'password');
    expect(input).toHaveAttribute('autocomplete', 'current-password');

    fireEvent.click(screen.getByRole('button', { name: '验证' }));
    expect(onVerify).toHaveBeenCalledWith('password', 'secret');

    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onVerify).toHaveBeenCalledTimes(2);
  });

  it('设备不支持 Passkey 时说明需要支持 Passkey 的设备', () => {
    render(
      <SecureVerificationModal
        {...baseProps}
        verificationMethods={{
          ...baseProps.verificationMethods,
          hasPasskey: true,
          passkeySupported: false,
        }}
        verificationState={{
          ...baseProps.verificationState,
          method: 'passkey',
        }}
      />,
    );

    expect(
      screen.getByText(
        '当前设备或浏览器不支持 Passkey，请使用支持 Passkey 的设备完成验证',
      ),
    ).toBeInTheDocument();
  });

  it('重新登录按钮调用 onRelogin', () => {
    const onRelogin = vi.fn();
    render(
      <SecureVerificationModal
        {...baseProps}
        verificationMethods={{
          ...baseProps.verificationMethods,
          needsRelogin: true,
        }}
        verificationState={{
          ...baseProps.verificationState,
          method: 'relogin',
        }}
        onRelogin={onRelogin}
      />,
    );

    expect(
      screen.getByText(
        '当前账号没有登录密码、两步验证或 Passkey，请重新登录后 5 分钟内再操作',
      ),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '重新登录' }));
    expect(onRelogin).toHaveBeenCalledTimes(1);
  });
});
