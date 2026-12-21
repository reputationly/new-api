import { describe, expect, it } from 'vitest';
import {
  normalizeScopePolicy,
  normalizeScopes,
  renamePolicyInScopes,
} from '../SettingsModerationPolicy';

describe('审核分组/渠道配置的旧值归一化', () => {
  it('旧的 Mode 同时落到输入文本和输入媒体，不猜产物模式', () => {
    const got = normalizeScopePolicy({ mode: 'observe', policy: '严格' });
    expect(got.input_text_mode).toBe('observe');
    expect(got.input_media_mode).toBe('observe');
    expect(got.output_mode).toBe('');
    expect(got.input_text_policy).toBe('严格');
    expect(got.input_media_policy).toBe('严格');
    expect(got.output_policy).toBe('严格');
    expect(got.keyword_mode).toBe('');
    expect(got.mode).toBeUndefined();
    expect(got.policy).toBeUndefined();
  });

  it('新字段已存在时不被旧值覆盖', () => {
    const got = normalizeScopePolicy({
      mode: 'blocking',
      input_text_mode: 'off',
      policy: '标准',
      output_policy: '严格',
    });
    expect(got.input_text_mode).toBe('off');
    expect(got.input_media_mode).toBe('blocking');
    expect(got.input_text_policy).toBe('标准');
    expect(got.output_policy).toBe('严格');
  });

  it('空壳与没有实际配置的条目会被剔掉', () => {
    expect(
      normalizeScopes({
        empty: { mode: '', policy: '' },
        vip: { mode: 'observe' },
      }),
    ).toEqual({
      vip: {
        input_text_mode: 'observe',
        input_text_policy: '',
        input_media_mode: 'observe',
        input_media_policy: '',
        output_mode: '',
        output_policy: '',
        keyword_mode: '',
      },
    });
  });

  it('新界面显式添加的分组即使还没填字段也要保留', () => {
    const got = normalizeScopes({ vip: {} }, { keepEmpty: true });
    expect(Object.keys(got)).toEqual(['vip']);
    expect(got.vip.input_text_mode).toBe('');
  });

  it('改名策略时同时更新输入、媒体、产物三个策略引用', () => {
    const scopes = {
      vip: {
        input_text_policy: '严格',
        input_media_policy: '严格',
        output_policy: '严格',
      },
      default: { input_text_policy: '标准' },
    };
    const got = renamePolicyInScopes(scopes, '严格', '超严格');
    expect(got.vip).toMatchObject({
      input_text_policy: '超严格',
      input_media_policy: '超严格',
      output_policy: '超严格',
    });
    expect(got.default.input_text_policy).toBe('标准');
    expect(scopes.vip.input_text_policy).toBe('严格');
  });
});
