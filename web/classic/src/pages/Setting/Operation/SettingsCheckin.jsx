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

import React, { useEffect, useState, useRef } from 'react';
import {
  Banner,
  Button,
  Col,
  Form,
  Row,
  Spin,
  Typography,
} from '@douyinfe/semi-ui';
import {
  API,
  showError,
  showSuccess,
  showWarning,
  toBoolean,
} from '../../../helpers';
import { isPointsEnabled } from '../../../helpers/quota';
import { useTranslation } from 'react-i18next';
import { POINTS_ADMIN_OPTIONS_ENDPOINT } from '../../../helpers/pointsAdmin';

export const DEFAULT_CHECKIN_INPUTS = {
  'checkin_setting.enabled': false,
  'checkin_setting.min_quota': 1000,
  'checkin_setting.max_quota': 10000,
  'checkin_setting.reward_type': 'quota',
  'checkin_setting.min_points': 0,
  'checkin_setting.max_points': 0,
  // 签到积分的有效期：获得所在周之后第 N 周的周日 23:59（北京时间）过期。0 = 永不过期。
  'checkin_setting.points_expire_weeks': 0,
};

/**
 * `/api/points/admin/options` 可能只返回已落库的 key；缺失字段要沿用默认值，
 * 否则一次部分响应就会把签到表单里的开关/上下限清空。
 */
export function buildCheckinInputs(options) {
  const next = { ...DEFAULT_CHECKIN_INPUTS };
  if (!options || typeof options !== 'object') return next;
  Object.keys(DEFAULT_CHECKIN_INPUTS).forEach((key) => {
    if (
      Object.prototype.hasOwnProperty.call(options, key) &&
      options[key] !== undefined
    ) {
      next[key] =
        key === 'checkin_setting.enabled'
          ? toBoolean(options[key])
          : options[key];
    }
  });
  return next;
}

export const CHECKIN_BOUNDS_PAIRS = [
  {
    minKey: 'checkin_setting.min_quota',
    maxKey: 'checkin_setting.max_quota',
    errorMessage: '签到最小额度不能大于最大额度',
  },
  {
    minKey: 'checkin_setting.min_points',
    maxKey: 'checkin_setting.max_points',
    errorMessage: '签到最小积分不能大于最大积分',
  },
];

const toNumberValue = (value) => {
  if (value === '' || value === null || value === undefined) return NaN;
  return Number(value);
};

/**
 * 生成按顺序提交的签到更新计划。
 *
 * 后端按单个 key 逐条校验 min<=max，对照的是当次请求前的当前值；因此同时修改
 * 一对上下限时，必须先发能让中间状态合法的那一条：
 * - 目标 min > 基线 max：先放宽 max（先发 max）；
 * - 目标 max < 基线 min：先下移 min（先发 min）；
 * - 其余情况中间状态天然合法，任意顺序。
 * 目标本身 min > max 时直接返回错误，不产生任何请求。
 */
export function buildCheckinUpdatePlan(inputs, baseline) {
  const changes = [];
  Object.keys(inputs || {}).forEach((key) => {
    if (
      baseline &&
      Object.prototype.hasOwnProperty.call(baseline, key) &&
      inputs[key] !== baseline[key]
    ) {
      changes.push({ key, value: String(inputs[key]) });
    }
  });
  if (!changes.length) return { error: null, updates: [] };

  const changedKeys = new Set(changes.map((item) => item.key));
  for (const pair of CHECKIN_BOUNDS_PAIRS) {
    if (!changedKeys.has(pair.minKey) && !changedKeys.has(pair.maxKey)) {
      continue;
    }
    const min = toNumberValue(inputs[pair.minKey] ?? baseline?.[pair.minKey]);
    const max = toNumberValue(inputs[pair.maxKey] ?? baseline?.[pair.maxKey]);
    if (Number.isFinite(min) && Number.isFinite(max) && min > max) {
      return { error: pair.errorMessage, updates: [] };
    }
  }

  const updatesByKey = new Map(changes.map((item) => [item.key, item]));
  const constraints = [];
  CHECKIN_BOUNDS_PAIRS.forEach((pair) => {
    if (!changedKeys.has(pair.minKey) || !changedKeys.has(pair.maxKey)) return;
    const targetMin = toNumberValue(inputs[pair.minKey]);
    const targetMax = toNumberValue(inputs[pair.maxKey]);
    const baseMin = toNumberValue(baseline?.[pair.minKey]);
    const baseMax = toNumberValue(baseline?.[pair.maxKey]);
    if (![targetMin, targetMax, baseMin, baseMax].every(Number.isFinite)) {
      return;
    }
    if (targetMin > baseMax) {
      constraints.push({ first: pair.maxKey, second: pair.minKey });
    } else if (targetMax < baseMin) {
      constraints.push({ first: pair.minKey, second: pair.maxKey });
    }
  });

  const constraintByKey = new Map();
  constraints.forEach((constraint) => {
    constraintByKey.set(constraint.first, constraint);
    constraintByKey.set(constraint.second, constraint);
  });
  const emitted = new Set();
  const updates = [];
  changes.forEach((change) => {
    const constraint = constraintByKey.get(change.key);
    if (!constraint) {
      updates.push(change);
      return;
    }
    if (emitted.has(constraint.first) || emitted.has(constraint.second)) {
      return;
    }
    updates.push(
      updatesByKey.get(constraint.first),
      updatesByKey.get(constraint.second),
    );
    emitted.add(constraint.first);
    emitted.add(constraint.second);
  });

  return { error: null, updates };
}

