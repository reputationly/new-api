import React, { useCallback, useEffect, useState } from 'react';
import {
  Banner,
  Button,
  Input,
  Modal,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import dayjs from 'dayjs';
import utc from 'dayjs/plugin/utc';
import timezone from 'dayjs/plugin/timezone';
import { API, showError, showSuccess } from '../../../helpers';

dayjs.extend(utc);
dayjs.extend(timezone);

const { Text } = Typography;
const BEIJING_TIME_ZONE = 'Asia/Shanghai';

const EMPTY_FORM = {
  name: '',
  access_key_id: '',
  secret_access_key: '',
  enabled: true,
};

const formatTime = (value) => {
  const ts = Number(value) || 0;
  return ts > 0
    ? dayjs.unix(ts).tz(BEIJING_TIME_ZONE).format('YYYY-MM-DD HH:mm')
    : '';
};

export default function VolcanoAccountsModal({ visible, onClose, onChanged }) {
  const { t } = useTranslation();
  const [accounts, setAccounts] = useState([]);
  const [loading, setLoading] = useState(false);
  const [listError, setListError] = useState('');
  const [actionError, setActionError] = useState('');
  const [editing, setEditing] = useState(null);
  const [form, setForm] = useState(EMPTY_FORM);
  const [saving, setSaving] = useState(false);
  const [syncingId, setSyncingId] = useState(0);
  const [syncingAll, setSyncingAll] = useState(false);

  const loadAccounts = useCallback(async () => {
    setLoading(true);
    setListError('');
    try {
      const res = await API.get('/api/boss-dashboard/volcano/accounts');
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('加载火山账户失败'));
      }
      setAccounts(res.data.data.accounts || []);
    } catch (err) {
      setListError(err?.message || t('加载火山账户失败'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!visible) {
      setEditing(null);
      return;
    }
    setEditing(null);
    setListError('');
    setActionError('');
    loadAccounts();
  }, [visible, loadAccounts]);

  const openCreate = () => {
    setForm(EMPTY_FORM);
    setEditing('new');
    setActionError('');
  };

  const openEdit = (account) => {
    setForm({
      name: account.name || '',
      access_key_id: '',
      secret_access_key: '',
      enabled: account.enabled !== false,
    });
    setEditing(account);
    setActionError('');
  };

  const updateForm = (key, value) => {
    setForm((prev) => ({ ...prev, [key]: value }));
  };

  const save = async () => {
    if (!form.name.trim()) {
      showError(t('账户名称不能为空'));
      return;
    }
    if (
      editing === 'new' &&
      (!form.access_key_id.trim() || !form.secret_access_key.trim())
    ) {
      showError(t('AccessKey ID 和 Secret Access Key 都不能为空'));
      return;
    }
    setActionError('');
    setSaving(true);
    try {
      let res;
      if (editing === 'new') {
        res = await API.post('/api/boss-dashboard/volcano/accounts', {
          name: form.name.trim(),
          access_key_id: form.access_key_id.trim(),
          secret_access_key: form.secret_access_key.trim(),
          enabled: form.enabled,
        });
      } else {
        const body = {
          name: form.name.trim(),
          enabled: form.enabled,
        };
        if (form.access_key_id.trim())
          body.access_key_id = form.access_key_id.trim();
        if (form.secret_access_key.trim()) {
          body.secret_access_key = form.secret_access_key.trim();
        }
        res = await API.put(
          `/api/boss-dashboard/volcano/accounts/${editing.id}`,
          body,
        );
      }
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('保存失败'));
      }
      showSuccess(t('已保存'));
      setEditing(null);
      setActionError('');
      await loadAccounts();
      await onChanged();
    } catch (err) {
      setActionError(err?.message || t('保存失败'));
    } finally {
      setSaving(false);
    }
  };

  const removeAccount = (account) => {
    Modal.confirm({
      title: t('删除火山账户'),
      content: t(
        '将删除「{{name}}」以及它的全部火山用量与金额快照，确认删除？',
        { name: account.name },
      ),
      okType: 'danger',
      onOk: async () => {
        try {
          const res = await API.delete(
            `/api/boss-dashboard/volcano/accounts/${account.id}`,
          );
          if (!res.data?.success) {
            throw new Error(res.data?.message || t('删除失败'));
          }
          showSuccess(t('已删除'));
          await loadAccounts();
          await onChanged();
        } catch (err) {
          const message = err?.message || t('删除失败');
          setActionError(message);
          showError(message);
        }
      },
    });
  };

  const syncOne = async (account) => {
    setSyncingId(account.id);
    setActionError('');
    try {
      const res = await API.post(
        `/api/boss-dashboard/volcano/accounts/${account.id}/sync`,
      );
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('同步失败'));
      }
      showSuccess(t('「{{name}}」同步完成', { name: account.name }));
      await loadAccounts();
      await onChanged();
    } catch (err) {
      setActionError(err?.message || t('同步失败'));
      await loadAccounts();
      await onChanged();
    } finally {
      setSyncingId(0);
    }
  };

  const syncAll = async () => {
    setSyncingAll(true);
    setActionError('');
    try {
      const res = await API.post('/api/boss-dashboard/volcano/sync');
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('同步失败'));
      }
      showSuccess(t('火山账户同步完成'));
    } catch (err) {
      setActionError(err?.message || t('同步失败'));
    } finally {
      setSyncingAll(false);
      await loadAccounts();
      await onChanged();
    }
  };

  const columns = [
    {
      title: t('账户'),
      dataIndex: 'name',
      width: 160,
      render: (value, row) => (
        <div>
          <div>{value}</div>
          {row.account_id && (
            <Text type='tertiary' size='small'>
              {row.account_id}
            </Text>
          )}
          {row.identity_pending && (
            <Tag color='orange' size='small'>
              {t('身份待验证')}
            </Tag>
          )}
        </div>
      ),
    },
    {
      title: t('AccessKey ID'),
      dataIndex: 'access_key_id_masked',
      width: 150,
      render: (value) => <Text type='tertiary'>{value || '—'}</Text>,
    },
    {
      title: t('状态'),
      dataIndex: 'enabled',
      width: 80,
      render: (value) =>
        value ? (
          <Tag color='green'>{t('启用')}</Tag>
        ) : (
          <Tag color='grey'>{t('停用')}</Tag>
        ),
    },
    {
      title: t('Token 同步'),
      dataIndex: 'usage_synced_at',
      width: 140,
      render: (value) => formatTime(value) || '—',
    },
    {
      title: t('账单同步'),
      dataIndex: 'bill_synced_at',
      width: 140,
      render: (value) => formatTime(value) || '—',
    },
    {
      title: t('最近错误'),
      dataIndex: 'last_sync_error',
      render: (value) =>
        value ? (
          <Text type='danger' ellipsis={{ showTooltip: true }}>
            {value}
          </Text>
        ) : (
          <Text type='tertiary'>—</Text>
        ),
    },
    {
      title: t('操作'),
      dataIndex: 'id',
      width: 180,
      fixed: 'right',
      render: (_, row) => (
        <Space spacing={4}>
          <Button
            size='small'
            loading={syncingId === row.id}
            disabled={syncingAll || Boolean(syncingId)}
            onClick={() => syncOne(row)}
          >
            {t('同步')}
          </Button>
          <Button
            size='small'
            type='tertiary'
            disabled={Boolean(syncingId) || syncingAll}
            onClick={() => openEdit(row)}
          >
            {t('编辑')}
          </Button>
          <Button
            size='small'
            type='danger'
            disabled={Boolean(syncingId) || syncingAll}
            onClick={() => removeAccount(row)}
          >
            {t('删除')}
          </Button>
        </Space>
      ),
    },
  ];

  return (
    <Modal
      title={t('火山账户')}
      visible={visible}
      onCancel={onClose}
      width={1040}
      footer={null}
    >
      <Text type='tertiary'>
        {t(
          '按火山账户汇总官方火山引擎用量与金额；金额只取方舟推理产品，不含订阅和其他火山产品。AK/SK 只用于服务端查询，Secret Access Key 加密保存且不会回显。官方 AccountID 会在同步后自动识别并唯一绑定。',
        )}
      </Text>

      {listError && (
        <Banner
          type='danger'
          closeIcon={null}
          className='!mt-3'
          description={listError}
        />
      )}
      {actionError && (
        <Banner
          type='danger'
          closeIcon={null}
          className='!mt-3'
          description={actionError}
        />
      )}

      {editing ? (
        <div className='mt-4 flex flex-col gap-3'>
          <div className='grid grid-cols-1 sm:grid-cols-2 gap-3'>
            <div>
              <Text>{t('账户名称')}</Text>
              <Input
                className='mt-1'
                value={form.name}
                onChange={(value) => updateForm('name', value)}
                placeholder={t('例如：火山-主账号')}
              />
            </div>
            <div>
              <Text>
                {t('AccessKey ID{{hint}}', {
                  hint: editing !== 'new' ? t('（留空保持不变）') : '',
                })}
              </Text>
              <Input
                className='mt-1'
                value={form.access_key_id}
                onChange={(value) => updateForm('access_key_id', value)}
                placeholder={
                  editing !== 'new' && editing.access_key_id_masked
                    ? editing.access_key_id_masked
                    : t('AKLT...')
                }
              />
            </div>
            <div>
              <Text>
                {t('Secret Access Key{{hint}}', {
                  hint: editing !== 'new' ? t('（留空保持不变）') : '',
                })}
              </Text>
              <Input
                className='mt-1'
                mode='password'
                value={form.secret_access_key}
                onChange={(value) => updateForm('secret_access_key', value)}
                placeholder={
                  editing !== 'new' ? t('留空保持不变') : t('Secret Access Key')
                }
              />
            </div>
          </div>
          <div className='flex items-center gap-2'>
            <Switch
              checked={form.enabled}
              onChange={(checked) => updateForm('enabled', checked)}
            />
            <Text>{t('启用该账户（停用后不计入看板合计）')}</Text>
          </div>
          {editing !== 'new' && editing.identity_pending && (
            <Text type='warning'>
              {t(
                '凭证已更新，请点击「同步」重新验证火山账号归属，验证通过前不会覆盖历史快照。',
              )}
            </Text>
          )}
          <Space>
            <Button type='primary' loading={saving} onClick={save}>
              {t('保存')}
            </Button>
            <Button disabled={saving} onClick={() => setEditing(null)}>
              {t('取消')}
            </Button>
          </Space>
        </div>
      ) : (
        <>
          <div className='mt-3 mb-2 flex items-center gap-2'>
            <Button type='primary' onClick={openCreate}>
              {t('新增账户')}
            </Button>
            <Button
              loading={syncingAll}
              disabled={Boolean(syncingId)}
              onClick={syncAll}
            >
              {t('同步全部')}
            </Button>
            <Text type='tertiary'>
              {t('共 {{count}} 个账户', { count: accounts.length })}
            </Text>
          </div>
          <Table
            rowKey='id'
            loading={loading}
            columns={columns}
            dataSource={accounts}
            pagination={false}
            scroll={{ x: 1050 }}
            emptyText={
              <div className='py-8'>
                <Text type='tertiary'>
                  {t('还没有火山账户，点击「新增账户」录入 AK/SK。')}
                </Text>
              </div>
            }
          />
        </>
      )}
    </Modal>
  );
}
