export const PASSWORD_SETUP_REMINDER_TTL_MS = 24 * 60 * 60 * 1000;

const dismissedAtKey = (userId) =>
  `password-setup-reminder-dismissed-at:${userId}`;

export function isPasswordSetupReminderDismissed(userId, now = Date.now()) {
  if (!userId) return false;
  try {
    const dismissedAt = Number(
      window.localStorage.getItem(dismissedAtKey(userId)),
    );
    if (!Number.isFinite(dismissedAt) || dismissedAt <= 0) return false;
    const elapsed = now - dismissedAt;
    return elapsed >= 0 && elapsed < PASSWORD_SETUP_REMINDER_TTL_MS;
  } catch (_) {
    return false;
  }
}

export function dismissPasswordSetupReminder(userId, now = Date.now()) {
  if (!userId) return;
  try {
    window.localStorage.setItem(dismissedAtKey(userId), String(now));
  } catch (_) {
    // 隐私模式等存储不可用时忽略；本次关闭有效，下次打开仍会提示。
  }
}
