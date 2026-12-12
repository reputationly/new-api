import React, { useEffect, useState, useMemo } from 'react';
import {
  Button,
  Checkbox,
  Modal,
  Radio,
  RadioGroup,
  Select,
  Space,
  Spin,
  Tag,
  TextArea,
  Typography,
  Upload,
} from '@douyinfe/semi-ui';
import { IconUpload } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../helpers';
import {
  validateAssetFileBasic,
  validateAssetFileMedia,
  guessAssetTypeFromUrl,
  priceHint,
  ARK_ASSET_MAX_FILES,
  ARK_SUPPORTED_FORMATS_HINT,
} from '../../helpers/arkAsset';

const { Text } = Typography;

// 上传素材弹窗：本地文件（拖拽多选）/ 公网链接两种模式，前端校验与后端白名单一致。
const ArkUploadModal = ({ visible, onClose, onDone, status }) => {
  const { t } = useTranslation();
  const [groups, setGroups] = useState([]);
  const [groupId, setGroupId] = useState('');
  const [newGroupName, setNewGroupName] = useState('');
  const [mode, setMode] = useState('file');
  const [fileList, setFileList] = useState([]); // {file, type, error, status, message, id}
  const [linksText, setLinksText] = useState('');
  const [linkType, setLinkType] = useState('');
  const [agreed, setAgreed] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [linkResults, setLinkResults] = useState([]);

  useEffect(() => {
    if (!visible) return;
    (async () => {
      const res = await API.get(
        '/api/ark-asset/self/groups?type=AIGC&p=1&page_size=100',
      );
      if (res.data.success) {
        const items = (res.data.data.items || []).filter(
          (g) => g.source !== 'auto',
        );
        setGroups(items);
        if (items.length > 0) setGroupId(items[0].upstream_group_id);
      }
    })();
  }, [visible]);

  const addFiles = async (files) => {
    const arr = Array.from(files).slice(
      0,
      ARK_ASSET_MAX_FILES - fileList.length,
    );
    if (
      fileList.length + arr.length >= ARK_ASSET_MAX_FILES &&
      files.length > arr.length
    ) {
      showError(t('一次最多上传 10 个文件'));
    }
    const next = [...fileList];
    for (const f of arr) {
      const basic = validateAssetFileBasic(f.name, f.size);
      let error = basic.error;
      if (!error) {
        error = await validateAssetFileMedia(f, basic.type);
      }
      next.push({
        file: f,
        type: basic.type,
        error,
        status: error ? 'failed' : 'pending',
        message: error,
      });
    }
    setFileList(next);
  };

  const links = useMemo(
    () =>
      linksText
        .split('\n')
        .map((s) => s.trim())
        .filter(Boolean),
    [linksText],
  );

  const linkValidation = useMemo(
    () =>
      links.map((u) => {
        const guessed = guessAssetTypeFromUrl(u);
        const type = linkType || guessed;
        if (!/^https?:\/\//i.test(u))
          return { url: u, error: t('必须为 http(s) 链接') };
        if (!type) return { url: u, error: t('无法识别素材类型，请指定类型') };
        return { url: u, error: '', type };
      }),
    [links, linkType],
  );

  const validFileCount = fileList.filter((f) => !f.error).length;
  const validLinkCount = linkValidation.filter((l) => !l.error).length;
  const itemCount = mode === 'file' ? validFileCount : validLinkCount;

  const fee = useMemo(() => {
    if (!status?.prices) return '';
    return priceHint(
      itemCount,
      status.prices.create_asset,
      status.prices.group_ratio,
    );
  }, [itemCount, status]);

  const doUploadFiles = async () => {
    const valid = fileList.filter((f) => !f.error);
    if (valid.length === 0) {
      showError(t('没有可上传的文件'));
      return;
    }
    setUploading(true);
    const form = new FormData();
    form.append('group_id', groupId);
    valid.forEach((f) => form.append('file', f.file));
    try {
      const res = await API.post('/api/ark-asset/self/assets/upload', form, {
        headers: { 'Content-Type': 'multipart/form-data' },
      });
      if (res.data.success) {
        const items = res.data.data.items || [];
        const errs = items.filter((i) => i.Code);
        const oks = items.filter((i) => !i.Code);
        setFileList((prev) =>
          prev.map((f) => {
            if (f.error) return f;
            const hit = items.find((i) => i.File === f.file.name);
            if (!hit) return { ...f, status: 'done' };
            return hit.Code
              ? { ...f, status: 'failed', message: hit.Message }
              : { ...f, status: 'done', id: hit.Id };
          }),
        );
        if (errs.length > 0) {
          showError(t('部分文件入库失败'));
        } else {
          showSuccess(t('上传完成'));
        }
        if (oks.length > 0) onDone && onDone();
      } else {
        showError(res.data.message);
      }
    } catch (e) {
      showError(t('上传失败'));
    } finally {
      setUploading(false);
    }
  };

  const doUploadLinks = async () => {
    const valid = linkValidation.filter((l) => !l.error);
    if (valid.length === 0) {
      showError(t('没有可入库的链接'));
      return;
    }
    setUploading(true);
    try {
      const res = await API.post('/api/ark-asset/self/assets', {
        group_id: groupId,
        urls: valid.map((l) => l.url),
        asset_type: linkType || undefined,
      });
      if (res.data.success) {
        setLinkResults(res.data.data.items || []);
        const errs = (res.data.data.items || []).filter((i) => i.code);
        if (errs.length > 0) {
          showError(t('部分链接入库失败'));
        } else {
          showSuccess(t('入库完成'));
        }
        onDone && onDone();
      } else {
        showError(res.data.message);
      }
    } catch {
      showError(t('入库失败'));
    } finally {
      setUploading(false);
    }
  };

  const createGroupInline = async () => {
    if (!newGroupName.trim()) return;
    const res = await API.post('/api/ark-asset/self/groups', {
      name: newGroupName.trim(),
      description: '',
    });
    if (res.data.success) {
      showSuccess(t('创建成功'));
      setNewGroupName('');
      const list = await API.get(
        '/api/ark-asset/self/groups?type=AIGC&p=1&page_size=100',
      );
      if (list.data.success) {
        const items = (list.data.data.items || []).filter(
          (g) => g.source !== 'auto',
        );
        setGroups(items);
        setGroupId(res.data.data.id);
      }
    } else {
      showError(res.data.message);
    }
  };

  const canSubmit = agreed && !uploading && groupId && itemCount > 0;

  return (
    <Modal
      title={t('上传素材')}
      visible={visible}
      onCancel={onClose}
      width={680}
      footer={
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            width: '100%',
          }}
        >
          <Text size='small' type='tertiary'>
            {fee}
          </Text>
          <Space>
            <Button onClick={onClose}>{t('关闭')}</Button>
            <Button
              type='primary'
              disabled={!canSubmit}
              loading={uploading}
              onClick={mode === 'file' ? doUploadFiles : doUploadLinks}
            >
              {t('开始入库')}
            </Button>
          </Space>
        </div>
      }
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        <div>
          <Text strong>{t('素材组')}</Text>
          <Space style={{ marginTop: 8, display: 'flex' }}>
            <Select
              value={groupId}
              onChange={setGroupId}
              style={{ width: 280 }}
              placeholder={t('选择素材组')}
              optionList={groups.map((g) => ({
                label: g.name || g.upstream_group_id,
                value: g.upstream_group_id,
              }))}
            />
            <input
              style={{
                padding: '4px 8px',
                border: '1px solid var(--semi-color-border)',
                borderRadius: 6,
                width: 140,
              }}
              placeholder={t('新建组名')}
              value={newGroupName}
              onChange={(e) => setNewGroupName(e.target.value)}
            />
            <Button
              size='small'
              disabled={!newGroupName.trim()}
              onClick={createGroupInline}
            >
              {t('新建')}
            </Button>
          </Space>
        </div>

        <RadioGroup
          type='button'
          value={mode}
          onChange={(e) => setMode(e.target.value)}
        >
          <Radio value='file'>{t('本地文件')}</Radio>
          <Radio value='link'>{t('公网链接')}</Radio>
        </RadioGroup>

        {mode === 'file' ? (
          <>
            <Upload
              draggable
              multiple
              action=''
              beforeUpload={({ files }) => {
                addFiles(files);
                return false;
              }}
              fileList={[]}
              dragMainText={t('点击或拖拽文件到此处')}
              dragSubText={ARK_SUPPORTED_FORMATS_HINT + t('；单次最多 10 个')}
            >
              <IconUpload size='extra-large' />
            </Upload>
            {fileList.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                {fileList.map((f, i) => (
                  <div
                    key={i}
                    style={{ display: 'flex', alignItems: 'center', gap: 8 }}
                  >
                    <Text
                      size='small'
                      style={{
                        flex: 1,
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      {f.file.name}
                    </Text>
                    <Tag size='small'>{f.type || '?'}</Tag>
                    {f.status === 'done' && (
                      <Tag color='green' size='small'>
                        {t('完成')}
                      </Tag>
                    )}
                    {f.status === 'failed' && (
                      <Tag color='red' size='small'>
                        {f.message || t('失败')}
                      </Tag>
                    )}
                    <Button
                      size='small'
                      theme='borderless'
                      onClick={() =>
                        setFileList((prev) => prev.filter((_, j) => j !== i))
                      }
                    >
                      {t('移除')}
                    </Button>
                  </div>
                ))}
              </div>
            )}
          </>
        ) : (
          <>
            <TextArea
              autosize
              rows={5}
              placeholder={t('每行一个公网链接')}
              value={linksText}
              onChange={setLinksText}
            />
            <Space>
              <Text size='small'>{t('素材类型（可选）')}：</Text>
              <Select
                value={linkType}
                onChange={setLinkType}
                style={{ width: 160 }}
                showClear
                placeholder={t('按扩展名推断')}
                optionList={[
                  { label: t('图片'), value: 'Image' },
                  { label: t('视频'), value: 'Video' },
                  { label: t('音频'), value: 'Audio' },
                ]}
              />
            </Space>
            {linkValidation.some((l) => l.error) && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                {linkValidation
                  .filter((l) => l.error)
                  .map((l, i) => (
                    <Text key={i} size='small' type='danger'>
                      {l.url}：{l.error}
                    </Text>
                  ))}
              </div>
            )}
            {linkResults.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                {linkResults.map((r, i) => (
                  <Text
                    key={i}
                    size='small'
                    type={r.code ? 'danger' : 'success'}
                  >
                    {r.url}：{r.code ? r.message : t('已入库')}
                  </Text>
                ))}
              </div>
            )}
          </>
        )}

        <Checkbox
          checked={agreed}
          onChange={(e) => setAgreed(e.target.checked)}
        >
          {t('我确认拥有素材的合法使用权，且素材为虚拟人像或已获本人授权')}
        </Checkbox>
      </div>
    </Modal>
  );
};

export default ArkUploadModal;
