import { describe, expect, it } from 'vitest';
import {
  buildChartRows,
  buildChartYAxis,
  buildNiceYAxis,
  CHART_UNITS,
  decorateDailyRowsWithCompleteness,
  formatChartDate,
  formatChartDateFull,
  formatChartTick,
  formatTokenCompact,
  getChartCanvasWidth,
  getWeekday,
  isChartScrollable,
  selectChartUnit,
} from '../chartData';

const baseRow = (overrides = {}) => ({
  date: '2026-12-24',
  newApiTokens: 2_000_000,
  siliconTokens: 1_000_000,
  siliconSynced: true,
  volcanoTokens: 3_000_000,
  volcanoDeferred: false,
  ...overrides,
});

describe('按日数据的完整性', () => {
  it('启用火山账户后，覆盖区间外和今天的日期都标为缺失', () => {
    const rows = decorateDailyRowsWithCompleteness(
      [
        baseRow({ date: '2026-12-23' }),
        baseRow({ date: '2026-12-24' }),
        baseRow({ date: '2026-12-26' }),
        baseRow({ date: '2026-12-27' }),
      ],
      {
        serverToday: '2026-12-27',
        volcanoTodayDeferred: true,
        volcanoDataStartDate: '2026-12-24',
        volcanoDataEndDate: '2026-12-26',
        enabledVolcanoAccountCount: 1,
      },
    );

    const byDate = Object.fromEntries(rows.map((row) => [row.date, row]));
    expect(byDate['2026-12-23'].volcanoMissing).toBe(true);
    expect(byDate['2026-12-23'].volcanoMissingReason).toBe('unsynced');
    expect(byDate['2026-12-23'].totalMissing).toBe(true);
    expect(byDate['2026-12-24'].volcanoMissing).toBe(false);
    expect(byDate['2026-12-24'].totalMissing).toBe(false);
    expect(byDate['2026-12-27'].volcanoMissingReason).toBe('t1');
    expect(byDate['2026-12-27'].totalMissing).toBe(true);
  });

  it('覆盖区间内真实零消耗不算缺失', () => {
    const [row] = decorateDailyRowsWithCompleteness(
      [baseRow({ volcanoTokens: 0 })],
      {
        serverToday: '2026-12-27',
        volcanoTodayDeferred: true,
        volcanoDataStartDate: '2026-12-24',
        volcanoDataEndDate: '2026-12-26',
        enabledVolcanoAccountCount: 1,
      },
    );
    expect(row.volcanoMissing).toBe(false);
    expect(row.totalMissing).toBe(false);
    expect(row.totalTokens).toBe(3_000_000);
  });

  it('硅基未同步会让合计数据不完整', () => {
    const [row] = decorateDailyRowsWithCompleteness(
      [baseRow({ siliconSynced: false })],
      {
        serverToday: '2026-12-27',
        volcanoTodayDeferred: false,
        volcanoDataStartDate: '2026-12-24',
        volcanoDataEndDate: '2026-12-26',
        enabledVolcanoAccountCount: 1,
      },
    );
    expect(row.siliconMissing).toBe(true);
    expect(row.totalMissing).toBe(true);
  });

  it('没有启用火山账户时属于未配置，不把缺数算进合计不完整', () => {
    const rows = decorateDailyRowsWithCompleteness(
      [baseRow({ date: '2026-12-23' }), baseRow({ date: '2026-12-27' })],
      {
        serverToday: '2026-12-27',
        volcanoTodayDeferred: true,
        volcanoDataStartDate: '',
        volcanoDataEndDate: '',
        enabledVolcanoAccountCount: 0,
      },
    );
    expect(rows[0].volcanoMissing).toBe(false);
    expect(rows[0].totalMissing).toBe(false);
    expect(rows[1].volcanoMissing).toBe(true);
    expect(rows[1].totalMissing).toBe(false);
  });

  it('图表行在任一启用来源缺失时把全量置空，不画成偏低的全量', () => {
    const decorated = decorateDailyRowsWithCompleteness(
      [
        baseRow({ date: '2026-12-26' }),
        baseRow({ date: '2026-12-27' }),
        baseRow({
          date: '2026-12-28',
          siliconSynced: false,
          volcanoDeferred: false,
          volcanoTokens: 3_000_000,
        }),
      ],
      {
        serverToday: '2026-12-27',
        volcanoTodayDeferred: true,
        volcanoDataStartDate: '2026-12-24',
        volcanoDataEndDate: '2026-12-26',
        enabledVolcanoAccountCount: 1,
      },
    );
    const rows = buildChartRows(decorated);
    const byDate = Object.fromEntries(rows.map((row) => [row.date, row]));

    expect(byDate['2026-12-26'].values.total).toBe(6_000_000);
    expect(byDate['2026-12-27'].values).toMatchObject({
      volcano: null,
      total: null,
    });
    expect(byDate['2026-12-27'].missingReasons.volcano).toBe('t1');
    expect(byDate['2026-12-28'].values.silicon).toBeNull();
    expect(byDate['2026-12-28'].values.total).toBeNull();
    expect(byDate['2026-12-28'].missing.total).toBe(true);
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
    const rows = [{ values: { maas: 3_136_900 } }];
    expect(buildChartYAxis(rows, series, 1.2).max).toBe(400);
    expect(buildChartYAxis(rows, series, 1.05).max).toBe(350);
  });

  it('按最大值自动切换万、亿、万亿单位', () => {
    expect(selectChartUnit(9_999_999)).toEqual(CHART_UNITS.WAN);
    expect(selectChartUnit(100_000_000)).toEqual(CHART_UNITS.YI);
    expect(selectChartUnit(1_000_000_000_000)).toEqual(CHART_UNITS.WANYI);

    const series = [{ source: 'maas', enabled: true }];
    const yiAxis = buildChartYAxis(
      [{ values: { maas: 2_500_000_000 } }],
      series,
      1.2,
    );
    expect(yiAxis.unit.suffix).toBe('亿');
    expect(yiAxis.max).toBe(30);

    const wanyiAxis = buildChartYAxis(
      [{ values: { maas: 2_000_000_000_000 } }],
      series,
      1.2,
    );
    expect(wanyiAxis.unit.suffix).toBe('万亿');
    expect(wanyiAxis.max).toBe(2.5);
  });

  it('没有数据时不产生非法刻度', () => {
    const axis = buildNiceYAxis(0);
    expect(axis.max).toBeGreaterThan(0);
    expect(axis.ticks.every(Number.isFinite)).toBe(true);
  });

  it('超过阈值才使用最小可读画布宽度', () => {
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
  it('刻度跟随显示单位，柱顶标签使用紧凑格式', () => {
    expect(formatChartTick(50, CHART_UNITS.WAN)).toBe('50万');
    expect(formatChartTick(0, CHART_UNITS.WAN)).toBe('0');
    expect(formatChartTick(0.25, CHART_UNITS.WAN)).toBe('0.25万');
    expect(formatChartTick(25, CHART_UNITS.YI)).toBe('25亿');
    expect(formatChartTick(2.5, CHART_UNITS.WANYI)).toBe('2.5万亿');
    expect(formatTokenCompact(123_456)).toBe('12.35万');
    expect(formatTokenCompact(2_500_000_000)).toBe('25.00亿');
    expect(formatTokenCompact(0)).toBe('0');
  });

  it('日期和星期不随浏览器本地时区漂移', () => {
    expect(formatChartDate('2026-12-21')).toBe('12月21日');
    expect(getWeekday('2026-12-21')).toBe('周一');
    expect(formatChartDateFull('2026-12-21')).toBe('2026年12月21日 周一');
  });
});
