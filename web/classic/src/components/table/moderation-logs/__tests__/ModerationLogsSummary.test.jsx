import React from 'react';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import ModerationLogsSummary from '../ModerationLogsSummary';

describe('审核记录摘要', () => {
  it('区分真拦截与仅观察命中，并显示 pass 抽样率', () => {
    render(
      <ModerationLogsSummary
        t={(s) => s}
        summary={{
          total: 10,
          blocked: 3,
          observe_hits: 2,
          errors: 1,
          pass_sampled: 4,
          review: 1,
        }}
        status={{
          dropped_logs: 0,
          fail_open_count: 0,
          fail_close_count: 0,
          log_pass_sample_rate: 0.01,
        }}
      />,
    );
    expect(screen.getByText('已拦截')).toBeInTheDocument();
    expect(screen.getByText('仅观察命中')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
    expect(screen.getByText('2')).toBeInTheDocument();
    expect(document.body.textContent).toContain('pass 记录抽样率 1.00%');
  });

  it('有日志丢弃时给出警告，不把记录缺失当没发生', () => {
    render(
      <ModerationLogsSummary
        t={(s) => s}
        summary={{ total: 0 }}
        status={{ dropped_logs: 7, log_pass_sample_rate: 0.01 }}
      />,
    );
    expect(document.body.textContent).toContain('审核队列丢弃日志 7');
    expect(screen.getByText(/审核日志队列曾丢弃记录/)).toBeInTheDocument();
  });
});
