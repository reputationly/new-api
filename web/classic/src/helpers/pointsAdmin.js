import { toBoolean } from './boolean';

export const POINTS_ADMIN_OPTIONS_ENDPOINT = '/api/points/admin/options';
export const POINTS_ADMIN_REGISTRATION_REWARDS_ENDPOINT =
  '/api/points/admin/registration-rewards';

export const POINTS_ADMIN_OPTION_KEYS = [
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
];

const BOOLEAN_OPTION_KEYS = new Set([
  'checkin_setting.enabled',
  'points_setting.enabled',
  'points_setting.require_kyc',
]);

/**
 * `/api/points/admin/options` 返回 `[{ key, value }]`，value 与 /api/option/
 * 一样是字符串。表单里的 Switch 需要真正的布尔值，否则 "false" 会被当成 truthy；
 * 其余字段保持原样（数组字段仍由各组件从 JSON 字符串解析，避免改动写入格式）。
 * 另外兼容对象 map 形式，避免后端返回形状微调时整页空白。
 */
export function parsePointsAdminOptions(data) {
  const options = {};
  const apply = (key, value) => {
    if (typeof key !== 'string' || !key) return;
    options[key] = BOOLEAN_OPTION_KEYS.has(key) ? toBoolean(value) : value;
  };

  if (Array.isArray(data)) {
    data.forEach((item) => {
      if (item && typeof item === 'object') {
        apply(item.key, item.value);
      }
    });
  } else if (data && typeof data === 'object') {
    Object.entries(data).forEach(([key, value]) => apply(key, value));
  }

  return options;
}
