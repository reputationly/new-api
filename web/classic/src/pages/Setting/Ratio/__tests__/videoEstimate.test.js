import { describe, expect, it } from 'vitest';
import {
  parseVideoMatrixEntry,
  serializeVideoMatrix,
} from '../hooks/useModelPricingEditorState';

const entry = {
  mode: 'token',
  token: { '480p': { without_video: 70, with_video: 42 } },
  estimate: {
    enabled: true,
    max_output_seconds: 30,
    max_reference_video_seconds: 30,
    pixel_profile: 'seedance_2_5',
  },
};

describe('video token estimate serialization', () => {
  it('round-trips estimate JSON', () => {
    const parsed = parseVideoMatrixEntry(entry);
    expect(parsed.estimateEnabled).toBe(true);
    expect(parsed.estimateMaxOutputSeconds).toBe('30');
    expect(parsed.estimatePixelProfile).toBe('seedance_2_5');
    expect(serializeVideoMatrix(parsed)).toEqual(entry);
  });

  it('omits disabled estimate and never emits it for non-token modes', () => {
    const parsed = parseVideoMatrixEntry(entry);
    expect(serializeVideoMatrix({ ...parsed, estimateEnabled: false })).toEqual({
      mode: 'token',
      token: entry.token,
    });
    expect(
      serializeVideoMatrix({
        ...parsed,
        mode: 'per_second',
        cells: { '480p||__per_second__': '1' },
      }),
    ).toEqual({ mode: 'per_second', per_second: { '480p': 1 } });
  });

  it('round-trips the Seedance 2.6 pixel profile', () => {
    const entry26 = {
      ...entry,
      estimate: { ...entry.estimate, pixel_profile: 'seedance_2_6' },
    };
    const parsed = parseVideoMatrixEntry(entry26);
    expect(parsed.estimatePixelProfile).toBe('seedance_2_6');
    expect(serializeVideoMatrix(parsed)).toEqual(entry26);
  });

  it('round-trips the Seedance 2.6 Flash pixel profile', () => {
    const entry26Flash = {
      ...entry,
      estimate: { ...entry.estimate, pixel_profile: 'seedance_2_6_flash' },
    };
    const parsed = parseVideoMatrixEntry(entry26Flash);
    expect(parsed.estimatePixelProfile).toBe('seedance_2_6_flash');
    expect(serializeVideoMatrix(parsed)).toEqual(entry26Flash);
  });
});
