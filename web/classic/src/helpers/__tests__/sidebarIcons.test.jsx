import { describe, expect, it } from 'vitest';
import { getLucideIcon } from '../render';

// 与 SiderBar 里的 itemKey 一一对应；新增菜单时同步补这里，避免漏挂图标。
const SIDEBAR_ICON_KEYS = [
  'detail',
  'token',
  'log',
  'midjourney',
  'task',
  'topup',
  'personal',
  'arkAssets',
  'arkCredentials',
  'myfeedback',
  'subAccounts',
  'bossDashboard',
  'channel',
  'reconcile',
  'subscription',
  'group',
  'topup-package',
  'models',
  'modelPricing',
  'deployment',
  'playgroundAdmin',
  'redemption',
  'user',
  'arkAssetsAdmin',
  'moderationLogs',
  'feedback',
  'userFeedback',
  'kyc',
  'enterprise',
  'bankTransfer',
  'setting',
  'playground',
  'image',
  'video',
  'audio',
  'music',
  'chat',
];

describe('sidebar icons', () => {
  it('gives every sidebar item a distinct icon', () => {
    const iconTypes = SIDEBAR_ICON_KEYS.map((key) => getLucideIcon(key).type);
    expect(new Set(iconTypes).size).toBe(SIDEBAR_ICON_KEYS.length);
  });

  it('does not fall back to CircleUser for known sidebar items', () => {
    const fallbackType = getLucideIcon('__unknown_sidebar_key__').type;
    for (const key of SIDEBAR_ICON_KEYS) {
      expect(getLucideIcon(key).type, key).not.toBe(fallbackType);
    }
  });
});
