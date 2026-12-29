import React, { useContext, useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Button,
  InfiniteScroll,
  NavBar,
  Popup,
  SearchBar,
  Tag,
} from 'antd-mobile';
import { FilterOutline } from 'antd-mobile-icons';

import { StatusContext } from '@classic/context/Status';
import { API } from '@classic/helpers/api';
// 直接引纯计算模块——helpers/utils.jsx 会传染桌面依赖、在 mobile 侧被整模块 shim，
// videoMatrix.js 不引 UI 依赖，两端共用同一份，不必再手抄同步。
import {
  flattenVideoMatrix,
  flattenPerImagePricing,
  perImagePriceRange,
  perImagePixelRangeLabel,
  VIDEO_PER_SECOND_COLUMN,
} from '@classic/helpers/videoMatrix';
import { getModelPricingCurrencyConfig } from '@classic/helpers/modelPriceCurrency';
import {
  parseTiersFromExpr,
  selectHeadlineTier,
} from '@classic/helpers/billingExprTerms';
import { arkBillingTierLabel } from '@classic/helpers/arkBilling';
import { getExprPriceScale } from '@classic/helpers/exprPrice';
import { BILLING_PRICING_VARS } from '@classic/constants/billing.constants';
import { formatPriceWithCeiling } from '@classic/helpers/priceFormat';
import {
  getGroupDiscountInfo,
  getNormalRatio,
  getTimePriceDelta,
  clampTimeLabel,
  buildTimeWindowRows,
  formatTimePrices,
  DISCOUNT_HEX,
} from '@classic/helpers/discount';
import {
  getModelCoverage,
  buildEntitlementBadges,
  buildCoverageTooltip,
  remainingCount,
} from '@classic/helpers/entitlementPricing';
import {
  MODEL_CATEGORIES,
  buildModelCategoryIndex,
  resolveModelCategory,
} from '@classic/constants/playgroundAdmin.constants';
import { isPointsEligible } from '@classic/helpers/pointsEligibility';

import { showError } from '../shims/classic-utils';

const PAGE = 30;

// 套餐权益角标配色。与 PC 端 buildEntitlementBadges 给出的 Semi 色名一一对应；
// 手机端没有 Semi 色板，只能落成十六进制。
const ENTITLEMENT_HEX = {
  violet: { bg: '#f4f0ff', fg: '#6b3fd4' },
  green: { bg: '#f0fff4', fg: '#1f8a3e' },
  teal: { bg: '#e6fffb', fg: '#08979c' },
  amber: { bg: '#fffbe6', fg: '#ad8b00' },
};

