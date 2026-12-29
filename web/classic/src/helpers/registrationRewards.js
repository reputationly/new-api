export const DEFAULT_REGISTER_RULE = Object.freeze({
  enabled: false,
  points: 0,
  expire_days: 0,
});

const toFiniteNumber = (value) => {
  if (value === '' || value === null || value === undefined) return NaN;
  const n = Number(value);
  return Number.isFinite(n) ? n : NaN;
};

const toBool = (value) =>
  value === true || value === 1 || value === '1' || value === 'true';

/** 将后端返回的规则收敛成表单可用的形状，缺字段一律按未开启/0 处理。 */
export function normalizeRegisterRule(rule) {
  const raw = rule && typeof rule === 'object' ? rule : {};
  const points = toFiniteNumber(raw.points);
  const expireDays = toFiniteNumber(raw.expire_days);
  return {
    enabled: toBool(raw.enabled),
    points: Number.isFinite(points) && points > 0 ? Math.floor(points) : 0,
    expire_days:
      Number.isFinite(expireDays) && expireDays > 0
        ? Math.min(3650, Math.floor(expireDays))
        : 0,
  };
}

export function normalizeRegistrationRewards(payload) {
  const registerEnabled = payload?.register_enabled !== false;
  const methods = Array.isArray(payload?.methods)
    ? payload.methods
        .filter((m) => m && typeof m.method === 'string' && m.method)
        .map((m) => ({
          ...m,
          name: m.name || m.method,
          kind: m.kind || '',
          open: registerEnabled && !!m.open,
          reason: typeof m.reason === 'string' ? m.reason : '',
          rule: normalizeRegisterRule(m.rule),
        }))
    : [];
  return {
    registerEnabled,
    methods,
  };
}

/** 每个注册方式当前应显示的草稿值。 */
export function buildRegistrationDrafts(methods) {
  const drafts = {};
  (Array.isArray(methods) ? methods : []).forEach((method) => {
    if (!method || !method.method) return;
    drafts[method.method] = normalizeRegisterRule(method.rule);
  });
  return drafts;
}

export function getRegistrationDraft(method, drafts) {
  const draft = drafts && method ? drafts[method.method] : undefined;
  return draft ? { ...draft } : normalizeRegisterRule(method?.rule);
}

/** 关闭的入口不能启用或改数值；仅已启用的存量规则允许在这里关闭。 */
export function canDisableClosedRegistrationRule(method) {
  if (!method || method.open) return false;
  return normalizeRegisterRule(method.rule).enabled;
}

/** 关闭行是否处于「待停用」草稿状态（保存时发 enabled:false）。 */
export function isClosedRegistrationPendingDisable(method, drafts) {
  if (!canDisableClosedRegistrationRule(method)) return false;
  const draft = getRegistrationDraft(method, drafts);
  return !toBool(draft.enabled);
}

/** 只校验开放中的行；关闭的入口不可编辑数值，任何存量值原样保留。 */
export function validateRegistrationDraft(method, draft) {
  if (!method?.open) return null;
  const enabled = toBool(draft?.enabled);
  const rawPoints = draft?.points;
  const rawExpire = draft?.expire_days;
  const points =
    rawPoints === '' || rawPoints === null || rawPoints === undefined
      ? enabled
        ? NaN
        : 0
      : Number(rawPoints);
  const expireDays =
    rawExpire === '' || rawExpire === null || rawExpire === undefined
      ? enabled
        ? NaN
        : 0
      : Number(rawExpire);

  if (!Number.isFinite(points) || !Number.isInteger(points) || points < 0) {
    return '赠送积分必须是不小于 0 的整数';
  }
  if (enabled && points <= 0) {
    return '开启注册赠分时，赠送积分必须大于 0';
  }
  if (
    !Number.isFinite(expireDays) ||
    !Number.isInteger(expireDays) ||
    expireDays < 0 ||
    expireDays > 3650
  ) {
    return '有效期必须是 0 到 3650 之间的整数';
  }
  return null;
}

export function validateRegistrationRules(methods, drafts) {
  for (const method of Array.isArray(methods) ? methods : []) {
    if (!method?.open) continue;
    const message = validateRegistrationDraft(method, drafts?.[method.method]);
    if (message) {
      return {
        method: method.method,
        name: method.name || method.method,
        message,
      };
    }
  }
  return null;
}

/**
 * 保存时提交全部开放中的注册方式，以及关闭行里「待停用」的存量规则。
 * 关闭行的待停用规则必须带上原始 points/expire_days，后端只接受原值停用；
 * 其余未改动的关闭行不提交，由后端保留。
 */
export function buildRegistrationRulesPayload(methods, drafts) {
  const payload = [];
  (Array.isArray(methods) ? methods : []).forEach((method) => {
    if (!method || !method.method) return;
    if (method.open) {
      const draft = getRegistrationDraft(method, drafts);
      const points = Number(draft.points);
      const expireDays = Number(draft.expire_days);
      payload.push({
        method: method.method,
        enabled: !!draft.enabled,
        points: Number.isFinite(points) && points >= 0 ? Math.floor(points) : 0,
        expire_days:
          Number.isFinite(expireDays) && expireDays >= 0
            ? Math.floor(expireDays)
            : 0,
      });
      return;
    }
    if (isClosedRegistrationPendingDisable(method, drafts)) {
      const stored = normalizeRegisterRule(method.rule);
      payload.push({
        method: method.method,
        enabled: false,
        points: stored.points,
        expire_days: stored.expire_days,
      });
    }
  });
  return payload;
}

export function registrationDraftsKey(methods, drafts) {
  return JSON.stringify(buildRegistrationRulesPayload(methods, drafts));
}

export function countRegistrationMethods(methods) {
  const list = Array.isArray(methods) ? methods : [];
  return {
    total: list.length,
    open: list.filter((method) => method?.open).length,
  };
}
