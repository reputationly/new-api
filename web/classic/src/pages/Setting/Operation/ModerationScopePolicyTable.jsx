import React from 'react';
import { Button, Select, Space, Table, Typography } from '@douyinfe/semi-ui';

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
const MODE_LABEL = Object.fromEntries(
  MODE_VALUES.map((m) => [m.value, m.label]),
);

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

// 分组覆盖表。只展示显式设置过覆盖的分组；未在此表中的分组都跟随全局。
// 空白仍表示“不覆盖”，但选项直接写出跟随的全局当前值，而不是让运营自己往上翻。
export default function ModerationScopePolicyTable({
  scopes,
  rows,
  onChange,
  onRemove,
  policies,
  t,
  scopeName,
  globalModes,
  globalKeywordMode,
  keywordLayerEnabled = true,
  defaultPolicyName,
}) {
  const columns = [
    {
      title: scopeName,
      dataIndex: 'name',
      width: 210,
      fixed: 'left',
      render: (name, r) => (
        <Space vertical align='start' spacing={1}>
          <Text strong>{name}</Text>
          {r.subtitle ? (
            <Text type='tertiary' size='small'>
              {r.subtitle}
            </Text>
          ) : null}
          {r.orphan ? (
            <Text type='danger' size='small'>
              {t('分组已删除，仍保留配置')}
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
      width: 180,
      render: (_, r) => {
        const scope = scopes[r.key] || {};
        const rawMode = scope[f.modeField] || '';
        const globalMode = globalModes?.[f.modeField] || 'off';
        const effectiveMode = rawMode || globalMode;
        const policySelect = (
          <PolicySelect
            value={scope[f.policyField]}
            policies={policies}
            inheritLabel={`${t('跟随全局默认策略')}：${
              defaultPolicyName || t('未设置')
            }`}
            onChange={(v) => onChange(r.key, f.policyField, v)}
          />
        );
        return (
          <Space vertical align='start' spacing={4} style={{ width: '100%' }}>
            <ModeSelect
              value={rawMode}
              inheritLabel={`${t('跟随全局')}：${t(
                MODE_LABEL[globalMode] || globalMode,
              )}`}
              onChange={(v) => onChange(r.key, f.modeField, v)}
            />
            {effectiveMode === 'off' ? (
              scope[f.policyField] ? (
                <>
                  {policySelect}
                  <Text type='tertiary' size='small'>
                    {t('审核已关闭，此策略暂不生效（仍保留绑定）')}
                  </Text>
                </>
              ) : (
                <Text type='tertiary' size='small'>
                  {t('策略不适用（审核已关闭）')}
                </Text>
              )
            ) : (
              policySelect
            )}
          </Space>
        );
      },
    })),
    {
      title: (
        <div>
          <div>{t('关键词 L0')}</div>
          <Text type='tertiary' size='small'>
            {keywordLayerEnabled
              ? t('仅文本，不用策略')
              : t('关键词层总闸已关闭，当前不生效')}
          </Text>
        </div>
      ),
      key: 'keyword_mode',
      width: 180,
      render: (_, r) => {
        const inputTextMode =
          scopes[r.key]?.input_text_mode ||
          globalModes?.input_text_mode ||
          'off';
        // 后端 ResolveKeywordMode：全局 KeywordMode 优先；都留空时看
        // 本分组解析后的输入文本模式（仅观察 -> 仅观察，其余 -> 拦截）。
        const globalMode =
          globalKeywordMode ||
          (inputTextMode === 'observe' ? 'observe' : 'blocking');
        const inheritLabel = keywordLayerEnabled
          ? `${t('跟随全局')}：${t(MODE_LABEL[globalMode] || globalMode)}`
          : t('已关闭（关键词层总闸关闭）');
        return (
          <Space vertical align='start' spacing={4} style={{ width: '100%' }}>
            <ModeSelect
              value={scopes[r.key]?.keyword_mode}
              inheritLabel={inheritLabel}
              onChange={(v) => onChange(r.key, 'keyword_mode', v)}
            />
            {!keywordLayerEnabled ? (
              <Text type='tertiary' size='small'>
                {t('关键词层总闸已关闭，暂不生效')}
              </Text>
            ) : null}
          </Space>
        );
      },
    },
  ];

  if (onRemove) {
    columns.push({
      title: t('操作'),
      key: 'actions',
      width: 120,
      render: (_, r) => (
        <Button
          size='small'
          type='danger'
          theme='borderless'
          onClick={() => onRemove(r.key)}
        >
          {t('恢复跟随全局')}
        </Button>
      ),
    });
  }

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
