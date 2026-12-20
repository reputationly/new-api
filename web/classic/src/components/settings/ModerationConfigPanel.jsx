import React, { useEffect, useState } from 'react';
import { Card, Spin } from '@douyinfe/semi-ui';
import { API, showError, toBoolean } from '../../helpers';
import SettingsSensitiveWords from '../../pages/Setting/Operation/SettingsSensitiveWords';
import SettingsModeration from '../../pages/Setting/Operation/SettingsModeration';
import SettingsModerationPolicy from '../../pages/Setting/Operation/SettingsModerationPolicy';
import SettingsModerationObs from '../../pages/Setting/Storage/SettingsModerationObs';

// 内容审核配置从「运营设置 / 媒体存储」迁到这里，原页面不再保留第二套可写入口。
// 加载 / 保存仍然走现有的 /api/option/（RootAuth），字段名与后端完全一致。
const BOOLEAN_KEYS = new Set([
  'moderation.keyword_enabled',
  'moderation.fail_open',
  'CheckSensitiveEnabled',
  'CheckSensitiveOnPromptEnabled',
  'moderation_storage.enabled',
]);

const DEFAULT_OPTIONS = {
  'moderation.mode': 'off',
  'moderation.input_media_mode': '',
  'moderation.output_mode': 'off',
  'moderation.keyword_enabled': true,
  'moderation.keyword_mode': '',
  'moderation.fail_open': true,
  'moderation.model_filter': '',
  'moderation.endpoints': '',
  'moderation.policies': '',
  'moderation.default_policy': '',
  'moderation.group_policies': '',
  'moderation.channel_policies': '',
  'moderation.log_pass_sample_rate': 0.01,
  'moderation.log_queue_size': 2048,
  'moderation.retention_block_days': 180,
  'moderation.retention_pass_days': 3,
  CheckSensitiveEnabled: false,
  CheckSensitiveOnPromptEnabled: false,
  SensitiveWords: '',
  SensitiveRefusalText: '',
  'moderation_storage.enabled': false,
  'moderation_storage.endpoint': '',
  'moderation_storage.region': '',
  'moderation_storage.bucket': '',
  'moderation_storage.access_key_id': '',
  'moderation_storage.secret_access_key': '',
  'moderation_storage.signed_url_ttl_hours': '1',
  'moderation_storage.max_object_size_mb': '200',
};

const isModerationOption = (key) =>
  key.startsWith('moderation.') ||
  key.startsWith('moderation_storage.') ||
  [
    'CheckSensitiveEnabled',
    'CheckSensitiveOnPromptEnabled',
    'SensitiveWords',
    'SensitiveRefusalText',
  ].includes(key);

export default function ModerationConfigPanel() {
  const [inputs, setInputs] = useState(DEFAULT_OPTIONS);
  const [loading, setLoading] = useState(false);

  const getOptions = async () => {
    const res = await API.get('/api/option/');
    const { success, message, data } = res.data;
    if (!success) {
      showError(message);
      return;
    }
    const next = { ...DEFAULT_OPTIONS };
    data.forEach((item) => {
      if (!isModerationOption(item.key)) return;
      next[item.key] = BOOLEAN_KEYS.has(item.key)
        ? toBoolean(item.value)
        : item.value;
    });
    setInputs(next);
  };

  async function onRefresh() {
    try {
      setLoading(true);
      await getOptions();
    } catch (e) {
      showError('刷新失败');
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    onRefresh();
  }, []);

  return (
    <Spin spinning={loading} size='large'>
      <Card style={{ marginTop: '10px' }}>
        <SettingsSensitiveWords options={inputs} refresh={onRefresh} />
      </Card>
      <Card style={{ marginTop: '10px' }}>
        <SettingsModeration options={inputs} refresh={onRefresh} />
      </Card>
      <SettingsModerationPolicy options={inputs} refresh={onRefresh} />
      <Card style={{ marginTop: '10px' }}>
        <SettingsModerationObs options={inputs} refresh={onRefresh} />
      </Card>
    </Spin>
  );
}
