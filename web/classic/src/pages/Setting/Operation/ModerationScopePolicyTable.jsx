import React from 'react';
import { Select, Space, Table, Typography } from '@douyinfe/semi-ui';

const { Text } = Typography;

const MODE_FIELDS = [
  {
    label: '输入文本',
    modeField: 'input_text_mode',
    policyField: 'input_text_policy',
    hint: 'L1 文本模型',
  },
  {
    label: '输入图片/视频',
    modeField: 'input_media_mode',
    policyField: 'input_media_policy',
    hint: 'L2 输入媒体',
  },
  {
    label: '产物（仅 OBS）',
    modeField: 'output_mode',
    policyField: 'output_policy',
    hint: 'L2 生成图片/视频',
  },
];

const MODE_VALUES = [
  { value: 'off', label: '关闭' },
  { value: 'observe', label: '仅观察' },
  { value: 'blocking', label: '拦截' },
];

function ModeSelect({ value, onChange, inheritLabel }) {
  return (
    <Select
      size='small'
      value={value || ''}
      style={{ width: '100%' }}
      onChange={onChange}
    >
      <Select.Option value=''>{inheritLabel}</Select.Option>
      {MODE_VALUES.map((m) => (
        <Select.Option key={m.value} value={m.value}>
          {m.label}
        </Select.Option>
      ))}
    </Select>
  );
}

function PolicySelect({ value, onChange, policies, inheritLabel }) {
  return (
    <Select
      size='small'
      value={value || ''}
      style={{ width: '100%' }}
      onChange={onChange}
    >
      <Select.Option value=''>{inheritLabel}</Select.Option>
      {policies
        .filter((p) => (p.name || '').trim())
        .map((p) => (
          <Select.Option key={p.name} value={p.name}>
            {p.name}
          </Select.Option>
        ))}
    </Select>
  );
}

// 分组 / 渠道的作用域策略表。输入文本、输入媒体、产物各有一套模式与策略；
// L0 关键词只扫文本，只有模式、没有类别策略。
export default function ModerationScopePolicyTable({
  scopes,
  rows,
  onChange,
  policies,
  t,
  scopeName,
  inheritModeLabel,
  inheritPolicyLabel,
  inheritKeywordLabel,
}) {
  const columns = [
    {
      title: scopeName,
      dataIndex: 'name',
      width: 200,
      fixed: 'left',
      render: (name, r) => (
        <Space direction='vertical' spacing={1}>
          <Text strong>{name}</Text>
          {r.subtitle ? (
            <Text type='tertiary' size='small'>
              {r.subtitle}
            </Text>
          ) : null}
          {r.orphan ? (
            <Text type='danger' size='small'>
              {t('已删除，仍保留配置')}
            </Text>
          ) : null}
        </Space>
      ),
    },
    ...MODE_FIELDS.map((f) => ({
      title: (
        <div>
          <div>{t(f.label)}</div>
          <Text type='tertiary' size='small'>
            {t(f.hint)}
          </Text>
        </div>
      ),
      key: f.modeField,
      width: 160,
      render: (_, r) => {
        const scope = scopes[r.key] || {};
        return (
          <Space direction='vertical' spacing={4} style={{ width: '100%' }}>
            <ModeSelect
              value={scope[f.modeField]}
              inheritLabel={t(inheritModeLabel)}
              onChange={(v) => onChange(r.key, f.modeField, v)}
            />
            <PolicySelect
              value={scope[f.policyField]}
              policies={policies}
              inheritLabel={t(inheritPolicyLabel)}
              onChange={(v) => onChange(r.key, f.policyField, v)}
            />
          </Space>
        );
      },
    })),
    {
      title: (
        <div>
          <div>{t('关键词 L0')}</div>
          <Text type='tertiary' size='small'>
            {t('仅文本，不用策略')}
          </Text>
        </div>
      ),
      key: 'keyword_mode',
      width: 145,
      render: (_, r) => (
        <ModeSelect
          value={scopes[r.key]?.keyword_mode}
          inheritLabel={t(inheritKeywordLabel)}
          onChange={(v) => onChange(r.key, 'keyword_mode', v)}
        />
      ),
    },
  ];

  return (
    <Table
      columns={columns}
      dataSource={rows}
      rowKey='key'
      pagination={false}
      size='small'
      scroll={{ x: 1100 }}
    />
  );
}
