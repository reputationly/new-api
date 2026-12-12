import { describe, it, expect } from 'vitest';
import {
  assetTypeForFileName,
  guessAssetTypeFromUrl,
  validateAssetFileBasic,
  validateImageDimensions,
  validateMediaDuration,
  certStatusText,
  eligibilitySourceText,
  usageBarColor,
  autoAssetRetentionHint,
  priceHint,
} from '../arkAsset';

describe('arkAsset 文件校验', () => {
  it('白名单扩展名识别', () => {
    expect(assetTypeForFileName('a.JPG')).toBe('Image');
    expect(assetTypeForFileName('a.heic')).toBe('Image');
    expect(assetTypeForFileName('a.mp4')).toBe('Video');
    expect(assetTypeForFileName('a.mov')).toBe('Video');
    expect(assetTypeForFileName('a.wav')).toBe('Audio');
    expect(assetTypeForFileName('a.mp3')).toBe('Audio');
    expect(assetTypeForFileName('a.mkv')).toBe('');
    expect(assetTypeForFileName('a.m4a')).toBe('');
    expect(assetTypeForFileName('noext')).toBe('');
  });

  it('URL 类型推断（query/fragment 不影响）', () => {
    expect(guessAssetTypeFromUrl('https://x/a.png?sig=1')).toBe('Image');
    expect(guessAssetTypeFromUrl('https://x/a.mp4#f')).toBe('Video');
    expect(guessAssetTypeFromUrl('https://x/noext?sig=1')).toBe('');
    expect(guessAssetTypeFromUrl('https://x/a.webm')).toBe('');
  });

  it('大小上限', () => {
    expect(validateAssetFileBasic('a.png', 1024).error).toBe('');
    expect(validateAssetFileBasic('a.png', 31 * 1024 * 1024).error).toContain(
      '30MB',
    );
    expect(validateAssetFileBasic('a.mp4', 201 * 1024 * 1024).error).toContain(
      '200MB',
    );
    expect(validateAssetFileBasic('a.mp3', 16 * 1024 * 1024).error).toContain(
      '15MB',
    );
    expect(validateAssetFileBasic('a.exe', 100).error).toContain(
      '不支持的文件类型',
    );
  });

  it('图片边长与宽高比', () => {
    expect(validateImageDimensions(1000, 1000)).toBe('');
    expect(validateImageDimensions(299, 1000)).toContain('边长');
    expect(validateImageDimensions(6001, 1000)).toContain('边长');
    expect(validateImageDimensions(2500, 1000)).toBe(''); // ratio 恰好 2.5 为边界内
    expect(validateImageDimensions(2600, 1000)).toContain('宽高比');
    expect(validateImageDimensions(1000, 2600)).toContain('宽高比');
    expect(validateImageDimensions(2400, 1000)).toBe('');
  });

  it('音视频时长', () => {
    expect(validateMediaDuration('Video', 10)).toBe('');
    expect(validateMediaDuration('Video', 1)).toContain('2–15');
    expect(validateMediaDuration('Video', 16)).toContain('2–15');
    expect(validateMediaDuration('Audio', 15)).toBe('');
    expect(validateMediaDuration('Audio', 15.1)).toContain('2–15');
    expect(validateMediaDuration('Image', 0)).toBe('');
  });
});

describe('arkAsset 状态文案映射', () => {
  it('认证状态', () => {
    expect(certStatusText(0)).toBe('未提交');
    expect(certStatusText(1)).toBe('审核中');
    expect(certStatusText(2)).toBe('已通过');
    expect(certStatusText(3)).toBe('已驳回');
    expect(certStatusText(99)).toBe('未提交');
  });

  it('资格来源', () => {
    expect(eligibilitySourceText('kyc')).toBe('实名认证');
    expect(eligibilitySourceText('admin_grant')).toBe('管理员开放');
    expect(eligibilitySourceText('none')).toBe('无资格');
    expect(eligibilitySourceText('whatever')).toBe('无资格');
  });

  it('用量条颜色 80% 黄 100% 红', () => {
    expect(usageBarColor(50, 100)).toBe('green');
    expect(usageBarColor(80, 100)).toBe('yellow');
    expect(usageBarColor(99, 100)).toBe('yellow');
    expect(usageBarColor(100, 100)).toBe('red');
    expect(usageBarColor(5, 0)).toBe('green');
  });

  it('自动素材存活提示', () => {
    const now = 1000 * 86400;
    expect(autoAssetRetentionHint(997 * 86400, 7, now)).toBe(
      '最后使用于 3 天前，超过 7 天未使用将自动清理',
    );
  });

  it('费用提示', () => {
    expect(priceHint(3, 0.1, 0.8)).toBe(
      '本次入库 3 个，预计扣费 ¥0.24（已含分组倍率），处理失败自动退回',
    );
    expect(priceHint(3, 0, 0.8)).toBe('');
  });
});
