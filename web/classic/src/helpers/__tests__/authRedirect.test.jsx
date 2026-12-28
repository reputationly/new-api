import React from 'react';
import { beforeEach, describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';

import { AuthRedirect } from '../auth';
import { safeRedirectTarget } from '../authRedirect';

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
    'pricing',
    '',
    null,
  ])('拒绝站外地址、控制字符或非路径值: %s', (target) => {
    expect(safeRedirectTarget(target, origin)).toBe('');
  });
});
