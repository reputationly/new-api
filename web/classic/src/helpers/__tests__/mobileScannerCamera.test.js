import { describe, expect, it, vi } from 'vitest';
import {
  SCANNER_VIDEO_CONSTRAINTS,
  applyCameraSettings,
  buildCameraSettings,
  buildTapFocus,
} from '../../../../mobile/src/utils/scannerCamera';

// web/mobile 没有自己的测试环境，扫码相机的纯函数放在这里测。

describe('SCANNER_VIDEO_CONSTRAINTS', () => {
  it('始终按横屏主方向请求分辨率，不随屏幕方向交换宽高', () => {
    expect(SCANNER_VIDEO_CONSTRAINTS.width.ideal).toBe(1280);
    expect(SCANNER_VIDEO_CONSTRAINTS.height.ideal).toBe(720);
  });
});

describe('buildCameraSettings', () => {
  it('支持时把连续对焦和变焦复位合并成一份设置', () => {
    expect(
      buildCameraSettings(
        { focusMode: ['single-shot', 'continuous'], zoom: { min: 1, max: 8 } },
        { zoom: 2 },
      ),
    ).toEqual({ focusMode: 'continuous', zoom: 1 });
  });

  it('读不到能力时不下发任何设置，避免白白清掉分辨率约束', () => {
    expect(buildCameraSettings(undefined, undefined)).toEqual({});
    expect(buildCameraSettings({}, { zoom: 2 })).toEqual({});
  });

  it.each([
    ['没有被放大时不动变焦', { min: 1, max: 8 }, 1, {}],
    ['超广角倍率不会被拉回 1 倍', { min: 0.5, max: 8 }, 0.5, {}],
    ['最小值大于 1 时退到最小值', { min: 100, max: 400 }, 200, { zoom: 100 }],
    ['已经在最小值时不动变焦', { min: 100, max: 400 }, 100, {}],
  ])('%s', (_name, zoom, current, expected) => {
    expect(buildCameraSettings({ zoom }, { zoom: current })).toEqual(expected);
  });
});

describe('buildTapFocus', () => {
  const center = [{ x: 0.5, y: 0.5 }];

  it('优先使用 single-shot，支持兴趣点时对准画面中心', () => {
    const capabilities = { focusMode: ['continuous', 'single-shot'] };
    expect(buildTapFocus(capabilities, true)).toEqual({
      focusMode: 'single-shot',
      pointsOfInterest: center,
    });
    expect(buildTapFocus(capabilities, false)).toEqual({
      focusMode: 'single-shot',
    });
  });

  it('只有连续对焦时必须支持兴趣点才提供点击对焦', () => {
    const capabilities = { focusMode: ['continuous'] };
    expect(buildTapFocus(capabilities, true)).toEqual({
      focusMode: 'continuous',
      pointsOfInterest: center,
    });
    expect(buildTapFocus(capabilities, false)).toBeNull();
    expect(buildTapFocus({}, true)).toBeNull();
  });
});

describe('applyCameraSettings', () => {
  const settings = { focusMode: 'continuous', zoom: 1 };

  it('一次提交分辨率和全部相机设置', async () => {
    const apply = vi.fn().mockResolvedValue();
    await applyCameraSettings({ streamVideoConstraintsApply: apply }, settings);
    expect(apply).toHaveBeenCalledTimes(1);
    expect(apply.mock.calls[0][0]).toEqual({
      ...SCANNER_VIDEO_CONSTRAINTS,
      advanced: [settings],
    });
  });

  it('浏览器拒绝混合约束时只提交相机设置', async () => {
    const apply = vi
      .fn()
      .mockRejectedValueOnce(new Error('mixing not supported'))
      .mockResolvedValueOnce();
    await applyCameraSettings({ streamVideoConstraintsApply: apply }, settings);
    expect(apply.mock.calls[1][0]).toEqual({ advanced: [settings] });
  });
});
