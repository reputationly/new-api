import React, { useEffect } from 'react';
import { Tabs, Typography } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { isRoot } from '../../helpers';
import ModerationConfigPanel from '../../components/settings/ModerationConfigPanel';
import ModerationLogsTable from '../../components/table/moderation-logs';

// 审核管理：一个菜单入口，两个 tab。
// - 审核配置要走 /api/option/ 与原子策略接口，后端都是 RootAuth，普通管理员
//   不渲染配置 tab（否则点进去每一项都 403）。
// - tab 状态写进 URL，刷新、分享和旧 /console/moderation-logs 链接都能落回记录。
export default function ModerationManagement() {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const root = isRoot();
  const requested = searchParams.get('tab');
  const activeKey = root && requested !== 'records' ? 'config' : 'records';

  useEffect(() => {
    if (!root && requested === 'config') {
      const next = new URLSearchParams(searchParams);
      next.set('tab', 'records');
      setSearchParams(next, { replace: true });
    }
  }, [root, requested, searchParams, setSearchParams]);

  function setTab(key) {
    const next = new URLSearchParams(searchParams);
    next.set('tab', key);
    setSearchParams(next, { replace: true });
  }

  return (
    <div className='mt-[60px] px-2'>
      <div style={{ padding: '0 16px' }}>
        <Typography.Title heading={3} style={{ marginBottom: 4 }}>
          {t('审核管理')}
        </Typography.Title>
        <Typography.Text type='tertiary'>
          {t('内容审核的配置、运行态与判定记录')}
        </Typography.Text>
      </div>
      <Tabs
        type='line'
        lazyRender
        activeKey={activeKey}
        onChange={setTab}
        style={{ marginTop: 8 }}
      >
        {root && (
          <Tabs.TabPane tab={t('审核配置')} itemKey='config'>
            <ModerationConfigPanel />
          </Tabs.TabPane>
        )}
        <Tabs.TabPane tab={t('审核记录')} itemKey='records'>
          <ModerationLogsTable />
        </Tabs.TabPane>
      </Tabs>
    </div>
  );
}
