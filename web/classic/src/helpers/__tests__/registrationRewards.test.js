import { describe, expect, it } from 'vitest';
import {
  buildRegistrationDrafts,
  buildRegistrationRulesPayload,
  canDisableClosedRegistrationRule,
  countRegistrationMethods,
  getRegistrationDraft,
  isClosedRegistrationPendingDisable,
  normalizeRegisterRule,
  normalizeRegistrationRewards,
  registrationDraftsKey,
  validateRegistrationDraft,
  validateRegistrationRules,
} from '../registrationRewards';

const openPassword = {
  method: 'password',
  name: '邮箱 / 密码注册',
  kind: 'password',
  open: true,
  reason: '',
  rule: { enabled: false, points: 0, expire_days: 0 },
};

const openCustom = {
  method: 'custom:12',
  name: '江城模镜',
  kind: 'custom_oauth',
  provider_id: 12,
  slug: 'jiangcheng-mojing',
  open: true,
  reason: '',
  rule: { enabled: true, points: 100, expire_days: 30 },
};

const closedGithub = {
  method: 'github',
  name: 'GitHub',
  kind: 'builtin_oauth',
  open: false,
  reason: 'method_disabled',
  rule: { enabled: true, points: 50, expire_days: 10 },
};

const closedDiscord = {
  method: 'discord',
  name: 'Discord',
  kind: 'builtin_oauth',
  open: false,
  reason: 'method_disabled',
  rule: { enabled: false, points: 0, expire_days: 0 },
};

describe('normalizeRegisterRule / normalizeRegistrationRewards', () => {
  it('缺失或非法字段收敛为未开启/0', () => {
    expect(normalizeRegisterRule(undefined)).toEqual({
      enabled: false,
      points: 0,
      expire_days: 0,
    });
    expect(
      normalizeRegisterRule({
        enabled: 'true',
        points: '12.9',
        expire_days: -3,
      }),
    ).toEqual({ enabled: true, points: 12, expire_days: 0 });
    expect(
      normalizeRegisterRule({ enabled: 1, points: 0, expire_days: 9999 }),
    ).toEqual({ enabled: true, points: 0, expire_days: 3650 });
  });

  it('保留 API 返回的方法顺序与名称，不硬编码方法列表', () => {
    const normalized = normalizeRegistrationRewards({
      register_enabled: true,
      methods: [
        openPassword,
        {
          method: 'custom:99',
          name: '新 OAuth',
          kind: 'custom_oauth',
          open: true,
        },
        closedGithub,
      ],
    });
    expect(normalized.registerEnabled).toBe(true);
    expect(normalized.methods.map((m) => m.method)).toEqual([
      'password',
      'custom:99',
      'github',
    ]);
    expect(normalized.methods[1].name).toBe('新 OAuth');
    expect(normalized.methods[1].rule).toEqual({
      enabled: false,
      points: 0,
      expire_days: 0,
    });
  });

  it('只有显式 false 才认为全站注册关闭', () => {
    expect(
      normalizeRegistrationRewards({ register_enabled: false }).registerEnabled,
    ).toBe(false);
    expect(normalizeRegistrationRewards({}).registerEnabled).toBe(true);
    expect(normalizeRegistrationRewards(null).methods).toEqual([]);
  });
});

describe('注册奖励草稿与校验', () => {
  it('默认草稿来自每个方法的 rule', () => {
    const drafts = buildRegistrationDrafts([openPassword, openCustom]);
    expect(drafts.password).toEqual({
      enabled: false,
      points: 0,
      expire_days: 0,
    });
    expect(drafts['custom:12']).toEqual({
      enabled: true,
      points: 100,
      expire_days: 30,
    });
    expect(getRegistrationDraft(closedGithub, {})).toEqual({
      enabled: true,
      points: 50,
      expire_days: 10,
    });
  });

  it('开启赠分时积分必须大于 0，关闭时允许 0', () => {
    expect(
      validateRegistrationDraft(openPassword, {
        enabled: true,
        points: 0,
        expire_days: 0,
      }),
    ).toBe('开启注册赠分时，赠送积分必须大于 0');
    expect(
      validateRegistrationDraft(openPassword, {
        enabled: false,
        points: 0,
        expire_days: 0,
      }),
    ).toBeNull();
    expect(
      validateRegistrationDraft(openPassword, {
        enabled: true,
        points: 10,
        expire_days: 0,
      }),
    ).toBeNull();
  });

  it('积分必须是非负整数，有效期必须是 0~3650 的整数', () => {
    expect(
      validateRegistrationDraft(openPassword, {
        enabled: true,
        points: -1,
        expire_days: 0,
      }),
    ).toBe('赠送积分必须是不小于 0 的整数');
    expect(
      validateRegistrationDraft(openPassword, {
        enabled: true,
        points: 1.5,
        expire_days: 0,
      }),
    ).toBe('赠送积分必须是不小于 0 的整数');
    expect(
      validateRegistrationDraft(openPassword, {
        enabled: true,
        points: 10,
        expire_days: 3651,
      }),
    ).toBe('有效期必须是 0 到 3650 之间的整数');
    expect(
      validateRegistrationDraft(openPassword, {
        enabled: true,
        points: 10,
        expire_days: -1,
      }),
    ).toBe('有效期必须是 0 到 3650 之间的整数');
  });

  it('关闭的注册方式跳过校验，存量值只读保留', () => {
    expect(
      validateRegistrationDraft(closedGithub, {
        enabled: true,
        points: 0,
        expire_days: 99999,
      }),
    ).toBeNull();
    expect(
      validateRegistrationRules([closedGithub], {
        github: { enabled: true, points: 0, expire_days: 99999 },
      }),
    ).toBeNull();
  });

  it('校验返回第一个出错的方法，供界面提示具体是哪一行', () => {
    const methods = [openPassword, openCustom, closedGithub];
    const invalid = validateRegistrationRules(methods, {
      password: { enabled: true, points: 0, expire_days: 0 },
      'custom:12': openCustom.rule,
      github: closedGithub.rule,
    });
    expect(invalid).toEqual({
      method: 'password',
      name: '邮箱 / 密码注册',
      message: '开启注册赠分时，赠送积分必须大于 0',
    });
  });
});

