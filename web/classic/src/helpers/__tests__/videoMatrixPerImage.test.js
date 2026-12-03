import { describe, expect, it } from 'vitest';
import {
  flattenPerImagePricing,
  perImagePixelRangeLabel,
  perImagePriceRange,
} from '../videoMatrix';

const pricing = {
  mode: 'per_image',
  per_image: {
    tiers: [
      { max_pixels: 2610000, price: 0.13 },
      { max_pixels: 4630000, price: 0.23 },
      { max_pixels: 8300000, price: 0.52 },
    ],
    input_image: 0.05,
  },
};

describe('per_image video pricing helpers', () => {
  it('flattens tiers sorted by pixels and applies group ratio', () => {
    const flat = flattenPerImagePricing(pricing, 0.5);
    expect(flat.tiers.map((tier) => tier.maxPixels)).toEqual([
      2610000, 4630000, 8300000,
    ]);
    expect(flat.tiers.map((tier) => tier.priceCNY)).toEqual([
      0.065, 0.115, 0.26,
    ]);
    expect(flat.inputImage.priceCNY).toBe(0.025);
    expect(flat.tiers[0].originalPriceCNY).toBe(0.13);
  });

  it('returns summary range data', () => {
    expect(perImagePriceRange(pricing, 1)).toEqual({
      lo: 0.13,
      hi: 0.52,
      originalLo: null,
      originalHi: null,
      tierCount: 3,
      inputImagePrice: 0.05,
    });
  });

  it('formats pixel range boundaries in MP', () => {
    const flat = flattenPerImagePricing(pricing, 1);
    expect(perImagePixelRangeLabel(flat.tiers, 0)).toBe('≤261万像素');
    expect(perImagePixelRangeLabel(flat.tiers, 1)).toBe('>261万 ~ ≤463万像素');
  });

  it('ignores non-per-image or empty entries', () => {
    expect(flattenPerImagePricing({ mode: 'token' }, 1)).toBeNull();
    expect(perImagePriceRange({ mode: 'per_image', per_image: { tiers: [] } }, 1)).toBeNull();
  });
});
