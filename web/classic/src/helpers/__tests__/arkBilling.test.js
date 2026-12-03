import { describe, expect, it } from 'vitest';
import {
  ARK_TOOL_DEFAULT_PRICES,
  arkBillingTierLabel,
  arkToolCountLine,
  arkToolLabel,
  arkVideoWebSearchLine,
} from '../arkBilling';

describe('arkBilling labels', () => {
  it('has Chinese labels and exact backend default prices', () => {
    expect(arkToolLabel('ark_web_search.doubao')).toBe('方舟·联网搜索（豆包搜索）');
    expect(arkToolLabel('ark_doubao_app.reasoning_search')).toBe('方舟·豆包助手（边想边搜）');
    expect(ARK_TOOL_DEFAULT_PRICES).toMatchObject({
      'ark_web_search.doubao': 20,
      'ark_web_search.search_engine': 4,
      'ark_doubao_app.chat': 100,
      ark_mcp: 0,
      ark_image_process: 0,
      ark_video_web_search: 20,
    });
    expect(Object.keys(ARK_TOOL_DEFAULT_PRICES)).toHaveLength(14);
  });

  it('formats count lines using per-call price', () => {
    expect(arkToolCountLine('ark_web_search.doubao', 1, 20)).toBe('方舟·联网搜索（豆包搜索） 1 次 × ¥0.02');
    expect(arkVideoWebSearchLine(2, 20)).toBe('视频联网搜索 2 次 × ¥0.02');
  });

  it('formats tier display names', () => {
    expect(arkBillingTierLabel('default')).toBe('常规');
    expect(arkBillingTierLabel('flex')).toBe('低优(flex)');
    expect(arkBillingTierLabel('fast')).toBe('低延迟(fast)');
  });
});

describe('buildArkLogDetails', () => {
  it('renders Ark tool, waiver, service tier, cache, image, and video lines', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    const parseTiers = () => [{ label: 'default', cacheStoragePrice: 0.017 }];
    expect(
      buildArkLogDetails(
        {
          ark_tool_usage: { 'ark_web_search.doubao': 1 },
          ark_tool_prices: { 'ark_web_search.doubao': 20 },
          ark_doubao_app_token_waived: true,
          service_tier: 'flex',
          matched_tier: 'flex',
          cache_storage_token_hours: 360,
          image_price_mode: 'per_image',
          image_tier_counts: [{ max_pixels: 2610000, price: 0.13, count: 1 }],
          image_input_count: 1,
          image_input_price: 0.05,
          ark_video_web_search_count: 2,
          ark_video_web_search_price: 20,
        },
        parseTiers,
      ),
    ).toEqual([
      '方舟·联网搜索（豆包搜索） 1 次 × ¥0.02',
      '豆包助手：模型 token 不另计费',
      '服务档位：低优(flex)',
      '显式缓存存储 360 token·小时 × ¥0.017/M = ¥0.00000612',
      '按张计费：≤261万像素 1 张 × ¥0.13',
      '参考图 1 张 × ¥0.05',
      '视频联网搜索 2 次 × ¥0.02',
    ]);
  });

  it('returns no lines for ordinary logs', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    expect(buildArkLogDetails({ model_ratio: 1 }, () => [])).toEqual([]);
  });
});
