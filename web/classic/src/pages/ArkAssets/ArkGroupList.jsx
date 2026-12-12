import React, { useEffect, useState, useCallback } from 'react';
import {
  Button,
  Card,
  Empty,
  Input,
  Modal,
  Pagination,
  Space,
  Spin,
  Table,
  Tag,
  Tooltip,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../helpers';
import { autoAssetRetentionHint } from '../../helpers/arkAsset';
import ArkGroupDetailDrawer from './ArkGroupDetailDrawer';

const { Text } = Typography;

// 素材组列表（虚拟人像/真人素材/自动入库三个页签共用）。
const ArkGroupList = ({
  type,
  source,
  readOnly,
  canWrite,
  onRefresh,
  status,
  autoTab,
}) => {
  const { t } = useTranslation();
  const [groups, setGroups] = useState([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [keyword, setKeyword] = useState('');
  const [loading, setLoading] = useState(true);
  const [detail, setDetail] = useState(null);
  const pageSize = 12;

  const load = useCallback(
    async (p = page, kw = keyword) => {
      setLoading(true);
      try {
        let url = `/api/ark-asset/self/groups?type=${type}&p=${p}&page_size=${pageSize}`;
        if (source) url += `&source=${source}`;
        if (kw) url += `&keyword=${encodeURIComponent(kw)}`;
        const res = await API.get(url);
        if (res.data.success) {
          setGroups(res.data.data.items || []);
          setTotal(res.data.data.total || 0);
        } else {
          showError(res.data.message);
        }
      } catch {
        showError(t('加载失败'));
      } finally {
        setLoading(false);
      }
    },
    [page, keyword, type, source],
  );

  useEffect(() => {
    load(1, keyword);
    setPage(1);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [type, source]);

  const deleteGroup = (g) => {
    Modal.confirm({
      title: t('删除素材组'),
      content:
        t('删除后无法恢复，引用它的生成请求会失败。确认删除「') +
        g.name +
        t('」？'),
      okType: 'danger',
      onOk: async () => {
        try {
          const res = await API.delete(
            `/api/ark-asset/self/groups/${g.upstream_group_id}`,
          );
          if (res.data.success) {
            showSuccess(t('已删除'));
            load(page, keyword);
            onRefresh && onRefresh();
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
    {
      title: t('名称'),
      dataIndex: 'name',
      render: (v, r) => (
        <a onClick={() => setDetail(r)} style={{ cursor: 'pointer' }}>
          {v || r.upstream_group_id}
        </a>
      ),
    },
    {
      title: t('素材数'),
      dataIndex: 'asset_count',
      width: 110,
      render: (v, r) => (
        <span>
          {v}
          {r.processing_count > 0 && (
            <Tooltip content={t('处理中')}>
              <Tag size='small' color='blue' style={{ marginLeft: 4 }}>
                {r.processing_count}
              </Tag>
            </Tooltip>
          )}
        </span>
      ),
    },
    {
      title: t('来源'),
      dataIndex: 'source',
      width: 100,
      render: (v) => {
        const map = {
          api: t('手动'),
          auto: t('自动入库'),
          liveness: t('真人认证'),
          legacy: t('旧版'),
        };
        return <Tag size='small'>{map[v] || v}</Tag>;
      },
    },
    {
      title: t('创建时间'),
      dataIndex: 'created_at',
      width: 170,
      render: (v) => (v ? new Date(v * 1000).toLocaleString() : '-'),
    },
    ...(autoTab
      ? [
          {
            title: t('存活'),
            key: 'retention',
            render: (_, r) => (
              <Text size='small' type='tertiary'>
                {r.asset_count > 0
                  ? autoAssetRetentionHint(r.last_used_at || r.created_at, 7)
                  : t('暂无素材')}
              </Text>
            ),
          },
        ]
      : []),
    {
      title: t('操作'),
      key: 'ops',
      width: 150,
      render: (_, r) => (
        <Space>
          <Button size='small' onClick={() => setDetail(r)}>
            {t('查看')}
          </Button>
          {!readOnly && (
            <Button
              size='small'
              type='danger'
              theme='borderless'
              onClick={() => deleteGroup(r)}
            >
              {t('删除')}
            </Button>
          )}
        </Space>
      ),
    },
  ];

  return (
    <Spin spinning={loading}>
      <div style={{ display: 'flex', gap: 8, marginBottom: 12 }}>
        <Input
          placeholder={t('按名称搜索')}
          value={keyword}
          onChange={(v) => setKeyword(v)}
          style={{ width: 220 }}
          showClear
          onEnterPress={() => load(1, keyword)}
        />
        <Button onClick={() => load(1, keyword)}>{t('搜索')}</Button>
      </div>
      {groups.length === 0 && !loading ? (
        <Empty
          description={autoTab ? t('暂无自动入库素材组') : t('暂无素材组')}
        />
      ) : (
        <Table
          columns={columns}
          dataSource={groups}
          pagination={false}
          size='small'
          rowKey='id'
        />
      )}
      {total > pageSize && (
        <div style={{ marginTop: 12, textAlign: 'right' }}>
          <Pagination
            total={total}
            pageSize={pageSize}
            currentPage={page}
            onPageChange={(p) => {
              setPage(p);
              load(p, keyword);
            }}
          />
        </div>
      )}
      {detail && (
        <ArkGroupDetailDrawer
          group={detail}
          visible={!!detail}
          onClose={() => setDetail(null)}
          readOnly={readOnly}
          canWrite={canWrite}
          onChanged={() => {
            load(page, keyword);
            onRefresh && onRefresh();
          }}
        />
      )}
    </Spin>
  );
};

export default ArkGroupList;
