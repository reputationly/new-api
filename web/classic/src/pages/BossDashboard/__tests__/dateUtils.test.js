import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  daysAgoString,
  shiftDateString,
  todayString,
  yesterdayString,
} from '../dateUtils';

let originalTZ;

beforeEach(() => {
  originalTZ = process.env.TZ;
  process.env.TZ = 'UTC';
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
  process.env.TZ = originalTZ;
});

describe('全局看板日期工具', () => {
  it('UTC 浏览器在北京时间跨天时仍按北京时间返回今天', () => {
    vi.setSystemTime(new Date('2026-12-19T16:00:00Z'));

    expect(todayString()).toBe('2026-12-20');
    expect(daysAgoString(30)).toBe('2026-11-21');
    expect(yesterdayString()).toBe('2026-12-19');
  });

  it('北京时间午夜前仍是同一天', () => {
    vi.setSystemTime(new Date('2026-12-19T15:59:59Z'));

    expect(todayString()).toBe('2026-12-19');
    expect(daysAgoString(30)).toBe('2026-11-20');
    expect(yesterdayString()).toBe('2026-12-18');
  });

  it('日期偏移跨月跨年不依赖本地时区', () => {
    expect(shiftDateString('2026-01-01', -1)).toBe('2025-12-31');
    expect(shiftDateString('2026-03-01', 1)).toBe('2026-03-02');
  });
});
