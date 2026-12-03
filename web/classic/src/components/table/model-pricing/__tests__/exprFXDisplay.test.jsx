import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, it, expect, vi } from 'vitest';
import {
  exprFXMultiplier,
  exprUsesFX,
  parseTiersFromExpr,
  renderTieredModelPriceSimple,
} from '../../../../helpers/render';
import '../../../../i18n/i18n';
import { getModelPricingCurrencyConfig } from '../../../../helpers/modelPriceCurrency';
import { formatDynamicPriceSummary } from '../../../../helpers/utils';
import { selectHeadlineTier } from '../../../../helpers/billingExprTerms';
import TieredPricingEditor from '../../../../pages/Setting/Ratio/components/TieredPricingEditor';
import DynamicPricingBreakdown from '../modal/components/DynamicPricingBreakdown';

// 表达式引用 fx 时，系数是美元目录价：展示必须乘该模型汇率，才与实扣一致。
describe('表达式 fx 展示口径', () => {
  const usdExpr =
    'v2:tier("base", p * 1.5 * fx + c * 7.5 * fx + img_o * 30 * fx)';

  it('识别 fx', () => {
    expect(exprUsesFX(usdExpr)).toBe(true);
    expect(exprUsesFX('v2:tier("base", p * 10.2)')).toBe(false);
  });

  it('卡片与详情使用模型定价币种，不读取站点默认币种', () => {
    localStorage.setItem('quota_display_type', 'CNY');
    const t = (key, args) => args?.price ?? key;
    const expr = 'v2:tier("base", p * 5 * fx)';
    const cny = getModelPricingCurrencyConfig({
      pricing_currency: 'CNY',
      source_rate: 6.8,
    });
    const usd = getModelPricingCurrencyConfig({
      pricing_currency: 'USD',
      source_rate: 6.8,
    });
    const card = render(formatDynamicPriceSummary(expr, t, 1, 6.8, cny));
    expect(card.container.textContent).toContain('¥34');
    card.rerender(formatDynamicPriceSummary(expr, t, 1, 6.8, usd));
    expect(card.container.textContent).toContain('$5');

    const details = render(
      <DynamicPricingBreakdown
        billingExpr={expr}
        t={t}
        fx={6.8}
        displayCurrency={cny}
      />,
    );
    expect(details.container.textContent).toContain('¥34');
    details.rerender(
      <DynamicPricingBreakdown
        billingExpr={expr}
        t={t}
        fx={6.8}
        displayCurrency={usd}
      />,
    );
    expect(details.container.textContent).toContain('$5');
  });

  it('乘汇率后等于人民币单价', () => {
    expect(exprFXMultiplier(usdExpr, 6.8)).toBe(6.8);
    expect(exprFXMultiplier('v2:tier("base", p * 10.2)', 6.8)).toBe(1);
  });

  it('引用 fx 但汇率缺失时返回 0（宁可显示成错的，也不显示"像对的"）', () => {
    expect(exprFXMultiplier(usdExpr, 0)).toBe(0);
    expect(exprFXMultiplier(usdExpr, undefined)).toBe(0);
  });

  it('parseTiersFromExpr 按汇率展开系数', () => {
    const tiers = parseTiersFromExpr(usdExpr, 6.8);
    expect(tiers).toHaveLength(1);
    expect(tiers[0].inputPrice).toBeCloseTo(10.2, 6);
    expect(tiers[0].outputPrice).toBeCloseTo(51, 6);
    expect(tiers[0].imageOutputPrice).toBeCloseTo(204, 6);
  });

  it('未引用 fx 的老表达式乘 1（系数本来就是人民币）', () => {
    const tiers = parseTiersFromExpr('v2:tier("base", p * 10.2)', 6.8);
    expect(tiers[0].inputPrice).toBeCloseTo(10.2, 6);
  });
});

