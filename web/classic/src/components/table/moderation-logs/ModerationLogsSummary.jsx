import React from 'react';
import { Banner, Typography } from '@douyinfe/semi-ui';

const { Text } = Typography;

const cards = [
  {
    key: 'blocked',
    label: '已拦截',
    hint: '真实执行拦截（已执行）',
    color: '#b91c1c',
  },
  {
    key: 'observe_hits',
    label: '仅观察命中',
    hint: '判定违规但未拒绝',
    color: '#b45309',
  },
  {
    key: 'errors',
    label: '审核异常',
    hint: '节点失败 / 超时',
    color: '#6b7280',
  },
  {
    key: 'pass_sampled',
    label: '放行抽样',
    hint: 'pass 按抽样率落库',
    color: '#047857',
  },
  {
    key: 'review',
    label: '待复核',
    hint: '已放行，等待人工复核',
    color: '#d97706',
  },
];

export default function ModerationLogsSummary({ summary, status, t }) {
  const data = summary || {};
  const ready = summary !== null && summary !== undefined;
  const dropped = Number(status?.dropped_logs) || 0;
  const failOpen = Number(status?.fail_open_count) || 0;
  const failClose = Number(status?.fail_close_count) || 0;
  const passRate = status?.log_pass_sample_rate;

  return (
    <div style={{ marginBottom: 12 }}>
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))',
          gap: 10,
          marginBottom: 8,
        }}
      >
        {cards.map((c) => (
          <div
            key={c.key}
            style={{
              background: 'var(--semi-color-bg-2)',
              border: '1px solid var(--semi-color-border)',
              borderRadius: 10,
              padding: '10px 14px',
            }}
          >
            <Text type='tertiary' size='small'>
              {t(c.label)}
            </Text>
            <div
              style={{
                fontSize: 22,
                fontWeight: 650,
                color: c.color,
                lineHeight: '30px',
                marginTop: 2,
              }}
            >
              {ready ? Number(data[c.key] || 0).toLocaleString() : '—'}
            </div>
            <Text type='tertiary' size='small'>
              {t(c.hint)}
            </Text>
          </div>
        ))}
      </div>
      <Text type='tertiary' size='small'>
        {t('以上数字与当前筛选范围一致')}
        {typeof passRate === 'number'
          ? ` · ${t('pass 记录抽样率')} ${(passRate * 100).toFixed(2)}%`
          : ''}
        {` · ${t('审核队列丢弃日志')} ${status ? dropped.toLocaleString() : '—'}`}
        {` · fail-open ${failOpen.toLocaleString()} · fail-close ${failClose.toLocaleString()}`}
      </Text>
      {dropped > 0 && (
        <Banner
          type='warning'
          closeIcon={null}
          description={t(
            '审核日志队列曾丢弃记录：记录缺失可能不是没有发生，请结合运行态排查容量。',
          )}
          style={{ marginTop: 8 }}
        />
      )}
      {failOpen > 0 && (
        <Text
          type='warning'
          size='small'
          style={{ display: 'block', marginTop: 6 }}
        >
          {t(
            '存在审核不可用时的放行（fail-open）：这些请求没有完成审核，记录里的 error 不能当作通过。',
          )}
        </Text>
      )}
    </div>
  );
}
