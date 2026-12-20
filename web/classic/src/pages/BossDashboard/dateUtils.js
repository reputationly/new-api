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
