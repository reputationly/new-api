import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  CHART_VIEW_2D,
  CHART_VIEW_3D,
  CHART_VIEW_STORAGE_KEY,
  getSeriesDisplayName,
  loadChartViewPreference,
  normalizeChartViewMode,
  saveChartViewPreference,
  toChartConfigPayload,
  validateChartDraft,
} from '../chartConfig';

const sourceOptions = [
  { value: 'maas', label: 'MaaS平台（已排除火山）' },
  { value: 'silicon', label: '910B硅基流动' },
  { value: 'volcano', label: '火山引擎' },
  { value: 'total', label: '全量（去重后）' },
];

const defaultDraft = () => ({
  title: '近期token消耗',
  series: [
    { color: 'purple', enabled: true, name: '超算二期', source: 'maas' },
    { color: 'blue', enabled: true, name: '智算三期', source: 'silicon' },
    { color: 'teal', enabled: true, name: '转售 token', source: 'volcano' },
    { color: 'orange', enabled: true, name: '全量', source: 'total' },
  ],
});

const translate = (key, options = {}) =>
  String(key).replace(/{{(\w+)}}/g, (_, name) => String(options[name] ?? ''));

beforeEach(() => localStorage.clear());
afterEach(() => localStorage.clear());

describe('图表视图偏好', () => {
  it('默认是 3D，保存后能读回 2D', () => {
    expect(loadChartViewPreference()).toBe(CHART_VIEW_3D);
    saveChartViewPreference(CHART_VIEW_2D);
    expect(localStorage.getItem(CHART_VIEW_STORAGE_KEY)).toBe(CHART_VIEW_2D);
    expect(loadChartViewPreference()).toBe(CHART_VIEW_2D);
  });

  it('非法值回退到 3D', () => {
    expect(normalizeChartViewMode('isometric')).toBe(CHART_VIEW_3D);
    localStorage.setItem(CHART_VIEW_STORAGE_KEY, 'bad');
    expect(loadChartViewPreference()).toBe(CHART_VIEW_3D);
  });

  it('存储不可用时切换仍不抛错', () => {
    const setItem = vi
      .spyOn(Storage.prototype, 'setItem')
      .mockImplementation(() => {
        throw new Error('storage disabled');
      });
    expect(() => saveChartViewPreference('2d')).not.toThrow();
    setItem.mockRestore();
  });
});

describe('图表配置校验', () => {
  it('默认配置合法，提交时去掉标题和名称两端空白', () => {
    const draft = defaultDraft();
    draft.title = '  近期token消耗  ';
    draft.series[0].name = '  超算二期  ';
    expect(validateChartDraft(draft, sourceOptions, translate).valid).toBe(
      true,
    );
    const payload = toChartConfigPayload(draft);
    expect(payload.title).toBe('近期token消耗');
    expect(payload.series[0]).toEqual({
      color: 'purple',
      enabled: true,
      name: '超算二期',
      source: 'maas',
    });
  });

  it('名称留空时回退到数据源默认名称', () => {
    const draft = defaultDraft();
    draft.series[0].name = '  ';
    expect(getSeriesDisplayName(draft.series[0], sourceOptions)).toBe(
      'MaaS平台（已排除火山）',
    );
  });

  it('阻止空标题、空图例、非法来源和启用项重复来源', () => {
    const cases = [
      (draft) => {
        draft.title = '  ';
      },
      (draft) => {
        draft.series.forEach((series) => {
          series.enabled = false;
        });
      },
      (draft) => {
        draft.series[0].source = 'unknown';
      },
      (draft) => {
        draft.series[1].source = 'maas';
      },
    ];
    cases.forEach((mutate) => {
      const draft = defaultDraft();
      mutate(draft);
      expect(validateChartDraft(draft, sourceOptions, translate).valid).toBe(
        false,
      );
    });
  });

  it('重复来源会标记相关颜色并说明两个图例名称', () => {
    const draft = defaultDraft();
    draft.series[1].source = 'maas';
    const result = validateChartDraft(draft, sourceOptions, translate);
    expect(result.valid).toBe(false);
    expect([...result.invalidColors].sort()).toEqual(['blue', 'purple']);
    expect(result.messages.join(' ')).toContain('超算二期');
    expect(result.messages.join(' ')).toContain('智算三期');
  });

  it('未启用图例可以与启用图例使用相同来源', () => {
    const draft = defaultDraft();
    draft.series[2].enabled = false;
    draft.series[2].source = 'maas';
    expect(validateChartDraft(draft, sourceOptions, translate).valid).toBe(
      true,
    );
  });
});
