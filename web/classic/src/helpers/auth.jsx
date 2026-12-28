/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import React from 'react';
import { Navigate, useLocation } from 'react-router-dom';
import { LOGIN_REDIRECT_PARAM, safeRedirectTarget } from './authRedirect';

export function authHeader() {
  // return authorization header with jwt token
  let user = JSON.parse(localStorage.getItem('user'));

  if (user && user.token) {
    return { Authorization: 'Bearer ' + user.token };
  } else {
    return {};
  }
}

export const AuthRedirect = ({ children }) => {
  const user = localStorage.getItem('user');
  const location = useLocation();

  if (user) {
    const redirectTarget = safeRedirectTarget(
      new URLSearchParams(location.search).get(LOGIN_REDIRECT_PARAM),
    );
    const targetPath = redirectTarget.split(/[?#]/, 1)[0];
    // 目标是当前登录页本身时回默认页，避免已登录用户被 redirect 自己转成死循环。
    const target =
      redirectTarget && targetPath !== location.pathname
        ? redirectTarget
        : '/console';
    return <Navigate to={target} replace />;
  }

  return children;
};

const loginLocationFor = (location) => {
  const from = `${location.pathname}${location.search}`;
  if (!from || from === '/') return '/login';
  const params = new URLSearchParams();
  params.set(LOGIN_REDIRECT_PARAM, from);
  return `/login?${params.toString()}`;
};

function PrivateRoute({ children }) {
  const location = useLocation();
  if (!localStorage.getItem('user')) {
    return <Navigate to={loginLocationFor(location)} replace />;
  }
  return children;
}

export function AdminRoute({ children }) {
  const location = useLocation();
  const raw = localStorage.getItem('user');
  if (!raw) {
    return <Navigate to={loginLocationFor(location)} replace />;
  }
  try {
    const user = JSON.parse(raw);
    if (user && typeof user.role === 'number' && user.role >= 10) {
      return children;
    }
  } catch (e) {
    // ignore
  }
  return <Navigate to='/forbidden' replace />;
}

// 仅超管（role>=100）可进。用于读写 /api/option/（后端 RootAuth）的页面，
// 避免普通管理员直连 URL 后落到请求全 401 的坏页。
export function RootRoute({ children }) {
  const location = useLocation();
  const raw = localStorage.getItem('user');
  if (!raw) {
    return <Navigate to={loginLocationFor(location)} replace />;
  }
  try {
    const user = JSON.parse(raw);
    if (user && typeof user.role === 'number' && user.role >= 100) {
      return children;
    }
  } catch (e) {
    // ignore
  }
  return <Navigate to='/forbidden' replace />;
}

export { PrivateRoute };
