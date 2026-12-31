import { describe, expect, it } from 'vitest';
import {
  buildChartRows,
  buildChartYAxis,
  buildNiceYAxis,
  formatChartDate,
  formatChartDateFull,
  formatWanTick,
  formatWanValue,
  getChartCanvasWidth,
  getWeekday,
  isChartScrollable,
  WAN,
} from '../chartData';

describe('图表按日数据', () => {
  it('按日期升序并保留硅基/T+1 的缺失态', () => {
    const rows = buildChartRows([
      {
        date: '2026-12-27',
        newApiTokens: 100,
        siliconTokens: 50,
        siliconSynced: false,
        volcanoTokens: 20,
        volcanoDeferred: true,
        totalTokens: 170,
      },
      {
        date: '2026-12-26',
        newApiTokens: 200,
        siliconTokens: 80,
        siliconSynced: true,
        volcanoTokens: 30,
        volcanoDeferred: false,
        totalTokens: 310,
      },
    ]);

    expect(rows.map((row) => row.date)).toEqual(['2026-12-26', '2026-12-27']);
    expect(rows[1].values).toEqual({
      maas: 100,
      silicon: null,
      volcano: null,
      total: 170,
    });
    expect(rows[0].values.silicon).toBe(80);
  });

  it('缺少 totalTokens 时按三个来源相加', () => {
    const rows = buildChartRows([
      {
        date: '2026-12-25',
        newApiTokens: 2,
        siliconTokens: 3,
        volcanoTokens: 5,
      },
    ]);
    expect(rows[0].values.total).toBe(10);
  });
});

describe('图表刻度与尺寸', () => {
  it('数据最大值 313.69 万时，5 个目标刻度能落在 350 万以内', () => {
    const axis = buildNiceYAxis(313.69);
    expect(axis.max).toBe(350);
    expect(axis.ticks[0]).toBe(0);
    expect(axis.ticks[axis.ticks.length - 1]).toBe(350);
  });

  it('3D 给后排柱顶与标签留出余量，2D 只留较小余量', () => {
    const series = [{ source: 'maas', enabled: true }];
    const rows = [{ values: { maas: 3136900 } }];
    expect(buildChartYAxis(rows, series, 1.2).max).toBe(400);
    expect(buildChartYAxis(rows, series, 1.05).max).toBe(350);
  });

  it('没有数据时不产生非法刻度', () => {
    const axis = buildNiceYAxis(0);
    expect(axis.max).toBeGreaterThan(0);
    expect(axis.ticks.every(Number.isFinite)).toBe(true);
  });

  it('超过阈值才横向滚动', () => {
    expect(getChartCanvasWidth('3d', 7)).toBe(1160);
    expect(getChartCanvasWidth('3d', 8)).toBe(1288);
    expect(getChartCanvasWidth('2d', 10)).toBe(1100);
    expect(getChartCanvasWidth('2d', 11)).toBe(1120);
    expect(isChartScrollable('3d', 7)).toBe(false);
    expect(isChartScrollable('3d', 8)).toBe(true);
    expect(isChartScrollable('2d', 10)).toBe(false);
    expect(isChartScrollable('2d', 11)).toBe(true);
    expect(getChartCanvasWidth('3d', 7, true)).toBe(300);
  });
});

describe('图表格式化', () => {
  it('Token 与万单位格式稳定', () => {
    expect(formatWanValue(782100)).toBe('78.21');
    expect(formatWanValue(0)).toBe('0.00');
    expect(formatWanTick(50)).toBe('50万');
    expect(formatWanTick(0)).toBe('0');
    expect(formatWanTick(0.25)).toBe('0.25万');
    expect(WAN).toBe(10000);
  });

  it('日期和星期不随浏览器本地时区漂移', () => {
    expect(formatChartDate('2026-12-21')).toBe('12月21日');
    expect(getWeekday('2026-12-21')).toBe('周一');
    expect(formatChartDateFull('2026-12-21')).toBe('2026年12月21日 周一');
  });
});
