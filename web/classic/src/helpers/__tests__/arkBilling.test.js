import { beforeEach, describe, expect, it } from 'vitest';
import {
  ARK_TOOL_DEFAULT_PRICES,
  arkBillingTierLabel,
  arkToolCountLine,
  arkToolLabel,
  buildArkLogSummaryDetails,
} from '../arkBilling';
import { encodeToBase64 } from '../base64';
import { parseTiersFromExpr } from '../billingExprTerms';

beforeEach(() => {
  localStorage.setItem('quota_display_type', 'CNY');
  localStorage.setItem('quota_per_yuan', '1000000000');
});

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
    expect(arkToolCountLine('ark_web_search.doubao', 1, 20)).toBe(
      '方舟·联网搜索（豆包搜索） 1 次 × ¥0.02 = ¥0.02',
    );
    expect(arkToolCountLine('ark_web_search.doubao', 2, 20, 0.8)).toBe(
      '方舟·联网搜索（豆包搜索） 2 次 × ¥0.02 × 分组倍率 0.8 = ¥0.032',
    );
  });

  it('formats tier display names', () => {
    expect(arkBillingTierLabel('default')).toBe('常规');
    expect(arkBillingTierLabel('flex')).toBe('低优(flex)');
    expect(arkBillingTierLabel('fast')).toBe('低延迟(fast)');
  });
});

describe('buildArkLogDetails', () => {
  it('renders Ark tool, waiver, service tier, and cache lines', async () => {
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
      '方舟·联网搜索（豆包搜索） 1 次 × ¥0.02 = ¥0.02',
      '豆包助手：模型 token 不另计费',
      '服务档位：低优(flex)',
      '显式缓存存储 360 token·小时 × ¥0.017/M = ¥0.00000612',
    ]);
  });

  it('does not duplicate backend-rendered per-image or video web-search lines', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    expect(
      buildArkLogDetails(
        {
          image_price_mode: 'per_image',
          image_tier_counts: [
            { max_pixels: 2610000, price: 0.13, count: 0 },
            { max_pixels: 4630000, price: 0.23, count: 1 },
          ],
          image_input_count: 1,
          image_input_price: 0.05,
          ark_video_web_search_count: 2,
          ark_video_web_search_price: 20,
        },
        () => [],
      ),
    ).toEqual([]);
  });

  it('uses group_ratio in tool-fee subtotals', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    expect(
      buildArkLogDetails(
        {
          group_ratio: 0.8,
          ark_tool_usage: { 'ark_web_search.doubao': 2 },
          ark_tool_prices: { 'ark_web_search.doubao': 20 },
        },
        () => [],
      ),
    ).toEqual([
      '方舟·联网搜索（豆包搜索） 2 次 × ¥0.02 × 分组倍率 0.8 = ¥0.032',
    ]);
  });

  it('treats user_group_ratio as explanatory rather than an extra multiplier', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    expect(
      buildArkLogDetails(
        {
          group_ratio: 0.4,
          user_group_ratio: 0.8,
          ark_tool_usage: { 'ark_web_search.doubao': 1 },
          ark_tool_prices: { 'ark_web_search.doubao': 20 },
        },
        () => [],
      ),
    ).toEqual([
      '方舟·联网搜索（豆包搜索） 1 次 × ¥0.02 × 分组倍率 0.4 = ¥0.008',
    ]);
  });

  it('decodes UTF-8 expressions before matching cache tier names', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    const expr =
      'v2:st == "flex" ? tier("低优", p * 1 + cs * 0.1) : tier("常规", p * 2 + cs * 0.017)';
    expect(
      buildArkLogDetails(
        {
          expr_b64: encodeToBase64(expr),
          matched_tier: '常规',
          cache_storage_token_hours: 360,
        },
        parseTiersFromExpr,
      ),
    ).toEqual(['显式缓存存储 360 token·小时 × ¥0.017/M = ¥0.00000612']);
  });

  it('summary details keep only tool and service-tier lines', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    const other = {
      ark_tool_usage: { 'ark_web_search.doubao': 1 },
      ark_tool_prices: { 'ark_web_search.doubao': 20 },
      ark_doubao_app_token_waived: true,
      service_tier: 'flex',
      matched_tier: 'flex',
      cache_storage_token_hours: 360,
      expr_b64: encodeToBase64('v2:tier("低优(flex)", p * 1 + cs * 0.017)'),
    };
    expect(buildArkLogDetails(other, parseTiersFromExpr)).toEqual([
      '方舟·联网搜索（豆包搜索） 1 次 × ¥0.02 = ¥0.02',
      '豆包助手：模型 token 不另计费',
      '服务档位：低优(flex)',
      '显式缓存存储 360 token·小时 × ¥0.017/M = ¥0.00000612',
    ]);
    expect(buildArkLogSummaryDetails(other, parseTiersFromExpr)).toEqual([
      '方舟·联网搜索（豆包搜索） 1 次 × ¥0.02 = ¥0.02',
      '服务档位：低优(flex)',
    ]);
  });

  it('honors quota_display_type for Ark money amounts', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    localStorage.setItem('quota_display_type', 'TOKENS');
    expect(
      buildArkLogDetails(
        {
          ark_tool_usage: { 'ark_web_search.doubao': 1 },
          ark_tool_prices: { 'ark_web_search.doubao': 20 },
        },
        () => [],
      ),
    ).toEqual(['方舟·联网搜索（豆包搜索） 1 次 × 20,000,000 = 20,000,000']);
  });

  it('returns no lines for ordinary logs', async () => {
    const { buildArkLogDetails } = await import('../arkBilling');
    expect(buildArkLogDetails({ model_ratio: 1 }, () => [])).toEqual([]);
  });
});
