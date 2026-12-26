import React from 'react';
import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { getModerationLogsColumns } from '../ModerationLogsColumnDefs';

const columns = getModerationLogsColumns({
  t: (s) => s,
  openContentModal: () => {},
  openMediaModal: () => {},
  openLogDetail: () => {},
});

describe('审核记录列', () => {
  it('用户列的名字与分组竖排，不把长用户名挤成一字一行', () => {
    const col = columns.find((c) => c.title === '用户');
    const username = '武汉开目信息技术股份有限公司';
    const { container } = render(
      <>{col.render(username, { username, group: 'vip002' })}</>,
    );
    const space = container.querySelector('.semi-space');
    // Semi Space 的竖排属性是 vertical；写成 direction="vertical" 会被忽略并落成
    // 横向 flex，名字文本被分组挤到 min-content 后逐字折行（审核记录页）
    expect(space).toHaveClass('semi-space-vertical');
    expect(space).toHaveClass('semi-space-align-start');
    expect(space).not.toHaveClass('semi-space-horizontal');
  });

  it('判定列的层与阶段竖排，不拼成“L2 视觉产物”', () => {
    const col = columns.find((c) => c.title === '判定');
    const { container } = render(
      <>{col.render('L2', { provider: 'L2', stage: 'output' })}</>,
    );
    expect(container.querySelector('.semi-space')).toHaveClass(
      'semi-space-vertical',
    );
    expect(container.querySelector('.semi-space')).toHaveClass(
      'semi-space-align-start',
    );
  });
});
