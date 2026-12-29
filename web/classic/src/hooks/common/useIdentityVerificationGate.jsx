import { useCallback, useContext } from 'react';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';

import { API, updateAPI } from '../../helpers';
import { withLoginRedirect } from '../../helpers/authRedirect';
import { UserContext } from '../../context/User';
import { useSecureVerification } from './useSecureVerification';

/**
 * 复用身份验证弹窗流程，并在 OAuth-only 账号需要重新登录时回到当前页面。
 */
export const useIdentityVerificationGate = () => {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [, userDispatch] = useContext(UserContext);
  const {
    isModalVisible,
    verificationMethods,
    verificationState,
    startIdentityVerification,
    executeVerification,
    cancelVerification,
    setVerificationCode,
    switchVerificationMethod,
  } = useSecureVerification();

  const verifyIdentity = useCallback(
    (action, options = {}) =>
      startIdentityVerification(action, {
        title: t('身份确认'),
        description: t('为了保护账户安全，请先验证您的身份。'),
        ...options,
      }),
    [startIdentityVerification, t],
  );

  const handleRelogin = useCallback(async () => {
    try {
      await API.get('/api/user/logout', { skipErrorHandler: true });
    } catch {
      // 继续本地登出，确保用户可以重新登录。
    }
    userDispatch({ type: 'logout' });
    localStorage.removeItem('user');
    updateAPI();
    navigate(
      withLoginRedirect(
        '/login',
        `${window.location.pathname}${window.location.search}`,
      ),
    );
  }, [navigate, userDispatch]);

  return {
    verifyIdentity,
    cancelVerification,
    modalProps: {
      visible: isModalVisible,
      verificationMethods,
      verificationState,
      onVerify: executeVerification,
      onCancel: cancelVerification,
      onCodeChange: setVerificationCode,
      onMethodSwitch: switchVerificationMethod,
      onRelogin: handleRelogin,
      title: verificationState.title,
      description: verificationState.description,
    },
  };
};
