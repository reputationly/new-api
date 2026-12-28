import React from 'react';
import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';

import { StatusContext } from '../../../context/Status';
import { UserContext } from '../../../context/User';
import LoginForm from '../LoginForm';

describe('登录页注册链接', () => {
  it('保留 redirect 目标', () => {
    render(
      <MemoryRouter initialEntries={['/login?redirect=%2Fpricing']}>
        <UserContext.Provider value={[{}, vi.fn()]}>
          <StatusContext.Provider value={[{ status: {} }, vi.fn()]}>
            <LoginForm />
          </StatusContext.Provider>
        </UserContext.Provider>
      </MemoryRouter>,
    );

    const links = screen.getAllByRole('link', { name: '注册' });
    expect(links.length).toBeGreaterThan(0);
    for (const link of links) {
      expect(link).toHaveAttribute('href', '/register?redirect=%2Fpricing');
    }
  });
});
