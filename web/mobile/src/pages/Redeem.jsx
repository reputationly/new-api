import React, { useCallback, useContext, useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Button, Dialog, Input, NavBar } from 'antd-mobile';
import { GiftOutline, ScanCodeOutline } from 'antd-mobile-icons';

import { StatusContext } from '@classic/context/Status';
import { API } from '@classic/helpers/api';

import QrScannerOverlay from '../components/QrScannerOverlay';
import { pointsEnabled, renderPoints, renderQuota } from '../utils/quota';

const Redeem = () => {
  const navigate = useNavigate();
  const [statusState] = useContext(StatusContext);
  const [code, setCode] = useState('');
  const [self, setSelf] = useState(null);
  const [submitting, setSubmitting] = useState(false);
  const [feedback, setFeedback] = useState(null);
  const [scannerVisible, setScannerVisible] = useState(false);
  const [showPoints, setShowPoints] = useState(pointsEnabled);

  const loadSelf = useCallback(async () => {
    try {
      // 兑换成功后必须拿到最新余额：禁用 GET 去重，避免复用兑换前仍在途的旧请求
      const res = await API.get('/api/user/self', {
        skipErrorHandler: true,
        disableDuplicate: true,
      });
      if (res.data.success) setSelf(res.data.data);
    } catch (e) {
      // 余额拉取失败不影响输入兑换码
    }
  }, []);

  useEffect(() => {
    loadSelf();
  }, [loadSelf]);

  // /api/status 在 Root 里异步拉取并写入 points_enabled；直接深链进本页时，
  // 订阅状态变化后再读一次，避免余额行因先于状态返回而永远不出现。
  useEffect(() => {
    setShowPoints(pointsEnabled());
  }, [statusState]);

  const handleCodeChange = (value) => {
    setCode(value);
    if (feedback) setFeedback(null);
  };

  const handleDetected = useCallback((detectedCode) => {
    // 识别结果只回填、不自动提交，留待用户确认
    setCode(detectedCode);
    setFeedback({ type: 'success', text: '已识别兑换码，请确认后兑换' });
    setScannerVisible(false);
  }, []);

  const handleRedeem = async () => {
    if (submitting) return;
    const key = code.trim();
    if (!key) {
      setFeedback({ type: 'error', text: '请输入兑换码' });
      return;
    }
    setSubmitting(true);
    setFeedback(null);
    try {
      const res = await API.post(
        '/api/user/topup',
        { key },
        { skipErrorHandler: true },
      );
      const { success, message, data, reward_type } = res.data;
      if (!success) {
        setFeedback({
          type: 'error',
          text: message || '兑换失败，请稍后重试',
        });
        return;
      }
      setCode('');
      const isPoints = reward_type === 'points';
      const amountText = isPoints
        ? `${renderPoints(data)} 积分已到账`
        : `${renderQuota(data)} 额度已到账`;
      loadSelf();
      Dialog.alert({
        title: '兑换成功',
        content: <div className='m-redeem-dialog-amount'>{amountText}</div>,
        confirmText: '完成',
        closeOnMaskClick: false,
      });
    } catch (err) {
      setFeedback({
        type: 'error',
        text:
          err?.response?.data?.message ||
          err?.message ||
          '兑换失败，请稍后重试',
      });
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className='m-redeem-page'>
      <NavBar onBack={() => navigate(-1)}>兑换码</NavBar>
      <div className='m-redeem-body'>
        <div className='m-hero m-redeem-hero'>
          <div className='m-redeem-hero-main'>
            <div className='m-redeem-hero-icon'>
              <GiftOutline />
            </div>
            <div>
              <div className='m-redeem-hero-title'>兑换码兑换</div>
              <div className='m-redeem-hero-desc'>
                输入兑换码或扫描二维码，奖励即时到账
              </div>
            </div>
          </div>
          {showPoints && (
            <div className='m-redeem-balance'>
              <span className='hero-label'>当前积分</span>
              <span className='m-redeem-balance-value'>
                {self ? renderPoints(self.points_balance) : '--'}
              </span>
            </div>
          )}
        </div>

        <div className='m-card m-redeem-card'>
          <div className='m-redeem-field-label'>兑换码</div>
          <Input
            className='m-redeem-input'
            placeholder='请输入兑换码'
            value={code}
            onChange={handleCodeChange}
            clearable
            onlyShowClearWhenFocus={false}
            autoComplete='off'
            autoCapitalize='none'
            autoCorrect='off'
          />
          {feedback && (
            <div className={`m-redeem-feedback ${feedback.type}`}>
              {feedback.text}
            </div>
          )}
          <div className='m-redeem-actions'>
            <Button
              block
              color='primary'
              fill='outline'
              size='large'
              className='m-redeem-scan-btn'
              disabled={submitting}
              onClick={() => setScannerVisible(true)}
            >
              <span className='m-redeem-scan-label'>
                <ScanCodeOutline />
                <span>扫码识别</span>
              </span>
            </Button>
            <Button
              block
              color='primary'
              size='large'
              className='m-redeem-submit'
              loading={submitting}
              disabled={submitting}
              onClick={handleRedeem}
            >
              立即兑换
            </Button>
          </div>
        </div>

        <div className='m-redeem-tip'>
          兑换成功后奖励将自动发放至当前账户
        </div>
      </div>

      {scannerVisible && (
        <QrScannerOverlay
          onClose={() => setScannerVisible(false)}
          onDetected={handleDetected}
        />
      )}
    </div>
  );
};

export default Redeem;
