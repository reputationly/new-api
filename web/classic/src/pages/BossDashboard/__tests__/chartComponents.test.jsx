import React from 'react';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import ConsumptionChart from '../components/ConsumptionChart';
import ConsumptionChartCard from '../components/ConsumptionChartCard';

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
});
