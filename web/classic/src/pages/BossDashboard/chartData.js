import formatCompactNumber from './numberUtils';

export const WAN = 10000;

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

export function formatWanValue(value) {
  return (toNumber(value) / WAN).toFixed(2);
}

export function formatWanTick(value) {
  const n = toNumber(value);
  if (n === 0) return '0';
  const text = n.toFixed(4).replace(/\.?0+$/, '');
  return `${text}万`;
}

export function formatTokenCompact(value) {
  return formatCompactNumber(toNumber(value));
}

// 后端按日数据已经覆盖所选日期。这里只改变顺序与每个数据源的缺失态：
// 硅基未同步、火山 T+1 未产出时置为 null，图表不把它们画成零消耗。
export function buildChartRows(dailyRows) {
  return [...(dailyRows || [])].reverse().map((row) => {
    const siliconMissing = row.siliconSynced === false;
    const volcanoMissing = row.volcanoDeferred === true;
    const totalTokens =
      row.totalTokens === undefined || row.totalTokens === null
        ? toNumber(row.newApiTokens) +
          toNumber(row.siliconTokens) +
          toNumber(row.volcanoTokens)
        : toNumber(row.totalTokens);
    return {
      date: row.date,
      values: {
        maas: toNumber(row.newApiTokens),
        silicon: siliconMissing ? null : toNumber(row.siliconTokens),
        volcano: volcanoMissing ? null : toNumber(row.volcanoTokens),
        total: totalTokens,
      },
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

// 返回以「万」为单位的 Y 轴范围。3D 和 2D 共用同一组刻度。
export function buildNiceYAxis(maxValueInWan, targetTicks = 5) {
  const safeMax =
    Number.isFinite(maxValueInWan) && maxValueInWan > 0 ? maxValueInWan : 1;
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
  const maxValue = getChartMaxValue(rows, seriesList) * headroom;
  return buildNiceYAxis(maxValue / WAN);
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
