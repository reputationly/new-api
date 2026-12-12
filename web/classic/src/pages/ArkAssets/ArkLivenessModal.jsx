import React, { useEffect, useState, useRef, useCallback } from 'react';
import {
  Button,
  Checkbox,
  Modal,
  Space,
  Spin,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { QRCodeCanvas } from 'qrcode.react';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../helpers';

const { Text, Paragraph } = Typography;

// 真人认证弹窗三步：说明+协议 → 二维码+倒计时 → 轮询结果。
const ArkLivenessModal = ({ visible, onClose, onDone }) => {
  const { t } = useTranslation();
  const [step, setStep] = useState(1);
  const [agreed, setAgreed] = useState(false);
  const [session, setSession] = useState(null); // {session_id, h5_link, expires_in}
  const [remain, setRemain] = useState(0);
  const [result, setResult] = useState(''); // pending|success|failed|expired
  const [detail, setDetail] = useState('');
  const pollRef = useRef(null);
  const tickRef = useRef(null);

  const stopTimers = () => {
    if (pollRef.current) clearTimeout(pollRef.current);
    if (tickRef.current) clearInterval(tickRef.current);
    pollRef.current = null;
    tickRef.current = null;
  };

  useEffect(() => {
    if (!visible) {
      stopTimers();
      setStep(1);
      setAgreed(false);
      setSession(null);
      setResult('');
      setDetail('');
    }
    return stopTimers;
  }, [visible]);

  const poll = useCallback(
    async (sessionId) => {
      try {
        const res = await API.get(
          `/api/ark-asset/self/liveness/sessions/${sessionId}`,
        );
        if (!res.data.success) {
          // 轮询失败不能静默停住——用户会永远停在等待页。显示错误并落到可重试态。
          setResult('failed');
          setDetail(res.data.message || t('查询认证状态失败'));
          setStep(3);
          return;
        }
        const st = res.data.data.status;
        if (st === 'pending') {
          pollRef.current = setTimeout(() => poll(sessionId), 3000);
        } else {
          setResult(st);
          setDetail(res.data.data.detail || '');
          if (st === 'success') {
            setStep(3);
            onDone && onDone();
          } else {
            setStep(3);
          }
        }
      } catch {
        pollRef.current = setTimeout(() => poll(sessionId), 3000);
      }
    },
    [onDone],
  );

  const startSession = async () => {
    stopTimers();
    setResult('');
    setDetail('');
    let res;
    try {
      res = await API.post('/api/ark-asset/self/liveness/sessions', {});
    } catch {
      showError(t('创建认证会话失败'));
      return;
    }
    if (!res.data.success) {
      showError(res.data.message);
      return;
    }
    const data = res.data.data;
    setSession(data);
    setStep(2);
    const expiresIn = data.expires_in || 180;
    setRemain(expiresIn);
    const startedAt = Date.now();
    tickRef.current = setInterval(() => {
      const left = expiresIn - Math.floor((Date.now() - startedAt) / 1000);
      setRemain(Math.max(0, left));
      if (left <= 0) {
        clearInterval(tickRef.current);
        tickRef.current = null;
      }
    }, 1000);
    if (data.session_id) {
      pollRef.current = setTimeout(() => poll(data.session_id), 3000);
    }
  };

  const copyLink = async () => {
    try {
      await navigator.clipboard.writeText(session.h5_link);
      showSuccess(t('已复制'));
    } catch {
      showError(t('复制失败'));
    }
  };

  return (
    <Modal
      title={t('真人认证')}
      visible={visible}
      onCancel={onClose}
      footer={
        step === 1 ? (
          <Button type='primary' disabled={!agreed} onClick={startSession}>
            {t('开始认证')}
          </Button>
        ) : (
          <Button onClick={onClose}>{t('关闭')}</Button>
        )
      }
      width={520}
    >
      {step === 1 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <Paragraph>
            {t(
              '真人认证用于采集真人面部素材，生成真人形象类内容。认证过程需要被认证人本人在手机端完成人脸识别。',
            )}
          </Paragraph>
          <Paragraph type='tertiary' size='small'>
            {t(
              '认证通过后系统会自动创建「真人素材」组，面部素材将存入该组，可在生成时引用。',
            )}
          </Paragraph>
          <Checkbox
            checked={agreed}
            onChange={(e) => setAgreed(e.target.checked)}
          >
            {t('被认证人本人知情并同意')}
          </Checkbox>
        </div>
      )}
      {step === 2 && session && (
        <div
          style={{
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            gap: 12,
          }}
        >
          {result === '' || result === 'pending' ? (
            <>
              <Text>{t('请用手机扫码完成人脸认证')}</Text>
              {session.h5_link ? (
                <QRCodeCanvas value={session.h5_link} size={200} />
              ) : (
                <Spin />
              )}
              <Space>
                <Button size='small' onClick={copyLink}>
                  {t('复制链接')}
                </Button>
                <Tag color={remain > 30 ? 'blue' : 'orange'}>
                  {t('有效期')} {Math.floor(remain / 60)}:
                  {String(remain % 60).padStart(2, '0')}
                </Tag>
              </Space>
              <Text size='small' type='tertiary'>
                <Spin size='small' style={{ marginRight: 4 }} />
                {t('等待认证结果…（每 3 秒自动刷新）')}
              </Text>
              {remain <= 0 && (
                <Space direction='vertical' style={{ alignItems: 'center' }}>
                  <Text type='warning'>{t('链接已过期')}</Text>
                  <Button type='primary' size='small' onClick={startSession}>
                    {t('重试')}
                  </Button>
                </Space>
              )}
            </>
          ) : null}
        </div>
      )}
      {step === 3 && (
        <div
          style={{
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            gap: 12,
          }}
        >
          {result === 'success' ? (
            <>
              <Tag color='green' size='large'>
                {t('认证成功')}
              </Tag>
              <Text>
                {t('真人素材组已创建，可前往「真人素材」页签上传素材')}
              </Text>
              <Button type='primary' onClick={onClose}>
                {t('前往上传')}
              </Button>
            </>
          ) : (
            <>
              <Tag color='red' size='large'>
                {result === 'expired' ? t('认证已过期') : t('认证失败')}
              </Tag>
              {detail && (
                <Text size='small' type='tertiary'>
                  {detail}
                </Text>
              )}
              <Button type='primary' onClick={startSession}>
                {t('重试')}
              </Button>
            </>
          )}
        </div>
      )}
    </Modal>
  );
};

export default ArkLivenessModal;
