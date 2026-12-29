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

import React, { useContext, useEffect, useRef } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import {
  API,
  showError,
  showSuccess,
  rememberOAuthError,
  takeOAuthRedirect,
  updateAPI,
  setUserData,
} from '../../helpers';
import {
  LOGIN_REDIRECT_PARAM,
  isMobileAppPath,
} from '../../helpers/authRedirect';
import { UserContext } from '../../context/User';
import Loading from '../common/ui/Loading';

const OAuth2Callback = (props) => {
  const { t } = useTranslation();
  const [searchParams] = useSearchParams();
  const [, userDispatch] = useContext(UserContext);
  const navigate = useNavigate();

  // 防止 React 18 Strict Mode 下重复执行
  const hasExecuted = useRef(false);

  // 最大重试次数
  const MAX_RETRIES = 3;

  const failOAuth = (message, state) => {
    const redirectTarget = takeOAuthRedirect(state);
    if (isMobileAppPath(redirectTarget)) {
      // 手机端从 /m/login 发起，回调却由桌面端 /oauth/:provider 处理；失败时
      // 必须整页回到手机端登录页，不能留在桌面端 SPA 里。整页跳转会带走当前页的
      // 提示，原因交给手机端登录页显示。
      rememberOAuthError(message);
      window.location.replace(
        `/m/login?${LOGIN_REDIRECT_PARAM}=${encodeURIComponent(redirectTarget)}`,
      );
      return;
    }
    showError(message);
    if (localStorage.getItem('user')) {
      navigate('/console/personal', { replace: true });
    } else if (redirectTarget) {
      navigate(
        `/login?${LOGIN_REDIRECT_PARAM}=${encodeURIComponent(redirectTarget)}`,
        { replace: true },
      );
    } else {
      navigate('/login', { replace: true });
    }
  };

  const sendCode = async (code, state, retry = 0) => {
    try {
      const { data: resData } = await API.get(
        `/api/oauth/${props.type}?code=${code}&state=${state}`,
        { skipErrorHandler: true },
      );

      const { success, message, data } = resData;

      if (!success) {
        // 业务错误不重试，直接显示错误
        failOAuth(message || t('授权失败'), state);
        return;
      }

      if (data?.action === 'bind') {
        const redirectTarget = takeOAuthRedirect(state);
        showSuccess(t('绑定成功！'));
        if (isMobileAppPath(redirectTarget)) {
          window.location.replace(redirectTarget);
          return;
        }
        navigate('/console/personal', { replace: true });
      } else {
        const redirectTarget = takeOAuthRedirect(state);
        userDispatch({ type: 'login', payload: data });
        localStorage.setItem('user', JSON.stringify(data));
        setUserData(data);
        updateAPI();
        showSuccess(t('登录成功！'));
        if (isMobileAppPath(redirectTarget)) {
          // 桌面端回调页与手机端是两个 SPA，不能用 react-router 的 navigate。
          window.location.replace(redirectTarget);
          return;
        }
        navigate(redirectTarget || '/console/token', { replace: true });
      }
    } catch (error) {
      const status = error?.response?.status;
      const isClientError =
        typeof status === 'number' && status >= 400 && status < 500;

      // 网络错误等可重试
      if (!isClientError && retry < MAX_RETRIES) {
        // 递增的退避等待
        await new Promise((resolve) => setTimeout(resolve, (retry + 1) * 2000));
        return sendCode(code, state, retry + 1);
      }

      // 重试次数耗尽，提示错误并返回设置页面
      failOAuth(
        error?.response?.data?.message || error?.message || t('授权失败'),
        state,
      );
    }
  };

  useEffect(() => {
    // 防止 React 18 Strict Mode 下重复执行
    if (hasExecuted.current) {
      return;
    }
    hasExecuted.current = true;

    const state = searchParams.get('state');
    const code = searchParams.get('code');
    const error = searchParams.get('error');

    if (error) {
      failOAuth(
        error === 'access_denied'
          ? t('已取消授权')
          : searchParams.get('error_description') || t('授权失败'),
        state,
      );
      return;
    }

    // 参数缺失直接返回
    if (!code) {
      failOAuth(t('未获取到授权码'), state);
      return;
    }

    sendCode(code, state);
  }, []);

  return <Loading />;
};

export default OAuth2Callback;
