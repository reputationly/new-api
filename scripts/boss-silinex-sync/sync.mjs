#!/usr/bin/env node

import { chromium } from 'playwright';

const HOUR = 60 * 60 * 1000;
const MAX_SYNC_DAYS = 92;

function requiredEnv(name) {
  const value = process.env[name]?.trim();
  if (!value) {
    throw new Error(`缺少环境变量 ${name}`);
  }
  return value;
}

function parseDays() {
  const arg = process.argv.find((value) => value.startsWith('--days='));
  const raw = arg ? arg.slice('--days='.length) : process.env.SILINEX_SYNC_DAYS;
  const days = raw === undefined || raw === '' ? 30 : Number(raw);
  if (!Number.isInteger(days) || days < 1) {
    throw new Error('同步天数必须是正整数（--days=N 或 SILINEX_SYNC_DAYS）');
  }
  return Math.min(days, MAX_SYNC_DAYS);
}

function shanghaiDateString(date) {
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).formatToParts(date);
  const value = Object.fromEntries(parts.map((part) => [part.type, part.value]));
  return `${value.year}-${value.month}-${value.day}`;
}

function dateStringDaysAgo(baseDateString, daysAgo) {
  const [year, month, day] = baseDateString.split('-').map(Number);
  const date = new Date(Date.UTC(year, month - 1, day) - daysAgo * 24 * HOUR);
  return date.toISOString().slice(0, 10);
}

function toInt(value, field) {
  if (value === null || value === undefined) {
    throw new Error(`${field} 缺失`);
  }
  if (typeof value !== 'number' && typeof value !== 'string') {
    throw new Error(`${field} 不是数字：${String(value)}`);
  }
  if (typeof value === 'string' && value.trim() === '') {
    throw new Error(`${field} 为空`);
  }
  const n = Number(value);
  if (!Number.isFinite(n) || !Number.isInteger(n) || n < 0) {
    throw new Error(`${field} 不是非负整数：${String(value)}`);
  }
  return n;
}

function toText(value) {
  return value === null || value === undefined ? '' : String(value);
}

function appBaseUrl() {
  const url = new URL(requiredEnv('SILINEX_BASE_URL'));
  url.pathname = url.pathname.replace(/\/+$/, '');
  url.search = '';
  url.hash = '';
  return url.toString().replace(/\/$/, '');
}

async function waitForLoginOrCaptcha(page) {
  await page.waitForFunction(
    () =>
      Boolean(document.querySelector('cap-widget')) ||
      window.location.pathname.includes('/dashboard'),
    null,
    { timeout: 45000 },
  );
}

async function login(page) {
  const baseUrl = appBaseUrl();
  const username = requiredEnv('SILINEX_USERNAME');
  const password = requiredEnv('SILINEX_PASSWORD');

  await page.goto(`${baseUrl}/`, { waitUntil: 'domcontentloaded', timeout: 60000 });
  if (new URL(page.url()).pathname.includes('/dashboard')) {
    return;
  }

  await page.locator('#loginForm').waitFor({ state: 'visible', timeout: 30000 });
  await page.fill('#username', username);
  await page.fill('#password', password);
  await page.click('#loginBtn');
  await waitForLoginOrCaptcha(page);

  if (!new URL(page.url()).pathname.includes('/dashboard')) {
    const widget = page.locator('cap-widget');
    await widget.waitFor({ state: 'attached', timeout: 30000 });
    await widget.evaluate((el) => {
      el.shadowRoot?.querySelector('.captcha')?.click();
    });
    await page.waitForFunction(
      () => {
        const el = document.querySelector('cap-widget');
        if (!el) return false;
        const input = el.querySelector("input[name='captcha_token']");
        return Boolean(el.token || (input && input.value));
      },
      null,
      { timeout: 180000 },
    );
    await page.click('#loginBtn');
  }

  await page.waitForURL(
    (url) => url.pathname.includes('/dashboard'),
    { timeout: 60000 },
  );
  await page.waitForLoadState('domcontentloaded');
}

