import React, { useState } from 'react';
import { describe, it, expect, vi } from 'vitest';
import { act, fireEvent, render, screen } from '@testing-library/react';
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

const renderWindow = ({
  segments,
  excludeCNHolidays = false,
  onChange = () => {},
}) =>
  render(
    <TimeSlotEditor
      value={JSON.stringify({
        windows: {
          peak: {
            label: '高峰时段',
            segments,
            exclude_cn_holidays: excludeCNHolidays || undefined,
          },
        },
        rules: {},
      })}
      onChange={onChange}
    />,
  );

const openDaySelectOptions = async (...currentLabels) => {
  const select = [...document.querySelectorAll('.semi-select')].find((el) =>
    currentLabels.some((label) => el.textContent.includes(label)),
  );
  expect(select).toBeTruthy();
  await act(async () => {
    select.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  });
  return [...document.querySelectorAll('.semi-select-option')].map(
    (o) => o.textContent,
  );
};

describe('TimeSlotEditor 节假日开关', () => {
  it('新建时段默认不开启，点击复选框写入记录并保留说明文字', () => {
    const onEmit = vi.fn();
    render(<Harness onEmit={onEmit} />);

    fireEvent.click(screen.getByText('新建时段').closest('button'));
    let cfg = JSON.parse(onEmit.mock.calls.at(-1)[0]);
    expect(cfg.windows.slot1.exclude_cn_holidays).toBeUndefined();
    expect(screen.getByText(/调休上班的周末仍按星期判断/)).toBeTruthy();

    const checkbox = screen.getByRole('checkbox', {
      name: '排除中国大陆节假日',
    });
    expect(checkbox).not.toBeChecked();

    fireEvent.click(checkbox);
    cfg = JSON.parse(onEmit.mock.calls.at(-1)[0]);
    expect(cfg.windows.slot1.exclude_cn_holidays).toBe(true);
  });

  it('节假日开关可作用于周末等非周一至周五的日期', () => {
    const onChange = vi.fn();
    renderWindow({
      segments: [{ start: '09:00', end: '18:00', days: [0, 6] }],
      onChange,
    });

    fireEvent.click(
      screen.getByRole('checkbox', { name: '排除中国大陆节假日' }),
    );
    const cfg = JSON.parse(onChange.mock.calls.at(-1)[0]);
    expect(cfg.windows.peak.segments[0].days).toEqual([0, 6]);
    expect(cfg.windows.peak.exclude_cn_holidays).toBe(true);
  });
});

describe('TimeSlotEditor 生效日选项', () => {
  it('每段生效日下拉只有日期预设，不再包含节假日变体', async () => {
    renderWindow({
      segments: [{ start: '09:00', end: '12:00', days: [1, 2, 3, 4, 5] }],
    });

    const options = await openDaySelectOptions('周一至周五');
    expect(options).toEqual(['每天', '周一至周五', '周末']);
  });

  it('旧配置的节假日排除显示为时段级勾选，日期仍显示为周一至周五', async () => {
    renderWindow({
      segments: [{ start: '09:00', end: '12:00', days: [1, 2, 3, 4, 5] }],
      excludeCNHolidays: true,
    });

    expect(
      screen.getByRole('checkbox', { name: '排除中国大陆节假日' }),
    ).toBeChecked();
    const options = await openDaySelectOptions('周一至周五');
    expect(options).toEqual(['每天', '周一至周五', '周末']);
  });

  it('旧的节假日排除与自定义日期并存时仍能显示，并保留自定义项', async () => {
    renderWindow({
      segments: [{ start: '09:00', end: '12:00', days: [1, 2, 3] }],
      excludeCNHolidays: true,
    });

    expect(
      screen.getByRole('checkbox', { name: '排除中国大陆节假日' }),
    ).toBeChecked();
    const options = await openDaySelectOptions('周一、周二、周三');
    expect(options).toEqual(['每天', '周一至周五', '周末', '周一、周二、周三']);
  });
});
