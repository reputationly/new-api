import dayjs from 'dayjs';
import utc from 'dayjs/plugin/utc';
import timezone from 'dayjs/plugin/timezone';

dayjs.extend(utc);
dayjs.extend(timezone);

export const DATE_FORMAT = 'YYYY-MM-DD';
export const BEIJING_TIME_ZONE = 'Asia/Shanghai';

export const shiftDateString = (dateString, days) => {
  const [year, month, day] = String(dateString).split('-').map(Number);
  const date = new Date(Date.UTC(year, month - 1, day + days));
  return date.toISOString().slice(0, 10);
};

export const todayString = () =>
  dayjs().tz(BEIJING_TIME_ZONE).format(DATE_FORMAT);

export const yesterdayString = () => shiftDateString(todayString(), -1);

export const daysAgoString = (days) =>
  shiftDateString(todayString(), -(days - 1));

// 最近 N 天快捷范围不包含今天：以昨天为结束日，向前取连续 N 个自然日。
export const recentRangeExcludingToday = (days, today = todayString()) => {
  const count = Math.max(1, Math.trunc(Number(days) || 1));
  const end = shiftDateString(today, -1);
  return {
    start: shiftDateString(end, -(count - 1)),
    end,
  };
};
