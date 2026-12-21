import React from 'react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { MemoryRouter, useLocation } from 'react-router-dom';

vi.mock('../../../helpers', async () => {
  const actual = await vi.importActual('../../../helpers');
  return {
    ...actual,
    isRoot: vi.fn(),
    API: { get: vi.fn() },
    showError: vi.fn(),
    showSuccess: vi.fn(),
  };
});
vi.mock('../../../components/settings/ArkAssetSetting', () => ({
  default: () => <div>ASSET_CONFIG</div>,
}));

import { API, isRoot } from '../../../helpers';
import ArkAssetsAdmin from '../index';

function LocationProbe() {
  const loc = useLocation();
  return <div data-testid='location'>{loc.search}</div>;
}

function renderPage(initialEntry) {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <ArkAssetsAdmin />
      <LocationProbe />
    </MemoryRouter>,
  );
}

describe('素材库管理页签与权限', () => {
  beforeEach(() => {
    isRoot.mockReset();
    API.get.mockReset();
    API.get.mockResolvedValue({
      data: { success: true, data: { items: [], total: 0 } },
    });
  });

  it('超管默认看列表，配置页签首次点击才加载并写入 URL', async () => {
    isRoot.mockReturnValue(true);
    renderPage('/console/ark-assets-admin');

    expect(await screen.findByText('素材库列表')).toBeInTheDocument();
    expect(screen.queryByText('ASSET_CONFIG')).not.toBeInTheDocument();
    expect(
      API.get.mock.calls.some(([url]) => url.includes('/api/option/')),
    ).toBe(false);

    fireEvent.click(screen.getByText('素材库配置'));
    expect(await screen.findByText('ASSET_CONFIG')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toContain(
        'tab=config',
      ),
    );
  });

  it('普通管理员看不到配置页签，带 config 进入会回到列表', async () => {
    isRoot.mockReturnValue(false);
    renderPage('/console/ark-assets-admin?tab=config');

    expect(await screen.findByText('素材库列表')).toBeInTheDocument();
    expect(screen.queryByText('素材库配置')).not.toBeInTheDocument();
    expect(screen.queryByText('ASSET_CONFIG')).not.toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toContain('tab=list'),
    );
  });
});
