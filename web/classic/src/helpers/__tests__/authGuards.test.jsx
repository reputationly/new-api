import React from 'react';
import { beforeEach, describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';

import { AdminRoute, PrivateRoute, RootRoute } from '../auth';

function LocationProbe() {
  const location = useLocation();
  return (
    <div data-testid='location'>
      {location.pathname}
      {location.search}
    </div>
  );
}

beforeEach(() => {
  localStorage.clear();
});

describe('未登录访问受保护页面', () => {
  it.each([
    ['PrivateRoute', PrivateRoute],
    ['AdminRoute', AdminRoute],
    ['RootRoute', RootRoute],
  ])('%s 会把来源路径带到登录页', async (_name, Guard) => {
    render(
      <MemoryRouter initialEntries={['/console/topup?plan=pro']}>
        <Routes>
          <Route
            path='/console/topup'
            element={
              <Guard>
                <div>PROTECTED</div>
              </Guard>
            }
          />
          <Route path='/login' element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>,
    );

    expect(screen.queryByText('PROTECTED')).not.toBeInTheDocument();
    expect((await screen.findByTestId('location')).textContent).toBe(
      '/login?redirect=%2Fconsole%2Ftopup%3Fplan%3Dpro',
    );
  });
});