// 混合写法：只有带 `* fx` 的那一项是美元价，其它项必须保持原样。
describe('fx 按项生效（混合写法）', () => {
  it('只有 p 用 fx 时，输出价不被乘', () => {
    const tiers = parseTiersFromExpr(
      'v2:tier("base", p * 1.5 * fx + c * 7.5)',
      6.8,
    );
    expect(tiers[0].inputPrice).toBeCloseTo(10.2, 6);
    expect(tiers[0].outputPrice).toBeCloseTo(7.5, 6);
  });

  it('档位标签里出现 fx 不算引用', () => {
    expect(exprUsesFX('v2:tier("fx-档", p * 10.2)')).toBe(false);
    const tiers = parseTiersFromExpr('v2:tier("fx-档", p * 10.2)', 6.8);
    expect(tiers[0].inputPrice).toBeCloseTo(10.2, 6);
  });

  it('引用 fx 但汇率缺失时不显示猜测的单价', () => {
    const tiers = parseTiersFromExpr(
      'v2:tier("base", p * 1.5 * fx + c * 7.5)',
      0,
    );
    expect(tiers[0]).toMatchObject({ label: 'base', indivisible: true });
    expect(tiers[0]).not.toHaveProperty('inputPrice');
  });

  it('括号和重复变量按完整数值计算', () => {
    expect(
      parseTiersFromExpr(
        'v2:tier("base", p * (1.5 * fx) + c * 7.5 - 0.2 * p)',
        6.8,
      )[0],
    ).toMatchObject({ inputPrice: 10, outputPrice: 7.5 });
  });

  it('非线性、固定加价和档位外倍率不展示拆分单价', () => {
    for (const expression of [
      'tier("base", p * c)',
      'tier("base", p * 2 + 1)',
      'tier("base", p * 2) * 3',
      'p * 2',
    ]) {
      expect(parseTiersFromExpr(expression)[0]).toMatchObject({
        indivisible: true,
      });
    }
  });

  it('用量日志仍能展示带独立请求倍率的分档目录价', () => {
    const tiers = parseTiersFromExpr(
      'v2:(len <= 2000 ? tier("short", p * 2) : tier("long", p * 3)) * (header("mode") == "fast" ? 2 : 1)',
    );
    expect(tiers.map((tier) => [tier.label, tier.inputPrice])).toEqual([
      ['short', 2],
      ['long', 3],
    ]);
  });
});

describe('显式零价', () => {
  const t = (s) => s;

  beforeEach(() => {
    localStorage.setItem('quota_display_type', 'CNY');
    localStorage.setItem('quota_per_yuan', '1000000000');
  });

  it('区分零价输入与未定价的输出', () => {
    const expr = 'v2:tier("free", p * 0)';
    expect(parseTiersFromExpr(expr)[0]).toMatchObject({ inputPrice: 0 });
    expect(parseTiersFromExpr(expr)[0]).not.toHaveProperty('outputPrice');

    const { container } = render(formatDynamicPriceSummary(expr, t));
    expect(container.textContent).toContain('¥0.00');
    expect(container.textContent.match(/¥0\.00/g)).toHaveLength(1);
  });

  it('卡片与详情识别可视化编辑器生成的单档条件和零价兜底', () => {
    const onExprChange = vi.fn();
    const editor = render(
      <TieredPricingEditor
        model={{ name: 'm', billingExpr: 'tier("base", p * 2 + c * 0)' }}
        onExprChange={onExprChange}
        onRequestRuleExprChange={vi.fn()}
        t={t}
      />,
    );
    fireEvent.click(screen.getByText('添加条件'));
    expect(onExprChange).toHaveBeenCalledWith(
      'len < 200000 ? tier("base", p * 2 + c * 0) : p * 0 + c * 0',
    );
    const expr = `v2:${onExprChange.mock.lastCall[0]}`;
    editor.unmount();

    const card = render(formatDynamicPriceSummary(expr, t));
    expect(card.container.textContent).toContain('¥2.00');
    expect(card.container.textContent).toContain('¥0.00');
    expect(card.container.textContent).not.toContain('单价不可拆分');
    card.unmount();

    render(<DynamicPricingBreakdown billingExpr={expr} t={t} />);
    expect(screen.queryByText('单价不可拆分')).toBeNull();
    expect(screen.getByText('默认')).toBeTruthy();
    expect(screen.getByText('¥2.00')).toBeTruthy();
    expect(screen.getAllByText('¥0.00')).toHaveLength(3);
  });
});

describe('单引号档位标签', () => {
  const t = (s) => s;

  it('分档支持单引号及转义，标签内的标点不影响条件或请求规则', () => {
    const expr = String.raw`v2:(len < 1000 ? tier('it\'s "fx)"\\\u{6863}', p * 1.36) : tier("long", p * 2)) * (header("mode") == "fast" ? 2 : 1)`;
    expect(exprUsesFX(expr)).toBe(false);
    expect(parseTiersFromExpr(expr)).toMatchObject([
      { label: 'it\'s "fx)"\\档', inputPrice: 1.36 },
      { label: 'long', inputPrice: 2 },
    ]);
  });

  it('卡片、详情和用量日志显示同一档的单价', () => {
    localStorage.setItem('quota_display_type', 'CNY');
    const expr = String.raw`v2:tier('it\'s base', p * 1.36)`;
    const card = render(formatDynamicPriceSummary(expr, t));
    expect(card.container.textContent).toContain('¥1.36');
    expect(card.container.textContent).not.toContain('单价不可拆分');
    card.unmount();

    render(<DynamicPricingBreakdown billingExpr={expr} t={t} />);
    expect(screen.getByText("it's base")).toBeTruthy();
    expect(screen.getByText('¥1.36')).toBeTruthy();

    const segments = renderTieredModelPriceSimple({
      expr_b64: btoa(expr),
      matched_tier: "it's base",
      group_ratio: 1,
    });
    expect(segments.map(({ text }) => text).join(' ')).toContain('¥1.36');
  });
});

