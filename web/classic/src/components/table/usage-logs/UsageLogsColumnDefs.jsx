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

import { getLogCurrencyRate } from '../../../helpers/quota';
import React from 'react';
import {
  Avatar,
  Space,
  Tag,
  Tooltip,
  Popover,
  Typography,
} from '@douyinfe/semi-ui';
import {
  renderGroup,
  renderQuotaTrimmed,
  stringToColor,
  getLogOther,
  getUsageLogFXLines,
  normalizeLogPricing,
  renderModelTag,
  renderModelPriceSimple,
  renderTieredModelPriceSimple,
  renderVideoMatrixPriceSimple,
} from '../../../helpers';
import { quotaToPoints } from '../../../helpers/quota';
import {
  getEntitlementLogInfo,
  entitlementTagText,
} from '../../../helpers/entitlementLog';
import { buildArkLogSummaryDetails } from '../../../helpers/arkBilling';
import { parseTiersFromExpr } from '../../../helpers/billingExprTerms';
import { IconHelpCircle } from '@douyinfe/semi-icons';
import { CircleAlert, Route, Sparkles } from 'lucide-react';

const colors = [
  'amber',
  'blue',
  'cyan',
  'green',
  'grey',
  'indigo',
  'light-blue',
  'lime',
  'orange',
  'pink',
  'purple',
  'red',
  'teal',
  'violet',
  'yellow',
];

function formatRatio(ratio) {
  if (ratio === undefined || ratio === null) {
    return '-';
  }
  if (typeof ratio === 'number') {
    return ratio.toFixed(4);
  }
  return String(ratio);
}

function buildChannelAffinityTooltip(affinity, t) {
  if (!affinity) {
    return null;
  }

  const keySource = affinity.key_source || '-';
  const keyPath = affinity.key_path || affinity.key_key || '-';
  const keyHint = affinity.key_hint || '';
  const keyFp = affinity.key_fp ? `#${affinity.key_fp}` : '';
  const keyText = `${keySource}:${keyPath}${keyFp}`;

  const lines = [
    t('渠道亲和性'),
    `${t('规则')}：${affinity.rule_name || '-'}`,
    `${t('使用分组')}：${affinity.selected_group || '-'}`,
    `${t('Key')}：${keyText}`,
    ...(keyHint ? [`${t('Key 摘要')}：${keyHint}`] : []),
  ];

  return (
    <div style={{ lineHeight: 1.6, display: 'flex', flexDirection: 'column' }}>
      {lines.map((line, i) => (
        <div key={i}>{line}</div>
      ))}
    </div>
  );
}

// Render functions
function renderType(type, t) {
  switch (type) {
    case 1:
      return (
        <Tag color='cyan' shape='circle'>
          {t('充值')}
        </Tag>
      );
    case 2:
      return (
        <Tag color='lime' shape='circle'>
          {t('消费')}
        </Tag>
      );
    case 3:
      return (
        <Tag color='orange' shape='circle'>
          {t('管理')}
        </Tag>
      );
    case 4:
      return (
        <Tag color='purple' shape='circle'>
          {t('系统')}
        </Tag>
      );
    case 5:
      return (
        <Tag color='red' shape='circle'>
          {t('错误')}
        </Tag>
      );
    case 6:
      return (
        <Tag color='teal' shape='circle'>
          {t('退款')}
        </Tag>
      );
    default:
      return (
        <Tag color='grey' shape='circle'>
          {t('未知')}
        </Tag>
      );
  }
}

function buildStreamStatusTooltip(ss, t) {
  if (!ss) return null;
  const lines = [t('流状态') + '：' + t('异常'), ss.end_reason || 'unknown'];
  if (ss.error_count > 0) {
    lines.push(`${t('软错误')}: ${ss.error_count}`);
  }
  if (ss.end_error) {
    lines.push(ss.end_error);
  }
  return (
    <div style={{ lineHeight: 1.6, display: 'flex', flexDirection: 'column' }}>
      {lines.map((line, i) => (
        <div key={i}>{line}</div>
      ))}
    </div>
  );
}

