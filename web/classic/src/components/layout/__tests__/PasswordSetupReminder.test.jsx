import React from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';

import PasswordSetupReminder from '../PasswordSetupReminder';

function LocationProbe() {
  const location = useLocation();
  return (
    <div data-testid='location'>
      {location.pathname}
      {location.search}
    </div>
  );
}

const renderReminder = (
  user,
  entry = '/console/token',
  passwordLoginEnabled = true,
) =>
  render(
    <MemoryRouter initialEntries={[entry]}>
      <PasswordSetupReminder
        user={user}
        passwordLoginEnabled={passwordLoginEnabled}
      />
      <Routes>
        <Route path='*' element={<LocationProbe />} />
      </Routes>
    </MemoryRouter>,
  );

const oauthUser = {
  id: 7,
  has_password: false,
  parent_user_id: 0,
};

afterEach(() => {
  sessionStorage.clear();
});

describe('本地密码提醒', () => {
  it('未设置密码时提示，并可跳到设置密码弹窗', async () => {
    renderReminder(oauthUser);

    expect(
      await screen.findByText(/当前账号还没有设置本地密码/),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByText('去设置密码'));

    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toBe(
        '/console/personal?tab=password',
      ),
    );
    expect(sessionStorage.getItem('password-setup-reminder-dismissed:7')).toBe(
      '1',
    );
  });

  it('同一浏览器会话选择稍后后不再弹出', async () => {
    const first = renderReminder(oauthUser);

    expect(
      await screen.findByText(/当前账号还没有设置本地密码/),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByText('稍后'));

    first.unmount();
    renderReminder(oauthUser);

    await waitFor(() => {
      expect(
        screen.queryByText(/当前账号还没有设置本地密码/),
      ).not.toBeInTheDocument();
    });
  });

  it('登录后落在非控制台页面也会提醒', async () => {
    renderReminder(oauthUser, '/pricing');

    expect(
      await screen.findByText(/当前账号还没有设置本地密码/),
    ).toBeInTheDocument();
  });

  it.each([
    ['已设置密码', { ...oauthUser, has_password: true }, '/console/token'],
    ['企业子账户', { ...oauthUser, parent_user_id: 3 }, '/console/token'],
    ['正在打开密码设置页', oauthUser, '/console/personal?tab=password'],
  ])('%s不提示', async (_name, user, entry) => {
    renderReminder(user, entry);

    await waitFor(() => {
      expect(
        screen.queryByText(/当前账号还没有设置本地密码/),
      ).not.toBeInTheDocument();
    });
  });

  it('后台关闭密码登录时不提示设置密码', async () => {
    renderReminder(oauthUser, '/console/token', false);

    await waitFor(() => {
      expect(
        screen.queryByText(/当前账号还没有设置本地密码/),
      ).not.toBeInTheDocument();
    });
  });
});
