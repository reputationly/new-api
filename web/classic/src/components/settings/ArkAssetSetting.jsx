import React, { useEffect, useMemo, useState } from 'react';
import {
  Button,
  Card,
  Col,
  InputNumber,
  Row,
  Select,
  Spin,
  Switch,
  Table,
  Tag,
  TextArea,
  Tooltip,
  Typography,
  Input,
  Space,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import {
  API,
  showError,
  showSuccess,
  showWarning,
  toBoolean,
} from '../../helpers';

const { Text, Paragraph } = Typography;

const PREFIX = 'ark_asset_library.';

const TIER_PRESETS = {
  entry: {
    platform_max_assets: 50,
    platform_max_groups: 50,
    platform_create_qpm: 3,
  },
  advanced: {
    platform_max_assets: 1000000,
    platform_max_groups: 1000000,
    platform_create_qpm: 120,
  },
  premium: {
    platform_max_assets: 5000000,
    platform_max_groups: 5000000,
    platform_create_qpm: 300,
  },
};

const DEFAULT_INPUTS = {
  enabled: false,
  hosting_channel_id: '0',
  tier: 'advanced',
  platform_max_assets: '1000000',
  platform_max_groups: '1000000',
  platform_create_qpm: '120',
  warn_percent: '80',
  auto_reserve_percent: '5',
  qpm_reserve_percent: '20',
  require_certification: true,
  auto_ingest_require_certification: false,
  liveness_enabled: true,
  default_quota:
    '{"max_groups":20,"max_assets":200,"create_per_minute":10,"liveness_per_day":5}',
  group_quotas: '{}',
  create_asset_price: '0',
  liveness_price: '0',
  auto_asset_retention_days: '7',
  whitelist: '[]',
  liveness_callback_url: '',
  max_credentials_per_user: '5',
  smart_ingest_enabled: false,
  face_detect_model: '',
  face_detect_token_id: '0',
  face_detect_timeout_seconds: '15',
  face_detect_concurrency: '4',
  face_detect_cache_days: '30',
  privacy_retry_enabled: true,
};

// 系统设置 · 素材库页签。读写走 /api/option（前缀 ark_asset_library.），map/slice 为 JSON 串。
const ArkAssetSetting = () => {
  const { t } = useTranslation();
  const [inputs, setInputs] = useState({ ...DEFAULT_INPUTS });
  const [inputsRow, setInputsRow] = useState({ ...DEFAULT_INPUTS });
  const [loading, setLoading] = useState(false);
  const [candidates, setCandidates] = useState([]);
  const [verifyResult, setVerifyResult] = useState(null);
  const [verifying, setVerifying] = useState(false);
  const [usage, setUsage] = useState(null);
  const [groupOptions, setGroupOptions] = useState([]);
  const [modelOptions, setModelOptions] = useState([]);
  const [tokenOptions, setTokenOptions] = useState([]);
  const [faceTestUrl, setFaceTestUrl] = useState('');
  const [faceTestResult, setFaceTestResult] = useState(null);
  const [faceTesting, setFaceTesting] = useState(false);

  const getOptions = async () => {
    const res = await API.get('/api/option/');
    if (!res.data.success) {
      showError(res.data.message);
      return;
    }
    const next = {};
    res.data.data.forEach((item) => {
      if (!item.key.startsWith(PREFIX)) return;
      const k = item.key.slice(PREFIX.length);
      if (!(k in DEFAULT_INPUTS)) return;
      if (typeof DEFAULT_INPUTS[k] === 'boolean') {
        next[k] = toBoolean(item.value);
      } else {
        next[k] = item.value;
      }
    });
    const merged = { ...DEFAULT_INPUTS, ...next };
    setInputs(merged);
    setInputsRow(merged);
  };

  const loadCandidates = async () => {
    const res = await API.get('/api/ark-asset/admin/hosting-candidates');
    if (res.data.success)
      setCandidates(res.data.data?.items || res.data.data || []);
  };

  const loadUsage = async () => {
    const res = await API.get('/api/ark-asset/admin/usage');
    if (res.data.success) setUsage(res.data.data);
  };

  const loadGroups = async () => {
    const res = await API.get('/api/group/');
    if (res.data.success) {
      const items = Array.isArray(res.data.data)
        ? res.data.data
        : res.data.data?.items || [];
      setGroupOptions(
        items.map((g) => ({ label: g.name || g, value: g.name || g })),
      );
    }
  };

  const loadModels = async () => {
    const res = await API.get('/api/channel/models_enabled');
    if (res.data.success) {
      const items = Array.isArray(res.data.data) ? res.data.data : [];
      setModelOptions(items.map((m) => ({ label: m, value: m })));
    }
  };

  const loadTokens = async () => {
    const res = await API.get('/api/token/?p=1&size=100');
    if (res.data.success) {
      const items = res.data.data?.items || res.data.data || [];
      setTokenOptions(
        (Array.isArray(items) ? items : []).map((tk) => ({
          label:
            (tk.name || '#' + tk.id) +
            '（sk-' +
            String(tk.key || '').slice(0, 3) +
            '****）',
          value: String(tk.id),
        })),
      );
    }
  };

  useEffect(() => {
    setLoading(true);
    Promise.all([
      getOptions(),
      loadCandidates(),
      loadUsage(),
      loadGroups(),
      loadModels(),
      loadTokens(),
    ]).finally(() => setLoading(false));
  }, []);

  const put = async (key, value) => {
    const res = await API.put('/api/option/', {
      key: PREFIX + key,
      value: String(value),
    });
    return res?.data?.success;
  };

  const set = (key) => (value) =>
    setInputs((prev) => ({ ...prev, [key]: value }));

  const dirtyKeys = useMemo(
    () =>
      Object.keys(DEFAULT_INPUTS).filter(
        (k) => String(inputs[k]) !== String(inputsRow[k]),
      ),
    [inputs, inputsRow],
  );

  const onSubmit = async () => {
    if (!dirtyKeys.length) {
      showWarning(t('你似乎并没有修改什么'));
      return;
    }
    setLoading(true);
    let ok = true;
    try {
      for (const key of dirtyKeys) {
        const success = await put(key, inputs[key]);
        if (!success) {
          ok = false;
          break;
        }
      }
      if (ok) {
        showSuccess(t('保存成功'));
        await getOptions();
      } else {
        showError(t('保存失败，请重试'));
      }
    } catch {
      showError(t('保存失败，请重试'));
    } finally {
      setLoading(false);
    }
  };

  const applyTier = (tier) => {
    if (tier === 'custom') {
      setInputs((p) => ({ ...p, tier }));
      return;
    }
    const preset = TIER_PRESETS[tier];
    setInputs((p) => ({
      ...p,
      tier,
      platform_max_assets: String(preset.platform_max_assets),
      platform_max_groups: String(preset.platform_max_groups),
      platform_create_qpm: String(preset.platform_create_qpm),
    }));
  };

  const doVerify = async () => {
    const cid = Number(inputs.hosting_channel_id);
    if (!cid) {
      showWarning(t('请先选择托管渠道'));
      return;
    }
    setVerifying(true);
    setVerifyResult(null);
    const res = await API.post('/api/ark-asset/admin/verify', {
      channel_id: cid,
    });
    setVerifying(false);
    if (res.data.success) {
      setVerifyResult(res.data.data);
    } else {
      showError(res.data.message);
    }
  };

  const doFaceTest = async () => {
    if (!faceTestUrl.trim()) {
      showWarning(t('请输入图片 URL'));
      return;
    }
    setFaceTesting(true);
    setFaceTestResult(null);
    const res = await API.post('/api/ark-asset/admin/face-detect-test', {
      url: faceTestUrl.trim(),
    });
    setFaceTesting(false);
    if (res.data.success) {
      setFaceTestResult(res.data.data);
    } else {
      showError(res.data.message);
    }
  };

  const doReconcile = async () => {
    const res = await API.post('/api/ark-asset/admin/reconcile');
    if (res.data.success) {
      setUsage(res.data.data);
      showSuccess(t('已对账'));
    } else {
      showError(res.data.message);
    }
  };

  const defaultQuota = useMemo(() => {
    try {
      return JSON.parse(inputs.default_quota || '{}');
    } catch {
      return {};
    }
  }, [inputs.default_quota]);

  const groupQuotas = useMemo(() => {
    try {
      return JSON.parse(inputs.group_quotas || '{}');
    } catch {
      return {};
    }
  }, [inputs.group_quotas]);

  const setDefaultQuotaField = (field, value) => {
    setInputs((p) => ({
      ...p,
      default_quota: JSON.stringify({
        ...defaultQuota,
        [field]: Number(value) || 0,
      }),
    }));
  };

  const setGroupQuota = (group, field, value) => {
    const next = { ...groupQuotas };
    const row = { ...(next[group] || {}) };
    row[field] = Number(value) || 0;
    next[group] = row;
    setInputs((p) => ({ ...p, group_quotas: JSON.stringify(next) }));
  };

  const addGroupQuotaRow = (group) => {
    if (!group || groupQuotas[group]) return;
    setInputs((p) => ({
      ...p,
      group_quotas: JSON.stringify({
        ...groupQuotas,
        [group]: {
          max_groups: 0,
          max_assets: 0,
          create_per_minute: 0,
          liveness_per_day: 0,
        },
      }),
    }));
  };

  const removeGroupQuotaRow = (group) => {
    const next = { ...groupQuotas };
    delete next[group];
    setInputs((p) => ({ ...p, group_quotas: JSON.stringify(next) }));
  };

  const whitelistText = useMemo(() => {
    try {
      const arr = JSON.parse(inputs.whitelist || '[]');
      return Array.isArray(arr) ? arr.join('\n') : '';
    } catch {
      return '';
    }
  }, [inputs.whitelist]);

  const setWhitelistText = (text) => {
    const arr = text
      .split('\n')
      .map((s) => s.trim())
      .filter(Boolean);
    setInputs((p) => ({ ...p, whitelist: JSON.stringify(arr) }));
  };

  const selectedChannel = candidates.find(
    (ch) => ch.id === Number(inputs.hosting_channel_id),
  );

  const numInput = (key, label, extra) => (
    <Col span={8} key={key}>
      <div style={{ marginBottom: 12 }}>
        <Text strong size='small'>
          {label}
        </Text>
        <InputNumber
          style={{ width: '100%', marginTop: 4 }}
          value={Number(inputs[key])}
          onChange={(v) => set(key)(String(v ?? 0))}
          {...extra}
        />
      </div>
    </Col>
  );

  return (
    <Spin spinning={loading}>
      {/* 总开关与托管渠道 */}
      <Card style={{ marginTop: 10 }}>
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 12,
            marginBottom: 16,
          }}
        >
          <Text strong>{t('素材库总开关')}</Text>
          <Switch
            checked={inputs.enabled}
            onChange={(v) => set('enabled')(v)}
          />
        </div>
        <div style={{ marginBottom: 8 }}>
          <Text strong>{t('托管渠道')}</Text>
          <Paragraph type='tertiary' size='small'>
            {t(
              '托管渠道的 API Key / 素材库凭据 / 项目名须属于同一账号；承接 asset:// 的生成渠道须与素材库使用同一鉴权身份（Bearer 渠道同一把 API Key，签名渠道同一 AK 与项目名）。',
            )}
          </Paragraph>
          <Space wrap>
            <Select
              style={{ width: 360 }}
              value={Number(inputs.hosting_channel_id) || undefined}
              onChange={(v) => set('hosting_channel_id')(String(v || 0))}
              placeholder={t('选择满足条件的渠道')}
              optionList={candidates.map((ch) => ({
                label: `#${ch.id} ${ch.name}（${ch.key_masked || ''}）`,
                value: ch.id,
              }))}
              showClear
            />
            <Button
              onClick={doVerify}
              loading={verifying}
              disabled={!Number(inputs.hosting_channel_id)}
            >
              {t('校验')}
            </Button>
            {selectedChannel && (
              <a
                href={`/console/channel?edit=${selectedChannel.id}`}
                target='_blank'
                rel='noreferrer'
              >
                {t('编辑该渠道')}
              </a>
            )}
          </Space>
          {selectedChannel && (
            <div style={{ marginTop: 8 }}>
              <Text size='small' type='tertiary'>
                {t('鉴权')}:{' '}
                {selectedChannel.auth_mode === 'bearer'
                  ? t('渠道 API Key（Bearer）')
                  : t('AK/SK 签名')}{' '}
                · AK: {selectedChannel.access_key || '-'} · {t('项目名')}:{' '}
                {selectedChannel.project_name || 'default'} · {t('地址')}:{' '}
                {selectedChannel.endpoint || '-'} · {t('协议')}:{' '}
                {selectedChannel.protocol || '-'}
              </Text>
            </div>
          )}
          {verifyResult && (
            <div style={{ marginTop: 8 }}>
              {verifyResult.ok ? (
                <Tag color='green'>
                  {t('连通正常')} — {t('虚拟人像组')}:{' '}
                  {verifyResult.aigc_groups}，{t('真人组')}:{' '}
                  {verifyResult.liveness_groups}，{t('素材')}:{' '}
                  {verifyResult.assets}
                </Tag>
              ) : (
                <Tag color='red'>
                  {t('校验失败')}: {verifyResult.error}
                </Tag>
              )}
            </div>
          )}
        </div>
      </Card>

      {/* 平台容量档位 */}
      <Card style={{ marginTop: 10 }}>
        <div style={{ marginBottom: 12 }}>
          <Text strong>{t('平台容量档位')}</Text>
          <Select
            style={{ width: 200, marginLeft: 12 }}
            value={inputs.tier}
            onChange={applyTier}
            optionList={[
              { label: t('入门版 Entry (50/50/3)'), value: 'entry' },
              { label: t('高级版 (100万/100万/120)'), value: 'advanced' },
              {
                label: t('高级 Premium 版 (500万/500万/300)'),
                value: 'premium',
              },
              { label: t('自定义'), value: 'custom' },
            ]}
          />
        </div>
        <Row gutter={16}>
          {numInput('platform_max_assets', t('平台素材上限（0 = 不限）'))}
          {numInput('platform_max_groups', t('平台素材组上限（0 = 不限）'))}
          {numInput('platform_create_qpm', t('平台每分钟入库上限'))}
          {numInput('warn_percent', t('容量预警百分比'), { min: 1, max: 100 })}
          {numInput('auto_reserve_percent', t('自动入库预留百分比'), {
            min: 0,
            max: 100,
          })}
          {numInput('qpm_reserve_percent', t('QPM 预留百分比'), {
            min: 0,
            max: 100,
          })}
        </Row>
        {usage && (
          <div
            style={{
              marginTop: 8,
              padding: 12,
              background: 'var(--semi-color-fill-0)',
              borderRadius: 8,
            }}
          >
            <Space wrap>
              <Text strong>{t('平台用量')}</Text>
              <Text size='small'>
                {t('素材')}: {usage.platform_assets}/{usage.max_assets} ·{' '}
                {t('素材组')}: {usage.platform_groups}/{usage.max_groups} · QPM:{' '}
                {usage.qpm} · {t('今日入库')}: {usage.today_creates}
              </Text>
              {usage.last_reconcile_error ? (
                <Tag color='red' size='small'>
                  {t('对账失败')}: {usage.last_reconcile_error}
                </Tag>
              ) : (
                <Text size='small' type='tertiary'>
                  {t('上次对账')}:{' '}
                  {usage.last_reconcile_at
                    ? new Date(usage.last_reconcile_at * 1000).toLocaleString()
                    : '-'}
                </Text>
              )}
              <Button size='small' onClick={doReconcile}>
                {t('立即对账')}
              </Button>
            </Space>
          </div>
        )}
      </Card>

      {/* 智能入库（先识别人脸） */}
      <Card style={{ marginTop: 10 }}>
        <Text strong>{t('智能入库（先识别人脸）')}</Text>
        <Paragraph type='tertiary' size='small'>
          {t(
            '开启后，自动入库前先用识别模型判断参考图里有没有真实人脸：无人脸的图片直接透传给上游（不入库），有人脸或识别失败的才入库。识别结果按图片内容缓存。识别调用费用记在平台内部令牌所属账号。仅作用于 Seedance 视频，生图（Seedream）不支持素材库。',
          )}
        </Paragraph>
        <Row gutter={16} style={{ marginBottom: 12 }}>
          <Col span={8}>
            <Space>
              <Text strong>{t('启用智能入库')}</Text>
              <Switch
                checked={inputs.smart_ingest_enabled}
                onChange={(v) => set('smart_ingest_enabled')(v)}
              />
            </Space>
          </Col>
          <Col span={8}>
            <Space>
              <Text strong>{t('漏判自动入库重试')}</Text>
              <Switch
                checked={inputs.privacy_retry_enabled}
                onChange={(v) => set('privacy_retry_enabled')(v)}
              />
              <Text type='tertiary' size='small'>
                {t('上游人脸拦截时补入库并重发一次')}
              </Text>
            </Space>
          </Col>
        </Row>
        <Row gutter={16} style={{ marginBottom: 12 }}>
          <Col span={8}>
            <Text size='small'>{t('识别模型')}</Text>
            <Select
              style={{ width: '100%' }}
              filter
              showClear
              placeholder={t('选择平台模型')}
              optionList={modelOptions}
              value={inputs.face_detect_model || undefined}
              onChange={(v) => set('face_detect_model')(v || '')}
            />
          </Col>
          <Col span={8}>
            <Text size='small'>{t('平台内部令牌')}</Text>
            <Select
              style={{ width: '100%' }}
              filter
              showClear
              placeholder={t('识别费用记在该令牌所属账号')}
              optionList={tokenOptions}
              value={
                Number(inputs.face_detect_token_id)
                  ? String(inputs.face_detect_token_id)
                  : undefined
              }
              onChange={(v) => set('face_detect_token_id')(String(v || 0))}
            />
          </Col>
        </Row>
        <Row gutter={16} style={{ marginBottom: 12 }}>
          <Col span={5}>
            <Text size='small'>{t('整体超时（秒）')}</Text>
            <InputNumber
              style={{ width: '100%' }}
              min={1}
              value={Number(inputs.face_detect_timeout_seconds)}
              onChange={(v) => set('face_detect_timeout_seconds')(String(v))}
            />
          </Col>
          <Col span={5}>
            <Text size='small'>{t('单请求并发上限')}</Text>
            <InputNumber
              style={{ width: '100%' }}
              min={1}
              value={Number(inputs.face_detect_concurrency)}
              onChange={(v) => set('face_detect_concurrency')(String(v))}
            />
          </Col>
          <Col span={5}>
            <Text size='small'>{t('缓存天数')}</Text>
            <InputNumber
              style={{ width: '100%' }}
              min={1}
              value={Number(inputs.face_detect_cache_days)}
              onChange={(v) => set('face_detect_cache_days')(String(v))}
            />
          </Col>
        </Row>
        <Space align='end' style={{ marginTop: 4 }}>
          <div>
            <Text size='small'>{t('测试识别（图片 URL）')}</Text>
            <Input
              style={{ width: 420 }}
              placeholder='https://example.com/test.jpg'
              value={faceTestUrl}
              onChange={(v) => setFaceTestUrl(v)}
            />
          </div>
          <Button type='secondary' loading={faceTesting} onClick={doFaceTest}>
            {t('测试识别')}
          </Button>
        </Space>
        {faceTestResult && (
          <div
            style={{
              marginTop: 8,
              padding: 8,
              background: 'var(--semi-color-fill-0)',
              borderRadius: 4,
            }}
          >
            <Space wrap>
              {'real_face' in faceTestResult && (
                <Tag color={faceTestResult.real_face ? 'red' : 'green'}>
                  {faceTestResult.real_face ? t('有真实人脸') : t('无真实人脸')}
                </Tag>
              )}
              <Text size='small'>
                {t('耗时')}{' '}
                {Number(faceTestResult.elapsed_seconds || 0).toFixed(2)}s
              </Text>
              {faceTestResult.cache_hit && <Tag>{t('命中缓存')}</Tag>}
              {faceTestResult.error && (
                <Text type='danger' size='small'>
                  {t('识别失败') + ': ' + faceTestResult.error}
                </Text>
              )}
            </Space>
            {faceTestResult.raw_output && (
              <Paragraph
                size='small'
                type='tertiary'
                style={{ marginTop: 4, wordBreak: 'break-all' }}
              >
                {t('模型原始输出') + ': ' + faceTestResult.raw_output}
              </Paragraph>
            )}
          </div>
        )}
      </Card>

      {/* 认证门槛与配额 */}
      <Card style={{ marginTop: 10 }}>
        <Row gutter={16} style={{ marginBottom: 12 }}>
          <Col span={8}>
            <Space>
              <Text strong>{t('素材库需要认证')}</Text>
              <Switch
                checked={inputs.require_certification}
                onChange={(v) => set('require_certification')(v)}
              />
            </Space>
          </Col>
          <Col span={8}>
            <Space>
              <Text strong>{t('自动入库需要认证')}</Text>
              <Switch
                checked={inputs.auto_ingest_require_certification}
                onChange={(v) => set('auto_ingest_require_certification')(v)}
              />
            </Space>
          </Col>
          <Col span={8}>
            <Space>
              <Text strong>{t('真人认证')}</Text>
              <Switch
                checked={inputs.liveness_enabled}
                onChange={(v) => set('liveness_enabled')(v)}
              />
              <Text type='tertiary' size='small'>
                {t('兼容网关不支持时关闭')}
              </Text>
            </Space>
          </Col>
        </Row>

        <Text strong>{t('默认配额')}</Text>
        <Row gutter={16} style={{ marginTop: 8, marginBottom: 16 }}>
          {[
            'max_groups',
            'max_assets',
            'create_per_minute',
            'liveness_per_day',
          ].map((f) => (
            <Col span={6} key={f}>
              <Text size='small'>
                {
                  {
                    max_groups: t('素材组上限'),
                    max_assets: t('素材上限'),
                    create_per_minute: t('每分钟入库'),
                    liveness_per_day: t('每日真人认证'),
                  }[f]
                }
              </Text>
              <InputNumber
                style={{ width: '100%' }}
                value={defaultQuota[f] ?? 0}
                onChange={(v) => setDefaultQuotaField(f, v)}
                min={0}
              />
            </Col>
          ))}
        </Row>

        <Text strong>{t('分组配额')}</Text>
        <div style={{ marginTop: 8 }}>
          <Space style={{ marginBottom: 8 }}>
            <Select
              style={{ width: 200 }}
              placeholder={t('选择分组添加')}
              optionList={groupOptions.filter((g) => !groupQuotas[g.value])}
              onChange={addGroupQuotaRow}
              value={null}
            />
          </Space>
          <Table
            size='small'
            pagination={false}
            dataSource={Object.keys(groupQuotas).map((g) => ({
              key: g,
              group: g,
              ...groupQuotas[g],
            }))}
            columns={[
              { title: t('分组'), dataIndex: 'group', width: 140 },
              ...[
                'max_groups',
                'max_assets',
                'create_per_minute',
                'liveness_per_day',
              ].map((f) => ({
                title: {
                  max_groups: t('组上限'),
                  max_assets: t('素材上限'),
                  create_per_minute: t('每分钟入库'),
                  liveness_per_day: t('每日认证'),
                }[f],
                dataIndex: f,
                render: (v, r) => (
                  <InputNumber
                    size='small'
                    value={v}
                    min={0}
                    onChange={(nv) => setGroupQuota(r.group, f, nv)}
                    style={{ width: 90 }}
                  />
                ),
              })),
              {
                title: t('操作'),
                width: 70,
                render: (_, r) => (
                  <Button
                    size='small'
                    type='danger'
                    theme='borderless'
                    onClick={() => removeGroupQuotaRow(r.group)}
                  >
                    {t('移除')}
                  </Button>
                ),
              },
            ]}
          />
          <Paragraph type='tertiary' size='small' style={{ marginTop: 4 }}>
            {t('分组行内某项为 0 表示不覆盖（跟随默认）；逐项独立回落。')}
          </Paragraph>
        </div>
      </Card>

      {/* 价格与其他 */}
      <Card style={{ marginTop: 10 }}>
        <Row gutter={16}>
          <Col span={8}>
            <Text strong size='small'>
              {t('素材入库单价（元/个）')}
            </Text>
            <InputNumber
              style={{ width: '100%', marginTop: 4 }}
              value={Number(inputs.create_asset_price)}
              min={0}
              step={0.01}
              onChange={(v) => set('create_asset_price')(String(v ?? 0))}
            />
          </Col>
          <Col span={8}>
            <Text strong size='small'>
              {t('真人认证单价（元/次）')}
            </Text>
            <InputNumber
              style={{ width: '100%', marginTop: 4 }}
              value={Number(inputs.liveness_price)}
              min={0}
              step={0.01}
              onChange={(v) => set('liveness_price')(String(v ?? 0))}
            />
          </Col>
          <Col span={8}>
            <Text strong size='small'>
              {t('自动入库保留天数')}
            </Text>
            <InputNumber
              style={{ width: '100%', marginTop: 4 }}
              value={Number(inputs.auto_asset_retention_days)}
              min={1}
              onChange={(v) => set('auto_asset_retention_days')(String(v ?? 7))}
            />
          </Col>
        </Row>
        <Paragraph type='tertiary' size='small' style={{ marginTop: 8 }}>
          {t('实际扣费 = 单价 × 分组倍率，处理失败自动退款；单价为 0 不计费。')}
        </Paragraph>
        <Row gutter={16} style={{ marginTop: 8 }}>
          <Col span={8}>
            <Text strong size='small'>
              {t('每用户凭据上限')}
            </Text>
            <InputNumber
              style={{ width: '100%', marginTop: 4 }}
              value={Number(inputs.max_credentials_per_user)}
              min={1}
              onChange={(v) => set('max_credentials_per_user')(String(v ?? 5))}
            />
          </Col>
          <Col span={16}>
            <Text strong size='small'>
              {t('真人认证回调地址（留空自动）')}
            </Text>
            <Input
              style={{ width: '100%', marginTop: 4 }}
              value={inputs.liveness_callback_url}
              onChange={(v) => set('liveness_callback_url')(v)}
              placeholder='https://…/ark-liveness/done'
            />
          </Col>
        </Row>
        <div style={{ marginTop: 12 }}>
          <Text strong size='small'>
            {t('asset:// 白名单（每行一个素材 ID，免归属校验）')}
          </Text>
          <TextArea
            style={{ marginTop: 4 }}
            rows={4}
            value={whitelistText}
            onChange={setWhitelistText}
            placeholder='asset-id-1&#10;asset-id-2'
          />
        </div>
      </Card>

      <div style={{ marginTop: 16, marginBottom: 32 }}>
        <Button type='primary' onClick={onSubmit} loading={loading}>
          {t('保存素材库设置')}
        </Button>
      </div>
    </Spin>
  );
};

export default ArkAssetSetting;
