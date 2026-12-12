import React, { useEffect, useState, useCallback } from 'react';
import {
  Banner,
  Button,
  Card,
  Checkbox,
  Collapse,
  Empty,
  Input,
  Modal,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../helpers';

const { Text, Paragraph } = Typography;

// 访问凭据 /console/ark-credentials：AK/SK 管理 + 接入示例。
const ArkCredentials = () => {
  const { t } = useTranslation();
  const [status, setStatus] = useState(null);
  const [items, setItems] = useState([]);
  const [loading, setLoading] = useState(true);
  const [showCreate, setShowCreate] = useState(false);
  const [name, setName] = useState('');
  const [created, setCreated] = useState(null); // {id, access_key, secret_key}
  const [savedConfirmed, setSavedConfirmed] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [st, list] = await Promise.all([
        API.get('/api/ark-asset/self/status'),
        API.get('/api/ark-asset/self/credentials'),
      ]);
      if (st.data.success) setStatus(st.data.data);
      if (list.data.success) {
        const data = list.data.data;
        setItems(Array.isArray(data) ? data : data.items || []);
      }
    } catch {
      showError(t('加载失败'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const canCreate =
    status &&
    status.enabled &&
    status.eligible &&
    !status.frozen &&
    !status.read_only;

  const createDisabledTip = !status
    ? ''
    : !status.eligible
      ? t('需完成认证后创建')
      : status.frozen
        ? t('素材库已被冻结')
        : status.read_only
          ? t('子账号仅可查看')
          : '';

  const doCreate = async () => {
    try {
      const res = await API.post('/api/ark-asset/self/credentials', {
        name: name.trim(),
      });
      if (res.data.success) {
        setCreated(res.data.data);
        setSavedConfirmed(false);
      } else {
        showError(res.data.message);
      }
    } catch {
      showError(t('创建失败'));
    }
  };

  const closeCreated = () => {
    setCreated(null);
    setShowCreate(false);
    setName('');
    load();
  };

  const copyText = async (text) => {
    try {
      await navigator.clipboard.writeText(text);
      showSuccess(t('已复制'));
    } catch {
      showError(t('复制失败'));
    }
  };

  const downloadCSV = () => {
    const csv = `access_key,secret_key\n${created.access_key},${created.secret_key}\n`;
    const blob = new Blob([csv], { type: 'text/csv' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `ark-credential-${created.access_key}.csv`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const toggleStatus = async (row, enable) => {
    try {
      const res = await API.put(`/api/ark-asset/self/credentials/${row.id}`, {
        status: enable ? 1 : 2,
      });
      if (res.data.success) {
        showSuccess(enable ? t('已启用') : t('已停用'));
        load();
      } else {
        showError(res.data.message);
      }
    } catch {
      showError(t('操作失败'));
    }
  };

  const deleteCred = (row) => {
    Modal.confirm({
      title: t('删除凭据'),
      content: t('删除后使用该 AK/SK 的调用将立即失败，确认删除？'),
      okType: 'danger',
      onOk: async () => {
        try {
          const res = await API.delete(
            `/api/ark-asset/self/credentials/${row.id}`,
          );
          if (res.data.success) {
            showSuccess(t('已删除'));
            load();
          } else {
            showError(res.data.message);
          }
        } catch {
          showError(t('删除失败'));
        }
      },
    });
  };

  const endpoint = status?.endpoint || window.location.origin;

  const curlExample = `# 火山 HMAC-SHA256 签名调用（Action API）
# Endpoint: ${endpoint}
# Region: cn-beijing, Service: ark
curl -X POST '${endpoint}/?Action=ListAssetGroups&Version=2024-01-01' \\
  -H 'Authorization: HMAC-SHA256 Credential=<AK>/<date>/cn-beijing/ark/request, SignedHeaders=host;x-content-sha256;x-date, Signature=<sig>' \\
  -H 'X-Date: <yyyymmddThhmmssZ>' \\
  -H 'X-Content-Sha256: <hex>' \\
  -d '{"Filter":{"GroupType":"AIGC"},"PageNumber":1,"PageSize":10}'

# Bearer（本站 API 令牌）简化调用
curl -X POST '${endpoint}/?Action=ListAssetGroups&Version=2024-01-01' \\
  -H 'Authorization: Bearer sk-<your-new-api-token>' \\
  -d '{"Filter":{"GroupType":"AIGC"},"PageNumber":1,"PageSize":10}'`;

  const goExample = `import "github.com/volcengine/volc-sdk-golang/service/ark"

config := volcengine.NewConfig().
    WithCredentials(credentials.NewStaticCredentials("<AK>", "<SK>", "")).
    WithRegion("cn-beijing").
    WithEndpoint("${endpoint}")`;

  const columns = [
    { title: t('名称'), dataIndex: 'name' },
    {
      title: 'Access Key',
      dataIndex: 'access_key',
      render: (v) => (
        <Space>
          <Text
            copyable={false}
            style={{ fontFamily: 'monospace' }}
            size='small'
          >
            {v}
          </Text>
          <Button size='small' theme='borderless' onClick={() => copyText(v)}>
            {t('复制')}
          </Button>
        </Space>
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 90,
      render: (v) =>
        v === 1 ? <Tag color='green'>{t('启用')}</Tag> : <Tag>{t('停用')}</Tag>,
    },
    {
      title: t('最后使用'),
      dataIndex: 'last_used_at',
      width: 160,
      render: (v) => (v ? new Date(v * 1000).toLocaleString() : '-'),
    },
    {
      title: t('创建时间'),
      dataIndex: 'created_at',
      width: 160,
      render: (v) => (v ? new Date(v * 1000).toLocaleString() : '-'),
    },
    {
      title: t('操作'),
      key: 'ops',
      width: 170,
      render: (_, r) => (
        <Space>
          {r.status === 1 ? (
            <Button size='small' onClick={() => toggleStatus(r, false)}>
              {t('停用')}
            </Button>
          ) : (
            <Button size='small' onClick={() => toggleStatus(r, true)}>
              {t('启用')}
            </Button>
          )}
          <Button
            size='small'
            type='danger'
            theme='borderless'
            onClick={() => deleteCred(r)}
          >
            {t('删除')}
          </Button>
        </Space>
      ),
    },
  ];

  return (
    <div className='mt-[60px] px-2'>
      {status && !status.enabled && (
        <Banner
          type='warning'
          style={{ marginTop: 12 }}
          description={t('素材库暂未开放')}
        />
      )}
      <Card style={{ marginTop: 12 }} title={t('访问凭据')}>
        <Paragraph type='tertiary' size='small'>
          {t('使用 AK/SK 通过火山兼容 Action 接口管理你的素材库。')}{' '}
          {t('服务地址')}：
          <Text style={{ fontFamily: 'monospace' }}>{endpoint}</Text>
          ，Region：cn-beijing，Service：ark
        </Paragraph>
        <div style={{ marginBottom: 12 }}>
          <Tooltip content={createDisabledTip} disabled={!createDisabledTip}>
            <span>
              <Button
                type='primary'
                disabled={!canCreate}
                onClick={() => setShowCreate(true)}
              >
                {t('创建凭据')}
              </Button>
            </span>
          </Tooltip>
        </div>
        {items.length === 0 ? (
          <Empty description={t('暂无凭据')} />
        ) : (
          <Table
            columns={columns}
            dataSource={items}
            pagination={false}
            size='small'
            rowKey='id'
            loading={loading}
          />
        )}
        <div style={{ marginTop: 16 }}>
          <Collapse>
            <Collapse.Panel header={t('接入示例')} itemKey='examples'>
              <Text strong size='small'>
                curl
              </Text>
              <pre
                style={{
                  background: 'var(--semi-color-fill-0)',
                  padding: 12,
                  borderRadius: 6,
                  overflow: 'auto',
                  fontSize: 12,
                }}
              >
                {curlExample}
              </pre>
              <Text strong size='small'>
                Go SDK
              </Text>
              <pre
                style={{
                  background: 'var(--semi-color-fill-0)',
                  padding: 12,
                  borderRadius: 6,
                  overflow: 'auto',
                  fontSize: 12,
                }}
              >
                {goExample}
              </pre>
            </Collapse.Panel>
          </Collapse>
        </div>
      </Card>

      <Modal
        title={t('创建凭据')}
        visible={showCreate && !created}
        onCancel={() => {
          setShowCreate(false);
          setName('');
        }}
        onOk={doCreate}
        okText={t('创建')}
      >
        <Text strong>{t('名称')}</Text>
        <Input
          style={{ marginTop: 8 }}
          value={name}
          onChange={setName}
          placeholder={t('例如：生产环境脚本')}
          maxLength={64}
        />
      </Modal>

      <Modal
        title={t('凭据创建成功')}
        visible={!!created}
        closable={savedConfirmed}
        maskClosable={false}
        footer={
          <Button
            type='primary'
            disabled={!savedConfirmed}
            onClick={closeCreated}
          >
            {t('关闭')}
          </Button>
        }
        onCancel={() => savedConfirmed && closeCreated()}
      >
        {created && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <Banner
              type='warning'
              description={t('Secret Key 只显示这一次，请立即保存')}
            />
            <div>
              <Text strong>Access Key</Text>
              <div style={{ display: 'flex', gap: 8, marginTop: 4 }}>
                <Text
                  style={{
                    fontFamily: 'monospace',
                    flex: 1,
                    wordBreak: 'break-all',
                  }}
                >
                  {created.access_key}
                </Text>
                <Button
                  size='small'
                  onClick={() => copyText(created.access_key)}
                >
                  {t('复制')}
                </Button>
              </div>
            </div>
            <div>
              <Text strong>Secret Key</Text>
              <div style={{ display: 'flex', gap: 8, marginTop: 4 }}>
                <Text
                  style={{
                    fontFamily: 'monospace',
                    flex: 1,
                    wordBreak: 'break-all',
                  }}
                >
                  {created.secret_key}
                </Text>
                <Button
                  size='small'
                  onClick={() => copyText(created.secret_key)}
                >
                  {t('复制')}
                </Button>
              </div>
            </div>
            <Button onClick={downloadCSV}>{t('下载 CSV')}</Button>
            <Checkbox
              checked={savedConfirmed}
              onChange={(e) => setSavedConfirmed(e.target.checked)}
            >
              {t('我已保存')}
            </Checkbox>
          </div>
        )}
      </Modal>
    </div>
  );
};

export default ArkCredentials;
