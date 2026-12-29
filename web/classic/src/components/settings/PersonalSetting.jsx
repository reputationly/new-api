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

import React, {
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import {
  API,
  copy,
  showError,
  showInfo,
  showSuccess,
  setStatusData,
  prepareCredentialCreationOptions,
  buildRegistrationResult,
  isPasskeySupported,
  setUserData,
  updateAPI,
} from '../../helpers';
import { UserContext } from '../../context/User';
import { Modal } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { getQuotaPerYuan, getUsdExchangeRate } from '../../helpers/quota';

// 导入子组件
import UserInfoHeader from './personal/components/UserInfoHeader';
import AccountManagement from './personal/cards/AccountManagement';
import NotificationSettings from './personal/cards/NotificationSettings';
import CheckinCalendar from './personal/cards/CheckinCalendar';
import KYCSetting from './personal/cards/KYCSetting';
import EnterpriseSetting from './personal/cards/EnterpriseSetting';
import EmailBindModal from './personal/modals/EmailBindModal';
import WeChatBindModal from './personal/modals/WeChatBindModal';
import AccountDeleteModal from './personal/modals/AccountDeleteModal';
import ChangePasswordModal from './personal/modals/ChangePasswordModal';
import SecureVerificationModal from '../common/modals/SecureVerificationModal';
import { useSecureVerification } from '../../hooks/common/useSecureVerification';
import { withLoginRedirect } from '../../helpers/authRedirect';

const PersonalSetting = () => {
  const [userState, userDispatch] = useContext(UserContext);
  let navigate = useNavigate();
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const kycCardRef = useRef(null);
  const [kycHighlight, setKycHighlight] = useState(false);

  const [inputs, setInputs] = useState({
    wechat_verification_code: '',
    email_verification_code: '',
    email: '',
    self_account_deletion_confirmation: '',
    original_password: '',
    set_new_password: '',
    set_new_password_confirmation: '',
  });
  const [status, setStatus] = useState({});
  const passwordLoginEnabled = status?.password_login_enabled === true;
  const [showChangePasswordModal, setShowChangePasswordModal] = useState(false);
  const [showWeChatBindModal, setShowWeChatBindModal] = useState(false);
  const [showEmailBindModal, setShowEmailBindModal] = useState(false);
  const [showAccountDeleteModal, setShowAccountDeleteModal] = useState(false);
  const [turnstileEnabled, setTurnstileEnabled] = useState(false);
  const [turnstileSiteKey, setTurnstileSiteKey] = useState('');
  const [turnstileToken, setTurnstileToken] = useState('');
  const [loading, setLoading] = useState(false);
  const [disableButton, setDisableButton] = useState(false);
  const [countdown, setCountdown] = useState(30);
  const [systemToken, setSystemToken] = useState('');
  const [passkeyStatus, setPasskeyStatus] = useState({ enabled: false });
  const [passkeyRegisterLoading, setPasskeyRegisterLoading] = useState(false);
  const [passkeyDeleteLoading, setPasskeyDeleteLoading] = useState(false);
  const [passkeySupported, setPasskeySupported] = useState(false);
  const [
    passkeyRequiredVerificationMethod,
    setPasskeyRequiredVerificationMethod,
  ] = useState(null);
  const [notificationSettings, setNotificationSettings] = useState({
    warningType: 'email',
    warningThreshold: 100000,
    webhookUrl: '',
    webhookSecret: '',
    notificationEmail: '',
    barkUrl: '',
    gotifyUrl: '',
    gotifyToken: '',
    gotifyPriority: 5,
    upstreamModelUpdateNotifyEnabled: false,
    quotaRemindEnabled: false,
  });

  // 企业子账户：消费走主账户令牌，不是计费主体（额度提醒也按主账户算）。
  const isSubAccount = (userState?.user?.parent_user_id || 0) > 0;
  const passwordUnset =
    userState?.user?.has_password === false && !isSubAccount;

  const {
    isModalVisible: isPasskeyVerificationModalVisible,
    verificationMethods: passkeyVerificationMethods,
    verificationState: passkeyVerificationState,
    startVerification: startPasskeyVerification,
    startIdentityVerification,
    executeVerification: executePasskeyVerification,
    cancelVerification: cancelPasskeyVerification,
    setVerificationCode: setPasskeyVerificationCode,
    switchVerificationMethod: switchPasskeyVerificationMethod,
    checkVerificationMethods: checkPasskeyVerificationMethods,
  } = useSecureVerification({
    onSuccess: () => {
      setPasskeyRequiredVerificationMethod(null);
    },
  });

  const visiblePasskeyVerificationMethods = passkeyRequiredVerificationMethod
    ? {
        ...passkeyVerificationMethods,
        has2FA:
          passkeyRequiredVerificationMethod === '2fa' &&
          passkeyVerificationMethods.has2FA,
        hasPasskey:
          passkeyRequiredVerificationMethod === 'passkey' &&
          passkeyVerificationMethods.hasPasskey,
      }
    : passkeyVerificationMethods;

  const verifyIdentity = useCallback(
    (action, options = {}) => startIdentityVerification(action, options),
    [startIdentityVerification],
  );

  const handleRelogin = useCallback(async () => {
    try {
      await API.get('/api/user/logout', { skipErrorHandler: true });
    } catch (error) {
      // 继续本地登出，确保用户可以重新登录
    }
    userDispatch({ type: 'logout' });
    localStorage.removeItem('user');
    updateAPI();
    navigate(withLoginRedirect('/login', '/console/personal'));
  }, [navigate, userDispatch]);

  // Handle ?tab=kyc deep link: scroll to KYC card and pulse-highlight it.
  // Triggered by Modal "立即认证" / "重新提交" navigation from the topup page.
  useEffect(() => {
    if (searchParams.get('tab') !== 'kyc') return;
    const node = kycCardRef.current;
    if (!node) return;
    requestAnimationFrame(() => {
      node.scrollIntoView({ behavior: 'smooth', block: 'center' });
    });
    setKycHighlight(true);
    const timer = setTimeout(() => setKycHighlight(false), 2400);
    // Strip the query param so a refresh doesn't re-trigger the highlight.
    searchParams.delete('tab');
    setSearchParams(searchParams, { replace: true });
    return () => clearTimeout(timer);
  }, [searchParams]);

  // Handle ?tab=password deep link from the password reminder.
  useEffect(() => {
    if (searchParams.get('tab') !== 'password' || !userState?.user) return;
    if (passwordUnset) {
      verifyIdentity(() => setShowChangePasswordModal(true), {
        title: t('设置本地密码'),
        description: t('为了保护账户安全，请先验证您的身份。'),
      });
    } else {
      setShowChangePasswordModal(true);
    }
    searchParams.delete('tab');
    setSearchParams(searchParams, { replace: true });
  }, [
    searchParams,
    setSearchParams,
    passwordUnset,
    verifyIdentity,
    t,
    userState?.user,
  ]);

  useEffect(() => {
    let saved = localStorage.getItem('status');
    if (saved) {
      const parsed = JSON.parse(saved);
      setStatus(parsed);
      if (parsed.turnstile_check) {
        setTurnstileEnabled(true);
        setTurnstileSiteKey(parsed.turnstile_site_key);
      } else {
        setTurnstileEnabled(false);
        setTurnstileSiteKey('');
      }
    }
    // Always refresh status from server to avoid stale flags (e.g., admin just enabled OAuth)
    (async () => {
      try {
        const res = await API.get('/api/status');
        const { success, data } = res.data;
        if (success && data) {
          setStatus(data);
          setStatusData(data);
          if (data.turnstile_check) {
            setTurnstileEnabled(true);
            setTurnstileSiteKey(data.turnstile_site_key);
          } else {
            setTurnstileEnabled(false);
            setTurnstileSiteKey('');
          }
        }
      } catch (e) {
        // ignore and keep local status
      }
    })();

    getUserData();

    isPasskeySupported()
      .then(setPasskeySupported)
      .catch(() => setPasskeySupported(false));
  }, []);

  useEffect(() => {
    let countdownInterval = null;
    if (disableButton && countdown > 0) {
      countdownInterval = setInterval(() => {
        setCountdown(countdown - 1);
      }, 1000);
    } else if (countdown === 0) {
      setDisableButton(false);
      setCountdown(30);
    }
    return () => clearInterval(countdownInterval); // Clean up on unmount
  }, [disableButton, countdown]);

  useEffect(() => {
    if (userState?.user?.setting) {
      const settings = JSON.parse(userState.user.setting);
      setNotificationSettings({
        warningType: settings.notify_type || 'email',
        warningThreshold:
          settings.quota_warning_threshold ||
          // 默认「约 1 美元」的告警阈值，跟随站点汇率而不是写死 7.3。
          Math.round((getUsdExchangeRate() ?? 7.3) * getQuotaPerYuan()),
        webhookUrl: settings.webhook_url || '',
        webhookSecret: settings.webhook_secret || '',
        notificationEmail: settings.notification_email || '',
        barkUrl: settings.bark_url || '',
        gotifyUrl: settings.gotify_url || '',
        gotifyToken: settings.gotify_token || '',
        gotifyPriority:
          settings.gotify_priority !== undefined ? settings.gotify_priority : 5,
        upstreamModelUpdateNotifyEnabled:
          settings.upstream_model_update_notify_enabled === true,
        quotaRemindEnabled: settings.quota_remind_enabled === true,
      });
    }
  }, [userState?.user?.setting]);

  const handleInputChange = (name, value) => {
    setInputs((inputs) => ({ ...inputs, [name]: value }));
  };

  const generateAccessToken = async () => {
    const requestToken = async () => {
      const res = await API.get('/api/user/token', { skipErrorHandler: true });
      const { success, message, data } = res.data;
      if (success) {
        setSystemToken(data);
        await copy(data);
        showSuccess(t('令牌已重置并已复制到剪贴板'));
      } else {
        showError(message);
      }
      return res.data;
    };

    // 访问令牌是长期凭证，服务端要求先完成身份验证才允许重置。
    await verifyIdentity(requestToken, {
      title: t('重置访问令牌'),
      description: t('为了保护账户安全，请验证您的身份。'),
    });
  };

  const loadPasskeyStatus = async () => {
    try {
      const res = await API.get('/api/user/passkey');
      const { success, data, message } = res.data;
      if (success) {
        setPasskeyStatus({
          enabled: data?.enabled || false,
          last_used_at: data?.last_used_at || null,
          backup_eligible: data?.backup_eligible || false,
          backup_state: data?.backup_state || false,
        });
      } else {
        showError(message);
      }
    } catch (error) {
      // 忽略错误，保留默认状态
    }
  };

  const startPasskeyManagementVerification = async (apiCall, options = {}) => {
    const methods = await checkPasskeyVerificationMethods();
    const requiredMethod = methods.has2FA
      ? '2fa'
      : methods.hasPasskey
        ? 'passkey'
        : null;

    if (!requiredMethod) {
      showError(t('您需要先启用两步验证或 Passkey 才能执行此操作'));
      return;
    }

    if (requiredMethod === 'passkey' && !methods.passkeySupported) {
      showInfo(t('当前设备不支持 Passkey'));
      return;
    }

    setPasskeyRequiredVerificationMethod(requiredMethod);
    await startPasskeyVerification(apiCall, {
      preferredMethod: requiredMethod,
      title: t('安全验证'),
      ...options,
    });
  };

  const startPasskeyRegistration = async () => {
    const methods = await checkPasskeyVerificationMethods();
    if (!methods.has2FA) {
      await verifyIdentity(registerPasskey, {
        title: t('注册 Passkey'),
        description: t('为了保护账户安全，请先验证您的身份。'),
      });
      return;
    }

    setPasskeyRequiredVerificationMethod('2fa');
    await startPasskeyVerification(registerPasskey, {
      preferredMethod: '2fa',
      title: t('安全验证'),
    });
  };

  const registerPasskey = async () => {
    setPasskeyRegisterLoading(true);
    try {
      const beginRes = await API.post(
        '/api/user/passkey/register/begin',
        {},
        { skipErrorHandler: true },
      );
      const { success, message, data } = beginRes.data;
      if (!success) {
        throw new Error(message || t('无法发起 Passkey 注册'));
      }

      const publicKey = prepareCredentialCreationOptions(
        data?.options || data?.publicKey || data,
      );
      const credential = await navigator.credentials.create({ publicKey });
      const payload = buildRegistrationResult(credential);
      if (!payload) {
        throw new Error(t('Passkey 注册失败，请重试'));
      }

      const finishRes = await API.post(
        '/api/user/passkey/register/finish',
        payload,
        { skipErrorHandler: true },
      );
      if (!finishRes.data.success) {
        throw new Error(
          finishRes.data.message || t('Passkey 注册失败，请重试'),
        );
      }

      showSuccess(t('Passkey 注册成功'));
      await loadPasskeyStatus();
      return finishRes.data;
    } catch (error) {
      if (error?.name === 'AbortError') {
        showInfo(t('已取消 Passkey 注册'));
        return { cancelled: true };
      }
      throw new Error(
        error?.response?.data?.message ||
          error?.message ||
          t('Passkey 注册失败，请重试'),
      );
    } finally {
      setPasskeyRegisterLoading(false);
    }
  };

  const handleRegisterPasskey = async () => {
    if (!passkeySupported || !window.PublicKeyCredential) {
      showInfo(t('当前设备不支持 Passkey'));
      return;
    }
    await startPasskeyRegistration();
  };

  const removePasskey = async () => {
    setPasskeyDeleteLoading(true);
    try {
      const res = await API.delete('/api/user/passkey');
      const { success, message } = res.data;
      if (!success) {
        throw new Error(message || t('操作失败，请重试'));
      }

      showSuccess(t('Passkey 已解绑'));
      await loadPasskeyStatus();
      return res.data;
    } catch (error) {
      throw new Error(error?.message || t('操作失败，请重试'));
    } finally {
      setPasskeyDeleteLoading(false);
    }
  };

  const handleRemovePasskey = async () => {
    await startPasskeyManagementVerification(removePasskey);
  };

  const handlePasskeyVerificationCancel = () => {
    setPasskeyRequiredVerificationMethod(null);
    cancelPasskeyVerification();
  };

  const getUserData = async () => {
    let res = await API.get(`/api/user/self`);
    const { success, message, data } = res.data;
    if (success) {
      userDispatch({ type: 'login', payload: data });
      setUserData(data);
      await loadPasskeyStatus();
    } else {
      showError(message);
    }
  };

  const handleSystemTokenClick = async (e) => {
    e.target.select();
    await copy(e.target.value);
    showSuccess(t('系统令牌已复制到剪切板'));
  };

  const deleteAccount = async () => {
    if (inputs.self_account_deletion_confirmation !== userState.user.username) {
      showError(t('请输入你的账户名以确认删除！'));
      return;
    }

    await verifyIdentity(
      async () => {
        const res = await API.delete('/api/user/self', {
          skipErrorHandler: true,
        });
        const { success, message } = res.data;

        if (success) {
          showSuccess(t('账户已删除！'));
          await API.get('/api/user/logout');
          userDispatch({ type: 'logout' });
          localStorage.removeItem('user');
          navigate('/login');
        } else {
          showError(message);
        }
      },
      {
        title: t('删除账户'),
        description: t('此操作不可恢复，请先验证您的身份。'),
      },
    );
  };

  const bindWeChat = async () => {
    if (inputs.wechat_verification_code === '') return;
    await verifyIdentity(
      async () => {
        const res = await API.post(
          '/api/oauth/wechat/bind',
          {
            code: inputs.wechat_verification_code,
          },
          { skipErrorHandler: true },
        );
        const { success, message } = res.data;
        if (success) {
          showSuccess(t('微信账户绑定成功！'));
          setShowWeChatBindModal(false);
        } else {
          showError(message);
        }
      },
      {
        title: t('绑定微信'),
        description: t('为了保护账户安全，请先验证您的身份。'),
      },
    );
  };

  const changePassword = async () => {
    // if (inputs.original_password === '') {
    //   showError(t('请输入原密码！'));
    //   return;
    // }
    if (inputs.set_new_password === '') {
      showError(t('请输入新密码！'));
      return;
    }
    if (
      inputs.set_new_password.length < 8 ||
      inputs.set_new_password.length > 20
    ) {
      showError(t('密码长度需为 8-20 位！'));
      return;
    }
    const originalPassword = passwordUnset ? '' : inputs.original_password;
    if (originalPassword === inputs.set_new_password) {
      showError(t('新密码需要和原密码不一致！'));
      return;
    }
    if (inputs.set_new_password !== inputs.set_new_password_confirmation) {
      showError(t('两次输入的密码不一致！'));
      return;
    }
    const updatePassword = async () => {
      const res = await API.put(
        `/api/user/self`,
        {
          original_password: originalPassword,
          password: inputs.set_new_password,
        },
        { skipErrorHandler: passwordUnset },
      );
      const { success, message } = res.data;
      if (success) {
        showSuccess(t(passwordUnset ? '密码设置成功！' : '密码修改成功！'));
        setShowWeChatBindModal(false);
        if (userState?.user) {
          const nextUser = { ...userState.user, has_password: true };
          userDispatch({ type: 'login', payload: nextUser });
          setUserData(nextUser);
        }
        setInputs((prev) => ({
          ...prev,
          original_password: '',
          set_new_password: '',
          set_new_password_confirmation: '',
        }));
      } else {
        showError(message);
      }
      setShowChangePasswordModal(false);
    };

    if (passwordUnset) {
      await verifyIdentity(updatePassword, {
        title: t('设置本地密码'),
        description: t('为了保护账户安全，请先验证您的身份。'),
      });
    } else {
      await updatePassword();
    }
  };

  const sendVerificationCode = async () => {
    if (inputs.email === '') {
      showError(t('请输入邮箱！'));
      return;
    }
    setDisableButton(true);
    if (turnstileEnabled && turnstileToken === '') {
      showInfo(t('请稍后几秒重试，Turnstile 正在检查用户环境！'));
      return;
    }
    setLoading(true);
    const res = await API.get(
      `/api/verification?email=${inputs.email}&turnstile=${turnstileToken}`,
    );
    const { success, message } = res.data;
    if (success) {
      showSuccess(t('验证码发送成功，请检查邮箱！'));
    } else {
      showError(message);
    }
    setLoading(false);
  };

  const bindEmail = async () => {
    if (inputs.email_verification_code === '') {
      showError(t('请输入邮箱验证码！'));
      return;
    }
    await verifyIdentity(
      async () => {
        setLoading(true);
        try {
          const res = await API.post(
            '/api/oauth/email/bind',
            {
              email: inputs.email,
              code: inputs.email_verification_code,
            },
            { skipErrorHandler: true },
          );
          const { success, message } = res.data;
          if (success) {
            showSuccess(t('邮箱账户绑定成功！'));
            setShowEmailBindModal(false);
            userState.user.email = inputs.email;
          } else {
            showError(message);
          }
        } finally {
          setLoading(false);
        }
      },
      {
        title: t('绑定邮箱'),
        description: t('为了保护账户安全，请先验证您的身份。'),
      },
    );
  };

  const copyText = async (text) => {
    if (await copy(text)) {
      showSuccess(t('已复制：') + text);
    } else {
      // setSearchKeyword(text);
      Modal.error({ title: t('无法复制到剪贴板，请手动复制'), content: text });
    }
  };

  const handleNotificationSettingChange = (type, value) => {
    setNotificationSettings((prev) => ({
      ...prev,
      [type]: value.target
        ? value.target.value !== undefined
          ? value.target.value
          : value.target.checked
        : value, // handle checkbox properly
    }));
  };

  const saveNotificationSettings = async () => {
    try {
      const payload = {
        notify_type: notificationSettings.warningType,
        quota_warning_threshold: parseFloat(
          notificationSettings.warningThreshold,
        ),
        webhook_url: notificationSettings.webhookUrl,
        webhook_secret: notificationSettings.webhookSecret,
        notification_email: notificationSettings.notificationEmail,
        bark_url: notificationSettings.barkUrl,
        gotify_url: notificationSettings.gotifyUrl,
        gotify_token: notificationSettings.gotifyToken,
        gotify_priority: (() => {
          const parsed = parseInt(notificationSettings.gotifyPriority);
          return isNaN(parsed) ? 5 : parsed;
        })(),
        upstream_model_update_notify_enabled:
          notificationSettings.upstreamModelUpdateNotifyEnabled === true,
      };
      // 子账户不参与计费（消费走主账户令牌），额度提醒沿用主账户设置：这个字段
      // 一律不提交，否则后端会按「子账户不支持单独设置」拒绝整次保存。
      if (!isSubAccount) {
        payload.quota_remind_enabled =
          notificationSettings.quotaRemindEnabled === true;
      }
      const res = await API.put('/api/user/setting', payload);

      if (res.data.success) {
        showSuccess(t('设置保存成功'));
        await getUserData();
      } else {
        showError(res.data.message);
      }
    } catch (error) {
      showError(t('设置保存失败'));
    }
  };

  return (
    <div className='mt-[60px]'>
      <div className='flex justify-center'>
        <div className='w-full max-w-7xl mx-auto px-2'>
          {/* 顶部用户信息区域 */}
          <UserInfoHeader t={t} userState={userState} />

          {/* 签到日历 - 仅在启用时显示 */}
          {status?.checkin_enabled && (
            <div className='mt-4 md:mt-6'>
              <CheckinCalendar
                t={t}
                status={status}
                turnstileEnabled={turnstileEnabled}
                turnstileSiteKey={turnstileSiteKey}
              />
            </div>
          )}

          {/* 账户管理和其他设置 */}
          <div className='grid grid-cols-1 xl:grid-cols-2 items-start gap-4 md:gap-6 mt-4 md:mt-6'>
            {/* 左侧：账户管理设置 */}
            <div className='flex flex-col gap-4 md:gap-6'>
              <AccountManagement
                t={t}
                userState={userState}
                status={status}
                systemToken={systemToken}
                setShowEmailBindModal={setShowEmailBindModal}
                setShowWeChatBindModal={setShowWeChatBindModal}
                generateAccessToken={generateAccessToken}
                handleSystemTokenClick={handleSystemTokenClick}
                setShowChangePasswordModal={setShowChangePasswordModal}
                setShowAccountDeleteModal={setShowAccountDeleteModal}
                passkeyStatus={passkeyStatus}
                passkeySupported={passkeySupported}
                passkeyRegisterLoading={passkeyRegisterLoading}
                passkeyDeleteLoading={passkeyDeleteLoading}
                onPasskeyRegister={handleRegisterPasskey}
                onPasskeyDelete={handleRemovePasskey}
                verifyIdentity={verifyIdentity}
              />

              {/* 实名认证 —— 子账户不是独立法律主体，隐藏认证卡片（设计 §4.6） */}
              {(userState?.user?.parent_user_id || 0) === 0 && (
                <div
                  ref={kycCardRef}
                  className={
                    kycHighlight
                      ? 'rounded-xl ring-2 ring-orange-400 transition-shadow duration-700 ring-offset-2 ring-offset-transparent'
                      : 'rounded-xl transition-shadow duration-700'
                  }
                >
                  <KYCSetting />
                </div>
              )}
            </div>

            {/* 右侧：通知设置 + 企业认证 */}
            <div className='flex flex-col gap-4 md:gap-6'>
              <NotificationSettings
                t={t}
                notificationSettings={notificationSettings}
                handleNotificationSettingChange={
                  handleNotificationSettingChange
                }
                saveNotificationSettings={saveNotificationSettings}
              />
              {/* 企业认证 —— 子账户隐藏 */}
              {(userState?.user?.parent_user_id || 0) === 0 && (
                <EnterpriseSetting />
              )}
            </div>
          </div>
        </div>
      </div>

      {/* 模态框组件 */}
      <EmailBindModal
        t={t}
        showEmailBindModal={showEmailBindModal}
        setShowEmailBindModal={setShowEmailBindModal}
        inputs={inputs}
        handleInputChange={handleInputChange}
        sendVerificationCode={sendVerificationCode}
        bindEmail={bindEmail}
        disableButton={disableButton}
        loading={loading}
        countdown={countdown}
        turnstileEnabled={turnstileEnabled}
        turnstileSiteKey={turnstileSiteKey}
        setTurnstileToken={setTurnstileToken}
      />

      <WeChatBindModal
        t={t}
        showWeChatBindModal={showWeChatBindModal}
        setShowWeChatBindModal={setShowWeChatBindModal}
        inputs={inputs}
        handleInputChange={handleInputChange}
        bindWeChat={bindWeChat}
        status={status}
      />

      <AccountDeleteModal
        t={t}
        showAccountDeleteModal={showAccountDeleteModal}
        setShowAccountDeleteModal={setShowAccountDeleteModal}
        inputs={inputs}
        handleInputChange={handleInputChange}
        deleteAccount={deleteAccount}
        userState={userState}
        turnstileEnabled={turnstileEnabled}
        turnstileSiteKey={turnstileSiteKey}
        setTurnstileToken={setTurnstileToken}
      />

      <ChangePasswordModal
        t={t}
        showChangePasswordModal={showChangePasswordModal}
        setShowChangePasswordModal={setShowChangePasswordModal}
        inputs={inputs}
        handleInputChange={handleInputChange}
        changePassword={changePassword}
        passwordUnset={passwordUnset}
        passwordLoginEnabled={passwordLoginEnabled}
        turnstileEnabled={turnstileEnabled}
        turnstileSiteKey={turnstileSiteKey}
        setTurnstileToken={setTurnstileToken}
      />

      <SecureVerificationModal
        visible={isPasskeyVerificationModalVisible}
        verificationMethods={visiblePasskeyVerificationMethods}
        verificationState={passkeyVerificationState}
        onVerify={executePasskeyVerification}
        onCancel={handlePasskeyVerificationCancel}
        onCodeChange={setPasskeyVerificationCode}
        onMethodSwitch={switchPasskeyVerificationMethod}
        onRelogin={handleRelogin}
        title={passkeyVerificationState.title}
        description={passkeyVerificationState.description}
      />
    </div>
  );
};

export default PersonalSetting;
