import { describe, expect, it } from 'vitest';
import { FACADE_TASK_TYPE_META } from '../TaskLogsColumnDefs';

describe('任务日志歌声类型标签', () => {
  it('svs 显示歌声合成、svc 显示歌声转换（不能落到图生视频）', () => {
    expect(FACADE_TASK_TYPE_META.svs?.label).toBe('歌声合成');
    expect(FACADE_TASK_TYPE_META.svc?.label).toBe('歌声转换');
  });
});
