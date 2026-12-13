import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Banner,
  Button,
  Card,
  Empty,
  Progress,
  Space,
  Spin,
  Tag,
  Tooltip,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import { API, showError } from '../../helpers';
import {
  certStatusText,
  eligibilityBadgeColor,
  eligibilitySourceText,
  usageBarColor,
} from '../../helpers/arkAsset';
import ArkAssetList from './ArkAssetList';
import ArkUploadModal from './ArkUploadModal';

const { Text } = Typography;

// 我的素材库：不再有“组”的概念，只有一个按用户隔离的素材列表。
const ArkAssets = () => {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [status, setStatus] = useState(null);
  const [loading, setLoading] = useState(true);
  const [refreshKey, setRefreshKey] = useState(0);
  const [showUpload, setShowUpload] = useState(false);

  const loadStatus = useCallback(async () => {
    setLoading(true);
    try {
      const res = await API.get('/api/ark-asset/self/status');
      if (res.data.success) {
        setStatus(res.data.data);
      } else {
        showError(res.data.message);
      }
    } catch {
      showError(t('加载失败'));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    loadStatus();
  }, [loadStatus]);

  const refresh = useCallback(() => {
    setRefreshKey((k) => k + 1);
    loadStatus();
  }, [loadStatus]);

  const quotaFull = useMemo(() => {
    if (!status) return false;
    const { quota, usage } = status;
    return quota.max_assets > 0 && usage.assets >= quota.max_assets;
  }, [status]);

  if (loading && !status) {
    return (
      <div className='mt-[60px] px-2 flex justify-center py-24'>
        <Spin size='large' />
      </div>
    );
  }
  if (!status) return null;

  if (!status.enabled || status.allowed === false) {
    return (
      <div className='mt-[60px] px-2'>
        <Card style={{ marginTop: 24 }}>
          <Empty
            title={t('素材库暂未开放')}
            description={t('素材库功能暂未开放，请联系管理员')}
          />
        </Card>
      </div>
    );
  }

  const isAdminRole = status.source === 'admin_role';
  const certLapsed = !status.eligible && !isAdminRole && status.has_library;
  if (!status.eligible && !isAdminRole && !certLapsed) {
    return (
      <div className='mt-[60px] px-2'>
        <Card style={{ marginTop: 24 }}>
          <Empty
            title={t('素材库需完成认证后使用')}
            description={
              <div style={{ textAlign: 'center' }}>
                <div style={{ marginBottom: 8 }}>
                  {t('实名认证')}：
                  <Tag size='small'>{certStatusText(status.kyc_status)}</Tag>
                  {t('企业认证')}：
                  <Tag size='small'>
                    {certStatusText(status.enterprise_status)}
                  </Tag>
                </div>
                <div style={{ color: 'var(--semi-color-text-2)' }}>
                  {t(
                    '完成实名认证或企业认证即可使用素材库；有特殊需求请联系管理员开通',
                  )}
                </div>
              </div>
            }
          />
          <div style={{ textAlign: 'center', marginTop: 16 }}>
            <Button
              type='primary'
              onClick={() => navigate('/console/personal')}
            >
              {t('前往认证')}
            </Button>
          </div>
        </Card>
      </div>
    );
  }

  const readOnly = status.read_only;
  const hostingReady = status.hosting_ready;
  const writeBlockedReason = !hostingReady
    ? t('素材库服务暂未就绪')
    : status.frozen
      ? t('素材库已被冻结')
      : certLapsed
        ? t('认证已失效，完成认证后可新增')
        : status.platform_full
          ? t('平台素材容量紧张，暂停新增')
          : '';
  const canWrite = !readOnly && writeBlockedReason === '';

  const uploadButton = (
    <Tooltip
      content={
        quotaFull
          ? t('素材数量已达上限')
          : !canWrite
            ? readOnly
              ? t('子账号仅可查看主账号素材库')
              : writeBlockedReason
            : ''
      }
    >
      <Button
        type='primary'
        disabled={readOnly || !canWrite || quotaFull}
        onClick={() => setShowUpload(true)}
      >
        {t('上传素材')}
      </Button>
    </Tooltip>
  );

  return (
    <div className='mt-[60px] px-2'>
      {status.frozen && (
        <Banner
          type='warning'
          style={{ marginTop: 12 }}
          description={t(
            '素材库已被冻结：素材暂停用于生成与新增，可查看与删除。如有疑问请联系管理员',
          )}
        />
      )}
      {certLapsed && !status.grant_expired && (
        <Banner
          type='warning'
          style={{ marginTop: 12 }}
          description={
            <span>
              {t('你的认证已失效，暂时无法新增素材，已有素材不受影响。')}
              <Button
                theme='borderless'
                size='small'
                onClick={() => navigate('/console/personal')}
              >
                {t('重新认证')}
              </Button>
            </span>
          }
        />
      )}
      {status.platform_full && (
        <Banner
          type='warning'
          style={{ marginTop: 12 }}
          description={t('平台素材容量紧张，暂停新增')}
        />
      )}
      {!hostingReady && (
        <Banner
          type='warning'
          style={{ marginTop: 12 }}
          description={t('素材库服务暂未就绪，请稍后再试或联系管理员')}
        />
      )}
      {readOnly && (
        <Banner
          type='info'
          style={{ marginTop: 12 }}
          description={t('子账号仅可查看主账号素材库')}
        />
      )}

      <Card style={{ marginTop: 12 }}>
        <div
          style={{
            display: 'flex',
            flexWrap: 'wrap',
            gap: 16,
            alignItems: 'center',
            justifyContent: 'space-between',
          }}
        >
          <Space spacing='medium'>
            {status.source === 'admin_grant' && status.grant_expires_at > 0 ? (
              <Tooltip
                content={
                  t('开放有效期至 ') +
                  new Date(status.grant_expires_at * 1000).toLocaleString()
                }
              >
                <Tag color={eligibilityBadgeColor(status.source)} size='large'>
                  {t(eligibilitySourceText(status.source))}
                </Tag>
              </Tooltip>
            ) : (
              <Tag color={eligibilityBadgeColor(status.source)} size='large'>
                {t(eligibilitySourceText(status.source))}
              </Tag>
            )}
            <div style={{ minWidth: 180 }}>
              <Text size='small' type='tertiary'>
                {t('素材')}：{status.usage.assets}/
                {status.quota.max_assets > 0 ? status.quota.max_assets : '∞'}
              </Text>
              {status.quota.max_assets > 0 && (
                <Progress
                  percent={Math.min(
                    100,
                    Math.round(
                      (status.usage.assets / status.quota.max_assets) * 100,
                    ),
                  )}
                  stroke={usageBarColor(
                    status.usage.assets,
                    status.quota.max_assets,
                  )}
                  size='small'
                />
              )}
            </div>
          </Space>
          <Space>
            {uploadButton}
            <Button onClick={refresh}>{t('刷新')}</Button>
          </Space>
        </div>
      </Card>

      <Card style={{ marginTop: 12 }}>
        <ArkAssetList
          readOnly={readOnly}
          canWrite={canWrite}
          refreshKey={refreshKey}
          onChanged={refresh}
        />
      </Card>

      <ArkUploadModal
        visible={showUpload}
        onClose={() => setShowUpload(false)}
        onDone={refresh}
        status={status}
      />
    </div>
  );
};

export default ArkAssets;
