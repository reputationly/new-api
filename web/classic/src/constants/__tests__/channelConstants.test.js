import { describe, expect, it } from 'vitest';
import { MODEL_FETCHABLE_CHANNEL_TYPES } from '../channel.constants';

describe('MODEL_FETCHABLE_CHANNEL_TYPES', () => {
  it('exposes upstream model fetching for VolcEngine Ark and Baidu Qianfan V2 channels', () => {
    expect(MODEL_FETCHABLE_CHANNEL_TYPES.has(45)).toBe(true);
    expect(MODEL_FETCHABLE_CHANNEL_TYPES.has(46)).toBe(true);
  });
});
