import React from 'react';
import { Button, Input, Select, Switch, Table, Typography } from '@douyinfe/semi-ui';
import { IconDelete, IconPlus } from '@douyinfe/semi-icons';
import {
  NUMERIC_INPUT_REGEX,
  VIDEO_MODE_TOKEN,
  VIDEO_MODE_PER_CALL,
  VIDEO_MODE_PER_SECOND,
  VIDEO_MODE_PER_IMAGE,
  VIDEO_COL_PER_SECOND,
  VIDEO_COL_WITH_VIDEO,
  VIDEO_COL_WITHOUT_VIDEO,
  VIDEO_DEFAULT_SECONDS,
  videoCellKey,
} from '../hooks/useModelPricingEditorState';

const { Text } = Typography;

/**
 * 视频计费矩阵编辑器。受控组件——不自带保存按钮，由 ModelPricingEditor 的
 * handleSubmit 统一写 VideoPricingConfig，保证矩阵与预扣锚点一次保存、一起校验。
 *
 * allowTokenMode=false 时禁用 token 选项——对应「缺预扣锚点，且界面上补不了」的模型
 * （tiered_expr 不渲染价格输入框）。判据是 canUseTokenVideoMatrix，不要在这里重新
 * 推导。用 disabled 而不是从列表里摘掉，是为了让历史数据里已经是 token 的配置仍然
 * 显示得出来，只是切不回去。完整状态空间见
 * useModelPricingEditorState.js 的 isVideoMatrixMissingAnchor 上方。
 */
