import React, { useState } from 'react';
import { describe, it, expect, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import TimeSlotEditor from '../TimeSlotEditor';

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key) => key,
  }),
}));

const Harness = ({ onEmit }) => {
  const [value, setValue] = useState(
    JSON.stringify({ windows: {}, rules: {} }),
  );
  return (
    <TimeSlotEditor
      value={value}
      onChange={(next) => {
        setValue(next);
        onEmit(next);
      }}
    />
  );
};

describe('TimeSlotEditor 法定节假日开关', () => {
  it('新建时段默认不勾选，按需勾选后写入配置', () => {
    const onEmit = vi.fn();
    render(<Harness onEmit={onEmit} />);

    fireEvent.click(screen.getByText('新建时段').closest('button'));
    let cfg = JSON.parse(onEmit.mock.calls.at(-1)[0]);
    expect(cfg.windows.slot1.exclude_cn_holidays).toBeUndefined();

    const checkbox = screen.getByRole('checkbox', {
      name: '排除中国法定节假日',
    });
    expect(checkbox).not.toBeChecked();

    fireEvent.click(checkbox);
    cfg = JSON.parse(onEmit.mock.calls.at(-1)[0]);
    expect(cfg.windows.slot1.exclude_cn_holidays).toBe(true);
  });
});
