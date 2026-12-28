import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';

vi.mock('../../../helpers', async () => {
  const actual = await vi.importActual('../../../helpers');
  return {
    ...actual,
    API: { get: vi.fn() },
    showError: vi.fn(),
    showSuccess: vi.fn(),
    updateAPI: vi.fn(),
    setUserData: vi.fn(),
  };
});

import { API, showError } from '../../../helpers';
import { rememberOAuthRedirect } from '../../../helpers/oauthRedirect';
import { UserContext } from '../../../context/User';
import OAuth2Callback from '../OAuth2Callback';

function LocationProbe() {
  const location = useLocation();
  return (
    <div data-testid='location'>
      {location.pathname}
      {location.search}
    </div>
  );
}

function renderCallback(entry) {
  const dispatch = vi.fn();
  render(
    <UserContext.Provider value={[{}, dispatch]}>
      <MemoryRouter initialEntries={[entry]}>
        <Routes>
          <Route
            path='/oauth/whaihub'
            element={<OAuth2Callback type='whaihub' />}
          />
          <Route path='*' element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>
    </UserContext.Provider>,
  );
  return { dispatch };
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  API.get.mockReset();
  showError.mockReset();
});

describe('OAuth2Callback', () => {
  it('登录成功后回到发起时保存的站内目标', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { id: 7, username: 'tester' } },
    });
    rememberOAuthRedirect('state-login', '/pricing');

    const { dispatch } = renderCallback(
      '/oauth/whaihub?code=code-1&state=state-login',
    );

    expect((await screen.findByTestId('location')).textContent).toBe(
      '/pricing',
    );
    expect(dispatch).toHaveBeenCalledWith({
      type: 'login',
      payload: { id: 7, username: 'tester' },
    });
    expect(JSON.parse(localStorage.getItem('user'))).toEqual({
      id: 7,
      username: 'tester',
    });
    expect(API.get).toHaveBeenCalledWith(
      expect.stringContaining(
        '/api/oauth/whaihub?code=code-1&state=state-login',
      ),
    );
  });

  it('没有回跳目标时保持原来的控制台落点', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { id: 8, username: 'other' } },
    });

    renderCallback('/oauth/whaihub?code=code-2&state=state-default');

    expect((await screen.findByTestId('location')).textContent).toBe(
      '/console/token',
    );
  });

  it('绑定成功仍回个人设置页', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { action: 'bind' } },
    });
    rememberOAuthRedirect('state-bind', '/pricing');

    renderCallback('/oauth/whaihub?code=code-3&state=state-bind');

    expect((await screen.findByTestId('location')).textContent).toBe(
      '/console/personal',
    );
    expect(sessionStorage.length).toBe(0);
  });

  it('业务失败时提示错误并带着原目标回到登录页', async () => {
    API.get.mockResolvedValue({
      data: {
        success: false,
        message: '身份令牌校验失败，请重新登录',
      },
    });
    rememberOAuthRedirect('state-fail', '/pricing');

    renderCallback('/oauth/whaihub?code=code-4&state=state-fail');

    expect((await screen.findByTestId('location')).textContent).toBe(
      '/login?redirect=%2Fpricing',
    );
    expect(showError).toHaveBeenCalledWith('身份令牌校验失败，请重新登录');
    expect(sessionStorage.length).toBe(0);
  });

  it('门户取消授权时提示取消，并保留原目标返回登录页', async () => {
    rememberOAuthRedirect('state-cancel', '/pricing');

    renderCallback('/oauth/whaihub?error=access_denied&state=state-cancel');

    const probe = await screen.findByTestId('location');
    expect(probe.textContent).toBe('/login?redirect=%2Fpricing');
    expect(showError.mock.calls[0][0]).toContain('取消');
    expect(API.get).not.toHaveBeenCalled();
  });
});
