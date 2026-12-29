import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Banner,
  Button,
  Card,
  Empty,
  InputNumber,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../helpers';
import { POINTS_ADMIN_REGISTRATION_REWARDS_ENDPOINT } from '../../helpers/pointsAdmin';
import {
  buildRegistrationDrafts,
  buildRegistrationRulesPayload,
  countRegistrationMethods,
  getRegistrationDraft,
  normalizeRegistrationRewards,
  registrationDraftsKey,
  validateRegistrationRules,
} from '../../helpers/registrationRewards';

const { Text } = Typography;

const KIND_LABELS = {
  password: '基础注册',
  builtin_oauth: '内置 OAuth',
  custom_oauth: '自定义 OAuth',
};

const KIND_COLORS = {
  password: 'blue',
  builtin_oauth: 'grey',
  custom_oauth: 'purple',
};

const REASON_LABELS = {
  global_disabled: '全站注册已关闭',
  method_disabled: '注册入口未开放',
};

function methodHint(method, t) {
  if (method.kind === 'password') return t('账号密码注册');
  if (method.kind === 'builtin_oauth') return t('内置 OAuth 登录');
  if (method.kind === 'custom_oauth') {
    return method.slug
      ? `${t('自定义 OAuth')} · ${method.slug}`
      : method.provider_id
        ? `${t('自定义 OAuth')} · ID ${method.provider_id}`
        : t('自定义 OAuth');
  }
  return method.method;
}

