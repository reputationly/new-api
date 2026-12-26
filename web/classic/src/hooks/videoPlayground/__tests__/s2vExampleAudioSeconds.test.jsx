import React from 'react';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, waitFor, act } from '@testing-library/react';

vi.mock('../../../helpers', () => ({
  API: { get: vi.fn(() => new Promise(() => {})), post: vi.fn() },
  showError: vi.fn(),
  showSuccess: vi.fn(),
  showInfo: vi.fn(),
  processGroupsData: (data) =>
    (data || []).map((g) => ({ label: g, value: g })),
  processModelsData: (list, cur) => ({
    modelOptions: (list || []).map((m) => ({ label: m, value: m })),
    selectedModel: (list || []).includes(cur) ? cur : (list || [])[0],
  }),
  getUserModelsCached: vi.fn(() =>
    Promise.resolve({ success: true, data: [] }),
  ),
  cachedGet: vi.fn(() => Promise.resolve({ success: true, data: [] })),
  getLogo: () => '',
  stringToColor: () => '#000',
}));
vi.mock('../../../helpers/playgroundMediaStorage', () => ({
  persistWithMedia: vi.fn(),
  hydrateConversationsFromStorage: vi.fn(() => Promise.resolve([])),
  stripUnresolvedMediaRefs: (x) => x,
  isMediaRef: () => false,
}));
vi.mock('../../../utils/playgroundMedia', () => ({
  urlToDataUrl: vi.fn(async () => 'data:audio/wav;base64,AAA'),
  probeAudioDataUrlSeconds: vi.fn(async () => 10.2),
}));

import { StatusContext } from '../../../context/Status';
import { UserContext } from '../../../context/User';
import { useVideoGeneration } from '../useVideoGeneration';

const wrapper = ({ children }) => (
  <UserContext.Provider
    value={[{ user: { id: 1, group: 'default' } }, () => {}]}
  >
    <StatusContext.Provider value={[{ status: {} }, () => {}]}>
      {children}
    </StatusContext.Provider>
  </UserContext.Provider>
);

beforeEach(() => localStorage.clear());
afterEach(() => localStorage.clear());

// 数字人示例不走 MediaFileInput 的 onChange;它只把 fetch 到的 audioData 写进 inputs。
// audioSeconds 若没人补，Realita 的 duration 校验会报“无法读取驱动音频时长”。
describe('数字人示例加载', () => {
  it('会从示例音频补出 audioSeconds', async () => {
    const { result } = renderHook(() => useVideoGeneration({ mode: 's2v' }), {
      wrapper,
    });
    await act(async () => {
      await result.current.applyExample({
        prompt: 'p',
        files: { audioData: '/playground-samples/audio/infinitetalk-driving.wav' },
      });
    });
    await waitFor(() => expect(result.current.inputs.audioData).toBeTruthy());
    expect(result.current.inputs.audioSeconds).toBeGreaterThan(0);
  });
});
