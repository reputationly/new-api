import React from 'react';
import { useTranslation } from 'react-i18next';
import { Empty } from '@douyinfe/semi-ui';
import { CheckCircle } from 'lucide-react';

// 真人认证完成回跳页（公开路由，无需登录）。刻意不展示任何 URL 参数。
const ArkLivenessDone = () => {
  const { t } = useTranslation();
  return (
    <div
      style={{
        display: 'flex',
        justifyContent: 'center',
        alignItems: 'center',
        minHeight: '100vh',
        padding: 24,
      }}
    >
      <Empty
        image={<CheckCircle size={64} color='var(--semi-color-success)' />}
        title={t('认证已完成')}
        description={t('认证已完成，请回到电脑端查看结果')}
      />
    </div>
  );
};

export default ArkLivenessDone;
