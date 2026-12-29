import React from 'react';
import { beforeEach, describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';

import { AuthRedirect } from '../auth';
import {
  buildMobileOAuthRedirectTarget,
  isMobileAppPath,
  safeRedirectTarget,
  withLoginRedirect,
} from '../authRedirect';

function LocationProbe() {
  const location = useLocation();
  return <div data-testid='location'>{location.pathname}</div>;
}

function renderLogin(entry, loggedIn = true) {
  if (loggedIn) {
    localStorage.setItem('user', JSON.stringify({ id: 1 }));
  } else {
    localStorage.removeItem('user');
  }

  render(
    <MemoryRouter initialEntries={[entry]}>
      <Routes>
        <Route
          path='/login'
          element={
            <AuthRedirect>
              <div>LOGIN_FORM</div>
            </AuthRedirect>
          }
        />
        <Route path='*' element={<LocationProbe />} />
      </Routes>
    </MemoryRouter>,
  );
}

beforeEach(() => {
  localStorage.clear();
});

describe('已登录用户访问登录页', () => {
  it('有安全的 redirect 时回到原目标页', async () => {
    renderLogin('/login?redirect=%2Fpricing');

    expect((await screen.findByTestId('location')).textContent).toBe(
      '/pricing',
    );
  });

  it('没有 redirect 时保持回控制台', async () => {
    renderLogin('/login');

    expect((await screen.findByTestId('location')).textContent).toBe(
      '/console',
    );
  });

  it.each([
    'https%3A%2F%2Fevil.example',
    '%2F%2Fevil.example',
    '%2F%09%2Fevil.example',
    '%2F%0A%2Fevil.example',
    '%2F%5Cevil.example',
    '%2Flogin',
  ])('拒绝站外地址或自跳转: %s', async (redirect) => {
    renderLogin(`/login?redirect=${redirect}`);

    expect((await screen.findByTestId('location')).textContent).toBe(
      '/console',
    );
  });

  it.each(['/.//evil.example', '/x/..//evil.example', '/%2e//evil.example'])(
    '拒绝规范化后指向站外的 redirect: %s',
    async (target) => {
      renderLogin(`/login?redirect=${encodeURIComponent(target)}`);

      expect((await screen.findByTestId('location')).textContent).toBe(
        '/console',
      );
    },
  );

  it('未登录时仍然展示登录表单', () => {
    renderLogin('/login?redirect=%2Fpricing', false);

    expect(screen.getByText('LOGIN_FORM')).toBeInTheDocument();
  });
});

describe('safeRedirectTarget', () => {
  const origin = 'https://maas.ovaijisuan.com';

  it('保留规范化的站内路径、查询串和锚点', () => {
    expect(safeRedirectTarget('/pricing', origin)).toBe('/pricing');
    expect(safeRedirectTarget('/console/topup?plan=pro#amount', origin)).toBe(
      '/console/topup?plan=pro#amount',
    );
  });

  it.each([
    'https://evil.example',
    '//evil.example',
    '/\\evil.example',
    '/\t/evil.example',
    '/\n/evil.example',
    '/.//evil.example',
    '/x/..//evil.example',
    '/%2e//evil.example',
    'pricing',
    '',
    null,
  ])('拒绝站外地址、控制字符或非路径值: %s', (target) => {
    expect(safeRedirectTarget(target, origin)).toBe('');
  });
});

describe('withLoginRedirect', () => {
  it('只附加安全的回跳目标', () => {
    expect(withLoginRedirect('/register', '/pricing')).toBe(
      '/register?redirect=%2Fpricing',
    );
    expect(withLoginRedirect('/login?expired=true', '/pricing')).toBe(
      '/login?expired=true&redirect=%2Fpricing',
    );
  });

  it.each(['https://evil.example', '//evil.example', '/.//evil.example'])(
    '不安全的目标不会附加: %s',
    (target) => {
      expect(withLoginRedirect('/login', target)).toBe('/login');
    },
  );
});

describe('手机端 OAuth 回跳目标', () => {
  it('AuthRoute 带入的手机端路由补上 basename 并保留查询串', () => {
    expect(
      buildMobileOAuthRedirectTarget({
        from: { pathname: '/models', search: '?tab=chat', hash: '#top' },
        basename: '/m',
      }),
    ).toBe('/m/models?tab=chat#top');
  });

  it('已经是 /m 的目标原样保留', () => {
    expect(
      buildMobileOAuthRedirectTarget({
        redirectTarget: '/m/models?x=1',
        basename: '/m',
      }),
    ).toBe('/m/models?x=1');
    expect(
      buildMobileOAuthRedirectTarget({
        redirectTarget: '/m',
        basename: '/m',
      }),
    ).toBe('/m/');
  });

  it('桌面端入口映射到手机端对应页', () => {
    expect(
      buildMobileOAuthRedirectTarget({
        redirectTarget: '/pricing?group=default#top',
        basename: '/m',
      }),
    ).toBe('/m/models?group=default#top');
    expect(
      buildMobileOAuthRedirectTarget({
        redirectTarget: '/console',
        basename: '/m',
      }),
    ).toBe('/m/');
  });

  it.each(['', '/unknown', 'https://evil.example', '//evil.example'])(
    '没有可用目标时回到手机端首页: %s',
    (redirectTarget) => {
      expect(
        buildMobileOAuthRedirectTarget({
          redirectTarget,
          basename: '/m',
        }),
      ).toBe('/m/');
    },
  );
});

describe('isMobileAppPath', () => {
  it.each(['/m', '/m/', '/m/models', '/m/models?x=1'])(
    '识别手机端路径: %s',
    (target) => {
      expect(isMobileAppPath(target)).toBe(true);
    },
  );

  it.each([
    '/models',
    '/mystuff',
    '/pricing',
    'https://evil.example/m/',
    '',
    null,
  ])('不把非手机端路径误判为手机端: %s', (target) => {
    expect(isMobileAppPath(target)).toBe(false);
  });
});