async function fetchDay(context, baseUrl, date) {
  const params = new URLSearchParams({
    start: `${date}T00:00:00`,
    end: `${date}T23:59:59`,
    timezone: 'UTC+08:00',
    dimension: 'model',
  });
  const url = `${baseUrl}/api/router/channel-statistics?${params.toString()}`;
  const res = await context.request.get(url, {
    headers: { Accept: 'application/json' },
    timeout: 60000,
  });
  if (!res.ok()) {
    throw new Error(`硅基接口返回 HTTP ${res.status()}（${date}）`);
  }
  const contentType = res.headers()['content-type'] || '';
  const text = await res.text();
  if (!contentType.includes('json') && !text.trimStart().startsWith('{')) {
    throw new Error(`硅基接口没有返回 JSON（${date}），登录会话可能已失效`);
  }
  let payload;
  try {
    payload = JSON.parse(text);
  } catch {
    throw new Error(`硅基接口返回了无法解析的 JSON（${date}）`);
  }
  if (!Array.isArray(payload.data)) {
    throw new Error(`硅基接口响应缺少 data 数组（${date}）`);
  }
  try {
    return payload.data.map((row) => {
      const inputTokens = toInt(row.inputTokens, 'inputTokens');
      const outputTokens = toInt(row.outputTokens, 'outputTokens');
      const totalTokens = toInt(row.totalTokens, 'totalTokens');
      return {
        channel_id: toInt(row.channelId, 'channelId'),
        channel_name: toText(row.channelName),
        channel_model_id: toInt(row.channelModelId, 'channelModelId'),
        channel_model_name: toText(row.channelModelName),
        channel_model_label: toText(row.channelModelLabel),
        request_count: toInt(row.requestCount, 'requestCount'),
        success_count: toInt(row.successCount, 'successCount'),
        failure_count: toInt(row.failureCount, 'failureCount'),
        input_tokens: inputTokens,
        cached_input_tokens: toInt(row.cachedInputTokens, 'cachedInputTokens'),
        uncached_input_tokens: toInt(
          row.uncachedInputTokens,
          'uncachedInputTokens',
        ),
        output_tokens: outputTokens,
        output_reasoning_tokens: toInt(
          row.outputReasoningTokens,
          'outputReasoningTokens',
        ),
        total_tokens: totalTokens || inputTokens + outputTokens,
      };
    });
  } catch (error) {
    throw new Error(`硅基接口 ${date} 数据异常：${error.message}`);
  }
}

function chunk(items, size) {
  const chunks = [];
  for (let i = 0; i < items.length; i += size) {
    chunks.push(items.slice(i, i + size));
  }
  return chunks;
}

async function uploadDays(apiBaseUrl, syncToken, days) {
  let rows = 0;
  for (const batch of chunk(days, 30)) {
    const res = await fetch(`${apiBaseUrl}/api/boss-dashboard/silicon/ingest`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Boss-Dashboard-Sync-Token': syncToken,
      },
      body: JSON.stringify({ days: batch }),
      signal: AbortSignal.timeout(60000),
    });
    let payload;
    try {
      payload = await res.json();
    } catch {
      throw new Error(`new-api 入库接口返回了无法解析的响应（HTTP ${res.status}）`);
    }
    if (!res.ok || !payload?.success) {
      throw new Error(
        `new-api 入库失败（HTTP ${res.status}）：${payload?.message || '未知错误'}`,
      );
    }
    rows += batch.reduce((sum, day) => sum + day.rows.length, 0);
  }
  return rows;
}

async function main() {
  const days = parseDays();
  const dryRun = process.argv.includes('--dry-run');
  const baseUrl = appBaseUrl();
  const apiBaseUrl = dryRun
    ? ''
    : requiredEnv('NEW_API_BASE_URL').replace(/\/+$/, '');
  const syncToken = dryRun ? '' : requiredEnv('BOSS_DASHBOARD_SYNC_TOKEN');

  const browser = await chromium.launch({
    headless: true,
    args: ['--no-sandbox'],
    ...(process.env.BOSS_SILICON_CHROMIUM_PATH
      ? { executablePath: process.env.BOSS_SILICON_CHROMIUM_PATH }
      : {}),
  });

  try {
    const context = await browser.newContext({ timezoneId: 'Asia/Shanghai' });
    const page = await context.newPage();
    page.setDefaultTimeout(30000);
    await login(page);

    const today = shanghaiDateString(new Date());
    const dates = Array.from({ length: days }, (_, i) =>
      dateStringDaysAgo(today, days - 1 - i),
    );

    const snapshotDays = [];
    for (const date of dates) {
      const rows = await fetchDay(context, baseUrl, date);
      snapshotDays.push({ date, rows });
      console.log(`[boss-silinex-sync] ${date}: ${rows.length} 行`);
    }

    if (dryRun) {
      const rows = snapshotDays.reduce((sum, day) => sum + day.rows.length, 0);
      console.log(
        `[boss-silinex-sync] dry-run：抓取 ${snapshotDays.length} 天、${rows} 行，未上传`,
      );
    } else {
      const uploadedRows = await uploadDays(apiBaseUrl, syncToken, snapshotDays);
      console.log(
        `[boss-silinex-sync] 已上传 ${snapshotDays.length} 天、${uploadedRows} 行到 new-api`,
      );
    }
  } finally {
    await browser.close();
  }
}

main().catch((error) => {
  console.error(`[boss-silinex-sync] 失败：${error?.message || error}`);
  process.exitCode = 1;
});
