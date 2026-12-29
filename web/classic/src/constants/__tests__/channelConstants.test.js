import { describe, expect, it } from 'vitest';
import {
  CHANNEL_OPTIONS,
  MODEL_FETCHABLE_CHANNEL_TYPES,
} from '../channel.constants';

describe('MODEL_FETCHABLE_CHANNEL_TYPES', () => {
  it('exposes upstream model fetching for VolcEngine Ark and Baidu Qianfan V2 channels', () => {
    expect(MODEL_FETCHABLE_CHANNEL_TYPES.has(45)).toBe(true);
    expect(MODEL_FETCHABLE_CHANNEL_TYPES.has(46)).toBe(true);
  });

  it('registers GPUWorks as channel type 61 with upstream model fetching', () => {
    const option = CHANNEL_OPTIONS.find((item) => item.value === 61);
    expect(option).toBeDefined();
    expect(option.label).toBe('GPUWorks');
    expect(MODEL_FETCHABLE_CHANNEL_TYPES.has(61)).toBe(true);
  });
});
