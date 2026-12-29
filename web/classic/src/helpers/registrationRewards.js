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

/** 只校验开放中的行；关闭的入口不可编辑，任何存量值原样保留。 */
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

/** 保存时只提交开放中的注册方式；关闭行的规则由后端保留。 */
export function buildRegistrationRulesPayload(methods, drafts) {
  return (Array.isArray(methods) ? methods : [])
    .filter((method) => method && method.open && method.method)
    .map((method) => {
      const draft = getRegistrationDraft(method, drafts);
      const points = Number(draft.points);
      const expireDays = Number(draft.expire_days);
      return {
        method: method.method,
        enabled: !!draft.enabled,
        points: Number.isFinite(points) && points >= 0 ? Math.floor(points) : 0,
        expire_days:
          Number.isFinite(expireDays) && expireDays >= 0
            ? Math.floor(expireDays)
            : 0,
      };
    });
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
