/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import { useState, useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { Modal } from '@douyinfe/semi-ui';
import {
  API,
  getTodayEndTimestamp,
  getTodayStartTimestamp,
  isAdmin,
  showError,
  showSuccess,
  timestamp2string,
  renderQuota,
  renderNumber,
  getLogOther,
  normalizeLogPricing,
  copy,
  renderClaudeLogContent,
  renderLogContent,
  buildVideoMatrixDetailRows,
  renderAudioModelPrice,
  renderClaudeModelPrice,
  renderModelPrice,
  renderLoggedToolFX,
  renderUsageLogCatalog,
  renderTieredModelPrice,
  renderTaskBillingProcess,
} from '../../helpers';
import { ITEMS_PER_PAGE } from '../../constants';
import { LEGACY_LOG_SOURCE_RATE } from '../../helpers/quota';
import { useTableCompactMode } from '../common/useTableCompactMode';
import ParamOverrideEntry from '../../components/table/usage-logs/components/ParamOverrideEntry';
import { getEntitlementLogInfo } from '../../helpers/entitlementLog';
import { buildArkLogDetails } from '../../helpers/arkBilling';
import { parseTiersFromExpr } from '../../helpers/billingExprTerms';

// 图片与原始思考参数可能字段很多且随模型变化，统一收进一个折叠 JSON：
// 默认只占一行，管理员需要时再展开查看/复制。
const sortJsonValue = (value) => {
  if (Array.isArray(value)) {
    return value.map(sortJsonValue);
  }
  if (value && typeof value === 'object') {
    return Object.keys(value)
      .sort()
      .reduce((acc, key) => {
        acc[key] = sortJsonValue(value[key]);
        return acc;
      }, {});
  }
  return value;
};

const AdminRequestParamsJson = ({ params, t }) => (
  <details style={{ maxWidth: '720px' }}>
    <summary style={{ cursor: 'pointer', color: 'var(--semi-color-primary)' }}>
      {t('查看 JSON')}
    </summary>
    <pre
      style={{
        margin: '8px 0 0',
        padding: '10px 12px',
        maxHeight: '360px',
        overflow: 'auto',
        borderRadius: '8px',
        background: 'var(--semi-color-fill-0)',
        fontSize: '12px',
        lineHeight: 1.5,
        whiteSpace: 'pre-wrap',
        wordBreak: 'break-word',
      }}
    >
      {JSON.stringify(sortJsonValue(params), null, 2)}
    </pre>
  </details>
);

export const useLogsData = () => {
  const { t } = useTranslation();

  // Define column keys for selection
  const COLUMN_KEYS = {
    TIME: 'time',
    CHANNEL: 'channel',
    USERNAME: 'username',
    TOKEN: 'token',
    GROUP: 'group',
    TYPE: 'type',
    MODEL: 'model',
    USE_TIME: 'use_time',
    PROMPT: 'prompt',
    COMPLETION: 'completion',
    COST: 'cost',
    RETRY: 'retry',
    IP: 'ip',
    USER_AGENT: 'user_agent',
    DETAILS: 'details',
  };

  // Basic state
  const [logs, setLogs] = useState([]);
  const [expandData, setExpandData] = useState({});
  const [showStat, setShowStat] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loadingStat, setLoadingStat] = useState(false);
  const [activePage, setActivePage] = useState(1);
  const [logCount, setLogCount] = useState(0);
  const [pageSize, setPageSize] = useState(ITEMS_PER_PAGE);
  const [logType, setLogType] = useState(0);

  // Export state
  const [exporting, setExporting] = useState(false);
  const [exportProgress, setExportProgress] = useState({
    current: 0,
    total: 0,
  });

  // User and admin
  const isAdminUser = isAdmin();
  // Role-specific storage key to prevent different roles from overwriting each other
  const STORAGE_KEY = isAdminUser
    ? 'logs-table-columns-admin'
    : 'logs-table-columns-user';
  const BILLING_DISPLAY_MODE_STORAGE_KEY = isAdminUser
    ? 'logs-billing-display-mode-admin'
    : 'logs-billing-display-mode-user';

  // Statistics state
  const [stat, setStat] = useState({
    quota: 0,
    token: 0,
  });

  // Form state
  const [formApi, setFormApi] = useState(null);
  let now = new Date();
  const formInitValues = {
    username: '',
    token_name: '',
    model_name: '',
    channelIds: [], // empty = all channels
    group: '',
    request_id: '',
    // 计费来源：'' 全部 / entitlement 套餐内 / overage 超额（后端 model.applyLogBillingFilter）
    billing: '',
    dateRange: [
      timestamp2string(getTodayStartTimestamp()),
      timestamp2string(getTodayEndTimestamp()),
    ],
    logType: '0',
  };

  // Channel reference data — admin filter shows a multi-select of all channels
  // instead of asking the admin to memorise channel IDs.
  const [channels, setChannels] = useState([]);
  const loadChannels = async () => {
    try {
      const res = await API.get('/api/channel/?p=0&page_size=1000');
      const { success, data } = res.data || {};
      const items = success
        ? Array.isArray(data?.items)
          ? data.items
          : Array.isArray(data)
            ? data
            : []
        : [];
      setChannels(items.map((c) => ({ id: c.id, name: c.name || `#${c.id}` })));
    } catch (e) {
      // Filter dropdown stays empty if the lookup fails
    }
  };

  // Get default column visibility based on user role
  const getDefaultColumnVisibility = () => {
    return {
      [COLUMN_KEYS.TIME]: true,
      [COLUMN_KEYS.CHANNEL]: isAdminUser,
      [COLUMN_KEYS.USERNAME]: isAdminUser,
      [COLUMN_KEYS.TOKEN]: true,
      [COLUMN_KEYS.GROUP]: true,
      [COLUMN_KEYS.TYPE]: true,
      [COLUMN_KEYS.MODEL]: true,
      [COLUMN_KEYS.USE_TIME]: true,
      [COLUMN_KEYS.PROMPT]: true,
      [COLUMN_KEYS.COMPLETION]: true,
      [COLUMN_KEYS.COST]: true,
      [COLUMN_KEYS.RETRY]: isAdminUser,
      [COLUMN_KEYS.IP]: isAdminUser,
      [COLUMN_KEYS.USER_AGENT]: isAdminUser,
      [COLUMN_KEYS.DETAILS]: true,
    };
  };

  const getInitialVisibleColumns = () => {
    const defaults = getDefaultColumnVisibility();
    const savedColumns = localStorage.getItem(STORAGE_KEY);

    if (!savedColumns) {
      return defaults;
    }

    try {
      const parsed = JSON.parse(savedColumns);
      const merged = { ...defaults, ...parsed };

      if (!isAdminUser) {
        merged[COLUMN_KEYS.CHANNEL] = false;
        merged[COLUMN_KEYS.USERNAME] = false;
        merged[COLUMN_KEYS.RETRY] = false;
        // 管理员专属列：老用户的 localStorage 里可能存着 ip:true，这里强制覆盖。
        merged[COLUMN_KEYS.IP] = false;
        merged[COLUMN_KEYS.USER_AGENT] = false;
      }

      return merged;
    } catch (e) {
      console.error('Failed to parse saved column preferences', e);
      return defaults;
    }
  };

  const getInitialBillingDisplayMode = () => {
    const savedMode = localStorage.getItem(BILLING_DISPLAY_MODE_STORAGE_KEY);
    if (savedMode === 'price' || savedMode === 'ratio') {
      return savedMode;
    }
    return localStorage.getItem('quota_display_type') === 'TOKENS'
      ? 'ratio'
      : 'price';
  };

  // Column visibility state
  const [visibleColumns, setVisibleColumns] = useState(
    getInitialVisibleColumns,
  );
  const [showColumnSelector, setShowColumnSelector] = useState(false);
  const [billingDisplayMode, setBillingDisplayMode] = useState(
    getInitialBillingDisplayMode,
  );

  // Compact mode
  const [compactMode, setCompactMode] = useTableCompactMode('logs');

  // User info modal state
  const [showUserInfo, setShowUserInfoModal] = useState(false);
  const [userInfoData, setUserInfoData] = useState(null);

  // Channel affinity usage cache stats modal state (admin only)
  const [
    showChannelAffinityUsageCacheModal,
    setShowChannelAffinityUsageCacheModal,
  ] = useState(false);
  const [channelAffinityUsageCacheTarget, setChannelAffinityUsageCacheTarget] =
    useState(null);
  const [showParamOverrideModal, setShowParamOverrideModal] = useState(false);
  const [paramOverrideTarget, setParamOverrideTarget] = useState(null);

  // Initialize default column visibility
  const initDefaultColumns = () => {
    const defaults = getDefaultColumnVisibility();
    setVisibleColumns(defaults);
    localStorage.setItem(STORAGE_KEY, JSON.stringify(defaults));
  };

  // Handle column visibility change
  const handleColumnVisibilityChange = (columnKey, checked) => {
    const updatedColumns = { ...visibleColumns, [columnKey]: checked };
    setVisibleColumns(updatedColumns);
  };

  // Handle "Select All" checkbox
  const handleSelectAll = (checked) => {
    const allKeys = Object.keys(COLUMN_KEYS).map((key) => COLUMN_KEYS[key]);
    const updatedColumns = {};

    allKeys.forEach((key) => {
      if (
        (key === COLUMN_KEYS.CHANNEL ||
          key === COLUMN_KEYS.USERNAME ||
          key === COLUMN_KEYS.RETRY ||
          key === COLUMN_KEYS.IP ||
          key === COLUMN_KEYS.USER_AGENT) &&
        !isAdminUser
      ) {
        updatedColumns[key] = false;
      } else {
        updatedColumns[key] = checked;
      }
    });

    setVisibleColumns(updatedColumns);
  };

  // Persist column settings to the role-specific STORAGE_KEY
  useEffect(() => {
    if (Object.keys(visibleColumns).length > 0) {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(visibleColumns));
    }
  }, [visibleColumns]);

  useEffect(() => {
    localStorage.setItem(BILLING_DISPLAY_MODE_STORAGE_KEY, billingDisplayMode);
  }, [BILLING_DISPLAY_MODE_STORAGE_KEY, billingDisplayMode]);

  // 获取表单值的辅助函数，确保所有值都是字符串
  const getFormValues = () => {
    const formValues = formApi ? formApi.getValues() : {};

    let start_timestamp = timestamp2string(getTodayStartTimestamp());
    let end_timestamp = timestamp2string(getTodayEndTimestamp());

    if (
      formValues.dateRange &&
      Array.isArray(formValues.dateRange) &&
      formValues.dateRange.length === 2
    ) {
      start_timestamp = formValues.dateRange[0];
      end_timestamp = formValues.dateRange[1];
    }

    const rawIds = Array.isArray(formValues.channelIds)
      ? formValues.channelIds
      : [];
    const channelIds = rawIds
      .map((x) => Number(x))
      .filter((x) => Number.isFinite(x) && x > 0);

    return {
      username: formValues.username || '',
      token_name: formValues.token_name || '',
      model_name: formValues.model_name || '',
      start_timestamp,
      end_timestamp,
      channelIds, // empty array = all channels
      group: formValues.group || '',
      request_id: formValues.request_id || '',
      billing: formValues.billing || '',
      logType: formValues.logType ? parseInt(formValues.logType) : 0,
    };
  };

  // Build the repeated channel_ids query string (`&channel_ids=1&channel_ids=2`)
  // used by both the stat and list endpoints. Empty array → empty string.
  const channelIdsQueryString = (channelIds) =>
    (channelIds || []).map((id) => `&channel_ids=${id}`).join('');

  // Statistics functions
  const getLogSelfStat = async () => {
    const {
      token_name,
      model_name,
      start_timestamp,
      end_timestamp,
      group,
      request_id,
      billing,
      logType: formLogType,
    } = getFormValues();
    const currentLogType = formLogType !== undefined ? formLogType : logType;
    let localStartTimestamp = Date.parse(start_timestamp) / 1000;
    let localEndTimestamp = Date.parse(end_timestamp) / 1000;
    let url = `/api/log/self/stat?type=${currentLogType}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}&group=${group}&request_id=${request_id}&billing=${billing}`;
    url = encodeURI(url);
    let res = await API.get(url);
    const { success, message, data } = res.data;
    if (success) {
      setStat(data);
    } else {
      showError(message);
    }
  };

  const getLogStat = async () => {
    const {
      username,
      token_name,
      model_name,
      start_timestamp,
      end_timestamp,
      channelIds,
      group,
      request_id,
      billing,
      logType: formLogType,
    } = getFormValues();
    const currentLogType = formLogType !== undefined ? formLogType : logType;
    let localStartTimestamp = Date.parse(start_timestamp) / 1000;
    let localEndTimestamp = Date.parse(end_timestamp) / 1000;
    let url = `/api/log/stat?type=${currentLogType}&username=${username}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}${channelIdsQueryString(channelIds)}&group=${group}&request_id=${request_id}&billing=${billing}`;
    url = encodeURI(url);
    let res = await API.get(url);
    const { success, message, data } = res.data;
    if (success) {
      setStat(data);
    } else {
      showError(message);
    }
  };

  const handleEyeClick = async () => {
    if (loadingStat) {
      return;
    }
    setLoadingStat(true);
    if (isAdminUser) {
      await getLogStat();
    } else {
      await getLogSelfStat();
    }
    setShowStat(true);
    setLoadingStat(false);
  };

  // User info function
  const showUserInfoFunc = async (userId) => {
    if (!isAdminUser) {
      return;
    }
    const res = await API.get(`/api/user/${userId}`);
    const { success, message, data } = res.data;
    if (success) {
      setUserInfoData(data);
      setShowUserInfoModal(true);
    } else {
      showError(message);
    }
  };

  const openChannelAffinityUsageCacheModal = (affinity) => {
    const a = affinity || {};
    setChannelAffinityUsageCacheTarget({
      rule_name: a.rule_name || a.reason || '',
      using_group: a.using_group || '',
      key_hint: a.key_hint || '',
      key_fp: a.key_fp || '',
    });
    setShowChannelAffinityUsageCacheModal(true);
  };

  const openParamOverrideModal = (log, other) => {
    const lines = Array.isArray(other?.po) ? other.po.filter(Boolean) : [];
    if (lines.length === 0) {
      return;
    }
    setParamOverrideTarget({
      lines,
      modelName: log?.model_name || '',
      requestId: log?.request_id || '',
      requestPath: other?.request_path || '',
    });
    setShowParamOverrideModal(true);
  };

  // Format logs data
  const setLogsFormat = (logs) => {
    const requestConversionDisplayValue = (conversionChain) => {
      const chain = Array.isArray(conversionChain)
        ? conversionChain.filter(Boolean)
        : [];
      if (chain.length <= 1) {
        return t('原生格式');
      }
      return `${chain.join(' -> ')}`;
    };

    let expandDatesLocal = {};
    for (let i = 0; i < logs.length; i++) {
      logs[i].timestamp2string = timestamp2string(logs[i].created_at);
      logs[i].key = logs[i].id;
      // 定价字段统一在这里换算成人民币：后面所有渲染函数只处理人民币一种口径。
      // 历史日志（含 V1 期）是美元口径，见 normalizeLogPricing 的注释。
      let other = normalizeLogPricing(getLogOther(logs[i].other));
      const pricingDetail = logs[i].pricing_detail;
      const adminRequestParams = isAdminUser
        ? other?.admin_info?.request_params
        : null;
      let expandDataLocal = [];
      if (logs[i].type === 2 && other?.estimatedLegacyFX && !pricingDetail) {
        expandDataLocal.push({
          key: t('历史汇率'),
          // 汇率从常量插值：别在文案里再写死一次，否则改常量后标签会说谎。
          value: t('估算（1 USD = {{rate}} CNY）', {
            rate: LEGACY_LOG_SOURCE_RATE,
          }),
        });
      }
      // 视频计费矩阵自带一套展开行（对齐供应商账单），并屏蔽通用的
      // 「日志详情 / 计费过程」——那两行按 model_ratio 展示，而 model_ratio
      // 在这条路上只是预扣锚点、没参与最终扣费。与 tiered_expr 同一套处理方式。
      const isVideoMatrix = !!other?.video_price_mode;

      if (
        isAdminUser &&
        (logs[i].type === 0 || logs[i].type === 2 || logs[i].type === 6)
      ) {
        expandDataLocal.push({
          key: t('渠道信息'),
          value: `${logs[i].channel} - ${logs[i].channel_name || '[未知]'}`,
        });
      }
      if (logs[i].request_id) {
        expandDataLocal.push({
          key: t('Request ID'),
          value: logs[i].request_id,
        });
      }
      if (other?.ws || other?.audio) {
        expandDataLocal.push({
          key: t('语音输入'),
          value: other.audio_input,
        });
        expandDataLocal.push({
          key: t('语音输出'),
          value: other.audio_output,
        });
        expandDataLocal.push({
          key: t('文字输入'),
          value: other.text_input,
        });
        expandDataLocal.push({
          key: t('文字输出'),
          value: other.text_output,
        });
      }
      if (other?.cache_tokens > 0) {
        expandDataLocal.push({
          key: t('缓存命中 Tokens'),
          value: other.cache_tokens,
        });
      }
      if (other?.cache_creation_tokens > 0) {
        expandDataLocal.push({
          key: t('缓存创建 Tokens'),
          value: other.cache_creation_tokens,
        });
      }
      if (logs[i].type === 2) {
        if (
          !pricingDetail &&
          other?.billing_mode !== 'tiered_expr' &&
          !isVideoMatrix
        ) {
          expandDataLocal.push({
            key: t('日志详情'),
            value: other?.claude
              ? renderClaudeLogContent({
                  ...other,
                  displayMode: billingDisplayMode,
                })
              : renderLogContent({
                  ...other,
                  displayMode: billingDisplayMode,
                }),
          });
        }
        if (logs[i]?.content) {
          expandDataLocal.push({
            key: t('其他详情'),
            value: logs[i].content,
          });
        }
        if (isAdminUser && other?.reject_reason) {
          expandDataLocal.push({
            key: t('拦截原因'),
            value: other.reject_reason,
          });
        }
      }
      if (logs[i].type === 2) {
        let modelMapped =
          other?.is_model_mapped &&
          other?.upstream_model_name &&
          other?.upstream_model_name !== '';
        if (modelMapped) {
          expandDataLocal.push({
            key: t('请求并计费模型'),
            value: logs[i].model_name,
          });
          expandDataLocal.push({
            key: t('实际模型'),
            value: other.upstream_model_name,
          });
        }

        const isViolationFeeLog =
          other?.violation_fee === true ||
          Boolean(other?.violation_fee_code) ||
          Boolean(other?.violation_fee_marker);

        let content = '';
        const pricingFX =
          !pricingDetail && !isViolationFeeLog
            ? renderLoggedToolFX(other || {})
            : null;
        if (pricingDetail) {
          expandDataLocal.push({
            key: t('计费过程'),
            value: renderUsageLogCatalog(pricingDetail, t),
          });
        }
        if (isVideoMatrix) {
          buildVideoMatrixDetailRows(
            {
              ...other,
              completion_tokens: logs[i].completion_tokens,
              group_name: logs[i].group,
            },
            !pricingDetail,
          ).forEach((row) => expandDataLocal.push(row));
          if (pricingFX) {
            expandDataLocal.push({ key: t('币种换算'), value: pricingFX });
          }
        }
        if (
          !pricingDetail &&
          !isViolationFeeLog &&
          other?.billing_mode !== 'tiered_expr' &&
          !isVideoMatrix
        ) {
          const logOpts = {
            ...other,
            prompt_tokens: logs[i].prompt_tokens,
            completion_tokens: logs[i].completion_tokens,
            displayMode: billingDisplayMode,
          };
          const isTaskLog = other?.is_task === true || other?.task_id != null;
          if (isTaskLog && other?.model_price === -1) {
            // 传 logOpts 而不是 other：token 数在日志行上、不在 other 里，缺了它们
            // 渲染不出「tokens × 单价 × 倍率」这条算式。
            content = renderTaskBillingProcess(logOpts, logs[i].content);
          } else if (other?.ws || other?.audio) {
            content = renderAudioModelPrice(logOpts);
          } else if (other?.claude) {
            content = renderClaudeModelPrice(logOpts);
          } else {
            content = renderModelPrice(logOpts);
          }
          expandDataLocal.push({
            key: t('计费过程'),
            value: pricingFX ? (
              <>
                {content}
                {pricingFX}
              </>
            ) : (
              content
            ),
          });
        }
        if (other?.reasoning_effort) {
          expandDataLocal.push({
            key: t('Reasoning Effort'),
            value: other.reasoning_effort,
          });
        }
        if (
          !pricingDetail &&
          other?.billing_mode === 'tiered_expr' &&
          other?.expr_b64
        ) {
          expandDataLocal.push({
            key: t('计费过程'),
            value: (
              <>
                {renderTieredModelPrice({
                  ...other,
                  prompt_tokens: logs[i].prompt_tokens,
                  completion_tokens: logs[i].completion_tokens,
                  displayMode: billingDisplayMode,
                })}
                {pricingFX}
              </>
            ),
          });
        }
      }
      if (logs[i].type === 6) {
        if (other?.task_id) {
          expandDataLocal.push({
            key: t('任务ID'),
            value: other.task_id,
          });
        }
        if (other?.reason) {
          expandDataLocal.push({
            key: t('失败原因'),
            value: (
              <div
                style={{
                  maxWidth: 600,
                  whiteSpace: 'normal',
                  wordBreak: 'break-word',
                  lineHeight: 1.6,
                }}
              >
                {other.reason}
              </div>
            ),
          });
        }
      }
      if (other?.request_path) {
        expandDataLocal.push({
          key: t('请求路径'),
          value: other.request_path,
        });
      }
      if (isAdminUser && other?.stream_status) {
        const ss = other.stream_status;
        const isOk = ss.status === 'ok';
        const statusLabel = isOk ? '✓ ' + t('正常') : '✗ ' + t('异常');
        let streamValue =
          statusLabel + ' (' + (ss.end_reason || 'unknown') + ')';
        if (ss.error_count > 0) {
          streamValue += ` [${t('软错误')}: ${ss.error_count}]`;
        }
        if (ss.end_error) {
          streamValue += ` - ${ss.end_error}`;
        }
        expandDataLocal.push({
          key: t('流状态'),
          value: streamValue,
        });
        if (Array.isArray(ss.errors) && ss.errors.length > 0) {
          expandDataLocal.push({
            key: t('流错误详情'),
            value: (
              <div
                style={{
                  maxWidth: 600,
                  whiteSpace: 'pre-line',
                  wordBreak: 'break-word',
                  lineHeight: 1.6,
                }}
              >
                {ss.errors.join('\n')}
              </div>
            ),
          });
        }
      }
      if (logs[i].type === 2) {
        const arkLines = buildArkLogDetails(other, parseTiersFromExpr);
        if (arkLines.length > 0) {
          expandDataLocal.push({
            key: t('方舟计费明细'),
            value: (
              <div style={{ whiteSpace: 'pre-line', lineHeight: 1.6 }}>
                {arkLines.join('\n')}
              </div>
            ),
          });
        }
      }
      if (Array.isArray(other?.po) && other.po.length > 0) {
        expandDataLocal.push({
          key: t('参数覆盖'),
          value: (
            <ParamOverrideEntry
              count={other.po.length}
              t={t}
              onOpen={(event) => {
                event.stopPropagation();
                openParamOverrideModal(logs[i], other);
              }}
            />
          ),
        });
      }
      if (other?.billing_source === 'subscription') {
        const planId = other?.subscription_plan_id;
        const planTitle = other?.subscription_plan_title || '';
        const subscriptionId = other?.subscription_id;
        const unit = t('额度');
        const pre = other?.subscription_pre_consumed ?? 0;
        const postDelta = other?.subscription_post_delta ?? 0;
        const finalConsumed = other?.subscription_consumed ?? pre + postDelta;
        const remain = other?.subscription_remain;
        const total = other?.subscription_total;
        // Use multiple Description items to avoid an overlong single line.
        if (planId) {
          expandDataLocal.push({
            key: t('订阅套餐'),
            value: `#${planId} ${planTitle}`.trim(),
          });
        }
        if (subscriptionId) {
          expandDataLocal.push({
            key: t('订阅实例'),
            value: `#${subscriptionId}`,
          });
        }
        const settlementLines = [
          `${t('预扣')}：${pre} ${unit}`,
          `${t('结算差额')}：${postDelta > 0 ? '+' : ''}${postDelta} ${unit}`,
          `${t('最终抵扣')}：${finalConsumed} ${unit}`,
        ]
          .filter(Boolean)
          .join('\n');
        expandDataLocal.push({
          key: t('订阅结算'),
          value: (
            <div style={{ whiteSpace: 'pre-line' }}>{settlementLines}</div>
          ),
        });
        if (remain !== undefined && total !== undefined) {
          expandDataLocal.push({
            key: t('订阅剩余'),
            value: `${remain}/${total} ${unit}`,
          });
        }
        expandDataLocal.push({
          key: t('订阅说明'),
          value: t(
            'token 会按倍率换算成“额度/次数”，请求结束后再做差额结算（补扣/返还）。',
          ),
        });
      }
      // 套餐权益：命中哪个套餐、烧了多少点、次数还剩多少；超额的那笔说明为什么按余额扣
      const entInfo = getEntitlementLogInfo(other);
      if (entInfo?.kind === 'entitlement') {
        expandDataLocal.push({
          key: t('套餐'),
          value: other?.entitlement_plan_id
            ? `#${other.entitlement_plan_id} ${entInfo.planTitle}`
            : entInfo.planTitle,
        });
        expandDataLocal.push({
          key: t('消耗算力点'),
          value: `${entInfo.points.toLocaleString('en-US')} ${t('点')}`,
        });
        if (entInfo.limit > 0) {
          expandDataLocal.push({
            key: t('本期次数'),
            value: `${t('剩余')} ${entInfo.remain}/${entInfo.limit}`,
          });
        }
      } else if (entInfo?.kind === 'overage') {
        expandDataLocal.push({
          key: t('超额说明'),
          value: entInfo.text,
        });
      }
      if (isAdminUser && ![1, 3, 6].includes(logs[i].type)) {
        expandDataLocal.push({
          key: t('请求转换'),
          value: requestConversionDisplayValue(other?.request_conversion),
        });
        let localCountMode = '';
        if (other?.admin_info?.local_count_tokens) {
          localCountMode = t('本地计费');
        } else {
          localCountMode = t('上游返回');
        }
        expandDataLocal.push({
          key: t('计费模式'),
          value: localCountMode,
        });
      }
      if (
        isAdminUser &&
        adminRequestParams &&
        Object.keys(adminRequestParams).length > 0
      ) {
        expandDataLocal.push({
          key: t('请求参数'),
          value: <AdminRequestParamsJson params={adminRequestParams} t={t} />,
        });
      }
      if (isAdminUser && logs[i].type === 1) {
        const adminInfo = other?.admin_info;
        if (adminInfo) {
          if (adminInfo.payment_method) {
            expandDataLocal.push({
              key: t('订单支付方式'),
              value: adminInfo.payment_method,
            });
          }
          if (adminInfo.callback_payment_method) {
            expandDataLocal.push({
              key: t('回调支付方式'),
              value: adminInfo.callback_payment_method,
            });
          }
          if (adminInfo.caller_ip) {
            expandDataLocal.push({
              key: t('回调调用者IP'),
              value: adminInfo.caller_ip,
            });
          }
          if (adminInfo.server_ip) {
            expandDataLocal.push({
              key: t('服务器IP'),
              value: adminInfo.server_ip,
            });
          }
          if (adminInfo.node_name) {
            expandDataLocal.push({
              key: t('节点名称'),
              value: adminInfo.node_name,
            });
          }
          if (adminInfo.version) {
            expandDataLocal.push({
              key: t('系统版本'),
              value: adminInfo.version,
            });
          }
        } else {
          expandDataLocal.push({
            key: t('审计信息'),
            value: (
              <span style={{ color: 'var(--semi-color-warning)' }}>
                {t(
                  '该记录由旧版本实例写入，缺少审计信息，建议将实例升级至最新版本以便记录服务器IP、回调IP、支付方式与系统版本等审计字段。',
                )}
              </span>
            ),
          });
        }
      }
      if (isAdminUser && logs[i].type === 3 && other?.admin_info) {
        const adminInfo = other.admin_info;
        const hasUsername =
          adminInfo.admin_username !== undefined &&
          adminInfo.admin_username !== null &&
          adminInfo.admin_username !== '';
        const hasId =
          adminInfo.admin_id !== undefined &&
          adminInfo.admin_id !== null &&
          adminInfo.admin_id !== '';
        if (hasUsername || hasId) {
          let operatorValue = '';
          if (hasUsername && hasId) {
            operatorValue = `${adminInfo.admin_username} (ID: ${adminInfo.admin_id})`;
          } else if (hasUsername) {
            operatorValue = String(adminInfo.admin_username);
          } else {
            operatorValue = `ID: ${adminInfo.admin_id}`;
          }
          expandDataLocal.push({
            key: t('操作管理员'),
            value: operatorValue,
          });
        }
        if (Array.isArray(adminInfo.changes)) {
          const renderValue = (value, exists) =>
            exists ? JSON.stringify(value, null, 2) : t('未设置');
          const cellStyle = {
            padding: '4px 12px',
            verticalAlign: 'top',
            overflowWrap: 'anywhere',
          };
          expandDataLocal.push({
            key: t('配置变更'),
            value: (
              <div className='overflow-auto'>
                <table
                  className='text-left'
                  style={{
                    width: '100%',
                    minWidth: '36rem',
                    tableLayout: 'fixed',
                  }}
                >
                  <colgroup>
                    <col style={{ width: '38%' }} />
                    <col />
                    <col />
                  </colgroup>
                  <thead>
                    <tr>
                      <th style={cellStyle}>{t('配置项')}</th>
                      <th style={cellStyle}>{t('修改前')}</th>
                      <th style={cellStyle}>{t('修改后')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {adminInfo.changes.map((change) => (
                      <tr key={JSON.stringify([change.key, change.path])}>
                        <td style={cellStyle}>
                          {[change.key, ...(change.path || [])].join(' / ')}
                        </td>
                        <td style={cellStyle}>
                          <pre className='m-0 whitespace-pre-wrap'>
                            {renderValue(change.before, change.before_exists)}
                          </pre>
                        </td>
                        <td style={cellStyle}>
                          <pre className='m-0 whitespace-pre-wrap'>
                            {renderValue(change.after, change.after_exists)}
                          </pre>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                {adminInfo.truncated && (
                  <div>
                    {t('共 {{total}} 项变更，仅显示 {{shown}} 项', {
                      total: adminInfo.total_changes,
                      shown: adminInfo.changes.length,
                    })}
                  </div>
                )}
              </div>
            ),
          });
        }
      }
      expandDatesLocal[logs[i].key] = expandDataLocal;
    }

    setExpandData(expandDatesLocal);
    setLogs(logs);
  };

  // Build logs query URL (shared by loadLogs and exportLogs)
  const buildLogsUrl = (startIdx, size, customLogType = null) => {
    const {
      username,
      token_name,
      model_name,
      start_timestamp,
      end_timestamp,
      channelIds,
      group,
      request_id,
      billing,
      logType: formLogType,
    } = getFormValues();

    const currentLogType =
      customLogType !== null
        ? customLogType
        : formLogType !== undefined
          ? formLogType
          : logType;

    const localStartTimestamp = Date.parse(start_timestamp) / 1000;
    const localEndTimestamp = Date.parse(end_timestamp) / 1000;

    let url;
    if (isAdminUser) {
      url = `/api/log/?p=${startIdx}&page_size=${size}&type=${currentLogType}&username=${username}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}${channelIdsQueryString(channelIds)}&group=${group}&request_id=${request_id}&billing=${billing}`;
    } else {
      url = `/api/log/self/?p=${startIdx}&page_size=${size}&type=${currentLogType}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}&group=${group}&request_id=${request_id}&billing=${billing}`;
    }
    return encodeURI(url);
  };

  // Load logs function
  const loadLogs = async (startIdx, pageSize, customLogType = null) => {
    setLoading(true);
    const url = buildLogsUrl(startIdx, pageSize, customLogType);
    const res = await API.get(url);
    const { success, message, data } = res.data;
    if (success) {
      const newPageData = data.items;
      setActivePage(data.page);
      setPageSize(data.page_size);
      setLogCount(data.total);

      setLogsFormat(newPageData);
    } else {
      showError(message);
    }
    setLoading(false);
  };

  // Export logs to CSV via single streaming request (后端流式输出，无分页限制)
  const exportLogs = async () => {
    const {
      username,
      token_name,
      model_name,
      start_timestamp,
      end_timestamp,
      channelIds,
      group,
      request_id,
      billing,
      logType: formLogType,
    } = getFormValues();

    const currentLogType = formLogType !== undefined ? formLogType : logType;
    const localStartTimestamp = Date.parse(start_timestamp) / 1000;
    const localEndTimestamp = Date.parse(end_timestamp) / 1000;

    const exportPath = isAdminUser ? '/api/log/export' : '/api/log/self/export';
    const adminOnly = isAdminUser
      ? `&username=${username}${channelIdsQueryString(channelIds)}`
      : '';
    const exportUrl = encodeURI(
      `${exportPath}?type=${currentLogType}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}&group=${group}&request_id=${request_id}&billing=${billing}${adminOnly}`,
    );

    setExporting(true);
    setExportProgress({ current: 0, total: 0 });

    try {
      const res = await API.get(exportUrl, {
        responseType: 'blob',
        disableDuplicate: true,
        onDownloadProgress: (evt) => {
          // 后端流式返回 Content-Length 通常缺失，evt.total 大多为 0，只展示已下载字节数
          setExportProgress({
            current: evt.loaded || 0,
            total: evt.total || 0,
          });
        },
      });

      const blob = res.data;
      if (!blob || blob.size === 0) {
        showError(t('没有符合条件的日志'));
        return;
      }

      // 后端在开始导出前（超过行数上限、同用户已有导出在进行）或第一批查询失败时，会返回
      // application/json 错误体（仍是 200，但 body 是 JSON）。
      // 因为我们用了 responseType=blob，axios 不会自动解析，需要按 Content-Type 兜底处理。
      const contentType = (res.headers?.['content-type'] || '').toLowerCase();
      if (contentType.includes('application/json')) {
        try {
          const text = await blob.text();
          const parsed = JSON.parse(text);
          if (parsed?.code === 'export_limit_exceeded') {
            // 超过单次导出上限：弹窗引导用户缩小时间范围后分次导出。
            Modal.warning({
              title: t('导出条数超过上限'),
              content: parsed.message,
              okText: t('知道了'),
            });
          } else {
            showError(parsed?.message || t('导出失败'));
          }
        } catch (e) {
          showError(t('导出失败'));
        }
        return;
      }

      const url = URL.createObjectURL(blob);
      const now = new Date();
      const pad = (n) => String(n).padStart(2, '0');
      const filename = `logs_${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}_${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}.csv`;
      const a = document.createElement('a');
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);

      showSuccess(t('导出成功'));
    } catch (err) {
      console.error('Export logs failed:', err);
      showError(t('导出失败') + ': ' + (err?.message || String(err)));
    } finally {
      setExporting(false);
      setExportProgress({ current: 0, total: 0 });
    }
  };

  // Page handlers
  const handlePageChange = (page) => {
    setActivePage(page);
    loadLogs(page, pageSize).then((r) => {});
  };

  const handlePageSizeChange = async (size) => {
    localStorage.setItem('page-size', size + '');
    setPageSize(size);
    setActivePage(1);
    loadLogs(activePage, size)
      .then()
      .catch((reason) => {
        showError(reason);
      });
  };

  // Refresh function
  const refresh = async () => {
    setActivePage(1);
    handleEyeClick();
    await loadLogs(1, pageSize);
  };

  // Copy text function
  const copyText = async (e, text) => {
    e.stopPropagation();
    if (await copy(text)) {
      showSuccess('已复制：' + text);
    } else {
      Modal.error({ title: t('无法复制到剪贴板，请手动复制'), content: text });
    }
  };

  // Initialize data
  useEffect(() => {
    const localPageSize =
      parseInt(localStorage.getItem('page-size')) || ITEMS_PER_PAGE;
    setPageSize(localPageSize);
    if (isAdminUser) {
      loadChannels();
    }
    loadLogs(activePage, localPageSize)
      .then()
      .catch((reason) => {
        showError(reason);
      });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Initialize statistics when formApi is available
  useEffect(() => {
    if (formApi) {
      handleEyeClick();
    }
  }, [formApi]);

  // Check if any record has expandable content
  const hasExpandableRows = () => {
    return logs.some(
      (log) => expandData[log.key] && expandData[log.key].length > 0,
    );
  };

  return {
    // Basic state
    logs,
    expandData,
    showStat,
    loading,
    loadingStat,
    activePage,
    logCount,
    pageSize,
    logType,
    stat,
    isAdminUser,

    // Form state
    formApi,
    setFormApi,
    formInitValues,
    getFormValues,
    channels,

    // Column visibility
    visibleColumns,
    showColumnSelector,
    setShowColumnSelector,
    billingDisplayMode,
    setBillingDisplayMode,
    handleColumnVisibilityChange,
    handleSelectAll,
    initDefaultColumns,
    COLUMN_KEYS,

    // Compact mode
    compactMode,
    setCompactMode,

    // User info modal
    showUserInfo,
    setShowUserInfoModal,
    userInfoData,
    showUserInfoFunc,

    // Channel affinity usage cache stats modal
    showChannelAffinityUsageCacheModal,
    setShowChannelAffinityUsageCacheModal,
    channelAffinityUsageCacheTarget,
    openChannelAffinityUsageCacheModal,
    showParamOverrideModal,
    setShowParamOverrideModal,
    paramOverrideTarget,

    // Export state
    exporting,
    exportProgress,

    // Functions
    loadLogs,
    exportLogs,
    handlePageChange,
    handlePageSizeChange,
    refresh,
    copyText,
    handleEyeClick,
    setLogsFormat,
    hasExpandableRows,
    setLogType,
    openParamOverrideModal,

    // Translation
    t,
  };
};
