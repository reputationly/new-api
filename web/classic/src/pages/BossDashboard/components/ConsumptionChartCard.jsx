import React from 'react';
import { Button, Card } from '@douyinfe/semi-ui';
import { SlidersHorizontal } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { CHART_VIEW_3D, CHART_VIEW_MODES } from '../chartConfig';
import ConsumptionChart from './ConsumptionChart';

export default function ConsumptionChartCard({
  title,
  series,
  sourceOptions,
  rows,
  viewMode,
  onChangeViewMode,
  onOpenConfig,
}) {
  const { t } = useTranslation();
  const hasIncompleteTotals = rows.some(
    (row) => row.missing?.total === true || row.totalMissing === true,
  );

  return (
    <Card className='!rounded-xl' bodyStyle={{ padding: 0 }}>
      <div className='flex flex-wrap items-start justify-between gap-4 px-5 pb-2 pt-4 sm:px-6'>
        <div className='min-w-0'>
          <h2 className='m-0 break-words text-[17px] font-semibold leading-7 text-semi-color-text-0'>
            {title || t('近期token消耗')}
          </h2>
          <p className='mb-0 mt-0.5 text-xs text-semi-color-text-3'>
            {t('随页面日期筛选 · 悬停查看每日数值')}
          </p>
        </div>

        <div className='flex flex-wrap items-center gap-2'>
          <div
            role='group'
            aria-label={t('图表视图')}
            className='inline-flex h-8 items-center rounded-lg border border-semi-color-border bg-semi-color-fill-0 p-0.5'
          >
            {CHART_VIEW_MODES.map((mode) => {
              const active = viewMode === mode.value;
              return (
                <button
                  key={mode.value}
                  type='button'
                  aria-pressed={active}
                  onClick={() => onChangeViewMode?.(mode.value)}
                  className={`h-7 min-w-9 rounded-md px-2 text-xs font-medium transition-colors ${
                    active
                      ? 'bg-semi-color-bg-2 text-semi-color-primary shadow-sm'
                      : 'text-semi-color-text-2 hover:text-semi-color-text-0'
                  }`}
                >
                  {mode.label}
                </button>
              );
            })}
          </div>

          <Button
            size='small'
            type='tertiary'
            icon={<SlidersHorizontal size={14} />}
            onClick={onOpenConfig}
          >
            {t('图表配置')}
          </Button>
        </div>
      </div>

      <div className='px-4 pb-3 sm:px-6'>
        <ConsumptionChart
          rows={rows}
          series={series}
          sourceOptions={sourceOptions}
          viewMode={viewMode}
        />
      </div>

      <div className='flex flex-wrap items-start justify-between gap-2 px-5 pb-3 text-[11px] leading-5 text-semi-color-text-3 sm:px-6'>
        {hasIncompleteTotals && (
          <span style={{ color: 'var(--semi-color-warning)' }}>
            {t(
              '部分日期数据不完整：缺数系列与「全量」不绘制，详见上方按日表格。',
            )}
          </span>
        )}
        <span className='ml-auto text-right'>
          {viewMode === CHART_VIEW_3D
            ? t(
                '3D 视角用于增强层次感，精确数值请以柱顶标签、悬浮提示和上方表格为准',
              )
            : t('精确数值请以悬浮提示和上方表格为准')}
        </span>
      </div>
    </Card>
  );
}
