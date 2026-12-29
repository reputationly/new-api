import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Banner,
  Button,
  Card,
  Space,
  Spin,
  Tabs,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { Navigate, useSearchParams } from 'react-router-dom';
import { API } from '../../helpers';
import {
  POINTS_ADMIN_OPTIONS_ENDPOINT,
  parsePointsAdminOptions,
} from '../../helpers/pointsAdmin';
import RedemptionsTable from '../../components/table/redemptions';
import SettingsPoints from '../Setting/Operation/SettingsPoints';
import SettingsCheckin from '../Setting/Operation/SettingsCheckin';
import ChannelPointsRewards from '../Setting/Operation/components/ChannelPointsRewards';
import RegisterRewardsPanel from './RegisterRewardsPanel';

const { Text } = Typography;

export const POINTS_ADMIN_TABS = [
  { key: 'redemption', label: '兑换码' },
  { key: 'register-rewards', label: '注册积分奖励' },
  { key: 'rules', label: '积分设置' },
  { key: 'checkin', label: '签到设置' },
  { key: 'channel-rewards', label: '渠道积分奖励' },
];

export const DEFAULT_POINTS_ADMIN_TAB = 'redemption';

export function resolvePointsAdminTab(requested) {
  return POINTS_ADMIN_TABS.some((tab) => tab.key === requested)
    ? requested
    : DEFAULT_POINTS_ADMIN_TAB;
}

/** 旧 `/console/redemption` 书签跳到新的积分管理页，管理员守卫由调用方包住。 */
export function LegacyRedemptionRedirect() {
  return <Navigate to='/console/points?tab=redemption' replace />;
}

const PointsAdmin = () => {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const activeKey = resolvePointsAdminTab(searchParams.get('tab'));
  const [options, setOptions] = useState({});
  const [optionsLoading, setOptionsLoading] = useState(true);
  const [optionsError, setOptionsError] = useState('');

  const loadOptions = useCallback(async () => {
    setOptionsLoading(true);
    setOptionsError('');
    try {
      const res = await API.get(POINTS_ADMIN_OPTIONS_ENDPOINT);
      const body = res?.data;
      if (!body?.success) {
        setOptionsError(body?.message || t('加载积分设置失败'));
        return;
      }
      setOptions(parsePointsAdminOptions(body.data));
      setOptionsError('');
    } catch (error) {
      setOptionsError(
        error?.response?.data?.message || t('加载积分设置失败，请重试'),
      );
    } finally {
      setOptionsLoading(false);
    }
  }, [t]);

  useEffect(() => {
    loadOptions();
  }, [loadOptions]);

  const setTab = useCallback(
    (key) => {
      const next = new URLSearchParams(searchParams);
      next.set('tab', resolvePointsAdminTab(key));
      setSearchParams(next, { replace: true });
    },
    [searchParams, setSearchParams],
  );

  const pointsEnabled = options['points_setting.enabled'] === true;
  const pointsStatus = optionsLoading || optionsError ? null : pointsEnabled;

  const renderOptionsError = () => (
    <Banner
      type='danger'
      closeIcon={null}
      description={
        <Space>
          <Text>{optionsError}</Text>
          <Button size='small' theme='borderless' onClick={loadOptions}>
            {t('重试')}
          </Button>
        </Space>
      }
    />
  );

  const tabs = useMemo(
    () => [
      {
        key: 'redemption',
        label: t('兑换码'),
        content: (
          <div style={{ marginTop: 12 }}>
            <RedemptionsTable />
          </div>
        ),
      },
      {
        key: 'register-rewards',
        label: t('注册积分奖励'),
        content: (
          <RegisterRewardsPanel
            pointsEnabled={pointsStatus}
            pointsLoading={optionsLoading}
            pointsError={!!optionsError}
          />
        ),
      },
      {
        key: 'rules',
        label: t('积分设置'),
        content: (
          <Card style={{ marginTop: 12 }}>
            {optionsError ? (
              renderOptionsError()
            ) : (
              <Spin spinning={optionsLoading}>
                <SettingsPoints options={options} refresh={loadOptions} />
              </Spin>
            )}
          </Card>
        ),
      },
      {
        key: 'checkin',
        label: t('签到设置'),
        content: (
          <Card style={{ marginTop: 12 }}>
            {optionsError ? (
              renderOptionsError()
            ) : (
              <Spin spinning={optionsLoading}>
                <SettingsCheckin
                  options={options}
                  refresh={loadOptions}
                  onNavigateTab={setTab}
                />
              </Spin>
            )}
          </Card>
        ),
      },
      {
        key: 'channel-rewards',
        label: t('渠道积分奖励'),
        content: (
          <div style={{ marginTop: 12 }}>
            {optionsError ? (
              renderOptionsError()
            ) : (
              <Spin spinning={optionsLoading}>
                <ChannelPointsRewards
                  options={options}
                  refresh={loadOptions}
                  disabled={!pointsEnabled}
                />
              </Spin>
            )}
          </div>
        ),
      },
    ],
    [
      loadOptions,
      options,
      optionsError,
      optionsLoading,
      pointsEnabled,
      pointsStatus,
      setTab,
      t,
    ],
  );

  return (
    <div className='mt-[60px] px-2'>
      <div
        style={{
          padding: '0 16px',
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'flex-start',
          gap: 12,
          flexWrap: 'wrap',
        }}
      >
        <div>
          <Typography.Title heading={3} style={{ marginBottom: 4 }}>
            {t('积分管理')}
          </Typography.Title>
          <Typography.Text type='tertiary'>
            {t(
              '兑换码、注册积分奖励、积分与签到设置、渠道积分奖励，管理员在这里统一管理积分',
            )}
          </Typography.Text>
        </div>
        {!optionsLoading && !optionsError && (
          <Tag color={pointsEnabled ? 'green' : 'grey'} shape='circle'>
            {pointsEnabled ? t('积分系统运行中') : t('积分系统未启用')}
          </Tag>
        )}
      </div>
      <Tabs
        type='line'
        lazyRender
        activeKey={activeKey}
        onChange={setTab}
        style={{ marginTop: 8 }}
      >
        {tabs.map((tab) => (
          <Tabs.TabPane key={tab.key} itemKey={tab.key} tab={tab.label}>
            {tab.content}
          </Tabs.TabPane>
        ))}
      </Tabs>
    </div>
  );
};

export default PointsAdmin;
