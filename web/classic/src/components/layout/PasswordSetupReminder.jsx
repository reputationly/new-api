import React, { useEffect, useRef, useState } from 'react';
import { Modal, Typography } from '@douyinfe/semi-ui';
import { useLocation, useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import {
  dismissPasswordSetupReminder,
  isPasswordSetupReminderDismissed,
} from '../../helpers/passwordSetupReminder';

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
  // 进过设密深链后，设置页会删掉 tab 参数；本次页面生命周期内不能因此又弹提醒。
  const openedPasswordSetup = useRef(false);
  const shouldRemind =
    passwordUnset &&
    passwordLoginEnabled &&
    !opensPasswordModal &&
    !openedPasswordSetup.current;

  useEffect(() => {
    if (opensPasswordModal) {
      openedPasswordSetup.current = true;
    }
  }, [opensPasswordModal]);

  useEffect(() => {
    if (!shouldRemind) {
      setVisible(false);
      return;
    }
    setVisible(!isPasswordSetupReminderDismissed(userId));
  }, [shouldRemind, userId]);

  const handleLater = () => {
    dismissPasswordSetupReminder(userId);
    setVisible(false);
  };

  const handleOpenPasswordSettings = () => {
    dismissPasswordSetupReminder(userId);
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
      {user?.username && (
        <Typography.Paragraph className='mb-2'>
          {t('你的用户名是 {{username}}。', { username: user.username })}
        </Typography.Paragraph>
      )}
      <Typography.Paragraph>
        {t(
          '当前账号还没有设置本地密码。设置后，你可以直接在登录页使用用户名或邮箱加密码登录，不必依赖第三方登录入口。',
        )}
      </Typography.Paragraph>
    </Modal>
  );
};

export default PasswordSetupReminder;
