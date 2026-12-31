import React, {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import {
  CHART_VIEW_3D,
  CHART_COLOR_META_BY_KEY,
  getSeriesDisplayName,
} from '../chartConfig';
import {
  buildChartYAxis,
  formatChartDate,
  formatChartDateFull,
  formatChartTick,
  formatTokenCompact,
  getChartCanvasHeight,
  getChartCanvasWidth,
  getEnabledSeries,
  isChartScrollable,
} from '../chartData';

const CHART_TEXT_SECONDARY = 'var(--semi-color-text-2)';
const CHART_TEXT_PRIMARY = 'var(--semi-color-text-1)';
const CHART_BORDER = 'var(--semi-color-border)';
const CHART_FILL = 'var(--semi-color-fill-0)';
const CHART_BG = 'var(--semi-color-bg-2)';
const STICKY_AXIS_WIDTH = 56;
const THREE_D_X_AXIS_TILT = 10.75;

const THREE_D_MAIN_SCENE = {
  left: 40,
  right: 136,
  top: 16,
  bottom: 54,
  depthPitchX: 22,
  depthPitchY: 27,
  barWidthRatio: 0.32,
  rowFrontZ: 0.36,
  rowThicknessZ: 0.58,
  yFontSize: 11,
  xFontSize: 12,
  yLabelGap: 22,
};

const THREE_D_PREVIEW_SCENE = {
  left: 30,
  right: 6,
  top: 14,
  bottom: 28,
  depthPitchX: 5.2,
  depthPitchY: 6.3,
  barWidthRatio: 0.34,
  rowFrontZ: 0.36,
  rowThicknessZ: 0.58,
  yFontSize: 7.2,
  xFontSize: 8.2,
  yLabelGap: 5.5,
};

const TWO_D_MAIN_SCENE = { left: 46, right: 18, top: 18, bottom: 34 };
const TWO_D_PREVIEW_SCENE = { left: 30, right: 6, top: 12, bottom: 24 };

function hexToRgb(hex) {
  const value = String(hex || '').replace('#', '');
  const full =
    value.length === 3
      ? value
          .split('')
          .map((char) => char + char)
          .join('')
      : value;
  return [
    parseInt(full.slice(0, 2), 16) || 0,
    parseInt(full.slice(2, 4), 16) || 0,
    parseInt(full.slice(4, 6), 16) || 0,
  ];
}

function mixHex(hex, target, weight) {
  const source = hexToRgb(hex);
  const mixed = source.map((channel, index) =>
    Math.round(channel + (target[index] - channel) * weight),
  );
  return `#${mixed
    .map((channel) => channel.toString(16).padStart(2, '0'))
    .join('')}`;
}

const lightenHex = (hex, weight) => mixHex(hex, [255, 255, 255], weight);
const darkenHex = (hex, weight) => mixHex(hex, [31, 41, 55], weight);

const toPoints = (points) =>
  points.map(([x, y]) => `${x.toFixed(2)},${y.toFixed(2)}`).join(' ');

function roundedBarPath(x, y, width, height, radius) {
  if (height <= 0) return '';
  const r = Math.min(radius, height, width / 2);
  return [
    `M${x.toFixed(2)},${(y + height).toFixed(2)}`,
    `L${x.toFixed(2)},${(y + r).toFixed(2)}`,
    `Q${x.toFixed(2)},${y.toFixed(2)} ${(x + r).toFixed(2)},${y.toFixed(2)}`,
    `L${(x + width - r).toFixed(2)},${y.toFixed(2)}`,
    `Q${(x + width).toFixed(2)},${y.toFixed(2)} ${(x + width).toFixed(2)},${(y + r).toFixed(2)}`,
    `L${(x + width).toFixed(2)},${(y + height).toFixed(2)}`,
    'Z',
  ].join(' ');
}

function truncateLabel(value, max = 9) {
  const chars = Array.from(String(value || ''));
  return chars.length > max ? `${chars.slice(0, max).join('')}…` : value;
}

function getColorMeta(series) {
  return CHART_COLOR_META_BY_KEY[series?.color] || { hex: '#9ca3af' };
}

function getMissingLabel(source, reason, t) {
  if (source === 'silicon') return t('未同步');
  if (source === 'volcano') {
    return reason === 't1' ? t('T+1 暂无数据') : t('未同步');
  }
  if (source === 'total') return t('数据不完整');
  return t('暂无数据');
}

function valueHeight(value, axis, plotHeight) {
  if (value === null || value === undefined) return 0;
  return Math.max(
    0,
    ((Number(value) || 0) / axis.unit.value / axis.max) * plotHeight,
  );
}

function getYAxisClearThreshold(viewMode, seriesCount) {
  if (viewMode === CHART_VIEW_3D) {
    return (
      THREE_D_MAIN_SCENE.left +
      Math.max(1, seriesCount) * THREE_D_MAIN_SCENE.depthPitchX -
      THREE_D_MAIN_SCENE.yLabelGap
    );
  }
  return TWO_D_MAIN_SCENE.left + 2;
}

// 横向滚动后，原始 Y 轴会移出视口。这个函数给出固定在视口左侧的刻度位置。
export function getStickyYAxisTicks({
  viewMode,
  dayCount,
  seriesCount,
  axis,
  height,
  scrollLeft = 0,
}) {
  if (viewMode !== CHART_VIEW_3D) {
    const baselineY = height - TWO_D_MAIN_SCENE.bottom;
    const plotHeight = baselineY - TWO_D_MAIN_SCENE.top;
    return axis.ticks.map((tick) => ({
      tick,
      y: baselineY - (tick / axis.max) * plotHeight,
    }));
  }

  const rowCount = Math.max(1, seriesCount);
  const floorBaseWidth = Math.max(7, dayCount) * 128;
  const totalDepthY = rowCount * THREE_D_MAIN_SCENE.depthPitchY;
  const frontBaseY = height - THREE_D_MAIN_SCENE.bottom;
  const backBottomLeftY = frontBaseY - totalDepthY;
  const plotHeight = backBottomLeftY - THREE_D_MAIN_SCENE.top;
  const backLeftX =
    THREE_D_MAIN_SCENE.left + rowCount * THREE_D_MAIN_SCENE.depthPitchX;
  const xAxisSlope = -THREE_D_X_AXIS_TILT / floorBaseWidth;
  const xBase = Math.min(
    floorBaseWidth,
    Math.max(0, scrollLeft + STICKY_AXIS_WIDTH - backLeftX),
  );
  return axis.ticks.map((tick) => ({
    tick,
    y: backBottomLeftY + xBase * xAxisSlope - (tick / axis.max) * plotHeight,
  }));
}

function ChartLegend({ series, sourceOptions, preview, t }) {
  const visible = getEnabledSeries(series);
  if (!visible.length) return null;
  return (
    <div
      className={`flex flex-wrap items-center justify-center ${
        preview ? 'gap-x-3 gap-y-1 text-[10px]' : 'gap-x-6 gap-y-2 text-xs'
      }`}
      aria-label={t('图表图例')}
    >
      {visible.map((item) => {
        const meta = getColorMeta(item);
        const size = preview ? 7 : 10;
        return (
          <span
            key={item.color}
            className='inline-flex max-w-full items-center gap-1.5 text-semi-color-text-2'
          >
            <span
              className='flex-shrink-0 rounded-[3px]'
              style={{ width: size, height: size, background: meta.hex }}
            />
            <span className='truncate'>
              {getSeriesDisplayName(item, sourceOptions)}
            </span>
          </span>
        );
      })}
    </div>
  );
}

function ThreeDChart({
  rows,
  series,
  sourceOptions,
  axis,
  width,
  height,
  preview,
  svgId,
  t,
}) {
  const scene = preview ? THREE_D_PREVIEW_SCENE : THREE_D_MAIN_SCENE;

  const dayCount = rows.length;
  const rowCount = Math.max(1, series.length);
  const totalDepthX = rowCount * scene.depthPitchX;
  const totalDepthY = rowCount * scene.depthPitchY;
  const floorBaseWidth = preview
    ? width - scene.left - scene.right - totalDepthX
    : Math.max(7, dayCount) * 128;
  // 长日期范围不能继续按固定斜率无限抬高，否则最近日期柱顶会被画布裁掉。
  // 7 天布局保持原斜率 -0.012，总抬升量固定为 10.75px。
  const xAxisSlope = preview ? -0.008 : -THREE_D_X_AXIS_TILT / floorBaseWidth;
  const xPitch = preview ? floorBaseWidth / Math.max(1, dayCount) : 128;
  const contentOffset = preview ? 0 : (floorBaseWidth - dayCount * xPitch) / 2;
  const frontBaseY = height - scene.bottom;
  const backBottomLeftY = frontBaseY - totalDepthY;
  const plotHeight = backBottomLeftY - scene.top;
  const backLeftX = scene.left + totalDepthX;
  const backRightX = backLeftX + floorBaseWidth;
  const backBottomRightY =
    frontBaseY + floorBaseWidth * xAxisSlope - totalDepthY;
  const frontRightY = frontBaseY + floorBaseWidth * xAxisSlope;
  const barWidth = xPitch * scene.barWidthRatio;
  const rowThicknessX = scene.rowThicknessZ * scene.depthPitchX;
  const rowThicknessY = scene.rowThicknessZ * scene.depthPitchY;
  const rowCenterZ = scene.rowFrontZ + scene.rowThicknessZ / 2;
  const showValueLabels = !preview && dayCount <= 7;
  const dateLabelY = height - (preview ? 8 : 12);
  const bars = [];
  const labels = [];
  const enabledSeries = series.filter((item) => item.enabled);

  const project = (xBase, z, heightPx = 0) => ({
    x: scene.left + xBase + z * scene.depthPitchX,
    y: frontBaseY + xBase * xAxisSlope - z * scene.depthPitchY - heightPx,
  });

  // 先画后排，再画前排，前排柱体才能正确遮挡后排。
  for (let rowIndex = rowCount - 1; rowIndex >= 0; rowIndex -= 1) {
    const item = series[rowIndex];
    if (!item?.enabled) continue;
    const meta = getColorMeta(item);
    const zFront = scene.rowFrontZ + rowIndex;
    const zBack = zFront + scene.rowThicknessZ;

    rows.forEach((day, dayIndex) => {
      const rawValue = day.values?.[item.source];
      if (rawValue === null || rawValue === undefined) return;
      const barHeight = valueHeight(rawValue, axis, plotHeight);
      if (barHeight <= 0) return;

      const xCenterBase = contentOffset + (dayIndex + 0.5) * xPitch;
      const xLeft =
        scene.left + xCenterBase - barWidth / 2 + zFront * scene.depthPitchX;
      const xRight = xLeft + barWidth;
      const baseY =
        frontBaseY + xCenterBase * xAxisSlope - zFront * scene.depthPitchY;
      const topY = baseY - barHeight;
      const backTopLeft = project(xCenterBase - barWidth / 2, zBack, barHeight);
      const backTopRight = project(
        xCenterBase + barWidth / 2,
        zBack,
        barHeight,
      );
      const backBaseRight = project(xCenterBase + barWidth / 2, zBack, 0);
      const key = `3d-${item.color}-${day.date}`;

      bars.push(
        <g key={key}>
          <polygon
            data-chart-day={dayIndex}
            points={toPoints([
              [xLeft, topY],
              [xRight, topY],
              [backTopRight.x, backTopRight.y],
              [backTopLeft.x, backTopLeft.y],
            ])}
            fill={lightenHex(meta.hex, 0.42)}
          />
          <polygon
            data-chart-day={dayIndex}
            points={toPoints([
              [xRight, topY],
              [backTopRight.x, backTopRight.y],
              [backBaseRight.x, backBaseRight.y],
              [xRight, baseY],
            ])}
            fill={darkenHex(meta.hex, 0.11)}
          />
          <rect
            data-chart-day={dayIndex}
            data-chart-bar='3d'
            x={xLeft}
            y={topY}
            width={barWidth}
            height={barHeight}
            fill={`url(#${svgId}-3d-${item.color})`}
          />
          <line
            x1={xLeft}
            y1={topY}
            x2={xRight}
            y2={topY}
            stroke={lightenHex(meta.hex, 0.34)}
            strokeWidth={0.65}
            pointerEvents='none'
          />
        </g>,
      );

      if (showValueLabels) {
        labels.push(
          <text
            key={`label-3d-${item.color}-${day.date}`}
            data-chart-day={dayIndex}
            data-chart-value-label='3d'
            x={xLeft + barWidth / 2 + rowThicknessX / 2}
            y={backTopLeft.y - 5}
            textAnchor='middle'
            fontSize={9.5}
            fontWeight={500}
            fontFamily='inherit'
            paintOrder='stroke'
            stroke={CHART_BG}
            strokeWidth={2.6}
            strokeOpacity={0.88}
            strokeLinejoin='round'
            style={{ fill: CHART_TEXT_PRIMARY }}
          >
            {formatTokenCompact(rawValue)}
          </text>,
        );
      }
    });
  }

  return (
    <svg
      viewBox={`0 0 ${width} ${height}`}
      role='img'
      aria-label={t('按日 Token 消耗 3D 分组柱状图')}
      style={{ width: '100%', height: 'auto', overflow: 'visible' }}
    >
      <defs>
        {enabledSeries.map((item) => {
          const meta = getColorMeta(item);
          return (
            <linearGradient
              key={item.color}
              id={`${svgId}-3d-${item.color}`}
              x1='0'
              y1='0'
              x2='0'
              y2='1'
            >
              <stop offset='0' stopColor={lightenHex(meta.hex, 0.2)} />
              <stop offset='0.7' stopColor={meta.hex} />
              <stop offset='1' stopColor={darkenHex(meta.hex, 0.03)} />
            </linearGradient>
          );
        })}
      </defs>

      <polygon
        data-chart-backwall='true'
        points={toPoints([
          [backLeftX, scene.top],
          [backRightX, scene.top + floorBaseWidth * xAxisSlope],
          [backRightX, backBottomRightY],
          [backLeftX, backBottomLeftY],
        ])}
        fill={CHART_FILL}
        stroke={CHART_BORDER}
        strokeWidth={1}
      />
      <polygon
        data-chart-floor='true'
        points={toPoints([
          [scene.left, frontBaseY],
          [scene.left + floorBaseWidth, frontRightY],
          [backRightX, backBottomRightY],
          [backLeftX, backBottomLeftY],
        ])}
        fill={CHART_FILL}
        stroke={CHART_BORDER}
        strokeWidth={1}
      />

      {axis.ticks.map((tick) => {
        const yLeft = backBottomLeftY - (tick / axis.max) * plotHeight;
        const yRight = yLeft + floorBaseWidth * xAxisSlope;
        return (
          <g key={`tick-${tick}`}>
            <line
              x1={backLeftX}
              y1={yLeft}
              x2={backRightX}
              y2={yRight}
              stroke={CHART_BORDER}
              strokeOpacity={tick === 0 ? 1 : 0.7}
              strokeWidth={1}
              pointerEvents='none'
            />
            <text
              x={backLeftX - scene.yLabelGap}
              y={yLeft + (preview ? 2.5 : 3.5)}
              textAnchor='end'
              fontSize={scene.yFontSize}
              fontFamily='inherit'
              style={{ fill: CHART_TEXT_SECONDARY }}
            >
              {formatChartTick(tick, axis.unit)}
            </text>
          </g>
        );
      })}

      {bars}
      {labels}

      {rows.map((day, dayIndex) => {
        const labelX =
          scene.left +
          contentOffset +
          (dayIndex + 0.5) * xPitch +
          rowCenterZ * scene.depthPitchX;
        return (
          <text
            key={`date-${day.date}`}
            data-chart-day={dayIndex}
            x={labelX}
            y={dateLabelY}
            textAnchor='middle'
            fontSize={scene.xFontSize}
            fontFamily='inherit'
            style={{ fill: CHART_TEXT_SECONDARY }}
          >
            {formatChartDate(day.date)}
          </text>
        );
      })}

      {!preview &&
        series.map((item, rowIndex) => {
          if (!item.enabled) return null;
          const meta = getColorMeta(item);
          const zCenter = rowIndex + rowCenterZ;
          const labelX =
            scene.left + floorBaseWidth + 12 + zCenter * scene.depthPitchX;
          const labelY =
            frontBaseY +
            floorBaseWidth * xAxisSlope -
            zCenter * scene.depthPitchY +
            4;
          return (
            <g key={`depth-${item.color}`}>
              <rect
                x={labelX}
                y={labelY - 8}
                width={6.5}
                height={6.5}
                rx={2}
                fill={meta.hex}
              />
              <text
                x={labelX + 11.5}
                y={labelY}
                fontSize={11.5}
                fontWeight={500}
                fontFamily='inherit'
                style={{ fill: CHART_TEXT_PRIMARY }}
              >
                {truncateLabel(getSeriesDisplayName(item, sourceOptions), 9)}
              </text>
            </g>
          );
        })}
    </svg>
  );
}

function TwoDChart({ rows, series, axis, width, height, preview, t }) {
  const scene = preview ? TWO_D_PREVIEW_SCENE : TWO_D_MAIN_SCENE;
  const dayCount = rows.length;
  const plotLeft = scene.left;
  const plotRight = width - scene.right;
  const availableWidth = plotRight - plotLeft;
  const baselineY = height - scene.bottom;
  const plotHeight = baselineY - scene.top;
  const enabledSeries = series.filter((item) => item.enabled);

  let groupPitch;
  let contentOffset = 0;
  if (preview) {
    groupPitch = availableWidth / Math.max(1, dayCount);
  } else if (dayCount <= 7) {
    groupPitch = availableWidth / 7;
    contentOffset = (availableWidth - dayCount * groupPitch) / 2;
  } else if (dayCount <= 10) {
    groupPitch = availableWidth / dayCount;
  } else {
    groupPitch = 96;
  }

  const barGap = preview ? 3 : 4;
  const groupInnerWidth = groupPitch * 0.62;
  const calculatedBarWidth =
    (groupInnerWidth - barGap * Math.max(0, enabledSeries.length - 1)) /
    Math.max(1, enabledSeries.length);
  const barWidth = Math.min(preview ? 16 : 36, Math.max(2, calculatedBarWidth));
  // 2D 的柱子间距较窄，四组数值标签会横向叠在一起；放不下时只保留悬浮和上方表格。
  const showValueLabels = !preview && dayCount <= 7 && barWidth + barGap >= 36;
  const usedInnerWidth =
    barWidth * enabledSeries.length +
    barGap * Math.max(0, enabledSeries.length - 1);
  const dateLabelY = height - (preview ? 8 : 12);

  return (
    <svg
      viewBox={`0 0 ${width} ${height}`}
      role='img'
      aria-label={t('按日 Token 消耗 2D 分组柱状图')}
      style={{ width: '100%', height: 'auto', overflow: 'visible' }}
    >
      {axis.ticks.map((tick) => {
        const y = baselineY - (tick / axis.max) * plotHeight;
        return (
          <g key={`tick-${tick}`}>
            <line
              x1={plotLeft}
              y1={y}
              x2={plotRight}
              y2={y}
              stroke={CHART_BORDER}
              strokeOpacity={tick === 0 ? 1 : 0.65}
              strokeWidth={1}
              pointerEvents='none'
            />
            <text
              x={plotLeft - (preview ? 6 : 9)}
              y={y + (preview ? 2.5 : 3.5)}
              textAnchor='end'
              fontSize={preview ? 7.2 : 11}
              fontFamily='inherit'
              style={{ fill: CHART_TEXT_SECONDARY }}
            >
              {formatChartTick(tick, axis.unit)}
            </text>
          </g>
        );
      })}

      {rows.map((day, dayIndex) => {
        const centerX =
          plotLeft + contentOffset + (dayIndex + 0.5) * groupPitch;
        const groupStartX =
          plotLeft +
          contentOffset +
          (dayIndex + 0.5) * groupPitch -
          usedInnerWidth / 2;

        return (
          <g key={`group-${day.date}`}>
            {enabledSeries.map((item, seriesIndex) => {
              const rawValue = day.values?.[item.source];
              if (rawValue === null || rawValue === undefined) return null;
              const barHeight = valueHeight(rawValue, axis, plotHeight);
              if (barHeight <= 0) return null;
              const meta = getColorMeta(item);
              const x = groupStartX + seriesIndex * (barWidth + barGap);
              const y = baselineY - barHeight;
              return (
                <g key={`${item.color}-${day.date}`}>
                  <path
                    data-chart-day={dayIndex}
                    data-chart-bar='2d'
                    d={roundedBarPath(x, y, barWidth, barHeight, 3)}
                    fill={meta.hex}
                  />
                  {showValueLabels && (
                    <text
                      data-chart-day={dayIndex}
                      data-chart-value-label='2d'
                      x={x + barWidth / 2}
                      y={y - 5}
                      textAnchor='middle'
                      fontSize={9.5}
                      fontWeight={500}
                      fontFamily='inherit'
                      paintOrder='stroke'
                      stroke={CHART_BG}
                      strokeWidth={2.6}
                      strokeOpacity={0.88}
                      strokeLinejoin='round'
                      style={{ fill: CHART_TEXT_PRIMARY }}
                    >
                      {formatTokenCompact(rawValue)}
                    </text>
                  )}
                </g>
              );
            })}
            <text
              data-chart-day={dayIndex}
              x={centerX}
              y={dateLabelY}
              textAnchor='middle'
              fontSize={preview ? 8.2 : 12}
              fontFamily='inherit'
              style={{ fill: CHART_TEXT_SECONDARY }}
            >
              {formatChartDate(day.date)}
            </text>
          </g>
        );
      })}
    </svg>
  );
}

export default function ConsumptionChart({
  rows = [],
  series = [],
  sourceOptions = [],
  viewMode = CHART_VIEW_3D,
  preview = false,
}) {
  const { t } = useTranslation();
  const interactive = !preview;
  const [tooltip, setTooltip] = useState(null);
  const [overflow, setOverflow] = useState(false);
  const [scrollLeft, setScrollLeft] = useState(0);
  const wrapRef = useRef(null);
  const tooltipRef = useRef(null);
  const scrollerRef = useRef(null);
  const previousOverflowRef = useRef(false);
  const svgId = useId().replace(/[^a-zA-Z0-9_-]/g, '') || 'chart';
  const visibleSeries = useMemo(() => getEnabledSeries(series), [series]);
  const allSeries = useMemo(() => series || [], [series]);
  const axis = useMemo(
    () =>
      buildChartYAxis(rows, allSeries, viewMode === CHART_VIEW_3D ? 1.2 : 1.05),
    [rows, allSeries, viewMode],
  );
  const width = getChartCanvasWidth(viewMode, rows.length, preview);
  const height = getChartCanvasHeight(viewMode, preview);
  const needsScrollableWidth =
    !preview && isChartScrollable(viewMode, rows.length);

  useEffect(() => {
    setTooltip(null);
    const el = scrollerRef.current;
    if (!el || preview) {
      setOverflow(false);
      setScrollLeft(0);
      previousOverflowRef.current = false;
      return;
    }
    const hasOverflow = el.scrollWidth > el.clientWidth + 1;
    setOverflow(hasOverflow);
    // 日期很多且实际发生溢出时，默认停在最近日期。
    if (hasOverflow) {
      el.scrollLeft = el.scrollWidth;
    }
    setScrollLeft(el.scrollLeft);
    previousOverflowRef.current = hasOverflow;
  }, [rows, viewMode, preview]);

  useEffect(() => {
    if (preview || typeof ResizeObserver === 'undefined') return undefined;
    const el = scrollerRef.current;
    if (!el) return undefined;
    const observer = new ResizeObserver(() => {
      const hasOverflow = el.scrollWidth > el.clientWidth + 1;
      setOverflow(hasOverflow);
      if (hasOverflow && !previousOverflowRef.current) {
        el.scrollLeft = el.scrollWidth;
      }
      setScrollLeft(el.scrollLeft);
      previousOverflowRef.current = hasOverflow;
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [preview, viewMode, rows.length]);

  useLayoutEffect(() => {
    if (!tooltip || preview || !tooltipRef.current || !wrapRef.current) return;
    const tip = tooltipRef.current;
    const wrap = wrapRef.current;
    const tipWidth = tip.offsetWidth;
    const tipHeight = tip.offsetHeight;
    const half = Math.min(tipWidth / 2 + 6, wrap.clientWidth / 2);
    const centerX = Math.min(
      Math.max(tooltip.anchorX, half),
      Math.max(half, wrap.clientWidth - half),
    );
    const left = Math.round(centerX - tipWidth / 2);
    let top = Math.round(tooltip.anchorY - tipHeight - 10);
    if (top < 4) {
      top = Math.min(
        Math.round(tooltip.anchorY + 14),
        Math.max(4, wrap.clientHeight - tipHeight - 4),
      );
    }
    if (left !== tooltip.left || top !== tooltip.top) {
      setTooltip((prev) => {
        if (
          !prev ||
          prev.dayIndex !== tooltip.dayIndex ||
          prev.anchorX !== tooltip.anchorX ||
          prev.anchorY !== tooltip.anchorY ||
          (prev.left === left && prev.top === top)
        ) {
          return prev;
        }
        return { ...prev, left, top };
      });
    }
  }, [tooltip, preview]);

  const handleMouseMove = (event) => {
    const node = event.target.closest?.('[data-chart-day]');
    if (!node || !wrapRef.current) {
      setTooltip(null);
      return;
    }
    const dayIndex = Number(node.dataset.chartDay);
    if (!rows[dayIndex]) {
      setTooltip(null);
      return;
    }
    const wrapRect = wrapRef.current.getBoundingClientRect();
    const nodeRect = node.getBoundingClientRect();
    const anchorX = nodeRect.left - wrapRect.left + nodeRect.width / 2;
    const anchorY = nodeRect.top - wrapRect.top;
    setTooltip((prev) => {
      if (
        prev &&
        prev.dayIndex === dayIndex &&
        Math.abs(prev.anchorX - anchorX) < 0.5 &&
        Math.abs(prev.anchorY - anchorY) < 0.5
      ) {
        return prev;
      }
      return {
        dayIndex,
        anchorX,
        anchorY,
        left: prev?.left ?? anchorX,
        top: prev?.top ?? anchorY,
      };
    });
  };

  const handleScroll = () => {
    if (!interactive) return;
    setTooltip(null);
    if (scrollerRef.current) {
      setScrollLeft(scrollerRef.current.scrollLeft);
    }
  };

  const hasRows = rows.length > 0;
  const hasVisibleSeries = visibleSeries.length > 0;
  const emptyMessage = !hasVisibleSeries
    ? t('至少需要启用一个图例')
    : t('暂无可展示的图表数据');
  const emptyMinHeight = preview ? 120 : viewMode === CHART_VIEW_3D ? 260 : 210;

  const tooltipDay = tooltip ? rows[tooltip.dayIndex] : null;
  const showScrollHint = interactive && overflow;
  const showStickyAxis =
    interactive &&
    overflow &&
    scrollLeft >= getYAxisClearThreshold(viewMode, allSeries.length);
  const stickyTicks = showStickyAxis
    ? getStickyYAxisTicks({
        viewMode,
        dayCount: rows.length,
        seriesCount: allSeries.length,
        axis,
        height,
        scrollLeft,
      })
    : [];
  const stickyBackgroundHeight =
    height -
    (viewMode === CHART_VIEW_3D
      ? THREE_D_MAIN_SCENE.bottom
      : TWO_D_MAIN_SCENE.bottom) +
    14;

  return (
    <div className={`flex flex-col ${preview ? 'gap-2' : 'gap-3'}`}>
      <ChartLegend
        series={series}
        sourceOptions={sourceOptions}
        preview={preview}
        t={t}
      />
      {showScrollHint && (
        <div className='-mt-1 text-right text-[11px] leading-4 text-semi-color-text-3'>
          {t('左右滑动查看全部日期')}
        </div>
      )}

      <div ref={wrapRef} className='relative'>
        {hasRows && hasVisibleSeries ? (
          <div
            ref={scrollerRef}
            className={interactive ? 'overflow-x-auto pb-1' : ''}
            onMouseMove={interactive ? handleMouseMove : undefined}
            onMouseLeave={interactive ? () => setTooltip(null) : undefined}
            onScroll={interactive ? handleScroll : undefined}
          >
            <div
              style={{
                width: '100%',
                minWidth: needsScrollableWidth ? `${width}px` : undefined,
              }}
            >
              {viewMode === CHART_VIEW_3D ? (
                <ThreeDChart
                  rows={rows}
                  series={allSeries}
                  sourceOptions={sourceOptions}
                  axis={axis}
                  width={width}
                  height={height}
                  preview={preview}
                  svgId={svgId}
                  t={t}
                />
              ) : (
                <TwoDChart
                  rows={rows}
                  series={allSeries}
                  axis={axis}
                  width={width}
                  height={height}
                  preview={preview}
                  t={t}
                />
              )}
            </div>
          </div>
        ) : (
          <div
            className='flex items-center justify-center text-xs text-semi-color-text-3'
            style={{ minHeight: emptyMinHeight }}
          >
            {emptyMessage}
          </div>
        )}

        {showStickyAxis && (
          <div
            aria-hidden='true'
            data-chart-sticky-axis='true'
            className='pointer-events-none absolute left-0 top-0 z-10'
            style={{ width: STICKY_AXIS_WIDTH, height }}
          >
            <div
              className='absolute left-0 top-0'
              style={{
                width: STICKY_AXIS_WIDTH,
                height: stickyBackgroundHeight,
                background:
                  'linear-gradient(to right, var(--semi-color-bg-2) 0%, var(--semi-color-bg-2) 84%, transparent 100%)',
              }}
            />
            {stickyTicks.map(({ tick, y }) => (
              <span
                key={`sticky-tick-${tick}`}
                className='absolute left-0 w-[46px] text-right text-[11px] leading-none text-semi-color-text-3'
                style={{ top: `${y}px`, transform: 'translateY(-50%)' }}
              >
                {formatChartTick(tick, axis.unit)}
              </span>
            ))}
          </div>
        )}

        {!preview && tooltip && tooltipDay && (
          <div
            ref={tooltipRef}
            role='status'
            aria-live='polite'
            className='pointer-events-none absolute z-20 min-w-[190px] rounded-xl border border-semi-color-border bg-semi-color-bg-2 px-3 py-2.5 text-xs shadow-lg'
            style={{ left: `${tooltip.left}px`, top: `${tooltip.top}px` }}
          >
            <div className='mb-1.5 text-semi-color-text-3'>
              {formatChartDateFull(tooltipDay.date)}
            </div>
            {visibleSeries.map((item) => {
              const rawValue = tooltipDay.values?.[item.source];
              const meta = getColorMeta(item);
              const missing = rawValue === null || rawValue === undefined;
              return (
                <div
                  key={item.color}
                  className='flex items-center gap-2 py-0.5'
                >
                  <span
                    className='h-[7px] w-[7px] flex-shrink-0 rounded-[2px]'
                    style={{ background: meta.hex }}
                  />
                  <span className='flex-1 truncate text-semi-color-text-2'>
                    {getSeriesDisplayName(item, sourceOptions)}
                  </span>
                  <span className='font-medium text-semi-color-text-0'>
                    {missing
                      ? getMissingLabel(
                          item.source,
                          tooltipDay.missingReasons?.[item.source],
                          t,
                        )
                      : formatTokenCompact(rawValue)}
                  </span>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
