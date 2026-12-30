import React, { useState } from 'react';
import { describe, it, expect, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import TimeSlotEditor from '../TimeSlotEditor';

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key) => key,
  }),
}));

// 这里只替换 Select：用原生 select 触发 onChange，覆盖「选中下拉项 → 写入配置」
// 的交互链路。真实 Semi Select 的选项渲染与重复项检查在另一个测试文件里用真组件覆盖。
vi.mock('@douyinfe/semi-ui', async (importOriginal) => {
  const actual = await importOriginal();
  const React = await import('react');
  const Select = ({
    placeholder,
    optionList = [],
    value,
    onChange,
    disabled,
  }) =>
    React.createElement(
      'select',
      {
        'data-testid': placeholder || 'unlabeled',
        disabled,
        value: value ?? '',
        onChange: (event) => onChange?.(event.target.value),
      },
      value === undefined
        ? React.createElement(
            'option',
            { key: '__placeholder', value: '' },
            placeholder || '',
          )
        : null,
      optionList.map((option) =>
        React.createElement(
          'option',
          { key: option.value, value: option.value },
          option.label,
        ),
      ),
    );
  return { ...actual, Select };
});

const makeInitial = (segments, excludeCNHolidays = false) =>
  JSON.stringify({
    windows: {
      peak: {
        label: '高峰时段',
        segments,
        exclude_cn_holidays: excludeCNHolidays || undefined,
      },
    },
    rules: {},
  });

const Stateful = ({ initial, onEmit }) => {
  const [value, setValue] = useState(initial);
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

const lastConfig = (onEmit) => JSON.parse(onEmit.mock.calls.at(-1)[0]);

const getSegmentDaySelects = () =>
  screen
    .getAllByTestId('unlabeled')
    .filter((el) =>
      [...el.options].some((option) => option.value === 'weekend'),
    );

describe('TimeSlotEditor 生效日下拉交互', () => {
  it('顶部节假日快捷预设会设置整档周一至周五并打开节假日排除', () => {
    const onEmit = vi.fn();
    render(
      <Stateful
        onEmit={onEmit}
        initial={makeInitial([
          { start: '09:00', end: '12:00', days: [] },
          { start: '14:00', end: '18:00', days: [0, 6] },
        ])}
      />,
    );

    fireEvent.change(screen.getByTestId('生效日'), {
      target: { value: 'weekday_ex_cn_holidays' },
    });
    const cfg = lastConfig(onEmit);
    expect(cfg.windows.peak.segments.map((s) => s.days)).toEqual([
      [1, 2, 3, 4, 5],
      [1, 2, 3, 4, 5],
    ]);
    expect(cfg.windows.peak.exclude_cn_holidays).toBe(true);
    expect(
      screen.getByRole('checkbox', { name: '排除中国大陆节假日' }),
    ).toBeChecked();
  });

  it('顶部普通预设会按该档清除节假日排除，可在不同供应商规则间切换', () => {
    const onEmit = vi.fn();
    render(
      <Stateful
        onEmit={onEmit}
        initial={makeInitial(
          [
            { start: '09:00', end: '12:00', days: [1, 2, 3, 4, 5] },
            { start: '14:00', end: '18:00', days: [1, 2, 3, 4, 5] },
          ],
          true,
        )}
      />,
    );

    fireEvent.change(screen.getByTestId('生效日'), {
      target: { value: 'everyday' },
    });
    let cfg = lastConfig(onEmit);
    expect(cfg.windows.peak.segments.map((s) => s.days)).toEqual([[], []]);
    expect(cfg.windows.peak.exclude_cn_holidays).toBe(false);

    fireEvent.change(screen.getByTestId('生效日'), {
      target: { value: 'weekday' },
    });
    cfg = lastConfig(onEmit);
    expect(cfg.windows.peak.segments.map((s) => s.days)).toEqual([
      [1, 2, 3, 4, 5],
      [1, 2, 3, 4, 5],
    ]);
    expect(cfg.windows.peak.exclude_cn_holidays).toBe(false);
  });

  it('修改某一段的生效日只改该段日期，不会关掉整个时段的节假日排除', () => {
    const onEmit = vi.fn();
    render(
      <Stateful
        onEmit={onEmit}
        initial={makeInitial(
          [
            { start: '09:00', end: '12:00', days: [1, 2, 3, 4, 5] },
            { start: '14:00', end: '18:00', days: [1, 2, 3, 4, 5] },
          ],
          true,
        )}
      />,
    );

    fireEvent.change(getSegmentDaySelects()[1], {
      target: { value: 'weekend' },
    });
    const cfg = lastConfig(onEmit);
    expect(cfg.windows.peak.segments.map((s) => s.days)).toEqual([
      [1, 2, 3, 4, 5],
      [0, 6],
    ]);
    expect(cfg.windows.peak.exclude_cn_holidays).toBe(true);
  });

  it('给新段选普通周一至周五不会关掉已有的节假日排除', () => {
    const onEmit = vi.fn();
    render(
      <Stateful
        onEmit={onEmit}
        initial={makeInitial(
          [
            { start: '09:00', end: '12:00', days: [1, 2, 3, 4, 5] },
            { start: '14:00', end: '18:00', days: [] },
          ],
          true,
        )}
      />,
    );

    fireEvent.change(getSegmentDaySelects()[1], {
      target: { value: 'weekday' },
    });
    const cfg = lastConfig(onEmit);
    expect(cfg.windows.peak.segments.map((s) => s.days)).toEqual([
      [1, 2, 3, 4, 5],
      [1, 2, 3, 4, 5],
    ]);
    expect(cfg.windows.peak.exclude_cn_holidays).toBe(true);
  });
});
