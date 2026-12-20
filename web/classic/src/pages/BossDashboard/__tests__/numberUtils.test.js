import { describe, expect, it } from 'vitest';
import formatCompactNumber from '../numberUtils';

describe('看板紧凑数字使用中文单位', () => {
  it('亿以上用亿，万亿以上用万亿', () => {
    expect(formatCompactNumber(100_000_000)).toBe('1.00亿');
    expect(formatCompactNumber(220_680_000_000)).toBe('2206.80亿');
    expect(formatCompactNumber(350_200_000)).toBe('3.50亿');
    expect(formatCompactNumber(12_300_000_000_000)).toBe('12.30万亿');
  });

  it('万以上亿以下用万', () => {
    expect(formatCompactNumber(10_000)).toBe('1.00万');
    expect(formatCompactNumber(125_000)).toBe('12.50万');
  });

  it('万以下保留千分位，不出现 K/M/B/T', () => {
    expect(formatCompactNumber(9_999)).toBe((9_999).toLocaleString('zh-CN'));
    expect(formatCompactNumber(1_234)).toBe((1_234).toLocaleString('zh-CN'));
    expect(formatCompactNumber(0)).toBe('0');
  });

  it('保留负数符号并处理非法值', () => {
    expect(formatCompactNumber(-12_345)).toBe('-1.23万');
    expect(formatCompactNumber(Number.NaN)).toBe('0');
    expect(formatCompactNumber(Number.POSITIVE_INFINITY)).toBe('0');
  });
});
