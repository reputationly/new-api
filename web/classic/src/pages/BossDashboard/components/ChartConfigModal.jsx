import React, {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  Banner,
  Button,
  Input,
  Modal,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { ShieldCheck } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../helpers';
import {
  CHART_COLOR_META,
  CHART_NAME_MAX_LENGTH,
  CHART_TITLE_MAX_LENGTH,
  getSourceLabel,
  toChartConfigPayload,
  validateChartDraft,
} from '../chartConfig';
import { buildChartYAxis, formatChartDate } from '../chartData';
import ConsumptionChart from './ConsumptionChart';

const { Text } = Typography;

const EMPTY_DRAFT = { title: '', series: [] };
const PREVIEW_DAY_COUNT = 3;

export default function ChartConfigModal({
  visible,
  onClose,
  onSaved,
  rows = [],
  viewMode = '3d',
}) {
  const { t } = useTranslation();
  const requestSeq = useRef(0);
  const [loading, setLoading] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [saving, setSaving] = useState(false);
  const [draft, setDraft] = useState(EMPTY_DRAFT);
  const [sourceOptions, setSourceOptions] = useState([]);

  const loadConfig = useCallback(async () => {
    const seq = ++requestSeq.current;
    setLoading(true);
    setLoadError('');
    setLoaded(false);
    try {
      const res = await API.get('/api/boss-dashboard/chart-config');
      if (seq !== requestSeq.current) return;
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('加载图表配置失败'));
      }
      const payload = res.data.data || {};
      setDraft({
        title: payload.title || '',
        series: Array.isArray(payload.series) ? payload.series : [],
      });
      setSourceOptions(
        Array.isArray(payload.source_options) ? payload.source_options : [],
      );
      setLoaded(true);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      setLoadError(err?.message || t('加载图表配置失败'));
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    if (!visible) return;
    setDraft(EMPTY_DRAFT);
    setSourceOptions([]);
    loadConfig();
  }, [visible, loadConfig]);

  const validation = useMemo(
    () => validateChartDraft(draft, sourceOptions, t),
    [draft, sourceOptions, t],
  );

  const previewRows = rows.slice(-PREVIEW_DAY_COUNT);
  const titleLength = Array.from(String(draft.title || '')).length;
  const previewUnit =
    previewRows.length > 0
      ? buildChartYAxis(
          previewRows,
          draft.series,
          viewMode === '3d' ? 1.2 : 1.05,
        ).unit.suffix
      : '万';
  const previewRange =
    previewRows.length > 0
      ? `${formatChartDate(previewRows[0].date)}${
          previewRows.length > 1
            ? ` – ${formatChartDate(previewRows[previewRows.length - 1].date)}`
            : ''
        } · ${t('单位：{{unit}} Token', { unit: previewUnit })}`
      : '';

  const updateTitle = (value) => {
    setDraft((prev) => ({ ...prev, title: value }));
  };

  const updateSeries = (color, patch) => {
    setDraft((prev) => ({
      ...prev,
      series: prev.series.map((series) =>
        series.color === color ? { ...series, ...patch } : series,
      ),
    }));
  };

  const close = () => {
    if (saving) return;
    onClose?.();
  };

  const save = async () => {
    if (loading || !loaded || loadError || saving || !validation.valid) {
      return;
    }
    setSaving(true);
    try {
      const payload = toChartConfigPayload(draft);
      const res = await API.put('/api/boss-dashboard/chart-config', payload);
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('保存失败'));
      }
      const saved = res.data.data || {};
      showSuccess(t('图表配置已保存'));
      onSaved?.({
        title: saved.title ?? payload.title,
        series: saved.series ?? payload.series,
        sourceOptions: saved.source_options ?? sourceOptions,
      });
      onClose?.();
    } catch (err) {
      showError(err?.message || t('保存失败'));
    } finally {
      setSaving(false);
    }
  };

  const footer = (
    <div className='flex flex-wrap items-center justify-between gap-3'>
      <Text type='tertiary' size='small'>
        {t('仅管理员可修改，保存后立即生效')}
      </Text>
      <Space>
        <Button onClick={close} disabled={saving}>
          {t('取消')}
        </Button>
        <Button
          type='primary'
          loading={saving}
          disabled={
            loading || !loaded || Boolean(loadError) || !validation.valid
          }
          onClick={save}
        >
          {t('保存配置')}
        </Button>
      </Space>
    </div>
  );

  return (
    <Modal
      title={t('图表配置')}
      visible={visible}
      onCancel={close}
      width={1040}
      footer={footer}
      bodyStyle={{ maxHeight: 'calc(100vh - 220px)', overflowY: 'auto' }}
    >
      <div className='space-y-3'>
        <Text type='tertiary'>
          {t(
            '配置图表标题、图例名称与取数来源；对所有管理员生效，图表跟随看板日期范围。',
          )}
        </Text>

        {loadError && (
          <Banner
            type='danger'
            closeIcon={null}
            fullMode={false}
            description={
              <div className='flex flex-wrap items-center gap-2'>
                <span>
                  {t('加载图表配置失败：{{message}}', {
                    message: loadError,
                  })}
                </span>
                <Button size='small' onClick={loadConfig}>
                  {t('重试')}
                </Button>
              </div>
            }
          />
        )}

        {loading && (
          <div className='py-12 text-center'>
            <Text type='tertiary'>{t('正在加载图表配置…')}</Text>
          </div>
        )}

        {loaded && !loading && !loadError && (
          <div className='grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_300px]'>
            <div className='min-w-0'>
              <div className='mb-1.5 flex items-center justify-between gap-3'>
                <Text strong>{t('图表大标题')}</Text>
                <span className='text-[11px] text-semi-color-text-3'>
                  {titleLength}/{CHART_TITLE_MAX_LENGTH}
                </span>
              </div>
              <Input
                value={draft.title}
                maxLength={CHART_TITLE_MAX_LENGTH}
                placeholder={t('请输入图表大标题')}
                onChange={updateTitle}
                aria-label={t('图表大标题')}
              />
              <div className='mt-1.5 text-xs text-semi-color-text-3'>
                {t('展示在图表卡片左上角。标题不会自动随日期范围变化。')}
              </div>

              <div className='mb-2 mt-4 flex flex-wrap items-baseline justify-between gap-2'>
                <Text strong>{t('图例与数据源')}</Text>
                <Text type='tertiary' size='small'>
                  {t('同一数据源只能使用一次')}
                </Text>
              </div>

              <div className='overflow-x-auto'>
                <div className='min-w-[500px]'>
                  <div className='grid grid-cols-[54px_minmax(0,1fr)_minmax(0,1.05fr)_40px] items-center gap-2 px-3 pb-1.5 text-[11px] text-semi-color-text-3'>
                    <span>{t('颜色')}</span>
                    <span>{t('显示名称')}</span>
                    <span>{t('数据源')}</span>
                    <span className='text-center'>{t('显示')}</span>
                  </div>
                  <div className='overflow-hidden rounded-xl border border-semi-color-border'>
                    {draft.series.map((series) => {
                      const meta = CHART_COLOR_META.find(
                        (item) => item.key === series.color,
                      ) || { label: series.color, hex: '#9ca3af' };
                      return (
                        <div
                          key={series.color}
                          className={`grid grid-cols-[54px_minmax(0,1fr)_minmax(0,1.05fr)_40px] items-center gap-2 border-b border-semi-color-border px-3 py-2 last:border-b-0 ${
                            series.enabled ? '' : 'opacity-60'
                          }`}
                        >
                          <div className='flex items-center gap-1.5 text-xs text-semi-color-text-2'>
                            <span
                              className='h-2.5 w-2.5 flex-shrink-0 rounded-[3px]'
                              style={{ background: meta.hex }}
                            />
                            <span>{t(meta.label)}</span>
                          </div>
                          <Input
                            size='small'
                            value={series.name}
                            maxLength={CHART_NAME_MAX_LENGTH}
                            placeholder={t('默认：{{name}}', {
                              name: getSourceLabel(
                                series.source,
                                sourceOptions,
                              ),
                            })}
                            onChange={(value) =>
                              updateSeries(series.color, { name: value })
                            }
                            aria-label={t('{{color}}图例的显示名称', {
                              color: t(meta.label),
                            })}
                          />
                          <Select
                            size='small'
                            value={series.source}
                            optionList={sourceOptions.map((option) => ({
                              value: option.value,
                              label: option.label,
                            }))}
                            onChange={(value) =>
                              updateSeries(series.color, { source: value })
                            }
                            style={{ width: '100%' }}
                            aria-label={t('{{color}}图例的数据源', {
                              color: t(meta.label),
                            })}
                          />
                          <div className='flex justify-center'>
                            <Switch
                              size='small'
                              checked={series.enabled}
                              onChange={(checked) =>
                                updateSeries(series.color, {
                                  enabled: checked,
                                })
                              }
                              aria-label={t('显示{{color}}图例', {
                                color: t(meta.label),
                              })}
                            />
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              </div>

              {validation.messages.length > 0 && (
                <Banner
                  className='mt-3'
                  type='danger'
                  closeIcon={null}
                  fullMode={false}
                  description={validation.messages.join(' ')}
                />
              )}

              <div className='mt-3 rounded-xl border border-semi-color-border bg-semi-color-fill-0 px-3 py-2.5 text-xs leading-5 text-semi-color-text-2'>
                {t(
                  '显示名称只影响图例和悬浮提示，不会改变统计口径。留空时使用所选数据源的默认名称。',
                )}
              </div>
            </div>

            <aside className='min-w-0 border-t border-semi-color-border pt-4 lg:border-l lg:border-t-0 lg:pl-5 lg:pt-0'>
              <div className='mb-2 flex items-center justify-between gap-2'>
                <Text strong>{t('实时预览')}</Text>
                <Tag size='small' color='purple'>
                  {viewMode === '3d' ? t('3D 预览') : t('2D 预览')}
                </Tag>
              </div>

              <div className='rounded-xl border border-semi-color-border bg-semi-color-fill-0 p-4'>
                <div className='break-words text-sm font-semibold leading-5 text-semi-color-text-0'>
                  {draft.title.trim() || t('近期token消耗')}
                </div>
                <div className='mt-3'>
                  <ConsumptionChart
                    rows={previewRows}
                    series={draft.series}
                    sourceOptions={sourceOptions}
                    viewMode={viewMode}
                    preview
                  />
                </div>
                {previewRange && (
                  <div className='mt-1 text-[10px] leading-4 text-semi-color-text-3'>
                    {previewRange}
                  </div>
                )}
                {!previewRange && (
                  <div className='mt-2 text-[10px] leading-4 text-semi-color-text-3'>
                    {t('暂无预览数据')}
                  </div>
                )}
              </div>

              <div className='mt-4 px-0.5'>
                <div className='flex items-center gap-1.5 text-xs font-medium text-semi-color-text-1'>
                  <ShieldCheck size={14} className='text-semi-color-primary' />
                  {t('数据源来自看板指标枚举')}
                </div>
                <p className='mb-0 mt-1 text-[11px] leading-5 text-semi-color-text-3'>
                  {t(
                    '下拉选项由看板统一维护，不是自由文本；「全量（去重后）」是看板合计，可与其他来源同时展示。',
                  )}
                </p>
                <div className='mt-2 flex flex-wrap gap-1'>
                  {sourceOptions.map((option) => (
                    <code
                      key={option.value}
                      className='rounded border border-semi-color-border bg-semi-color-fill-0 px-1.5 py-0.5 text-[10px] text-semi-color-text-3'
                    >
                      {option.value}
                    </code>
                  ))}
                </div>
              </div>
            </aside>
          </div>
        )}
      </div>
    </Modal>
  );
}
