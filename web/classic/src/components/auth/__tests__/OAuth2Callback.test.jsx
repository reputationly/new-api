import React from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import {
  MemoryRouter,
  Route,
  Routes,
  useLocation,
  useNavigationType,
} from 'react-router-dom';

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
import {
  rememberOAuthRedirect,
  takeOAuthError,
} from '../../../helpers/oauthRedirect';
import { UserContext } from '../../../context/User';
import OAuth2Callback from '../OAuth2Callback';

function LocationProbe() {
  const location = useLocation();
  const navigationType = useNavigationType();
  return (
    <div data-testid='location' data-navigation-type={navigationType}>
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
      { skipErrorHandler: true },
    );
    expect(screen.getByTestId('location')).toHaveAttribute(
      'data-navigation-type',
      'REPLACE',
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
    expect(screen.getByTestId('location')).toHaveAttribute(
      'data-navigation-type',
      'REPLACE',
    );
    expect(showError).toHaveBeenCalledWith('身份令牌校验失败，请重新登录');
    expect(sessionStorage.length).toBe(0);
  });

  it('HTTP 4xx 不重试，只提示一次并使用后端错误文案', async () => {
    API.get.mockRejectedValue(
      Object.assign(new Error('Request failed with status code 403'), {
        response: {
          status: 403,
          data: { message: 'state 参数为空或不匹配' },
        },
      }),
    );
    rememberOAuthRedirect('state-4xx', '/pricing');

    renderCallback('/oauth/whaihub?code=code-4xx&state=state-4xx');

    const probe = await screen.findByTestId('location');
    expect(probe.textContent).toBe('/login?redirect=%2Fpricing');
    expect(probe).toHaveAttribute('data-navigation-type', 'REPLACE');
    expect(API.get).toHaveBeenCalledTimes(1);
    expect(API.get).toHaveBeenCalledWith(
      expect.stringContaining(
        '/api/oauth/whaihub?code=code-4xx&state=state-4xx',
      ),
      { skipErrorHandler: true },
    );
    expect(showError).toHaveBeenCalledTimes(1);
    expect(showError).toHaveBeenCalledWith('state 参数为空或不匹配');
    expect(sessionStorage.length).toBe(0);
  });

  it('门户取消授权时提示取消，并保留原目标返回登录页', async () => {
    rememberOAuthRedirect('state-cancel', '/pricing');

    renderCallback('/oauth/whaihub?error=access_denied&state=state-cancel');

    const probe = await screen.findByTestId('location');
    expect(probe.textContent).toBe('/login?redirect=%2Fpricing');
    expect(probe).toHaveAttribute('data-navigation-type', 'REPLACE');
    expect(showError.mock.calls[0][0]).toContain('取消');
    expect(API.get).not.toHaveBeenCalled();
  });
});

describe('OAuth2Callback 手机端', () => {
  const replace = vi.fn();

  beforeEach(() => {
    replace.mockReset();
    vi.stubGlobal('location', { origin: 'http://localhost:3000', replace });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('登录成功后整页跳到手机端目标', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { id: 9, username: 'mobile' } },
    });
    rememberOAuthRedirect('state-m', '/m/models');

    renderCallback('/oauth/whaihub?code=c&state=state-m');

    await waitFor(() => expect(replace).toHaveBeenCalledWith('/m/models'));
    expect(takeOAuthError()).toBe('');
  });

  it.each([
    ['取消授权', '?error=access_denied&state=state-m', '已取消授权'],
    ['业务失败', '?code=c&state=state-m', '管理员关闭了新用户注册'],
  ])('%s时回手机端登录页，并把原因留给登录页显示', async (_, query, reason) => {
    API.get.mockResolvedValue({ data: { success: false, message: reason } });
    rememberOAuthRedirect('state-m', '/m/models');

    renderCallback(`/oauth/whaihub${query}`);

    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith('/m/login?redirect=%2Fm%2Fmodels'),
    );
    expect(takeOAuthError()).toBe(reason);
    expect(takeOAuthError()).toBe('');
    expect(showError).not.toHaveBeenCalled();
  });
});
