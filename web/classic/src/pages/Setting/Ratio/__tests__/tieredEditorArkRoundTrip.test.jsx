import { describe, expect, it } from 'vitest';
import {
  evalExprLocally,
  generateExprFromVisualConfig,
  tryParseVisualConfig,
} from '../components/TieredPricingEditor';

const stripVersion = (expr) => expr.replace(/^v2:/, '');

const ARK_CASES = [
  [
    'doubao-seed-evolving',
    'v2:tier("default", p * 6 + c * 30 + cr * 1.2 + cs * 0.017)',
  ],
  [
    'doubao-seed-2-1-pro',
    'v2:st == "flex" ? tier("flex", p * 3 + c * 15 + cr * 1.2) : tier("default", p * 6 + c * 30 + cr * 1.2 + cs * 0.017)',
  ],
  [
    'doubao-seed-2-1-lite',
    'v2:st == "flex" ? tier("flex", p * 0.4 + c * 1.35 + cr * 0.16 + ai * 6) : st == "fast" ? tier("fast", p * 1.6 + c * 5.4 + cr * 0.32 + ai * 24 + cs * 0.017) : tier("default", p * 0.8 + c * 2.7 + cr * 0.16 + ai * 12 + cs * 0.017)',
  ],
];

describe('TieredPricingEditor Ark visual round trip', () => {
  it.each(ARK_CASES)('%s parses and regenerates losslessly', (_, expr) => {
    const body = stripVersion(expr);
    const config = tryParseVisualConfig(body);
    expect(config).toBeTruthy();
    expect(generateExprFromVisualConfig(config)).toBe(body);
  });

  it('keeps st equality and numeric conditions combinable', () => {
    const expr =
      'len <= 200000 && st == "flex" ? tier("flex", p * 3 + c * 15) : tier("default", p * 6 + c * 30 + cs * 0.017)';
    const config = tryParseVisualConfig(expr);
    expect(config).toBeTruthy();
    expect(config.tiers[0].conditions).toEqual([
      { var: 'len', op: '<=', value: 200000 },
      { var: 'st', op: '==', value: 'flex' },
    ]);
    expect(generateExprFromVisualConfig(config)).toBe(expr);
  });

  it('round-trips cs in a single-tier body', () => {
    const expr = 'tier("default", p * 6 + c * 30 + cs * 0.017)';
    const config = tryParseVisualConfig(expr);
    expect(config.tiers[0].cache_storage_unit_cost).toBe(0.017);
    expect(generateExprFromVisualConfig(config)).toBe(expr);
  });
});

describe('TieredPricingEditor Ark token estimator', () => {
  it('uses the default service tier instead of failing st expressions', () => {
    const expr = stripVersion(ARK_CASES[2][1]);
    const result = evalExprLocally(expr, 100, 20, {}, 0);
    expect(result.error).toBeNull();
    expect(result.matchedTier).toBe('default');
    expect(result.cost).toBeCloseTo(100 * 0.8 + 20 * 2.7);
  });
});
