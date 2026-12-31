import React, {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  Banner,
  Button,
  Card,
  Checkbox,
  DatePicker,
  Input,
  Modal,
  Space,
  Table,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import dayjs from 'dayjs';
import { API, showError, showSuccess } from '../../helpers';
import formatCompactNumber from './numberUtils';
import {
  BEIJING_TIME_ZONE,
  DATE_FORMAT,
  recentRangeExcludingToday,
  shiftDateString,
  todayString,
  yesterdayString,
} from './dateUtils';
import VolcanoAccountsModal from './components/VolcanoAccountsModal';
import ConsumptionChartCard from './components/ConsumptionChartCard';
import ChartConfigModal from './components/ChartConfigModal';
import {
  loadChartViewPreference,
  normalizeChartViewMode,
  saveChartViewPreference,
} from './chartConfig';
import { buildChartRows, decorateDailyRowsWithCompleteness } from './chartData';

const { Text, Title } = Typography;
// Semi DatePicker 底层用 date-fns 的 token：YYYY 会抛 RangeError，必须用 yyyy / dd。
const DATE_PICKER_FORMAT = 'yyyy-MM-dd';

const toNumber = (value) => {
  const n = Number(value);
  return Number.isFinite(n) ? n : 0;
};

const formatNumber = (value) => toNumber(value).toLocaleString('zh-CN');
const formatCompact = formatCompactNumber;

const formatSyncedAt = (timestamp) => {
  const ts = toNumber(timestamp);
  if (ts <= 0) return '';
  return dayjs.unix(ts).tz(BEIJING_TIME_ZONE).format('YYYY-MM-DD HH:mm');
};

const formatAmountFromMicros = (micros) => {
  const amount = toNumber(micros) / 1e6;
  return `¥${amount.toLocaleString('zh-CN', {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  })}`;
};

function StatCard({ label, value, rawValue, extra }) {
  return (
    <Card className='!rounded-xl' bodyStyle={{ padding: 16 }}>
      <Text type='tertiary'>{label}</Text>
      <div
        className='text-2xl font-semibold text-gray-800 mt-1'
        title={rawValue === undefined ? undefined : formatNumber(rawValue)}
      >
        {value}
      </div>
      {extra}
    </Card>
  );
}

function BossDashboard() {
  const { t } = useTranslation();
  const requestSeq = useRef(0);

  const [startDate, setStartDate] = useState(yesterdayString);
  const [endDate, setEndDate] = useState(yesterdayString);
  const [activeRange, setActiveRange] = useState(1);
  const [data, setData] = useState(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const [configVisible, setConfigVisible] = useState(false);
  const [configLoading, setConfigLoading] = useState(false);
  const [configLoaded, setConfigLoaded] = useState(false);
  const [configLoadError, setConfigLoadError] = useState('');
  const [savingConfig, setSavingConfig] = useState(false);
  const [channelOptions, setChannelOptions] = useState([]);
  const [selectedChannelIds, setSelectedChannelIds] = useState([]);
  const [channelKeyword, setChannelKeyword] = useState('');
  const [volcanoAccountsVisible, setVolcanoAccountsVisible] = useState(false);
  const [chartConfig, setChartConfig] = useState(null);
  const [chartSourceOptions, setChartSourceOptions] = useState([]);
  const [chartConfigLoading, setChartConfigLoading] = useState(true);
  const [chartConfigError, setChartConfigError] = useState('');
  const [chartConfigVisible, setChartConfigVisible] = useState(false);
  const [chartViewMode, setChartViewMode] = useState(loadChartViewPreference);

  const loadOverview = useCallback(async (start, end) => {
    const seq = ++requestSeq.current;
    setLoading(true);
    setError('');
    try {
      const res = await API.get('/api/boss-dashboard/overview', {
        params: { start_date: start, end_date: end },
      });
      if (seq !== requestSeq.current) return;
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('加载全局看板失败'));
      }
      setData(res.data.data);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      setError(err?.message || t('加载全局看板失败'));
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const yesterday = yesterdayString();
    loadOverview(yesterday, yesterday);
  }, [loadOverview]);

  const loadChartConfig = useCallback(async () => {
    setChartConfigLoading(true);
    setChartConfigError('');
    try {
      const res = await API.get('/api/boss-dashboard/chart-config');
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('加载图表配置失败'));
      }
      const payload = res.data.data || {};
      setChartConfig({
        title: payload.title || '',
        series: Array.isArray(payload.series) ? payload.series : [],
      });
      setChartSourceOptions(
        Array.isArray(payload.source_options) ? payload.source_options : [],
      );
    } catch (err) {
      setChartConfigError(err?.message || t('加载图表配置失败'));
    } finally {
      setChartConfigLoading(false);
    }
  }, []);

  useEffect(() => {
    loadChartConfig();
  }, [loadChartConfig]);

  const handleChartViewChange = (viewMode) => {
    const nextMode = normalizeChartViewMode(viewMode);
    setChartViewMode(nextMode);
    saveChartViewPreference(nextMode);
  };

  const handleChartConfigSaved = (saved) => {
    setChartConfig({
      title: saved.title || '',
      series: Array.isArray(saved.series) ? saved.series : [],
    });
    setChartSourceOptions(
      Array.isArray(saved.sourceOptions) ? saved.sourceOptions : [],
    );
    setChartConfigError('');
  };

  const applyPreset = (days) => {
    const { start, end } = recentRangeExcludingToday(days);
    setStartDate(start);
    setEndDate(end);
    setActiveRange(days);
    loadOverview(start, end);
  };

  const applySingleDay = (daysAgo) => {
    const day = shiftDateString(todayString(), -daysAgo);
    setStartDate(day);
    setEndDate(day);
    setActiveRange(daysAgo);
    loadOverview(day, day);
  };

  const openConfig = async () => {
    setChannelKeyword('');
    setChannelOptions([]);
    setSelectedChannelIds([]);
    setConfigLoadError('');
    setConfigLoaded(false);
    setConfigVisible(true);
    setConfigLoading(true);
    try {
      const res = await API.get('/api/boss-dashboard/config');
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('加载火山渠道名单失败'));
      }
      setChannelOptions(res.data.data.channels || []);
      setSelectedChannelIds(res.data.data.volcano_channel_ids || []);
      setConfigLoaded(true);
    } catch (err) {
      const message = err?.message || t('加载火山渠道名单失败');
      setConfigLoadError(message);
      showError(message);
    } finally {
      setConfigLoading(false);
    }
  };

  const toggleChannel = (id) => {
    setSelectedChannelIds((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );
  };

  const saveConfig = async () => {
    if (configLoading || !configLoaded || configLoadError) {
      return;
    }
    setSavingConfig(true);
    try {
      const res = await API.put('/api/boss-dashboard/config', {
        volcano_channel_ids: selectedChannelIds,
      });
      if (!res.data?.success) {
        throw new Error(res.data?.message || t('保存失败'));
      }
      showSuccess(t('火山渠道名单已保存'));
      setConfigVisible(false);
      await loadOverview(startDate, endDate);
    } catch (err) {
      showError(err?.message || t('保存失败'));
    } finally {
      setSavingConfig(false);
    }
  };

  const newAPI = data?.new_api;
  const silicon = data?.silicon;
  const totals = data?.totals;
  const volcanoChannelIDs = newAPI?.volcano_channel_ids || [];
  const volcano = data?.volcano;
  const volcanoAccounts = volcano?.accounts || [];
  const enabledVolcanoAccountCount = volcanoAccounts.filter(
    (account) => account.enabled,
  ).length;
  const serverToday = data?.today || '';
  const rangeStartDate = data?.range?.start_date || '';
  const rangeEndDate = data?.range?.end_date || '';
  const volcanoDataStartDate = data?.volcano_data_start_date || '';
  const volcanoDataEndDate = data?.volcano_data_end_date || '';
  const yesterday = serverToday ? shiftDateString(serverToday, -1) : '';
  const todayOnly =
    Boolean(serverToday) &&
    rangeStartDate === serverToday &&
    rangeEndDate === serverToday;
  const volcanoTodayDeferred = Boolean(
    serverToday && rangeEndDate >= serverToday,
  );
  const volcanoStartGap = Boolean(
    enabledVolcanoAccountCount > 0 &&
      rangeStartDate &&
      (!volcanoDataStartDate || rangeStartDate < volcanoDataStartDate),
  );
  const volcanoEndGap = Boolean(
    enabledVolcanoAccountCount > 0 &&
      rangeEndDate &&
      (!volcanoDataEndDate || rangeEndDate > volcanoDataEndDate),
  );
  const volcanoCoverageGap = volcanoStartGap || volcanoEndGap;
  const volcanoBannerText = !volcanoCoverageGap
    ? ''
    : todayOnly
      ? t('火山引擎数据为 T+1，今日数据尚未产出，因此今天的火山引擎结果为空。')
      : volcanoTodayDeferred &&
          !volcanoStartGap &&
          volcanoDataEndDate === yesterday
        ? t(
            '火山引擎数据为 T+1，今日尚未出账；当前范围内火山引擎统计截至 {{date}}。',
            { date: volcanoDataEndDate },
          )
        : volcanoDataStartDate && volcanoDataEndDate
          ? t(
              '火山引擎数据在所选范围内未完整覆盖，已完整统计 {{start}} 至 {{end}}；未覆盖日期未计入合计。请到「火山账户」执行同步。',
              { start: volcanoDataStartDate, end: volcanoDataEndDate },
            )
          : t(
              '火山引擎数据尚未完整同步，当前还没有可确认的完整数据。请到「火山账户」执行同步。',
            );
  const siliconUnsyncedDays = (silicon?.daily || []).filter(
    (row) => row.synced === false,
  ).length;

  const missingChannelIDs = useMemo(() => {
    const known = new Set(channelOptions.map((ch) => ch.id));
    return selectedChannelIDsForConfig(selectedChannelIds, known);
  }, [channelOptions, selectedChannelIds]);

  const filteredChannels = useMemo(() => {
    const q = channelKeyword.trim().toLowerCase();
    if (!q) return channelOptions;
    return channelOptions.filter((ch) =>
      `${ch.id} ${ch.name} ${ch.type_name} ${ch.tag || ''}`
        .toLowerCase()
        .includes(q),
    );
  }, [channelOptions, channelKeyword]);

  const dailyRows = useMemo(() => {
    const merged = new Map();
    const ensure = (date) => {
      if (!merged.has(date)) {
        merged.set(date, {
          date,
          newApiTokens: 0,
          newApiRequests: 0,
          siliconTokens: 0,
          siliconRequests: 0,
          siliconSynced: undefined,
          volcanoTokens: 0,
          volcanoRequests: 0,
        });
      }
      return merged.get(date);
    };
    (newAPI?.daily || []).forEach((row) => {
      const item = ensure(row.date);
      item.newApiTokens += toNumber(row.total_tokens);
      item.newApiRequests += toNumber(row.request_count);
    });
    (silicon?.daily || []).forEach((row) => {
      const item = ensure(row.date);
      item.siliconTokens += toNumber(row.total_tokens);
      item.siliconRequests += toNumber(row.request_count);
      item.siliconSynced = row.synced !== false;
    });
    (volcano?.daily || []).forEach((row) => {
      const item = ensure(row.date);
      item.volcanoTokens += toNumber(row.total_tokens);
      item.volcanoRequests += toNumber(row.request_count);
    });
    return Array.from(merged.values()).sort((a, b) =>
      b.date.localeCompare(a.date),
    );
  }, [newAPI, silicon, volcano]);

  const modelColumns = useMemo(
    () => [
      {
        title: t('模型'),
        dataIndex: 'model_name',
        width: 240,
      },
      {
        title: t('总 Token'),
        dataIndex: 'total_tokens',
        width: 150,
        render: (value) => formatNumber(value),
      },
      {
        title: t('输入 Token'),
        dataIndex: 'input_tokens',
        width: 150,
        render: (value) => formatNumber(value),
      },
      {
        title: t('缓存输入'),
        dataIndex: 'cached_input_tokens',
        width: 150,
        render: (value) => formatNumber(value),
      },
      {
        title: t('输出 Token'),
        dataIndex: 'output_tokens',
        width: 150,
        render: (value) => formatNumber(value),
      },
      {
        title: t('调用次数'),
        dataIndex: 'request_count',
        width: 130,
        render: (value) => formatNumber(value),
      },
      {
        title: t('失败次数'),
        dataIndex: 'failure_count',
        width: 120,
        render: (value) => formatNumber(value),
      },
    ],
    [t],
  );

  const dailyColumns = useMemo(
    () => [
      { title: t('日期'), dataIndex: 'date', width: 120 },
      {
        title: t('MaaS平台 Token'),
        dataIndex: 'newApiTokens',
        width: 160,
        render: (value) => formatCompact(value),
      },
      {
        title: t('MaaS平台消费记录'),
        dataIndex: 'newApiRequests',
        width: 140,
        render: (value) => formatNumber(value),
      },
      {
        title: t('910B硅基流动 Token'),
        dataIndex: 'siliconTokens',
        width: 150,
        render: (value, row) =>
          row.siliconSynced === false ? t('未同步') : formatCompact(value),
      },
      {
        title: t('910B硅基流动调用'),
        dataIndex: 'siliconRequests',
        width: 120,
        render: (value, row) =>
          row.siliconSynced === false ? t('未同步') : formatNumber(value),
      },
      {
        title: t('火山引擎 Token'),
        dataIndex: 'volcanoTokens',
        width: 150,
        render: (value, row) => {
          if (row.volcanoMissing) {
            return row.volcanoMissingReason === 't1' ? '—' : t('未同步');
          }
          return formatCompact(value);
        },
      },
      {
        title: t('火山引擎调用'),
        dataIndex: 'volcanoRequests',
        width: 120,
        render: (value, row) => {
          if (row.volcanoMissing) {
            return row.volcanoMissingReason === 't1' ? '—' : t('未同步');
          }
          return formatNumber(value);
        },
      },
      {
        title: t('合计 Token'),
        dataIndex: 'totalTokens',
        width: 150,
        render: (value, row) =>
          row.totalMissing ? (
            <Text type='tertiary'>{t('数据不完整')}</Text>
          ) : (
            formatCompact(value)
          ),
      },
    ],
    [t],
  );

  const dailyDataSource = useMemo(
    () =>
      decorateDailyRowsWithCompleteness(dailyRows, {
        serverToday,
        volcanoTodayDeferred,
        volcanoDataStartDate,
        volcanoDataEndDate,
        enabledVolcanoAccountCount,
      }),
    [
      dailyRows,
      volcanoTodayDeferred,
      serverToday,
      volcanoDataStartDate,
      volcanoDataEndDate,
      enabledVolcanoAccountCount,
    ],
  );

  const chartRows = useMemo(
    () => buildChartRows(dailyDataSource),
    [dailyDataSource],
  );

  const volcanoColumns = useMemo(
    () => [
      {
        title: t('账户'),
        dataIndex: 'name',
        width: 200,
        render: (value, row) => (
          <div>
            <div>{value}</div>
            {row.account_id && (
              <Text type='tertiary' size='small'>
                {row.account_id}
              </Text>
            )}
            {row.last_sync_error && (
              <Text type='danger' size='small' ellipsis={{ showTooltip: true }}>
                {row.last_sync_error}
              </Text>
            )}
          </div>
        ),
      },
      {
        title: t('状态'),
        dataIndex: 'enabled',
        width: 80,
        render: (value) =>
          value ? (
            <Tag color='green'>{t('启用')}</Tag>
          ) : (
            <Tag color='grey'>{t('停用')}</Tag>
          ),
      },
      {
        title: t('总 Token'),
        dataIndex: 'total_tokens',
        width: 150,
        render: (value) => formatNumber(value),
      },
      {
        title: t('输入 Token'),
        dataIndex: 'input_tokens',
        width: 140,
        render: (value) => formatNumber(value),
      },
      {
        title: t('输出 Token'),
        dataIndex: 'output_tokens',
        width: 140,
        render: (value) => formatNumber(value),
      },
      {
        title: t('调用次数'),
        dataIndex: 'request_count',
        width: 120,
        render: (value) => formatNumber(value),
      },
      {
        title: t('火山引擎金额'),
        dataIndex: 'amount_micros',
        width: 130,
        render: (value) => formatAmountFromMicros(value),
      },
      {
        title: t('Token 同步'),
        dataIndex: 'usage_synced_at',
        width: 140,
        render: (value) => formatSyncedAt(value) || '—',
      },
      {
        title: t('账单同步'),
        dataIndex: 'bill_synced_at',
        width: 140,
        render: (value) => formatSyncedAt(value) || '—',
      },
    ],
    [t],
  );

  const siliconFailureRate =
    toNumber(silicon?.request_count) > 0
      ? (toNumber(silicon?.failure_count) / toNumber(silicon?.request_count)) *
        100
      : 0;

  return (
    <div className='mt-[60px] px-2 flex flex-col gap-3'>
      <Card className='!rounded-xl' bodyStyle={{ padding: 16 }}>
        <div className='flex flex-wrap items-start justify-between gap-4'>
          <div>
            <Title heading={3}>{t('全局看板')}</Title>
            <Text type='tertiary'>
              {t('仅管理员可见 · 按北京时间统计 · 可按火山渠道剔除重复消耗')}
            </Text>
          </div>
          <div className='flex flex-wrap items-center gap-2'>
            <Button
              type={activeRange === 0 ? 'primary' : 'tertiary'}
              aria-pressed={activeRange === 0}
              onClick={() => applySingleDay(0)}
            >
              {t('今天')}
            </Button>
            <Button
              type={activeRange === 1 ? 'primary' : 'tertiary'}
              aria-pressed={activeRange === 1}
              onClick={() => applySingleDay(1)}
            >
              {t('昨天')}
            </Button>
            <Button
              type={activeRange === 7 ? 'primary' : 'tertiary'}
              aria-pressed={activeRange === 7}
              onClick={() => applyPreset(7)}
            >
              {t('近 7 天（不包含今天）')}
            </Button>
            <Button
              type={activeRange === 30 ? 'primary' : 'tertiary'}
              aria-pressed={activeRange === 30}
              onClick={() => applyPreset(30)}
            >
              {t('近 30 天（不包含今天）')}
            </Button>
            <Button
              type={activeRange === 92 ? 'primary' : 'tertiary'}
              aria-pressed={activeRange === 92}
              onClick={() => applyPreset(92)}
            >
              {t('近 92 天（不包含今天）')}
            </Button>
            <DatePicker
              type='date'
              value={startDate}
              format={DATE_PICKER_FORMAT}
              style={{ width: 150 }}
              onChange={(value) => {
                if (!value) return;
                setStartDate(dayjs(value).format(DATE_FORMAT));
                setActiveRange(null);
              }}
            />
            <Text type='tertiary'>{t('至')}</Text>
            <DatePicker
              type='date'
              value={endDate}
              format={DATE_PICKER_FORMAT}
              style={{ width: 150 }}
              onChange={(value) => {
                if (!value) return;
                setEndDate(dayjs(value).format(DATE_FORMAT));
                setActiveRange(null);
              }}
            />
            <Button
              type='primary'
              loading={loading}
              onClick={() => loadOverview(startDate, endDate)}
            >
              {t('查询')}
            </Button>
            <Button onClick={() => loadOverview(startDate, endDate)}>
              {t('刷新')}
            </Button>
            <Button onClick={() => setVolcanoAccountsVisible(true)}>
              {t('火山账户')}
            </Button>
            <Button onClick={openConfig}>{t('火山渠道名单')}</Button>
          </div>
        </div>
      </Card>

      {error && (
        <Banner
          type='danger'
          description={error}
          closeIcon={null}
          fullMode={false}
        />
      )}

      {data && volcanoBannerText && (
        <Banner
          type='info'
          closeIcon={null}
          fullMode={false}
          description={volcanoBannerText}
        />
      )}

      {data && !volcanoChannelIDs.length && (
        <Banner
          type='warning'
          closeIcon={null}
          fullMode={false}
          description={t(
            '尚未配置火山渠道名单，MaaS平台目前包含全部渠道，可能和火山账户数据重复。请点击「火山渠道名单」选择需要排除的渠道。',
          )}
        />
      )}

      {!loading && data && !silicon?.last_synced_at && (
        <Banner
          type='info'
          closeIcon={null}
          fullMode={false}
          description={t(
            '还没有 910B硅基流动 的快照数据。请运行同步器；同步成功后这里会显示最近同步时间。',
          )}
        />
      )}

      {data && siliconUnsyncedDays > 0 && silicon?.last_synced_at > 0 && (
        <Banner
          type='warning'
          closeIcon={null}
          fullMode={false}
          description={t(
            '910B硅基流动当前范围有 {{count}} 天未同步，这些日期在明细中显示为「未同步」，不代表零消耗。',
            { count: siliconUnsyncedDays },
          )}
        />
      )}

      {data && volcanoAccounts.length === 0 && (
        <Banner
          type='info'
          closeIcon={null}
          fullMode={false}
          description={t(
            '尚未添加火山账户，当前合计不含火山消耗。点击右上角「火山账户」录入 AK/SK 后，账户级火山引擎 Token 与金额会纳入合计。',
          )}
        />
      )}

      {data && (
        <>
          <div className='grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-5 gap-3'>
            <StatCard
              label={t('总 Token（去重后）')}
              value={formatCompact(totals?.total_tokens)}
              rawValue={totals?.total_tokens}
            />
            <StatCard
              label={t('总调用/消费记录数')}
              value={formatNumber(totals?.request_count)}
              rawValue={totals?.request_count}
              extra={
                <Text type='tertiary'>
                  {t('MaaS平台按消费日志条数统计，含任务差额记录')}
                </Text>
              }
            />
            <StatCard
              label={t('MaaS平台（已排除火山）Token')}
              value={formatCompact(newAPI?.non_volcano?.total_tokens)}
              rawValue={newAPI?.non_volcano?.total_tokens}
            />
            <StatCard
              label={t('910B硅基流动 Token')}
              value={formatCompact(silicon?.total_tokens)}
              rawValue={silicon?.total_tokens}
            />
            <StatCard
              label={t('火山引擎 Token')}
              value={todayOnly ? '—' : formatCompact(volcano?.total_tokens)}
              rawValue={todayOnly ? undefined : volcano?.total_tokens}
              extra={
                <Text type='tertiary'>
                  {todayOnly
                    ? t('T+1，今日暂无数据')
                    : `${t('火山引擎金额：')}${formatAmountFromMicros(volcano?.amount_micros)}`}
                </Text>
              }
            />
          </div>

          <Card
            className='!rounded-xl'
            title={t('来源汇总')}
            bodyStyle={{ padding: 0 }}
          >
            <Table
              pagination={false}
              rowKey='key'
              dataSource={[
                {
                  key: 'MaaS平台',
                  source: 'MaaS平台（已排除火山）',
                  tokens: newAPI?.non_volcano?.total_tokens,
                  input: newAPI?.non_volcano?.input_tokens,
                  output: newAPI?.non_volcano?.output_tokens,
                  requests: newAPI?.non_volcano?.request_count,
                  note: t('已剔除 {{count}} 个火山渠道（{{tokens}} Token）', {
                    count: volcanoChannelIDs.length,
                    tokens: formatCompact(
                      newAPI?.volcano_excluded?.total_tokens,
                    ),
                  }),
                },
                {
                  key: 'silicon',
                  source: '910B硅基流动',
                  tokens: silicon?.total_tokens,
                  input: silicon?.input_tokens,
                  output: silicon?.output_tokens,
                  requests: silicon?.request_count,
                  note: silicon?.last_synced_at
                    ? t('最近同步：{{time}}', {
                        time: formatSyncedAt(silicon.last_synced_at),
                      })
                    : t('尚未同步'),
                },
                {
                  key: 'volcano',
                  source: '火山引擎',
                  tokens: volcano?.total_tokens,
                  input: volcano?.input_tokens,
                  output: volcano?.output_tokens,
                  requests: volcano?.request_count,
                  pending: todayOnly,
                  note: todayOnly
                    ? t('T+1，今日暂无数据')
                    : volcanoAccounts.length > 0
                      ? t(
                          '{{count}} 个启用账户 · 金额 {{amount}}，金额为 T+1 账单',
                          {
                            count: enabledVolcanoAccountCount,
                            amount: formatAmountFromMicros(
                              volcano?.amount_micros,
                            ),
                          },
                        )
                      : t('尚未添加火山账户'),
                },
              ]}
              columns={[
                { title: t('来源'), dataIndex: 'source', width: 200 },
                {
                  title: t('总 Token'),
                  dataIndex: 'tokens',
                  width: 150,
                  render: (v, row) => (row.pending ? '—' : formatNumber(v)),
                },
                {
                  title: t('输入 Token'),
                  dataIndex: 'input',
                  width: 150,
                  render: (v, row) => (row.pending ? '—' : formatNumber(v)),
                },
                {
                  title: t('输出 Token'),
                  dataIndex: 'output',
                  width: 150,
                  render: (v, row) => (row.pending ? '—' : formatNumber(v)),
                },
                {
                  title: t('调用/消费记录数'),
                  dataIndex: 'requests',
                  width: 130,
                  render: (v, row) => (row.pending ? '—' : formatNumber(v)),
                },
                {
                  title: t('说明'),
                  dataIndex: 'note',
                  render: (v) => <Text type='tertiary'>{v}</Text>,
                },
              ]}
            />
          </Card>

          <div className='grid grid-cols-1 xl:grid-cols-2 gap-3'>
            <Card
              className='!rounded-xl'
              title={t('MaaS平台消耗明细')}
              extra={
                <Button size='small' onClick={openConfig}>
                  {t('配置火山渠道')}
                </Button>
              }
            >
              <div className='flex flex-wrap gap-4 mb-3'>
                <Text>
                  {t('全量 Token：')}
                  <strong>{formatCompact(newAPI?.all?.total_tokens)}</strong>
                </Text>
                <Text type='tertiary'>
                  {t('其中火山渠道：')}
                  {formatCompact(newAPI?.volcano_excluded?.total_tokens)}
                </Text>
                <Text type='success'>
                  {t('纳入合计：')}
                  {formatCompact(newAPI?.non_volcano?.total_tokens)}
                </Text>
              </div>
              <div className='flex flex-wrap gap-2 mb-3'>
                <Tag color='blue'>
                  {t('消费记录数')}{' '}
                  {formatNumber(newAPI?.non_volcano?.request_count)}
                </Tag>
                <Tag color='green'>
                  {t('输入')} {formatCompact(newAPI?.non_volcano?.input_tokens)}
                </Tag>
                <Tag color='orange'>
                  {t('输出')}{' '}
                  {formatCompact(newAPI?.non_volcano?.output_tokens)}
                </Tag>
              </div>
              {volcanoChannelIDs.length > 0 && (
                <Text type='tertiary'>
                  {t('已配置的火山渠道 ID：')}
                  {volcanoChannelIDs.join(', ')}
                </Text>
              )}
            </Card>

            <Card
              className='!rounded-xl'
              title={t('910B硅基流动消耗明细')}
              extra={
                <Text type='tertiary'>
                  {silicon?.last_synced_at
                    ? t('最近同步：{{time}}', {
                        time: formatSyncedAt(silicon.last_synced_at),
                      })
                    : t('尚未同步')}
                </Text>
              }
            >
              <div className='flex flex-wrap gap-2 mb-3'>
                <Tag color='blue'>
                  {t('总 Token')} {formatCompact(silicon?.total_tokens)}
                </Tag>
                <Tag color='green'>
                  {t('输入')} {formatCompact(silicon?.input_tokens)}
                </Tag>
                <Tag color='cyan'>
                  {t('缓存输入')} {formatCompact(silicon?.cached_input_tokens)}
                </Tag>
                <Tag color='orange'>
                  {t('输出')} {formatCompact(silicon?.output_tokens)}
                </Tag>
              </div>
              <div className='flex flex-wrap gap-3'>
                <Text type='tertiary'>
                  {t('非缓存输入：')}
                  {formatCompact(silicon?.uncached_input_tokens)}
                </Text>
                <Text type='tertiary'>
                  {t('调用次数：')}
                  {formatNumber(silicon?.request_count)}
                </Text>
                <Text type='tertiary'>
                  {t('失败率：')}
                  {siliconFailureRate.toFixed(2)}%
                </Text>
              </div>
            </Card>
          </div>

          <Card
            className='!rounded-xl'
            title={t('火山引擎账户明细')}
            extra={
              <Button
                size='small'
                onClick={() => setVolcanoAccountsVisible(true)}
              >
                {t('管理账户')}
              </Button>
            }
            bodyStyle={{ padding: 0 }}
          >
            {todayOnly ? (
              <div className='p-4'>
                <Text type='tertiary'>
                  {t(
                    '火山引擎数据为 T+1，今日暂无数据；可切换到「昨天」或更早日期查看。',
                  )}
                </Text>
              </div>
            ) : (
              <>
                <div className='flex flex-wrap gap-2 p-4'>
                  <Tag color='blue'>
                    {t('火山引擎金额')}{' '}
                    {formatAmountFromMicros(volcano?.amount_micros)}
                  </Tag>
                  <Tag color='green'>
                    {t('启用账户')} {enabledVolcanoAccountCount} /{' '}
                    {volcanoAccounts.length}
                  </Tag>
                  <Tag color='orange'>
                    {t('总 Token')} {formatCompact(volcano?.total_tokens)}
                  </Tag>
                </div>
                <Table
                  pagination={false}
                  rowKey='id'
                  columns={volcanoColumns}
                  dataSource={volcanoAccounts}
                  scroll={{ x: 1200 }}
                  loading={loading}
                  emptyText={
                    <div className='py-8'>
                      <Text type='tertiary'>
                        {t('尚未添加火山账户，点击「管理账户」录入 AK/SK。')}
                      </Text>
                    </div>
                  }
                />
              </>
            )}
          </Card>

          <Card
            className='!rounded-xl'
            title={t('910B硅基流动模型维度')}
            bodyStyle={{ padding: 0 }}
          >
            <Table
              pagination={false}
              rowKey='model_name'
              columns={modelColumns}
              dataSource={silicon?.models || []}
              scroll={{ x: 1100 }}
              loading={loading}
            />
          </Card>

          <Card
            className='!rounded-xl'
            title={t('按日消耗')}
            bodyStyle={{ padding: 0 }}
          >
            <Table
              pagination={false}
              rowKey='date'
              columns={dailyColumns}
              dataSource={dailyDataSource}
              scroll={{ x: 1200 }}
              loading={loading}
            />
          </Card>

          {chartConfigError ? (
            <Card
              className='!rounded-xl'
              title={t('近期token消耗')}
              bodyStyle={{ padding: 16 }}
            >
              <Banner
                type='danger'
                closeIcon={null}
                fullMode={false}
                description={t('图表配置加载失败：{{message}}', {
                  message: chartConfigError,
                })}
              />
              <div className='mt-3'>
                <Button
                  size='small'
                  loading={chartConfigLoading}
                  onClick={loadChartConfig}
                >
                  {t('重试')}
                </Button>
              </div>
            </Card>
          ) : chartConfig ? (
            <ConsumptionChartCard
              title={chartConfig.title}
              series={chartConfig.series}
              sourceOptions={chartSourceOptions}
              rows={chartRows}
              viewMode={chartViewMode}
              onChangeViewMode={handleChartViewChange}
              onOpenConfig={() => setChartConfigVisible(true)}
            />
          ) : (
            <Card className='!rounded-xl' bodyStyle={{ padding: 16 }}>
              <Text type='tertiary'>{t('正在加载图表配置…')}</Text>
            </Card>
          )}
        </>
      )}

      {loading && !data && (
        <Card className='!rounded-xl'>
          <Text type='tertiary'>{t('正在加载…')}</Text>
        </Card>
      )}

      <Modal
        title={t('火山渠道名单')}
        visible={configVisible}
        onCancel={() => setConfigVisible(false)}
        width={720}
        footer={
          <Space>
            <Button onClick={() => setConfigVisible(false)}>{t('取消')}</Button>
            <Button
              type='primary'
              loading={savingConfig}
              disabled={
                configLoading || !configLoaded || Boolean(configLoadError)
              }
              onClick={saveConfig}
            >
              {t('保存')}
            </Button>
          </Space>
        }
      >
        <Text type='tertiary'>
          {t(
            '勾选在 MaaS平台里属于火山账户的渠道。看板汇总时会剔除这些渠道的消耗，再使用火山账户的官方数据补回，避免重复计数。',
          )}
        </Text>
        {configLoadError && (
          <Banner
            className='mt-3'
            type='danger'
            closeIcon={null}
            fullMode={false}
            description={
              <div className='flex flex-wrap items-center gap-2'>
                <span>
                  {t('加载火山渠道名单失败，已禁止保存：{{message}}', {
                    message: configLoadError,
                  })}
                </span>
                <Button size='small' onClick={openConfig}>
                  {t('重试')}
                </Button>
              </div>
            }
          />
        )}
        <div className='mt-3 mb-2 flex flex-wrap items-center gap-2'>
          <Input
            placeholder={t('搜索渠道名称 / ID / 类型')}
            value={channelKeyword}
            onChange={setChannelKeyword}
            style={{ width: 280 }}
          />
          <Tag color='blue'>
            {t('已选 {{count}} 个', { count: selectedChannelIds.length })}
          </Tag>
          {missingChannelIDs.length > 0 && (
            <Tag color='orange'>
              {t('含已删除 / 不存在的渠道 {{count}} 个', {
                count: missingChannelIDs.length,
              })}
            </Tag>
          )}
        </div>
        {missingChannelIDs.length > 0 && (
          <Text type='tertiary'>
            {t('这些渠道已不在当前渠道列表中，但仍保留在排除名单：')}
            {missingChannelIDs.join(', ')}
          </Text>
        )}
        <div className='mt-3 border rounded-lg max-h-[52vh] overflow-auto'>
          {channelKeyword && !filteredChannels.length && (
            <div className='p-4'>
              <Text type='tertiary'>{t('没有匹配的渠道')}</Text>
            </div>
          )}
          {filteredChannels.map((channel) => (
            <label
              key={channel.id}
              className='flex items-center gap-3 px-4 py-2 border-b last:border-b-0 cursor-pointer'
            >
              <Checkbox
                checked={selectedChannelIds.includes(channel.id)}
                onChange={() => toggleChannel(channel.id)}
              />
              <span className='w-14 shrink-0 text-gray-500'>#{channel.id}</span>
              <span className='flex-1 min-w-0 truncate'>{channel.name}</span>
              <Tag color='grey'>{channel.type_name}</Tag>
              {channel.tag && <Tag color='white'>{channel.tag}</Tag>}
            </label>
          ))}
          {configLoading && (
            <div className='p-4'>
              <Text type='tertiary'>{t('正在加载渠道…')}</Text>
            </div>
          )}
          {!configLoading && !filteredChannels.length && !channelKeyword && (
            <div className='p-4'>
              <Text type='tertiary'>{t('暂无渠道')}</Text>
            </div>
          )}
        </div>
        {!configLoading && (
          <div className='mt-2'>
            <Text type='tertiary'>
              {t('未勾选任何渠道时，MaaS平台汇总会包含全部渠道。')}
            </Text>
          </div>
        )}
      </Modal>

      <ChartConfigModal
        visible={chartConfigVisible}
        onClose={() => setChartConfigVisible(false)}
        onSaved={handleChartConfigSaved}
        rows={chartRows}
        viewMode={chartViewMode}
      />

      <VolcanoAccountsModal
        visible={volcanoAccountsVisible}
        onClose={() => setVolcanoAccountsVisible(false)}
        onChanged={() => loadOverview(startDate, endDate)}
      />
    </div>
  );
}

function selectedChannelIDsForConfig(selectedChannelIds, knownIds) {
  const missing = selectedChannelIds.filter((id) => !knownIds.has(id));
  return [...new Set(missing)].sort((a, b) => a - b);
}

export default BossDashboard;
