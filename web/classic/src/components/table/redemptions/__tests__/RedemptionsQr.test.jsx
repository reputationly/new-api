import React, { StrictMode } from 'react';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, act } from '@testing-library/react';

vi.mock('../../../../helpers', async (importOriginal) => {
  const actual = await importOriginal();
  return {
    ...actual,
    API: {
      get: vi.fn(),
      post: vi.fn(),
      put: vi.fn(),
      delete: vi.fn(),
    },
    showInfo: vi.fn(),
  };
});

vi.mock('../../../../components/common/ui/CardTable', () => ({
  default: ({ columns, dataSource }) => (
    <table>
      <tbody>
        {dataSource.map((record) => (
          <tr key={record.id}>
            {columns.map((column, index) => (
              <td key={column.dataIndex || column.key || index}>
                {typeof column.render === 'function'
                  ? column.render(record[column.dataIndex], record, 0)
                  : record[column.dataIndex]}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  ),
}));

import { API, showInfo } from '../../../../helpers';
import { getRedemptionsColumns } from '../RedemptionsColumnDefs';
import RedemptionsTable from '../RedemptionsTable';
import RedemptionQRModal from '../modals/RedemptionQRModal';
import { REDEMPTION_STATUS } from '../../../../constants/redemption.constants';

const t = (s) => s;
const NOW_MS = 1700000000000;
const NOW_SEC = Math.floor(NOW_MS / 1000);

const buildColumns = (overrides = {}) =>
  getRedemptionsColumns({
    t,
    manageRedemption: vi.fn(),
    copyText: vi.fn(),
    setEditingRedemption: vi.fn(),
    setShowEdit: vi.fn(),
    refresh: vi.fn(),
    redemptions: [],
    activePage: 1,
    showDeleteRedemptionModal: vi.fn(),
    showQrCodeModal: vi.fn(),
    ...overrides,
  });

const findOperateColumn = (columns) =>
  columns.find((column) => column.dataIndex === 'operate');

const renderOperateCell = (record, showQrCodeModal = vi.fn()) => {
  const columns = buildColumns({ showQrCodeModal });
  const column = findOperateColumn(columns);
  return {
    ...render(<>{column.render(undefined, record)}</>),
    showQrCodeModal,
  };
};

const makeRecord = (overrides = {}) => ({
  id: 11,
  key: 'QR-POLL-KEY',
  name: '测试码',
  status: REDEMPTION_STATUS.UNUSED,
  expired_time: 0,
  quota: 100,
  reward_type: 'points',
  used_user_id: 0,
  used_username: '',
  used_email: '',
  ...overrides,
});

const createTableProps = (redemptions, overrides = {}) => ({
  redemptions,
  loading: false,
  activePage: 1,
  pageSize: 10,
  tokenCount: redemptions.length,
  compactMode: false,
  handlePageChange: vi.fn(),
  rowSelection: {},
  handleRow: () => ({}),
  manageRedemption: vi.fn(),
  copyText: vi.fn(),
  setEditingRedemption: vi.fn(),
  setShowEdit: vi.fn(),
  refresh: vi.fn(),
  t,
  ...overrides,
});

const openQrModal = () => {
  fireEvent.click(screen.getByRole('button', { name: '查看二维码' }));
};

const flush = async (ms = 0) => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
};

beforeEach(() => {
  API.get.mockReset();
  API.get.mockResolvedValue({
    data: { success: true, data: { status: 1, expired_time: 0 } },
  });
  showInfo.mockReset();
});

describe('兑换人列', () => {
  it('已使用的兑换码显示 ID、登录账号和邮箱，不显示 display_name', () => {
    const columns = buildColumns();
    expect(
      columns.find((column) => column.title === '兑换人ID'),
    ).toBeUndefined();
    expect(columns.filter((column) => column.title === '兑换人')).toHaveLength(
      1,
    );

    const column = columns.find((curr) => curr.title === '兑换人');
    const record = makeRecord({
      status: REDEMPTION_STATUS.USED,
      used_user_id: 42,
      used_username: 'alice',
      used_email: 'alice@example.com',
      display_name: 'Alice Display',
    });
    const { container } = render(
      <>{column.render(record.used_user_id, record)}</>,
    );

    expect(container.textContent).toContain('ID: 42');
    expect(container.textContent).toContain('账号: alice');
    expect(container.textContent).toContain('邮箱: alice@example.com');
    expect(container.textContent).not.toContain('Alice Display');
  });

  it('未使用和已禁用的兑换码显示 -', () => {
    const column = buildColumns().find((curr) => curr.title === '兑换人');
    for (const status of [
      REDEMPTION_STATUS.UNUSED,
      REDEMPTION_STATUS.DISABLED,
    ]) {
      const record = makeRecord({
        status,
        used_user_id: 0,
        used_username: '',
        used_email: '',
      });
      const { container, unmount } = render(
        <>{column.render(record.used_user_id, record)}</>,
      );
      expect(container.textContent).toBe('-');
      unmount();
    }
  });
});

describe('查看二维码按钮', () => {
  const baseRecord = makeRecord({ id: 1, key: 'RAW-KEY' });

  it('未使用且未过期时可点击', () => {
    const { showQrCodeModal } = renderOperateCell({
      ...baseRecord,
      expired_time: Math.floor(Date.now() / 1000) + 3600,
    });
    const button = screen.getByRole('button', { name: '查看二维码' });
    expect(button).not.toBeDisabled();
    fireEvent.click(button);
    expect(showQrCodeModal).toHaveBeenCalledWith(
      expect.objectContaining({ id: 1, key: 'RAW-KEY' }),
    );
  });

  it.each([
    ['已使用', { ...baseRecord, status: REDEMPTION_STATUS.USED }],
    ['已禁用', { ...baseRecord, status: REDEMPTION_STATUS.DISABLED }],
    [
      '已过期',
      {
        ...baseRecord,
        expired_time: Math.floor(Date.now() / 1000) - 10,
      },
    ],
  ])('%s 时按钮禁用且点击不打开弹窗', (_label, record) => {
    const { showQrCodeModal } = renderOperateCell(record);
    const button = screen.getByRole('button', { name: '查看二维码' });
    expect(button).toBeDisabled();
    fireEvent.click(button);
    expect(showQrCodeModal).not.toHaveBeenCalled();
  });
});

describe('兑换码二维码弹窗', () => {
  it('渲染原始 key 的二维码和可读 key，并带白色静区', async () => {
    const record = makeRecord({ id: 7, key: 'raw-redemption-key-123' });
    const { unmount } = render(
      <RedemptionQRModal
        visible
        record={record}
        onCancel={vi.fn()}
        onStatusChange={vi.fn()}
        t={t}
      />,
    );

    expect(await screen.findByText('兑换码二维码')).toBeInTheDocument();
    expect(screen.getByText(record.key)).toBeInTheDocument();

    const svg = document.querySelector('.semi-modal svg[role="img"]');
    expect(svg).not.toBeNull();
    expect(svg.getAttribute('width')).toBe('256');
    expect(svg.getAttribute('height')).toBe('256');
    expect(svg.querySelector('path')).not.toBeNull();

    const wrapper = svg.parentElement;
    expect(wrapper.style.background).toMatch(/(#fff|#ffffff|255, 255, 255)/i);
    expect(wrapper.style.padding).toBe('16px');

    const firstMarkup = svg.outerHTML;
    unmount();

    render(
      <RedemptionQRModal
        visible
        record={{ ...record, key: 'another-redemption-key' }}
        onCancel={vi.fn()}
        onStatusChange={vi.fn()}
        t={t}
      />,
    );
    expect(
      await screen.findByText('another-redemption-key'),
    ).toBeInTheDocument();
    const secondSvg = document.querySelector('.semi-modal svg[role="img"]');
    expect(secondSvg.outerHTML).not.toBe(firstMarkup);
  });
});

describe('二维码弹窗轮询', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(NOW_MS);
  });

  afterEach(() => {
    delete document.hidden;
    vi.useRealTimers();
  });

  it('已被用户兑换时自动关闭、刷新列表并提示一次', async () => {
    API.get.mockResolvedValue({
      data: {
        success: true,
        data: { id: 11, status: REDEMPTION_STATUS.USED, expired_time: 0 },
      },
    });
    const refresh = vi.fn();
    render(
      <RedemptionsTable {...createTableProps([makeRecord()], { refresh })} />,
    );

    openQrModal();
    expect(screen.getByText('兑换码二维码')).toBeInTheDocument();
    await flush(0);

    expect(API.get).toHaveBeenCalledWith('/api/redemption/11', {
      skipErrorHandler: true,
    });
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledWith('该兑换码已被用户兑换，记录已更新');
    expect(screen.getByRole('button', { name: '查看二维码' })).toBeDisabled();

    await flush(6000);
    expect(API.get).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledTimes(1);
  });

  it('状态变为禁用时按通用消息关闭；请求出错不关闭', async () => {
    API.get
      .mockRejectedValueOnce(new Error('network'))
      .mockResolvedValueOnce({
        data: { success: true, data: { status: 1, expired_time: 0 } },
      })
      .mockResolvedValueOnce({
        data: { success: true, data: { status: 2, expired_time: 0 } },
      });
    const refresh = vi.fn();
    render(
      <RedemptionsTable {...createTableProps([makeRecord()], { refresh })} />,
    );

    openQrModal();
    await flush(0);
    expect(API.get).toHaveBeenCalledTimes(1);
    expect(refresh).not.toHaveBeenCalled();
    expect(showInfo).not.toHaveBeenCalled();
    expect(screen.getByText('兑换码二维码')).toBeInTheDocument();

    await flush(2000);
    expect(API.get).toHaveBeenCalledTimes(2);
    expect(refresh).not.toHaveBeenCalled();
    expect(screen.getByText('兑换码二维码')).toBeInTheDocument();

    await flush(2000);
    expect(API.get).toHaveBeenCalledTimes(3);
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledWith('兑换码状态已变化，二维码已关闭');

    await flush(4000);
    expect(API.get).toHaveBeenCalledTimes(3);
  });

  it('返回的过期时间已到时关闭并提示状态变化', async () => {
    API.get.mockResolvedValue({
      data: {
        success: true,
        data: { status: 1, expired_time: NOW_SEC - 1 },
      },
    });
    const refresh = vi.fn();
    render(
      <RedemptionsTable {...createTableProps([makeRecord()], { refresh })} />,
    );

    openQrModal();
    await flush(0);

    expect(refresh).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledWith('兑换码状态已变化，二维码已关闭');
  });

  it('兑换码被删除时关闭弹窗、刷新列表并提示已删除', async () => {
    API.get.mockResolvedValue({
      data: { success: false, message: 'record not found' },
    });
    const refresh = vi.fn();
    render(
      <RedemptionsTable {...createTableProps([makeRecord()], { refresh })} />,
    );

    openQrModal();
    await flush(0);

    expect(API.get).toHaveBeenCalledWith('/api/redemption/11', {
      skipErrorHandler: true,
    });
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledWith('兑换码已被删除，二维码已关闭');
  });

  it('长时间打开后自动降频，避免一个弹窗耗尽接口限流额度', async () => {
    API.get.mockResolvedValue({
      data: { success: true, data: { status: 1, expired_time: 0 } },
    });
    render(<RedemptionsTable {...createTableProps([makeRecord()])} />);

    openQrModal();
    await flush(0);
    expect(API.get).toHaveBeenCalledTimes(1);

    // 前 30 秒保持 2 秒一次（0..28s 共 15 次）；30 秒后降到 10 秒一次。
    await flush(30000);
    expect(API.get).toHaveBeenCalledTimes(15);

    await flush(30000);
    expect(API.get).toHaveBeenCalledTimes(18);
  });

  it('页面隐藏时暂停，恢复可见后立即复查', async () => {
    let hidden = true;
    Object.defineProperty(document, 'hidden', {
      configurable: true,
      get: () => hidden,
    });
    render(<RedemptionsTable {...createTableProps([makeRecord()])} />);

    openQrModal();
    await flush(0);
    await flush(6000);
    expect(API.get).not.toHaveBeenCalled();

    hidden = false;
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(API.get).toHaveBeenCalledTimes(1);

    hidden = true;
    await flush(2000);
    expect(API.get).toHaveBeenCalledTimes(1);

    hidden = false;
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(API.get).toHaveBeenCalledTimes(2);
  });

  it('请求未返回时不重叠发起，卸载后停止轮询', async () => {
    let resolvePending;
    API.get.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolvePending = resolve;
        }),
    );
    const { unmount } = render(
      <RedemptionsTable {...createTableProps([makeRecord()])} />,
    );

    openQrModal();
    await flush(0);
    expect(API.get).toHaveBeenCalledTimes(1);

    await flush(6000);
    expect(API.get).toHaveBeenCalledTimes(1);

    unmount();
    resolvePending({
      data: { success: true, data: { status: 3, expired_time: 0 } },
    });
    await flush(0);
    expect(showInfo).not.toHaveBeenCalled();
    await flush(4000);
    expect(API.get).toHaveBeenCalledTimes(1);
  });

  it('StrictMode 下只刷新和提示一次', async () => {
    API.get.mockResolvedValue({
      data: {
        success: true,
        data: { id: 11, status: REDEMPTION_STATUS.USED, expired_time: 0 },
      },
    });
    const refresh = vi.fn();
    render(
      <StrictMode>
        <RedemptionsTable {...createTableProps([makeRecord()], { refresh })} />
      </StrictMode>,
    );

    openQrModal();
    await flush(0);

    expect(refresh).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledTimes(1);
    expect(showInfo).toHaveBeenCalledWith('该兑换码已被用户兑换，记录已更新');
  });
});
