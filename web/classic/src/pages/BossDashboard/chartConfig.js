export const CHART_VIEW_STORAGE_KEY = 'boss-dashboard-chart-view';
export const CHART_VIEW_2D = '2d';
export const CHART_VIEW_3D = '3d';
export const CHART_TITLE_MAX_LENGTH = 30;
export const CHART_NAME_MAX_LENGTH = 20;

export const CHART_VIEW_MODES = [
  { value: CHART_VIEW_2D, label: '2D' },
  { value: CHART_VIEW_3D, label: '3D' },
];

export const CHART_COLOR_META = [
  { key: 'purple', label: '紫色', hex: '#8b80f9' },
  { key: 'blue', label: '蓝色', hex: '#38bdf8' },
  { key: 'teal', label: '青绿色', hex: '#2dd4bf' },
  { key: 'orange', label: '橙色', hex: '#fdba74' },
];

export const CHART_COLOR_META_BY_KEY = Object.fromEntries(
  CHART_COLOR_META.map((item) => [item.key, item]),
);

export function normalizeChartViewMode(value) {
  return value === CHART_VIEW_2D ? CHART_VIEW_2D : CHART_VIEW_3D;
}

export function loadChartViewPreference() {
  try {
    if (typeof localStorage === 'undefined') return CHART_VIEW_3D;
    return normalizeChartViewMode(localStorage.getItem(CHART_VIEW_STORAGE_KEY));
  } catch {
    return CHART_VIEW_3D;
  }
}

export function saveChartViewPreference(viewMode) {
  try {
    if (typeof localStorage === 'undefined') return;
    localStorage.setItem(
      CHART_VIEW_STORAGE_KEY,
      normalizeChartViewMode(viewMode),
    );
  } catch {
    // 隐私模式或禁用存储时只影响记住偏好，不应阻断切换。
  }
}

export function getSourceLabel(source, sourceOptions) {
  return (
    (sourceOptions || []).find((option) => option.value === source)?.label ||
    source ||
    ''
  );
}

export function getSeriesDisplayName(series, sourceOptions) {
  return (
    String(series?.name || '').trim() ||
    getSourceLabel(series?.source, sourceOptions) ||
    ''
  );
}

export function toChartConfigPayload(draft) {
  return {
    title: String(draft?.title || '').trim(),
    series: (draft?.series || []).map((series) => ({
      color: series.color,
      enabled: Boolean(series.enabled),
      name: String(series.name || '').trim(),
      source: series.source,
    })),
  };
}

export function validateChartDraft(draft, sourceOptions, t) {
  const messages = [];
  const invalidColors = new Set();
  let invalidTitle = false;

  const title = String(draft?.title || '').trim();
  if (!title) {
    invalidTitle = true;
    messages.push(t('图表大标题不能为空'));
  } else if (Array.from(title).length > CHART_TITLE_MAX_LENGTH) {
    invalidTitle = true;
    messages.push(
      t('图表大标题不能超过 {{max}} 个字', {
        max: CHART_TITLE_MAX_LENGTH,
      }),
    );
  }

  const seriesList = Array.isArray(draft?.series) ? draft.series : [];
  const validSources = new Set(
    (sourceOptions || []).map((option) => option.value),
  );
  const duplicateGroups = new Map();
  let enabledCount = 0;

  seriesList.forEach((series) => {
    if (
      Array.from(String(series.name || '').trim()).length >
      CHART_NAME_MAX_LENGTH
    ) {
      invalidColors.add(series.color);
      messages.push(
        t('图例显示名称不能超过 {{max}} 个字', {
          max: CHART_NAME_MAX_LENGTH,
        }),
      );
    }
    if (
      validSources.size > 0 &&
      series.source &&
      !validSources.has(series.source)
    ) {
      invalidColors.add(series.color);
      messages.push(t('请选择有效的图例数据源'));
    }
    if (!series.enabled) return;
    enabledCount += 1;
    if (!duplicateGroups.has(series.source)) {
      duplicateGroups.set(series.source, []);
    }
    duplicateGroups.get(series.source).push(series);
  });

  if (enabledCount === 0) {
    messages.push(t('至少需要启用一个图例'));
  }

  duplicateGroups.forEach((group) => {
    if (group.length <= 1) return;
    group.forEach((series) => invalidColors.add(series.color));
    messages.push(
      t('启用的图例不能使用同一个数据源：{{names}}', {
        names: group
          .map((series) => `「${getSeriesDisplayName(series, sourceOptions)}」`)
          .join('、'),
      }),
    );
  });

  return {
    valid: messages.length === 0,
    messages: [...new Set(messages)],
    invalidColors,
    invalidTitle,
  };
}
