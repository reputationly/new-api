import React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';

vi.mock('../../../helpers', async () => {
  const actual = await vi.importActual('../../../helpers');
  return {
    ...actual,
    onCustomOAuthClicked: vi.fn(),
  };
});

import { onCustomOAuthClicked } from '../../../helpers';
import { StatusContext } from '../../../context/Status';
import { UserContext } from '../../../context/User';
import RegisterForm from '../RegisterForm';

const provider = {
  id: 1,
  name: 'Test OIDC',
  slug: 'test-oidc',
  icon: '',
  client_id: 'test-client',
  authorization_endpoint: 'https://idp.example/authorize',
  scopes: 'openid profile email',
  oidc: true,
};

afterEach(() => {
  window.history.replaceState({}, '', '/');
});

describe('注册页自定义 OAuth', () => {
  it('把 redirect 目标传给自定义 OAuth 发起逻辑', () => {
    window.history.replaceState({}, '', '/register?redirect=%2Fpricing');

    render(
      <MemoryRouter initialEntries={['/register?redirect=%2Fpricing']}>
        <UserContext.Provider value={[{}, vi.fn()]}>
          <StatusContext.Provider
            value={[
              { status: { custom_oauth_providers: [provider] } },
              vi.fn(),
            ]}
          >
            <RegisterForm />
          </StatusContext.Provider>
        </UserContext.Provider>
      </MemoryRouter>,
    );

    fireEvent.click(screen.getByText('使用 Test OIDC 继续'));

    expect(onCustomOAuthClicked).toHaveBeenCalledWith(provider, {
      shouldLogout: true,
      redirectTarget: '/pricing',
    });
    expect(screen.getByRole('link', { name: '登录' })).toHaveAttribute(
      'href',
      '/login?redirect=%2Fpricing',
    );
  });
});
