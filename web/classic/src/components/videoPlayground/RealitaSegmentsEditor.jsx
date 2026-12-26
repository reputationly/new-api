import React from 'react';
import { Button, Input, InputNumber, Typography } from '@douyinfe/semi-ui';
import { Plus, Trash2 } from 'lucide-react';
import { useTranslation } from 'react-i18next';

// SenseNova-Realita s2v 的 motion segments。每段由 end_frame(源帧率下的结束帧)与
// motion_text 组成;source_fps 默认 24。序列必须严格递增,否则引擎会拒绝。
// 未填写分段时 useVideoGeneration 会用当前提示词补一个覆盖音频全长的分段。
const RealitaSegmentsEditor = ({
  segments = [],
  sourceFps = 24,
  audioSeconds = 0,
  maxAudioSec = 0,
  disabled = false,
  onInputChange,
}) => {
  const { t } = useTranslation();
  const rows = Array.isArray(segments) ? segments : [];
  const fps = Number(sourceFps) > 0 ? Number(sourceFps) : 24;
  const effectiveAudioSec = Math.max(
    0,
    maxAudioSec > 0
      ? Math.min(Number(audioSeconds) || 0, maxAudioSec)
      : Number(audioSeconds) || 0,
  );
  const audioFrames =
    effectiveAudioSec > 0 ? Math.ceil(effectiveAudioSec * fps) : 0;

  const updateRow = (index, patch) => {
    onInputChange(
      'segments',
      rows.map((row, i) => (i === index ? { ...row, ...patch } : row)),
    );
  };

  const addRow = () => {
    const last = Number(rows[rows.length - 1]?.end_frame) || 0;
    const nextEnd =
      audioFrames > last ? audioFrames : last + Math.max(1, Math.round(fps));
    onInputChange('segments', [
      ...rows,
      { end_frame: nextEnd, motion_text: '' },
    ]);
  };

  return (
    <div className='mt-3'>
      <div className='flex items-center gap-2 mb-2'>
        <Typography.Text strong className='text-sm'>
          {t('Realita 动作分段')}
        </Typography.Text>
        <Typography.Text className='text-xs text-gray-400'>
          {t('可选；留空将用上方提示词自动生成一段')}
        </Typography.Text>
      </div>
      <div className='flex items-center gap-2 mb-2'>
        <Typography.Text className='text-xs text-gray-500'>
          {t('source_fps')}
        </Typography.Text>
        <InputNumber
          name='sourceFps'
          min={1}
          max={60}
          precision={0}
          value={fps}
          onChange={(value) =>
            onInputChange('sourceFps', Number(value) > 0 ? Number(value) : 24)
          }
          disabled={disabled}
          style={{ width: 96 }}
        />
        {audioFrames > 0 && (
          <Typography.Text className='text-xs text-gray-400'>
            {t('音频有效长度约 {{frames}} 帧（{{sec}} 秒）', {
              frames: audioFrames,
              sec: effectiveAudioSec.toFixed(2),
            })}
          </Typography.Text>
        )}
      </div>
      {rows.length === 0 && (
        <Typography.Text className='text-xs text-gray-500 block mb-2'>
          {t(
            '每段填写结束帧与动作描述；end_frame 要严格递增，最后一段至少覆盖音频有效帧数。',
          )}
        </Typography.Text>
      )}
      {rows.map((row, index) => (
        <div key={index} className='flex items-start gap-2 mb-2'>
          <InputNumber
            name={`realita-end-frame-${index}`}
            min={1}
            precision={0}
            value={row?.end_frame}
            placeholder={t('结束帧')}
            onChange={(value) => updateRow(index, { end_frame: value })}
            disabled={disabled}
            style={{ width: 104 }}
          />
          <Input
            name={`realita-motion-text-${index}`}
            value={row?.motion_text || ''}
            placeholder={t('动作描述（留空用上方提示词）')}
            onChange={(value) => updateRow(index, { motion_text: value })}
            disabled={disabled}
            style={{ flex: 1 }}
          />
          {!disabled && (
            <Button
              icon={<Trash2 size={14} />}
              theme='borderless'
              type='danger'
              onClick={() =>
                onInputChange(
                  'segments',
                  rows.filter((_, i) => i !== index),
                )
              }
            />
          )}
        </div>
      ))}
      {!disabled && (
        <Button
          size='small'
          theme='borderless'
          icon={<Plus size={14} />}
          onClick={addRow}
        >
          {t('添加分段')}
        </Button>
      )}
      {rows.length > 0 &&
        audioFrames > 0 &&
        Number(rows[rows.length - 1]?.end_frame || 0) < audioFrames && (
          <Typography.Text className='text-xs text-orange-500 block mt-1'>
            {t('最后一段的结束帧小于音频有效帧数，超出的音频不会生成。')}
          </Typography.Text>
        )}
    </div>
  );
};

export default RealitaSegmentsEditor;
