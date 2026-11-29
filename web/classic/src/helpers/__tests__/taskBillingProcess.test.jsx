import React from 'react';
import { describe, it, expect, beforeEach } from 'vitest';
import { render } from '@testing-library/react';
import { renderTaskBillingProcess } from '../render';

/**
 * 任务型消费日志的「计费过程」。
 *
 * 回归的是体验区生成 4K 图片那条账：按量计费的任务日志以前只回显后端那句话
 * （「图片实测用量：输入 72（图片 0 × 0.6667）+ 输出 16185 × 1.667，modelRatio 15…」），
 * 和 DeepSeek 文本日志那套「输入价格 / 输出价格 / (tokens × 单价) × 倍率 = 金额」
 * 完全不是一个读法，运营没法反算金额。
 */

const QPY = 1000000000;

beforeEach(() => {
  localStorage.clear();
  localStorage.setItem('quota_per_yuan', String(QPY));
  localStorage.setItem('quota_display_type', 'CNY');
});

const text = (node) => render(<div>{node}</div>).container.textContent;

// 体验区 4K 文生图的真实一条日志（minimax-h3-image，分组-模型规则 0.4x）
const imageTaskLog = {
  is_task: true,
  task_id: 'task_0L6fxzBmXfDbbw5JLlQPETwfzw6qeqOu',
  model_ratio: 15,
  model_price: -1,
  completion_ratio: 1.6666666666666667,
  group_ratio: 0.4,
  price_unit: 'cny',
  prompt_tokens: 72,
  completion_tokens: 16185,
};

describe('按量计费的任务日志要给出可反算的算式', () => {
  it('渲染输入/输出单价与 tokens 算式，而不是只回显一句话', () => {
    const out = text(
      renderTaskBillingProcess(
        imageTaskLog,
        '图片实测用量：输入 72 tokens、输出 16185 tokens',
      ),
    );
    expect(out).toContain('输入价格：¥15');
    expect(out).toContain('/ 1M tokens');
    expect(out).toContain('输出价格：¥25');
    expect(out).toContain('72 tokens');
    expect(out).toContain('16185 tokens');
    // 0.4 的折扣必须出现在算式里，否则读者会按原价反算
    expect(out).toContain('0.4');
    // 合计：(72×15 + 16185×25) / 1e6 × 0.4 = ¥0.162282
    expect(out).toContain('¥0.162282');
    // 只回显后端文案的旧行为不能再出现
    expect(out).not.toContain('图片实测用量');
  });

  it('按次价的任务日志仍回显后端文案（没有 token 算式可算）', () => {
    const out = text(
      renderTaskBillingProcess(
        { is_task: true, task_id: 'task_x', model_price: 3, group_ratio: 0.4 },
        '操作 imageGenerate，按次计费',
      ),
    );
    expect(out).toContain('按次计费');
  });

  it('拿不到 token 用量的老日志保持原样，不渲染出 0 元算式', () => {
    const out = text(
      renderTaskBillingProcess(
        {
          is_task: true,
          task_id: 'task_legacy',
          model_ratio: 15,
          model_price: -1,
          group_ratio: 1,
        },
        'token重算：tokens=0',
      ),
    );
    expect(out).toContain('token重算：tokens=0');
  });
});
