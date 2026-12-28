import React, { useEffect, useState } from 'react';
import { Modal, Typography } from '@douyinfe/semi-ui';
import { useLocation, useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';

const PasswordSetupReminder = ({ user, passwordLoginEnabled = false }) => {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const location = useLocation();
  const [visible, setVisible] = useState(false);

  const userId = user?.id;
  const passwordUnset =
    Boolean(userId) &&
    user?.has_password === false &&
    (user?.parent_user_id || 0) === 0;
  const opensPasswordModal =
    new URLSearchParams(location.search).get('tab') === 'password';
  const shouldRemind =
    passwordUnset && passwordLoginEnabled && !opensPasswordModal;
  const dismissedKey = userId
    ? `password-setup-reminder-dismissed:${userId}`
    : '';

  useEffect(() => {
    if (!shouldRemind) {
      setVisible(false);
      return;
    }
    let dismissed = false;
    try {
      dismissed = window.sessionStorage.getItem(dismissedKey) === '1';
    } catch (_) {
      // 存储不可用时仍然提示，不能因为无痕模式吞掉重要提醒。
    }
    setVisible(!dismissed);
  }, [dismissedKey, shouldRemind]);

  const dismissForSession = () => {
    try {
      window.sessionStorage.setItem(dismissedKey, '1');
    } catch (_) {
      // 忽略隐私模式下的存储异常。
    }
  };

  const handleLater = () => {
    dismissForSession();
    setVisible(false);
  };

  const handleOpenPasswordSettings = () => {
    dismissForSession();
    setVisible(false);
    navigate('/console/personal?tab=password');
  };

  return (
    <Modal
      visible={visible}
      title={t('设置本地密码')}
      okText={t('去设置密码')}
      cancelText={t('稍后')}
      onOk={handleOpenPasswordSettings}
      onCancel={handleLater}
      maskClosable={false}
      width={480}
      centered
    >
      <Typography.Paragraph>
        {t(
          '当前账号还没有设置本地密码。设置后，你可以直接在登录页使用用户名或邮箱加密码登录，不必依赖第三方登录入口。',
        )}
      </Typography.Paragraph>
    </Modal>
  );
};

export default PasswordSetupReminder;
