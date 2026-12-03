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
import React, { useEffect, useMemo, useState } from 'react';
import {
  Banner,
  Button,
  Input,
  InputNumber,
  Radio,
  RadioGroup,
  Select,
  Table,
  TextArea,
  Typography,
} from '@douyinfe/semi-ui';
import { IconCopy, IconDelete, IconPlus } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import { API, copy, showError, showSuccess } from '../../../helpers';
import {
  ARK_TOOL_DEFAULT_PRICES,
  arkToolLabel,
} from '../../../helpers/arkBilling';

const { Text } = Typography;

const OPTION_KEY = 'tool_price_setting.prices';
const CURRENCY_KEY = 'tool_price_setting.currencies';

const DEFAULT_PRICES = {
  web_search: 10.0,
  web_search_preview: 10.0,
  'web_search_preview:gpt-4o*': 25.0,
  'web_search_preview:gpt-4.1*': 25.0,
  'web_search_preview:gpt-4o-mini*': 25.0,
  'web_search_preview:gpt-4.1-mini*': 25.0,
  file_search: 2.5,
  google_search: 14.0,
  ...ARK_TOOL_DEFAULT_PRICES,
};

function rowsToObject(rows) {
  const prices = {};
  for (const row of rows) {
    const k = row.key.trim();
    if (!k) continue;
    prices[k] = Number(row.price) || 0;
  }
  return prices;
}

function objectToRows(prices, currencies = {}) {
  return Object.entries(prices).map(([key, price], i) => ({
    id: i,
    key,
    price,
    currency: currencies[key] || 'CNY',
  }));
}

