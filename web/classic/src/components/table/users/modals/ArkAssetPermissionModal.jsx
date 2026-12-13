import React, { useEffect, useState } from 'react';
import {
  Button,
  DatePicker,
  InputNumber,
  Radio,
  RadioGroup,
  SideSheet,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  TextArea,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../../helpers';
import {
  certStatusText,
  eligibilitySourceText,
} from '../../../../helpers/arkAsset';

const { Text, Paragraph } = Typography;

// 用户管理「素材库权限」抽屉。认证状态、资格、手动开放+有效期、四个自定义配额、
// 冻结、备注（必填）、当前用量、操作记录。
const ArkAssetPermissionModal = ({ userId, visible, onClose }) => {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [data, setData] = useState(null);
  const [form, setForm] = useState({
    granted: false,
    expiresMode: 'forever',
    grantExpiresAt: null,
    frozen: false,
    max_groups: '',
    max_assets: '',
    create_per_minute: '',
    liveness_per_day: '',
    remark: '',
  });

  useEffect(() => {
    if (!visible || !userId) return;
    setLoading(true);
    (async () => {
      try {
        const res = await API.get(
          `/api/ark-asset/admin/users/${userId}/permission`,
        );
        if (res.data.success) {
          const d = res.data.data;
          setData(d);
          const ov = d.override || {};
          setForm({
            granted: !!ov.granted,
            expiresMode: ov.grant_expires_at > 0 ? 'date' : 'forever',
            grantExpiresAt:
              ov.grant_expires_at > 0
                ? new Date(ov.grant_expires_at * 1000)
                : null,
            frozen: !!ov.frozen,
            max_groups: ov.max_groups ?? '',
            max_assets: ov.max_assets ?? '',
            create_per_minute: ov.create_per_minute ?? '',
            liveness_per_day: ov.liveness_per_day ?? '',
            remark: ov.remark || '',
          });
        } else {
          showError(res.data.message);
        }
      } catch {
        showError(t('加载失败'));
      } finally {
        setLoading(false);
      }
    })();
  }, [visible, userId]);

  const save = async () => {
    if (!form.remark.trim()) {
      showError(t('备注必填'));
      return;
    }
    if (form.granted && form.expiresMode === 'date' && !form.grantExpiresAt) {
      showError(t('请选择到期日期'));
      return;
    }
    setSaving(true);
    const body = {
      granted: form.granted,
      grant_expires_at:
        form.expiresMode === 'date' && form.grantExpiresAt
          ? Math.floor(new Date(form.grantExpiresAt).getTime() / 1000)
          : 0,
      frozen: form.frozen,
      remark: form.remark.trim(),
    };
    const num = (v) => (v === '' || v == null ? null : Number(v));
    body.max_groups = num(form.max_groups);
    body.max_assets = num(form.max_assets);
    body.create_per_minute = num(form.create_per_minute);
    body.liveness_per_day = num(form.liveness_per_day);
    try {
      const res = await API.put(
        `/api/ark-asset/admin/users/${userId}/permission`,
        body,
      );
      if (res.data.success) {
        showSuccess(t('已保存'));
        // 重新拉一遍，审计与资格会刷新。
        const again = await API.get(
          `/api/ark-asset/admin/users/${userId}/permission`,
        );
        if (again.data.success) setData(again.data.data);
      } else {
        showError(res.data.message);
      }
    } finally {
      setSaving(false);
    }
  };

  const eli = data?.eligibility || {};
  const quota = data?.quota || {};
  const usage = data?.usage || {};
  const certified = eli.kyc_status === 2 || eli.enterprise_status === 2;

  const numField = (label, field, resolved) => (
    <div
      style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 8 }}
    >
      <Text size='small' style={{ width: 150 }}>
        {label}
      </Text>
      <InputNumber
        value={form[field] === '' ? null : form[field]}
        onChange={(v) => setForm({ ...form, [field]: v == null ? '' : v })}
        placeholder={
          t('留空跟随分组') + `（${t('当前生效')}: ${resolved ?? '-'}）`
        }
        style={{ width: 280 }}
        min={0}
      />
    </div>
  );

  return (
    <SideSheet
      title={t('素材库权限') + ` — #${userId}`}
      visible={visible}
      onCancel={onClose}
      width={620}
    >
      <Spin spinning={loading}>
        {data && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
            <div>
              <Text strong>{t('认证状态')}</Text>
              <div style={{ marginTop: 4 }}>
                {t('实名')}：
                <Tag size='small'>{certStatusText(eli.kyc_status)}</Tag>
                {t('企业')}：
                <Tag size='small'>{certStatusText(eli.enterprise_status)}</Tag>
                {t('当前资格')}：
                <Tag size='small' color={eli.eligible ? 'green' : 'grey'}>
                  {t(eligibilitySourceText(eli.source))}
                </Tag>
                {eli.read_only && (
                  <Tag size='small' color='violet'>
                    {t('子账号只读')}
                  </Tag>
                )}
              </div>
            </div>

            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <Text strong>{t('手动开放')}</Text>
              <Switch
                checked={form.granted}
                disabled={certified}
                onChange={(v) => setForm({ ...form, granted: v })}
              />
              {certified && (
                <Text size='small' type='tertiary'>
                  {t('已认证用户无需手动开放')}
                </Text>
              )}
              {form.granted && (
                <RadioGroup
                  type='button'
                  size='small'
                  value={form.expiresMode}
                  onChange={(e) =>
                    setForm({ ...form, expiresMode: e.target.value })
                  }
                >
                  <Radio value='forever'>{t('永久')}</Radio>
                  <Radio value='date'>{t('指定日期')}</Radio>
                </RadioGroup>
              )}
              {form.granted && form.expiresMode === 'date' && (
                <DatePicker
                  type='dateTime'
                  value={form.grantExpiresAt}
                  onChange={(v) => setForm({ ...form, grantExpiresAt: v })}
                />
              )}
            </div>
            <Paragraph type='tertiary' size='small' style={{ marginTop: 4 }}>
              {t(
                '手动开放是“准入”：给未认证用户临时使用权；已认证用户无需开启。关闭后未认证用户将无法打开素材库。',
              )}
            </Paragraph>

            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <Text strong>{t('冻结')}</Text>
              <Switch
                checked={form.frozen}
                onChange={(v) => setForm({ ...form, frozen: v })}
              />
              {eli.frozen && (
                <Tag color='red' size='small'>
                  {t('当前已冻结')}
                </Tag>
              )}
            </div>
            <Paragraph type='tertiary' size='small' style={{ marginTop: 4 }}>
              {t(
                '冻结是“临时停用”：保留查看/删除，但禁止新增、上传、asset:// 生成与后台自动入库；解冻后恢复。',
              )}
            </Paragraph>

            <div>
              <Text strong>{t('自定义配额（留空跟随分组/默认）')}</Text>
              <div style={{ marginTop: 8 }}>
                {numField(t('素材组上限'), 'max_groups', quota.max_groups)}
                {numField(t('素材上限'), 'max_assets', quota.max_assets)}
                {numField(
                  t('每分钟入库'),
                  'create_per_minute',
                  quota.create_per_minute,
                )}
                {numField(
                  t('每日真人认证'),
                  'liveness_per_day',
                  quota.liveness_per_day,
                )}
              </div>
            </div>

            <div>
              <Text strong>{t('备注（必填）')}</Text>
              <TextArea
                style={{ marginTop: 4 }}
                rows={2}
                value={form.remark}
                onChange={(v) => setForm({ ...form, remark: v })}
                placeholder={t('本次变更的原因，写入操作记录')}
              />
            </div>

            <div>
              <Text strong>{t('当前用量')}</Text>
              <div style={{ marginTop: 4 }}>
                <Text size='small'>
                  {t('素材组')}: {usage.groups ?? 0} / {t('素材')}:{' '}
                  {usage.assets ?? 0} / {t('今日真人认证')}:{' '}
                  {usage.liveness_today ?? 0}
                </Text>
              </div>
            </div>

            <div>
              <Button type='primary' loading={saving} onClick={save}>
                {t('保存')}
              </Button>
            </div>

            <div>
              <Text strong>{t('操作记录')}</Text>
              <Table
                style={{ marginTop: 8 }}
                size='small'
                pagination={false}
                dataSource={(data.audits || []).map((a) => ({
                  ...a,
                  key: a.id,
                }))}
                columns={[
                  {
                    title: t('时间'),
                    dataIndex: 'created_at',
                    width: 150,
                    render: (v) =>
                      v ? new Date(v * 1000).toLocaleString() : '-',
                  },
                  { title: t('操作人'), dataIndex: 'operator_id', width: 80 },
                  { title: t('动作'), dataIndex: 'action', width: 140 },
                  { title: t('备注'), dataIndex: 'remark' },
                ]}
              />
            </div>
          </div>
        )}
      </Spin>
    </SideSheet>
  );
};

export default ArkAssetPermissionModal;
