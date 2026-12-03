import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import { getModelPricingCurrencyConfig } from '../modelPriceCurrency';
import { formatVideoMatrixSummary } from '../utils';
import VideoMatrixBreakdown from '../../components/table/model-pricing/modal/components/VideoMatrixBreakdown';

/**
 * 视频矩阵在卡片/表格视图里的摘要行。
 *
 * 这一行此前只显示一个折后区间——同一个模型打没打折、打了多少，用户完全看不出来，
 * 而按量/按次两条路早就有划线原价了。风格不一致本身就是问题：用户会以为视频模型
 * 不参与折扣。
 *
 * 单位也必须跟着 mode 走：per_second 的数是「每秒」单价，标成「/次」会让用户
 * 以为 10 秒的片子和 1 秒一个价。
 */

const t = (s, vars) =>
  vars ? s.replace(/\{\{(\w+)\}\}/g, (_, k) => vars[k]) : s;

const priceData = (mode, table, usedGroupRatio) => ({
  videoPricing: { mode, ...table },
  usedGroupRatio,
});

const perSecond = (ratio) =>
  priceData('per_second', { per_second: { '544p': 0.1, '1080p': 0.5 } }, ratio);

describe('formatVideoMatrixSummary', () => {
  beforeEach(() => {
    // 断言只看格式化，不看换算：用 CNY 展示（ratePerCny = 1），数字与配置值一致。
    localStorage.clear();
    localStorage.setItem('quota_display_type', 'CNY');
  });

  it('per_second 的单位是「秒」而不是「次」', () => {
    render(<div>{formatVideoMatrixSummary(perSecond(1), t)}</div>);
    expect(screen.getByText(/\/ 秒/)).toBeTruthy();
  });

  it('视频矩阵摘要与详情使用模型定价币种', () => {
    const data = priceData('per_second', { per_second: { '1080p': 34 } }, 1);
    const cny = getModelPricingCurrencyConfig({ pricing_currency: 'CNY' });
    const usd = getModelPricingCurrencyConfig({
      pricing_currency: 'USD',
      source_rate: 6.8,
    });
    const view = (displayCurrency) => (
      <>
        <div>{formatVideoMatrixSummary(data, t, displayCurrency)}</div>
        <VideoMatrixBreakdown
          videoPricing={data.videoPricing}
          t={t}
          displayCurrency={displayCurrency}
        />
      </>
    );
    const { container, rerender } = render(view(cny));
    expect(container.textContent.match(/¥34/g)).toHaveLength(2);
    rerender(view(usd));
    expect(container.textContent.match(/\$5/g)).toHaveLength(2);
    expect(container.textContent).not.toContain('¥');
  });

  it('per_call 仍然是「次」，token 仍然是 1M tokens', () => {
    const { unmount } = render(
      <div>
        {formatVideoMatrixSummary(
          priceData('per_call', { per_call: { '720p': { 5: 0.2 } } }, 1),
          t,
        )}
      </div>,
    );
    expect(screen.getByText(/\/ 次/)).toBeTruthy();
    unmount();

    render(
      <div>
        {formatVideoMatrixSummary(
          priceData('token', { token: { '720p': { without_video: 8 } } }, 1),
          t,
        )}
      </div>,
    );
    expect(screen.getByText(/1M tokens/)).toBeTruthy();
  });

  it('打折时给出划线的折前区间', () => {
    const { container } = render(
      <div>{formatVideoMatrixSummary(perSecond(0.5), t)}</div>,
    );
    const struck = container.querySelector('.line-through');
    expect(struck).toBeTruthy();
    // 折前 0.1~0.5，折后 0.05~0.25
    expect(struck.textContent).toBe('¥0.1 ~ ¥0.5');
    expect(container.textContent).toContain('¥0.05 ~ ¥0.25');
  });

  // 不打折还划一道，用户会以为自己错过了什么
  it('无折扣时不划线', () => {
    const { container } = render(
      <div>{formatVideoMatrixSummary(perSecond(1), t)}</div>,
    );
    expect(container.querySelector('.line-through')).toBeNull();
  });

  // 倍率 > 1 是涨价，划线会显示成「原价更便宜」
  it('倍率大于 1 时不划线', () => {
    const { container } = render(
      <div>{formatVideoMatrixSummary(perSecond(1.5), t)}</div>,
    );
    expect(container.querySelector('.line-through')).toBeNull();
  });

  // 免费分组倍率为 0：折后全 0，折前仍要给，否则看不出免了多少
  it('免费分组显示折前价与 0', () => {
    const { container } = render(
      <div>{formatVideoMatrixSummary(perSecond(0), t)}</div>,
    );
    expect(container.querySelector('.line-through').textContent).toBe(
      '¥0.1 ~ ¥0.5',
    );
    expect(container.textContent).toContain('¥0');
  });

  it('矩阵为空时退回「场景计费」文案，不炸', () => {
    const { container } = render(
      <div>
        {formatVideoMatrixSummary(priceData('per_second', {}, 0.5), t)}
      </div>,
    );
    expect(container.textContent).toContain('场景计费');
  });
});

describe('per_image 场景计费展示', () => {
  const perImageData = {
    videoPricing: {
      mode: 'per_image',
      per_image: {
        tiers: [
          { max_pixels: 2610000, price: 0.13 },
          { max_pixels: 4630000, price: 0.23 },
          { max_pixels: 8300000, price: 0.52 },
        ],
        input_image: 0.05,
      },
    },
    usedGroupRatio: 1,
  };

  it('卡片摘要显示按张区间、档数与参考图价', () => {
    const { container } = render(
      <div>{formatVideoMatrixSummary(perImageData, t)}</div>,
    );
    expect(container.textContent).toContain('¥0.13 ~ ¥0.52 / 张 · 3 档 · 参考图 ¥0.05/张');
  });

  it('详情价目表显示像素区间和参考图行', () => {
    const { container } = render(
      <VideoMatrixBreakdown
        videoPricing={perImageData.videoPricing}
        groupRatio={1}
        t={t}
      />,
    );
    expect(container.textContent).toContain('≤261万像素');
    expect(container.textContent).toContain('>261万 ~ ≤463万像素');
    expect(container.textContent).toContain('参考图');
    expect(container.textContent).toContain('¥0.05');
  });

  it('打折时按张摘要显示划线折前区间', () => {
    const { container } = render(
      <div>
        {formatVideoMatrixSummary(
          { ...perImageData, usedGroupRatio: 0.5 },
          t,
        )}
      </div>,
    );
    expect(container.querySelector('.line-through').textContent).toBe('¥0.13 ~ ¥0.52');
    expect(container.textContent).toContain('¥0.07 ~ ¥0.26 / 张');
  });

});