export default function RegisterRewardsPanel() {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [saving, setSaving] = useState(false);
  const [registerEnabled, setRegisterEnabled] = useState(true);
  const [methods, setMethods] = useState([]);
  const [drafts, setDrafts] = useState({});
  const [baseline, setBaseline] = useState({});

  const applyPayload = useCallback((payload) => {
    const normalized = normalizeRegistrationRewards(payload);
    setRegisterEnabled(normalized.registerEnabled);
    setMethods(normalized.methods);
    const nextDrafts = buildRegistrationDrafts(normalized.methods);
    setDrafts(nextDrafts);
    setBaseline(nextDrafts);
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const res = await API.get(POINTS_ADMIN_REGISTRATION_REWARDS_ENDPOINT);
      const body = res?.data;
      if (!body?.success) {
        const message = body?.message || t('加载注册积分奖励失败');
        setLoadError(message);
        return;
      }
      applyPayload(body.data);
    } catch (error) {
      setLoadError(
        error?.response?.data?.message || t('加载注册积分奖励失败，请重试'),
      );
    } finally {
      setLoading(false);
    }
  }, [applyPayload, t]);

  useEffect(() => {
    load();
  }, [load]);

  const dirty = useMemo(
    () =>
      registrationDraftsKey(methods, drafts) !==
      registrationDraftsKey(methods, baseline),
    [methods, drafts, baseline],
  );

  const counts = useMemo(() => countRegistrationMethods(methods), [methods]);

  const updateDraft = useCallback((method, patch) => {
    if (!method.open) return;
    setDrafts((prev) => ({
      ...prev,
      [method.method]: {
        ...getRegistrationDraft(method, prev),
        ...patch,
      },
    }));
  }, []);

  const onReset = useCallback(() => {
    if (saving) return;
    setDrafts(baseline);
  }, [baseline, saving]);

  const onSave = useCallback(async () => {
    if (saving || loading || loadError) return;
    const invalid = validateRegistrationRules(methods, drafts);
    if (invalid) {
      showError(`${invalid.name}：${t(invalid.message)}`);
      return;
    }

    setSaving(true);
    try {
      const rules = buildRegistrationRulesPayload(methods, drafts);
      const res = await API.put(POINTS_ADMIN_REGISTRATION_REWARDS_ENDPOINT, {
        rules,
      });
      const body = res?.data;
      if (!body?.success) {
        showError(body?.message || t('保存失败，请重试'));
        return;
      }
      if (body.data) {
        applyPayload(body.data);
      } else {
        await load();
      }
      showSuccess(t('注册积分奖励已保存'));
    } catch (error) {
      showError(error?.response?.data?.message || t('保存失败，请重试'));
    } finally {
      setSaving(false);
    }
  }, [applyPayload, drafts, load, loadError, loading, methods, saving, t]);

  const columns = useMemo(
    () => [
      {
        title: t('注册方式'),
        dataIndex: 'name',
        render: (_, method) => (
          <div>
            <Space spacing={6} wrap>
              <Text
                strong={method.open}
                type={method.open ? undefined : 'tertiary'}
              >
                {method.name}
              </Text>
              {KIND_LABELS[method.kind] && (
                <Tag
                  size='small'
                  color={KIND_COLORS[method.kind] || 'grey'}
                  shape='circle'
                >
                  {t(KIND_LABELS[method.kind])}
                </Tag>
              )}
            </Space>
            <div>
              <Text type='tertiary' size='small'>
                {methodHint(method, t)}
              </Text>
            </div>
          </div>
        ),
      },
      {
        title: t('注册入口'),
        dataIndex: 'open',
        width: 160,
        render: (_, method) => (
          <div>
            <Tag color={method.open ? 'green' : 'grey'} shape='circle'>
              {method.open ? t('已开放') : t('未开放')}
            </Tag>
            {!method.open && REASON_LABELS[method.reason] && (
              <div>
                <Text type='tertiary' size='small'>
                  {t(REASON_LABELS[method.reason])}
                </Text>
              </div>
            )}
          </div>
        ),
      },
      {
        title: t('注册赠分'),
        dataIndex: 'points',
        width: 250,
        render: (_, method) => {
          const draft = getRegistrationDraft(method, drafts);
          return (
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <Switch
                checked={draft.enabled}
                disabled={!method.open || saving}
                style={{ opacity: method.open ? 1 : 0.45 }}
                aria-label={`${method.name} ${t('注册赠分开关')}`}
                onChange={(checked) =>
                  updateDraft(method, { enabled: checked })
                }
              />
              <InputNumber
                value={draft.points}
                min={0}
                precision={0}
                step={1}
                disabled={!method.open || !draft.enabled || saving}
                aria-label={`${method.name} ${t('赠送积分')}`}
                suffix={t('积分')}
                onChange={(value) => updateDraft(method, { points: value })}
                style={{ width: 130 }}
              />
            </div>
          );
        },
      },
      {
        title: t('有效期（天）'),
        dataIndex: 'expire_days',
        width: 170,
        render: (_, method) => {
          const draft = getRegistrationDraft(method, drafts);
          return (
            <InputNumber
              value={draft.expire_days}
              min={0}
              max={3650}
              precision={0}
              step={1}
              disabled={!method.open || !draft.enabled || saving}
              aria-label={`${method.name} ${t('积分有效期（天）')}`}
              suffix={t('天')}
              onChange={(value) => updateDraft(method, { expire_days: value })}
              style={{ width: 130 }}
            />
          );
        },
      },
      {
        title: t('规则状态'),
        dataIndex: 'status',
        width: 190,
        render: (_, method) => {
          if (!method.open) {
            const hasStoredRule =
              method.rule && method.rule.enabled && method.rule.points > 0;
            return (
              <div>
                <Tag color='grey' shape='circle'>
                  {t('未开放')}
                </Tag>
                <div>
                  <Text type='tertiary' size='small'>
                    {hasStoredRule
                      ? t('入口未开放，已保留原有规则')
                      : t('入口开放后才能配置')}
                  </Text>
                </div>
              </div>
            );
          }
          const draft = getRegistrationDraft(method, drafts);
          if (draft.enabled) {
            const complete =
              Number.isFinite(Number(draft.points)) && Number(draft.points) > 0;
            return (
              <div>
                <Tag color={complete ? 'green' : 'orange'} shape='circle'>
                  {complete ? t('已生效') : t('待完善')}
                </Tag>
                <div>
                  <Text type='tertiary' size='small'>
                    {complete
                      ? t('注册成功后发放')
                      : t('开启时赠送积分需大于 0')}
                  </Text>
                </div>
              </div>
            );
          }
          return (
            <div>
              <Tag color='grey' shape='circle'>
                {t('不赠送')}
              </Tag>
              <div>
                <Text type='tertiary' size='small'>
                  {t('开启后可设置积分')}
                </Text>
              </div>
            </div>
          );
        },
      },
    ],
    [drafts, saving, t, updateDraft],
  );

  return (
    <div>
      <Card
        title={
          <div>
            <Typography.Title heading={5} style={{ margin: 0 }}>
              {t('注册积分奖励')}
            </Typography.Title>
            <Text type='tertiary' size='small'>
              {t(
                '按新用户实际使用的注册入口发放积分；未开放的注册入口不能开启或修改奖励。',
              )}
            </Text>
          </div>
        }
        headerExtraContent={
          <Tag color={registerEnabled ? 'green' : 'orange'} shape='circle'>
            {registerEnabled ? t('全站注册已开启') : t('全站注册已关闭')}
          </Tag>
        }
        style={{ marginTop: 12 }}
      >
        <Banner
          type='info'
          closeIcon={null}
          description={
            <div className='text-xs leading-6'>
              <div>
                {t(
                  '列表会自动跟随注册方式配置。入口开放状态来自「系统设置 → 登录注册」与自定义 OAuth；新增 OAuth 提供商会自动出现在这里。',
                )}
              </div>
              <div>
                {t(
                  '入口关闭时该行置灰，不能开启或修改；已有规则会保留，重新开放后恢复。注册入口开关由超级管理员在登录注册 / OAuth 配置中维护。',
                )}
              </div>
              <div>
                {t(
                  '若新用户同时命中「渠道积分奖励」，以渠道规则为准；未命中渠道规则时按这里的注册方式奖励发放。',
                )}
              </div>
            </div>
          }
          style={{ marginBottom: 16 }}
        />

        {!loading && !registerEnabled && (
          <Banner
            type='warning'
            closeIcon={null}
            description={t(
              '全站注册已关闭：所有注册入口当前都不可用，重新开启全站注册后才能配置注册奖励。',
            )}
            style={{ marginBottom: 16 }}
          />
        )}

        {loadError && (
          <Banner
            type='danger'
            closeIcon={null}
            description={
              <Space>
                <Text>{loadError}</Text>
                <Button size='small' theme='borderless' onClick={load}>
                  {t('重试')}
                </Button>
              </Space>
            }
            style={{ marginBottom: 16 }}
          />
        )}

        <Table
          columns={columns}
          dataSource={methods}
          rowKey='method'
          pagination={false}
          size='middle'
          loading={loading}
          scroll={{ x: 'max-content' }}
          onRow={(record) =>
            record?.open
              ? {}
              : {
                  'aria-disabled': true,
                  style: { backgroundColor: 'var(--semi-color-fill-0)' },
                }
          }
          empty={<Empty description={t('暂无可配置的注册方式')} />}
        />

        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            gap: 12,
            marginTop: 12,
            flexWrap: 'wrap',
          }}
        >
          <Text type='tertiary' size='small'>
            {t('新增内置或自定义 OAuth 提供商会自动列入本表')}
          </Text>
          <Text type='tertiary' size='small'>
            {t('注册入口已开放 {{open}} / {{total}}', {
              open: counts.open,
              total: counts.total,
            })}
          </Text>
        </div>
      </Card>

      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          gap: 12,
          marginTop: 16,
          flexWrap: 'wrap',
        }}
      >
        <Text type='tertiary' size='small'>
          {t('只对之后注册的新用户生效')}
        </Text>
        <Space>
          <Button onClick={onReset} disabled={!dirty || saving || loading}>
            {t('撤销更改')}
          </Button>
          <Button
            theme='solid'
            type='primary'
            loading={saving}
            disabled={loading || !!loadError}
            onClick={onSave}
          >
            {t('保存注册奖励')}
          </Button>
        </Space>
      </div>
    </div>
  );
}
