import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useNavigation } from '../useNavigation';

const t = (key) => key;

const baseModules = {
  home: true,
  console: true,
  pricing: { enabled: true, requireAuth: false },
  docs: true,
  about: true,
};

const assistantLink = 'https://example.com/download';

const findAssistant = (links) =>
  links.find((link) => link.itemKey === 'assistant');

const findModelTest = (links) =>
  links.find((link) => link.itemKey === 'modelTest');

describe('useNavigation', () => {
  it('配置了地址且模块开启时显示蒜狸小助手入口', () => {
    const { result } = renderHook(() =>
      useNavigation(t, '', { ...baseModules, assistant: true }, assistantLink),
    );

    expect(findAssistant(result.current.mainNavLinks)).toEqual({
      text: '蒜狸小助手',
      itemKey: 'assistant',
      to: '/assistant',
    });
  });

  it('未配置地址时不显示蒜狸小助手入口', () => {
    const { result } = renderHook(() =>
      useNavigation(t, '', { ...baseModules, assistant: true }, ''),
    );

    expect(findAssistant(result.current.mainNavLinks)).toBeUndefined();
  });

  it('显式关闭时不显示蒜狸小助手入口', () => {
    const { result } = renderHook(() =>
      useNavigation(t, '', { ...baseModules, assistant: false }, assistantLink),
    );

    expect(findAssistant(result.current.mainNavLinks)).toBeUndefined();
  });

  it('旧配置缺少 assistant 键时默认显示蒜狸小助手入口', () => {
    const { result } = renderHook(() =>
      useNavigation(t, '', baseModules, assistantLink),
    );

    expect(findAssistant(result.current.mainNavLinks)).toBeDefined();
  });

  it('登录用户且模型服务测试开启时显示入口', () => {
    const { result } = renderHook(() =>
      useNavigation(
        t,
        '',
        {
          ...baseModules,
          modelTest: { enabled: true, requireAuth: true },
        },
        assistantLink,
        true,
      ),
    );

    expect(findModelTest(result.current.mainNavLinks)).toEqual({
      text: '模型服务测试',
      itemKey: 'modelTest',
      isExternal: true,
      externalLink: '/api/model-test/start',
    });
  });

  it('未登录用户即使在配置中开启也看不到模型服务测试入口', () => {
    const { result } = renderHook(() =>
      useNavigation(
        t,
        '',
        {
          ...baseModules,
          modelTest: { enabled: true, requireAuth: false },
        },
        assistantLink,
        false,
      ),
    );

    expect(findModelTest(result.current.mainNavLinks)).toBeUndefined();
  });

  it('显式关闭或旧配置缺省时不显示模型服务测试入口', () => {
    const { result: disabled } = renderHook(() =>
      useNavigation(
        t,
        '',
        { ...baseModules, modelTest: { enabled: false, requireAuth: true } },
        assistantLink,
        true,
      ),
    );
    expect(findModelTest(disabled.current.mainNavLinks)).toBeUndefined();

    const { result: legacy } = renderHook(() =>
      useNavigation(t, '', baseModules, assistantLink, true),
    );
    expect(findModelTest(legacy.current.mainNavLinks)).toBeUndefined();
  });
});
