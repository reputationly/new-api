import React from 'react';
import {
  Button,
  Descriptions,
  SideSheet,
  Space,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import {
  MODERATION_WORDS_SEP,
  moderationActionColor,
  moderationActionLabel,
  moderationCategoryLabel,
  moderationProviderLabel,
  moderationSourceLabel,
  moderationStageLabel,
} from '../../../constants/moderation.constants';

const { Text } = Typography;

const splitList = (raw, sep) =>
  (raw || '')
    .split(sep)
    .map((s) => s.trim())
    .filter(Boolean);

function formatTimestamp(seconds) {
  if (!seconds) return '-';
  const d = new Date(seconds * 1000);
  const p = (n) => ('0' + n).slice(-2);
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function parseDetail(raw) {
  if (!raw) return {};
  try {
    const v = JSON.parse(raw);
    return v && typeof v === 'object' ? v : {};
  } catch (e) {
    return {};
  }
}

export default function ModerationLogDetailDrawer({
  log,
  visible,
  onClose,
  onOpenContent,
  onOpenMedia,
  t,
}) {
  const record = log || {};
  const detail = parseDetail(record.detail);
  const words = splitList(record.words, MODERATION_WORDS_SEP);
  const categories = splitList(record.categories, ',');

  let resultLabel;
  if (record.source === 'upstream') resultLabel = t('上游拒绝');
  else if (record.action === 'block') {
    resultLabel = record.enforced ? t('已拦截') : t('仅观察命中');
  } else resultLabel = t(moderationActionLabel(record.action) || '-');

  return (
    <SideSheet
      visible={visible}
      onCancel={onClose}
      width={window.innerWidth < 768 ? '100%' : 560}
      title={
        <Space spacing={8}>
          <Typography.Title heading={5} style={{ margin: 0 }}>
            {t('审核记录详情')} #{record.id || '-'}
          </Typography.Title>
          <Tag
            color={
              record.action === 'block' && record.enforced
                ? 'red'
                : moderationActionColor(record.action)
            }
            shape='circle'
          >
            {resultLabel}
          </Tag>
        </Space>
      }
      footer={
        <Space>
          {record.has_content && (
            <Button onClick={() => onOpenContent(record)}>
              {t('查看完整原文')}
            </Button>
          )}
          {record.object_key && (
            <Button onClick={() => onOpenMedia(record)}>{t('查看媒体')}</Button>
          )}
          <Button onClick={onClose}>{t('关闭')}</Button>
        </Space>
      }
    >
      <Descriptions>
        <Descriptions.Item itemKey={t('时间')}>
          {formatTimestamp(record.created_at)}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('结果')}>
          <Tag
            color={moderationActionColor(record.action) || 'grey'}
            shape='circle'
          >
            {t(moderationActionLabel(record.action) || '-')}
          </Tag>
          {record.action === 'block' && (
            <Text type='tertiary' size='small'>
              {' '}
              {record.enforced ? t('已执行') : t('未执行')}
            </Text>
          )}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('用户')}>
          {record.username || record.user_id || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('分组')}>
          {record.group || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('模型')}>
          {record.model_name || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('渠道')}>
          {record.channel_id || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('令牌')}>
          {record.token_id || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('来源')}>
          {t(moderationSourceLabel(record.source) || record.source || '-')}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('阶段')}>
          {record.stage ? t(moderationStageLabel(record.stage)) : '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('模态')}>
          {record.modality || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('判定层')}>
          {record.provider ? t(moderationProviderLabel(record.provider)) : '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('协议')}>
          {detail.dialect || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('策略')}>
          {record.policy || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('分数')}>
          {record.score || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('请求 / 任务 ID')}>
          <Text copyable>{record.request_id || record.task_id || '-'}</Text>
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('命中类别')}>
          {categories.length ? (
            <Space wrap spacing={4}>
              {categories.map((c) => (
                <Tag key={c} color='orange' shape='circle'>
                  {t(moderationCategoryLabel(c))}
                </Tag>
              ))}
            </Space>
          ) : (
            '-'
          )}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('命中词')}>
          {words.length ? (
            <Space wrap spacing={4}>
              {words.map((w) => (
                <Tag key={w} color='red' shape='circle'>
                  {w}
                </Tag>
              ))}
            </Space>
          ) : (
            '-'
          )}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('判定说明')}>
          {detail.reason || '-'}
        </Descriptions.Item>
        {detail.error && (
          <Descriptions.Item itemKey={t('审核异常')}>
            {detail.error}
          </Descriptions.Item>
        )}
        <Descriptions.Item itemKey={t('模型实际判定的文本')}>
          {record.judged_preview || '-'}
        </Descriptions.Item>
        <Descriptions.Item itemKey={t('完整请求预览')}>
          {record.preview || '-'}
        </Descriptions.Item>
      </Descriptions>
    </SideSheet>
  );
}
