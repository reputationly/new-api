import { afterEach, describe, expect, it } from 'vitest';

import {
  dismissPasswordSetupReminder,
  isPasswordSetupReminderDismissed,
  PASSWORD_SETUP_REMINDER_TTL_MS,
} from '../passwordSetupReminder';

afterEach(() => {
  localStorage.clear();
});

describe('本地密码提醒的关闭记录', () => {
  it('24 小时内不再提醒，到点后恢复', () => {
    const now = 1_800_000_000_000;
    dismissPasswordSetupReminder(7, now);

    expect(isPasswordSetupReminderDismissed(7, now + 1)).toBe(true);
    expect(
      isPasswordSetupReminderDismissed(
        7,
        now + PASSWORD_SETUP_REMINDER_TTL_MS - 1,
      ),
    ).toBe(true);
    expect(
      isPasswordSetupReminderDismissed(7, now + PASSWORD_SETUP_REMINDER_TTL_MS),
    ).toBe(false);
  });

  it('按用户分别记录关闭时间', () => {
    const now = 1_800_000_000_000;
    dismissPasswordSetupReminder(7, now);

    expect(isPasswordSetupReminderDismissed(7, now + 1)).toBe(true);
    expect(isPasswordSetupReminderDismissed(8, now + 1)).toBe(false);
  });

  it('忽略无效记录和未来时间', () => {
    localStorage.setItem('password-setup-reminder-dismissed-at:7', 'invalid');
    expect(isPasswordSetupReminderDismissed(7)).toBe(false);

    const now = 1_800_000_000_000;
    localStorage.setItem(
      'password-setup-reminder-dismissed-at:7',
      String(now + 60_000),
    );
    expect(isPasswordSetupReminderDismissed(7, now)).toBe(false);
  });
});