export default function SettingsCheckin(props) {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [inputs, setInputs] = useState({ ...DEFAULT_CHECKIN_INPUTS });
  const refForm = useRef();
  const [inputsRow, setInputsRow] = useState(inputs);

  function handleFieldChange(fieldName) {
    return (value) => {
      setInputs((inputs) => ({ ...inputs, [fieldName]: value }));
    };
  }

  // 积分系统启用后签到只能发积分：发额度会把营销赠送混进现金池，令「真实入账」
  // 口径虚高（后端 controller/option.go 同名 key 处有对应校验）。
  // 未启用积分系统时整个赠送体系不存在，保留额度选项，否则签到无奖励可发。
  //
  // 存量已是额度时保留一个禁用项：Select 的值若不在 optionList 中会显示空白，
  // 运营反而看不出当前处于什么模式，也就不知道要切。
  const pointsEnabledOption = props.options?.['points_setting.enabled'];
  const pointsEnabled =
    pointsEnabledOption === undefined
      ? isPointsEnabled()
      : toBoolean(pointsEnabledOption);
  const currentRewardType = inputs['checkin_setting.reward_type'];
  const rewardTypeOptions = pointsEnabled
    ? [
        ...(currentRewardType === 'quota'
          ? [{ label: t('额度（已弃用）'), value: 'quota', disabled: true }]
          : []),
        { label: t('积分'), value: 'points' },
      ]
    : [
        { label: t('额度'), value: 'quota' },
        { label: t('积分'), value: 'points' },
      ];

  async function onSubmit() {
    const plan = buildCheckinUpdatePlan(inputs, inputsRow);
    if (plan.error) return showError(t(plan.error));
    if (!plan.updates.length) {
      return showWarning(t('你似乎并没有修改什么'));
    }
    setLoading(true);
    try {
      for (const item of plan.updates) {
        const res = await API.put(POINTS_ADMIN_OPTIONS_ENDPOINT, {
          key: item.key,
          value: item.value,
        });
        if (!res?.data?.success) {
          showError(res?.data?.message || t('保存失败，请重试'));
          return;
        }
      }
      showSuccess(t('保存成功'));
      setInputsRow(structuredClone(inputs));
      props.refresh?.();
    } catch (error) {
      showError(error?.response?.data?.message || t('保存失败，请重试'));
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    const currentInputs = buildCheckinInputs(props.options);
    setInputs(currentInputs);
    setInputsRow(structuredClone(currentInputs));
    refForm.current?.setValues(currentInputs);
  }, [props.options]);

  return (
    <>
      <Spin spinning={loading}>
        <Form
          values={inputs}
          getFormApi={(formAPI) => (refForm.current = formAPI)}
          style={{ marginBottom: 15 }}
        >
          <Form.Section text={t('签到设置')}>
            <Typography.Text
              type='tertiary'
              style={{ marginBottom: 16, display: 'block' }}
            >
              {pointsEnabled
                ? t('签到功能允许用户每日签到获取随机积分奖励')
                : t('签到功能允许用户每日签到获取随机额度或积分奖励')}
            </Typography.Text>
            {pointsEnabled && (
              <Banner
                type='info'
                closeIcon={null}
                description={t(
                  '积分模式下签到只发放积分；额度奖励会把赠送混入现金池，因此已停用。',
                )}
                style={{ marginBottom: 16 }}
              />
            )}
            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Switch
                  field={'checkin_setting.enabled'}
                  label={t('启用签到功能')}
                  size='default'
                  checkedText='｜'
                  uncheckedText='〇'
                  onChange={handleFieldChange('checkin_setting.enabled')}
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  field={'checkin_setting.min_quota'}
                  label={t('签到最小额度')}
                  placeholder={t('签到奖励的最小额度')}
                  onChange={handleFieldChange('checkin_setting.min_quota')}
                  min={0}
                  disabled={!inputs['checkin_setting.enabled']}
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  field={'checkin_setting.max_quota'}
                  label={t('签到最大额度')}
                  placeholder={t('签到奖励的最大额度')}
                  onChange={handleFieldChange('checkin_setting.max_quota')}
                  min={0}
                  disabled={!inputs['checkin_setting.enabled']}
                />
              </Col>
            </Row>
            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Select
                  field={'checkin_setting.reward_type'}
                  label={t('签到奖励类型')}
                  optionList={rewardTypeOptions}
                  extraText={
                    pointsEnabled && currentRewardType === 'quota'
                      ? t(
                          '额度模式已弃用：赠送混入现金池会使入账对账口径失真，请切换为积分',
                        )
                      : undefined
                  }
                  onChange={handleFieldChange('checkin_setting.reward_type')}
                  disabled={!inputs['checkin_setting.enabled']}
                  style={{ width: '100%' }}
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  field={'checkin_setting.min_points'}
                  label={t('签到最小积分')}
                  placeholder={t('积分模式下签到奖励的最小积分')}
                  onChange={handleFieldChange('checkin_setting.min_points')}
                  min={0}
                  disabled={
                    !inputs['checkin_setting.enabled'] ||
                    inputs['checkin_setting.reward_type'] !== 'points'
                  }
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  field={'checkin_setting.max_points'}
                  label={t('签到最大积分')}
                  placeholder={t('积分模式下签到奖励的最大积分')}
                  onChange={handleFieldChange('checkin_setting.max_points')}
                  min={0}
                  disabled={
                    !inputs['checkin_setting.enabled'] ||
                    inputs['checkin_setting.reward_type'] !== 'points'
                  }
                />
              </Col>
            </Row>
            <Row gutter={16}>
              <Col xs={24} sm={12} md={12} lg={12} xl={12}>
                <Form.InputNumber
                  field={'checkin_setting.points_expire_weeks'}
                  label={t('签到积分有效期（周）')}
                  placeholder={t('0 = 永不过期')}
                  onChange={handleFieldChange(
                    'checkin_setting.points_expire_weeks',
                  )}
                  min={0}
                  max={52}
                  precision={0}
                  disabled={
                    !inputs['checkin_setting.enabled'] ||
                    inputs['checkin_setting.reward_type'] !== 'points'
                  }
                  extraText={t(
                    '获得所在周之后第 N 周的周日 23:59（北京时间）过期，0 = 永不过期。注意 N=1 时实际有效期是 7~13 天（周日获得 7 天、周一获得 13 天）——这是「周清」语义，配不出月级有效期。同周内多次签到合并为一笔。',
                  )}
                />
              </Col>
            </Row>
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 8,
                flexWrap: 'wrap',
                marginBottom: 16,
              }}
            >
              <Typography.Text type='tertiary' size='small'>
                {t('未实名用户不参加积分签到，门槛跟随「积分设置」中的开关。')}
              </Typography.Text>
              {typeof props.onNavigateTab === 'function' && (
                <Button
                  size='small'
                  theme='borderless'
                  onClick={() => props.onNavigateTab('rules')}
                >
                  {t('积分设置')}
                </Button>
              )}
            </div>
            <Row>
              <Button size='default' onClick={onSubmit}>
                {t('保存签到设置')}
              </Button>
            </Row>
          </Form.Section>
        </Form>
      </Spin>
    </>
  );
}