// 模型广场：搜索 + 分组/大类筛选 + 紧凑列表 + 点击查看详情。
// 手机端不做供应商筛选（供应商有二十多家，胶囊铺满两屏还选不准），供应商信息在列表行里展示。
const Models = () => {
  const navigate = useNavigate();
  const [statusState] = useContext(StatusContext);
  const [models, setModels] = useState([]);
  const [vendors, setVendors] = useState([]);
  const [groupRatioMap, setGroupRatioMap] = useState({});
  // 分组 -> 模型 -> 时段折扣展示数据。只用来渲染角标和详情里的分时表：
  // 价格本身已含时段系数（后端折进了 group_model_ratio），这里再乘就是乘两遍。
  const [groupTimeRatioMap, setGroupTimeRatioMap] = useState({});
  // 分组 -> 模型 -> 此刻生效的补全倍率（稀疏）。分时段价目可不等比例变化，
  // 算输出价必须用它，否则「闲时输入 1/输出 7」会被显示成 1/4。
  const [groupComponentScaleMap, setGroupComponentScaleMap] = useState({});
  // 分组内按模型的倍率。后端已展开通配并算完三层，这里只查表（同 PC getEffectiveGroupRatio）
  const [groupModelRatioMap, setGroupModelRatioMap] = useState({});
  const [usableGroupMap, setUsableGroupMap] = useState({});
  const [pointsConfig, setPointsConfig] = useState({
    enabled: false,
    quotaPerPoint: 0,
    enabledGroups: [],
    enabledModels: null,
  });
  // 当前用户套餐对各模型的覆盖。未登录 / 无套餐 / 没覆盖任何模型时后端都给 null，
  // 此时页面必须与没有这个功能时完全一致。
  const [entitlementCoverage, setEntitlementCoverage] = useState(null);
  const [keyword, setKeyword] = useState('');
  const [group, setGroup] = useState('');
  const [category, setCategory] = useState('');
  const [limit, setLimit] = useState(PAGE);
  const [detail, setDetail] = useState(null);
  const [filterVisible, setFilterVisible] = useState(false);

  useEffect(() => {
    const load = async () => {
      try {
        const res = await API.get('/api/pricing');
        if (res.data.success) {
          setModels(res.data.data || []);
          setVendors(res.data.vendors || []);
          setGroupRatioMap(res.data.group_ratio || {});
          setGroupTimeRatioMap(res.data.group_time_ratio || {});
          setGroupComponentScaleMap(res.data.group_model_component_scale || {});
          setGroupModelRatioMap(res.data.group_model_ratio || {});
          setUsableGroupMap(res.data.usable_group || {});
          setEntitlementCoverage(res.data.entitlement_coverage || null);
          setPointsConfig({
            enabled: !!res.data.points_enabled,
            quotaPerPoint: Number(res.data.quota_per_point) || 0,
            enabledGroups: res.data.points_enabled_groups || [],
            // null = 后端未启用渠道白名单，退回只看分组的旧口径
            enabledModels: res.data.points_enabled_models ?? null,
          });
        } else {
          showError(res.data.message);
        }
      } catch (e) {
        showError(e);
      }
    };
    load();
  }, []);

  const vendorName = (id) => vendors.find((v) => v.id === id)?.name || '';

  const supportsPoints = (model) =>
    isPointsEligible(model, {
      pointsConfig,
      selectedGroup: group || 'all',
    });

  const siteStatus = useMemo(() => {
    if (statusState?.status) return statusState.status;
    try {
      return JSON.parse(localStorage.getItem('status') || '{}');
    } catch (e) {
      return {};
    }
  }, [statusState?.status]);

  // 大类索引来自 /api/status 的四份体验区 ModelConfig（与 PC 端同一判定）。
  const categoryIndex = useMemo(
    () => buildModelCategoryIndex(siteStatus),
    [siteStatus],
  );

  // 只列当前用户真能用的分组（/api/pricing 的 usable_group 已按用户分组裁剪）。
  // 与 enable_groups 取交集是为了不出现「点了没结果」的空胶囊——后端只按「模型至少
  // 命中一个可用分组」过滤模型，模型自身的 enable_groups 里仍可能带着用户无权的分组。
  const groups = useMemo(() => {
    const usable = new Set(
      Object.keys(usableGroupMap).filter((g) => g !== '' && g !== 'auto'),
    );
    const set = new Set();
    models.forEach((m) =>
      (m.enable_groups || []).forEach((g) => {
        if (usable.has(g)) set.add(g);
      }),
    );
    return Array.from(set);
  }, [models, usableGroupMap]);

  // 只保留本站真有模型的大类，避免出现点了没结果的空胶囊。
  const categories = useMemo(() => {
    const counted = new Set(
      models.map((m) => resolveModelCategory(m, categoryIndex)),
    );
    return MODEL_CATEGORIES.filter((c) => counted.has(c.key));
  }, [models, categoryIndex]);

  const filtered = useMemo(() => {
    const kw = keyword.trim().toLowerCase();
    return models.filter((m) => {
      if (kw && !(m.model_name || '').toLowerCase().includes(kw)) return false;
      if (group && !(m.enable_groups || []).includes(group)) return false;
      if (category && resolveModelCategory(m, categoryIndex) !== category)
        return false;
      return true;
    });
  }, [models, keyword, group, category, categoryIndex]);

  useEffect(() => {
    setLimit(PAGE);
  }, [keyword, group, category]);

  // 价格口径与 PC 端一致（helpers/utils.jsx calculateModelPrice）：
  // 按量:输入价 = model_ratio × 分组倍率 → ¥/1M tokens；按次:价格 × 分组倍率。
  // 定价配置存的就是人民币，只有展示币种需要折算。
  //
  // 分组倍率：选中胶囊时就用该分组；「全部分组」时与 PC 的「最优倍率视图」同源
  // （calculateModelPrice 里 selectedGroup === 'all' 的分支）——逐个模型在它自己的
  // enable_groups 里取最低倍率，而不是拿当前登录用户的分组去套：后者在用户分组倍率
  // 为 0 时，会把该分组根本挂不到渠道、压根用不了的模型也一并乘成 0 元。
  // 0 是合法倍率（免费分组），照常参与比较，不做剔除——同 helpers/videoMatrix.js 的结论。
  //
  // 分组倍率不再是整组一个数：管理员可给分组内单个模型配折扣，后端在 group_model_ratio
  // 里下发终值。比最低倍率时必须比**该模型在各分组下的实际倍率**，拿基础倍率挑出来的
  // 「最优分组」配了折扣后可能根本不是最便宜的那个。
  const effectiveRatio = (g, modelName) => {
    const perModel = groupModelRatioMap[g]?.[modelName];
    return perModel !== undefined ? perModel : groupRatioMap[g];
  };
  const resolveGroupRatio = (m) => {
    if (group)
      return { group, ratio: effectiveRatio(group, m.model_name) ?? 1 };
    const candidates = (m.enable_groups || [])
      .map((g) => ({ group: g, ratio: effectiveRatio(g, m.model_name) }))
      .filter((c) => typeof c.ratio === 'number');
    if (!candidates.length) return { group: '', ratio: 1 };
    return candidates.reduce((a, b) => (b.ratio < a.ratio ? b : a));
  };
  // 动态计费（tiered_expr）：表达式才是定价事实，静态倍率会误导（同 PC 判定）
  const isDynamic = (m) => m.billing_mode === 'tiered_expr' && !!m.billing_expr;

  // 视频计费矩阵：实收按「分辨率 × 输入是否含视频」查表，与 model_ratio 无关——
  // 后者只是提交时的预扣锚点。不单独判的话列表会显示锚点价（480p 实际 ¥46 却显示
  // ¥51），详情还会算出一个「输出价格」——视频模型根本没有输出价这回事。
  // 判定与 PC 端 calculateModelPrice 同源，见 docs/video-billing-matrix-design.md §2.6。
  const isVideoMatrix = (m) => !!m.video_pricing?.mode;

  // 直接复用 PC 端的摊平实现，不再抄一份：它已处理好「0 倍率是合法值」与
  // 「按折算前的原始价过滤未配置格子」两个坑，抄一份就意味着以后要修两遍
  // ——排序那个 bug 就是因为抄了三份才出现三次。
  const videoMatrixCells = (m) =>
    flattenVideoMatrix(m.video_pricing, resolveGroupRatio(m).ratio);
  const perImagePricing = (m) =>
    flattenPerImagePricing(m.video_pricing, resolveGroupRatio(m).ratio);

  // 与 PC 端共用同一份格式化（含「≥0.001 向上取整、更小则四舍五入」的规则）。
  // 原先这里是手抄的一份拷贝，两端各改一次就会漂移。
  const formatPrice = formatPriceWithCeiling;

  // 折扣标签。口径与 PC 端共用 getGroupDiscountInfo，两端各写一份必然漂移，
  // 而漂移的表现是同一个模型在手机和电脑上显示不同的折扣。
  // normalRatio 传「常规价终值」时角标就是固定折扣；不传则退回此刻价（旧口径）。
  const discountTag = (ratio, normalRatio) => {
    const d = getGroupDiscountInfo(
      Number.isFinite(Number(normalRatio)) ? Number(normalRatio) : ratio,
    );
    if (!d) return null;
    const c = DISCOUNT_HEX[d.color] || DISCOUNT_HEX.amber;
    return (
      <span
        style={{
          flexShrink: 0,
          fontSize: 11,
          lineHeight: '16px',
          padding: '0 6px',
          borderRadius: 8,
          background: c.bg,
          color: c.fg,
        }}
      >
        {d.text}
      </span>
    );
  };

  // 时段价标签：此刻价目与常规价不同才出现。与折扣角标并列而不合并——
  // 角标是合同折扣（永不随时段变），这里回答的是「现在贵一点还是便宜一点」。
  const timePriceTag = (m) => {
    const delta = getTimePriceDelta(
      groupTimeRatioMap,
      resolveGroupRatio(m).group,
      m.model_name,
      resolveGroupRatio(m).ratio,
    );
    if (!delta) return null;
    const c = DISCOUNT_HEX[delta.cheaper ? 'cyan' : 'orange'];
    return (
      <span
        style={{
          flexShrink: 0,
          fontSize: 11,
          lineHeight: '16px',
          padding: '0 6px',
          borderRadius: 8,
          background: c.bg,
          color: c.fg,
        }}
      >
        {clampTimeLabel(delta.label || (delta.cheaper ? '闲时' : '高峰'))}
      </span>
    );
  };

  const entitlementBadgeStyle = (color) => {
    const c = ENTITLEMENT_HEX[color] || ENTITLEMENT_HEX.violet;
    return {
      flexShrink: 0,
      fontSize: 11,
      lineHeight: '16px',
      padding: '0 6px',
      borderRadius: 8,
      background: c.bg,
      color: c.fg,
    };
  };

  // 列表行只出一个角标（套餐名）：行宽本来就被模型名和价格挤满，
  // 次数、限渠道、多套餐说明都放进点开后的详情（设计 §8.2）。
  const entitlementTag = (m) => {
    const badge = buildEntitlementBadges(
      getModelCoverage(entitlementCoverage, m.model_name),
    )[0];
    if (!badge) return null;
    return <span style={entitlementBadgeStyle(badge.color)}>{badge.text}</span>;
  };

  const inputPricePerM = (m) => m.model_ratio * resolveGroupRatio(m).ratio;

  // 此刻生效的补全倍率 = 基础补全倍率 × 输出分量的时段折算系数
  const completionRatioOf = (m) => {
    const g = resolveGroupRatio(m).group;
    const scale = Number(groupComponentScaleMap?.[g]?.[m.model_name]?.output);
    return Number(m.completion_ratio || 1) * (scale > 0 ? scale : 1);
  };
  // 折前价：少乘一个分组倍率。仅在有折扣时给，用于详情里的划线对比。
  const originalInputPricePerM = (m) => m.model_ratio;
  const displayPrice = (model, cnyValue, precision = 2) => {
    const { symbol, ratePerCny } = getModelPricingCurrencyConfig(model);
    return `${symbol}${formatPrice(cnyValue * ratePerCny, precision)}`;
  };

  const dynamicTiers = (model) =>
    parseTiersFromExpr(model.billing_expr, model.source_rate);
  const dynamicPriceLines = (model, tier) =>
    !tier || tier.indivisible
      ? []
      : BILLING_PRICING_VARS.filter(
          ({ field }) => tier[field] !== undefined,
        ).map(({ field, label, unit }) => ({
          field,
          label,
          unit,
          amount: displayPrice(
            model,
            tier[field] *
              getExprPriceScale(model.billing_expr) *
              resolveGroupRatio(model).ratio,
            field === 'cacheStoragePrice' ? 3 : 2,
          ),
        }));

  const priceText = (m) => {
    if (!getModelPricingCurrencyConfig(m)) return '价格暂不可用';
    if (isDynamic(m)) {
      const [firstPrice] = dynamicPriceLines(
        m,
        selectHeadlineTier(dynamicTiers(m)),
      );
      return firstPrice ? `${firstPrice.amount}/1M · 动态计费` : '动态计费';
    }
    if (isVideoMatrix(m)) {
      if (m.video_pricing.mode === 'per_image') {
        const range = perImagePriceRange(
          m.video_pricing,
          resolveGroupRatio(m).ratio,
        );
        if (!range) return '场景计费';
        const lo = displayPrice(m, range.lo);
        const hi = displayPrice(m, range.hi);
        const priceText = lo === hi ? lo : `${lo}~${hi}`;
        return `${priceText}/张 · ${range.tierCount} 档${
          range.inputImagePrice != null
            ? ` · 参考图 ${displayPrice(m, range.inputImagePrice)}/张`
            : ''
        }`;
      }
      // 矩阵有多格，列表里放不下，给区间；逐格价目在详情里。
      const cells = videoMatrixCells(m);
      if (!cells.length) return '场景计费';
      const prices = cells.map((c) => c.priceCNY);
      const lo = Math.min(...prices);
      const hi = Math.max(...prices);
      // 三种模式，不能用 token 一个布尔切：per_second 落进 else 会显示「/次」，
      // 而它是每秒单价，10 秒的片子会被读成和 1 秒一个价。
      const unit =
        m.video_pricing.mode === 'token'
          ? '/1M'
          : m.video_pricing.mode === 'per_second'
            ? '/秒'
            : '/次';
      return lo === hi
        ? `${displayPrice(m, lo)}${unit}`
        : `${displayPrice(m, lo)}~${displayPrice(m, hi)}${unit}`;
    }
    return m.quota_type === 1
      ? `${displayPrice(m, m.model_price * resolveGroupRatio(m).ratio)}/次`
      : `${displayPrice(m, inputPricePerM(m))}/1M`;
  };
  const detailPricingGroup = detail
    ? resolveGroupRatio(detail)
    : { group: '', ratio: 1 };
  // 详情里的「可用分组」同样只列用户有权的那部分（同 PC ModelPricingTable 的取交集）
  const detailUsableGroups = (detail?.enable_groups || []).filter(
    (g) => g !== '' && g !== 'auto' && usableGroupMap[g] !== undefined,
  );
  const activeFilterCount = Number(Boolean(group)) + Number(Boolean(category));
  const selectedCategoryLabel =
    MODEL_CATEGORIES.find((c) => c.key === category)?.label || '全部大类';

  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <NavBar onBack={() => navigate(-1)}>模型广场</NavBar>
      <div style={{ background: '#fff', paddingBottom: 2 }}>
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '10px 12px 6px',
          }}
        >
          <SearchBar
            placeholder='搜索模型名称'
            value={keyword}
            onChange={setKeyword}
            style={{ flex: 1 }}
          />
          <Button
            size='small'
            fill='outline'
            onClick={() => setFilterVisible(true)}
            style={{
              '--border-radius': '18px',
              flexShrink: 0,
              height: 36,
              padding: '0 12px',
            }}
          >
            <span
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
              }}
            >
              <FilterOutline />
              筛选{activeFilterCount > 0 ? ` ${activeFilterCount}` : ''}
            </span>
          </Button>
        </div>
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            gap: 8,
            padding: '0 14px 8px',
            color: '#9aa1ad',
            fontSize: 11.5,
          }}
        >
          <span
            style={{
              minWidth: 0,
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap',
            }}
          >
            {group || '全部分组'} · {selectedCategoryLabel}
          </span>
          <span style={{ flexShrink: 0 }}>{filtered.length} 个模型</span>
        </div>
      </div>

      <div style={{ flex: 1, overflowY: 'auto' }}>
        <div
          style={{
            margin: 12,
            borderRadius: 'var(--card-radius)',
            overflow: 'hidden',
            border: 'var(--card-border)',
            boxShadow: 'var(--card-shadow)',
            background: '#fff',
          }}
        >
          {filtered.slice(0, limit).map((m, idx) => (
            <div
              key={m.model_name}
              onClick={() => setDetail(m)}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 10,
                padding: '13px 14px',
                borderTop: idx === 0 ? 'none' : '0.5px solid #f0f1f5',
              }}
            >
              <div style={{ flex: 1, minWidth: 0 }}>
                <div
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 6,
                    minWidth: 0,
                  }}
                >
                  <div
                    style={{
                      fontWeight: 500,
                      fontSize: 14.5,
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                      whiteSpace: 'nowrap',
                    }}
                  >
                    {m.model_name}
                  </div>
                  {supportsPoints(m) && (
                    <span
                      className='m-model-points-badge'
                      title='可用积分抵扣，实际消耗以账单为准'
                      aria-label='可用积分抵扣'
                    >
                      积分
                    </span>
                  )}
                  {discountTag(
                    resolveGroupRatio(m).ratio,
                    // 有分时规则时用后端算好的固定折扣（= 终值 ÷ 此刻目录倍率），
                    // 否则退回常规价比值。角标任何时刻都不该随时段变。
                    Number(
                      groupTimeRatioMap?.[resolveGroupRatio(m).group]?.[
                        m.model_name
                      ]?.discount_ratio,
                    ) ||
                      getNormalRatio(
                        groupTimeRatioMap,
                        resolveGroupRatio(m).group,
                        m.model_name,
                        undefined,
                      ),
                  )}
                  {timePriceTag(m)}
                  {entitlementTag(m)}
                </div>
                {vendorName(m.vendor_id) && (
                  <div
                    style={{ fontSize: 11.5, color: '#9aa1ad', marginTop: 2 }}
                  >
                    {vendorName(m.vendor_id)}
                  </div>
                )}
              </div>
              <div
                style={{
                  flexShrink: 0,
                  fontSize: 13,
                  color: 'var(--brand-primary)',
                  fontVariantNumeric: 'tabular-nums',
                }}
              >
                {priceText(m)}
              </div>
            </div>
          ))}
          {filtered.length === 0 && (
            <p style={{ textAlign: 'center', color: '#9aa1ad', padding: 32 }}>
              没有匹配的模型
            </p>
          )}
        </div>
        <InfiniteScroll
          loadMore={async () => setLimit((l) => l + PAGE)}
          hasMore={limit < filtered.length}
        />
      </div>

      <Popup
        visible={filterVisible}
        onMaskClick={() => setFilterVisible(false)}
        bodyStyle={{
          maxHeight: '72vh',
          overflowY: 'auto',
          borderTopLeftRadius: 20,
          borderTopRightRadius: 20,
          padding: 16,
          paddingBottom: 'calc(16px + var(--safe-area-inset-bottom))',
        }}
      >
        <div style={{ fontWeight: 600, fontSize: 16, marginBottom: 16 }}>
          筛选模型
        </div>
        {categories.length > 0 && (
          <div style={{ marginBottom: 18 }}>
            <div style={{ fontSize: 12, color: '#9aa1ad', marginBottom: 8 }}>
              模型大类
            </div>
            <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
              <div
                className={`m-config-chip${category === '' ? ' active' : ''}`}
                onClick={() => setCategory('')}
              >
                全部大类
              </div>
              {categories.map((item) => (
                <div
                  key={item.key}
                  className={`m-config-chip${category === item.key ? ' active' : ''}`}
                  onClick={() => setCategory(item.key)}
                >
                  {item.label}
                </div>
              ))}
            </div>
          </div>
        )}
        {groups.length > 0 && (
          <div style={{ marginBottom: 20 }}>
            <div style={{ fontSize: 12, color: '#9aa1ad', marginBottom: 8 }}>
              分组
            </div>
            <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
              <div
                className={`m-config-chip${group === '' ? ' active' : ''}`}
                onClick={() => setGroup('')}
              >
                全部分组
              </div>
              {groups.map((item) => (
                <div
                  key={item}
                  className={`m-config-chip${group === item ? ' active' : ''}`}
                  onClick={() => setGroup(item)}
                >
                  {item}
                </div>
              ))}
            </div>
          </div>
        )}
        <div style={{ display: 'flex', gap: 10 }}>
          <Button
            block
            fill='outline'
            onClick={() => {
              setGroup('');
              setCategory('');
            }}
          >
            重置
          </Button>
          <Button block color='primary' onClick={() => setFilterVisible(false)}>
            完成
          </Button>
        </div>
      </Popup>

      <Popup
        visible={!!detail}
        onMaskClick={() => setDetail(null)}
        bodyStyle={{
          borderTopLeftRadius: 20,
          borderTopRightRadius: 20,
          padding: 16,
          paddingBottom: 'calc(16px + var(--safe-area-inset-bottom))',
        }}
      >
        {detail && (
          <div>
            <div
              style={{ fontWeight: 600, fontSize: 16, wordBreak: 'break-all' }}
            >
              {detail.model_name}
            </div>
            <div
              style={{
                marginTop: 8,
                display: 'flex',
                gap: 6,
                flexWrap: 'wrap',
              }}
            >
              <span
                className={`m-badge ${detail.quota_type === 1 ? 'pending' : 'info'}`}
              >
                {isDynamic(detail)
                  ? '动态计费'
                  : isVideoMatrix(detail)
                    ? '场景计费'
                    : detail.quota_type === 1
                      ? '按次计费'
                      : '按量计费'}
              </span>
              {vendorName(detail.vendor_id) && (
                <span className='m-badge info'>
                  {vendorName(detail.vendor_id)}
                </span>
              )}
              {supportsPoints(detail) && (
                <span
                  className='m-model-points-badge'
                  title='可用积分抵扣，实际消耗以账单为准'
                  aria-label='可用积分抵扣'
                >
                  积分
                </span>
              )}
              {discountTag(
                detailPricingGroup.ratio,
                Number(
                  groupTimeRatioMap?.[detailPricingGroup.group]?.[
                    detail.model_name
                  ]?.discount_ratio,
                ) ||
                  getNormalRatio(
                    groupTimeRatioMap,
                    detailPricingGroup.group,
                    detail.model_name,
                    undefined,
                  ),
              )}
            </div>
            {!getModelPricingCurrencyConfig(detail) ? (
              <p>价格暂不可用</p>
            ) : isVideoMatrix(detail) ? (
              // 交叉表：纵轴分辨率、横轴场景。与配置页和 PC 端同一版式，
              // 手机窄屏下按行堆叠更好读，故用「分辨率 + 场景」两列。
              <div style={{ marginTop: 12 }}>
                {detail.video_pricing.mode === 'per_image' ? (
                  <>
                    <div
                      style={{ fontSize: 12, color: '#9aa1ad', marginBottom: 6 }}
                    >
                      单位：{getModelPricingCurrencyConfig(detail).symbol} / 张
                    </div>
                    {(perImagePricing(detail)?.tiers || []).map((tier, index, tiers) => (
                      <div
                        key={tier.maxPixels}
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          alignItems: 'baseline',
                          fontSize: 14,
                          color: '#374151',
                          padding: '4px 0',
                          borderBottom: '1px solid #f1f2f4',
                        }}
                      >
                        <span>
                          <strong>{perImagePixelRangeLabel(tiers, index)}</strong>
                        </span>
                        <strong>
                          {tier.originalPriceCNY != null && (
                            <span
                              style={{
                                color: '#9aa1ad',
                                textDecoration: 'line-through',
                                marginRight: 4,
                                fontWeight: 400,
                              }}
                            >
                              {displayPrice(detail, tier.originalPriceCNY)}
                            </span>
                          )}
                          {displayPrice(detail, tier.priceCNY)}
                        </strong>
                      </div>
                    ))}
                    {perImagePricing(detail)?.inputImage && (
                      <div
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          fontSize: 14,
                          color: '#374151',
                          padding: '4px 0',
                        }}
                      >
                        <strong>参考图</strong>
                        <strong>
                          {displayPrice(
                            detail,
                            perImagePricing(detail).inputImage.priceCNY,
                          )}
                        </strong>
                      </div>
                    )}
                  </>
                ) : (
                  <>
                    <div
                      style={{ fontSize: 12, color: '#9aa1ad', marginBottom: 6 }}
                    >
                      单位：{getModelPricingCurrencyConfig(detail).symbol} /{' '}
                      {detail.video_pricing.mode === 'token'
                        ? '1M tokens'
                        : detail.video_pricing.mode === 'per_second'
                          ? '秒'
                          : '次'}
                    </div>
                    {videoMatrixCells(detail).map((cell) => (
                  <div
                    key={`${cell.resolution}-${cell.column}`}
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'baseline',
                      fontSize: 14,
                      color: '#374151',
                      padding: '4px 0',
                      borderBottom: '1px solid #f1f2f4',
                    }}
                  >
                    <span>
                      <strong>{cell.resolution}</strong>
                      <span style={{ color: '#9aa1ad', marginLeft: 6 }}>
                        {detail.video_pricing.mode === 'token'
                          ? cell.column === 'without_video'
                            ? '输入不含视频'
                            : '输入包含视频'
                          : cell.column === VIDEO_PER_SECOND_COLUMN
                            ? '每秒单价'
                            : `${cell.column} 秒`}
                      </span>
                    </span>
                    <strong>
                      {cell.originalPriceCNY != null && (
                        <span
                          style={{
                            color: '#9aa1ad',
                            textDecoration: 'line-through',
                            marginRight: 4,
                            fontWeight: 400,
                          }}
                        >
                          {displayPrice(detail, cell.originalPriceCNY)}
                        </span>
                      )}
                      {displayPrice(detail, cell.priceCNY)}
                    </strong>
                  </div>
                    ))}
                  </>
                )}
              </div>
            ) : (
              <div style={{ fontSize: 14, color: '#374151', marginTop: 12 }}>
                {isDynamic(detail) ? (
                  <div>
                    {(dynamicTiers(detail).length
                      ? dynamicTiers(detail)
                      : [null]
                    ).map((tier, index) => {
                      const prices = dynamicPriceLines(detail, tier);
                      return (
                        <div key={index} style={{ marginBottom: 8 }}>
                          <strong>
                            {tier?.label ? arkBillingTierLabel(tier.label) : '默认'}
                          </strong>
                          {prices.length ? (
                            prices.map(({ field, label, amount, unit }) => (
                              <div key={field}>
                                {label} {amount}{' '}
                                {unit ? unit.replace('元/', '/') : '/ 1M Tokens'}
                              </div>
                            ))
                          ) : (
                            <div>单价不可拆分</div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                ) : detail.quota_type === 1 ? (
                  // 划线原价的口径同下面按量计费那支：少乘一个分组倍率。
                  // 自建媒体模型几乎全是按次，折扣力度也最大，不给对比价看不出来。
                  <div>
                    单次价格：
                    {detailPricingGroup.ratio < 1 && (
                      <span
                        style={{
                          color: '#9aa1ad',
                          textDecoration: 'line-through',
                          marginRight: 4,
                        }}
                      >
                        {displayPrice(detail, detail.model_price)}
                      </span>
                    )}
                    {displayPrice(
                      detail,
                      detail.model_price * detailPricingGroup.ratio,
                    )}
                  </div>
                ) : (
                  // 有折扣时给划线原价，让「便宜了多少」看得见；无折扣时
                  // originalInputPrice 为 null，渲染成和以前一样的单价行。
                  <div
                    style={{ display: 'flex', flexDirection: 'column', gap: 4 }}
                  >
                    <div>
                      输入{' '}
                      {detailPricingGroup.ratio < 1 && (
                        <span
                          style={{
                            color: '#9aa1ad',
                            textDecoration: 'line-through',
                            marginRight: 4,
                          }}
                        >
                          {displayPrice(detail, originalInputPricePerM(detail))}
                        </span>
                      )}
                      {displayPrice(detail, inputPricePerM(detail))} / 1M Tokens
                    </div>
                    <div>
                      输出{' '}
                      {detailPricingGroup.ratio < 1 && (
                        <span
                          style={{
                            color: '#9aa1ad',
                            textDecoration: 'line-through',
                            marginRight: 4,
                          }}
                        >
                          {displayPrice(
                            detail,
                            originalInputPricePerM(detail) *
                              completionRatioOf(detail),
                          )}
                        </span>
                      )}
                      {displayPrice(
                        detail,
                        inputPricePerM(detail) * completionRatioOf(detail),
                      )}{' '}
                      / 1M Tokens
                    </div>
                  </div>
                )}
              </div>
            )}
            {(() => {
              // 与 PC 端共用同一份行构造（@classic/helpers/discount 的
              // buildTimeWindowRows）：两端各写一份必然漂移，而漂移的表现是
              // 同一个模型在手机和电脑上看到不同的分时价目。「其余时段」那行
              // 此前手机端完全没有，用户看不出未命中时段时按几折付。
              const rows = buildTimeWindowRows({
                usableGroup: Object.fromEntries(
                  (detail.enable_groups || []).map((g) => [g, g]),
                ),
                modelEnableGroups: detail.enable_groups || [],
                groupTimeRatio: groupTimeRatioMap,
                modelName: detail.model_name,
                normalLabel: '其余时段',
              });
              if (rows.length === 0) return null;
              // 与 PC 端同口径：全部窗口是动态目录价时标题换「动态目录价」，
              // catalog 行在时段名后列已配置的绝对价目。
              const modes = new Set(
                rows.filter((r) => r.priceMode).map((r) => r.priceMode),
              );
              const allCatalog = modes.size === 1 && modes.has('catalog');
              return (
                <div style={{ marginTop: 12 }}>
                  <div
                    style={{ fontSize: 12, color: '#9aa1ad', marginBottom: 6 }}
                  >
                    {allCatalog
                      ? '动态目录价（各时段独立价目，分组折扣照常叠加）'
                      : '分时定价（命中时段时取代分组折扣）'}
                  </div>
                  {rows.map((r) => {
                    const priceText =
                      r.priceMode === 'catalog' &&
                      getModelPricingCurrencyConfig(detail)
                        ? formatTimePrices(
                            r.prices,
                            undefined,
                            3,
                            getModelPricingCurrencyConfig(detail).symbol,
                          )
                        : '';
                    return (
                      <div
                        key={r.key}
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          fontSize: 13,
                          lineHeight: '22px',
                        }}
                      >
                        <span style={{ color: '#6b7280' }}>
                          {r.range}
                          {priceText ? ` · ${priceText}` : ''}
                          {r.active ? ' · 进行中' : ''}
                        </span>
                        <span style={{ color: DISCOUNT_HEX.cyan.fg }}>
                          {r.discount?.text}
                        </span>
                      </div>
                    );
                  })}
                </div>
              );
            })()}
            {(() => {
              const cov = getModelCoverage(
                entitlementCoverage,
                detail.model_name,
              );
              if (!cov) return null;
              const left = remainingCount(cov);
              const multi = buildCoverageTooltip(cov);
              return (
                <div style={{ marginTop: 12 }}>
                  <div
                    style={{ fontSize: 12, color: '#9aa1ad', marginBottom: 6 }}
                  >
                    套餐权益
                  </div>
                  <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                    {buildEntitlementBadges(cov).map((b) => (
                      <span key={b.key} style={entitlementBadgeStyle(b.color)}>
                        {b.text}
                      </span>
                    ))}
                  </div>
                  {left !== null && (
                    <div style={{ fontSize: 13, marginTop: 6 }}>
                      本期剩余 {left} 次
                    </div>
                  )}
                  {multi && (
                    <div
                      style={{
                        fontSize: 12,
                        color: '#6b7280',
                        marginTop: 6,
                        whiteSpace: 'pre-line',
                      }}
                    >
                      {multi}
                    </div>
                  )}
                </div>
              );
            })()}
            {detail.description && (
              <div style={{ fontSize: 13, color: '#6b7280', marginTop: 8 }}>
                {detail.description}
              </div>
            )}
            {detailUsableGroups.length > 0 && (
              <div style={{ marginTop: 12 }}>
                <div
                  style={{ fontSize: 12, color: '#9aa1ad', marginBottom: 6 }}
                >
                  可用分组
                </div>
                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                  {detailUsableGroups.map((g) => (
                    <Tag key={g} color='default' fill='outline'>
                      {g}
                    </Tag>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}
      </Popup>
    </div>
  );
};

export default Models;
