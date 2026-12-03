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

import React from 'react';
import { Avatar, Tag, Table, Typography } from '@douyinfe/semi-ui';
import { IconPriceTag } from '@douyinfe/semi-icons';
import {
  parseTiersFromExpr,
  formatPriceWithCeiling,
} from '../../../../../helpers';
import { getExprPriceScale } from '../../../../../helpers/exprPrice';
import { BILLING_PRICING_VARS } from '../../../../../constants';
import { arkBillingTierLabel } from '../../../../../helpers/arkBilling';
import {
  splitBillingExprAndRequestRules,
  tryParseRequestRuleExpr,
  SOURCE_TIME,
  MATCH_RANGE,
  MATCH_EQ,
  MATCH_GTE,
  MATCH_LT,
  MATCH_CONTAINS,
  MATCH_EXISTS,
} from '../../../../../pages/Setting/Ratio/components/requestRuleExpr';

const { Text } = Typography;

// len 是阶梯条件专用变量，缺了它档位条件会显示成英文 "len ≤ 278.5K"。
const VAR_LABELS = { p: '输入', c: '输出', len: '输入长度', st: '服务档位' };
const OP_LABELS = { '<': '<', '<=': '≤', '>': '>', '>=': '≥', '==': '=' };
const TIME_FUNC_LABELS = {
  hour: '小时',
  minute: '分钟',
  weekday: '星期',
  month: '月份',
  day: '日期',
};

function formatTokenHint(value) {
  const n = Number(value);
  if (!Number.isFinite(n) || n === 0) return '';
  if (n >= 1000000)
    return `${(n / 1000000).toFixed(n % 1000000 === 0 ? 0 : 1)}M`;
  if (n >= 1000) return `${(n / 1000).toFixed(n % 1000 === 0 ? 0 : 1)}K`;
  return String(n);
}

function formatConditionSummary(conditions, t) {
  return conditions
    .map((c) => {
      if (c.var && c.op) {
        const varLabel = t(VAR_LABELS[c.var] || c.var);
        if (c.var === 'st' && c.op === '==') {
          return `${varLabel} = ${t(arkBillingTierLabel(c.value))}`;
        }
        const hint = formatTokenHint(c.value);
        return `${varLabel} ${OP_LABELS[c.op] || c.op} ${hint || c.value}`;
      }
      return '';
    })
    .filter(Boolean)
    .join(' && ');
}

function describeCondition(cond, t) {
  if (cond.source === SOURCE_TIME) {
    const fn = t(TIME_FUNC_LABELS[cond.timeFunc] || cond.timeFunc);
    const tz = cond.timezone || 'UTC';
    if (cond.mode === MATCH_RANGE) {
      return `${fn} ${cond.rangeStart}:00~${cond.rangeEnd}:00 (${tz})`;
    }
    const opMap = { [MATCH_EQ]: '=', [MATCH_GTE]: '≥', [MATCH_LT]: '<' };
    return `${fn} ${opMap[cond.mode] || '='} ${cond.value} (${tz})`;
  }
  const src = cond.source === 'header' ? t('请求头') : t('请求参数');
  const path = cond.path || '';
  if (cond.mode === MATCH_EXISTS) return `${src} ${path} ${t('存在')}`;
  if (cond.mode === MATCH_CONTAINS)
    return `${src} ${path} ${t('包含')} "${cond.value}"`;
  const opMap = { eq: '=', gt: '>', gte: '≥', lt: '<', lte: '≤' };
  return `${src} ${path} ${opMap[cond.mode] || '='} ${cond.value}`;
}

function describeGroup(group, t) {
  const parts = (group.conditions || []).map((c) => describeCondition(c, t));
  return parts.join(' && ');
}

