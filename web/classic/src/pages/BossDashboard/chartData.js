import formatCompactNumber from './numberUtils';

export const CHART_UNITS = {
  WAN: { value: 1e4, suffix: '万' },
  YI: { value: 1e8, suffix: '亿' },
  WANYI: { value: 1e12, suffix: '万亿' },
};

const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'];

const toNumber = (value) => {
  const n = Number(value);
  return Number.isFinite(n) ? n : 0;
};

export function getWeekday(date) {
  return WEEKDAYS[new Date(`${date}T00:00:00Z`).getUTCDay()];
}

export function formatChartDate(date) {
  const [, month, day] = String(date).split('-').map(Number);
  return `${month}月${day}日`;
}

export function formatChartDateFull(date) {
  const [year, month, day] = String(date).split('-').map(Number);
  return `${year}年${month}月${day}日 ${getWeekday(date)}`;
}

export function selectChartUnit(maxRawValue) {
  const max = Number.isFinite(maxRawValue) ? Math.max(0, maxRawValue) : 0;
  if (max >= CHART_UNITS.WANYI.value) return CHART_UNITS.WANYI;
  if (max >= CHART_UNITS.YI.value) return CHART_UNITS.YI;
  return CHART_UNITS.WAN;
}

export function formatChartTick(value, unit = CHART_UNITS.WAN) {
  const n = toNumber(value);
  if (n === 0) return '0';
  const text = n.toFixed(4).replace(/\.?0+$/, '');
  return `${text}${unit.suffix}`;
}

export function formatTokenCompact(value) {
  return formatCompactNumber(toNumber(value));
}

// 为表格行补上各来源的完整性与缺失原因。
// 火山没有启用账户时属于“未配置”，不把缺数算进合计完整性；启用账户后，
// 只有落在共同完整覆盖区间内的日期才算完整，今天按 T+1 处理。
export function decorateDailyRowsWithCompleteness(dailyRows, context = {}) {
  const {
    serverToday = '',
    volcanoTodayDeferred = false,
    volcanoDataStartDate = '',
    volcanoDataEndDate = '',
    enabledVolcanoAccountCount = 0,
  } = context;
  const hasVolcanoAccounts = enabledVolcanoAccountCount > 0;

  return (dailyRows || []).map((row) => {
    const siliconMissing = row.siliconSynced === false;
    const volcanoDeferred = Boolean(
      volcanoTodayDeferred && serverToday && row.date === serverToday,
    );
    const volcanoOutsideCoverage = Boolean(
      hasVolcanoAccounts &&
        (!volcanoDataStartDate ||
          !volcanoDataEndDate ||
          row.date < volcanoDataStartDate ||
          row.date > volcanoDataEndDate),
    );
    const volcanoMissing = volcanoDeferred || volcanoOutsideCoverage;
    const totalMissing =
      siliconMissing || (hasVolcanoAccounts && volcanoMissing);
    return {
      ...row,
      totalTokens: row.newApiTokens + row.siliconTokens + row.volcanoTokens,
      siliconMissing,
      volcanoDeferred,
      volcanoOutsideCoverage,
      volcanoMissing,
      volcanoMissingReason: volcanoDeferred
        ? 't1'
        : volcanoOutsideCoverage
          ? 'unsynced'
          : '',
      totalMissing,
    };
  });
}

// 后端按日数据已经覆盖所选日期。图表消费的是表格行：
// 缺失来源为 null；任一启用来源不完整时，“全量”也为 null，不画成偏低的全量柱。
export function buildChartRows(dailyRows) {
  return [...(dailyRows || [])].reverse().map((row) => {
    const siliconMissing =
      row.siliconMissing === true || row.siliconSynced === false;
    const volcanoMissing =
      row.volcanoMissing === true || row.volcanoDeferred === true;
    const totalMissing = row.totalMissing === true;
    const totalTokens =
      row.totalTokens === undefined || row.totalTokens === null
        ? toNumber(row.newApiTokens) +
          toNumber(row.siliconTokens) +
          toNumber(row.volcanoTokens)
        : toNumber(row.totalTokens);
    const volcanoReason =
      row.volcanoMissingReason ||
      (row.volcanoDeferred ? 't1' : volcanoMissing ? 'unsynced' : '');
    return {
      date: row.date,
      values: {
        maas: toNumber(row.newApiTokens),
        silicon: siliconMissing ? null : toNumber(row.siliconTokens),
        volcano: volcanoMissing ? null : toNumber(row.volcanoTokens),
        total: totalMissing ? null : totalTokens,
      },
      missing: {
        silicon: siliconMissing,
        volcano: volcanoMissing,
        total: totalMissing,
      },
      missingReasons: volcanoReason ? { volcano: volcanoReason } : {},
    };
  });
}

export function getEnabledSeries(seriesList) {
  return (seriesList || []).filter((series) => series.enabled);
}

export function getChartMaxValue(rows, seriesList) {
  let maxValue = 0;
  (rows || []).forEach((row) => {
    (seriesList || []).forEach((series) => {
      if (!series.enabled) return;
      const value = row.values?.[series.source];
      if (value !== null && value !== undefined && value > maxValue) {
        maxValue = value;
      }
    });
  });
  return maxValue;
}

// 返回所选显示单位下的 Y 轴范围。3D 和 2D 共用同一组刻度。
export function buildNiceYAxis(maxValue, targetTicks = 5) {
  const safeMax = Number.isFinite(maxValue) && maxValue > 0 ? maxValue : 1;
  const rawStep = safeMax / targetTicks;
  const magnitude = 10 ** Math.floor(Math.log10(rawStep));
  const normalized = rawStep / magnitude;
  const niceNormalized =
    normalized <= 1.5 ? 1 : normalized <= 3 ? 2 : normalized <= 7.5 ? 5 : 10;
  const step = niceNormalized * magnitude;
  const max = Math.ceil(safeMax / step - 1e-9) * step;
  const tickCount = Math.max(1, Math.round(max / step));
  const ticks = Array.from({ length: tickCount + 1 }, (_, index) =>
    Number((index * step).toFixed(10)),
  );
  return { max, ticks, step };
}

export function buildChartYAxis(rows, seriesList, headroom = 1) {
  const maxRawValue = getChartMaxValue(rows, seriesList) * headroom;
  const unit = selectChartUnit(maxRawValue);
  return {
    ...buildNiceYAxis(maxRawValue / unit.value),
    unit,
  };
}

export function getChartCanvasWidth(viewMode, dayCount, preview = false) {
  const count = Math.max(0, Number(dayCount) || 0);
  if (preview) return 300;
  if (viewMode === '2d') {
    return count > 10 ? 64 + count * 96 : 1100;
  }
  return count > 7 ? 264 + count * 128 : 1160;
}

export function isChartScrollable(viewMode, dayCount) {
  const count = Math.max(0, Number(dayCount) || 0);
  return viewMode === '2d' ? count > 10 : count > 7;
}

export function getChartCanvasHeight(viewMode, preview = false) {
  if (preview) return viewMode === '2d' ? 160 : 198;
  return viewMode === '2d' ? 350 : 432;
}
