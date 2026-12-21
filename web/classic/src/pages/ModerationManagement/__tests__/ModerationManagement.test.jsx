import React from 'react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { MemoryRouter, useLocation } from 'react-router-dom';

vi.mock('../../../helpers', async () => {
  const actual = await vi.importActual('../../../helpers');
  return { ...actual, isRoot: vi.fn() };
});
vi.mock('../../../components/settings/ModerationConfigPanel', () => ({
  default: () => <div>CONFIG_PANEL</div>,
}));
vi.mock('../../../components/table/moderation-logs', () => ({
  default: () => <div>RECORDS_PANEL</div>,
}));

import { isRoot } from '../../../helpers';
import ModerationManagement from '../index';

function LocationProbe() {
  const loc = useLocation();
  return <div data-testid='location'>{loc.search}</div>;
}

function renderPage(initialEntry) {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <ModerationManagement />
      <LocationProbe />
    </MemoryRouter>,
  );
}

describe('审核管理页签与权限', () => {
  beforeEach(() => {
    isRoot.mockReset();
  });

  it('超管默认落到审核配置，切到审核记录后写回 URL', async () => {
    isRoot.mockReturnValue(true);
    renderPage('/console/moderation');
    expect(await screen.findByText('CONFIG_PANEL')).toBeInTheDocument();
    expect(screen.queryByText('RECORDS_PANEL')).not.toBeInTheDocument();
    fireEvent.click(screen.getByText('审核记录'));
    expect(await screen.findByText('RECORDS_PANEL')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toContain(
        'tab=records',
      ),
    );
  });

  it('普通管理员看不到配置页，直接打开 config 会被改回 records', async () => {
    isRoot.mockReturnValue(false);
    renderPage('/console/moderation?tab=config');
    expect(await screen.findByText('RECORDS_PANEL')).toBeInTheDocument();
    expect(screen.queryByText('CONFIG_PANEL')).not.toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByTestId('location').textContent).toContain(
        'tab=records',
      ),
    );
  });
});