export default function DynamicPricingBreakdown({
  billingExpr,
  t,
  fx = 0,
  displayCurrency,
}) {
  const { symbol, ratePerCny } = displayCurrency ?? {
    symbol: '¥',
    ratePerCny: 1,
  };
  // v1 表达式是历史美元口径（已拒绝结算）：系数展示前先按汇率折成人民币，
  // 只保证这里的数字与历史价格一致。v2 的系数本身已是 ¥/百万 tokens。
  const exprPriceScale = getExprPriceScale(billingExpr);
  const { billingExpr: baseExpr, requestRuleExpr: ruleExpr } =
    splitBillingExprAndRequestRules(billingExpr || '');

  // 表达式引用 fx 时系数是美元目录价，乘上该模型的汇率才是人民币（未引用则为 1）。
  const tiers = parseTiersFromExpr(baseExpr, fx);
  const ruleGroups = tryParseRequestRuleExpr(ruleExpr || '');

  const hasTiers = tiers && tiers.length > 0;
  const hasRules = ruleGroups && ruleGroups.length > 0;

  if (!hasTiers && !hasRules) {
    return (
      <div>
        <div className='flex items-center mb-3'>
          <Avatar size='small' color='amber' className='mr-2 shadow-md'>
            <IconPriceTag size={16} />
          </Avatar>
          <Text className='text-lg font-medium'>{t('动态计费')}</Text>
        </div>
        <div className='text-sm text-gray-500'>
          <code style={{ fontSize: 12, wordBreak: 'break-all' }}>
            {billingExpr}
          </code>
        </div>
      </div>
    );
  }

  const priceFields = BILLING_PRICING_VARS.map((v) => [v.field, v.shortLabel, v.unit]);

  const tierColumns = [
    {
      title: t('档位'),
      dataIndex: 'label',
      render: (text, record) => (
        <div>
          <Tag color='blue' size='small'>
            {text ? t(arkBillingTierLabel(text)) : t('默认')}
          </Tag>
          {record.condSummary && (
            <div className='text-xs text-gray-500 mt-1'>
              {record.condSummary}
            </div>
          )}
          {record.indivisible && (
            <div className='text-xs text-gray-500 mt-1'>
              {t('单价不可拆分')}
            </div>
          )}
        </div>
      ),
    },
    ...priceFields
      .filter(
        ([field]) =>
          hasTiers && tiers.some((tier) => tier[field] !== undefined),
      )
      .map(([field, label, unit]) => ({
        title: `${t(label)} (${unit ? `${symbol}${unit.slice(1)}` : `${symbol}/1M tokens`})`,
        dataIndex: field,
        render: (v) =>
          v !== undefined ? (
            <Text
              strong
            >{`${symbol}${formatPriceWithCeiling(v * exprPriceScale * ratePerCny, field === 'cacheStoragePrice' ? 3 : 2)}`}</Text>
          ) : (
            '-'
          ),
      })),
  ];

  const tierData = hasTiers
    ? tiers.map((tier, i) => ({
        key: `tier-${i}`,
        label: tier.label,
        indivisible: tier.indivisible,
        condSummary: formatConditionSummary(tier.conditions, t),
        ...Object.fromEntries(
          priceFields.map(([field]) => [field, tier[field]]),
        ),
      }))
    : [];

  return (
    <div>
      <div className='flex items-center mb-4'>
        <Avatar size='small' color='amber' className='mr-2 shadow-md'>
          <IconPriceTag size={16} />
        </Avatar>
        <div>
          <Text className='text-lg font-medium'>{t('动态计费')}</Text>
          <div className='text-xs text-gray-600'>
            {t('价格根据用量档位和请求条件动态调整')}
          </div>
        </div>
      </div>

      {hasTiers && (
        <div style={{ marginBottom: 16 }}>
          <Text
            strong
            className='text-sm'
            style={{ display: 'block', marginBottom: 8 }}
          >
            {t('分档价格表')}
          </Text>
          <div className='text-xs text-gray-600 mb-2'>
            {t('基础单价，折扣和价格摘要见下方。')}
          </div>
          <Table
            dataSource={tierData}
            columns={tierColumns}
            pagination={false}
            size='small'
            bordered={false}
            className='!rounded-lg'
          />
        </div>
      )}

      {hasRules && (
        <div style={{ marginBottom: 16 }}>
          <Text
            strong
            className='text-sm'
            style={{ display: 'block', marginBottom: 8 }}
          >
            {t('条件乘数')}
          </Text>
          {ruleGroups.map((group, gi) => (
            <div
              key={`group-${gi}`}
              style={{
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'center',
                padding: '8px 12px',
                borderRadius: 6,
                background: 'var(--semi-color-fill-0)',
                marginBottom: 4,
              }}
            >
              <Text size='small'>{describeGroup(group, t)}</Text>
              <Tag color='orange' size='small'>
                {group.multiplier}x
              </Tag>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