describe('方舟 st/cs 展示解析', () => {
  it('parseTiersFromExpr parses st equality tiers and cs coefficients', () => {
    const tiers = parseTiersFromExpr(
      'v2:st == "flex" ? tier("flex", p * 0.4 + c * 1.35 + cr * 0.16 + ai * 6) : st == "fast" ? tier("fast", p * 1.6 + c * 5.4 + cr * 0.32 + ai * 24 + cs * 0.017) : tier("default", p * 0.8 + c * 2.7 + cr * 0.16 + ai * 12 + cs * 0.017)',
    );
    expect(tiers).toHaveLength(3);
    expect(tiers[0]).toMatchObject({
      label: 'flex',
      inputPrice: 0.4,
      outputPrice: 1.35,
      cacheReadPrice: 0.16,
      audioInputPrice: 6,
    });
    expect(tiers[0].conditions).toEqual([
      { var: 'st', op: '==', value: 'flex' },
    ]);
    expect(tiers[1]).toMatchObject({
      label: 'fast',
      cacheStoragePrice: 0.017,
    });
    expect(tiers[1].conditions).toEqual([
      { var: 'st', op: '==', value: 'fast' },
    ]);
    expect(tiers[2].label).toBe('default');
    expect(tiers[2].cacheStoragePrice).toBe(0.017);
  });
});

describe('方舟 st/cs 界面展示', () => {
  const t = (key) => key;

  it('列表摘要保留 cs 三位单价并标记服务档位条件', () => {
    const { container } = render(
      formatDynamicPriceSummary(
        'v2:tier("default", p * 6 + c * 30 + cr * 1.2 + cs * 0.017)',
        t,
        1,
      ),
    );
    expect(container.textContent).toContain('缓存存储价格 ¥0.017/M tokens/小时');
  });

  it('带 st 的表达式摘要价使用常规档而不是第一档 flex', () => {
    const pro =
      'v2:st == "flex" ? tier("flex", p * 3 + c * 15 + cr * 1.2) : tier("default", p * 6 + c * 30 + cr * 1.2 + cs * 0.017)';
    const lite =
      'v2:st == "flex" ? tier("flex", p * 0.4 + c * 1.35 + cr * 0.16 + ai * 6) : st == "fast" ? tier("fast", p * 1.6 + c * 5.4 + cr * 0.32 + ai * 24 + cs * 0.017) : tier("default", p * 0.8 + c * 2.7 + cr * 0.16 + ai * 12 + cs * 0.017)';

    const proCard = render(formatDynamicPriceSummary(pro, t, 1));
    expect(proCard.container.textContent).toContain('输入价格 ¥6');
    expect(proCard.container.textContent).not.toContain('输入价格 ¥3');
    proCard.unmount();

    const liteCard = render(formatDynamicPriceSummary(lite, t, 1));
    expect(liteCard.container.textContent).toContain('输入价格 ¥0.8');
    expect(liteCard.container.textContent).not.toContain('输入价格 ¥0.4');
  });

  it('selectHeadlineTier 优先 st=default，其次无条件兜底档；无 st 保持第一档', () => {
    const explicit = parseTiersFromExpr(
      'v2:st == "flex" ? tier("flex", p * 3) : st == "default" ? tier("default", p * 6) : tier("fallback", p * 9)',
    );
    expect(selectHeadlineTier(explicit).label).toBe('default');

    const fallback = parseTiersFromExpr(
      'v2:st == "flex" ? tier("flex", p * 3) : tier("default", p * 6)',
    );
    expect(selectHeadlineTier(fallback).label).toBe('default');

    const noServiceTier = parseTiersFromExpr(
      'v2:len < 1000 ? tier("short", p * 1) : tier("long", p * 2)',
    );
    expect(selectHeadlineTier(noServiceTier).label).toBe('short');
  });

  it('详情表把 default/flex/fast 档位名渲染成中文服务档位', () => {
    const { container } = render(
      <DynamicPricingBreakdown
        billingExpr='v2:st == "flex" ? tier("flex", p * 3 + c * 15) : tier("default", p * 6 + c * 30 + cs * 0.017)'
        t={t}
      />,
    );
    expect(container.textContent).toContain('低优(flex)');
    expect(container.textContent).toContain('常规');
    expect(container.textContent).toContain('服务档位 = 低优(flex)');
    expect(container.textContent).toContain('缓存存储 (¥/M tokens/小时)');
    expect(container.textContent).toContain('¥0.017');
  });
});
