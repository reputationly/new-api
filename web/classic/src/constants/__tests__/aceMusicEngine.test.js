import { describe, it, expect } from 'vitest';
import {
  MUSIC_ENGINE_ACE_MUSIC,
  MUSIC_ENGINE_MINIMAX_MUSIC3,
  MUSIC_ENGINE_OPTIONS_INLINE,
} from '../playgroundAdmin.constants';
import {
  isVllmOmniMusicEngine,
  musicExamplesForMode,
} from '../musicPlayground.constants';
import { defaultOptimizeSystemPrompt } from '../promptOptimize.constants';

// ACE-Music 与 MiniMax-Music3 共用 vLLM-Omni 音乐契约（描述→instructions、歌词→input、
// 走 tts），前端在这两族上必须走同一条路；唯一不同的是纯器乐（ACE 支持）。
describe('ACE-Music 引擎族声明', () => {
  it('管理端下拉里有 ace-music，取值与后端 common.MusicEngineAceMusic 一致', () => {
    expect(MUSIC_ENGINE_ACE_MUSIC).toBe('ace-music');
    expect(
      MUSIC_ENGINE_OPTIONS_INLINE.some(
        (o) => o.value === MUSIC_ENGINE_ACE_MUSIC,
      ),
      '下拉里缺 ACE-Music',
    ).toBe(true);
    // 默认（ACE-Step）仍在首位，存量部署不声明引擎族时行为不变
    expect(MUSIC_ENGINE_OPTIONS_INLINE[0].value).toBe('');
  });

  it('isVllmOmniMusicEngine 认 Music3 与 ACE-Music，不认 YuE2 / ACE-Step', () => {
    expect(isVllmOmniMusicEngine(MUSIC_ENGINE_MINIMAX_MUSIC3)).toBe(true);
    expect(isVllmOmniMusicEngine(MUSIC_ENGINE_ACE_MUSIC)).toBe(true);
    expect(isVllmOmniMusicEngine('yue2')).toBe(false);
    expect(isVllmOmniMusicEngine('acestep')).toBe(false);
    expect(isVllmOmniMusicEngine('')).toBe(false);
  });

  it('示例与优化模板跟 Music3 同源（同一套字段语义）', () => {
    expect(musicExamplesForMode('t2m', MUSIC_ENGINE_ACE_MUSIC)).toEqual(
      musicExamplesForMode('t2m', MUSIC_ENGINE_MINIMAX_MUSIC3),
    );
    expect(defaultOptimizeSystemPrompt('t2m', MUSIC_ENGINE_ACE_MUSIC)).toBe(
      defaultOptimizeSystemPrompt('t2m', MUSIC_ENGINE_MINIMAX_MUSIC3),
    );
  });
});
