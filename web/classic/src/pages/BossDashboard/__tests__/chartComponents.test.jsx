import React from 'react';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import ConsumptionChart, {
  getStickyYAxisTicks,
} from '../components/ConsumptionChart';
import ConsumptionChartCard from '../components/ConsumptionChartCard';
import { buildChartYAxis } from '../chartData';

const sourceOptions = [
  { value: 'maas', label: 'MaaS平台（已排除火山）' },
  { value: 'silicon', label: '910B硅基流动' },
  { value: 'volcano', label: '火山引擎' },
  { value: 'total', label: '全量（去重后）' },
];

const series = [
  { color: 'purple', enabled: true, name: '超算二期', source: 'maas' },
  { color: 'blue', enabled: true, name: '智算三期', source: 'silicon' },
  { color: 'teal', enabled: true, name: '转售 token', source: 'volcano' },
  { color: 'orange', enabled: true, name: '全量', source: 'total' },
];

const rows = ['2026-12-25', '2026-12-26', '2026-12-27'].map((date, index) => {
  const maas = (index + 1) * 10000;
  const silicon = (index + 2) * 10000;
  const volcano = (index + 3) * 10000;
  return {
    date,
    values: {
      maas,
      silicon,
      volcano,
      total: maas + silicon + volcano,
    },
  };
});

