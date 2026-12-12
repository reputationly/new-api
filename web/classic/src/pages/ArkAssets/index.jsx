import React, { useEffect, useState, useCallback, useMemo } from 'react';
import {
  Banner,
  Button,
  Card,
  Empty,
  Modal,
  Progress,
  Spin,
  TabPane,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  Space,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';
import { API, showError, showSuccess } from '../../helpers';
import {
  eligibilitySourceText,
  eligibilityBadgeColor,
  certStatusText,
  usageBarColor,
} from '../../helpers/arkAsset';
import ArkGroupList from './ArkGroupList';
import ArkUploadModal from './ArkUploadModal';
import ArkLivenessModal from './ArkLivenessModal';

const { Text } = Typography;

// 我的素材库 /console/ark-assets。状态分支覆盖：未开启 / 无资格（实名与企业状态、
// 开放到期）/ 子账号只读 / 主界面（徽标、用量条、三个页签）/ 冻结与认证失效提示条 /
// 平台容量紧张 / 托管未就绪 / 额度满按钮置灰。
const ArkAssets = () => {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [status, setStatus] = useState(null);
  const [loading, setLoading] = useState(true);
  const [tab, setTab] = useState('aigc');
  const [refreshKey, setRefreshKey] = useState(0);
  const [showUpload, setShowUpload] = useState(false);
  const [showLiveness, setShowLiveness] = useState(false);
  const [showNewGroup, setShowNewGroup] = useState(false);
  const [newGroupName, setNewGroupName] = useState('');
  const [newGroupDesc, setNewGroupDesc] = useState('');

  const loadStatus = useCallback(async () => {
    setLoading(true);
    try {
      const res = await API.get('/api/ark-asset/self/status');
      if (res.data.success) {
        setStatus(res.data.data);
      } else {
        showError(res.data.message);
      }
    } catch (e) {
      showError(t('加载失败'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadStatus();
  }, [loadStatus]);

  const refresh = useCallback(() => {
    setRefreshKey((k) => k + 1);
    loadStatus();
  }, [loadStatus]);

  const quotaFull = useMemo(() => {
    if (!status) return { groups: false, assets: false, liveness: false };
    const { quota, usage } = status;
    return {
      groups: quota.max_groups > 0 && usage.groups >= quota.max_groups,
      assets: quota.max_assets > 0 && usage.assets >= quota.max_assets,
      liveness:
        quota.liveness_per_day > 0 &&
        usage.liveness_today >= quota.liveness_per_day,
    };
  }, [status]);

  if (loading && !status) {
    return (
      <div className='mt-[60px] px-2 flex justify-center py-24'>
        <Spin size='large' />
      </div>
    );
  }
  if (!status) return null;

  // 分支 1：素材库未开启。
  if (!status.enabled) {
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

  // 分支 2：无资格（管理员角色不受认证门槛限制）。
  // 认证失效（或手动开放到期）但已有素材：仍进主界面，只读+可删，顶部提示重新认证。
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
                {status.grant_expired && (
                  <div style={{ marginBottom: 8 }}>
                    <Tag color='orange'>{t('管理员开放已到期')}</Tag>
                  </div>
                )}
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

  const writeButton = (
    tip,
    full,
    fullTip,
    onClick,
    children,
    type = 'primary',
  ) => {
    const finalTip = full
      ? fullTip
      : !canWrite
        ? readOnly
          ? t('子账号仅可查看主账号素材库')
          : writeBlockedReason
        : '';
    const btn = (
      <Button
        type={type}
        disabled={readOnly || !canWrite || full}
        onClick={onClick}
      >
        {children}
      </Button>
    );
    return finalTip ? <Tooltip content={finalTip}>{btn}</Tooltip> : btn;
  };

  const usageBar = (label, used, max) => (
    <div style={{ minWidth: 180 }}>
      <Text size='small' type='tertiary'>
        {label}：{used}/{max > 0 ? max : '∞'}
      </Text>
      {max > 0 && (
        <Progress
          percent={Math.min(100, Math.round((used / max) * 100))}
          stroke={usageBarColor(used, max)}
          size='small'
          aria-label={label}
        />
      )}
    </div>
  );

  const doCreateGroup = async () => {
    if (!newGroupName.trim()) {
      showError(t('请输入素材组名称'));
      return;
    }
    try {
      const res = await API.post('/api/ark-asset/self/groups', {
        name: newGroupName.trim(),
        description: newGroupDesc,
      });
      if (res.data.success) {
        showSuccess(t('创建成功'));
        setShowNewGroup(false);
        setNewGroupName('');
        setNewGroupDesc('');
        refresh();
      } else {
        showError(res.data.message);
      }
    } catch {
      showError(t('创建失败'));
    }
  };

  return (
    <div className='mt-[60px] px-2'>
      {/* 冻结 / 认证失效 / 平台紧张 / 未就绪 / 子账号提示条 */}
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
      {status.grant_expired && (
        <Banner
          type='warning'
          style={{ marginTop: 12 }}
          description={t(
            '管理员开放已到期：如无法使用素材库，请联系管理员续期或完成实名/企业认证',
          )}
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
            {usageBar(
              t('素材组'),
              status.usage.groups,
              status.quota.max_groups,
            )}
            {usageBar(t('素材'), status.usage.assets, status.quota.max_assets)}
            {status.liveness_enabled !== false &&
              usageBar(
                t('今日真人认证'),
                status.usage.liveness_today,
                status.quota.liveness_per_day,
              )}
          </Space>
          <Space>
            {writeButton(
              '',
              quotaFull.groups,
              t('素材组数量已达上限'),
              () => setShowNewGroup(true),
              t('新建素材组'),
            )}
            {writeButton(
              '',
              quotaFull.assets,
              t('素材数量已达上限'),
              () => setShowUpload(true),
              t('上传素材'),
            )}
            {status.liveness_enabled !== false &&
              writeButton(
                '',
                quotaFull.liveness,
                t('今日真人认证次数已达上限'),
                () => setShowLiveness(true),
                t('真人认证'),
              )}
            <Button onClick={refresh}>{t('刷新')}</Button>
          </Space>
        </div>
      </Card>

      <Card style={{ marginTop: 12 }}>
        <Tabs type='line' activeKey={tab} onChange={setTab}>
          <TabPane tab={t('虚拟人像')} itemKey='aigc'>
            <ArkGroupList
              key={`aigc-${refreshKey}`}
              type='AIGC'
              readOnly={readOnly}
              canWrite={canWrite}
              onRefresh={refresh}
              status={status}
            />
          </TabPane>
          <TabPane tab={t('真人素材')} itemKey='liveness'>
            <ArkGroupList
              key={`liveness-${refreshKey}`}
              type='LivenessFace'
              readOnly={readOnly}
              canWrite={canWrite}
              onRefresh={refresh}
              status={status}
            />
          </TabPane>
          <TabPane tab={t('自动入库')} itemKey='auto'>
            <ArkGroupList
              key={`auto-${refreshKey}`}
              type='AIGC'
              source='auto'
              readOnly={readOnly}
              canWrite={canWrite}
              onRefresh={refresh}
              status={status}
              autoTab
            />
          </TabPane>
        </Tabs>
      </Card>

      <Modal
        title={t('新建素材组')}
        visible={showNewGroup}
        onCancel={() => setShowNewGroup(false)}
        onOk={doCreateGroup}
        okText={t('创建')}
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div>
            <Text strong>{t('名称')}</Text>
            <input
              className='semi-input'
              style={{
                width: '100%',
                marginTop: 4,
                padding: '6px 8px',
                border: '1px solid var(--semi-color-border)',
                borderRadius: 6,
              }}
              value={newGroupName}
              maxLength={64}
              onChange={(e) => setNewGroupName(e.target.value)}
              placeholder={t('64 字以内')}
            />
          </div>
          <div>
            <Text strong>{t('描述（可选）')}</Text>
            <input
              className='semi-input'
              style={{
                width: '100%',
                marginTop: 4,
                padding: '6px 8px',
                border: '1px solid var(--semi-color-border)',
                borderRadius: 6,
              }}
              value={newGroupDesc}
              onChange={(e) => setNewGroupDesc(e.target.value)}
            />
          </div>
        </div>
      </Modal>

      <ArkUploadModal
        visible={showUpload}
        onClose={() => setShowUpload(false)}
        onDone={refresh}
        status={status}
      />
      <ArkLivenessModal
        visible={showLiveness}
        onClose={() => setShowLiveness(false)}
        onDone={refresh}
      />
    </div>
  );
};

export default ArkAssets;
