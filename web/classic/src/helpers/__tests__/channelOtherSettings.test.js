import { describe, expect, it } from 'vitest';
import {
  parseChannelOtherSettings,
  writeChannelOtherSetting,
} from '../channelOtherSettings';

describe('channel other settings JSON', () => {
  it('round-trips ark_web_search_enabled without dropping existing keys', () => {
    const initial = JSON.stringify({ allow_service_tier: true, region: 'cn-beijing' });
    const enabled = writeChannelOtherSetting(initial, 'ark_web_search_enabled', true);
    expect(parseChannelOtherSettings(enabled)).toEqual({
      allow_service_tier: true,
      region: 'cn-beijing',
      ark_web_search_enabled: true,
    });

    const disabled = writeChannelOtherSetting(enabled, 'ark_web_search_enabled', false);
    expect(parseChannelOtherSettings(disabled).ark_web_search_enabled).toBe(false);
    expect(parseChannelOtherSettings(disabled).allow_service_tier).toBe(true);
  });

  it('starts from an empty object for absent or invalid settings JSON', () => {
    expect(parseChannelOtherSettings('')).toEqual({});
    expect(parseChannelOtherSettings('not-json')).toEqual({});
    expect(parseChannelOtherSettings('[]')).toEqual({});
  });
});
