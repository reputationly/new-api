import React from 'react';
import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';

import ContentModal from '../ContentModal';

const renderImageModal = (prompt, generationPrompt) =>
  render(
    <ContentModal
      isModalOpen={true}
      setIsModalOpen={() => {}}
      modalContent='https://cdn.example/result.png'
      isImage={true}
      taskId='task_1'
      isAdmin={false}
      prompt={prompt}
      generationPrompt={generationPrompt}
    />,
  );

describe('任务日志媒体详情展示提示词', () => {
  it('显示生成提示词', () => {
    renderImageModal('一只橘猫坐在窗台上', '一只橘猫坐在窗台上');

    expect(screen.getByText('提示词')).toBeInTheDocument();
    expect(screen.getByText('一只橘猫坐在窗台上')).toBeInTheDocument();
    expect(screen.queryByText('实际生成提示词')).not.toBeInTheDocument();
  });

  it('聚合增强过的提示词同时显示原文与实际下发版本', () => {
    renderImageModal('一只猫', '一只橘猫坐在窗台上，午后侧光');

    expect(screen.getByText('提示词')).toBeInTheDocument();
    expect(screen.getByText('一只猫')).toBeInTheDocument();
    expect(screen.getByText('实际生成提示词')).toBeInTheDocument();
    expect(
      screen.getByText('一只橘猫坐在窗台上，午后侧光'),
    ).toBeInTheDocument();
  });

  it('没有保存提示词的旧任务不渲染提示词区域', () => {
    renderImageModal('', '');

    expect(screen.queryByText('提示词')).not.toBeInTheDocument();
    expect(screen.queryByText('实际生成提示词')).not.toBeInTheDocument();
  });
});