export default function VideoMatrixEditor({
  sourceCurrency = 'CNY',
  value,
  onChange,
  allowTokenMode = true,
  resolutionOptions = [],
  modelName = '',
  t,
}) {
  const patch = (next) => onChange({ ...value, ...next });

  // 与 PriceInput / handleNumericFieldChange 同一条过滤规则：非法字符根本进不了
  // state。不拦的话 serializeVideoMatrix 会把 Number() 解析不出的格子静默丢掉
  // （"1,2" / "abc" 都会），保存照样成功，运营以为价格存进去了，实际那一格
  // 压根没写进 VideoPricingConfig。
  const updateCell = (resolution, col, cellValue) => {
    if (!NUMERIC_INPUT_REGEX.test(cellValue)) {
      return;
    }
    onChange({
      ...value,
      cells: { ...value.cells, [videoCellKey(resolution, col)]: cellValue },
    });
  };

  const updatePerImageTier = (index, field, nextValue) => {
    if (!NUMERIC_INPUT_REGEX.test(nextValue)) return;
    const rows = [...(value.perImageTiers || [])];
    rows[index] = { ...rows[index], [field]: nextValue };
    patch({ perImageTiers: rows });
  };

  if (value.mode === VIDEO_MODE_PER_IMAGE) {
    const rows = value.perImageTiers?.length
      ? value.perImageTiers
      : [{ maxPixelsMP: '', price: '' }];
    return (
      <div>
        <div
          style={{
            display: 'flex',
            gap: 8,
            alignItems: 'center',
            marginBottom: 12,
            flexWrap: 'wrap',
          }}
        >
          <Select
            value={value.mode}
            onChange={(v) => patch({ mode: v })}
            optionList={[
              {
                label: t('按 Token'),
                value: VIDEO_MODE_TOKEN,
                disabled: !allowTokenMode,
              },
              { label: t('按次'), value: VIDEO_MODE_PER_CALL },
              { label: t('按秒'), value: VIDEO_MODE_PER_SECOND },
              { label: t('按张（图片）'), value: VIDEO_MODE_PER_IMAGE },
            ]}
            style={{ width: 130, flexShrink: 0 }}
          />
          <Text type='tertiary' size='small'>
            {t('像素上限按 MP 输入，例如 2.61 会保存为 2610000；单价单位：{{currency}} / 张', {
              currency: sourceCurrency,
            })}
          </Text>
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          {rows.map((row, index) => (
            <div
              key={index}
              style={{
                display: 'grid',
                gridTemplateColumns: '1fr 1fr auto',
                gap: 8,
                alignItems: 'center',
              }}
            >
              <Input
                value={row.maxPixelsMP ?? ''}
                onChange={(v) => updatePerImageTier(index, 'maxPixelsMP', v)}
                placeholder={t('像素上限，如 2.61')}
                suffix='MP'
                size='small'
              />
              <Input
                value={row.price ?? ''}
                onChange={(v) => updatePerImageTier(index, 'price', v)}
                placeholder={t('单价')}
                prefix={sourceCurrency === 'USD' ? '$' : '¥'}
                suffix={t('/ 张')}
                size='small'
              />
              <Button
                icon={<IconDelete />}
                type='danger'
                theme='borderless'
                size='small'
                disabled={rows.length <= 1}
                onClick={() =>
                  patch({ perImageTiers: rows.filter((_, i) => i !== index) })
                }
              />
            </div>
          ))}
          <div>
            <Button
              icon={<IconPlus />}
              size='small'
              theme='borderless'
              onClick={() =>
                patch({
                  perImageTiers: [...rows, { maxPixelsMP: '', price: '' }],
                })
              }
            >
              {t('添加档位')}
            </Button>
          </div>
          <div style={{ maxWidth: 360 }}>
            <Text size='small' style={{ color: 'var(--semi-color-text-2)' }}>
              {t('参考图单价')}
            </Text>
            <Input
              value={value.perImageInputPrice ?? ''}
              onChange={(v) => {
                if (NUMERIC_INPUT_REGEX.test(v)) {
                  patch({ perImageInputPrice: v });
                }
              }}
              placeholder='0'
              prefix={sourceCurrency === 'USD' ? '$' : '¥'}
              suffix={t('/ 张')}
              size='small'
              style={{ marginTop: 2 }}
            />
          </div>
          <Text type='tertiary' size='small'>
            {t('像素上限需逐档严格递增；输入乱序保存时会自动按像素排序。')}
          </Text>
        </div>
      </div>
    );
  }

  let cols;
  if (value.mode === VIDEO_MODE_TOKEN) {
    cols = [
      { key: VIDEO_COL_WITHOUT_VIDEO, label: t('输入不含视频') },
      { key: VIDEO_COL_WITH_VIDEO, label: t('输入包含视频') },
    ];
  } else if (value.mode === VIDEO_MODE_PER_SECOND) {
    // 一维表：每个分辨率只有一个每秒单价。列名是虚拟的，序列化时会被拍平。
    cols = [{ key: VIDEO_COL_PER_SECOND, label: t('每秒单价') }];
  } else {
    cols = (value.seconds || []).map((s) => ({
      key: String(s),
      label: `${s} ${t('秒')}`,
    }));
  }

  const columns = [
    {
      title: t('分辨率'),
      dataIndex: 'resolution',
      width: 110,
      render: (v) => <Text strong>{v}</Text>,
    },
    ...cols.map((col) => ({
      title: col.label,
      dataIndex: col.key,
      render: (_, record) => (
        <Input
          value={value.cells?.[videoCellKey(record.resolution, col.key)] ?? ''}
          onChange={(v) => updateCell(record.resolution, col.key, v)}
          placeholder={t('留空即不配置')}
          prefix={sourceCurrency === 'USD' ? '$' : '¥'}
          size='small'
        />
      ),
    })),
  ];

  const enableEstimate = (checked) => {
    if (!checked) {
      patch({ estimateEnabled: false });
      return;
    }
    const lower = String(modelName || '').toLowerCase();
    const is26 = lower.includes('seedance-2-6') || lower.includes('seedance-2.6');
    const is25 = lower.includes('seedance-2-5') || lower.includes('seedance-2.5');
    const is26Flash = is26 && lower.includes('flash');
    patch({
      estimateEnabled: true,
      estimateMaxOutputSeconds: value.estimateMaxOutputSeconds || (is25 || is26 ? '30' : '15'),
      estimateMaxReferenceVideoSeconds: value.estimateMaxReferenceVideoSeconds || (is25 || is26 ? '30' : '15'),
      estimatePixelProfile: value.estimatePixelProfile || (is26Flash ? 'seedance_2_6_flash' : is26 ? 'seedance_2_6' : is25 ? 'seedance_2_5' : 'seedance_2_0'),
    });
  };

  const estimateSection = value.mode === VIDEO_MODE_TOKEN && (
    <div style={{ marginTop: 14, padding: 10, border: '1px solid var(--semi-color-border)', borderRadius: 6 }}>
      <div style={{ display: 'flex', gap: 12, alignItems: 'center', flexWrap: 'wrap' }}>
        <Text strong>{t('预扣估算')}</Text>
        <Switch checked={Boolean(value.estimateEnabled)} onChange={enableEstimate} aria-label={t('启用预扣估算')} />
        <Text type='tertiary' size='small'>{t('启用')}</Text>
      </div>
      {value.estimateEnabled && (
        <div style={{ display: 'flex', gap: 8, marginTop: 8, flexWrap: 'wrap' }}>
          <div><Text size='small' type='tertiary'>{t('最长输出秒数')}</Text><Input value={value.estimateMaxOutputSeconds ?? ''} onChange={(v) => /^\d*$/.test(v) && patch({ estimateMaxOutputSeconds: v })} placeholder='30' suffix='s' style={{ width: 150 }} size='small' /></div>
          <div><Text size='small' type='tertiary'>{t('参考视频最长总秒数')}</Text><Input value={value.estimateMaxReferenceVideoSeconds ?? ''} onChange={(v) => /^\d*$/.test(v) && patch({ estimateMaxReferenceVideoSeconds: v })} placeholder='30' suffix='s' style={{ width: 180 }} size='small' /></div>
          <div><Text size='small' type='tertiary'>{t('像素规格')}</Text><Select value={value.estimatePixelProfile || 'seedance_2_0'} onChange={(v) => patch({ estimatePixelProfile: v })} optionList={[{ label: 'Seedance 2.6', value: 'seedance_2_6' }, { label: 'Seedance 2.6 Flash', value: 'seedance_2_6_flash' }, { label: 'Seedance 2.5', value: 'seedance_2_5' }, { label: 'Seedance 2.0', value: 'seedance_2_0' }]} style={{ width: 150 }} size='small' /></div>
        </div>
      )}
      <Text type='tertiary' size='small' style={{ display: 'block', marginTop: 6 }}>
        {t('预扣按 (输入视频秒+输出秒)×宽×高×24/1024 估算 tokens 并乘矩阵单价；结算按上游实际 token 多退少补。')}
      </Text>
    </div>
  );

  return (
    <div>
      <div
        style={{
          display: 'flex',
          gap: 8,
          alignItems: 'center',
          marginBottom: 12,
          flexWrap: 'wrap',
        }}
      >
        <Select
          value={value.mode}
          onChange={(v) => patch({ mode: v })}
          optionList={[
            {
              label: t('按 Token'),
              value: VIDEO_MODE_TOKEN,
              disabled: !allowTokenMode,
            },
            { label: t('按次'), value: VIDEO_MODE_PER_CALL },
            { label: t('按秒'), value: VIDEO_MODE_PER_SECOND },
            { label: t('按张（图片）'), value: VIDEO_MODE_PER_IMAGE },
          ]}
          style={{ width: 130, flexShrink: 0 }}
        />
        <Select
          multiple
          filter
          allowCreate
          value={value.resolutions}
          optionList={resolutionOptions.map((r) => ({ label: r, value: r }))}
          onChange={(v) => patch({ resolutions: v })}
          placeholder={t('分辨率，如 720p；填 * 作为兜底行')}
          style={{ flex: 1, minWidth: 200 }}
        />
        {value.mode === VIDEO_MODE_PER_CALL && (
          <Select
            multiple
            filter
            allowCreate
            value={value.seconds}
            optionList={VIDEO_DEFAULT_SECONDS.map((s) => ({
              label: s,
              value: s,
            }))}
            onChange={(v) => patch({ seconds: v })}
            placeholder={t('秒数，如 5')}
            style={{ flex: 1, minWidth: 160 }}
          />
        )}
      </div>

      <Text type='tertiary' size='small'>
        {value.mode === VIDEO_MODE_TOKEN
          ? t('单位：{{currency}} / 百万 tokens', { currency: sourceCurrency })
          : value.mode === VIDEO_MODE_PER_SECOND
            ? t('单位：{{currency}} / 秒，实收 = 单价 × 本次时长', { currency: sourceCurrency })
            : t('单位：{{currency}} / 次', { currency: sourceCurrency })}
      </Text>

      {estimateSection}

      <div style={{ marginTop: 8 }}>
        <Table
          size='small'
          pagination={false}
          columns={columns}
          dataSource={(value.resolutions || []).map((r) => ({
            key: r,
            resolution: r,
          }))}
          empty={<Text type='tertiary'>{t('请先添加分辨率')}</Text>}
        />
      </div>
    </div>
  );
}
