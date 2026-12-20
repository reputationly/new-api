import React, { useState } from 'react';
import {
  Banner,
  Button,
  Card,
  Form,
  Space,
  Tag,
  TextArea,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../helpers';

const { Text } = Typography;

// 聚合(编排)模型配置。一个对外模型名 = 一条固定流水线:
//   图片: 提示词增强 → 生成
//   视频: 提示词增强 → 生成 → 超分
//
// 配置本身是一份 JSON(与 VideoModelConfig 等同一套存取惯例)。这里刻意**不做**逐字段
// 的可视化表单:流水线的段数与字段随玩法而变,表单化之后每加一种 stage 就要改一次 UI,
// 而运营真正需要的是"配完能立刻知道对不对" —— 那由下面的「干跑校验」提供,
// 它把配置放进当前站点的模型/分组/能力现状里对一遍,零成本、秒回。
const SettingsAggregateModel = ({ options, refresh }) => {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [checking, setChecking] = useState(false);
  const [results, setResults] = useState(null);
  const [draft, setDraft] = useState(null);

  const raw = draft ?? options['AggregateModelConfig'] ?? '';

  const submit = async () => {
    try {
      setLoading(true);
      const res = await API.put('/api/option/', {
        key: 'AggregateModelConfig',
        value: raw,
      });
      if (res.data.success) {
        showSuccess(t('保存成功'));
        setDraft(null);
        refresh?.();
      } else {
        showError(res.data.message);
      }
    } catch (e) {
      showError(t('保存失败'));
    } finally {
      setLoading(false);
    }
  };

  // 干跑校验:把**编辑器里这份尚未保存的**配置发过去校验,让问题在点保存之前就暴露。
  const dryRun = async () => {
    let parsed;
    try {
      parsed = raw.trim() ? JSON.parse(raw) : [];
    } catch (e) {
      showError(t('配置不是合法 JSON：') + e.message);
      return;
    }
    try {
      setChecking(true);
      const res = await API.post('/api/option/aggregate_model_dry_run', {
        models: parsed,
      });
      if (res.data.success) {
        setResults(res.data.data);
      } else {
        showError(res.data.message);
      }
    } catch (e) {
      showError(t('校验失败'));
    } finally {
      setChecking(false);
    }
  };

  const levelTag = (level) => {
    if (level === 'error') return <Tag color='red'>{t('错误')}</Tag>;
    if (level === 'warn') return <Tag color='orange'>{t('注意')}</Tag>;
    return <Tag color='green'>{t('通过')}</Tag>;
  };

  return (
    <Card>
      {/* <Form> 在这里只为 Form.Section 提供上下文(拿它的分区标题样式,与
          SettingsChannelAffinity 等同目录组件一致)。**不放任何 Form 字段** ——
          本组件的真相是下面的 draft/raw,不需要也不应再有一份 Semi 字段状态。 */}
      <Form>
        <Form.Section text={t('聚合模型（流水线编排）')}>
          <Banner
            type='info'
            closeIcon={null}
            description={
              <div>
                {t(
                  '一个对外模型名对应一条固定流水线：图片为「提示词增强 → 生成」，视频为「提示词增强 → 生成 → 超分」。',
                )}
                <br />
                {t(
                  '聚合模型不会出现在模型广场与 /v1/models，只有知道模型名才能调用；分组与令牌白名单照常生效。',
                )}
                <br />
                {t(
                  '各段独立计费：客户账单上会出现生成段、超分段与增强模型各自的消费记录。',
                )}
              </div>
            }
            style={{ marginBottom: 12 }}
          />

          <div style={{ marginBottom: 6 }}>
            <Text strong>{t('配置（JSON）')}</Text>
          </div>
          {/* 用**受控的普通 TextArea**,不用 Form.TextArea。
              Form.TextArea 自带内部字段状态:initValue 只在挂载时取一次,而
              ModelSetting 先以 AggregateModelConfig:'' 渲染、再异步 getOptions()
              取真值(ModelSetting.jsx:53)。于是已保存的配置永远显示不出来 ——
              编辑器一片空白,但 raw 里其实有内容。运营会以为"还没配过",写一个模型
              存进去,就静默覆盖掉之前整份配置。
              兄弟组件靠 useEffect(props.options) + formApi.setValues 同步(见
              SettingGeminiModel.jsx),但本组件自己已经有 draft/raw 这一份真相,
              再引一份字段状态就是两个真相来源 —— 正是这个 bug 的成因。 */}
          <TextArea
            value={raw}
            onChange={(v) => setDraft(v)}
            autosize={{ minRows: 12, maxRows: 30 }}
            placeholder={`[
  {
    "name": "h3-2k",
    "type": "video",
    "enabled": true,
    "generate": { "model": "minimax-h3", "overrides": { "size": "1280x720" } },
    "upscale":  { "model": "relayvsr", "target_size": "2k", "sr_ratio": 2 },
    "prompt_enhance": {
      "model": "qwen3.8-flash-fp8",
      "mode": "singlecall"
    }
  }
]`}
          />
          {/* extraText 是 Form 字段专有属性,普通 TextArea 不认(传了会被当成未知 DOM
              属性丢弃,说明文字直接消失)。改成紧随其后的独立说明块。 */}
          <div style={{ marginTop: 6 }}>
            <Text type='secondary' size='small'>
              {t(
                'generate.overrides 是客户参数的覆盖值：客户传的尺寸是他要的「最终」尺寸，生成段收到的应是「中间」尺寸，最终分辨率由超分段产出。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                'upscale.sr_ratio 是下发给超分引擎的倍率。RelayVSR 这类固定倍率引擎必须填（RelayVSR_X2 填 2），不填按 4.0 下发会导致超分失败、交付生成段原始分辨率。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                'prompt_enhance 会把本次请求的输入图和参考视频一并发给增强模型，因此请配置一个支持视觉的模型；纯文本模型可能直接忽略素材并照常返回文字，增强会静默退化成凭空臆造。多数模型即使「收下」了视频也只是照样编一段通顺的描述而不报错，配之前请实测。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                'prompt_enhance.thinking 默认关闭，一般不要打开：思考型模型会从用户消息重新推导任务、绕开系统提示词里的结构要求——实测某模型五次里有两次整份跑偏，交来一份自造的 JSON。关掉后同一模型 16-21 秒且稳定（开着是 39-97 秒、五次里三次可用），视觉理解不受影响。对非思考模型这个开关是安全的空操作。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                'prompt_enhance.mode 可选 singlecall、qwen_pe、h3_image_pe 或 text；留空等同 text。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                '· singlecall：一次调用同时产出生产记录与最终提示词，输出 H3 官方格式（英文，integrated_multimodal_description / overall_soundscape / non_diegetic_music 三节）。程序只做轻量传输检查：镜头时长加起来必须等于请求时长、不能引用没传的素材、用户写明的台词必须原样保留——这些在 text 模式下不报错，只是出来的视频不对。编译失败会回落 text 改写，不会直接用原始提示词。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                '· h3_image_pe：MiniMax H3-Image 的内置 PE 提示词；有输入图走 EDIT，无图走 T2I，校验 JSON 与画幅，失败时使用原始提示词。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                '· 留空或 text：一次性改写，输出官方客户端那套中文格式（全局基准 →【镜头N】）。只有这个模式会用 system_prompt。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                'prompt_enhance.appendix 追加在官方清单之后的项目自有约束：填内置名 slide_design（幻灯片整页：禁编造上屏文案、限版式）或 slide_cutout（透明素材：单主体、纯透明底、无投影），也可以直接写一段自定义文本。只有 h3_image_pe 与 qwen_pe 会追加它，其余模式配了也不生效（干跑校验会提示）；内置名与模式是配对的，slide_design 只能配 h3_image_pe、slide_cutout 只能配 qwen_pe，配串会让改写产物取不到字段。留空表示不加附录。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                '曾经还有个 ir 模式（模型先产出结构化 JSON 再由服务端渲染）。上游已废弃那套架构，我们也从未在生产启用过，现已整体删除——存量配置里若还写着 ir，干跑校验会报「不认识」，请改成 singlecall。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                'prompt_enhance.timeout_seconds 调整预算（singlecall 默认 120 秒）；配小了不会报错，只会每次超时并静默回落 text。',
              )}
            </Text>
            <br />
            <Text type='secondary' size='small'>
              {t(
                'type 目前有 image / video / music 三种。music 支持 MiniMax-Music3、ACE-Music 与 ACE-Step：前两者的字段语义与视频相反，顶层 prompt 是**歌词**、metadata.instructions 才是曲风描述，所以增强改写的是 instructions，歌词一个字都不动；其中 Music3 不支持纯器乐，ACE-Music 支持纯器乐（歌词位写 [Instrumental]）。ACE-Step 则相反：顶层 prompt 是描述、metadata.lyrics 是歌词。音乐聚合的 prompt_enhance.mode 用 text（三节结构化 caption 是纯文本，没有画幅也没有 H3 的编译事实），默认预算 30 秒。请把它 generate 的那个模型在「音乐模型配置」里声明对应 engine（minimax-music3 / ace-music / acestep），否则运行时只能按模型名猜。',
              )}
            </Text>
          </div>

          <Space style={{ marginTop: 12 }}>
            <Button onClick={dryRun} loading={checking}>
              {t('干跑校验')}
            </Button>
            <Button theme='solid' onClick={submit} loading={loading}>
              {t('保存')}
            </Button>
          </Space>
          <div style={{ marginTop: 6 }}>
            <Text type='secondary' size='small'>
              {t(
                '干跑校验不发起任何真实调用，不消耗算力也不计费。它检查的是配置本身：模型能否路由、分组继承结果、超分模型是否具备超分能力等——这些体验区验证不了，且配错时不会报错，只会默默出差档。效果好不好请到体验区验证。',
              )}
            </Text>
          </div>

          {results && (
            <Card
              style={{ marginTop: 12 }}
              title={
                <Space>
                  {t('校验结果')}
                  {results.passed ? (
                    <Tag color='green'>{t('通过')}</Tag>
                  ) : (
                    <Tag color='red'>{t('存在错误')}</Tag>
                  )}
                </Space>
              }
            >
              {results.message && (
                <Banner
                  type={results.passed ? 'info' : 'danger'}
                  closeIcon={null}
                  description={results.message}
                  style={{ marginBottom: 12 }}
                />
              )}
              {(results.results || []).map((r) => (
                <div key={r.name} style={{ marginBottom: 16 }}>
                  <Space>
                    <Text strong>{r.name}</Text>
                    {r.groups_inherited && (
                      <Tag color='blue'>
                        {t('分组继承自生成段')}
                        {r.groups?.length ? `：${r.groups.join(', ')}` : ''}
                      </Tag>
                    )}
                    {r.billable_models?.length > 0 && (
                      <Tag color='grey'>
                        {t('计费段')}：{r.billable_models.join(' + ')}
                      </Tag>
                    )}
                  </Space>
                  <div style={{ marginTop: 6 }}>
                    {(r.checks || []).map((ch, idx) => (
                      <div key={idx} style={{ marginBottom: 4 }}>
                        <Space align='start'>
                          {levelTag(ch.level)}
                          <Text
                            type={ch.level === 'error' ? 'danger' : undefined}
                          >
                            {ch.message}
                          </Text>
                        </Space>
                      </div>
                    ))}
                  </div>
                </div>
              ))}
            </Card>
          )}
        </Form.Section>
      </Form>
    </Card>
  );
};

export default SettingsAggregateModel;
