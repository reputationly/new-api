import { describe, expect, it } from 'vitest';
import {
  parsePointsAdminOptions,
  POINTS_ADMIN_OPTION_KEYS,
} from '../pointsAdmin';

describe('parsePointsAdminOptions', () => {
  it('把布尔 key 的字符串值转成布尔，其余值保持原样', () => {
    const parsed = parsePointsAdminOptions([
      { key: 'points_setting.enabled', value: 'true' },
      { key: 'points_setting.require_kyc', value: 'false' },
      { key: 'checkin_setting.enabled', value: '1' },
      { key: 'checkin_setting.min_points', value: '10' },
      { key: 'points_setting.enabled_channels', value: '[1,2]' },
    ]);

    expect(parsed['points_setting.enabled']).toBe(true);
    expect(parsed['points_setting.require_kyc']).toBe(false);
    expect(parsed['checkin_setting.enabled']).toBe(true);
    expect(parsed['checkin_setting.min_points']).toBe('10');
    expect(parsed['points_setting.enabled_channels']).toBe('[1,2]');
  });

  it('兼容对象 map 形式的响应', () => {
    const parsed = parsePointsAdminOptions({
      'points_setting.enabled': 'true',
      'points_setting.quota_per_point': '684.93',
    });
    expect(parsed['points_setting.enabled']).toBe(true);
    expect(parsed['points_setting.quota_per_point']).toBe('684.93');
  });

  it('空响应或脏数据不抛错', () => {
    expect(parsePointsAdminOptions(null)).toEqual({});
    expect(parsePointsAdminOptions(undefined)).toEqual({});
    expect(parsePointsAdminOptions('oops')).toEqual({});
    expect(
      parsePointsAdminOptions([
        null,
        {},
        { key: '', value: 'x' },
        { value: 1 },
      ]),
    ).toEqual({});
  });

  it('声明了接口契约里的全部可管理 key', () => {
    expect(POINTS_ADMIN_OPTION_KEYS).toEqual(
      expect.arrayContaining([
        'checkin_setting.enabled',
        'checkin_setting.min_quota',
        'checkin_setting.max_quota',
        'checkin_setting.reward_type',
        'checkin_setting.min_points',
        'checkin_setting.max_points',
        'checkin_setting.points_expire_weeks',
        'points_setting.enabled',
        'points_setting.require_kyc',
        'points_setting.quota_per_point',
        'points_setting.kyc_verified_points',
        'points_setting.kyc_inviter_points',
        'points_setting.kyc_verified_expire_days',
        'points_setting.kyc_inviter_expire_days',
        'points_setting.enabled_channels',
        'points_setting.channel_rewards',
      ]),
    );
  });
});
