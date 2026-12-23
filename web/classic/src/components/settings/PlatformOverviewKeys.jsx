import React, { useCallback, useEffect, useState } from 'react';
import {
  Banner,
  Button,
  Card,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Typography,
} from '@douyinfe/semi-ui';
import { IconPlus, IconRefresh } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import {
  API,
  copy,
  showError,
  showSuccess,
  timestamp2string,
} from '../../helpers';

const { Text, Title } = Typography;

const DEFAULT_EXPIRY_DAYS = 30;

const PlatformOverviewKeys = () => {
  const { t } = useTranslation();
  const [keys, setKeys] = useState([]);
  const [loading, setLoading] = useState(false);

  const [createVisible, setCreateVisible] = useState(false);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState('');
  const [expiryPreset, setExpiryPreset] = useState(DEFAULT_EXPIRY_DAYS);
  const [customDays, setCustomDays] = useState(30);

  const [newKey, setNewKey] = useState('');
  const [keyVisible, setKeyVisible] = useState(false);

  const loadKeys = useCallback(async () => {
    setLoading(true);
    try {
      const res = await API.get('/api/platform/overview/keys');
      if (!res.data?.success) {
        showError(res.data?.message || t('加载只读 Key 失败'));
        return;
      }
      setKeys(res.data.data?.items || []);
    } catch (error) {
      showError(error?.message || t('加载只读 Key 失败'));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    loadKeys();
  }, [loadKeys]);

  const openCreate = () => {
    setName('');
    setExpiryPreset(DEFAULT_EXPIRY_DAYS);
    setCustomDays(30);
    setCreateVisible(true);
  };

  const closeCreate = () => {
    if (!creating) {
      setCreateVisible(false);
    }
  };

  const submitCreate = async () => {
    const trimmedName = name.trim();
    if (trimmedName.length > 64) {
      showError(t('名称不能超过 64 个字符'));
      return;
    }
    const days = expiryPreset === -1 ? Number(customDays) : expiryPreset;
    if (!Number.isInteger(days) || days < 0 || days > 3650) {
      showError(t('有效期必须在 0 到 3650 天之间'));
      return;
    }

    setCreating(true);
    try {
      const res = await API.post('/api/platform/overview/keys', {
        name: trimmedName,
        expires_in_days: days,
      });
      if (!res.data?.success) {
        showError(res.data?.message || t('创建只读 Key 失败'));
        return;
      }
      setCreateVisible(false);
      setNewKey(res.data.data?.key || '');
      setKeyVisible(true);
      await loadKeys();
    } catch (error) {
      showError(error?.message || t('创建只读 Key 失败'));
    } finally {
      setCreating(false);
    }
  };

  const closeKeyModal = () => {
    setKeyVisible(false);
    setNewKey('');
  };

  const copyNewKey = async () => {
    if (!newKey) return;
    await copy(newKey);
    showSuccess(t('只读 Key 已复制'));
  };

  const revokeKey = async (id) => {
    try {
      const res = await API.delete(`/api/platform/overview/keys/${id}`);
      if (!res.data?.success) {
        showError(res.data?.message || t('吊销只读 Key 失败'));
        return;
      }
      showSuccess(t('只读 Key 已吊销'));
      await loadKeys();
    } catch (error) {
      showError(error?.message || t('吊销只读 Key 失败'));
    }
  };

  const expiryLabel = (value) => {
    if (!value) return t('永不过期');
    if (value <= Math.floor(Date.now() / 1000)) return t('已过期');
    return timestamp2string(value);
  };

  const columns = [
    {
      title: t('名称'),
      dataIndex: 'name',
      render: (value) => value || '-',
    },
    {
      title: t('Key 前缀'),
      dataIndex: 'key_prefix',
      render: (value) => <Text code>{value}</Text>,
    },
    {
      title: t('创建时间'),
      dataIndex: 'created_at',
      render: (value) => (value ? timestamp2string(value) : '-'),
    },
    {
      title: t('过期时间'),
      dataIndex: 'expires_at',
      render: expiryLabel,
    },
    {
      title: t('最近使用'),
      dataIndex: 'last_used_at',
      render: (value) => (value ? timestamp2string(value) : t('从未使用')),
    },
    {
      title: t('操作'),
      dataIndex: 'actions',
      render: (_, record) => (
        <Popconfirm
          title={t('确定吊销这个只读 Key 吗？')}
          content={t('吊销后立即失效，使用它的请求会返回 401。')}
          okType='danger'
          okText={t('吊销')}
          cancelText={t('取消')}
          onConfirm={() => revokeKey(record.id)}
        >
          <Button type='danger' size='small'>
            {t('吊销')}
          </Button>
        </Popconfirm>
      ),
    },
  ];

  const expiryOptions = [
    { value: 30, label: t('30 天') },
    { value: 90, label: t('90 天') },
    { value: 365, label: t('365 天') },
    { value: 0, label: t('永不过期') },
    { value: -1, label: t('自定义天数') },
  ];

  return (
    <Card>
      <div
        style={{
          display: 'flex',
          alignItems: 'flex-start',
          justifyContent: 'space-between',
          gap: 16,
          marginBottom: 16,
        }}
      >
        <div style={{ minWidth: 0 }}>
          <Title heading={5} style={{ marginBottom: 6 }}>
            {t('平台概览只读 Key')}
          </Title>
          <Text type='tertiary'>
            {t(
              '只允许调用 GET /api/platform/overview 的只读凭证，不能访问其他管理接口。',
            )}
          </Text>
        </div>
        <Space>
          <Button icon={<IconRefresh />} onClick={loadKeys} loading={loading}>
            {t('刷新')}
          </Button>
          <Button
            icon={<IconPlus />}
            theme='solid'
            type='primary'
            onClick={openCreate}
          >
            {t('新建只读 Key')}
          </Button>
        </Space>
      </div>

      <Banner
        type='info'
        fullMode={false}
        description={t(
          '明文只在创建成功时显示一次，请立即保存；泄露后可在此吊销。',
        )}
        style={{ marginBottom: 16 }}
      />

      <Table
        columns={columns}
        dataSource={keys}
        rowKey='id'
        pagination={false}
        loading={loading}
        empty={t('还没有平台概览只读 Key')}
      />

      <Modal
        title={t('新建平台概览只读 Key')}
        visible={createVisible}
        onCancel={closeCreate}
        width={520}
        footer={
          <Space>
            <Button onClick={closeCreate} disabled={creating}>
              {t('取消')}
            </Button>
            <Button
              theme='solid'
              type='primary'
              loading={creating}
              onClick={submitCreate}
            >
              {t('创建')}
            </Button>
          </Space>
        }
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div>
            <Text strong>{t('名称')}</Text>
            <Input
              value={name}
              onChange={setName}
              maxLength={64}
              placeholder={t('例如：官网数据展示')}
              style={{ marginTop: 6 }}
            />
          </div>
          <div>
            <Text strong>{t('有效期')}</Text>
            <Select
              value={expiryPreset}
              onChange={setExpiryPreset}
              optionList={expiryOptions}
              style={{ width: '100%', marginTop: 6 }}
            />
            {expiryPreset === -1 && (
              <InputNumber
                value={customDays}
                onChange={(value) => setCustomDays(Number(value) || 0)}
                min={1}
                max={3650}
                style={{ width: '100%', marginTop: 8 }}
                suffix={t('天')}
              />
            )}
          </div>
          <Text type='tertiary'>
            {t('默认为 30 天有效；0 天表示永不过期，最大 3650 天。')}
          </Text>
        </div>
      </Modal>

      <Modal
        title={t('只读 Key 已创建')}
        visible={keyVisible}
        onCancel={closeKeyModal}
        width={620}
        footer={
          <Space>
            <Button onClick={closeKeyModal}>{t('我已保存')}</Button>
            <Button theme='solid' type='primary' onClick={copyNewKey}>
              {t('复制 Key')}
            </Button>
          </Space>
        }
      >
        <Banner
          type='warning'
          fullMode={false}
          description={t(
            '完整 Key 只显示这一次，关闭后无法再次查看。请立即复制并妥善保存。',
          )}
        />
        <Input
          value={newKey}
          readOnly
          onClick={copyNewKey}
          style={{ marginTop: 12, fontFamily: 'monospace' }}
        />
      </Modal>
    </Card>
  );
};

export default PlatformOverviewKeys;