export default function ToolPriceSettings({ options, refresh }) {
  const { t } = useTranslation();
  const [rows, setRows] = useState([]);
  const [mode, setMode] = useState('visual');
  const [jsonText, setJsonText] = useState('');
  const [jsonError, setJsonError] = useState('');
  const [configError, setConfigError] = useState(false);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let prices = {};
    let currencies = {};
    let invalid = false;
    try {
      const raw = options?.[OPTION_KEY];
      if (raw) {
        prices = typeof raw === 'string' ? JSON.parse(raw) : raw;
      }
      if (
        prices != null &&
        (typeof prices !== 'object' ||
          Array.isArray(prices) ||
          Object.values(prices).some(
            (price) =>
              typeof price !== 'number' || !Number.isFinite(price) || price < 0,
          ))
      ) {
        prices = {};
        invalid = true;
      }
    } catch {
      invalid = true;
    }
    try {
      const raw = options?.[CURRENCY_KEY];
      currencies =
        (typeof raw === 'string' ? JSON.parse(raw || '{}') : raw) || {};
      if (
        typeof currencies !== 'object' ||
        Array.isArray(currencies) ||
        Object.values(currencies).some(
          (currency) => currency !== 'CNY' && currency !== 'USD',
        )
      ) {
        currencies = {};
        invalid = true;
      }
    } catch {
      invalid = true;
    }

    if (!prices || Object.keys(prices).length === 0) {
      prices = { ...DEFAULT_PRICES };
    }

    setRows(objectToRows(prices, currencies));
    setJsonText(JSON.stringify(prices, null, 2));
    setConfigError(invalid);
  }, [options]);

  const syncToJson = (nextRows) => {
    setRows(nextRows);
    setJsonText(JSON.stringify(rowsToObject(nextRows), null, 2));
    setJsonError('');
  };

  const syncToVisual = (text) => {
    setJsonText(text);
    try {
      const parsed = JSON.parse(text);
      if (
        typeof parsed !== 'object' ||
        Array.isArray(parsed) ||
        parsed === null
      ) {
        setJsonError(t('JSON 必须是对象'));
        return;
      }
      setRows(
        objectToRows(
          parsed,
          Object.fromEntries(rows.map((row) => [row.key, row.currency])),
        ),
      );
      setJsonError('');
    } catch (e) {
      setJsonError(e.message);
    }
  };

  const updateRow = (id, field, value) => {
    syncToJson(rows.map((r) => (r.id === id ? { ...r, [field]: value } : r)));
  };

  const addRow = () => {
    syncToJson([...rows, { id: Date.now(), key: '', price: 0 }]);
  };

  const removeRow = (id) => {
    syncToJson(rows.filter((r) => r.id !== id));
  };

  const resetToDefault = () => {
    syncToJson(objectToRows(DEFAULT_PRICES));
  };

  const currentPrices = useMemo(() => rowsToObject(rows), [rows]);

  const handleSave = async () => {
    if (configError) return;
    setSaving(true);
    try {
      const res = await API.post('/api/model_pricing/options', {
        options: {
          [OPTION_KEY]: JSON.stringify(currentPrices),
          [CURRENCY_KEY]: JSON.stringify(
            Object.fromEntries(
              rows
                .filter((row) => row.key.trim() && row.currency === 'USD')
                .map((row) => [row.key.trim(), 'USD']),
            ),
          ),
        },
      });
      if (res.data.success) {
        showSuccess(t('保存成功'));
        await refresh();
      } else {
        showError(res.data.message || t('保存失败'));
      }
    } catch (e) {
      showError(e.message);
    } finally {
      setSaving(false);
    }
  };

  const columns = [
    {
      title: t('工具标识'),
      dataIndex: 'key',
      render: (text, record) => (
        <Input
          value={text}
          placeholder='web_search_preview:gpt-4o*'
          onChange={(val) => updateRow(record.id, 'key', val)}
          style={{ width: '100%' }}
        />
      ),
    },
    {
      title: t('说明'),
      dataIndex: 'description',
      width: 220,
      render: (_, record) => (
        <Text size='small' type='tertiary'>
          {record.key.startsWith('ark_') ? t(arkToolLabel(record.key)) : '-'}
        </Text>
      ),
    },
    {
      title: t('价格'),
      dataIndex: 'price',
      width: 160,
      render: (val, record) => (
        <InputNumber
          value={val}
          min={0}
          step={0.5}
          onChange={(v) => updateRow(record.id, 'price', v ?? 0)}
          style={{ width: '100%' }}
        />
      ),
    },
    {
      title: t('币种'),
      dataIndex: 'currency',
      width: 100,
      render: (_, record) => (
        <Select
          value={record.currency || 'CNY'}
          optionList={['CNY', 'USD']}
          onChange={(value) => updateRow(record.id, 'currency', value)}
        />
      ),
    },
    {
      title: t('操作'),
      width: 60,
      render: (_, record) => (
        <Button
          icon={<IconDelete />}
          type='danger'
          theme='borderless'
          size='small'
          onClick={() => removeRow(record.id)}
        />
      ),
    },
  ];

  return (
    <div style={{ maxWidth: 700 }}>
      <Banner
        type='info'
        description={
          <>
            <div>
              {t(
                '按所选币种保存价格，美元使用全局模型源汇率换算。搜索工具按千次，图片生成按次，Gemini 音频输入按百万 tokens。按次计费模型不额外收取工具费用。',
              )}
            </div>
            <div style={{ marginTop: 4 }}>
              <Text strong>{t('格式')}：</Text>
              <code>web_search_preview</code> {t('为默认价格')}，
              <code>web_search_preview:gpt-4o*</code> {t('为模型前缀覆盖')}
            </div>
            <div>
              {t('方舟补充：官方 MCP 不收附加费；图像处理公测期免费，收费前官方会提前两周通知。')}
            </div>
            <div>
              <code>image_generation_high_1024x1024</code>{' '}
              {t(
                '图片生成可按 low、medium、high 和尺寸分别配置；Gemini 音频输入用下方工具标识。',
              )}{' '}
              <code>gemini_audio_input:gemini-2.5-flash*</code>
            </div>
          </>
        }
        style={{ marginBottom: 16 }}
      />
      {configError && (
        <Banner
          type='danger'
          description={t('已保存的工具价格或币种配置无效，不能覆盖保存。')}
        />
      )}

      <RadioGroup
        type='button'
        size='small'
        value={mode}
        onChange={(e) => setMode(e.target.value)}
        style={{ marginBottom: 12 }}
      >
        <Radio value='visual'>{t('可视化')}</Radio>
        <Radio value='json'>JSON</Radio>
      </RadioGroup>

      {mode === 'visual' ? (
        <>
          <Table
            dataSource={rows}
            columns={columns}
            pagination={false}
            size='small'
            rowKey='id'
          />
          <div style={{ display: 'flex', gap: 8, marginTop: 12 }}>
            <Button icon={<IconPlus />} onClick={addRow}>
              {t('添加')}
            </Button>
            <Button theme='borderless' onClick={resetToDefault}>
              {t('恢复默认')}
            </Button>
          </div>
        </>
      ) : (
        <>
          <TextArea
            value={jsonText}
            onChange={syncToVisual}
            autosize={{ minRows: 8, maxRows: 20 }}
            style={{ fontFamily: 'monospace', fontSize: 13 }}
          />
          {jsonError && (
            <Text
              type='danger'
              size='small'
              style={{ display: 'block', marginTop: 4 }}
            >
              {jsonError}
            </Text>
          )}
          <div style={{ display: 'flex', gap: 8, marginTop: 8 }}>
            <Button
              icon={<IconCopy />}
              size='small'
              theme='borderless'
              onClick={() => {
                copy(jsonText, t('JSON'));
              }}
            >
              {t('复制')}
            </Button>
            <Button size='small' theme='borderless' onClick={resetToDefault}>
              {t('恢复默认')}
            </Button>
          </div>
        </>
      )}

      <div
        style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 16 }}
      >
        <Button
          theme='solid'
          type='primary'
          loading={saving}
          disabled={configError || (mode === 'json' && !!jsonError)}
          onClick={handleSave}
        >
          {t('保存')}
        </Button>
      </div>
    </div>
  );
}