describe('按日消耗图表', () => {
  it('3D 与 2D 都渲染四系列柱体和图例', () => {
    const { container, rerender } = render(
      <ConsumptionChart
        rows={rows}
        series={series}
        sourceOptions={sourceOptions}
        viewMode='3d'
      />,
    );
    expect(container.querySelectorAll('[data-chart-bar="3d"]')).toHaveLength(
      12,
    );
    expect(screen.getAllByText('超算二期').length).toBeGreaterThan(0);
    expect(screen.getAllByText('全量').length).toBeGreaterThan(0);

    rerender(
      <ConsumptionChart
        rows={rows}
        series={series}
        sourceOptions={sourceOptions}
        viewMode='2d'
      />,
    );
    expect(container.querySelectorAll('[data-chart-bar="2d"]')).toHaveLength(
      12,
    );
    expect(container.querySelectorAll('[data-chart-bar="3d"]')).toHaveLength(0);
  });

  it('隐藏图例后不画对应数据，缺失值不画成零柱', () => {
    const hiddenBlue = series.map((item) =>
      item.color === 'blue' ? { ...item, enabled: false } : item,
    );
    const rowsWithGap = rows.map((row, index) =>
      index === 0
        ? {
            ...row,
            values: { ...row.values, silicon: null, volcano: null },
          }
        : row,
    );
    const { container } = render(
      <ConsumptionChart
        rows={rowsWithGap}
        series={hiddenBlue}
        sourceOptions={sourceOptions}
        viewMode='2d'
      />,
    );
    // 蓝色关闭；第一天硅基缺失；三天仍有全量、超算二期，另外两天有转售 token。
    expect(container.querySelectorAll('[data-chart-bar="2d"]')).toHaveLength(8);
  });

  it('卡片提供 2D/3D 切换和配置入口', () => {
    const onChangeViewMode = vi.fn();
    const onOpenConfig = vi.fn();
    render(
      <ConsumptionChartCard
        title='近期token消耗'
        series={series}
        sourceOptions={sourceOptions}
        rows={rows}
        viewMode='3d'
        onChangeViewMode={onChangeViewMode}
        onOpenConfig={onOpenConfig}
      />,
    );

    const twoD = screen.getByRole('button', { name: '2D' });
    const threeD = screen.getByRole('button', { name: '3D' });
    expect(threeD).toHaveAttribute('aria-pressed', 'true');
    expect(twoD).toHaveAttribute('aria-pressed', 'false');

    fireEvent.click(twoD);
    expect(onChangeViewMode).toHaveBeenCalledWith('2d');

    fireEvent.click(screen.getByRole('button', { name: '图表配置' }));
    expect(onOpenConfig).toHaveBeenCalledTimes(1);
  });

  it('存在不完整的全量日期时显示常驻说明', () => {
    const incompleteRows = rows.map((row, index) =>
      index === 0 ? { ...row, missing: { ...row.missing, total: true } } : row,
    );
    render(
      <ConsumptionChartCard
        title='近期token消耗'
        series={series}
        sourceOptions={sourceOptions}
        rows={incompleteRows}
        viewMode='3d'
        onChangeViewMode={vi.fn()}
        onOpenConfig={vi.fn()}
      />,
    );
    expect(
      screen.getByText(
        '部分日期数据不完整：缺数系列与「全量」不绘制，详见上方按日表格。',
      ),
    ).toBeInTheDocument();
  });

  it('92 天 3D 柱体、深度面和背墙都在画布内', () => {
    const longRows = Array.from({ length: 92 }, (_, index) => {
      const date = new Date(Date.UTC(2026, 9, 1 + index))
        .toISOString()
        .slice(0, 10);
      const maas = 120_000_000;
      const silicon = 80_000_000;
      const volcano = 150_000_000;
      return {
        date,
        values: {
          maas,
          silicon,
          volcano,
          total: maas + silicon + volcano,
        },
      };
    });
    const { container } = render(
      <ConsumptionChart
        rows={longRows}
        series={series}
        sourceOptions={sourceOptions}
        viewMode='3d'
      />,
    );

    const bars = [...container.querySelectorAll('[data-chart-bar="3d"]')];
    expect(bars).toHaveLength(92 * 4);
    bars.forEach((bar) => {
      expect(Number(bar.getAttribute('y'))).toBeGreaterThanOrEqual(0);
    });
    [...container.querySelectorAll('polygon[data-chart-day]')].forEach(
      (face) => {
        face
          .getAttribute('points')
          .trim()
          .split(/\s+/)
          .forEach((pair) => {
            expect(Number(pair.split(',')[1])).toBeGreaterThanOrEqual(0);
          });
      },
    );
    [
      container.querySelector('[data-chart-backwall]'),
      container.querySelector('[data-chart-floor]'),
    ]
      .filter(Boolean)
      .forEach((plane) => {
        plane
          .getAttribute('points')
          .trim()
          .split(/\s+/)
          .forEach((pair) => {
            expect(Number(pair.split(',')[1])).toBeGreaterThanOrEqual(0);
          });
      });
    expect(
      container.querySelectorAll('[data-chart-value-label="3d"]'),
    ).toHaveLength(0);
  });

  it('亿级数据切换到亿单位，3D 标签使用紧凑格式', () => {
    const largeRows = rows.map((row) => ({
      date: row.date,
      values: {
        maas: 2_500_000_000,
        silicon: 1_000_000_000,
        volcano: 1_500_000_000,
        total: 5_000_000_000,
      },
    }));
    const { container } = render(
      <ConsumptionChart
        rows={largeRows}
        series={series}
        sourceOptions={sourceOptions}
        viewMode='3d'
      />,
    );
    const texts = [...container.querySelectorAll('text')].map(
      (node) => node.textContent,
    );
    expect(texts).toContain('60亿');
    expect(texts.some((text) => text.includes('250000万'))).toBe(false);
    const labels = [
      ...container.querySelectorAll('[data-chart-value-label="3d"]'),
    ];
    expect(labels.map((label) => label.textContent)).toEqual(
      expect.arrayContaining(['25.00亿', '10.00亿', '15.00亿', '50.00亿']),
    );
  });

  it('大总量下小来源仍按紧凑格式显示，不会变成 0.00', () => {
    const mixedRows = [
      {
        date: '2026-12-27',
        values: {
          maas: 2_000_000_000,
          silicon: 123_456,
          volcano: 0,
          total: 2_000_123_456,
        },
      },
    ];
    const { container, unmount } = render(
      <ConsumptionChart
        rows={mixedRows}
        series={series}
        sourceOptions={sourceOptions}
        viewMode='3d'
      />,
    );
    const threeDLabels = [
      ...container.querySelectorAll('[data-chart-value-label="3d"]'),
    ].map((label) => label.textContent);
    expect(threeDLabels).toEqual(
      expect.arrayContaining(['20.00亿', '12.35万']),
    );
    expect(threeDLabels).not.toContain('0.00');
    unmount();

    const twoSeries = series.filter((item) =>
      ['purple', 'blue'].includes(item.color),
    );
    const twoD = render(
      <ConsumptionChart
        rows={mixedRows}
        series={twoSeries}
        sourceOptions={sourceOptions}
        viewMode='2d'
      />,
    );
    const twoDLabels = [
      ...twoD.container.querySelectorAll('[data-chart-value-label="2d"]'),
    ].map((label) => label.textContent);
    expect(twoDLabels).toEqual(expect.arrayContaining(['20.00亿', '12.35万']));
    expect(twoDLabels).not.toContain('0.00');
  });

  it('固定 Y 轴刻度始终落在画布内', () => {
    const longRows = Array.from({ length: 92 }, (_, index) => ({
      date: `2026-10-${String((index % 28) + 1).padStart(2, '0')}`,
      values: {
        maas: 120_000_000,
        silicon: 80_000_000,
        volcano: 150_000_000,
        total: 350_000_000,
      },
    }));
    const axis = buildChartYAxis(longRows, series, 1.2);
    ['2d', '3d'].forEach((viewMode) => {
      const height = viewMode === '3d' ? 432 : 350;
      const ticks = getStickyYAxisTicks({
        viewMode,
        dayCount: longRows.length,
        seriesCount: series.length,
        axis,
        height,
        scrollLeft: viewMode === '3d' ? 5000 : 1200,
      });
      expect(ticks.length).toBe(axis.ticks.length);
      ticks.forEach(({ y }) => {
        expect(y).toBeGreaterThanOrEqual(0);
        expect(y).toBeLessThanOrEqual(height);
      });
    });
  });
});
