import React, { useState } from 'react';
import { describe, it, expect, vi } from 'vitest';
import { act, fireEvent, render, screen } from '@testing-library/react';
import TimeSlotEditor, {
  DAY_PRESETS,
  applyDayPresetToSlot,
} from '../TimeSlotEditor';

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

const renderWithSegmentDays = (days, { excludeCNHolidays = false } = {}) =>
  render(
    <TimeSlotEditor
      value={JSON.stringify({
        windows: {
          peak: {
            label: '高峰时段',
            segments: [{ start: '09:00', end: '12:00', days }],
            exclude_cn_holidays: excludeCNHolidays || undefined,
          },
        },
        rules: {},
      })}
      onChange={() => {}}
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

const findPreset = (key) => DAY_PRESETS.find((p) => p.key === key);

describe('TimeSlotEditor 节假日预设', () => {
  it('新建时段默认不排除节假日，页面不再有节假日复选框', () => {
    const onEmit = vi.fn();
    render(<Harness onEmit={onEmit} />);

    fireEvent.click(screen.getByText('新建时段').closest('button'));
    const cfg = JSON.parse(onEmit.mock.calls.at(-1)[0]);
    expect(cfg.windows.slot1.exclude_cn_holidays).toBeUndefined();
    expect(screen.queryByRole('checkbox')).toBeNull();
  });

  it('节假日预设给整个时段写入周一至周五，并开启排除标记', () => {
    const slot = {
      segments: [
        { start: '09:00', end: '12:00', days: [] },
        { start: '14:00', end: '18:00', days: [0, 6] },
      ],
      exclude_cn_holidays: false,
    };
    const applied = applyDayPresetToSlot(
      slot,
      findPreset('weekday_ex_cn_holidays'),
    );
    expect(applied.segments.map((s) => s.days)).toEqual([
      [1, 2, 3, 4, 5],
      [1, 2, 3, 4, 5],
    ]);
    expect(applied.exclude_cn_holidays).toBe(true);

    const plain = applyDayPresetToSlot(
      { ...slot, exclude_cn_holidays: true },
      findPreset('weekday'),
    );
    expect(plain.segments.map((s) => s.days)).toEqual([
      [1, 2, 3, 4, 5],
      [1, 2, 3, 4, 5],
    ]);
    expect(plain.exclude_cn_holidays).toBe(false);
  });

  it('单段改选预设只改该段日期，节假日标记随整个时段更新', () => {
    const slot = {
      segments: [
        { start: '09:00', end: '12:00', days: [1, 2, 3, 4, 5] },
        { start: '14:00', end: '18:00', days: [1, 2, 3] },
      ],
      exclude_cn_holidays: true,
    };
    const applied = applyDayPresetToSlot(
      slot,
      findPreset('weekday_ex_cn_holidays'),
      1,
    );
    expect(applied.segments.map((s) => s.days)).toEqual([
      [1, 2, 3, 4, 5],
      [1, 2, 3, 4, 5],
    ]);
    expect(applied.exclude_cn_holidays).toBe(true);

    const cleared = applyDayPresetToSlot(slot, findPreset('weekend'), 0);
    expect(cleared.segments.map((s) => s.days)).toEqual([
      [0, 6],
      [1, 2, 3],
    ]);
    expect(cleared.exclude_cn_holidays).toBe(false);
  });
});

describe('TimeSlotEditor 生效日选项', () => {
  it('周一到周五只有一个「周一至周五」选项，不再重复成两个工作日', async () => {
    renderWithSegmentDays([1, 2, 3, 4, 5]);

    const options = await openDaySelectOptions('周一至周五', '工作日');
    expect(options).toEqual([
      '每天',
      '周一至周五',
      '周一至周五（不含中国大陆节假日）',
      '周末',
    ]);
    expect(options.filter((o) => o === '周一至周五')).toHaveLength(1);
  });

  it('已有节假日排除配置显示为节假日预设', async () => {
    renderWithSegmentDays([1, 2, 3, 4, 5], { excludeCNHolidays: true });

    const options =
      await openDaySelectOptions('周一至周五（不含中国大陆节假日）');
    expect(options).toEqual([
      '每天',
      '周一至周五',
      '周一至周五（不含中国大陆节假日）',
      '周末',
    ]);
  });

  it('非预设的生效日仍保留自定义选项', async () => {
    renderWithSegmentDays([1, 2, 3]);

    const options = await openDaySelectOptions('周一、周二、周三');
    expect(options).toEqual([
      '每天',
      '周一至周五',
      '周一至周五（不含中国大陆节假日）',
      '周末',
      '周一、周二、周三',
    ]);
  });

  it('历史的节假日排除配置与自定义日期并存时仍能显示', async () => {
    renderWithSegmentDays([1, 2, 3], { excludeCNHolidays: true });

    const options = await openDaySelectOptions(
      '周一、周二、周三（不含中国大陆节假日）',
    );
    expect(options).toEqual([
      '每天',
      '周一至周五',
      '周一至周五（不含中国大陆节假日）',
      '周末',
      '周一、周二、周三（不含中国大陆节假日）',
    ]);
  });
});
