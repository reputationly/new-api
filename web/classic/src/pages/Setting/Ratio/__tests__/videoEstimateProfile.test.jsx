import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import VideoMatrixEditor from '../components/VideoMatrixEditor';

const t = (key) => key;

const baseValue = {
  mode: 'token',
  resolutions: ['720p'],
  seconds: [5],
  cells: {},
  perImageTiers: [{ maxPixelsMP: '', price: '' }],
  perImageInputPrice: '',
  estimateEnabled: false,
  estimateMaxOutputSeconds: '',
  estimateMaxReferenceVideoSeconds: '',
  estimatePixelProfile: '',
};

describe('video token estimate pixel profile defaults', () => {
  it.each([
    ['doubao-seedance-2-6-261215', 'seedance_2_6', '30'],
    ['doubao-seedance-2-6-flash-261215', 'seedance_2_6_flash', '30'],
    ['doubao-seedance-2-5-260628', 'seedance_2_5', '30'],
    ['other-model', 'seedance_2_0', '15'],
  ])('enabling estimate for %s selects %s', (modelName, expectedProfile, expectedSeconds) => {
    const onChange = vi.fn();
    render(
      <VideoMatrixEditor
        value={baseValue}
        onChange={onChange}
        modelName={modelName}
        t={t}
      />,
    );

    fireEvent.click(screen.getByLabelText('启用预扣估算'));

    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({
        estimateEnabled: true,
        estimateMaxOutputSeconds: expectedSeconds,
        estimateMaxReferenceVideoSeconds: expectedSeconds,
        estimatePixelProfile: expectedProfile,
      }),
    );
  });
});
