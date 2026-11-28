import { describe, it, expect } from 'vitest';
import {
  MUSIC_ENGINE_YUE2,
  MUSIC_ENGINE_OPTIONS_INLINE,
  MUSIC_ENGINE_MINIMAX_MUSIC3,
} from '../playgroundAdmin.constants';
import {
  musicExamplesForMode,
  yue2CotModesForMode,
  YUE2_COT_VALUES,
  YUE2_ABC_MAX_CHARS,
  parseMusicModelConfig,
  getEngineForMusicModel,
} from '../musicPlayground.constants';
import { defaultOptimizeSystemPrompt } from '../promptOptimize.constants';
import { defaultPromptGuide } from '../promptGuide.constants';

// YuE2(引擎族 yue2,GPUStack 部署名常写 music2)与 ACE-Step 的关键差异是**字段面整块相反**:
//   ACE-Step 有 BPM / 调式 / 演唱语言 / 时长这些独立控件,所以它的模板与建议都明令
//   「节奏与调性别写进描述」;
//   YuE2 一个都没有,描述是这些属性唯一能到达引擎的地方。
//
// 这一组守的就是这个反向关系:任何一处照抄 ACE-Step 的文案/模板都会**静默**丢参数
// (引擎忽略它不认的键,也从不抱怨描述里少了什么),review 看不出来,只能靠测试。

describe('YuE2 引擎族声明', () => {
  it('管理端下拉里有 yue2,取值与后端 common.MusicEngineYue2 一致', () => {
    expect(MUSIC_ENGINE_YUE2).toBe('yue2');
    const opt = MUSIC_ENGINE_OPTIONS_INLINE.find(
      (o) => o.value === MUSIC_ENGINE_YUE2,
    );
    expect(opt, '下拉里缺 YuE2').toBeTruthy();
    // 三族并存,且「默认(ACE-Step)」仍在首位 —— 存量部署不声明引擎族时行为不变
    expect(MUSIC_ENGINE_OPTIONS_INLINE[0].value).toBe('');
    expect(
      MUSIC_ENGINE_OPTIONS_INLINE.some(
        (o) => o.value === MUSIC_ENGINE_MINIMAX_MUSIC3,
      ),
    ).toBe(true);
  });

  it('parseMusicModelConfig 保住 engine 并按后端口径 lower+trim', () => {
    // parse 是白名单式重建,管理页保存时用它水合 —— 漏了 engine 等于运营每存一次就把它删掉
    const cfg = parseMusicModelConfig(
      JSON.stringify({
        models: { music2: { engine: ' YuE2 ', capabilities: ['文生音乐'] } },
      }),
    );
    expect(getEngineForMusicModel(cfg, 'music2')).toBe('yue2');
  });
});

describe('YuE2 的参数面', () => {
  it('cot 只在引擎接受的取值里给档位', () => {
    const t2m = yue2CotModesForMode('t2m').map((o) => o.value);
    const cover = yue2CotModesForMode('cover').map((o) => o.value);
    // 空串 = 不下发(引擎按玩法取默认),必须留
    expect(t2m[0]).toBe('');
    expect(cover[0]).toBe('');
    // t2m 三档齐全
    for (const v of ['full', 'melody', 'off']) expect(t2m).toContain(v);
    // cover 不接受 off(谱是从参考音扒出来的,不规划就没得渲染),档位表里不能出现
    expect(cover).not.toContain('off');
    expect(cover).toContain('melody');
    // 档位表与「下发前兜底的取值域」必须同源,否则界面能选、请求被静默丢弃
    for (const v of t2m.filter(Boolean)) {
      expect(YUE2_COT_VALUES.t2m, `t2m 取值域缺 ${v}`).toContain(v);
    }
    for (const v of cover.filter(Boolean)) {
      expect(YUE2_COT_VALUES.cover, `cover 取值域缺 ${v}`).toContain(v);
    }
  });

  it('ABC 乐谱上限取引擎那条硬约束', () => {
    // harness 的 MAX_ABC_CHARS;前端限长只是别让人白写 20000 字
    expect(YUE2_ABC_MAX_CHARS).toBe(16000);
  });
});