describe('保存 payload', () => {
  it('canDisableClosedRegistrationRule 只允许关闭已启用的存量规则', () => {
    expect(canDisableClosedRegistrationRule(closedGithub)).toBe(true);
    expect(canDisableClosedRegistrationRule(closedDiscord)).toBe(false);
    expect(canDisableClosedRegistrationRule(openCustom)).toBe(false);
  });

  it('识别关闭行的待停用草稿', () => {
    const drafts = buildRegistrationDrafts([closedGithub, closedDiscord]);
    expect(isClosedRegistrationPendingDisable(closedGithub, drafts)).toBe(
      false,
    );
    expect(
      isClosedRegistrationPendingDisable(closedGithub, {
        ...drafts,
        github: { ...drafts.github, enabled: false },
      }),
    ).toBe(true);
    expect(
      isClosedRegistrationPendingDisable(closedDiscord, {
        ...drafts,
        discord: { ...drafts.discord, enabled: true },
      }),
    ).toBe(false);
  });

  it('提交开放方法与待停用的关闭行；关闭行按原始值停用', () => {
    const methods = [openPassword, openCustom, closedGithub, closedDiscord];
    const drafts = {
      password: { enabled: true, points: 50, expire_days: 0 },
      'custom:12': { enabled: true, points: 100, expire_days: 30 },
      // 关闭行草稿里的数值即使被改过，也不能带进 payload
      github: { enabled: false, points: 0, expire_days: 0 },
      discord: { enabled: false, points: 0, expire_days: 0 },
    };
    expect(buildRegistrationRulesPayload(methods, drafts)).toEqual([
      { method: 'password', enabled: true, points: 50, expire_days: 0 },
      { method: 'custom:12', enabled: true, points: 100, expire_days: 30 },
      { method: 'github', enabled: false, points: 50, expire_days: 10 },
    ]);
  });

  it('未改动的关闭行、没有启用存量规则的关闭行都不提交', () => {
    const methods = [openPassword, closedGithub, closedDiscord];
    const drafts = buildRegistrationDrafts(methods);
    expect(buildRegistrationRulesPayload(methods, drafts)).toEqual([
      { method: 'password', enabled: false, points: 0, expire_days: 0 },
    ]);
  });

  it('脏检查纳入关闭行待停用状态', () => {
    const methods = [openPassword, closedGithub];
    const baseline = buildRegistrationDrafts(methods);
    const pendingDisable = {
      ...baseline,
      github: { ...baseline.github, enabled: false },
    };
    expect(registrationDraftsKey(methods, pendingDisable)).not.toBe(
      registrationDraftsKey(methods, baseline),
    );
    // 撤销更改恢复 baseline 后不再有变化
    expect(registrationDraftsKey(methods, structuredClone(baseline))).toBe(
      registrationDraftsKey(methods, baseline),
    );
  });

  it('脏检查基于实际提交的 payload', () => {
    const methods = [openPassword, closedGithub];
    const baseline = buildRegistrationDrafts(methods);
    expect(registrationDraftsKey(methods, baseline)).toBe(
      registrationDraftsKey(methods, { ...baseline }),
    );
    const changed = {
      ...baseline,
      password: { enabled: false, points: 20, expire_days: 0 },
    };
    expect(registrationDraftsKey(methods, changed)).not.toBe(
      registrationDraftsKey(methods, baseline),
    );
  });

  it('统计开放数量', () => {
    expect(
      countRegistrationMethods([openPassword, openCustom, closedGithub]),
    ).toEqual({
      total: 3,
      open: 2,
    });
    expect(countRegistrationMethods(null)).toEqual({ total: 0, open: 0 });
  });
});
