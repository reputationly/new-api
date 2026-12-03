import { describe, expect, it } from 'vitest';
import {
  parseVideoMatrixEntry,
  serializeVideoMatrix,
} from '../hooks/useModelPricingEditorState';

const backendEntry = {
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

describe('per_image pricing editor serialization', () => {
  it('serializes MP input to exact backend JSON shape', () => {
    expect(
      serializeVideoMatrix({
        mode: 'per_image',
        perImageTiers: [
          { maxPixelsMP: '8.3', price: '0.52' },
          { maxPixelsMP: '2.61', price: '0.13' },
          { maxPixelsMP: '4.63', price: '0.23' },
        ],
        perImageInputPrice: '0.05',
      }),
    ).toEqual(backendEntry);
  });

  it('parses backend JSON back to MP editor rows losslessly', () => {
    const parsed = parseVideoMatrixEntry(backendEntry);
    expect(parsed).toMatchObject({
      mode: 'per_image',
      perImageInputPrice: '0.05',
      perImageTiers: [
        { maxPixelsMP: '2.61', price: '0.13' },
        { maxPixelsMP: '4.63', price: '0.23' },
        { maxPixelsMP: '8.30', price: '0.52' },
      ],
    });
    expect(serializeVideoMatrix(parsed)).toEqual(backendEntry);
  });

  it('returns null when no valid tier is configured', () => {
    expect(
      serializeVideoMatrix({
        mode: 'per_image',
        perImageTiers: [{ maxPixelsMP: '', price: '' }],
        perImageInputPrice: '0.05',
      }),
    ).toBeNull();
  });
});
