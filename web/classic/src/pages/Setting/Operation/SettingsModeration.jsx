import React, { useEffect, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Card,
  Col,
  Form,
  Input,
  InputNumber,
  Row,
  Select,
  Space,
  Spin,
  Switch,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import {
  API,
  compareObjects,
  showError,
  showSuccess,
  showWarning,
} from '../../../helpers';
import {
  moderationDialectDefault,
  moderationDialectsFor,
  moderationStrictnessApplies,
} from '../../../constants/moderation.constants';
import { useTranslation } from 'react-i18next';

// 内容审核设置。见 docs/content-moderation-design.md §8。
//
// 与屏蔽词、审核策略、分组覆盖同处「审核管理 → 审核配置」。关键词层（L0）
// 同时受这里的开关与旧敏感词总闸约束，分开放会让人以为它们互不相干。

/** 新增节点的默认值。取值依据见各字段的 extraText。 */
const newEndpoint = () => ({
  name: '',
  base_url: '',
  model: '',
  api_key: '',
  modality: 'text',
  // 默认给存量一直在跑的那个协议，不给新的——新增一个节点不该顺手改变判定行为。
  dialect: 'qwen3guard',
  timeout_ms: 3000,
  input_limit: 24000,
  enabled: true,
});

/**
 * 保存前校验。与后端 validateModerationEndpoints 一致：
 * 名称是这套配置事实上的主键（凭证按名回捞、故障冻结按名记），
 * 启用却填不全的节点会进调用轮换，在拦截模式下把每次审核都变成失败。
 */
function validateEndpoints(endpoints) {
  const seen = new Set();
  // 同模态下已启用节点的协议，用于下面的唯一性检查。
  const activeDialect = {};
  const dialectOwner = {};
  for (let i = 0; i < endpoints.length; i++) {
    const e = endpoints[i];
    const name = (e.name || '').trim();
    if (!name) return `第 ${i + 1} 个审核节点没有填名称`;
    if (seen.has(name)) return `审核节点名称重复：${name}`;
    seen.add(name);
    // 改名会让密钥回捞落空：后端按 name 去旧配置里取原密文（api_key 留空表示
    // 「保持不变」），名字一改就找不到，凭证被静默清空，之后每次调用 401、
    // 节点被冻结 10 分钟，拦截模式下就是全站拒绝——而界面只会显示「保存成功」。
    if (
      e.has_api_key &&
      e._originalName &&
      name !== e._originalName &&
      !e.api_key
    ) {
      return `审核节点「${e._originalName}」改名为「${name}」后，需要重新填写 API Key（密钥是按名称保管的，改名后找不回原值）`;
    }
    if (!e.enabled) continue;
    if (!(e.base_url || '').trim() || !(e.model || '').trim()) {
      return `审核节点 ${name} 已启用，但地址或模型名为空`;
    }
    // 同模态下启用的节点必须用同一个协议。混用会让同一份输入因为落到不同节点
    // 而得到不同判定（节点是轮换的），申诉和误杀率统计都无从下手。
    // 在前端也拦一道是为了让报错就地出现在这张卡片上，而不是提交后才弹。
    const modality = e.modality || 'text';
    const dialect = e.dialect || moderationDialectDefault(modality);
    const label = modality === 'image' ? '图片' : '文本';
    if (activeDialect[modality] && activeDialect[modality] !== dialect) {
      return (
        `${label}节点「${name}」用的判定协议与「${dialectOwner[modality]}」不同；` +
        `同一模态下启用的节点必须使用同一协议。切换模型请先停用旧协议的节点，再启用新协议的节点`
      );
    }
    activeDialect[modality] = dialect;
    dialectOwner[modality] = name;
  }
  return '';
}

/** 该节点当前选中的协议定义（含模型名占位、分段上限默认值、说明文案）。 */
function currentDialect(ep) {
  const modality = ep.modality || 'text';
  const dialect = ep.dialect || moderationDialectDefault(modality);
  return moderationDialectsFor(modality).find((d) => d.value === dialect);
}

function parseEndpoints(raw) {
  if (!raw) return [];
  try {
    const v = JSON.parse(raw);
    return Array.isArray(v) ? v : [];
  } catch (e) {
    return [];
  }
}

/** model_filter 是嵌套结构，配置管理器把它整体存成一个 JSON 字符串键。 */
function parseModelFilter(raw) {
  if (!raw) return { mode: 'all', models: [] };
  try {
    const v = JSON.parse(raw);
    return { mode: v.mode || 'all', models: v.models || [] };
  } catch (e) {
    // 解析不出来按「全部」处理：这个字段决定哪些模型走审核，
    // 坏值当成 include 会静默漏审，当成 all 最多是多审几个模型。
    return { mode: 'all', models: [] };
  }
}

function buildModelFilter(mode, modelsText) {
  return JSON.stringify({
    mode,
    models: (modelsText || '')
      .split('\n')
      .map((s) => s.trim())
      .filter(Boolean),
  });
}

export default function SettingsModeration(props) {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [inputs, setInputs] = useState({
    'moderation.mode': 'off',
    // 上传图片/视频的第二层默认值；空 = 跟随输入文本模式。只设它不会影响文字。
    'moderation.input_media_mode': '',
    // 产物侧（我们生成的图片/视频）。与 mode 分开：产物违规是模型的问题，
    // 用户的 prompt 可能完全无辜，两侧的处置口径不同（§12.4.5）。
    'moderation.output_mode': 'off',
    // 与 setting/system_setting/moderation.go 的 moderationSettings 保持一致，
    // 理由见 OperationSetting.jsx 同名键上的注释。
    'moderation.keyword_enabled': true,
    'moderation.keyword_mode': '',
    'moderation.fail_open': true,
    'moderation.model_filter': '',
    // 声明它只是为了让 props.options 里的值能落进 currentInputs；实际编辑走独立的
    // endpoints state，提交时在 onSubmit 里单独处理。
    'moderation.endpoints': '',
    'moderation.log_pass_sample_rate': 0.01,
    'moderation.log_queue_size': 2048,
    'moderation.retention_block_days': 180,
    'moderation.retention_pass_days': 3,
    // 下面两个是纯 UI 字段，用来把 model_filter 那个 JSON 拆成两个控件。
    // 必须放进 inputs：Form 的 values 是受控的，不在 values 里的字段每次
    // 重渲染都会被置空，光靠 initValue 撑不住。提交时按前缀过滤掉。
    filterMode: 'all',
    filterModels: '',
  });
  const refForm = useRef();
  const [inputsRow, setInputsRow] = useState(inputs);
  const [status, setStatus] = useState(null);

  // 审核节点是动态列表，不走 Form 的受控 values（那套按固定字段名绑定，
  // 增删行会很别扭），单独用一份 state，提交时序列化成 moderation.endpoints。
  const [endpoints, setEndpoints] = useState([]);
  const [endpointsRow, setEndpointsRow] = useState('[]');
  // 每个节点的测试结果，按下标存。key 用下标而不是 name：名字本身可编辑，
  // 改到一半时用它当 key 会让结果错位到别的行上。
  const [testResults, setTestResults] = useState({});

  // 运行态。原文能不能留存取决于一个只在环境变量里的密钥，不在这里显示的话，
  // 「为什么看不到原文」只能靠翻服务日志回答（§8.4）。
  useEffect(() => {
    API.get('/api/moderation/status')
      .then((res) => {
        if (res.data?.success) setStatus(res.data.data);
      })
      .catch(() => {
        // 运行态拿不到不影响改配置，静默即可
      });
  }, []);

  function handleFieldChange(fieldName) {
    return (value) => {
      setInputs((prev) => ({ ...prev, [fieldName]: value }));
    };
  }

  // 两个 UI 控件同时写回 model_filter 那个 JSON 键，这样差异检测不用开特例。
  function handleFilterChange(nextMode, nextModelsText) {
    setInputs((prev) => {
      const mode = nextMode ?? prev.filterMode ?? 'all';
      const modelsText = nextModelsText ?? prev.filterModels ?? '';
      return {
        ...prev,
        filterMode: mode,
        filterModels: modelsText,
        'moderation.model_filter': buildModelFilter(mode, modelsText),
      };
    });
  }

  function updateEndpoint(idx, field, value) {
    setEndpoints((prev) =>
      prev.map((e, i) => {
        if (i !== idx) return e;
        const next = { ...e, [field]: value };
        // 切成图片节点时把超时抬上来：视觉推理比文本慢一个量级，
        // 文本的 3000ms 默认值会让图片判定频繁超时，而超时在拦截模式下
        // 是 fail-close，表现为「正常请求被拒」而不是「审核慢」。
        if (
          field === 'modality' &&
          value === 'image' &&
          next.timeout_ms < 10000
        ) {
          next.timeout_ms = 10000;
        }
        // 换模态时协议也要跟着换：两边的协议集合不相交，留着旧值会在保存时
        // 被后端以「协议不适用于该模态」拒掉，而运营只是改了个下拉框。
        if (field === 'modality') {
          next.dialect = moderationDialectDefault(value);
        }
        // 换协议时把模型名与分段上限带成该协议的默认值。
        //
        // 分段上限尤其要带：众森卫士的部署窗口是 4096，而 Qwen3Guard 那档默认
        // 24000 rune 会直接打穿窗口让 vLLM 返回 400——400 是不冻结的，
        // 于是每个长输入都会在所有节点上各失败一次，然后 fail-open 静默放行。
        // 只在旧值等于上一个协议的默认值时才带，免得覆盖运营手填的数。
        if (field === 'dialect') {
          const prev = currentDialect(e);
          const picked = currentDialect(next);
          if (picked) {
            if (!e.model || e.model === prev?.model) {
              next.model = picked.model;
            }
            if (
              picked.inputLimit &&
              (!e.input_limit || e.input_limit === prev?.inputLimit)
            ) {
              next.input_limit = picked.inputLimit;
            }
          }
        }
        return next;
      }),
    );
    // 改了任何字段，之前那条测试结论就不再代表当前配置，必须清掉——
    // 留着会让人看着一个绿标去保存一份改坏了的配置。
    setTestResults((prev) => ({ ...prev, [idx]: undefined }));
  }

  async function testEndpoint(idx) {
    const ep = endpoints[idx];
    if (!ep.base_url || !ep.model) {
      showWarning(t('请先填写地址与模型名'));
      return;
    }
    setTestResults((prev) => ({ ...prev, [idx]: { loading: true } }));
    try {
      const res = await API.post('/api/moderation/test-endpoint', {
        name: ep.name,
        base_url: ep.base_url,
        model: ep.model,
        api_key: ep.api_key,
        // 必须带上模态：图片节点要用一张真实的图去测，请求形状与文本完全不同。
        // 不传的话后端按文本测，而视觉模型照样能回答纯文本对话——按钮报绿，
        // 但生产真正会走的那条请求形状一次都没验证过。
        modality: ep.modality || 'text',
        // 协议必须带上：测试是在**保存前**点的，后端读不到这次的改动。
        // 不传就按存量协议测，于是「刚把它改成众森卫士、想验一下」测的是旧解析器。
        dialect: ep.dialect || moderationDialectDefault(ep.modality || 'text'),
        timeout_ms: ep.timeout_ms,
      });
      const { success, message, data } = res.data;
      setTestResults((prev) => ({
        ...prev,
        [idx]: success
          ? {
              ok: true,
              latency: data?.latency_ms,
              raw: data?.raw,
              parsedOk: data?.parsed_ok,
            }
          : { ok: false, msg: message },
      }));
    } catch (e) {
      setTestResults((prev) => ({
        ...prev,
        [idx]: { ok: false, msg: t('请求失败') },
      }));
    }
  }

  function onSubmit() {
    // 只提交真正的配置键：filterMode / filterModels 是本地拆出来的显示字段，
    // 提交上去会在 options 表里留下两个没人读的脏键。endpoints 走独立 state，
    // 这里也要排除掉，否则会用未更新的旧值把刚编辑的内容覆盖回去。
    const updateArray = compareObjects(inputs, inputsRow).filter(
      (item) =>
        item.key.startsWith('moderation.') &&
        item.key !== 'moderation.endpoints',
    );
    // 后端 validateModerationEndpoints 会硬拦这几条，这里先做一次即时反馈，
    // 免得点了保存才在 toast 里看到错误、还要自己数是第几个节点。
    const invalid = validateEndpoints(endpoints);
    if (invalid) return showError(invalid);

    // _originalName 是纯本地的比对基准，不能写进配置。
    const nextEndpoints = JSON.stringify(
      endpoints.map(({ _originalName, ...rest }) => rest),
    );
    const endpointsChanged = nextEndpoints !== endpointsRow;
    if (!updateArray.length && !endpointsChanged) {
      return showWarning(t('你似乎并没有修改什么'));
    }
    const requestQueue = updateArray.map((item) =>
      API.put('/api/option/', {
        key: item.key,
        value: String(inputs[item.key]),
      }),
    );
    if (endpointsChanged) {
      requestQueue.push(
        API.put('/api/option/', {
          key: 'moderation.endpoints',
          value: nextEndpoints,
        }),
      );
    }
    setLoading(true);
    Promise.all(requestQueue)
      .then((res) => {
        if (res.includes(undefined)) {
          return showError(t('部分保存失败，请重试'));
        }
        // 后端拒绝走的是 HTTP 200 + {success:false}（common.ApiError），axios 拦截器
        // 只管传输层错误和 401，所以这里必须自己看响应体。不看的话，节点保存被后端
        // 拒掉（最常见的是没配 MODERATION_ENCRYPT_KEY，Encrypt 会整体拒绝）也会显示
        // 「保存成功」，接着 refresh 把卡片悄悄刷回旧值——管理员以为配好了，实际
        // 一个凭证都没存下，拦截模式下就是 401 → 冻结 → 全站 fail-close。
        const failed = res.find((r) => r?.data?.success === false);
        if (failed) {
          return showError(failed.data.message || t('保存失败，请重试'));
        }
        showSuccess(t('保存成功'));
        props.refresh();
      })
      .catch(() => {
        showError(t('保存失败，请重试'));
      })
      .finally(() => {
        setLoading(false);
      });
  }

  useEffect(() => {
    const currentInputs = {};
    for (let key in props.options) {
      if (Object.keys(inputs).includes(key)) {
        currentInputs[key] = props.options[key];
      }
    }
    const filter = parseModelFilter(currentInputs['moderation.model_filter']);
    currentInputs.filterMode = filter.mode;
    currentInputs.filterModels = (filter.models || []).join('\n');
    setInputs(currentInputs);
    setInputsRow(structuredClone(currentInputs));
    refForm.current.setValues(currentInputs);

    // 后端回显时会把每条的 api_key 抹成空（RedactModerationEndpoints），
    // 所以这里拿到的密钥一定是空的；提交时留空表示「保持不变」，由
    // EncryptModerationEndpoints 按 name 取回原密文。
    // 记住加载时的名字：保存时据此判断这一行是否被改名（见 validateEndpoints）。
    const eps = parseEndpoints(props.options['moderation.endpoints']).map(
      (e) => ({
        ...e,
        _originalName: e.name,
      }),
    );
    setEndpoints(eps);
    setEndpointsRow(
      JSON.stringify(eps.map(({ _originalName, ...rest }) => rest)),
    );
    setTestResults({});
  }, [props.options]);

  const mode = inputs['moderation.mode'];

  return (
    <>
      <Spin spinning={loading}>
        <Form
          values={inputs}
          getFormApi={(formAPI) => (refForm.current = formAPI)}
          style={{ marginBottom: 15 }}
        >
          <Form.Section text={t('全局默认与审核节点')}>
            <Banner
              type='info'
              description={t(
                '对用户输入的提示词做审核。命中即在预扣费之前拒绝，不产生扣费；每次判定都会落一条记录，可在「审核管理 → 审核记录」查询。',
              )}
              style={{ marginBottom: 16 }}
            />
            {status?.encrypt_key_misconfigured && (
              <Banner
                type='danger'
                description={t(
                  'MODERATION_ENCRYPT_KEY 格式非法（需 64 位十六进制），被拦内容与待复核内容不会加密留存，事后无法复核原文。',
                )}
                style={{ marginBottom: 16 }}
              />
            )}
            {status &&
              !status.encrypt_key_ready &&
              !status.encrypt_key_misconfigured && (
                <Banner
                  type='warning'
                  description={t(
                    '未配置 MODERATION_ENCRYPT_KEY，审核照常运行，但被拦内容与待复核内容不会留存，事后无法复核原文。',
                  )}
                  style={{ marginBottom: 16 }}
                />
              )}
            {status?.frozen_endpoints &&
              Object.keys(status.frozen_endpoints).length > 0 && (
                <Banner
                  type='danger'
                  description={
                    t('以下审核节点正处于冻结状态：') +
                    Object.keys(status.frozen_endpoints).join('、') +
                    t(
                      '。拦截模式下审核失败会拒绝请求——先确认是节点故障还是密钥失效，别把它当成用户在违规。',
                    )
                  }
                  style={{ marginBottom: 16 }}
                />
              )}
            {status?.fail_open_count > 0 && (
              <Banner
                type='warning'
                description={
                  t('因审核服务不可用而放行的请求数：') +
                  status.fail_open_count +
                  t('。这些请求没有经过审核，不是审核通过。')
                }
                style={{ marginBottom: 16 }}
              />
            )}
            {status?.fail_close_count > 0 && (
              <Banner
                type='warning'
                description={
                  t('因审核未能完成而被拒绝的请求数：') +
                  status.fail_close_count +
                  t('。这是审核服务的问题，不是用户违规。')
                }
                style={{ marginBottom: 16 }}
              />
            )}
            {status?.dropped_logs > 0 && (
              <Banner
                type='warning'
                description={
                  t('审核日志队列已溢出，累计丢弃记录数：') +
                  status.dropped_logs +
                  t('。请调大下方的落库队列长度，否则记录里的空洞无法解释。')
                }
                style={{ marginBottom: 16 }}
              />
            )}
            {/*
              视频审核依赖服务端的 ffmpeg。缺了不会拒绝请求（那会把部署问题变成事故），
              而是跳过视频——所以必须在这里说出来：否则「视频都审过了」和「视频一个都
              没审」在这个页面上长得一模一样，而后者会一直持续到有人来问为什么没拦住。
              只在配了图片节点时提示：没配图片节点时视频本来就不审，说 ffmpeg 是噪音。
            */}
            {status?.ffmpeg_ready === false &&
              endpoints.some((e) => e.modality === 'image' && e.enabled) && (
                <Banner
                  type='warning'
                  description={
                    t(
                      '服务端未安装 ffmpeg，上传的视频不会经过审核（图片审核不受影响）。',
                    ) +
                    (status.video_skipped_count > 0
                      ? t('已跳过视频数：') + status.video_skipped_count
                      : '')
                  }
                  style={{ marginBottom: 16 }}
                />
              )}

            {/*
              语音合成与音乐生成的产物是音频，本期不送视觉判定（送进去只会抽帧失败）。
              这不是降级而是一期范围，所以用 info；但它仍然是**没有审**——
              不写出来的话，「产物都审过了」和「音频一个都没审」在这页上长得一样。
            */}
            {status?.audio_skipped_count > 0 && (
              <Banner
                type='info'
                description={
                  t('音频产物（语音合成 / 音乐生成）不送产物审核，已跳过：') +
                  status.audio_skipped_count +
                  t(' 个。这类内容的审核由输入侧的提示词与歌词承担。')
                }
                style={{ marginBottom: 16 }}
              />
            )}

            <Typography.Title heading={5} style={{ marginTop: 8 }}>
              {t('全局默认')}
            </Typography.Title>
            <Typography.Text
              type='tertiary'
              style={{ display: 'block', marginBottom: 12 }}
            >
              {t(
                '以下模式、模型范围与失败处理适用于所有分组；需要例外的分组在下方「分组覆盖（可选）」里单独设置。',
              )}
            </Typography.Text>
            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Select
                  field={'moderation.mode'}
                  label={t('输入文本运行模式')}
                  extraText={t(
                    '审用户输入的文字（L1）。关闭：不调用文本模型；仅观察：照常判定、记录，但不拒绝；拦截：判定违规即拒绝。关键词层单独由下方开关控制。',
                  )}
                  style={{ width: '100%' }}
                  onChange={handleFieldChange('moderation.mode')}
                >
                  <Form.Select.Option value='off'>
                    {t('关闭')}
                  </Form.Select.Option>
                  <Form.Select.Option value='observe'>
                    {t('仅观察')}
                  </Form.Select.Option>
                  <Form.Select.Option value='blocking'>
                    {t('拦截')}
                  </Form.Select.Option>
                </Form.Select>
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Select
                  field={'moderation.input_media_mode'}
                  label={t('输入图片/视频运行模式')}
                  extraText={t(
                    '只影响用户上传的图片/视频（L2）。留空 = 跟随左侧输入文本模式；可选关闭 / 仅观察 / 拦截。',
                  )}
                  style={{ width: '100%' }}
                  onChange={handleFieldChange('moderation.input_media_mode')}
                >
                  <Form.Select.Option value=''>
                    {t('跟随输入文本模式')}
                  </Form.Select.Option>
                  <Form.Select.Option value='off'>
                    {t('关闭')}
                  </Form.Select.Option>
                  <Form.Select.Option value='observe'>
                    {t('仅观察')}
                  </Form.Select.Option>
                  <Form.Select.Option value='blocking'>
                    {t('拦截')}
                  </Form.Select.Option>
                </Form.Select>
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Select
                  field={'moderation.output_mode'}
                  label={t('产物运行模式（仅 OBS 产物）')}
                  extraText={t(
                    '只审写入我方 OBS 的生成图片/视频；上游 URL、base64 直接交付不审。未启用 OBS 审核的渠道不会把产物写入 OBS；命中后删除 OBS 对象。',
                  )}
                  style={{ width: '100%' }}
                  onChange={handleFieldChange('moderation.output_mode')}
                >
                  <Form.Select.Option value='off'>
                    {t('关闭')}
                  </Form.Select.Option>
                  <Form.Select.Option value='observe'>
                    {t('仅观察')}
                  </Form.Select.Option>
                  <Form.Select.Option value='blocking'>
                    {t('拦截')}
                  </Form.Select.Option>
                </Form.Select>
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Switch
                  field={'moderation.keyword_enabled'}
                  label={t('启用关键词层（L0）')}
                  extraText={t(
                    '还需上方「屏蔽词过滤设置」的两个开关同时开启，任一关闭即不生效。',
                  )}
                  size='default'
                  checkedText='｜'
                  uncheckedText='〇'
                  onChange={handleFieldChange('moderation.keyword_enabled')}
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Select
                  field={'moderation.keyword_mode'}
                  label={t('关键词层全局模式')}
                  extraText={t(
                    '留空 = 兼容旧规则（输入文本为仅观察时关键词只记录，否则拦截）；显式设置后可独立控制 L0。仍需上方 L0 开关与旧敏感词总闸同时开启。',
                  )}
                  style={{ width: '100%' }}
                  onChange={handleFieldChange('moderation.keyword_mode')}
                >
                  <Form.Select.Option value=''>
                    {t('兼容旧规则')}
                  </Form.Select.Option>
                  <Form.Select.Option value='off'>
                    {t('关闭关键词层')}
                  </Form.Select.Option>
                  <Form.Select.Option value='observe'>
                    {t('仅观察')}
                  </Form.Select.Option>
                  <Form.Select.Option value='blocking'>
                    {t('拦截')}
                  </Form.Select.Option>
                </Form.Select>
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Switch
                  field={'moderation.fail_open'}
                  label={t('审核服务不可用时放行')}
                  extraText={t(
                    '开启：审核节点故障时按放行处理（记录仍标记为未审核）；关闭：没有非 OBS 回退路径的请求才会失败。产物侧另有边界：审核异常时会删除 OBS 对象；若上游原始响应有 URL / base64，仍会退回这份未经审核的结果并照常交付，不因关闭此开关而被拒绝。',
                  )}
                  size='default'
                  checkedText='｜'
                  uncheckedText='〇'
                  onChange={handleFieldChange('moderation.fail_open')}
                />
              </Col>
            </Row>

            {['observe', 'blocking'].includes(
              inputs['moderation.output_mode'],
            ) &&
              !endpoints.some((e) => e.modality === 'image' && e.enabled) && (
                <Banner
                  type='danger'
                  description={t(
                    '产物审核已开启，但没有启用中的「图片 / 视频」审核节点——产物一个都不会被审。请在下方添加一个模态为「图片 / 视频」的节点。',
                  )}
                  style={{ marginBottom: 16 }}
                />
              )}
            {/* 产物审核现在按「对象是否进入我方 OBS」判定，不再按渠道和交付 URL
                两种维度宣称覆盖。这里必须说明边界：非 OBS 的 URL/base64 直接交付。 */}
            {['observe', 'blocking'].includes(
              inputs['moderation.output_mode'],
            ) && (
              <Banner
                type='info'
                description={
                  <div style={{ lineHeight: 1.8 }}>
                    <div style={{ fontWeight: 600, marginBottom: 4 }}>
                      {t('OBS 产物审核的边界')}
                    </div>
                    <div>
                      {t('会审')}：
                      {t(
                        '任何写入我方 OBS 的生成图片 / 视频（异步任务、同步生图、Gemini 内联图的任务日志副本，只要对象进了 OBS）',
                      )}
                    </div>
                    <div>
                      {t('不审')}：
                      {t(
                        '透传的上游 URL、base64 / data: 直出，以及 OBS 落盘失败后的降级交付——这些内容不经过我方 OBS，直接交付',
                      )}
                      {'；'}
                      {t('文本输出（流式已发出的内容收不回）')}
                    </div>
                    <div style={{ marginTop: 6 }}>
                      {t(
                        '关闭产物审核时不会再把图片/视频写进 OBS（只能走上游 URL/base64 或失败）；仅观察会保留 OBS 对象，因此不能当作 OBS 隔离。',
                      )}
                    </div>
                    <div style={{ marginTop: 6 }}>
                      {t(
                        '图片判定只覆盖「色情 / 违法有害 / 暴力」三类；涉政类图片检测不了——这是视觉模型的能力边界，不是配置问题。',
                      )}
                    </div>
                  </div>
                }
                style={{ marginBottom: 16 }}
              />
            )}
            {inputs['moderation.fail_open'] && mode === 'blocking' && (
              <Banner
                type='warning'
                description={t(
                  '已开启「服务不可用时放行」：审核节点故障时按放行处理；产物审核异常时会删掉 OBS 对象，若有上游 URL / base64 还会退回未经审核的原样结果。文本侧仍有关键词层兜底，但图片/视频侧没有兜底（关键词扫不了图）。放行次数可在上方运行态查看。',
                )}
                style={{ marginBottom: 16 }}
              />
            )}
            {!inputs['moderation.fail_open'] && mode === 'blocking' && (
              <Banner
                type='danger'
                description={t(
                  '已关闭「服务不可用时放行」：无法完成审核且没有非 OBS 回退路径的请求会被拒绝（503 / 任务失败退款）。但产物只要能退回上游 URL 或 base64，仍会删掉 OBS 对象后原样交付（未经审核）——这不受本开关阻止。计划内维护前请先停用下方的审核节点，而不是依赖这个开关。',
                )}
                style={{ marginBottom: 16 }}
              />
            )}

            {mode === 'observe' && (
              <Banner
                type='warning'
                description={t(
                  '仅观察模式下关键词命中也只记录、不拦截，且只留 160 字符预览而非完整原文。它用来量误杀率，不是「软拦截」。',
                )}
                style={{ marginBottom: 16 }}
              />
            )}

            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Select
                  field={'filterMode'}
                  label={t('生效模型范围')}
                  extraText={t(
                    '范围外的模型退回「只跑关键词」，不是完全不审。',
                  )}
                  style={{ width: '100%' }}
                  onChange={(v) => handleFilterChange(v, null)}
                >
                  <Form.Select.Option value='all'>
                    {t('全部模型')}
                  </Form.Select.Option>
                  <Form.Select.Option value='include'>
                    {t('仅以下模型')}
                  </Form.Select.Option>
                  <Form.Select.Option value='exclude'>
                    {t('排除以下模型')}
                  </Form.Select.Option>
                </Form.Select>
              </Col>
              {inputs.filterMode !== 'all' && (
                <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                  <Form.TextArea
                    field={'filterModels'}
                    label={t('模型列表')}
                    extraText={t(
                      '一行一个，只支持结尾 * 通配（如 text-embedding-*）；不支持正则——正则写错不报错，只会静默漏审。',
                    )}
                    style={{ fontFamily: 'JetBrains Mono, Consolas' }}
                    autosize={{ minRows: 3, maxRows: 8 }}
                    onChange={(v) => handleFilterChange(null, v)}
                  />
                </Col>
              )}
            </Row>

            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  field={'moderation.log_pass_sample_rate'}
                  label={t('放行记录抽样率')}
                  extraText={t(
                    '0~1。拦截、异常、待复核记录恒全量落库；关闭模式下不写放行记录。',
                  )}
                  min={0}
                  max={1}
                  step={0.01}
                  style={{ width: '100%' }}
                  onChange={handleFieldChange(
                    'moderation.log_pass_sample_rate',
                  )}
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  field={'moderation.log_queue_size'}
                  label={t('落库队列长度')}
                  extraText={t(
                    '异步落库，队列满时丢日志而不是阻塞请求。重启后生效。',
                  )}
                  min={1}
                  style={{ width: '100%' }}
                  onChange={handleFieldChange('moderation.log_queue_size')}
                />
              </Col>
            </Row>

            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  field={'moderation.retention_block_days'}
                  label={t('拦截判定保留天数')}
                  extraText={t(
                    '清理是物理删除，没有第二份可恢复，只宜调大不宜调小。',
                  )}
                  min={1}
                  style={{ width: '100%' }}
                  onChange={handleFieldChange(
                    'moderation.retention_block_days',
                  )}
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  field={'moderation.retention_pass_days'}
                  label={t('放行记录保留天数')}
                  extraText={t('放行记录不含内容，只有 hash 与元数据。')}
                  min={1}
                  style={{ width: '100%' }}
                  onChange={handleFieldChange('moderation.retention_pass_days')}
                />
              </Col>
            </Row>

            {/* ── 审核节点（L1 文本 / L2 图片·视频） ───────────────── */}
            <Typography.Title heading={5} style={{ marginTop: 24 }}>
              {t('审核节点')}
            </Typography.Title>
            <Typography.Text
              type='tertiary'
              style={{ display: 'block', marginBottom: 12 }}
            >
              {t(
                '远程分类器节点，按「模态」分成两层：文本节点是 L1，图片 / 视频节点是 L2，各自独立轮换、互不兜底。运行模式为「关闭」时不会调用。文本节点留空则只跑关键词层；图片节点留空则图片与视频完全不审（关键词层扫不了图）。失败按 HTTP 状态分级冻结。',
              )}
            </Typography.Text>

            {endpoints.length === 0 && (
              <Typography.Text
                type='tertiary'
                style={{ display: 'block', marginBottom: 12 }}
              >
                {t('尚未配置审核节点')}
              </Typography.Text>
            )}

            {endpoints.map((ep, idx) => {
              const r = testResults[idx];
              return (
                <Card
                  key={idx}
                  style={{ marginBottom: 12 }}
                  bodyStyle={{ padding: 16 }}
                >
                  <Row gutter={12}>
                    <Col xs={24} sm={12} md={6}>
                      <div style={{ marginBottom: 4 }}>{t('节点名称')}</div>
                      <Input
                        value={ep.name}
                        placeholder='guard-1'
                        onChange={(v) => updateEndpoint(idx, 'name', v)}
                      />
                    </Col>
                    <Col xs={24} sm={12} md={10}>
                      <div style={{ marginBottom: 4 }}>{t('地址')}</div>
                      <Input
                        value={ep.base_url}
                        placeholder='http://10.0.0.238'
                        onChange={(v) => updateEndpoint(idx, 'base_url', v)}
                      />
                    </Col>
                    <Col xs={24} sm={12} md={5}>
                      <div style={{ marginBottom: 4 }}>{t('模型名称')}</div>
                      <Input
                        value={ep.model}
                        placeholder={currentDialect(ep)?.model || 'qwen3guard'}
                        onChange={(v) => updateEndpoint(idx, 'model', v)}
                      />
                    </Col>
                    {/*
                      模态决定这个节点审什么，也决定判定请求长什么样。
                      没有这个选择器时 ImageEndpoints() 恒为空，整条图片/视频审核链
                      从界面上就无法启用——只能手改 options 表里的 JSON。
                    */}
                    <Col xs={24} sm={12} md={3}>
                      <div style={{ marginBottom: 4 }}>{t('模态')}</div>
                      <Select
                        value={ep.modality || 'text'}
                        style={{ width: '100%' }}
                        onChange={(v) => updateEndpoint(idx, 'modality', v)}
                      >
                        <Select.Option value='text'>{t('文本')}</Select.Option>
                        <Select.Option value='image'>
                          {t('图片 / 视频')}
                        </Select.Option>
                      </Select>
                    </Col>
                  </Row>

                  {/*
                    判定协议决定输出怎么解析。**它和「模型名称」不是一回事**：
                    模型名是给上游的（要和 GPUStack 里注册的名字逐字一致），
                    协议是由权重决定的解析方式。选错的表现不是报错，是每次判定
                    都变成 ActionError，而「审核失败时放行」默认开着——
                    于是审核看起来在跑，实际一条都没审。
                  */}
                  <Row gutter={12} style={{ marginTop: 12 }}>
                    <Col xs={24} sm={12} md={8}>
                      <div style={{ marginBottom: 4 }}>{t('判定协议')}</div>
                      <Select
                        value={
                          ep.dialect ||
                          moderationDialectDefault(ep.modality || 'text')
                        }
                        style={{ width: '100%' }}
                        onChange={(v) => updateEndpoint(idx, 'dialect', v)}
                      >
                        {moderationDialectsFor(ep.modality || 'text').map(
                          (d) => (
                            <Select.Option key={d.value} value={d.value}>
                              {t(d.label)}
                            </Select.Option>
                          ),
                        )}
                      </Select>
                    </Col>
                    <Col xs={24} sm={12} md={16}>
                      <div style={{ marginBottom: 4 }}>&nbsp;</div>
                      <Typography.Text type='tertiary' size='small'>
                        {t(currentDialect(ep)?.desc || '')}
                      </Typography.Text>
                      {/*
                        严格度对二分判定的协议无效。不标出来的话，运营把策略调成
                        「严格」会以为收紧了，而那个旋钮对这个协议毫无影响——
                        松紧只能靠类别处置表调。
                      */}
                      {!moderationStrictnessApplies(
                        ep.dialect ||
                          moderationDialectDefault(ep.modality || 'text'),
                      ) && (
                        <div style={{ marginTop: 4 }}>
                          <Typography.Text type='warning' size='small'>
                            {t(
                              '该协议为二分判定，策略里的「严格度」对它无效；松紧请用类别处置表调',
                            )}
                          </Typography.Text>
                        </div>
                      )}
                    </Col>
                  </Row>

                  <Row gutter={12} style={{ marginTop: 12 }}>
                    <Col xs={24} sm={12} md={8}>
                      <div style={{ marginBottom: 4 }}>{t('API Key')}</div>
                      <Input
                        mode='password'
                        value={ep.api_key}
                        placeholder={t('留空表示不修改已保存的密钥')}
                        onChange={(v) => updateEndpoint(idx, 'api_key', v)}
                      />
                    </Col>
                    <Col xs={12} sm={6} md={4}>
                      <div style={{ marginBottom: 4 }}>{t('超时（毫秒）')}</div>
                      <InputNumber
                        value={ep.timeout_ms}
                        min={100}
                        style={{ width: '100%' }}
                        onChange={(v) => updateEndpoint(idx, 'timeout_ms', v)}
                      />
                    </Col>
                    <Col xs={12} sm={6} md={4}>
                      {/*
                        分段上限只对文本节点有意义（超长输入按它切段）。图片节点
                        没有「分段」这回事，留着一个改了也不起作用的输入框，
                        只会让人以为调它能影响图片审核。
                      */}
                      {ep.modality === 'image' ? (
                        <>
                          <div style={{ marginBottom: 4 }}>{t('分段上限')}</div>
                          <Input disabled value={t('图片节点不适用')} />
                        </>
                      ) : (
                        <>
                          <div style={{ marginBottom: 4 }}>{t('分段上限')}</div>
                          <InputNumber
                            value={ep.input_limit}
                            min={128}
                            style={{ width: '100%' }}
                            onChange={(v) =>
                              updateEndpoint(idx, 'input_limit', v)
                            }
                          />
                        </>
                      )}
                    </Col>
                    <Col xs={12} sm={6} md={3}>
                      <div style={{ marginBottom: 4 }}>{t('启用')}</div>
                      <Switch
                        checked={ep.enabled}
                        onChange={(v) => updateEndpoint(idx, 'enabled', v)}
                      />
                    </Col>
                    <Col xs={12} sm={6} md={5}>
                      <div style={{ marginBottom: 4 }}>&nbsp;</div>
                      <Space>
                        <Button
                          size='small'
                          loading={r?.loading}
                          onClick={() => testEndpoint(idx)}
                        >
                          {t('测试连接')}
                        </Button>
                        <Button
                          size='small'
                          type='danger'
                          onClick={() => {
                            setEndpoints((prev) =>
                              prev.filter((_, i) => i !== idx),
                            );
                            setTestResults({});
                          }}
                        >
                          {t('删除')}
                        </Button>
                      </Space>
                    </Col>
                  </Row>

                  {r && !r.loading && (
                    <div style={{ marginTop: 12 }}>
                      {r.ok ? (
                        <Space>
                          {/* parsed_ok 才是真通：返回 200 但输出不是 Safety/Categories，
                              说明部署的不是 guard 模型，审核链路会把每次判定都当异常，
                              拦截模式下就是全站拒绝。 */}
                          <Tag color={r.parsedOk ? 'green' : 'orange'}>
                            {r.parsedOk ? t('连接正常') : t('能连通但输出异常')}
                          </Tag>
                          <Typography.Text type='tertiary'>
                            {r.latency}ms · {r.raw}
                          </Typography.Text>
                        </Space>
                      ) : (
                        <Space>
                          <Tag color='red'>{t('连接失败')}</Tag>
                          <Typography.Text type='danger'>
                            {r.msg}
                          </Typography.Text>
                        </Space>
                      )}
                    </div>
                  )}
                </Card>
              );
            })}

            <Row style={{ marginBottom: 16 }}>
              <Button
                size='default'
                onClick={() => setEndpoints((prev) => [...prev, newEndpoint()])}
              >
                {t('添加审核节点')}
              </Button>
            </Row>

            <Row>
              <Button size='default' type='primary' onClick={onSubmit}>
                {t('保存内容审核设置')}
              </Button>
            </Row>
          </Form.Section>
        </Form>
      </Spin>
    </>
  );
}
