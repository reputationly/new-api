import React, { useEffect, useState, useCallback } from 'react';
import {
  Button,
  Card,
  Input,
  Modal,
  Pagination,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { API, isRoot, showError, showSuccess } from '../../helpers';
import ArkAssetPermissionModal from '../../components/table/users/modals/ArkAssetPermissionModal';
import ArkAssetSetting from '../../components/settings/ArkAssetSetting';

// 素材库管理 /console/ark-assets-admin：素材库列表（原管理页）+ 素材库配置（原系统设置页签）。
const ArkAssetsAdmin = () => {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const root = isRoot();
  const requested = searchParams.get('tab');
  const activeKey = root && requested === 'config' ? 'config' : 'list';

  useEffect(() => {
    if (!root && requested === 'config') {
      const next = new URLSearchParams(searchParams);
      next.set('tab', 'list');
      setSearchParams(next, { replace: true });
    }
  }, [root, requested, searchParams, setSearchParams]);

  function setTab(key) {
    const next = new URLSearchParams(searchParams);
    next.set('tab', key);
    setSearchParams(next, { replace: true });
  }

  return (
    <div className='mt-[60px] px-2'>
      <div style={{ padding: '0 16px' }}>
        <Typography.Title heading={3} style={{ marginBottom: 4 }}>
          {t('素材库管理')}
        </Typography.Title>
        <Typography.Text type='tertiary'>
          {t('素材库列表与配置')}
        </Typography.Text>
      </div>
      <Tabs
        type='line'
        lazyRender
        activeKey={activeKey}
        onChange={setTab}
        style={{ marginTop: 8 }}
      >
        <Tabs.TabPane tab={t('素材库列表')} itemKey='list'>
          <Card style={{ marginTop: 12 }}>
            <AdminAssets t={t} />
          </Card>
        </Tabs.TabPane>
        {root && (
          <Tabs.TabPane tab={t('素材库配置')} itemKey='config'>
            <ArkAssetSetting />
          </Tabs.TabPane>
        )}
      </Tabs>
    </div>
  );
};

const SOURCE_OPTIONS = (t) => [
  { label: t('全部来源'), value: '' },
  { label: t('手动 (api)'), value: 'api' },
  { label: t('上传 (upload)'), value: 'upload' },
  { label: t('自动入库 (auto)'), value: 'auto' },
  { label: t('旧版渠道组 (legacy)'), value: 'legacy' },
];

function useAdminList(endpoint, extraFilters) {
  const [rows, setRows] = useState([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(false);
  const [filters, setFilters] = useState({
    user_id: '',
    type: '',
    source: '',
    status: '',
    keyword: '',
  });
  const pageSize = 20;

  const load = useCallback(
    async (p = page, f = filters) => {
      setLoading(true);
      try {
        const params = new URLSearchParams({
          p: String(p),
          page_size: String(pageSize),
        });
        Object.entries(f).forEach(([k, v]) => {
          if (v) params.set(k, v);
        });
        const res = await API.get(
          `/api/ark-asset/admin/${endpoint}?${params.toString()}`,
        );
        if (res.data.success) {
          setRows(res.data.data.items || []);
          setTotal(res.data.data.total || 0);
        } else {
          showError(res.data.message);
        }
      } catch {
        showError('load failed');
      } finally {
        setLoading(false);
      }
    },
    [page, filters, endpoint],
  );

  useEffect(() => {
    load(1, filters);
    setPage(1);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [endpoint]);

  return {
    rows,
    total,
    page,
    setPage,
    loading,
    filters,
    setFilters,
    load,
    pageSize,
  };
}

const legacyTag = (t) => (
  <Tooltip content={t('旧版渠道自动创建的组，只读展示，不计入用户配额')}>
    <Tag color='orange' size='small'>
      legacy
    </Tag>
  </Tooltip>
);

function AdminGroups({ t }) {
  const {
    rows,
    total,
    page,
    setPage,
    loading,
    filters,
    setFilters,
    load,
    pageSize,
  } = useAdminList('groups');
  const [permUser, setPermUser] = useState(null);

  const deleteRow = (r) => {
    Modal.confirm({
      title: t('删除素材组'),
      content: t('将同时删除上游素材组与组内素材的本地记录，确认删除？'),
      okType: 'danger',
      onOk: async () => {
        try {
          const res = await API.delete(`/api/ark-asset/admin/groups/${r.id}`);
          if (res.data.success) {
            showSuccess(t('已删除'));
            load(page, filters);
          } else {
            showError(res.data.message);
          }
        } catch {
          showError(t('删除失败'));
        }
      },
    });
  };

  const columns = [
    { title: 'ID', dataIndex: 'id', width: 70 },
    {
      title: t('名称'),
      dataIndex: 'name',
      render: (v, r) => (
        <Space>
          <span>{v || r.upstream_group_id}</span>
          {r.source === 'legacy' && legacyTag(t)}
        </Space>
      ),
    },
    {
      title: t('用户'),
      dataIndex: 'user_id',
      width: 90,
      render: (v) => (v === 0 ? t('平台/旧版') : v),
    },
    { title: t('类型'), dataIndex: 'group_type', width: 110 },
    { title: t('来源'), dataIndex: 'source', width: 90 },
    { title: t('上游 ID'), dataIndex: 'upstream_group_id', width: 200 },
    {
      title: t('创建时间'),
      dataIndex: 'created_at',
      width: 160,
      render: (v) => (v ? new Date(v * 1000).toLocaleString() : '-'),
    },
    {
      title: t('操作'),
      key: 'ops',
      width: 200,
      render: (_, r) => (
        <Space>
          {r.user_id > 0 && (
            <Button size='small' onClick={() => setPermUser(r.user_id)}>
              {t('用户权限')}
            </Button>
          )}
          <Button
            size='small'
            type='danger'
            theme='borderless'
            onClick={() => deleteRow(r)}
          >
            {t('删除')}
          </Button>
        </Space>
      ),
    },
  ];

  return (
    <div>
      <Space style={{ marginBottom: 12 }} wrap>
        <Input
          placeholder={t('用户 ID')}
          value={filters.user_id}
          onChange={(v) => setFilters({ ...filters, user_id: v })}
          style={{ width: 110 }}
        />
        <Select
          value={filters.type}
          onChange={(v) => setFilters({ ...filters, type: v })}
          style={{ width: 150 }}
          optionList={[
            { label: t('全部类型'), value: '' },
            { label: 'AIGC', value: 'AIGC' },
            { label: 'LivenessFace', value: 'LivenessFace' },
          ]}
        />
        <Select
          value={filters.source}
          onChange={(v) => setFilters({ ...filters, source: v })}
          style={{ width: 170 }}
          optionList={SOURCE_OPTIONS(t)}
        />
        <Input
          placeholder={t('名称搜索')}
          value={filters.keyword}
          onChange={(v) => setFilters({ ...filters, keyword: v })}
          style={{ width: 160 }}
        />
        <Button type='primary' onClick={() => load(1, filters)}>
          {t('查询')}
        </Button>
      </Space>
      <Table
        columns={columns}
        dataSource={rows}
        pagination={false}
        size='small'
        rowKey='id'
        loading={loading}
      />
      <div style={{ marginTop: 12, textAlign: 'right' }}>
        <Pagination
          total={total}
          pageSize={pageSize}
          currentPage={page}
          onPageChange={(p) => {
            setPage(p);
            load(p, filters);
          }}
        />
      </div>
      {permUser && (
        <ArkAssetPermissionModal
          userId={permUser}
          visible={!!permUser}
          onClose={() => setPermUser(null)}
        />
      )}
    </div>
  );
}

function AdminAssets({ t }) {
  const {
    rows,
    total,
    page,
    setPage,
    loading,
    filters,
    setFilters,
    load,
    pageSize,
  } = useAdminList('assets');
  const [permUser, setPermUser] = useState(null);

  const deleteRow = (r) => {
    Modal.confirm({
      title: t('删除素材'),
      content: t('将同时删除上游素材，确认删除？'),
      okType: 'danger',
      onOk: async () => {
        try {
          const res = await API.delete(`/api/ark-asset/admin/assets/${r.id}`);
          if (res.data.success) {
            showSuccess(t('已删除'));
            load(page, filters);
          } else {
            showError(res.data.message);
          }
        } catch {
          showError(t('删除失败'));
        }
      },
    });
  };

  const columns = [
    { title: 'ID', dataIndex: 'id', width: 70 },
    { title: t('名称'), dataIndex: 'name' },
    { title: t('用户'), dataIndex: 'user_id', width: 80 },
    { title: t('类型'), dataIndex: 'asset_type', width: 80 },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 100,
      render: (v, r) =>
        v === 'Failed' ? (
          <Tooltip content={r.fail_message || r.fail_code}>
            <Tag color='red' size='small'>
              {t('失败')}
            </Tag>
          </Tooltip>
        ) : v === 'Active' ? (
          <Tag color='green' size='small'>
            {t('可用')}
          </Tag>
        ) : (
          <Tag color='blue' size='small'>
            {v}
          </Tag>
        ),
    },
    { title: t('来源'), dataIndex: 'source', width: 90 },
    {
      title: t('最后使用'),
      dataIndex: 'last_used_at',
      width: 160,
      render: (v) => (v ? new Date(v * 1000).toLocaleString() : '-'),
    },
    {
      title: t('操作'),
      key: 'ops',
      width: 200,
      render: (_, r) => (
        <Space>
          {r.user_id > 0 && (
            <Button size='small' onClick={() => setPermUser(r.user_id)}>
              {t('用户权限')}
            </Button>
          )}
          <Button
            size='small'
            type='danger'
            theme='borderless'
            onClick={() => deleteRow(r)}
          >
            {t('删除')}
          </Button>
        </Space>
      ),
    },
  ];

  return (
    <div>
      <Space style={{ marginBottom: 12 }} wrap>
        <Input
          placeholder={t('用户 ID')}
          value={filters.user_id}
          onChange={(v) => setFilters({ ...filters, user_id: v })}
          style={{ width: 110 }}
        />
        <Select
          value={filters.type}
          onChange={(v) => setFilters({ ...filters, type: v })}
          style={{ width: 120 }}
          optionList={[
            { label: t('全部类型'), value: '' },
            { label: t('图片'), value: 'Image' },
            { label: t('视频'), value: 'Video' },
            { label: t('音频'), value: 'Audio' },
          ]}
        />
        <Select
          value={filters.source}
          onChange={(v) => setFilters({ ...filters, source: v })}
          style={{ width: 170 }}
          optionList={SOURCE_OPTIONS(t)}
        />
        <Select
          value={filters.status}
          onChange={(v) => setFilters({ ...filters, status: v })}
          style={{ width: 130 }}
          optionList={[
            { label: t('全部状态'), value: '' },
            { label: t('可用'), value: 'Active' },
            { label: t('处理中'), value: 'Processing' },
            { label: t('失败'), value: 'Failed' },
          ]}
        />
        <Input
          placeholder={t('名称搜索')}
          value={filters.keyword}
          onChange={(v) => setFilters({ ...filters, keyword: v })}
          style={{ width: 160 }}
        />
        <Button type='primary' onClick={() => load(1, filters)}>
          {t('查询')}
        </Button>
      </Space>
      <Table
        columns={columns}
        dataSource={rows}
        pagination={false}
        size='small'
        rowKey='id'
        loading={loading}
      />
      <div style={{ marginTop: 12, textAlign: 'right' }}>
        <Pagination
          total={total}
          pageSize={pageSize}
          currentPage={page}
          onPageChange={(p) => {
            setPage(p);
            load(p, filters);
          }}
        />
      </div>
      {permUser && (
        <ArkAssetPermissionModal
          userId={permUser}
          visible={!!permUser}
          onClose={() => setPermUser(null)}
        />
      )}
    </div>
  );
}

export default ArkAssetsAdmin;
