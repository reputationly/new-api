import React from 'react';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';

import { getTaskLogsColumns } from '../TaskLogsColumnDefs';

describe('任务日志详情把提示词传入媒体弹窗', () => {
  it('图片详情的点击参数带上原始与实际生成提示词', () => {
    const openImageModal = vi.fn();
    const columns = getTaskLogsColumns({
      t: (key) => key,
      COLUMN_KEYS: { FAIL_REASON: 'fail_reason' },
      copyText: vi.fn(),
      openContentModal: vi.fn(),
      isAdminUser: false,
      openVideoModal: vi.fn(),
      openImageModal,
      openAudioModal: vi.fn(),
    });
    const detailColumn = columns.find((column) => column.key === 'fail_reason');
    const record = {
      action: 'imageGenerate',
      status: 'SUCCESS',
      result_url: 'https://cdn.example/result.png',
      task_id: 'task_1',
      prompt: '一只猫',
      generation_prompt: '一只橘猫坐在窗台上',
    };

    render(<div>{detailColumn.render('', record, 0)}</div>);
    fireEvent.click(screen.getByText('点击预览图片'));

    expect(openImageModal).toHaveBeenCalledWith(
      record.result_url,
      record.task_id,
      record.prompt,
      record.generation_prompt,
    );
  });
});