function renderIsStream(bool, t, streamStatus) {
  const isError = streamStatus && streamStatus.status !== 'ok';

  if (bool) {
    return (
      <span style={{ position: 'relative', display: 'inline-block' }}>
        <Tag color='blue' shape='circle'>
          {t('流')}
        </Tag>
        {isError && (
          <Tooltip content={buildStreamStatusTooltip(streamStatus, t)}>
            <span
              style={{
                position: 'absolute',
                right: -4,
                top: -4,
                lineHeight: 1,
                color: '#ef4444',
                cursor: 'pointer',
                userSelect: 'none',
              }}
            >
              <CircleAlert size={14} strokeWidth={2.5} color='currentColor' />
            </span>
          </Tooltip>
        )}
      </span>
    );
  } else {
    return (
      <Tag color='purple' shape='circle'>
        {t('非流')}
      </Tag>
    );
  }
}

function renderUseTime(type, t) {
  const time = parseInt(type);
  if (time < 101) {
    return (
      <Tag color='green' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  } else if (time < 300) {
    return (
      <Tag color='orange' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  } else {
    return (
      <Tag color='red' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  }
}

function renderFirstUseTime(type, t) {
  let time = parseFloat(type) / 1000.0;
  time = time.toFixed(1);
  if (time < 3) {
    return (
      <Tag color='green' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  } else if (time < 10) {
    return (
      <Tag color='orange' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  } else {
    return (
      <Tag color='red' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  }
}

function renderBillingTag(record, t) {
  const other = getLogOther(record.other);
  if (other?.billing_source === 'subscription') {
    return (
      <Tag color='green' shape='circle'>
        {t('订阅抵扣')}
      </Tag>
    );
  }
  return null;
}

// 聚合流水线的两段:模型名是内部的生成段 / 超分段模型,这里补上客户调的聚合名与段标签。
// 只在日志带了 aggregate_model 时出现,普通请求的展示不变。
function renderWithAggregateTag(node, record, t) {
  const other = getLogOther(record.other);
  if (!other?.aggregate_model) {
    return node;
  }
  const stage =
    other.pipeline_stage === 'enhance'
      ? t('增强段')
      : other.pipeline_stage === 'generate'
        ? t('生成段')
        : other.pipeline_stage === 'upscale'
          ? t('超分段')
          : '';
  return (
    <Space vertical align={'start'}>
      {node}
      <Tag color='purple' shape='circle'>
        {stage ? `${other.aggregate_model} · ${stage}` : other.aggregate_model}
      </Tag>
    </Space>
  );
}

function renderModelName(record, copyText, t) {
  let other = getLogOther(record.other);
  let modelMapped =
    other?.is_model_mapped &&
    other?.upstream_model_name &&
    other?.upstream_model_name !== '';
  if (!modelMapped) {
    return renderModelTag(record.model_name, {
      onClick: (event) => {
        copyText(event, record.model_name).then((r) => {});
      },
    });
  } else {
    return (
      <>
        <Space vertical align={'start'}>
          <Popover
            content={
              <div style={{ padding: 10 }}>
                <Space vertical align={'start'}>
                  <div className='flex items-center'>
                    <Typography.Text strong style={{ marginRight: 8 }}>
                      {t('请求并计费模型')}:
                    </Typography.Text>
                    {renderModelTag(record.model_name, {
                      onClick: (event) => {
                        copyText(event, record.model_name).then((r) => {});
                      },
                    })}
                  </div>
                  <div className='flex items-center'>
                    <Typography.Text strong style={{ marginRight: 8 }}>
                      {t('实际模型')}:
                    </Typography.Text>
                    {renderModelTag(other.upstream_model_name, {
                      onClick: (event) => {
                        copyText(event, other.upstream_model_name).then(
                          (r) => {},
                        );
                      },
                    })}
                  </div>
                </Space>
              </div>
            }
          >
            {renderModelTag(record.model_name, {
              onClick: (event) => {
                copyText(event, record.model_name).then((r) => {});
              },
              suffixIcon: (
                <Route
                  style={{ width: '0.9em', height: '0.9em', opacity: 0.75 }}
                />
              ),
            })}
          </Popover>
        </Space>
      </>
    );
  }
}

function toTokenNumber(value) {
  const parsed = Number(value);
  if (!Number.isFinite(parsed) || parsed <= 0) {
    return 0;
  }
  return parsed;
}

function formatTokenCount(value) {
  return toTokenNumber(value).toLocaleString();
}

export function getPromptCacheSummary(other) {
  if (!other || typeof other !== 'object') {
    return null;
  }

  const cacheReadTokens = toTokenNumber(other.cache_tokens);
  const cacheCreationTokens = toTokenNumber(other.cache_creation_tokens);
  const cacheCreationTokens5m = toTokenNumber(other.cache_creation_tokens_5m);
  const cacheCreationTokens1h = toTokenNumber(other.cache_creation_tokens_1h);

  const hasSplitCacheCreation =
    cacheCreationTokens5m > 0 || cacheCreationTokens1h > 0;
  // 后端写的 cache_write_tokens 已经是「汇总与明细之和取较大」，但历史日志可能只有
  // 拆分或只有汇总。三者取最大，避免拆分存在时把汇总更大的那部分漏展示。
  const cacheWriteTokens = Math.max(
    toTokenNumber(other.cache_write_tokens),
    cacheCreationTokens,
    hasSplitCacheCreation ? cacheCreationTokens5m + cacheCreationTokens1h : 0,
  );

  if (cacheReadTokens <= 0 && cacheWriteTokens <= 0) {
    return null;
  }

  return {
    cacheReadTokens,
    cacheWriteTokens,
  };
}

function normalizeDetailText(detail) {
  return String(detail || '')
    .replace(/\n\r/g, '\n')
    .replace(/\r\n/g, '\n');
}

function getUsageLogGroupSummary(groupRatio, userGroupRatio, t) {
  const parsedUserGroupRatio = Number(userGroupRatio);
  const useUserGroupRatio =
    Number.isFinite(parsedUserGroupRatio) && parsedUserGroupRatio !== -1;
  const ratio = useUserGroupRatio ? userGroupRatio : groupRatio;
  if (ratio === undefined || ratio === null || ratio === '') {
    return '';
  }
  // 这里的「分组」修饰的是倍率不是分组名，所以叫「分组倍率」，与「专属倍率」对仗
  return `${useUserGroupRatio ? t('专属倍率') : t('分组倍率')} ${formatRatio(ratio)}x`;
}

function renderCompactDetailSummary(summarySegments) {
  const segments = Array.isArray(summarySegments)
    ? summarySegments.filter((segment) => segment?.text)
    : [];
  if (!segments.length) {
    return null;
  }

  return (
    <div
      style={{
        maxWidth: 180,
        lineHeight: 1.35,
      }}
    >
      {segments.map((segment, index) => (
        <Typography.Text
          key={`${segment.text}-${index}`}
          type={segment.tone === 'secondary' ? 'tertiary' : undefined}
          size={segment.tone === 'secondary' ? 'small' : undefined}
          style={{
            display: 'block',
            maxWidth: '100%',
            fontSize: 12,
            marginTop: index === 0 ? 0 : 2,
            whiteSpace: 'nowrap',
            overflow: 'hidden',
            textOverflow: 'ellipsis',
          }}
        >
          {segment.text}
        </Typography.Text>
      ))}
    </div>
  );
}

// 时段折扣段。在所有分支的汇合处统一追加，而不是往 renderModelPriceSimple /
// renderTieredModelPriceSimple / renderVideoMatrixPriceSimple 各塞一遍——那三条
// 算式各有各的参数形状，塞三遍就是三份会分叉的口径。
//
// 这一段刻意做成可见的：other 里的 group_model_rule / group_base_ratio 只落库供对账，
// 而时段折扣必须让用户自己能验证「夜里下单确实便宜了」，看不见的优惠等于没有优惠。
// group_ratio 本身已含时段系数，所以这段是解释，不是加数。
function appendTimeRuleSegment(summary, other, t) {
  if (!summary || !other?.time_rule) return summary;
  return {
    ...summary,
    segments: [
      ...summary.segments,
      { text: `${t('时段价')} ${other.time_rule}`, tone: 'secondary' },
    ],
  };
}

function getUsageLogDetailSummary(record, text, billingDisplayMode, t) {
  const other = normalizeLogPricing(getLogOther(record.other));
  const summary = buildUsageLogDetailSummary(record, text, billingDisplayMode, t);
  if (summary && record.type === 2) {
    summary.segments = [
      ...summary.segments,
      ...buildArkLogSummaryDetails(other, parseTiersFromExpr).map((line) => ({
        text: line,
        tone: 'secondary',
      })),
    ];
  }
  return appendTimeRuleSegment(summary, getLogOther(record.other), t);
}

function buildUsageLogDetailSummary(record, text, billingDisplayMode, t) {
  const other = normalizeLogPricing(getLogOther(record.other));

  if (record.type === 6) {
    return {
      segments: [{ text: t('异步任务退款'), tone: 'primary' }],
    };
  }

  if (other == null || record.type !== 2) {
    return null;
  }

  if (
    other?.violation_fee === true ||
    Boolean(other?.violation_fee_code) ||
    Boolean(other?.violation_fee_marker)
  ) {
    const feeQuota = other?.fee_quota ?? record?.quota;
    const groupText = getUsageLogGroupSummary(
      other?.group_ratio,
      other?.user_group_ratio,
      t,
    );
    return {
      segments: [
        groupText ? { text: groupText, tone: 'primary' } : null,
        { text: t('违规扣费'), tone: 'primary' },
        {
          text: `${t('扣费')}：${renderQuotaTrimmed(feeQuota, 9, other.logCurrencyRate)}`,
          tone: 'secondary',
        },
        text ? { text: `${t('详情')}：${text}`, tone: 'secondary' } : null,
      ].filter(Boolean),
    };
  }

  const pricing = record.pricing_detail;
  if (pricing?.currency === 'USD' && billingDisplayMode === 'price') {
    const groupText = getUsageLogGroupSummary(
      other.expr_group_ratio ?? other.group_ratio,
      undefined,
      t,
    );
    return {
      segments: [
        { text: groupText, tone: 'primary' },
        ...(pricing.catalog ?? []).map((text) => ({
          text: text
            .replace('缓存创建价格（长 TTL：1h/12h）', t('长缓存创建'))
            .replace(/（≈ ¥[^）]*）$/, ''),
          tone: 'secondary',
        })),
        ...getUsageLogFXLines(pricing, t).map((text) => ({
          text,
          tone: 'secondary',
        })),
      ],
    };
  }

  const summaryOpts = {
    ...other,
    displayMode: billingDisplayMode,
    outputMode: 'segments',
  };

  if (other?.billing_mode === 'tiered_expr') {
    return { segments: renderTieredModelPriceSimple(summaryOpts) };
  }

  // 视频计费矩阵：最终额度由 tokens × 单价 × 分组倍率 得出，与 model_ratio 无关。
  // completion_tokens 是 Log 的顶层字段（不在 other 里），单独带上才拼得出算式。
  if (other?.video_price_mode) {
    return {
      segments: renderVideoMatrixPriceSimple({
        ...summaryOpts,
        completion_tokens: record.completion_tokens,
      }),
    };
  }

  return {
    segments: other?.claude
      ? renderModelPriceSimple({ ...summaryOpts, provider: 'claude' })
      : renderModelPriceSimple({ ...summaryOpts, provider: 'openai' }),
  };
}

const estimateTextWidth = (text) =>
  Array.from(String(text)).reduce(
    (width, char) => width + (char.charCodeAt(0) <= 0x7f ? 8.5 : 14),
    0,
  );

export const getCostColumnWidth = (logs) => {
  const maxContentWidth = (Array.isArray(logs) ? logs : [])
    .filter((record) => [0, 2, 5, 6].includes(record.type))
    .map((record) => {
      const other = getLogOther(record.other);
      const entInfo = getEntitlementLogInfo(other);
      if (entInfo?.kind === 'entitlement') {
        return estimateTextWidth(entitlementTagText(entInfo)) + 24;
      }
      if (other?.billing_source === 'subscription') {
        return 80;
      }

      let width = estimateTextWidth(
        renderQuotaTrimmed(
          record.quota,
          9,
          record.type === 2 || record.type === 6
            ? getLogCurrencyRate(other)
            : undefined,
        ),
      );
      if (record.points_consumed > 0) {
        width +=
          estimateTextWidth(`积分 ${quotaToPoints(record.points_consumed)}`) +
          24 +
          2;
      }
      if (entInfo?.kind === 'overage') {
        width += estimateTextWidth('超额') + 24 + 2;
      }
      return width;
    })
    .reduce((max, width) => Math.max(max, width), 0);

  return Math.min(320, Math.max(100, maxContentWidth + 32));
};

export const getLogsColumns = ({
  t,
  COLUMN_KEYS,
  copyText,
  showUserInfoFunc,
  openChannelAffinityUsageCacheModal,
  isAdminUser,
  billingDisplayMode = 'price',
  costColumnWidth = 100,
}) => {
  return [
    {
      key: COLUMN_KEYS.TIME,
      title: t('时间'),
      dataIndex: 'timestamp2string',
    },
    {
      key: COLUMN_KEYS.CHANNEL,
      title: t('渠道'),
      dataIndex: 'channel',
      render: (text, record, index) => {
        let isMultiKey = false;
        let multiKeyIndex = -1;
        let content = t('渠道') + `：${record.channel}`;
        let affinity = null;
        let showMarker = false;
        let other = getLogOther(record.other);
        if (other?.admin_info) {
          let adminInfo = other.admin_info;
          if (adminInfo?.is_multi_key) {
            isMultiKey = true;
            multiKeyIndex = adminInfo.multi_key_index;
          }
          if (
            Array.isArray(adminInfo.use_channel) &&
            adminInfo.use_channel.length > 0
          ) {
            content = t('渠道') + `：${adminInfo.use_channel.join('->')}`;
          }
          if (adminInfo.channel_affinity) {
            affinity = adminInfo.channel_affinity;
            showMarker = true;
          }
        }

        return isAdminUser &&
          (record.type === 0 ||
            record.type === 2 ||
            record.type === 5 ||
            record.type === 6) ? (
          <Space>
            <span style={{ position: 'relative', display: 'inline-block' }}>
              <Tooltip content={record.channel_name || t('未知渠道')}>
                <span>
                  <Tag
                    color={colors[parseInt(text) % colors.length]}
                    shape='circle'
                  >
                    {text}
                  </Tag>
                </span>
              </Tooltip>
              {showMarker && (
                <Tooltip
                  content={
                    <div style={{ lineHeight: 1.6 }}>
                      <div>{content}</div>
                      {affinity ? (
                        <div style={{ marginTop: 6 }}>
                          {buildChannelAffinityTooltip(affinity, t)}
                        </div>
                      ) : null}
                    </div>
                  }
                >
                  <span
                    style={{
                      position: 'absolute',
                      right: -4,
                      top: -4,
                      lineHeight: 1,
                      fontWeight: 600,
                      color: '#f59e0b',
                      cursor: 'pointer',
                      userSelect: 'none',
                    }}
                    onClick={(e) => {
                      e.stopPropagation();
                      openChannelAffinityUsageCacheModal?.(affinity);
                    }}
                  >
                    <Sparkles
                      size={14}
                      strokeWidth={2}
                      color='currentColor'
                      fill='currentColor'
                    />
                  </span>
                </Tooltip>
              )}
            </span>
            {isMultiKey && (
              <Tag color='white' shape='circle'>
                {multiKeyIndex}
              </Tag>
            )}
          </Space>
        ) : null;
      },
    },
    {
      key: COLUMN_KEYS.USERNAME,
      title: t('用户'),
      dataIndex: 'username',
      render: (text, record, index) => {
        return isAdminUser ? (
          <div>
            <Avatar
              size='extra-small'
              color={stringToColor(text)}
              style={{ marginRight: 4 }}
              onClick={(event) => {
                event.stopPropagation();
                showUserInfoFunc(record.user_id);
              }}
            >
              {typeof text === 'string' && text.slice(0, 1)}
            </Avatar>
            {text}
          </div>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.TOKEN,
      title: t('令牌'),
      dataIndex: 'token_name',
      render: (text, record, index) => {
        return record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6 ? (
          <div>
            <Tag
              color='grey'
              shape='circle'
              onClick={(event) => {
                copyText(event, text);
              }}
            >
              {' '}
              {t(text)}{' '}
            </Tag>
          </div>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.GROUP,
      // 叫「使用分组」而不是「令牌分组」：auto 分组时这里记的是**实际命中**的分组
      // （service/quota.go 会把 UsingGroup 替换成真实分组），与令牌上写的不是一个值
      title: t('使用分组'),
      dataIndex: 'group',
      render: (text, record, index) => {
        if (
          record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6
        ) {
          if (record.group) {
            return <>{renderGroup(record.group)}</>;
          } else {
            let other = null;
            try {
              other = JSON.parse(record.other);
            } catch (e) {
              console.error(
                `Failed to parse record.other: "${record.other}".`,
                e,
              );
            }
            if (other === null) {
              return <></>;
            }
            if (other.group !== undefined) {
              return <>{renderGroup(other.group)}</>;
            } else {
              return <></>;
            }
          }
        } else {
          return <></>;
        }
      },
    },
    {
      key: COLUMN_KEYS.TYPE,
      title: t('类型'),
      dataIndex: 'type',
      render: (text, record, index) => {
        return <>{renderType(text, t)}</>;
      },
    },
    {
      key: COLUMN_KEYS.MODEL,
      title: t('模型'),
      dataIndex: 'model_name',
      render: (text, record, index) => {
        return record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6 ? (
          <>
            {renderWithAggregateTag(
              renderModelName(record, copyText, t),
              record,
              t,
            )}
          </>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.USE_TIME,
      title: t('用时/首字'),
      dataIndex: 'use_time',
      render: (text, record, index) => {
        if (!(record.type === 2 || record.type === 5)) {
          return <></>;
        }
        if (record.is_stream) {
          let other = getLogOther(record.other);
          return (
            <>
              <Space>
                {renderUseTime(text, t)}
                {renderFirstUseTime(other?.frt, t)}
                {renderIsStream(record.is_stream, t, other?.stream_status)}
              </Space>
            </>
          );
        } else {
          return (
            <>
              <Space>
                {renderUseTime(text, t)}
                {renderIsStream(record.is_stream, t)}
              </Space>
            </>
          );
        }
      },
    },
    {
      key: COLUMN_KEYS.PROMPT,
      title: (
        <div className='flex items-center gap-1'>
          {t('输入')}
          <Tooltip
            content={t(
              '根据 Anthropic 协定，/v1/messages 的输入 tokens 仅统计非缓存命中，不包含缓存命中与缓存写入 tokens。',
            )}
          >
            <IconHelpCircle className='text-gray-400 cursor-help' />
          </Tooltip>
        </div>
      ),
      dataIndex: 'prompt_tokens',
      render: (text, record, index) => {
        const other = getLogOther(record.other);
        const cacheSummary = getPromptCacheSummary(other);
        const hasCacheRead = (cacheSummary?.cacheReadTokens || 0) > 0;
        const hasCacheWrite = (cacheSummary?.cacheWriteTokens || 0) > 0;
        let cacheText = '';
        if (hasCacheRead && hasCacheWrite) {
          cacheText = `${t('缓存命中')} ${formatTokenCount(cacheSummary.cacheReadTokens)} · ${t('写')} ${formatTokenCount(cacheSummary.cacheWriteTokens)}`;
        } else if (hasCacheRead) {
          cacheText = `${t('缓存命中')} ${formatTokenCount(cacheSummary.cacheReadTokens)}`;
        } else if (hasCacheWrite) {
          cacheText = `${t('缓存写')} ${formatTokenCount(cacheSummary.cacheWriteTokens)}`;
        }

        return record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6 ? (
          <div
            style={{
              display: 'inline-flex',
              flexDirection: 'column',
              alignItems: 'flex-start',
              lineHeight: 1.2,
            }}
          >
            <span>{text}</span>
            {cacheText ? (
              <span
                style={{
                  marginTop: 2,
                  fontSize: 11,
                  color: 'var(--semi-color-text-2)',
                  whiteSpace: 'nowrap',
                }}
              >
                {cacheText}
              </span>
            ) : null}
          </div>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.COMPLETION,
      title: t('输出'),
      dataIndex: 'completion_tokens',
      render: (text, record, index) => {
        return parseInt(text) > 0 &&
          (record.type === 0 ||
            record.type === 2 ||
            record.type === 5 ||
            record.type === 6) ? (
          <>{<span> {text} </span>}</>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.COST,
      title: t('花费'),
      dataIndex: 'quota',
      width: costColumnWidth,
      render: (text, record, index) => {
        if (
          !(
            record.type === 0 ||
            record.type === 2 ||
            record.type === 5 ||
            record.type === 6
          )
        ) {
          return <></>;
        }
        const other = getLogOther(record.other);
        const sourceRate =
          record.type === 2 || record.type === 6
            ? getLogCurrencyRate(other)
            : undefined;
        const entInfo = getEntitlementLogInfo(other);
        // 套餐内：只显示「套餐名 N点」标签、不显示金额——钱包一分没动，显示一个真实金额
        // 会让用户以为被扣了钱。悬浮展开完整拆解，「等值金额」让用户算得出套餐帮他
        // 省了多少（设计文档 §8.4）。
        if (entInfo?.kind === 'entitlement') {
          const lines = [
            `${t('算力点')}：${entInfo.points.toLocaleString('en-US')} ${t('点')} · ${entInfo.planTitle}`,
            entInfo.limit > 0
              ? `${t('次数')}：${t('剩余')} ${entInfo.remain}/${entInfo.limit}`
              : null,
            `${t('等值金额')}：${renderQuotaTrimmed(text, 9, sourceRate)}`,
          ].filter(Boolean);
          return (
            <Tooltip
              content={
                <div style={{ whiteSpace: 'pre-line' }}>{lines.join('\n')}</div>
              }
            >
              <Tag color='violet' shape='circle' size='small'>
                {entitlementTagText(entInfo)}
              </Tag>
            </Tooltip>
          );
        }
        const isSubscription = other?.billing_source === 'subscription';
        // 超额：模型在套餐里，却因次数用尽或点数不足按余额扣了。不标出来的话这笔就是
        // 一条普通的扣费，用户看到只会觉得「买了套餐怎么还扣钱」。
        const overageTag =
          entInfo?.kind === 'overage' ? (
            <Tooltip content={entInfo.text}>
              <Tag color='amber' shape='circle' size='small'>
                {t('超额')}
              </Tag>
            </Tooltip>
          ) : null;
        const pointsConsumed = record.points_consumed || 0;
        const pointsTag =
          pointsConsumed > 0 ? (
            <Tooltip
              content={`${t('积分抵扣')}：${renderQuotaTrimmed(pointsConsumed, 9, sourceRate)}`}
            >
              <Tag color='orange' shape='circle' size='small'>
                {t('积分')} {quotaToPoints(pointsConsumed)}
              </Tag>
            </Tooltip>
          ) : null;
        if (isSubscription) {
          // 不扣钱包的来源只显示标签（不显示 $0），悬浮时给出等价成本。
          return (
            <Tooltip
              content={`${t('由订阅抵扣')}：${renderQuotaTrimmed(text, 9, sourceRate)}`}
            >
              <span style={{ whiteSpace: 'nowrap' }}>
                {renderBillingTag(record, t)}
              </span>
            </Tooltip>
          );
        }
        return (
          <Space
            spacing={2}
            align='center'
            wrap={false}
            style={{ whiteSpace: 'nowrap' }}
          >
            {renderQuotaTrimmed(text, 9, sourceRate)}
            {pointsTag}
            {overageTag}
          </Space>
        );
      },
    },
    // IP 列只给管理员。用条件展开而不是事后 filter：其他列的 key 在测试里可能是
    // undefined，filter 会把它们一并删掉。
    ...(isAdminUser
      ? [
          {
            key: COLUMN_KEYS.IP,
            title: (
              <div className='flex items-center gap-1'>
                {t('IP')}
                <Tooltip
                  content={t(
                    '发起请求的客户端 IP（消费、错误、异步任务结算/退款日志）；充值日志为支付回调来源 IP',
                  )}
                >
                  <IconHelpCircle className='text-gray-400 cursor-help' />
                </Tooltip>
              </div>
            ),
            dataIndex: 'ip',
            render: (text) => {
              return text ? (
                <Tooltip content={text}>
                  <span>
                    <Tag
                      color='orange'
                      shape='circle'
                      onClick={(event) => {
                        copyText(event, text);
                      }}
                    >
                      {text}
                    </Tag>
                  </span>
                </Tooltip>
              ) : (
                <></>
              );
            },
          },
          {
            key: COLUMN_KEYS.USER_AGENT,
            title: (
              <div className='flex items-center gap-1'>
                {t('客户端')}
                <Tooltip
                  content={t(
                    '请求头 User-Agent，由客户端自报、可伪造，只作参考；点击复制',
                  )}
                >
                  <IconHelpCircle className='text-gray-400 cursor-help' />
                </Tooltip>
              </div>
            ),
            dataIndex: 'user_agent',
            render: (text) => {
              return text ? (
                <Tooltip content={text}>
                  <span>
                    <Tag
                      color='blue'
                      shape='circle'
                      style={{ maxWidth: 220 }}
                      onClick={(event) => {
                        copyText(event, text);
                      }}
                    >
                      <span className='truncate'>{text}</span>
                    </Tag>
                  </span>
                </Tooltip>
              ) : (
                <></>
              );
            },
          },
        ]
      : []),
    {
      key: COLUMN_KEYS.RETRY,
      title: t('重试'),
      dataIndex: 'retry',
      render: (text, record, index) => {
        if (!(record.type === 2 || record.type === 5)) {
          return <></>;
        }
        let content = t('渠道') + `：${record.channel}`;
        if (record.other !== '') {
          let other = JSON.parse(record.other);
          if (other === null) {
            return <></>;
          }
          if (other.admin_info !== undefined) {
            if (
              other.admin_info.use_channel !== null &&
              other.admin_info.use_channel !== undefined &&
              other.admin_info.use_channel !== ''
            ) {
              let useChannel = other.admin_info.use_channel;
              let useChannelStr = useChannel.join('->');
              content = t('渠道') + `：${useChannelStr}`;
            }
          }
        }
        return isAdminUser ? <div>{content}</div> : <></>;
      },
    },
    {
      key: COLUMN_KEYS.DETAILS,
      title: t('详情'),
      dataIndex: 'content',
      fixed: 'right',
      width: 200,
      render: (text, record, index) => {
        const detailSummary = getUsageLogDetailSummary(
          record,
          text,
          billingDisplayMode,
          t,
        );

        if (!detailSummary) {
          return (
            <Typography.Paragraph
              ellipsis={{
                rows: 2,
                showTooltip: {
                  type: 'popover',
                  opts: { style: { width: 240 } },
                },
              }}
              style={{ maxWidth: 200, marginBottom: 0 }}
            >
              {text}
            </Typography.Paragraph>
          );
        }

        return renderCompactDetailSummary(detailSummary.segments);
      },
    },
  ];
};