describe('YuE2 的一键示例', () => {
  it('文生音乐单独一套,风格描述自带速度与调性', () => {
    const yue2 = musicExamplesForMode('t2m', MUSIC_ENGINE_YUE2);
    const acestep = musicExamplesForMode('t2m', 'acestep');
    expect(yue2).not.toEqual(acestep);
    expect(yue2.length).toBeGreaterThan(0);
    for (const ex of yue2) {
      // YuE2 没有 BPM/调式字段 —— 示例描述里不写,用户就永远学不到要写
      expect(ex.prompt, `${ex.label} 的描述缺 BPM`).toMatch(/\d+\s*BPM/);
      expect(ex.prompt, `${ex.label} 的描述缺调性`).toMatch(
        /\b[A-G](#|b)?\s+(major|minor)\b/,
      );
      // 带了也只是在 inputs 里留死值,而且会被误当成有效配置
      expect(
        ex.params?.vocalLanguage,
        `${ex.label} 不该带 vocalLanguage`,
      ).toBeUndefined();
      expect(
        ex.params?.duration,
        `${ex.label} 不该带 duration`,
      ).toBeUndefined();
      // 三条示例:两条有人声、一条纯器乐 —— 纯器乐那条必须靠「不给歌词 + 描述写明
      // No vocals」表达,而不是像 ACE-Step 那样赖着引擎自动配词
      const hasLyrics = !!(ex.params?.lyrics || '').trim();
      if (!hasLyrics) {
        expect(ex.prompt, `${ex.label} 没有歌词却没说明是纯器乐`).toMatch(
          /no vocals/i,
        );
      } else {
        // 段落标签独占一行(引擎按它排曲式)
        expect(ex.params.lyrics, `${ex.label} 的段落标签未独占一行`).toMatch(
          /^\[[A-Za-z-]+\]$/m,
        );
      }
      // cot 是 YuE2 的卖点,示例里露出来
      expect(YUE2_COT_VALUES.t2m).toContain(ex.params?.cot);
    }
    // music2 若被声明成 YuE2,cover 仍复用通用示例(参考音 + 风格描述)
    expect(musicExamplesForMode('cover', MUSIC_ENGINE_YUE2)).toEqual(
      musicExamplesForMode('cover', 'acestep'),
    );
  });
});

describe('YuE2 的优化模板与写作建议', () => {
  it('优化模板与 ACE-Step / Music3 都不同,且要求把速度与调性写进描述', () => {
    const yue2 = defaultOptimizeSystemPrompt('t2m', MUSIC_ENGINE_YUE2);
    expect(yue2).not.toBe(defaultOptimizeSystemPrompt('t2m', 'acestep'));
    expect(yue2).not.toBe(
      defaultOptimizeSystemPrompt('t2m', MUSIC_ENGINE_MINIMAX_MUSIC3),
    );
    // 与 ACE-Step 那份恰好相反的硬要求
    expect(yue2).toMatch(/BPM/);
    expect(yue2).toMatch(/major|minor/);
    expect(yue2).toMatch(/No vocals/);
    // 歌词是独立输入,模板不许写词
    expect(yue2.toUpperCase()).toContain('NEVER WRITE');
    // 未声明引擎族时行为不变(ACE-Step 无专用模板 → 通用兜底)
    expect(defaultOptimizeSystemPrompt('t2m', '')).toBe(
      defaultOptimizeSystemPrompt('t2m', 'acestep'),
    );
  });

  it('写作建议按玩法分岔:文生音乐/改编有两份,重绘不给编', () => {
    const t2m = defaultPromptGuide('t2m', MUSIC_ENGINE_YUE2);
    const cover = defaultPromptGuide('cover', MUSIC_ENGINE_YUE2);
    expect(t2m).not.toBe(defaultPromptGuide('t2m', 'acestep'));
    expect(cover).not.toBe(defaultPromptGuide('cover', 'acestep'));
    // 两条最容易照 ACE-Step 写错的认知
    expect(t2m).toContain('纯器乐');
    expect(t2m).toContain('曲式规划');
    // 重绘不是 YuE2 的能力面(后端就地 400),落到通用版即可
    expect(defaultPromptGuide('repaint', MUSIC_ENGINE_YUE2)).toBe(
      defaultPromptGuide('repaint', 'acestep'),
    );
  });
});
