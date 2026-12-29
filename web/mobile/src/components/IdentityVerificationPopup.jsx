import React from 'react';
import { Button, Input, Popup } from 'antd-mobile';

const IdentityVerificationPopup = ({
  visible,
  verificationMethods,
  verificationState,
  title,
  description,
  onVerify,
  onCancel,
  onCodeChange,
  onMethodSwitch,
  onRelogin,
}) => {
  const { has2FA, hasPasskey, passkeySupported, hasPassword, needsRelogin } =
    verificationMethods || {};
  const { method, loading, code = '' } = verificationState || {};
  const options = [
    has2FA ? { key: '2fa', label: '两步验证' } : null,
    hasPasskey
      ? { key: 'passkey', label: 'Passkey', disabled: !passkeySupported }
      : null,
    hasPassword ? { key: 'password', label: '登录密码' } : null,
    needsRelogin ? { key: 'relogin', label: '重新登录' } : null,
  ].filter(Boolean);
  const current = method || options[0]?.key;

  const verify = async () => {
    try {
      await onVerify?.(current, current === '2fa' ? code.trim() : code);
    } catch {
      // Hook 已展示错误，保留弹层让用户重试。
    }
  };

  const canSubmit =
    current === '2fa'
      ? Boolean(code.trim())
      : current === 'password'
        ? Boolean(code)
        : current === 'passkey'
          ? Boolean(passkeySupported)
          : false;

  return (
    <Popup
      visible={visible}
      onMaskClick={loading ? undefined : onCancel}
      onClose={loading ? undefined : onCancel}
      bodyStyle={{
        padding: '20px 16px calc(20px + env(safe-area-inset-bottom))',
        borderTopLeftRadius: 16,
        borderTopRightRadius: 16,
      }}
    >
      <div style={{ fontSize: 17, fontWeight: 600 }}>{title || '身份确认'}</div>
      <div
        style={{
          marginTop: 6,
          marginBottom: 16,
          fontSize: 13,
          lineHeight: 1.5,
          color: 'var(--adm-color-weak)',
        }}
      >
        {description || '为了保护账户安全，请先验证您的身份。'}
      </div>

      {options.length === 0 ? (
        <div style={{ fontSize: 13, color: 'var(--adm-color-danger)' }}>
          当前账号没有可用的身份验证方式。
        </div>
      ) : (
        <>
          {options.length > 1 ? (
            <div
              style={{
                display: 'flex',
                flexWrap: 'wrap',
                gap: 8,
                marginBottom: 14,
              }}
            >
              {options.map((option) => (
                <Button
                  key={option.key}
                  size='small'
                  color={current === option.key ? 'primary' : 'default'}
                  fill={current === option.key ? 'solid' : 'outline'}
                  disabled={loading || option.disabled}
                  onClick={() => onMethodSwitch?.(option.key)}
                >
                  {option.label}
                </Button>
              ))}
            </div>
          ) : null}

          {current === '2fa' ? (
            <Input
              placeholder='请输入两步验证码或备用码'
              value={code}
              onChange={onCodeChange}
              disabled={loading}
              autoComplete='one-time-code'
              style={{
                border: '1px solid var(--adm-color-border)',
                borderRadius: 8,
                padding: '10px 12px',
              }}
            />
          ) : null}

          {current === 'password' ? (
            <Input
              type='password'
              placeholder='请输入当前账号的登录密码'
              value={code}
              onChange={onCodeChange}
              disabled={loading}
              autoComplete='current-password'
              style={{
                border: '1px solid var(--adm-color-border)',
                borderRadius: 8,
                padding: '10px 12px',
              }}
            />
          ) : null}

          {current === 'passkey' ? (
            <div
              style={{
                fontSize: 13,
                color: passkeySupported
                  ? 'var(--adm-color-text)'
                  : 'var(--adm-color-danger)',
              }}
            >
              {passkeySupported
                ? '点击验证按钮，使用指纹、面容或安全密钥完成验证。'
                : '当前设备不支持 Passkey，请使用其他验证方式，或前往电脑端操作。'}
            </div>
          ) : null}

          {current === 'relogin' ? (
            <div style={{ fontSize: 13, lineHeight: 1.5 }}>
              当前账号没有登录密码、两步验证或 Passkey，请重新登录后 5
              分钟内再操作。
            </div>
          ) : null}
        </>
      )}

      <div
        style={{
          display: 'flex',
          justifyContent: 'flex-end',
          gap: 8,
          marginTop: 20,
        }}
      >
        <Button onClick={onCancel} disabled={loading}>
          取消
        </Button>
        {current === 'relogin' ? (
          <Button color='primary' onClick={onRelogin}>
            重新登录
          </Button>
        ) : options.length > 0 ? (
          <Button
            color='primary'
            loading={loading}
            disabled={!canSubmit || loading}
            onClick={verify}
          >
            {current === 'passkey' ? '验证 Passkey' : '验证'}
          </Button>
        ) : null}
      </div>
    </Popup>
  );
};

export default IdentityVerificationPopup;
