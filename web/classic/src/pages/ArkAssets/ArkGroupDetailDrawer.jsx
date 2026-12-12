import React, { useEffect, useState, useCallback, useRef } from 'react';
import {
  Button,
  Input,
  Modal,
  Pagination,
  SideSheet,
  Space,
  Spin,
  Tag,
  Tooltip,
  Typography,
  Empty,
  Select,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../helpers';

const { Text } = Typography;

// 素材组详情抽屉：缩略图网格 + 改名 + 复制 asset:// + 删除。
const ArkGroupDetailDrawer = ({
  group,
  visible,
  onClose,
  readOnly,
  canWrite,
  onChanged,
}) => {
  const { t } = useTranslation();
  const [assets, setAssets] = useState([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [statusFilter, setStatusFilter] = useState('');
  const [loading, setLoading] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [newName, setNewName] = useState(group.name || '');
  const timerRef = useRef(null);
  const pageSize = 24;

  const hasProcessing = assets.some((a) => a.Status === 'Processing');

  const load = useCallback(
    async (p = page, st = statusFilter) => {
      setLoading(true);
      try {
        let url = `/api/ark-asset/self/groups/${group.upstream_group_id}/assets?p=${p}&page_size=${pageSize}`;
        if (st) url += `&status=${st}`;
        const res = await API.get(url);
        if (res.data.success) {
          setAssets(res.data.data.Items || []);
          setTotal(res.data.data.TotalCount || 0);
        } else {
          showError(res.data.message);
        }
      } catch {
        showError(t('加载失败'));
      } finally {
        setLoading(false);
      }
    },
    [page, statusFilter, group.upstream_group_id],
  );

  useEffect(() => {
    if (visible) load(1, statusFilter);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visible, statusFilter]);

  // Processing 每 3s 自动刷新。
  useEffect(() => {
    if (visible && hasProcessing) {
      timerRef.current = setTimeout(() => load(page, statusFilter), 3000);
      return () => clearTimeout(timerRef.current);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visible, hasProcessing, assets, page, statusFilter]);

  const copyAssetRef = async (a) => {
    const text = `asset://${a.Id}`;
    try {
      await navigator.clipboard.writeText(text);
      showSuccess(t('已复制'));
    } catch {
      showError(t('复制失败'));
    }
  };

  const doRename = async () => {
    const res = await API.put(
      `/api/ark-asset/self/groups/${group.upstream_group_id}`,
      {
        name: newName,
        description: '',
      },
    );
    if (res.data.success) {
      showSuccess(t('已改名'));
      setRenaming(false);
      onChanged && onChanged();
    } else {
      showError(res.data.message);
    }
  };

  const deleteAsset = (a) => {
    Modal.confirm({
      title: t('删除素材'),
      content: t('删除后无法恢复，引用它的生成请求会失败。确认删除？'),
      okType: 'danger',
      onOk: async () => {
        try {
          const res = await API.delete(`/api/ark-asset/self/assets/${a.Id}`);
          if (res.data.success) {
            showSuccess(t('已删除'));
            load(page, statusFilter);
            onChanged && onChanged();
          } else {
            showError(res.data.message);
          }
        } catch {
          showError(t('删除失败'));
        }
      },
    });
  };

  const assetUrl = (a) => {
    // 上游返回里的临时 URL（不同版本字段名兼容）。
    return (
      a.URL || a.Url || a.DownloadURL || a.ImageUrl || a.ThumbnailURL || ''
    );
  };

  const statusBadge = (a) => {
    if (a.Status === 'Active')
      return (
        <Tag color='green' size='small'>
          ✓ {t('可用')}
        </Tag>
      );
    if (a.Status === 'Processing')
      return (
        <Tag color='blue' size='small'>
          <Spin size='small' style={{ marginRight: 2 }} /> {t('处理中')}
        </Tag>
      );
    if (a.Status === 'Failed') {
      const reason = a.Error?.Message || a.Error?.Code || t('处理失败');
      return (
        <Tooltip content={reason}>
          <Tag color='red' size='small'>
            ✗ {t('失败')}
          </Tag>
        </Tooltip>
      );
    }
    return <Tag size='small'>{a.Status}</Tag>;
  };

  return (
    <SideSheet
      title={
        <Space>
          <span>{group.name || group.upstream_group_id}</span>
          {!readOnly && !renaming && (
            <Button
              size='small'
              theme='borderless'
              onClick={() => setRenaming(true)}
            >
              {t('改名')}
            </Button>
          )}
        </Space>
      }
      visible={visible}
      onCancel={onClose}
      width={720}
    >
      {renaming && (
        <Space style={{ marginBottom: 12 }}>
          <Input
            value={newName}
            onChange={setNewName}
            maxLength={64}
            style={{ width: 240 }}
          />
          <Button type='primary' size='small' onClick={doRename}>
            {t('保存')}
          </Button>
          <Button size='small' onClick={() => setRenaming(false)}>
            {t('取消')}
          </Button>
        </Space>
      )}
      <div style={{ marginBottom: 12 }}>
        <Select
          value={statusFilter}
          onChange={(v) => {
            setStatusFilter(v);
            setPage(1);
          }}
          style={{ width: 160 }}
          optionList={[
            { label: t('全部状态'), value: '' },
            { label: t('可用'), value: 'Active' },
            { label: t('处理中'), value: 'Processing' },
            { label: t('失败'), value: 'Failed' },
          ]}
        />
      </div>
      <Spin spinning={loading}>
        {assets.length === 0 && !loading ? (
          <Empty description={t('暂无素材')} />
        ) : (
          <div
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(4, 1fr)',
              gap: 12,
            }}
          >
            {assets.map((a) => {
              const url = assetUrl(a);
              const isImage = (a.AssetType || '') === 'Image';
              return (
                <div
                  key={a.Id}
                  style={{
                    border: '1px solid var(--semi-color-border)',
                    borderRadius: 8,
                    overflow: 'hidden',
                    display: 'flex',
                    flexDirection: 'column',
                  }}
                >
                  <div
                    style={{
                      height: 110,
                      background: 'var(--semi-color-fill-0)',
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      overflow: 'hidden',
                    }}
                  >
                    {isImage && url ? (
                      <img
                        src={url}
                        alt={a.Name || a.Id}
                        style={{
                          width: '100%',
                          height: '100%',
                          objectFit: 'cover',
                        }}
                      />
                    ) : (
                      <Text type='tertiary' size='small'>
                        {a.AssetType === 'Video'
                          ? t('视频')
                          : a.AssetType === 'Audio'
                            ? t('音频')
                            : t('无预览')}
                      </Text>
                    )}
                  </div>
                  <div style={{ padding: 8 }}>
                    <div
                      style={{
                        marginBottom: 4,
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      <Text
                        size='small'
                        ellipsis={{ showTooltip: true }}
                        style={{ maxWidth: '100%' }}
                      >
                        {a.Name || a.Id}
                      </Text>
                    </div>
                    <Space style={{ marginBottom: 4 }}>{statusBadge(a)}</Space>
                    <div style={{ display: 'flex', gap: 4 }}>
                      <Button
                        size='small'
                        theme='borderless'
                        onClick={() => copyAssetRef(a)}
                      >
                        {t('复制 asset://')}
                      </Button>
                      {!readOnly && (
                        <Button
                          size='small'
                          type='danger'
                          theme='borderless'
                          onClick={() => deleteAsset(a)}
                        >
                          {t('删除')}
                        </Button>
                      )}
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
        {total > pageSize && (
          <div style={{ marginTop: 12, textAlign: 'right' }}>
            <Pagination
              total={total}
              pageSize={pageSize}
              currentPage={page}
              onPageChange={(p) => {
                setPage(p);
                load(p, statusFilter);
              }}
            />
          </div>
        )}
      </Spin>
    </SideSheet>
  );
};

export default ArkGroupDetailDrawer;
