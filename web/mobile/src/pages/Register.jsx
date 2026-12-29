import React, { useContext, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { Button, Form, Input, Toast } from 'antd-mobile';
import Turnstile from 'react-turnstile';

import { StatusContext } from '@classic/context/Status';
import { UserContext } from '@classic/context/User';
import { API, updateAPI, onCustomOAuthClicked } from '@classic/helpers/api';
import {
  LOGIN_REDIRECT_PARAM,
  buildMobileOAuthRedirectTarget,
  safeRedirectTarget,
} from '@classic/helpers/authRedirect';
import { setUserData } from '@classic/helpers/data';
import { MOBILE_BASENAME } from '../utils/basename';

import {
  getLogo,
  getSystemName,
  showError,
  showSuccess,
} from '../shims/classic-utils';
import { useAgreementGate } from '../components/AgreementGate';
import CustomOAuthButtons from '../components/CustomOAuthButtons';

const Register = () => {
  const navigate = useNavigate();
  const [statusState] = useContext(StatusContext);
  const [, userDispatch] = useContext(UserContext);

  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [password2, setPassword2] = useState('');
  const [email, setEmail] = useState('');
  const [verificationCode, setVerificationCode] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [codeSending, setCodeSending] = useState(false);
  const [codeCooldown, setCodeCooldown] = useState(0);
  const [turnstileToken, setTurnstileToken] = useState('');
  const { agreementNode, ensureAgreed } = useAgreementGate();
  const [customOAuthLoading, setCustomOAuthLoading] = useState('');

  const status = statusState?.status || {};
  const customOAuthProviders = Array.isArray(status.custom_oauth_providers)
    ? status.custom_oauth_providers
    : [];
  const emailVerification = !!status.email_verification;
  const turnstileEnabled = !!status.turnstile_check;
  const turnstileSiteKey = status.turnstile_site_key || '';
  // 邀请码优先从当前 ?aff= 取；取不到再回落 localStorage——用户可能是从
  // /m/?aff=xxx 进来先逛了一圈才点注册，那时 query 已经没了（Root.jsx 启动时落的盘）。
  const searchParams = new URLSearchParams(window.location.search);
  const affCode =
    searchParams.get('aff')?.trim() || localStorage.getItem('aff') || '';
  const oauthRedirectTarget = buildMobileOAuthRedirectTarget({
    redirectTarget: safeRedirectTarget(searchParams.get(LOGIN_REDIRECT_PARAM)),
    basename: MOBILE_BASENAME,
  });
  // 回桌面版注册页的地址。desktop=1 是后端中间件认的放行开关
  // （router/mobile-router.go 的 desktopPreferenceParam），不带就会被弹回 /m。
  // aff 一并带过去，绕过去了也不能丢邀请码。
  const desktopRegisterHref = `/register?desktop=1${
    affCode ? `&aff=${encodeURIComponent(affCode)}` : ''
  }`;

  const sendCode = async () => {
    if (!email.trim()) {
      Toast.show({ content: '请先填写邮箱' });
      return;
    }
    if (turnstileEnabled && !turnstileToken) {
      Toast.show({ content: '请稍候，正在进行安全验证……' });
      return;
    }
    setCodeSending(true);
    try {
      const res = await API.get(
        `/api/verification?email=${encodeURIComponent(email.trim())}&turnstile=${turnstileToken}`,
      );
      if (res.data.success) {
        showSuccess('验证码已发送，请查收邮箱');
        setCodeCooldown(60);
        const timer = setInterval(() => {
          setCodeCooldown((s) => {
            if (s <= 1) {
              clearInterval(timer);
              return 0;
            }
            return s - 1;
          });
        }, 1000);
      } else {
        showError(res.data.message);
      }
    } catch (e) {
      showError(e);
    } finally {
      setCodeSending(false);
    }
  };

  const handleSubmit = async () => {
    if (!ensureAgreed()) return;
    if (!username.trim() || !password) {
      Toast.show({ content: '请填写用户名和密码' });
      return;
    }
    if (password.length < 8) {
      showError('密码长度至少 8 位');
      return;
    }
    if (password !== password2) {
      showError('两次输入的密码不一致');
      return;
    }
    if (emailVerification && (!email.trim() || !verificationCode.trim())) {
      showError('请填写邮箱并完成验证码校验');
      return;
    }
    if (turnstileEnabled && !turnstileToken) {
      Toast.show({ content: '请稍候，正在进行安全验证……' });
      return;
    }
    setSubmitting(true);
    try {
      const res = await API.post(
        `/api/user/register?turnstile=${turnstileToken}`,
        {
          username: username.trim(),
          password,
          password2,
          email: email.trim(),
          verification_code: verificationCode.trim(),
          aff_code: affCode,
        },
      );
      const { success, message } = res.data;
      if (success) {
        // 注册成功后直接走一次登录，免得用户再输一遍
        const loginRes = await API.post(
          `/api/user/login?turnstile=${turnstileToken}`,
          { username: username.trim(), password },
        );
        if (loginRes.data.success && !loginRes.data.data?.require_2fa) {
          userDispatch({ type: 'login', payload: loginRes.data.data });
          setUserData(loginRes.data.data);
          updateAPI();
          showSuccess('注册成功！');
          navigate('/', { replace: true });
        } else {
          showSuccess('注册成功，请登录');
          navigate('/login', { replace: true });
        }
      } else {
        showError(message);
      }
    } catch (e) {
      showError(e);
    } finally {
      setSubmitting(false);
    }
  };

  const handleCustomOAuthClick = async (provider) => {
    if (customOAuthLoading || submitting) return;
    if (!ensureAgreed()) return;
    setCustomOAuthLoading(provider.slug);
    try {
      await onCustomOAuthClicked(provider, {
        shouldLogout: true,
        redirectTarget: oauthRedirectTarget,
      });
    } catch (error) {
      showError(error);
    } finally {
      // 正常路径即将整页跳往授权端点；超时复位只用于初始化失败时防止按钮一直转圈。
      setTimeout(() => {
        setCustomOAuthLoading((current) =>
          current === provider.slug ? '' : current,
        );
      }, 3000);
    }
  };

  return (
    <div className='m-login-bg'>
      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          paddingTop: 56,
          paddingBottom: 24,
        }}
      >
        <img className='m-login-logo' src={getLogo()} alt='logo' />
        <h2 style={{ margin: '16px 0 4px', fontSize: 22 }}>
          {getSystemName()}
        </h2>
        <div style={{ fontSize: 13, color: '#9ca3af' }}>创建新账户</div>
      </div>
      <div className='m-login-card'>
        <CustomOAuthButtons
          providers={customOAuthProviders}
          loadingSlug={customOAuthLoading}
          disabled={submitting}
          dividerText='或使用邮箱注册'
          onSelect={handleCustomOAuthClick}
        />
        <Form
          layout='vertical'
          onFinish={handleSubmit}
          footer={
            <Button block color='primary' loading={submitting} type='submit'>
              注册
            </Button>
          }
        >
          <Form.Item label='用户名'>
            <Input
              placeholder='请输入用户名'
              value={username}
              onChange={setUsername}
              name='username'
              autoComplete='username'
            />
          </Form.Item>
          <Form.Item label='密码'>
            <Input
              type='password'
              placeholder='至少 8 位'
              value={password}
              onChange={setPassword}
              name='new-password'
              autoComplete='new-password'
            />
          </Form.Item>
          <Form.Item label='确认密码'>
            <Input
              type='password'
              placeholder='再次输入密码'
              value={password2}
              onChange={setPassword2}
              autoComplete='new-password'
            />
          </Form.Item>
          {emailVerification && (
            <>
              <Form.Item label='邮箱'>
                <Input
                  placeholder='用于接收验证码'
                  value={email}
                  onChange={setEmail}
                  autoComplete='email'
                />
              </Form.Item>
              <Form.Item
                label='邮箱验证码'
                extra={
                  <Button
                    size='small'
                    fill='none'
                    color='primary'
                    disabled={codeCooldown > 0}
                    loading={codeSending}
                    onClick={sendCode}
                  >
                    {codeCooldown > 0 ? `${codeCooldown}s` : '获取验证码'}
                  </Button>
                }
              >
                <Input
                  placeholder='请输入验证码'
                  value={verificationCode}
                  onChange={setVerificationCode}
                />
              </Form.Item>
            </>
          )}
        </Form>
      </div>
      {agreementNode}
      {turnstileEnabled && turnstileSiteKey && (
        <div
          style={{ display: 'flex', justifyContent: 'center', marginTop: 16 }}
        >
          <Turnstile
            sitekey={turnstileSiteKey}
            onVerify={(token) => setTurnstileToken(token)}
          />
        </div>
      )}
      <p
        style={{
          textAlign: 'center',
          color: '#9ca3af',
          fontSize: 13,
          marginTop: 20,
        }}
      >
        已有账户？<Link to='/login'>去登录</Link>
      </p>
      {/* 移动端已支持自定义 OAuth；GitHub 等内置 OAuth 仍给一个回桌面版的出口。
          必须带 desktop=1，否则会被后端中间件立刻弹回 /m/register
          （见 router/mobile-router.go）。邀请码要一并带上，不然绕过去就丢了。 */}
      <p
        style={{
          textAlign: 'center',
          color: '#9ca3af',
          fontSize: 13,
          marginTop: 8,
        }}
      >
        使用 GitHub 等其他方式注册请
        <a href={desktopRegisterHref}>前往电脑端</a>
      </p>
    </div>
  );
};

export default Register;
