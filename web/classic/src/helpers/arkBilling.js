import { perImagePixelRangeLabel } from './videoMatrix';

// 方舟（VolcEngine Ark）计费展示的唯一中文文案表。
// 使用日志、工具价格设置页与手机端都从这儿取，避免三处各写一套名称。

export const ARK_TOOL_LABELS = {
  'ark_web_search.doubao': '方舟·联网搜索（豆包搜索）',
  'ark_web_search.search_engine': '方舟·联网搜索（联网资源）',
  'ark_web_search.toutiao': '方舟·联网搜索（头条）',
  'ark_web_search.douyin': '方舟·联网搜索（抖音）',
  'ark_web_search.moji': '方舟·联网搜索（墨迹天气）',
  ark_web_search: '方舟·联网搜索（未知来源兜底）',
  'ark_doubao_app.chat': '方舟·豆包助手（日常沟通）',
  'ark_doubao_app.deep_chat': '方舟·豆包助手（深度沟通）',
  'ark_doubao_app.ai_search': '方舟·豆包助手（联网搜索）',
  'ark_doubao_app.reasoning_search': '方舟·豆包助手（边想边搜）',
  ark_doubao_app: '方舟·豆包助手（未知功能兜底）',
  ark_mcp: '方舟·MCP',
  ark_image_process: '方舟·图像处理',
  ark_video_web_search: '方舟·视频联网搜索',
};

// 与后端 setting/operation_setting/tools.go 的 defaultToolPrices 保持一致（¥/千次）。
export const ARK_TOOL_DEFAULT_PRICES = {
  'ark_web_search.doubao': 20,
  'ark_web_search.search_engine': 4,
  'ark_web_search.toutiao': 6,
  'ark_web_search.douyin': 6,
  'ark_web_search.moji': 6,
  ark_web_search: 20,
  'ark_doubao_app.chat': 100,
  'ark_doubao_app.deep_chat': 200,
  'ark_doubao_app.ai_search': 200,
  'ark_doubao_app.reasoning_search': 500,
  ark_doubao_app: 500,
  ark_mcp: 0,
  ark_image_process: 0,
  ark_video_web_search: 20,
};

export const arkToolLabel = (key) => ARK_TOOL_LABELS[key] || key;

export const ARK_SERVICE_TIER_LABELS = {
  default: '常规',
  flex: '低优(flex)',
  fast: '低延迟(fast)',
};

export const arkServiceTierLabel = (tier) =>
  ARK_SERVICE_TIER_LABELS[tier] || tier || '';

export const arkBillingTierLabel = (label) =>
  ARK_SERVICE_TIER_LABELS[label] || label || '';

const trimNumber = (n, digits = 9) => {
  const v = Number(n);
  if (!Number.isFinite(v)) return '0';
  return String(parseFloat(v.toFixed(digits)));
};

// price 的单位是 ¥/千次；日志行要显示单次价。
export const arkToolCountLine = (key, count, pricePerThousand) =>
  `${arkToolLabel(key)} ${Number(count) || 0} 次 × ¥${trimNumber((Number(pricePerThousand) || 0) / 1000)}`;

export const arkVideoWebSearchLine = (count, pricePerThousand) =>
  `视频联网搜索 ${Number(count) || 0} 次 × ¥${trimNumber((Number(pricePerThousand) || 0) / 1000)}`;

const decodeBase64 = (base64) => {
  if (!base64) return '';
  if (typeof atob === 'function') return atob(base64);
  return Buffer.from(base64, 'base64').toString('utf8');
};

const trimDisplayNumber = (value, digits = 9) => {
  const n = Number(value);
  if (!Number.isFinite(n)) return '0';
  return String(parseFloat(n.toFixed(digits)));
};

/**
 * 从使用日志 other 中提取方舟专有计费明细，供 classic/mobile 两端展示。
 * 只返回字符串数组；没有方舟附加信息时为空数组。
 */
export const buildArkLogDetails = (other, parseTiersFromExprImpl) => {
  if (!other || typeof other !== 'object') return [];
  const lines = [];

  const toolUsage = other.ark_tool_usage || {};
  const toolPrices = other.ark_tool_prices || {};
  Object.entries(toolUsage).forEach(([key, count]) => {
    if (!(Number(count) > 0)) return;
    lines.push(arkToolCountLine(key, count, toolPrices[key]));
  });

  if (other.ark_doubao_app_token_waived) {
    lines.push('豆包助手：模型 token 不另计费');
  }

  if (other.service_tier) {
    const tier = arkServiceTierLabel(other.service_tier);
    lines.push(
      other.matched_tier && other.matched_tier !== other.service_tier
        ? `服务档位：${tier}（命中档位：${arkBillingTierLabel(other.matched_tier)}）`
        : `服务档位：${tier}`,
    );
  }

  const tokenHours = Number(other.cache_storage_token_hours);
  if (tokenHours > 0) {
    let unitPrice;
    try {
      const expr = decodeBase64(other.expr_b64);
      const tiers = parseTiersFromExprImpl?.(expr, other.expr_fx) || [];
      const matched = tiers.find((tier) => tier.label === other.matched_tier);
      unitPrice = (matched || tiers[0])?.cacheStoragePrice;
    } catch {
      unitPrice = undefined;
    }
    lines.push(
      Number.isFinite(Number(unitPrice)) && Number(unitPrice) > 0
        ? `显式缓存存储 ${trimDisplayNumber(tokenHours)} token·小时 × ¥${trimDisplayNumber(unitPrice)}/M = ¥${trimDisplayNumber((tokenHours / 1000000) * Number(unitPrice))}`
        : `显式缓存存储 ${trimDisplayNumber(tokenHours)} token·小时`,
    );
  }

  if (other.image_price_mode === 'per_image') {
    const tierCounts = (Array.isArray(other.image_tier_counts) ? other.image_tier_counts : [])
      .map((tier) => ({
        count: Number(tier?.count),
        price: Number(tier?.price),
        maxPixels: Number(tier?.max_pixels),
        megaPixels: Number(tier?.max_pixels) / 1000000,
      }))
      .filter((tier) => tier.count > 0 && Number.isFinite(tier.price) && tier.maxPixels > 0)
      .sort((a, b) => a.maxPixels - b.maxPixels);
    tierCounts.forEach((tier, index) => {
      lines.push(
        `按张计费：${perImagePixelRangeLabel(tierCounts, index)} ${tier.count} 张 × ¥${trimDisplayNumber(tier.price)}`,
      );
    });
    const inputCount = Number(other.image_input_count);
    const inputPrice = Number(other.image_input_price);
    if (inputCount > 0 && Number.isFinite(inputPrice)) {
      lines.push(
        `参考图 ${inputCount} 张 × ¥${trimDisplayNumber(inputPrice)}`,
      );
    }
  }

  if (Number(other.ark_video_web_search_count) > 0) {
    lines.push(
      arkVideoWebSearchLine(
        other.ark_video_web_search_count,
        other.ark_video_web_search_price,
      ),
    );
  }

  return lines;
};
