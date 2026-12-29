import { it, expect, vi } from 'vitest';
import { render, renderHook, waitFor } from '@testing-library/react';
import { useLogsData } from '../../../../hooks/usage-logs/useUsageLogsData';

const state = vi.hoisted(() => ({ isAdmin: true, items: [] }));

vi.mock('react-i18next', async () => ({
  ...(await vi.importActual('react-i18next')),
  useTranslation: () => ({ t: (key) => key }),
}));

vi.mock('../../../../helpers', async () => ({
  ...(await vi.importActual('../../../../helpers')),
  isAdmin: () => state.isAdmin,
  API: {
    get: vi.fn(async (url) => ({
      data: {
        success: true,
        data: {
          page: 1,
          page_size: 10,
          total: state.items.length,
          items: url.startsWith('/api/log/') ? state.items : [],
        },
      },
    })),
  },
}));

const logWithOther = (other) => ({
  id: 1,
  type: 2,
  created_at: 1,
  other: JSON.stringify(other),
});

const renderLogs = async (items) => {
  state.items = items;
  const { result } = renderHook(() => useLogsData());
  await waitFor(() => expect(result.current.logs).toHaveLength(items.length));
  return result;
};

const renderJsonRow = (rows) => {
  const row = rows.find(({ key }) => key === '请求参数');
  expect(row).toBeDefined();
  const { container } = render(row.value);
  return {
    container,
    summary: container.querySelector('summary'),
    json: JSON.parse(container.querySelector('pre').textContent),
  };
};

it('管理员用折叠 JSON 查看统一的有效请求参数', async () => {
  state.isAdmin = true;
  const result = await renderLogs([
    logWithOther({
      admin_info: {
        request_params: {
          temperature: 0.7,
          top_p: 0.9,
          max_tokens: 4096,
          seed: 123,
          stream: true,
          reasoning_effort: 'high',
          size: '2048x2048',
          quality: 'high',
          background: 'transparent',
          metadata: { resolution: '2048x2048' },
        },
      },
    }),
  ]);

  const rows = result.current.expandData[1];
  const keys = rows.map(({ key }) => key);
  expect(keys).toContain('请求参数');
  expect(keys).not.toContain('图片尺寸');
  expect(keys).not.toContain('图片品质');
  expect(keys).not.toContain('思考档位');

  const { summary, json } = renderJsonRow(rows);
  expect(summary.textContent).toBe('查看 JSON');
  expect(json.temperature).toBe(0.7);
  expect(json.top_p).toBe(0.9);
  expect(json.max_tokens).toBe(4096);
  expect(json.reasoning_effort).toBe('high');
  expect(json.quality).toBe('high');
  expect(json.metadata).toEqual({ resolution: '2048x2048' });
});

it('普通用户看不到管理员请求参数，原有思考档位展示保留', async () => {
  state.isAdmin = false;
  const result = await renderLogs([
    logWithOther({
      reasoning_effort: 'low',
      admin_info: {
        request_params: { temperature: 0.7 },
      },
    }),
  ]);

  const rows = result.current.expandData[1];
  const keys = rows.map(({ key }) => key);
  expect(keys).not.toContain('请求参数');
  expect(keys).toContain('Reasoning Effort');
  expect(rows.find(({ key }) => key === 'Reasoning Effort').value).toBe('low');
});
